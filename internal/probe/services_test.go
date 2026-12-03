package probe

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"io"
	"math"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The service probers against fake servers in the test: each succeeds, and fails with the reason it
// should (connect, timeout, tls, auth, protocol, banner).

// serveFake listens on a local port and handles each connection with handle.
func serveFake(t *testing.T, handle func(net.Conn)) string {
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
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				handle(c)
			}()
		}
	}()
	return ln.Addr().String()
}

// serveUDP listens on a local UDP port and answers each datagram with what handle returns for it (none,
// one or more datagrams).
func serveUDP(t *testing.T, handle func(req []byte) [][]byte) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			for _, out := range handle(bytes.Clone(buf[:n])) {
				_, _ = pc.WriteTo(out, from)
			}
		}
	}()
	return pc.LocalAddr().String()
}

// closedUDP is a local UDP address nothing listens on.
func closedUDP(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := pc.LocalAddr().String()
	_ = pc.Close()
	return addr
}

// closedUDPReason is how a datagram to a closed port fails: the ICMP answer refuses it, except on
// Windows, where the read waits until the timeout.
func closedUDPReason() string {
	if runtime.GOOS == "windows" {
		return ReasonTimeout
	}
	return ReasonConnect
}

// fakeTLS is a server certificate for 127.0.0.1 and a pool that trusts it.
func fakeTLS(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, pool
}

// secretsWith is a secrets directory holding password as the file pw.
func secretsWith(t *testing.T, password string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pw"), []byte(password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runService(t *testing.T, p *Prober, m Module, target string) Result {
	t.Helper()
	if m.Timeout == 0 {
		m.Timeout = Duration(3 * time.Second)
	}
	if err := m.check(); err != nil {
		t.Fatal(err)
	}
	return p.runT(&m, target)
}

// runT runs a probe as the tests do, in the background context. The tests call Run through it alone,
// so that Run has few callers: gosec's taint analysis looks at the first 32 callers of a function, and
// with more, which of them it sees (and so which of its findings the nolint directives answer) shifts
// with the size of the package and the system linted for.
func (p *Prober) runT(m *Module, target string) Result {
	return p.Run(context.Background(), m, target)
}

func wantReason(t *testing.T, what string, r Result, reason string) {
	t.Helper()
	switch {
	case reason == "" && !r.Success:
		t.Errorf("%s: failed with %s (%s)", what, r.Reason, r.Detail)
	case reason != "" && (r.Success || r.Reason != reason):
		t.Errorf("%s: want %s, got success %v, %q (%s)", what, reason, r.Success, r.Reason, r.Detail)
	}
}

func hasCertExpiry(r Result) bool { return hasName(r, "probe_ssl_earliest_cert_expiry") }

// bufferedConn reads what a reader buffered before the connection.
type bufferedConn struct {
	net.Conn
	r io.Reader
}

func (c bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// TestServicesCommonFailures: a closed port, a server that says nothing, and one that speaks HTTP.
func TestServicesCommonFailures(t *testing.T) {
	closed := func() string {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		return addr
	}()
	silent := serveFake(t, func(c net.Conn) { _, _ = io.Copy(io.Discard, c) })
	httpish := serveFake(t, func(c net.Conn) {
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		_, _ = io.Copy(io.Discard, c)
	})
	p := &Prober{}
	for _, m := range []Module{
		{Prober: "redis"}, {Prober: "postgres"}, {Prober: "mysql"}, {Prober: "mongodb"}, {Prober: "mqtt"}, {Prober: "smtp"},
		{Prober: "postgres", Postgres: SQLModule{Username: "app"}},
	} {
		wantReason(t, m.Prober+" closed", runService(t, p, m, closed), ReasonConnect)
		wantReason(t, m.Prober+" http", runService(t, p, m, httpish), ReasonProtocol)
		m.Timeout = Duration(300 * time.Millisecond)
		wantReason(t, m.Prober+" silent", runService(t, p, m, silent), ReasonTimeout)
	}
	// TLS asked of a server that does not speak it
	for _, m := range []Module{
		{Prober: "redis", Redis: RedisModule{ServiceTLS: ServiceTLS{TLS: true}}},
		{Prober: "mongodb", MongoDB: MongoDBModule{ServiceTLS: ServiceTLS{TLS: true}}},
		{Prober: "mqtt", MQTT: MQTTModule{ServiceTLS: ServiceTLS{TLS: true}}},
		{Prober: "smtp", SMTP: SMTPModule{ServiceTLS: ServiceTLS{TLS: true}}},
	} {
		wantReason(t, m.Prober+" tls on plain", runService(t, p, m, httpish), ReasonTLS)
	}
	if withPort("db.example.com", "5432") != "db.example.com:5432" || withPort("[::1]", "6379") != "[::1]:6379" ||
		withPort("::1", "6379") != "[::1]:6379" || withPort("db.example.com:6000", "5432") != "db.example.com:6000" {
		t.Error("withPort")
	}
}

// ---- redis

func fakeRedis(password, pong string) func(net.Conn) {
	return func(c net.Conn) {
		rd := bufio.NewReader(c)
		authed := password == ""
		for {
			args, err := readRESP(rd)
			if err != nil || len(args) == 0 {
				return
			}
			switch strings.ToUpper(args[0]) {
			case "AUTH":
				if args[len(args)-1] == password && (len(args) == 2 || args[1] == "probe") {
					authed = true
					_, _ = io.WriteString(c, "+OK\r\n")
				} else {
					_, _ = io.WriteString(c, "-WRONGPASS invalid username-password pair or user is disabled.\r\n")
				}
			case "PING":
				if !authed {
					_, _ = io.WriteString(c, "-NOAUTH Authentication required.\r\n")
				} else {
					_, _ = io.WriteString(c, pong+"\r\n")
				}
			}
		}
	}
}

func readRESP(rd *bufio.Reader) ([]string, error) {
	line, err := rd.ReadString('\n')
	if err != nil {
		return nil, err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
	var out []string
	for range n {
		if _, err := rd.ReadString('\n'); err != nil {
			return nil, err
		}
		v, err := rd.ReadString('\n')
		if err != nil {
			return nil, err
		}
		out = append(out, strings.TrimRight(v, "\r\n"))
	}
	return out, nil
}

func TestRedis(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	open := serveFake(t, fakeRedis("", "+PONG"))
	locked := serveFake(t, fakeRedis("s3cret", "+PONG"))
	loading := serveFake(t, fakeRedis("", "-LOADING Redis is loading the dataset in memory"))
	wantReason(t, "open", runService(t, p, Module{Prober: "redis"}, open), "")
	wantReason(t, "password", runService(t, p, Module{Prober: "redis", Redis: RedisModule{PasswordFile: "pw"}}, locked), "")
	wantReason(t, "acl user", runService(t, p, Module{Prober: "redis", Redis: RedisModule{Username: "probe", PasswordFile: "pw"}}, locked), "")
	wantReason(t, "wrong user", runService(t, p, Module{Prober: "redis", Redis: RedisModule{Username: "other", PasswordFile: "pw"}}, locked), ReasonAuth)
	wantReason(t, "no password", runService(t, p, Module{Prober: "redis"}, locked), ReasonAuth)
	wantReason(t, "loading", runService(t, p, Module{Prober: "redis"}, loading), ReasonBanner)
	wantReason(t, "a secret with a path", runService(t, p, Module{Prober: "redis", Redis: RedisModule{PasswordFile: "../pw"}}, open), ReasonConfig)

	cfg, pool := fakeTLS(t)
	secure := serveFake(t, func(c net.Conn) {
		tc := tls.Server(c, cfg)
		if tc.Handshake() == nil {
			fakeRedis("", "+PONG")(tc)
		}
	})
	m := Module{Prober: "redis", Redis: RedisModule{ServiceTLS: ServiceTLS{TLS: true}}}
	if r := runService(t, &Prober{RootCAs: pool}, m, secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
	wantReason(t, "untrusted", runService(t, &Prober{}, m, secure), ReasonTLS)
	m.Redis.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
	wantReason(t, "ignore tls", runService(t, &Prober{}, m, secure), "")
}

// ---- postgres

type pgFake struct {
	method   string // trust, cleartext, md5, scram, busy
	password string
	tls      *tls.Config
	value    string // the query's answer; "error" for an error
}

func (f pgFake) serve(c net.Conn) {
	conn := c
	rd := bufio.NewReader(c)
	readMsg := func(typed bool) (byte, []byte) {
		var typ byte
		if typed {
			typ, _ = rd.ReadByte()
		}
		var n [4]byte
		if _, err := io.ReadFull(rd, n[:]); err != nil {
			return 0, nil
		}
		body := make([]byte, binary.BigEndian.Uint32(n[:])-4)
		_, _ = io.ReadFull(rd, body)
		return typ, body
	}
	send := func(typ byte, body []byte) {
		b := append([]byte{typ}, binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))...)
		_, _ = conn.Write(append(b, body...))
	}
	auth := func(code uint32, data []byte) { send('R', append(binary.BigEndian.AppendUint32(nil, code), data...)) }
	refuse := func(code, msg string) { send('E', []byte("SFATAL\x00C"+code+"\x00M"+msg+"\x00\x00")) }

	_, startup := readMsg(false)
	if binary.BigEndian.Uint32(startup) == pgSSLRequest {
		if f.tls == nil {
			_, _ = c.Write([]byte{'N'})
			return
		}
		_, _ = c.Write([]byte{'S'})
		tc := tls.Server(c, f.tls)
		if tc.Handshake() != nil {
			return
		}
		conn, rd = tc, bufio.NewReader(tc)
		_, startup = readMsg(false)
	}
	params := strings.Split(string(startup[4:]), "\x00")
	user := ""
	for i := 0; i+1 < len(params); i += 2 {
		if params[i] == "user" {
			user = params[i+1]
		}
	}
	ok := false
	switch f.method {
	case "trust":
		ok = true
	case "busy":
		refuse("53300", "sorry, too many clients already")
		return
	case "cleartext":
		auth(3, nil)
		_, pw := readMsg(true)
		ok = string(pw) == f.password+"\x00"
	case "md5":
		salt := []byte{1, 2, 3, 4}
		auth(5, salt)
		_, pw := readMsg(true)
		inner := md5.Sum([]byte(f.password + user))
		outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), salt...))
		ok = string(pw) == "md5"+hex.EncodeToString(outer[:])+"\x00"
	case "scram":
		auth(10, []byte("SCRAM-SHA-256-PLUS\x00SCRAM-SHA-256\x00\x00"))
		_, first := readMsg(true)
		if !bytes.HasPrefix(first, []byte("SCRAM-SHA-256\x00")) {
			return
		}
		clientFirst := string(first[len("SCRAM-SHA-256\x00")+4:])
		bare := strings.TrimPrefix(clientFirst, "n,,")
		salt := []byte("salt-of-the-earth")
		serverFirst := "r=" + scramAttrs(bare)['r'] + "server-nonce,s=" + base64.StdEncoding.EncodeToString(salt) + ",i=4096"
		auth(11, []byte(serverFirst))
		_, final := readMsg(true)
		withoutProof, proof, _ := strings.Cut(string(final), ",p=")
		authMessage := bare + "," + serverFirst + "," + withoutProof
		salted, _ := pbkdf2.Key(sha256.New, f.password, salt, 4096, 32)
		clientKey := hmacSHA256(salted, "Client Key")
		stored := sha256.Sum256(clientKey)
		sig := hmacSHA256(stored[:], authMessage)
		got, _ := base64.StdEncoding.DecodeString(proof)
		if len(got) == len(sig) {
			for i := range got {
				got[i] ^= sig[i]
			}
			candidate := sha256.Sum256(got)
			ok = candidate == stored
		}
		if ok {
			auth(12, []byte("v="+base64.StdEncoding.EncodeToString(hmacSHA256(hmacSHA256(salted, "Server Key"), authMessage))))
		}
	}
	if !ok {
		refuse("28P01", `password authentication failed for user "`+user+`"`)
		return
	}
	auth(0, nil)
	send('S', []byte("server_version\x0016.4\x00"))
	send('K', make([]byte, 8))
	send('Z', []byte{'I'})
	typ, q := readMsg(true)
	if typ != 'Q' {
		return
	}
	if f.value == "error" {
		send('E', []byte("SERROR\x00C42P01\x00Mrelation does not exist\x00\x00"))
	} else {
		send('T', []byte("\x00\x01?column?\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x17\x00\x04\xff\xff\xff\xff\x00\x00"))
		if string(q) != "SELECT 0 WHERE false\x00" {
			v := f.value
			send('D', append(append([]byte{0, 1}, binary.BigEndian.AppendUint32(nil, uint32(len(v)))...), v...))
		}
		send('C', []byte("SELECT 1\x00"))
	}
	send('Z', []byte{'I'})
	readMsg(true) // Terminate
}

func TestPostgres(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	login := func(extra SQLModule) Module {
		extra.Username, extra.PasswordFile = "app", "pw"
		return Module{Prober: "postgres", Postgres: extra}
	}
	for _, method := range []string{"trust", "md5", "scram"} {
		addr := serveFake(t, pgFake{method: method, password: "s3cret", value: "1"}.serve)
		wantReason(t, method+" without a user", runService(t, p, Module{Prober: "postgres"}, addr), "")
		wantReason(t, method, runService(t, p, login(SQLModule{}), addr), "")
		wantReason(t, method+" expected", runService(t, p, login(SQLModule{Query: "SELECT 1", Expect: "1"}), addr), "")
		wantReason(t, method+" another value", runService(t, p, login(SQLModule{Expect: "2"}), addr), ReasonBanner)
		wantReason(t, method+" no row", runService(t, p, login(SQLModule{Query: "SELECT 0 WHERE false", Expect: "1"}), addr), ReasonBanner)
	}
	wrong := serveFake(t, pgFake{method: "scram", password: "other"}.serve)
	wantReason(t, "wrong password", runService(t, p, login(SQLModule{}), wrong), ReasonAuth)
	wantReason(t, "a password asked, none given", runService(t, p, Module{Prober: "postgres", Postgres: SQLModule{Username: "app"}}, wrong), ReasonAuth)
	wantReason(t, "refused without a user", runService(t, p, Module{Prober: "postgres"}, serveFake(t, pgFake{method: "scram"}.serve)), "")
	busy := serveFake(t, pgFake{method: "busy"}.serve)
	wantReason(t, "too many clients", runService(t, p, Module{Prober: "postgres"}, busy), ReasonBanner)
	failing := serveFake(t, pgFake{method: "trust", value: "error"}.serve)
	wantReason(t, "a failing query", runService(t, p, login(SQLModule{Query: "SELECT * FROM missing"}), failing), ReasonBanner)

	clear := serveFake(t, pgFake{method: "cleartext", password: "s3cret", value: "1"}.serve)
	wantReason(t, "cleartext without TLS", runService(t, p, login(SQLModule{}), clear), ReasonAuth)
	cfg, pool := fakeTLS(t)
	clearTLS := serveFake(t, pgFake{method: "cleartext", password: "s3cret", value: "1", tls: cfg}.serve)
	tp := &Prober{SecretsDir: p.SecretsDir, RootCAs: pool}
	if r := runService(t, tp, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), clearTLS); !r.Success || !hasCertExpiry(r) {
		t.Errorf("cleartext over TLS: %+v", r)
	}
	wantReason(t, "TLS not offered", runService(t, tp, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), clear), ReasonTLS)
	wantReason(t, "untrusted", runService(t, p, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), clearTLS), ReasonTLS)

	bad := Module{Prober: "postgres", Postgres: SQLModule{Query: "SELECT 1"}}
	if bad.check() == nil {
		t.Error("a query without a user")
	}
}

// TestSCRAMVector checks the client's side of SCRAM-SHA-256 with RFC 7677's example.
func TestSCRAMVector(t *testing.T) {
	s := &scram{password: "pencil", nonce: "rOprNGfwEbeRWgbNEkqO", clientFirstBare: "n=user,r=rOprNGfwEbeRWgbNEkqO"}
	final, err := s.clientFinal("r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096")
	if err != nil || final != "c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=" {
		t.Fatalf("client final: %v %s", err, final)
	}
	if err := s.verify("v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="); err != nil {
		t.Error(err)
	}
	if err := s.verify("v=AAAA"); err == nil {
		t.Error("a wrong server signature")
	}
	if _, err := (&scram{nonce: "abc"}).clientFinal("r=xyz,s=c2FsdA==,i=1"); err == nil {
		t.Error("a nonce that does not extend the client's")
	}
}

// ---- mysql

type myFake struct {
	plugin   string // the greeting's
	switchTo string // the user's own plugin, when another
	fullAuth bool   // caching_sha2_password without the password's hash in the cache
	password string
	tls      *tls.Config
	refuse   uint16 // an ERR packet in place of the greeting
	value    string // the query's answer; "error" for an error
}

func (f myFake) serve(c net.Conn) {
	conn := c
	rd := bufio.NewReader(c)
	var seq byte
	write := func(b []byte) {
		_, _ = conn.Write(append([]byte{byte(len(b)), byte(len(b) >> 8), byte(len(b) >> 16), seq}, b...))
		seq++
	}
	read := func() []byte {
		var h [4]byte
		if _, err := io.ReadFull(rd, h[:]); err != nil {
			return nil
		}
		b := make([]byte, int(h[0])|int(h[1])<<8|int(h[2])<<16)
		_, _ = io.ReadFull(rd, b)
		seq = h[3] + 1
		return b
	}
	errPacket := func(code uint16, msg string) []byte {
		return append(binary.LittleEndian.AppendUint16([]byte{0xff}, code), "#28000"+msg...)
	}
	ok := []byte{0, 0, 0, 2, 0, 0, 0}
	if f.refuse != 0 {
		write(append(binary.LittleEndian.AppendUint16([]byte{0xff}, f.refuse), "Host is not allowed to connect"...))
		return
	}
	nonce := []byte("abcdefghij0123456789")
	caps := uint32(myLongPassword | myConnectWithDB | myProtocol41 | myTransactions | mySecureConn | myPluginAuth)
	if f.tls != nil {
		caps |= mySSL
	}
	g := append([]byte{10}, "8.0.36\x00"...)
	g = append(g, 1, 0, 0, 0)
	g = append(append(g, nonce[:8]...), 0)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps))
	g = append(g, 33, 2, 0)
	g = binary.LittleEndian.AppendUint16(g, uint16(caps>>16))
	g = append(append(g, 21), make([]byte, 10)...)
	g = append(append(g, nonce[8:]...), 0)
	g = append(append(g, f.plugin...), 0)
	write(g)
	resp := read()
	if len(resp) == 32 && f.tls != nil {
		tc := tls.Server(bufferedConn{c, rd}, f.tls) // the client's hello may be in rd already
		if tc.Handshake() != nil {
			return
		}
		conn, rd = tc, bufio.NewReader(tc)
		resp = read()
	}
	if len(resp) < 33 {
		return
	}
	rest := resp[32:]
	end := bytes.IndexByte(rest, 0)
	rest = rest[end+1:]
	scramble := rest[1 : 1+int(rest[0])]
	plugin := f.plugin
	if f.switchTo != "" {
		nonce = []byte("ZYXWVUTSRQ9876543210")
		write(append(append(append([]byte{0xfe}, f.switchTo...), 0), append(nonce, 0)...))
		plugin, scramble = f.switchTo, read()
	}
	good := false
	switch plugin {
	case myNativePassword:
		s1 := sha1.Sum([]byte(f.password))
		stored := sha1.Sum(s1[:])
		x := sha1.Sum(append(append([]byte{}, nonce...), stored[:]...))
		if len(scramble) == len(x) {
			for i := range x {
				x[i] ^= scramble[i]
			}
			good = sha1.Sum(x[:]) == stored
		}
	case myCachingSHA2:
		if f.fullAuth {
			write([]byte{1, 4})
			answer := read()
			if f.tls != nil && conn != c {
				good = string(answer) == f.password+"\x00"
				break
			}
			if len(answer) != 1 || answer[0] != 2 {
				break
			}
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
			write(append([]byte{1}, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})...))
			plain, err := rsa.DecryptOAEP(sha1.New(), rand.Reader, key, read(), nil)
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
			write([]byte{1, 3})
		}
	}
	if !good {
		write(errPacket(1045, "Access denied for user"))
		return
	}
	write(ok)
	for {
		seq = 0
		cmd := read()
		if len(cmd) == 0 || cmd[0] == 0x01 {
			return
		}
		switch {
		case cmd[0] == 0x0e:
			write(ok)
		case cmd[0] == 0x03 && f.value == "error":
			write(append(binary.LittleEndian.AppendUint16([]byte{0xff}, 1146), "#42S02Table doesn't exist"...))
		case cmd[0] == 0x03:
			write([]byte{1})
			write([]byte("\x03def\x00\x00\x00\x011\x00\x0c\x3f\x00\x01\x00\x00\x00\x08\x81\x00\x00\x00\x00"))
			write([]byte{0xfe, 0, 0, 2, 0})
			write(append([]byte{byte(len(f.value))}, f.value...))
			write([]byte{1, '2'})
			write([]byte{0xfe, 0, 0, 2, 0})
		}
	}
}

func TestMySQL(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	login := func(extra SQLModule) Module {
		extra.Username, extra.PasswordFile = "app", "pw"
		return Module{Prober: "mysql", MySQL: extra}
	}
	for name, f := range map[string]myFake{
		"native":      {plugin: myNativePassword, password: "s3cret", value: "1"},
		"caching":     {plugin: myCachingSHA2, password: "s3cret", value: "1"},
		"switch":      {plugin: myCachingSHA2, switchTo: myNativePassword, password: "s3cret", value: "1"},
		"full by RSA": {plugin: myCachingSHA2, fullAuth: true, password: "s3cret", value: "1"},
	} {
		addr := serveFake(t, f.serve)
		wantReason(t, name+" without a user", runService(t, p, Module{Prober: "mysql"}, addr), "")
		wantReason(t, name+" ping", runService(t, p, login(SQLModule{Database: "shop"}), addr), "")
		wantReason(t, name+" query", runService(t, p, login(SQLModule{Query: "SELECT 1", Expect: "1"}), addr), "")
		wantReason(t, name+" another value", runService(t, p, login(SQLModule{Query: "SELECT 1", Expect: "2"}), addr), ReasonBanner)
	}
	wrong := serveFake(t, myFake{plugin: myNativePassword, password: "other"}.serve)
	wantReason(t, "wrong password", runService(t, p, login(SQLModule{}), wrong), ReasonAuth)
	failing := serveFake(t, myFake{plugin: myNativePassword, password: "s3cret", value: "error"}.serve)
	wantReason(t, "a failing query", runService(t, p, login(SQLModule{Query: "SELECT * FROM missing"}), failing), ReasonBanner)
	refused := serveFake(t, myFake{refuse: 1130}.serve)
	wantReason(t, "address refused, no user", runService(t, p, Module{Prober: "mysql"}, refused), "")
	wantReason(t, "address refused", runService(t, p, login(SQLModule{}), refused), ReasonAuth)
	busy := serveFake(t, myFake{refuse: 1040}.serve)
	wantReason(t, "too many connections", runService(t, p, Module{Prober: "mysql"}, busy), ReasonBanner)

	cfg, pool := fakeTLS(t)
	tp := &Prober{SecretsDir: p.SecretsDir, RootCAs: pool}
	secure := serveFake(t, myFake{plugin: myCachingSHA2, fullAuth: true, password: "s3cret", tls: cfg}.serve)
	if r := runService(t, tp, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("full authentication over TLS: %+v", r)
	}
	if r := runService(t, tp, Module{Prober: "mysql", MySQL: SQLModule{ServiceTLS: ServiceTLS{TLS: true}}}, secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("TLS without a user: %+v", r)
	}
	plainOnly := serveFake(t, myFake{plugin: myNativePassword, password: "s3cret"}.serve)
	wantReason(t, "TLS not offered", runService(t, tp, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), plainOnly), ReasonTLS)
	wantReason(t, "untrusted", runService(t, p, login(SQLModule{ServiceTLS: ServiceTLS{TLS: true}}), secure), ReasonTLS)
	unknown := serveFake(t, myFake{plugin: myCachingSHA2, switchTo: "auth_gssapi_client", password: "s3cret"}.serve)
	wantReason(t, "an unknown plugin", runService(t, p, login(SQLModule{}), unknown), ReasonAuth)
}

// ---- mongodb

func bsonElem(typ byte, name string, payload []byte) []byte {
	return append(append(append([]byte{typ}, name...), 0), payload...)
}

func bsonDouble(name string, v float64) []byte {
	return bsonElem(0x01, name, binary.LittleEndian.AppendUint64(nil, math.Float64bits(v)))
}

func bsonBool(name string, v bool) []byte {
	b := byte(0)
	if v {
		b = 1
	}
	return bsonElem(0x08, name, []byte{b})
}

func fakeMongo(answer func(cmd bsonDoc) []byte) func(net.Conn) {
	return func(c net.Conn) {
		for {
			var h [16]byte
			if _, err := io.ReadFull(c, h[:]); err != nil {
				return
			}
			rest := make([]byte, binary.LittleEndian.Uint32(h[:])-16)
			if _, err := io.ReadFull(c, rest); err != nil {
				return
			}
			cmd, err := parseBSON(rest[5:])
			if err != nil {
				return
			}
			doc := answer(cmd)
			out := binary.LittleEndian.AppendUint32(nil, uint32(16+5+len(doc)))
			out = binary.LittleEndian.AppendUint32(out, 7)
			out = append(out, h[4:8]...)
			out = binary.LittleEndian.AppendUint32(out, opMsg)
			out = append(binary.LittleEndian.AppendUint32(out, 0), 0)
			_, _ = c.Write(append(out, doc...))
		}
	}
}

func TestMongoDB(t *testing.T) {
	topology := bsonDocument(bsonElem(0x07, "processId", make([]byte, 12)), bsonElem(0x12, "counter", make([]byte, 8)))
	hosts := bsonDocument(bsonString("0", "db1.example.com:27017"), bsonString("1", "db2.example.com:27017"))
	primary := func(isPrimary bool) func(bsonDoc) []byte {
		return func(cmd bsonDoc) []byte {
			if cmd.num("hello") != 1 || cmd.str("$db") != "admin" {
				return bsonDocument(bsonDouble("ok", 0), bsonString("errmsg", "unexpected command"))
			}
			return bsonDocument(bsonBool("isWritablePrimary", isPrimary), bsonElem(0x03, "topologyVersion", topology),
				bsonElem(0x04, "hosts", hosts), bsonString("setName", "rs0"), bsonElem(0x09, "localTime", make([]byte, 8)),
				bsonElem(0x0b, "re", []byte("a.*\x00i\x00")), bsonElem(0x0a, "nothing", nil), bsonInt32("maxWireVersion", 21),
				bsonElem(0x05, "bin", append(binary.LittleEndian.AppendUint32(nil, 3), 0, 1, 2, 3)), bsonDouble("ok", 1))
		}
	}
	p := &Prober{}
	wantReason(t, "primary", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, serveFake(t, fakeMongo(primary(true)))), "")
	secondary := serveFake(t, fakeMongo(primary(false)))
	wantReason(t, "secondary", runService(t, p, Module{Prober: "mongodb"}, secondary), "")
	wantReason(t, "secondary, primary required", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, secondary), ReasonBanner)
	old := serveFake(t, fakeMongo(func(cmd bsonDoc) []byte {
		if cmd.num("isMaster") == 1 {
			return bsonDocument(bsonBool("ismaster", true), bsonInt32("ok", 1))
		}
		return bsonDocument(bsonDouble("ok", 0), bsonString("errmsg", "no such command: 'hello'"), bsonInt32("code", 59))
	}))
	wantReason(t, "isMaster", runService(t, p, Module{Prober: "mongodb", MongoDB: MongoDBModule{RequirePrimary: true}}, old), "")
	refusing := serveFake(t, fakeMongo(func(bsonDoc) []byte {
		return bsonDocument(bsonDouble("ok", 0), bsonString("errmsg", "command hello requires authentication"), bsonInt32("code", 13))
	}))
	wantReason(t, "unauthorised", runService(t, p, Module{Prober: "mongodb"}, refusing), ReasonAuth)
	broken := serveFake(t, fakeMongo(func(bsonDoc) []byte { return []byte{9, 0, 0, 0, 0x42, 'x', 0, 0, 0} }))
	wantReason(t, "unreadable BSON", runService(t, p, Module{Prober: "mongodb"}, broken), ReasonProtocol)

	cfg, pool := fakeTLS(t)
	secure := serveFake(t, func(c net.Conn) {
		tc := tls.Server(c, cfg)
		if tc.Handshake() == nil {
			fakeMongo(primary(true))(tc)
		}
	})
	if r := runService(t, &Prober{RootCAs: pool}, Module{Prober: "mongodb", MongoDB: MongoDBModule{ServiceTLS: ServiceTLS{TLS: true}}}, secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
}

// ---- mqtt

func fakeMQTT(user, password string, refuse byte) func(net.Conn) {
	return func(c net.Conn) {
		rd := bufio.NewReader(c)
		if b, _ := rd.ReadByte(); b != 0x10 {
			return
		}
		n, mul := 0, 1
		for {
			b, err := rd.ReadByte()
			if err != nil {
				return
			}
			n += int(b&0x7f) * mul
			mul *= 128
			if b&0x80 == 0 {
				break
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(rd, body); err != nil {
			return
		}
		str := func() string {
			l := int(binary.BigEndian.Uint16(body))
			s := string(body[2 : 2+l])
			body = body[2+l:]
			return s
		}
		if str() != "MQTT" || body[0] != 4 {
			_, _ = c.Write([]byte{0x20, 2, 0, 1})
			return
		}
		flags := body[1]
		body = body[4:]
		if !strings.HasPrefix(str(), "beacon-probe-") {
			_, _ = c.Write([]byte{0x20, 2, 0, 2})
			return
		}
		var u, pw string
		if flags&0x80 != 0 {
			u = str()
		}
		if flags&0x40 != 0 {
			pw = str()
		}
		code := refuse
		if code == 0 && (u != user || pw != password) {
			code = 4
		}
		_, _ = c.Write([]byte{0x20, 2, 0, code})
		_, _ = io.Copy(io.Discard, rd)
	}
}

func TestMQTT(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	wantReason(t, "anonymous", runService(t, p, Module{Prober: "mqtt"}, serveFake(t, fakeMQTT("", "", 0))), "")
	locked := serveFake(t, fakeMQTT("probe", "s3cret", 0))
	wantReason(t, "credentials", runService(t, p, Module{Prober: "mqtt", MQTT: MQTTModule{Username: "probe", PasswordFile: "pw"}}, locked), "")
	wantReason(t, "anonymous refused", runService(t, p, Module{Prober: "mqtt"}, locked), ReasonAuth)
	wantReason(t, "not authorised", runService(t, p, Module{Prober: "mqtt"}, serveFake(t, fakeMQTT("", "", 5))), ReasonAuth)
	wantReason(t, "unavailable", runService(t, p, Module{Prober: "mqtt"}, serveFake(t, fakeMQTT("", "", 3))), ReasonBanner)
	bad := Module{Prober: "mqtt", MQTT: MQTTModule{PasswordFile: "pw"}}
	if bad.check() == nil {
		t.Error("a password without a user")
	}
	if c := mqttConnect("u", strings.Repeat("x", 200), true); len(c) != 1+2+242 || c[1] != 242%128+0x80 || c[2] != 1 {
		t.Error("a remaining length over 127 takes two bytes")
	}

	cfg, pool := fakeTLS(t)
	secure := serveFake(t, func(c net.Conn) {
		tc := tls.Server(c, cfg)
		if tc.Handshake() == nil {
			fakeMQTT("", "", 0)(tc)
		}
	})
	if r := runService(t, &Prober{RootCAs: pool}, Module{Prober: "mqtt", MQTT: MQTTModule{ServiceTLS: ServiceTLS{TLS: true}}}, secure); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
}

// ---- smtp

func fakeSMTP(greeting string, tlsCfg *tls.Config, implicit bool) func(net.Conn) {
	return func(c net.Conn) {
		conn := c
		if implicit {
			tc := tls.Server(c, tlsCfg)
			if tc.Handshake() != nil {
				return
			}
			conn = tc
		}
		rd := bufio.NewReader(conn)
		_, _ = io.WriteString(conn, greeting)
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			switch cmd := strings.ToUpper(strings.Fields(line + " x")[0]); {
			case cmd == "EHLO" && tlsCfg != nil && !implicit && conn == c:
				_, _ = io.WriteString(conn, "250-mail.example.com\r\n250-PIPELINING\r\n250-STARTTLS\r\n250 8BITMIME\r\n")
			case cmd == "EHLO":
				_, _ = io.WriteString(conn, "250-mail.example.com\r\n250 8BITMIME\r\n")
			case cmd == "STARTTLS":
				_, _ = io.WriteString(conn, "220 2.0.0 Ready to start TLS\r\n")
				tc := tls.Server(c, tlsCfg)
				if tc.Handshake() != nil {
					return
				}
				conn, rd = tc, bufio.NewReader(tc)
			case cmd == "QUIT":
				_, _ = io.WriteString(conn, "221 2.0.0 Bye\r\n")
				return
			default:
				_, _ = io.WriteString(conn, "502 5.5.2 Error: command not recognized\r\n")
			}
		}
	}
}

func TestSMTP(t *testing.T) {
	p := &Prober{}
	cfg, pool := fakeTLS(t)
	tp := &Prober{RootCAs: pool}
	plain := serveFake(t, fakeSMTP("220-mail.example.com ESMTP\r\n220 ready\r\n", nil, false))
	wantReason(t, "plain", runService(t, p, Module{Prober: "smtp"}, plain), "")
	wantReason(t, "STARTTLS not offered", runService(t, tp, Module{Prober: "smtp", SMTP: SMTPModule{StartTLS: true}}, plain), ReasonTLS)
	busy := serveFake(t, fakeSMTP("421 4.3.2 Service not available\r\n", nil, false))
	wantReason(t, "421", runService(t, p, Module{Prober: "smtp"}, busy), ReasonBanner)

	starttls := serveFake(t, fakeSMTP("220 mail.example.com ESMTP\r\n", cfg, false))
	if r := runService(t, tp, Module{Prober: "smtp", SMTP: SMTPModule{StartTLS: true}}, starttls); !r.Success || !hasCertExpiry(r) {
		t.Errorf("starttls: %+v", r)
	}
	wantReason(t, "STARTTLS untrusted", runService(t, p, Module{Prober: "smtp", SMTP: SMTPModule{StartTLS: true}}, starttls), ReasonTLS)
	implicit := serveFake(t, fakeSMTP("220 mail.example.com ESMTP\r\n", cfg, true))
	if r := runService(t, tp, Module{Prober: "smtp", SMTP: SMTPModule{ServiceTLS: ServiceTLS{TLS: true}}}, implicit); !r.Success || !hasCertExpiry(r) {
		t.Errorf("implicit tls: %+v", r)
	}
	both := Module{Prober: "smtp", SMTP: SMTPModule{StartTLS: true, ServiceTLS: ServiceTLS{TLS: true}}}
	if both.check() == nil {
		t.Error("starttls and tls together")
	}
}

// fakeMQTTPublish is a broker that takes any CONNECT, answers a SUBSCRIBE (refusing it when refuse is
// set) and then publishes payload with the QoS given, unless payload is nil.
func fakeMQTTPublish(payload []byte, qos byte, refuse bool) func(net.Conn) {
	return func(c net.Conn) {
		rd := bufio.NewReader(c)
		read := func() (byte, []byte) {
			kind, err := rd.ReadByte()
			if err != nil {
				return 0, nil
			}
			n, mul := 0, 1
			for {
				b, err := rd.ReadByte()
				if err != nil {
					return 0, nil
				}
				n += int(b&0x7f) * mul
				mul *= 128
				if b&0x80 == 0 {
					break
				}
			}
			body := make([]byte, n)
			_, _ = io.ReadFull(rd, body)
			return kind, body
		}
		if kind, _ := read(); kind != 0x10 {
			return
		}
		_, _ = c.Write([]byte{0x20, 2, 0, 0})
		kind, sub := read()
		if kind != 0x82 || len(sub) < 5 {
			return
		}
		code := byte(0)
		if refuse {
			code = 0x80
		}
		_, _ = c.Write([]byte{0x90, 3, sub[0], sub[1], code})
		if payload != nil && !refuse {
			topic := "status/web"
			body := binary.BigEndian.AppendUint16(nil, uint16(len(topic)))
			body = append(body, topic...)
			if qos > 0 {
				body = append(body, 0, 7)
			}
			body = append(body, payload...)
			_, _ = c.Write(append(append([]byte{0x30 | qos<<1}, mqttLength(len(body))...), body...))
		}
		_, _ = io.Copy(io.Discard, rd)
	}
}

// TestMQTTMessage: with a topic the probe subscribes and checks the first message with a keyword or a
// JSON query (QoS 0 or 1), fails a refused subscription as auth, and a topic that stays silent as a
// timeout. Such a module is of the fifth protocol, and a check without a topic is a mistake.
func TestMQTTMessage(t *testing.T) {
	p := &Prober{}
	mod := func(m MQTTModule) Module {
		return Module{Prober: "mqtt", Timeout: Duration(500 * time.Millisecond), MQTT: m}
	}
	on := serveFake(t, fakeMQTTPublish([]byte(`{"state":"on","load":0.4}`), 0, false))
	wantReason(t, "the keyword", runService(t, p, mod(MQTTModule{Topic: "status/#", Keyword: `"on"`}), on), "")
	wantReason(t, "no keyword", runService(t, p, mod(MQTTModule{Topic: "status/#", Keyword: "off"}), on), ReasonKeyword)
	wantReason(t, "a JSON query", runService(t, p, mod(MQTTModule{Topic: "status/web", JSONQuery: &JSONQuery{Path: "state", Value: "on"}}), on), "")
	wantReason(t, "a JSON query that does not hold", runService(t, p, mod(MQTTModule{Topic: "status/web", JSONQuery: &JSONQuery{Path: "load", Operator: "<", Value: "0.1"}}), on), ReasonJSON)
	qos1 := serveFake(t, fakeMQTTPublish([]byte("ready"), 1, false))
	wantReason(t, "QoS 1", runService(t, p, mod(MQTTModule{Topic: "status/web", Keyword: "ready"}), qos1), "")
	wantReason(t, "any message", runService(t, p, mod(MQTTModule{Topic: "status/web"}), qos1), "")
	wantReason(t, "a refused subscription", runService(t, p, mod(MQTTModule{Topic: "secret/#"}), serveFake(t, fakeMQTTPublish(nil, 0, true))), ReasonAuth)
	wantReason(t, "silence", runService(t, p, mod(MQTTModule{Topic: "status/web"}), serveFake(t, fakeMQTTPublish(nil, 0, false))), ReasonTimeout)

	if m := mod(MQTTModule{Topic: "status/web"}); m.Protocol() != 5 {
		t.Errorf("a topic is of protocol %d", m.Protocol())
	}
	if m := mod(MQTTModule{}); m.Protocol() != 3 {
		t.Errorf("a connection only is of protocol %d", m.Protocol())
	}
	if m := mod(MQTTModule{Keyword: "x"}); m.check() == nil {
		t.Error("a keyword without a topic")
	}
}
