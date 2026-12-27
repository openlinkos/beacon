package sqlwire

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/mysqlwire"
	"github.com/openlinkos/beacon/internal/scram/scramtest"
)

// Fake PostgreSQL and MySQL servers for the tests, adapted from the probe's, and what they share.

// serve listens on a local port and handles each connection with handle.
func serve(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_ = c.SetDeadline(time.Now().Add(testWait))
				handle(c)
			}()
		}
	}()
	return ln.Addr().String()
}

// testWait is how long the tests give what must happen before they say that it did not.
const testWait = 30 * time.Second

// server is a Server at addr, dialled directly.
func server(engine, addr string) Server {
	return Server{Engine: engine, Address: addr, Dial: func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}}
}

// tcpPair is both ends of a local TCP connection.
func tcpPair(t *testing.T) (client, srv net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	client, err = net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	srv = <-accepted
	if srv == nil {
		t.Fatal("no connection accepted")
	}
	for _, c := range []net.Conn{client, srv} {
		_ = c.SetDeadline(time.Now().Add(testWait))
	}
	t.Cleanup(func() { _ = client.Close(); _ = srv.Close() })
	return client, srv
}

// testPKI is a CA and a server certificate it signed for 127.0.0.1 and db.example.com: the server's
// TLS configuration, and the CA as PEM.
func testPKI(t *testing.T) (*tls.Config, string) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, NotBefore: now.Add(-time.Hour),
		NotAfter: now.Add(48 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "db.example.com"}, NotBefore: now.Add(-time.Hour),
		NotAfter: now.Add(48 * time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"db.example.com"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	return cfg, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
}

// bufferedConn reads what a bufio.Reader holds before the connection: a client's TLS hello may be in it.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// noPassword fails the test when err's text holds password.
func noPassword(t *testing.T, what string, err error, password string) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), password) {
		t.Errorf("%s: the password is in the error: %v", what, err)
	}
}

func ptr(s string) *string { return &s }

// ---- postgres

// pgBackend is a fake server's side of one PostgreSQL connection.
type pgBackend struct {
	conn net.Conn
	rd   *bufio.Reader
}

func (b *pgBackend) send(typ byte, body []byte) { _, _ = b.conn.Write(pgMessage(nil, typ, body)) }

// recv reads a message; typed false for a startup packet, which has no type. Type 0 when the
// connection ends.
func (b *pgBackend) recv(typed bool) (byte, []byte) {
	var typ byte = 1
	if typed {
		var err error
		if typ, err = b.rd.ReadByte(); err != nil {
			return 0, nil
		}
	}
	var n [4]byte
	if _, err := io.ReadFull(b.rd, n[:]); err != nil {
		return 0, nil
	}
	body := make([]byte, binary.BigEndian.Uint32(n[:])-4)
	if _, err := io.ReadFull(b.rd, body); err != nil {
		return 0, nil
	}
	return typ, body
}

func (b *pgBackend) auth(code uint32, data []byte) {
	b.send('R', append(binary.BigEndian.AppendUint32(nil, code), data...))
}

func (b *pgBackend) refuse(code, msg string) {
	b.send('E', []byte("SFATAL\x00VFATAL\x00C"+code+"\x00M"+msg+"\x00\x00"))
}

// pgCol is a column of a RowDescription: its name and type's OID.
type pgCol struct {
	name string
	oid  uint32
}

func rowDescription(cols ...pgCol) []byte {
	b := binary.BigEndian.AppendUint16(nil, uint16(len(cols)))
	for _, c := range cols {
		b = append(append(b, c.name...), 0)
		b = binary.BigEndian.AppendUint32(b, 0)
		b = binary.BigEndian.AppendUint16(b, 0)
		b = binary.BigEndian.AppendUint32(b, c.oid)
		b = append(b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0)
	}
	return b
}

func dataRow(values ...*string) []byte {
	b := binary.BigEndian.AppendUint16(nil, uint16(len(values)))
	for _, v := range values {
		if v == nil {
			b = binary.BigEndian.AppendUint32(b, 0xffffffff)
			continue
		}
		b = append(binary.BigEndian.AppendUint32(b, uint32(len(*v))), *v...)
	}
	return b
}

// pgFake is a PostgreSQL server that signs a user in by method and answers each query with answer (one
// row, 1, when nil); ReadyForQuery follows each answer.
type pgFake struct {
	method   string // trust, cleartext, md5, scram; busy refuses for too many clients, echo repeats the password it was sent
	password string
	tls      *tls.Config
	badSCRAM bool // SCRAM with a server signature that does not prove the password
	unproved bool // SCRAM's AuthenticationOk without the server's final message
	params   chan map[string]string
	cancels  chan []byte
	answer   func(q string, b *pgBackend)
}

func (f *pgFake) serve(c net.Conn) {
	b := &pgBackend{conn: c, rd: bufio.NewReader(c)}
	_, startup := b.recv(false)
	if len(startup) < 4 {
		return
	}
	if binary.BigEndian.Uint32(startup) == pgSSLRequest {
		if f.tls == nil {
			_, _ = c.Write([]byte{'N'})
			return
		}
		_, _ = c.Write([]byte{'S'})
		tc := tls.Server(bufferedConn{c, b.rd}, f.tls)
		if tc.Handshake() != nil {
			return
		}
		b = &pgBackend{conn: tc, rd: bufio.NewReader(tc)}
		if _, startup = b.recv(false); len(startup) < 4 {
			return
		}
	}
	if binary.BigEndian.Uint32(startup) == pgCancelRequest {
		f.cancels <- append(binary.BigEndian.AppendUint32(nil, uint32(len(startup)+4)), startup...)
		return
	}
	fields := strings.Split(string(startup[4:]), "\x00")
	params := map[string]string{}
	for i := 0; i+1 < len(fields) && fields[i] != ""; i += 2 {
		params[fields[i]] = fields[i+1]
	}
	if f.params != nil {
		f.params <- params
	}
	user := params["user"]
	ok := false
	switch f.method {
	case "trust":
		ok = true
	case "busy":
		b.refuse("53300", "sorry, too many clients already")
		return
	case "cleartext", "echo":
		b.auth(3, nil)
		_, pw := b.recv(true)
		if f.method == "echo" {
			b.refuse("28P01", "password "+strings.TrimSuffix(string(pw), "\x00")+" is not the one")
			return
		}
		ok = string(pw) == f.password+"\x00"
	case "md5":
		salt := []byte{1, 2, 3, 4}
		b.auth(5, salt)
		_, pw := b.recv(true)
		inner := md5.Sum([]byte(f.password + user))
		outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), salt...))
		ok = string(pw) == "md5"+hex.EncodeToString(outer[:])+"\x00"
	case "scram":
		b.auth(10, []byte("SCRAM-SHA-256-PLUS\x00SCRAM-SHA-256\x00\x00"))
		_, first := b.recv(true)
		if !bytes.HasPrefix(first, []byte("SCRAM-SHA-256\x00")) {
			return
		}
		srv := scramtest.NewServer(sha256.New, "", f.password)
		srv.BadSignature = f.badSCRAM
		serverFirst, known := srv.First(string(first[len("SCRAM-SHA-256\x00")+4:]))
		if !known {
			return
		}
		b.auth(11, []byte(serverFirst))
		_, final := b.recv(true)
		var serverFinal string
		if serverFinal, ok = srv.Final(string(final)); ok && !f.unproved {
			b.auth(12, []byte(serverFinal))
		}
	}
	if !ok {
		b.refuse("28P01", `password authentication failed for user "`+user+`"`)
		return
	}
	b.auth(0, nil)
	b.send('S', []byte("server_version\x0016.4\x00"))
	b.send('S', []byte("client_encoding\x00UTF8\x00"))
	b.send('S', []byte("DateStyle\x00ISO, MDY\x00"))
	b.send('K', []byte{0, 0, 0x30, 0x39, 0xde, 0xad, 0xbe, 0xef})
	b.send('Z', []byte{'I'})
	for {
		typ, q := b.recv(true)
		switch typ {
		case 'Q':
			if f.answer == nil {
				b.send('T', rowDescription(pgCol{"?column?", 23}))
				b.send('D', dataRow(ptr("1")))
				b.send('C', []byte("SELECT 1\x00"))
			} else {
				f.answer(strings.TrimSuffix(string(q), "\x00"), b)
			}
			b.send('Z', []byte{'I'})
		default: // Terminate, or the connection's end
			return
		}
	}
}

// ---- mysql

// myBackend is a fake server's side of one MySQL connection.
type myBackend struct {
	conn net.Conn
	rd   *bufio.Reader
	seq  byte
}

// write writes payload as one packet, or several from 16 MiB - 1 bytes on.
func (b *myBackend) write(payload []byte) { _, _ = b.conn.Write(mysqlwire.Packets(&b.seq, payload)) }

// read reads a packet, joined from its parts; nil when the connection ends.
func (b *myBackend) read() []byte {
	var out []byte
	for {
		var h [4]byte
		if _, err := io.ReadFull(b.rd, h[:]); err != nil {
			return nil
		}
		n := int(h[0]) | int(h[1])<<8 | int(h[2])<<16
		part := make([]byte, n)
		if _, err := io.ReadFull(b.rd, part); err != nil {
			return nil
		}
		b.seq = h[3] + 1
		out = append(out, part...)
		if n < mysqlwire.MaxPayload {
			if out == nil {
				out = []byte{}
			}
			return out
		}
	}
}

func myErrPacket(code uint16, state, msg string) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{0xff}, code), "#"+state+msg...)
}

// myOKPacket is an OK: rows affected, status flags and info.
func myOKPacket(affected byte, status uint16, info string) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0, affected, 0}, status)
	return append(append(b, 0, 0), info...)
}

func myEOFPacket(status uint16) []byte {
	return binary.LittleEndian.AppendUint16([]byte{0xfe, 0, 0}, status)
}

// myColumnDef is a column's definition of type t.
func myColumnDef(name string, t byte) []byte {
	b := []byte{3, 'd', 'e', 'f', 0, 0, 0}
	b = append(append(b, byte(len(name))), name...)
	b = append(b, 0, 0x0c, 0x21, 0, 0, 1, 0, 0, t, 0, 0, 0, 0, 0)
	return b
}

// myTextRow is a row of the text protocol.
func myTextRow(values ...*string) []byte {
	var b []byte
	for _, v := range values {
		if v == nil {
			b = append(b, 0xfb)
			continue
		}
		b = append(appendLenenc(b, uint64(len(*v))), *v...)
	}
	return b
}

func appendLenenc(b []byte, n uint64) []byte {
	switch {
	case n < 251:
		return append(b, byte(n))
	case n < 1<<16:
		return append(b, 0xfc, byte(n), byte(n>>8))
	case n < 1<<24:
		return append(b, 0xfd, byte(n), byte(n>>8), byte(n>>16))
	}
	return binary.LittleEndian.AppendUint64(append(b, 0xfe), n)
}

// myLogin is what a client sent a fake MySQL server to sign in.
type myLogin struct {
	caps, maxPacket uint32
	charset         byte
	user, database  string
	plugin          string
	overTLS         bool
}

// The capabilities the fake MySQL server offers.
const myFakeCaps = mysqlwire.ClientLongPassword | mysqlwire.ClientFoundRows | mysqlwire.ClientConnectWithDB | mysqlwire.ClientCompress | mysqlwire.ClientLocalFiles |
	mysqlwire.ClientProtocol41 | mysqlwire.ClientTransactions | mysqlwire.ClientSecureConnection | mysqlwire.ClientMultiStatements | mysqlwire.ClientMultiResults |
	mysqlwire.ClientPSMultiResults | mysqlwire.ClientPluginAuth | mysqlwire.ClientConnectAttrs | mysqlwire.ClientPluginAuthLenenc | mysqlwire.ClientSessionTrack |
	mysqlwire.ClientDeprecateEOF | mysqlwire.ClientQueryAttributes

// myFake is a MySQL server that signs a user in and answers each COM_QUERY with answer.
type myFake struct {
	plugin   string // the greeting's
	switchTo string // the user's own plugin, when another
	fullAuth bool   // caching_sha2_password without the password's hash in the cache
	password string
	tls      *tls.Config
	refuse   uint16 // an ERR packet in place of the greeting
	status   uint16 // the status flags of the OK that signs the client in
	logins   chan myLogin
	answer   func(q []byte, b *myBackend)
}

func (f *myFake) serve(c net.Conn) {
	b := &myBackend{conn: c, rd: bufio.NewReader(c)}
	if f.refuse != 0 {
		b.write(append(binary.LittleEndian.AppendUint16([]byte{0xff}, f.refuse), "Host '192.0.2.1' is not allowed to connect"...))
		return
	}
	nonce := []byte("abcdefghij0123456789")
	caps := myFakeCaps
	if f.tls != nil {
		caps |= mysqlwire.ClientSSL
	}
	g := append([]byte{10}, "8.0.36\x00"...)
	g = append(g, 7, 0, 0, 0)
	g = append(append(g, nonce[:8]...), 0)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps))
	g = append(g, 0xff, 2, 0)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps>>16))
	g = append(append(g, 21), make([]byte, 10)...)
	g = append(append(g, nonce[8:]...), 0)
	g = append(append(g, f.plugin...), 0)
	b.write(g)
	resp := b.read()
	login := myLogin{}
	if len(resp) == 32 && f.tls != nil {
		tc := tls.Server(bufferedConn{c, b.rd}, f.tls)
		if tc.Handshake() != nil {
			return
		}
		b.conn, b.rd, login.overTLS = tc, bufio.NewReader(tc), true
		resp = b.read()
	}
	if len(resp) < 33 {
		return
	}
	login.caps, login.maxPacket, login.charset = binary.LittleEndian.Uint32(resp), binary.LittleEndian.Uint32(resp[4:]), resp[8]
	user, rest, _ := cutNUL(resp[32:])
	login.user = string(user)
	scramble := rest[1 : 1+int(rest[0])]
	rest = rest[1+int(rest[0]):]
	if login.caps&mysqlwire.ClientConnectWithDB != 0 {
		db, after, _ := cutNUL(rest)
		login.database, rest = string(db), after
	}
	if login.caps&mysqlwire.ClientPluginAuth != 0 {
		plugin, _, _ := cutNUL(rest)
		login.plugin = string(plugin)
	}
	if f.logins != nil {
		f.logins <- login
	}
	plugin := f.plugin
	if f.switchTo != "" {
		nonce = []byte("ZYXWVUTSRQ9876543210")
		b.write(append(append(append([]byte{0xfe}, f.switchTo...), 0), append(nonce, 0)...))
		plugin, scramble = f.switchTo, b.read()
	}
	good := false
	switch plugin {
	case mysqlwire.NativePassword:
		s1 := sha1.Sum([]byte(f.password))
		stored := sha1.Sum(s1[:])
		x := sha1.Sum(append(append([]byte{}, nonce...), stored[:]...))
		if len(scramble) == len(x) {
			for i := range x {
				x[i] ^= scramble[i]
			}
			good = sha1.Sum(x[:]) == stored
		}
	case mysqlwire.ClearPassword:
		good = string(scramble) == f.password+"\x00"
	case mysqlwire.CachingSHA2:
		if f.fullAuth {
			b.write([]byte{1, 4})
			answer := b.read()
			if login.overTLS {
				good = string(answer) == f.password+"\x00"
				break
			}
			if len(answer) != 1 || answer[0] != 2 {
				break
			}
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
			b.write(append([]byte{1}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})...))
			plain, err := rsa.DecryptOAEP(sha1.New(), rand.Reader, key, b.read(), nil)
			if err == nil {
				for i := range plain {
					plain[i] ^= nonce[i%len(nonce)]
				}
				good = string(plain) == f.password+"\x00"
			}
			break
		}
		m1 := sha256.Sum256([]byte(f.password))
		m2 := sha256.Sum256(m1[:])
		x := sha256.Sum256(append(m2[:], nonce...))
		if len(scramble) == len(x) {
			for i := range x {
				x[i] ^= scramble[i]
			}
			good = sha256.Sum256(x[:]) == m2
		}
		if good {
			b.write([]byte{1, 3})
		}
	}
	if !good {
		b.write(myErrPacket(1045, "28000", "Access denied for user '"+login.user+"'@'192.0.2.1' (using password: YES)"))
		return
	}
	b.write(myOKPacket(0, f.status, ""))
	for {
		b.seq = 0
		cmd := b.read()
		switch {
		case len(cmd) == 0 || cmd[0] == myComQuit:
			return
		case cmd[0] == myComQuery && f.answer != nil:
			f.answer(cmd[1:], b)
		case cmd[0] == myComQuery:
			b.write([]byte{1})
			b.write(myColumnDef("1", 0x08))
			b.write(myEOFPacket(2))
			b.write(myTextRow(ptr("1")))
			b.write(myEOFPacket(2))
		}
	}
}
