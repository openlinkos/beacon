package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/openlinkos/beacon/internal/tds"
)

// ---- sqlserver

// tdsFake is a SQL Server as far as the probe goes: PRELOGIN with its encryption, the TLS handshake
// inside TDS, LOGIN7 for the user probe, and batches answered by what they ask.
type tdsFake struct {
	encrypt  byte        // the server's encryption: off (it can encrypt), not supported, or required
	tls      *tls.Config // its certificate, when it can encrypt
	password string
	size     int // the packet size it chooses, when not 4096
}

func (f tdsFake) serve(c net.Conn) {
	rd := bufio.NewReader(c)
	srv := &tds.Conn{W: c, R: rd, Size: tds.PacketSize}
	pre, err := srv.Read(tds.TypePrelogin)
	if err != nil {
		return
	}
	opts, err := tds.PreloginOptions(pre)
	if err != nil || len(opts[0x01]) != 1 {
		return
	}
	ask, reply := opts[0x01][0], f.encrypt
	if ask == tds.EncryptOn && f.encrypt != tds.EncryptNotSup {
		reply = tds.EncryptOn
	}
	if srv.Send(tds.TypeReply, tds.PreloginBody(reply)) != nil {
		return
	}
	mode, err := tds.Settle(ask, reply)
	if err != nil {
		return
	}
	if mode != tds.Plain {
		tc, err := tds.Handshake(context.Background(), c, rd, false, f.tls)
		if err != nil {
			return
		}
		srv.W, srv.R = tc, tc
	}
	login, err := srv.Read(tds.TypeLogin7)
	if err != nil {
		return
	}
	if mode == tds.LoginOnly {
		srv.W, srv.R = c, rd
	}
	user, password, database := tdsFakeLogin(login)
	switch {
	case user != "probe" || password != f.password:
		_ = srv.Send(tds.TypeReply, tdsJoin(tdsErr(18456, "Login failed for user '"+user+"'."), tdsDone(2)))
		return
	case database == "missing":
		_ = srv.Send(tds.TypeReply, tdsJoin(tdsErr(4060, `Cannot open database "missing" requested by the login. The login failed.`),
			tdsErr(18456, "Login failed for user 'probe'."), tdsDone(2)))
		return
	}
	size := f.size
	if size == 0 {
		size = tds.PacketSize
	}
	_ = srv.Send(tds.TypeReply, tdsJoin(tdsEnvPacketSize(size), tdsTok(0xab, tdsErrBody(5701, "Changed database context to 'master'.")),
		tdsLoginAck(), tdsDone(0)))
	for {
		batch, err := srv.Read(tds.TypeBatch)
		if err != nil || len(batch) < 22 {
			return
		}
		_ = srv.Send(tds.TypeReply, tdsFakeAnswer(tds.FromUCS2(batch[22:])))
	}
}

// tdsFakeLogin reads the user, the password (undoing its obfuscation) and the database of a LOGIN7.
func tdsFakeLogin(b []byte) (user, password, database string) {
	field := func(i int) []byte {
		off, n := binary.LittleEndian.Uint16(b[36+4*i:]), binary.LittleEndian.Uint16(b[38+4*i:])
		return b[off : int(off)+2*int(n)]
	}
	pw := append([]byte(nil), field(2)...)
	for i, c := range pw {
		c ^= 0xa5
		pw[i] = c<<4 | c>>4
	}
	return tds.FromUCS2(field(1)), tds.FromUCS2(pw), tds.FromUCS2(field(8))
}

// tdsFakeAnswer answers a batch by what it asks.
func tdsFakeAnswer(q string) []byte {
	intn := []byte{0x26, 4}
	nvarchar := []byte{0xe7, 0x40, 0x1f, 0x09, 0x04, 0xd0, 0x00, 0x34}
	row := func(b ...byte) []byte { return append([]byte{0xd1}, b...) }
	intRow := func(v int32) []byte { return row(binary.LittleEndian.AppendUint32([]byte{4}, uint32(v))...) }
	switch {
	case q == "SELECT 1", strings.HasPrefix(q, "SELECT 1 --"):
		return tdsJoin(tdsCols(intn), intRow(1), tdsDone(0x10))
	case q == "SELECT N'ok'":
		s := tds.UCS2("ok")
		return tdsJoin(tdsCols(nvarchar, intn), row(append(binary.LittleEndian.AppendUint16(nil, uint16(len(s))), s...)...),
			intRow(2), tdsDone(0x10))
	case q == "SELECT price":
		return tdsJoin(tdsCols([]byte{0x6a, 5, 10, 2}), row(5, 1, 0x39, 0x30, 0, 0), tdsDone(0x10)) // 123.45
	case q == "SELECT -0.05":
		return tdsJoin(tdsCols([]byte{0x6a, 5, 10, 2}), row(5, 0, 5, 0, 0, 0), tdsDone(0x10))
	case q == "SELECT note":
		s := tds.UCS2("a long note")
		plp := binary.LittleEndian.AppendUint64(nil, uint64(len(s)))
		plp = binary.LittleEndian.AppendUint32(plp, 4)
		plp = append(plp, s[:4]...)
		plp = binary.LittleEndian.AppendUint32(plp, uint32(len(s)-4))
		plp = append(plp, s[4:]...)
		plp = binary.LittleEndian.AppendUint32(plp, 0)
		return tdsJoin(tdsCols([]byte{0xe7, 0xff, 0xff, 0x09, 0x04, 0xd0, 0x00, 0x34}), row(plp...), tdsDone(0x10))
	case q == "SELECT NULL, 1":
		return tdsJoin(tdsCols(intn, intn), []byte{0xd2, 0x01, 4, 1, 0, 0, 0}, tdsDone(0x10))
	case q == "SELECT GETDATE()":
		return tdsJoin(tdsCols([]byte{0x3d}), row(make([]byte, 8)...), tdsDone(0x10))
	case q == "UPDATE jobs SET seen = 1":
		return tdsDone(0x10)
	case q == "SELECT 1/0":
		return tdsJoin(tdsCols(intn), tdsErr(8134, "Divide by zero error encountered."), tdsDone(2))
	case q == "SELECT secret FROM vault":
		return tdsJoin(tdsErr(229, "The SELECT permission was denied on the object 'vault'."), tdsDone(2))
	}
	return tdsJoin(tdsErr(102, "Incorrect syntax near '"+q+"'."), tdsDone(2))
}

func tdsJoin(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func tdsTok(kind byte, body []byte) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{kind}, uint16(len(body))), body...)
}

func tdsBVarchar(s string) []byte {
	return append([]byte{byte(len(utf16.Encode([]rune(s))))}, tds.UCS2(s)...)
}

func tdsErrBody(number int32, msg string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(number))
	b = append(b, 1, 14)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(utf16.Encode([]rune(msg)))))
	b = append(b, tds.UCS2(msg)...)
	b = append(b, tdsBVarchar("fake")...)
	b = append(b, tdsBVarchar("")...)
	return binary.LittleEndian.AppendUint32(b, 1)
}

func tdsErr(number int32, msg string) []byte { return tdsTok(0xaa, tdsErrBody(number, msg)) }

func tdsDone(status uint16) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0xfd}, status)
	b = binary.LittleEndian.AppendUint16(b, 0xc1)
	return binary.LittleEndian.AppendUint64(b, 1)
}

func tdsLoginAck() []byte {
	b := []byte{1, 0x74, 0x00, 0x00, 0x04}
	b = append(b, tdsBVarchar("Microsoft SQL Server")...)
	return tdsTok(0xad, append(b, 16, 0, 0x03, 0xe8))
}

func tdsEnvPacketSize(size int) []byte {
	b := append([]byte{4}, tdsBVarchar(strconv.Itoa(size))...)
	return tdsTok(0xe3, append(b, tdsBVarchar("4096")...))
}

// tdsCols is COLMETADATA for columns of the type infos, without names.
func tdsCols(types ...[]byte) []byte {
	b := binary.LittleEndian.AppendUint16([]byte{0x81}, uint16(len(types)))
	for _, ti := range types {
		b = binary.LittleEndian.AppendUint32(b, 0) // user type
		b = binary.LittleEndian.AppendUint16(b, 1) // nullable
		b = append(append(b, ti...), 0)            // no name
	}
	return b
}

func TestSQLServer(t *testing.T) {
	cfg, pool := fakeTLS(t)
	dir := secretsWith(t, "s3cret")
	p := &Prober{SecretsDir: dir, RootCAs: pool}
	off := serveFake(t, tdsFake{encrypt: tds.EncryptOff, tls: cfg, password: "s3cret"}.serve)
	notSup := serveFake(t, tdsFake{encrypt: tds.EncryptNotSup, password: "s3cret"}.serve)
	req := serveFake(t, tdsFake{encrypt: tds.EncryptReq, tls: cfg, password: "s3cret", size: 512}.serve)
	login := func(query, expect string) Module {
		return Module{Prober: "sqlserver", SQLServer: SQLModule{Username: "probe", PasswordFile: "pw", Database: "shop", Query: query, Expect: expect}}
	}
	withTLS := func(m Module, insecure bool) Module {
		m.SQLServer.TLS = true
		if insecure {
			m.SQLServer.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
		}
		return m
	}

	// PRELOGIN alone, whatever the server's encryption
	for name, addr := range map[string]string{"off": off, "not supported": notSup, "required": req} {
		wantReason(t, "greeting, encryption "+name, runService(t, &Prober{}, Module{Prober: "sqlserver"}, addr), "")
	}
	// signed in: in plain, with LOGIN7 alone inside TLS (the self-signed certificate not checked), and
	// with all of it encrypted because the server requires it (in packets of the size it chose)
	for name, addr := range map[string]string{"plain": notSup, "login only": off, "required": req} {
		r := runService(t, &Prober{SecretsDir: dir}, login("", ""), addr)
		wantReason(t, "sign-in, "+name, r, "")
		if hasCertExpiry(r) {
			t.Errorf("%s: the expiry of a certificate the probe did not check", name)
		}
		wantReason(t, "query, "+name, runService(t, &Prober{SecretsDir: dir}, login("SELECT 1", "1"), addr), "")
		long := "SELECT 1 --" + strings.Repeat("x", 3000)
		wantReason(t, "a query of several packets, "+name, runService(t, &Prober{SecretsDir: dir}, login(long, "1"), addr), "")
	}
	// tls asked for: the whole connection encrypted, the certificate checked and its expiry noted
	r := runService(t, p, withTLS(login("SELECT N'ok'", "ok"), false), off)
	if !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}
	if r := runService(t, p, withTLS(Module{Prober: "sqlserver"}, false), off); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls without a user: %+v", r)
	}
	wantReason(t, "untrusted", runService(t, &Prober{SecretsDir: dir}, withTLS(login("", ""), false), off), ReasonTLS)
	wantReason(t, "untrusted, accepted", runService(t, &Prober{SecretsDir: dir}, withTLS(login("", ""), true), off), "")
	wantReason(t, "tls of a server that cannot", runService(t, p, withTLS(login("", ""), false), notSup), ReasonTLS)
	wantReason(t, "tls of a server that cannot, no user", runService(t, p, withTLS(Module{Prober: "sqlserver"}, false), notSup), ReasonTLS)

	// values: numbers, text, decimals, chunks, NULL; and the expected value
	for query, want := range map[string]string{"SELECT price": "123.45", "SELECT -0.05": "-0.05", "SELECT note": "a long note",
		"SELECT NULL, 1": "", "SELECT N'ok'": "ok"} {
		m := login(query, want)
		if want == "" {
			m.SQLServer.Expect = "x"
			wantReason(t, query+" is NULL", runService(t, p, m, notSup), ReasonBanner)
			continue
		}
		wantReason(t, query, runService(t, p, m, notSup), "")
	}
	wantReason(t, "expected 1 alone", runService(t, p, login("", "1"), notSup), "")
	wantReason(t, "another value", runService(t, p, login("SELECT 1", "2"), notSup), ReasonBanner)
	wantReason(t, "no row", runService(t, p, login("UPDATE jobs SET seen = 1", "1"), notSup), ReasonBanner)
	wantReason(t, "no row asked", runService(t, p, login("UPDATE jobs SET seen = 1", ""), notSup), "")
	wantReason(t, "query error", runService(t, p, login("SELECT 1/0", ""), notSup), ReasonBanner)
	wantReason(t, "syntax", runService(t, p, login("SELEC 1", ""), notSup), ReasonBanner)
	wantReason(t, "permission", runService(t, p, login("SELECT secret FROM vault", ""), notSup), ReasonAuth)
	wantReason(t, "a type not read, compared", runService(t, p, login("SELECT GETDATE()", "x"), notSup), ReasonProtocol)
	wantReason(t, "a type not read, not compared", runService(t, p, login("SELECT GETDATE()", ""), notSup), "")

	// refused: the password, the user, the database
	wrong := &Prober{SecretsDir: secretsWith(t, "hunter2")}
	for name, addr := range map[string]string{"plain": notSup, "login only": off, "required": req} {
		r := runService(t, wrong, login("", ""), addr)
		wantReason(t, "wrong password, "+name, r, ReasonAuth)
		if strings.Contains(r.Detail, "hunter2") {
			t.Errorf("the password is in the failure: %s", r.Detail)
		}
	}
	other := login("", "")
	other.SQLServer.Username = "other"
	wantReason(t, "wrong user", runService(t, p, other, notSup), ReasonAuth)
	missing := login("", "")
	missing.SQLServer.Database = "missing"
	wantReason(t, "a database that cannot be opened", runService(t, p, missing, notSup), ReasonBanner)
	path := login("", "")
	path.SQLServer.PasswordFile = "../pw"
	wantReason(t, "a secret with a path", runService(t, p, path, notSup), ReasonConfig)

	// what is not SQL Server, or not there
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
	for _, m := range []Module{{Prober: "sqlserver"}, login("SELECT 1", "1")} {
		wantReason(t, "closed", runService(t, p, m, closed), ReasonConnect)
		wantReason(t, "http", runService(t, p, m, httpish), ReasonProtocol)
		m.Timeout = Duration(300 * time.Millisecond)
		wantReason(t, "silent", runService(t, p, m, silent), ReasonTimeout)
	}
	// a server that stops answering during the TLS handshake
	stalls := serveFake(t, func(c net.Conn) {
		srv := &tds.Conn{W: c, R: bufio.NewReader(c), Size: tds.PacketSize}
		if _, err := srv.Read(tds.TypePrelogin); err == nil {
			_ = srv.Send(tds.TypeReply, tds.PreloginBody(tds.EncryptReq))
			_, _ = io.Copy(io.Discard, c)
		}
	})
	m := login("", "")
	m.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "stalled handshake", runService(t, p, m, stalls), ReasonTimeout)
}

// The pieces: the module's checks, LOGIN7's obfuscation and decimals.
func TestSQLServerPieces(t *testing.T) {
	for _, m := range []Module{
		{Prober: "sqlserver", SQLServer: SQLModule{Query: "SELECT 1"}},
		{Prober: "sqlserver", SQLServer: SQLModule{PasswordFile: "pw"}},
		{Prober: "sqlserver", SQLServer: SQLModule{Username: "a\x00b"}},
	} {
		if err := m.check(); err == nil || !strings.Contains(err.Error(), "sqlserver") {
			t.Errorf("%+v: %v", m.SQLServer, err)
		}
	}
	b := tds.Login("beacon-probe", "probe", "pä55", "shop", "db.example.com")
	if user, pw, db := tdsFakeLogin(b); user != "probe" || pw != "pä55" || db != "shop" || int(binary.LittleEndian.Uint32(b)) != len(b) {
		t.Errorf("LOGIN7: %q %q %q", user, pw, db)
	}
	if strings.Contains(string(b), string(tds.UCS2("pä55"))) {
		t.Error("the password is in LOGIN7 as it is")
	}
	for in, want := range map[string]string{"\x01\x39\x30\x00\x00": "123.45", "\x00\x05\x00\x00\x00": "-0.05", "\x01\x07": "0.07"} {
		if got := tds.Decimal([]byte(in), 2); got != want {
			t.Errorf("decimal %x: %s, want %s", in, got, want)
		}
	}
	if got := tds.Decimal([]byte{1, 42}, 0); got != "42" {
		t.Errorf("decimal without a scale: %s", got)
	}
	if _, err := tds.PreloginEncryption([]byte{0x01, 0x00, 0x06}); err == nil {
		t.Error("a PRELOGIN answer cut short")
	}
	if _, err := tds.Settle(tds.EncryptOff, 7); err == nil {
		t.Error("an encryption PRELOGIN does not define")
	}
}
