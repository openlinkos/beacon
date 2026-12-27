package sshgate

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// ---- a database server for the tests, and a client through the channel

// fakeDB is a database server for the tests, speaking just enough of a protocol: hello does its part of
// the start (a greeting, an answer to a request for encryption), then it reads everything the client
// sends until the client closes its side, and answers with reply. got and sent are what it read and
// wrote, per connection.
type fakeDB struct {
	port int
	got  chan []byte
	sent chan []byte
}

func startFakeDB(t *testing.T, hello func(r io.Reader, w io.Writer) error, reply []byte) *fakeDB {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f := &fakeDB{port: ln.Addr().(*net.TCPAddr).Port, got: make(chan []byte, 4), sent: make(chan []byte, 4)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var in, out bytes.Buffer
				r, w := io.TeeReader(c, &in), io.MultiWriter(c, &out)
				if hello != nil {
					_ = hello(r, w)
				}
				_, _ = io.Copy(io.Discard, r)
				_, _ = w.Write(reply)
				f.got <- in.Bytes()
				f.sent <- out.Bytes()
			}()
		}
	}()
	return f
}

// declare makes port a database of kind on the test machine.
func (e *env) declare(t *testing.T, port int, kind string) {
	t.Helper()
	m, _ := e.st.Machine("box")
	m.Databases = append(m.Databases, store.MachineDatabase{Port: port, Kind: kind})
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
}

// talk forwards a port through the channel to the fake server, as ssh -L does, and has client talk to
// it; then it closes its side and reads what is left. It returns what the client sent and got.
func (e *env) talk(t *testing.T, port int, client func(r io.Reader, w io.Writer)) ([]byte, []byte) {
	t.Helper()
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	conn, err := cl.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var in, out bytes.Buffer
	r, w := io.TeeReader(conn, &in), io.MultiWriter(conn, &out)
	client(r, w)
	if err := conn.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		t.Fatal(err)
	}
	return out.Bytes(), in.Bytes()
}

// same checks that each side got exactly what the other sent.
func (f *fakeDB) same(t *testing.T, sent, got []byte) {
	t.Helper()
	select {
	case server := <-f.got:
		if !bytes.Equal(server, sent) {
			t.Errorf("the server got %d bytes, not the %d the client sent", len(server), len(sent))
		}
	case <-time.After(testWait):
		t.Fatal("the server never finished")
	}
	if server := <-f.sent; !bytes.Equal(server, got) {
		t.Errorf("the client got %d bytes, not the %d the server sent", len(got), len(server))
	}
}

// forwardRecord waits for the forward to port to end and returns its record.
func (e *env) forwardRecord(t *testing.T, port int) store.SessionRecord {
	t.Helper()
	target := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(testWait)
	for {
		got := e.st.Sessions(10, func(r store.SessionRecord) bool {
			return r.Kind == "forward" && r.Command == target && !r.Ended.IsZero()
		})
		if len(got) == 1 {
			return got[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no ended forward to %s", target)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// statements are the SQL command records of a session, oldest first.
func (e *env) statements(t *testing.T, session string) []store.CommandRecord {
	t.Helper()
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Kind: store.KindSQL, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.CommandRecord
	for i := len(recs) - 1; i >= 0; i-- {
		if recs[i].Session == session {
			out = append(out, recs[i])
		}
	}
	return out
}

// noSecrets checks that none of secrets is anywhere Beacon keeps things: its database file and every
// file beside it, and the recordings. A file that cannot be read proves nothing, and fails the test.
func (e *env) noSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	e.quiesce(t)
	database := false
	for _, root := range []string{filepath.Dir(e.dbPath), e.dir} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) || err == nil && (d.IsDir() || strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, ".lock")) {
				return nil // gone under the walk, or without content and locked, as Windows has it
			}
			if err != nil {
				return err
			}
			b, err := os.ReadFile(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			} else if err != nil {
				return err
			}
			database = database || path == e.dbPath && len(b) > 0
			for _, s := range secrets {
				if bytes.Contains(b, []byte(s)) {
					t.Errorf("%s holds %q", path, s)
				}
			}
			return nil
		})
		if err != nil {
			t.Errorf("what is in %s: %v", root, err)
		}
	}
	if !database {
		t.Errorf("the database %s was not read", e.dbPath)
	}
}

// paced writes a large message: its start, then, after a pause in which the inspector reads that start
// (what a busy machine's scheduler might otherwise put off until its queue were full), the rest.
func paced(w io.Writer, b []byte) {
	n := min(len(b), 16<<10)
	_, _ = w.Write(b[:n])
	time.Sleep(100 * time.Millisecond)
	_, _ = w.Write(b[n:])
}

// noise is n bytes that are no protocol, the same each run.
func noise(n int, seed uint64) []byte {
	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	return b
}

// ---- PostgreSQL's messages

func pgMsg(typ byte, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	out := []byte{typ, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(out[1:], uint32(4+len(b)))
	return append(out, b...)
}

func cstr(s string) []byte { return append([]byte(s), 0) }

func be16(n int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(n)) }

func be32(n int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(n)) }

func pgStartup(params ...string) []byte {
	body := be32(196608) // 3.0
	for _, p := range params {
		body = append(body, cstr(p)...)
	}
	body = append(body, 0)
	return append(be32(4+len(body)), body...)
}

func pgRequest(code int) []byte { return append(be32(8), be32(code)...) }

// pgServer is a PostgreSQL server's hello: it answers each request for encryption with answer, and
// stops after the first answer that is not N (encryption starts) or at the startup message.
func pgServer(answer byte) func(io.Reader, io.Writer) error {
	return func(r io.Reader, w io.Writer) error {
		for {
			head := make([]byte, 8)
			if _, err := io.ReadFull(r, head); err != nil {
				return err
			}
			n, code := binary.BigEndian.Uint32(head), binary.BigEndian.Uint32(head[4:])
			if code != pgSSLRequest && code != pgGSSENCRequest {
				_, err := io.ReadFull(r, make([]byte, n-8))
				if err == nil {
					_, err = w.Write(pgMsg('R', be32(0))) // AuthenticationOk
				}
				return err
			}
			if _, err := w.Write([]byte{answer}); err != nil || answer != 'N' {
				return err
			}
		}
	}
}

func TestForwardRecordsPostgres(t *testing.T) {
	t.Parallel()
	e := setup(t)
	reply := append(pgMsg('Z', []byte{'I'}), noise(200<<10, 1)...)
	f := startFakeDB(t, pgServer('N'), reply)
	e.declare(t, f.port, store.DatabasePostgres)

	sent, got := e.talk(t, f.port, func(r io.Reader, w io.Writer) {
		_, _ = w.Write(pgRequest(pgSSLRequest)) // asks for TLS; the server says N
		answer := make([]byte, 1)
		if _, err := io.ReadFull(r, answer); err != nil || answer[0] != 'N' {
			t.Errorf("answer to SSLRequest: %q %v", answer, err)
		}
		var b bytes.Buffer
		b.Write(pgStartup("user", "app", "database", "appdb", "application_name", "psql"))
		b.Write(pgMsg('p', cstr("hunter2-secret")))
		b.Write(pgMsg('Q', cstr("SELECT 1;")))
		b.Write(pgMsg('P', cstr("s1"), cstr("SELECT * FROM orders\n WHERE id = $1"), be16(0)))
		b.Write(pgMsg('B', cstr(""), cstr("s1"), be16(0), be16(1), be32(len("bind-secret-42")), []byte("bind-secret-42"), be16(0)))
		b.Write(pgMsg('E', cstr(""), be32(0)))
		b.Write(pgMsg('S'))
		b.Write(pgMsg('d', []byte("copy-data-secret\n")))
		b.Write(pgMsg('Q', cstr("ALTER ROLE app WITH PASSWORD 'pw-literal-secret'")))
		b.Write(pgMsg('Q', cstr("  ")))
		b.Write(pgMsg('X'))
		// in pieces of every size, as TCP may deliver them
		for p := b.Bytes(); len(p) > 0; {
			n := min(len(p), 1+len(p)%7)
			_, _ = w.Write(p[:n])
			p = p[n:]
		}
	})
	f.same(t, sent, got)

	rec := e.forwardRecord(t, f.port)
	want := store.ForwardDatabase{Kind: store.DatabasePostgres, User: "app", Name: "appdb", Statements: 3}
	if rec.Database == nil || *rec.Database != want {
		t.Fatalf("the forward's record: %+v", rec.Database)
	}
	stmts := e.statements(t, rec.ID)
	texts := []string{"SELECT 1;", "SELECT * FROM orders\n WHERE id = $1", "ALTER ROLE app WITH PASSWORD '***'"}
	if len(stmts) != len(texts) {
		t.Fatalf("statements: %+v", stmts)
	}
	for i, s := range stmts {
		if s.Command != texts[i] || s.Database != "appdb" || s.DatabaseUser != "app" || s.Kind != store.KindSQL ||
			s.Machine != "box" || s.Actor != "claude-code" || s.Session != rec.ID || s.Prepared != (i == 1) {
			t.Errorf("statement %d: %+v", i, s)
		}
	}
	// the session's own list, as the console's page asks for it
	alice := store.Principal{User: "alice", Scopes: []string{"sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	cmds, err := e.g.SessionCommands(context.Background(), alice, rec.ID)
	if err != nil || len(cmds) != 3 || cmds[0].Command != "SELECT 1;" || cmds[1].Kind != store.KindSQL || cmds[1].Database != "appdb" || !cmds[1].Prepared {
		t.Fatalf("the session's commands: %+v %v", cmds, err)
	}
	for i := range cmds {
		if cmds[i].Record != stmts[i].Seq {
			t.Errorf("statement %d names record %d, not %d", i, cmds[i].Record, stmts[i].Seq)
		}
	}
	// searched like any command
	if found, _, _ := e.st.CommandRecords(store.RecordFilter{Search: "FROM orders"}); len(found) != 1 || found[0].Kind != store.KindSQL {
		t.Errorf("search: %+v", found)
	}
	e.noSecrets(t, "hunter2-secret", "bind-secret-42", "pw-literal-secret", "copy-data-secret")
}

func TestForwardPostgresEncrypted(t *testing.T) {
	t.Parallel()
	e := setup(t)
	f := startFakeDB(t, pgServer('S'), noise(4<<10, 2))
	e.declare(t, f.port, store.DatabasePostgres)
	hello := append([]byte{0x16, 0x03, 0x01, 0x02, 0x00}, noise(512, 3)...) // a TLS ClientHello, as far as anyone can tell
	sent, got := e.talk(t, f.port, func(r io.Reader, w io.Writer) {
		_, _ = w.Write(pgRequest(pgSSLRequest))
		answer := make([]byte, 1)
		if _, err := io.ReadFull(r, answer); err != nil || answer[0] != 'S' {
			t.Errorf("answer to SSLRequest: %q %v", answer, err)
		}
		_, _ = w.Write(hello)
		_, _ = w.Write(pgMsg('Q', cstr("SELECT 'not in the clear'")))
	})
	f.same(t, sent, got)
	rec := e.forwardRecord(t, f.port)
	if d := rec.Database; d == nil || d.Unrecorded != store.UnrecordedEncrypted || d.Statements != 0 || d.Kind != store.DatabasePostgres {
		t.Fatalf("the forward's record: %+v", d)
	}
	if s := e.statements(t, rec.ID); len(s) != 0 {
		t.Fatalf("statements of an encrypted forward: %+v", s)
	}

	// PostgreSQL 17's direct TLS, without asking first
	f = startFakeDB(t, nil, nil)
	e.declare(t, f.port, store.DatabasePostgres)
	sent, got = e.talk(t, f.port, func(_ io.Reader, w io.Writer) { _, _ = w.Write(hello) })
	f.same(t, sent, got)
	if d := e.forwardRecord(t, f.port).Database; d == nil || d.Unrecorded != store.UnrecordedEncrypted {
		t.Fatalf("direct TLS: %+v", d)
	}
}

// Garbage stops the reading, never the forward, and a huge statement neither, which is recorded cut: the
// bytes on both sides stay the same.
func TestForwardPostgresGarbageAndHuge(t *testing.T) {
	t.Parallel()
	e := setup(t)
	reply := noise(300<<10, 4)

	garbage := startFakeDB(t, nil, reply)
	e.declare(t, garbage.port, store.DatabasePostgres)
	http := append([]byte("GET / HTTP/1.1\r\nHost: db.example.com\r\n\r\n"), noise(300<<10, 5)...)
	sent, got := e.talk(t, garbage.port, func(_ io.Reader, w io.Writer) { _, _ = w.Write(http) })
	garbage.same(t, sent, got)
	rec := e.forwardRecord(t, garbage.port)
	if d := rec.Database; d == nil || d.Unrecorded != store.UnrecordedUnknown || d.Statements != 0 {
		t.Fatalf("garbage: %+v", d)
	}

	huge := startFakeDB(t, pgServer('N'), reply)
	e.declare(t, huge.port, store.DatabasePostgres)
	big := "SELECT '" + strings.Repeat("x", 2<<20) + "'"
	sent, got = e.talk(t, huge.port, func(_ io.Reader, w io.Writer) {
		_, _ = w.Write(pgStartup("user", "app"))
		_, _ = w.Write(pgMsg('Q', cstr("SELECT 'before'")))
		paced(w, pgMsg('Q', cstr(big)))
		_, _ = w.Write(pgMsg('Q', cstr("SELECT 'after'")))
	})
	huge.same(t, sent, got)
	rec = e.forwardRecord(t, huge.port)
	if d := rec.Database; d == nil || d.Unrecorded != "" || d.Statements != 3 || d.Name != "app" {
		t.Fatalf("huge: %+v", d)
	}
	cut := fmt.Sprintf(" … [beacon: cut at 16 KiB of %d bytes]", len(big))
	if s := e.statements(t, rec.ID); len(s) != 3 || s[0].Command != "SELECT 'before'" || s[1].Command != big[:maxStatement]+cut || s[2].Command != "SELECT 'after'" {
		t.Fatalf("statements around a huge one: %.200v", s)
	}

	// a port that is not declared is relayed and not read at all
	plain := startFakeDB(t, nil, reply)
	sent, got = e.talk(t, plain.port, func(_ io.Reader, w io.Writer) { _, _ = w.Write(pgStartup("user", "app")) })
	plain.same(t, sent, got)
	if d := e.forwardRecord(t, plain.port).Database; d != nil {
		t.Fatalf("a forward to a port that is no database's: %+v", d)
	}
}

// ---- MySQL's packets

func myPacket(seq byte, payload ...[]byte) []byte {
	p := bytes.Join(payload, nil)
	n := len(p)
	return append([]byte{byte(n), byte(n >> 8), byte(n >> 16), seq}, p...)
}

func le32(n uint32) []byte { return binary.LittleEndian.AppendUint32(nil, n) }

// myGreetingPacket is a MySQL 8 server's Handshake v10 with capabilities caps.
func myGreetingPacket(caps uint32) []byte {
	var b bytes.Buffer
	b.WriteByte(10)
	b.Write(cstr("8.0.36"))
	b.Write(le32(42))         // thread
	b.WriteString("abcdefgh") // the challenge's first part
	b.WriteByte(0)            // filler
	b.Write([]byte{byte(caps), byte(caps >> 8)})
	b.WriteByte(0xff)     // character set
	b.Write([]byte{2, 0}) // status
	b.Write([]byte{byte(caps >> 16), byte(caps >> 24)})
	b.WriteByte(21)
	b.Write(make([]byte, 10))
	b.Write(cstr("ijklmnopqrst"))
	b.Write(cstr("caching_sha2_password"))
	return myPacket(0, b.Bytes())
}

const myCaps = myProtocol41 | mySecureConnection | myConnectWithDB | 1<<19 /* plugin auth */ | myQueryAttributes

// myLoginPacket is a client's HandshakeResponse41.
func myLoginPacket(caps uint32, user, auth, db string) []byte {
	var b bytes.Buffer
	b.Write(le32(caps))
	b.Write(le32(16 << 20))
	b.WriteByte(0xff)
	b.Write(make([]byte, 23))
	b.Write(cstr(user))
	b.WriteByte(byte(len(auth)))
	b.WriteString(auth)
	b.Write(cstr(db))
	b.Write(cstr("caching_sha2_password"))
	return myPacket(1, b.Bytes())
}

// myHello is a MySQL server's hello: its greeting.
func myHello(caps uint32) func(io.Reader, io.Writer) error {
	return func(_ io.Reader, w io.Writer) error {
		_, err := w.Write(myGreetingPacket(caps))
		return err
	}
}

// readMyPacket reads one MySQL packet.
func readMyPacket(t *testing.T, r io.Reader) []byte {
	t.Helper()
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil {
		t.Fatal(err)
	}
	p := make([]byte, le24(head))
	if _, err := io.ReadFull(r, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestForwardRecordsMySQL(t *testing.T) {
	t.Parallel()
	e := setup(t)
	reply := append(myPacket(2, []byte{0, 0, 0, 2, 0, 0, 0}), noise(200<<10, 6)...)
	f := startFakeDB(t, myHello(myCaps), reply)
	e.declare(t, f.port, store.DatabaseMySQL)

	sent, got := e.talk(t, f.port, func(r io.Reader, w io.Writer) {
		if g := readMyPacket(t, r); g[0] != 10 {
			t.Errorf("greeting: %q", g)
		}
		var b bytes.Buffer
		b.Write(myLoginPacket(myCaps, "app", "auth-secret-0123456789", "shop"))
		b.Write(myPacket(3, []byte("full-auth-secret\x00"))) // more of signing in, as caching_sha2_password asks
		b.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 1")))
		b.Write(myPacket(0, []byte{myInitDB}, []byte("billing")))
		b.Write(myPacket(0, []byte{myStmtPrepare}, []byte("SELECT name FROM customers WHERE id = ?")))
		b.Write(myPacket(0, []byte{0x17}, le32(1), []byte{0}, le32(1), []byte{0, 1, 0xfe, 0, 15}, []byte("exec-secret-777")))
		b.Write(myPacket(0, []byte{0x18}, le32(1), be16(0), []byte("long-data-secret")))
		// query attributes: one, a string, named traceid, then the statement
		b.Write(myPacket(0, []byte{myQuery, 1, 1, 0, 1, 0xfe, 0, 7}, []byte("traceid"), []byte{16}, []byte("attr-secret-9999"), []byte("SELECT 2")))
		b.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("CREATE USER 'u'@'%' IDENTIFIED BY 'mysql-pw-secret'")))
		b.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("USE `archive`")))
		b.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 3")))
		b.Write(myPacket(0, []byte{0x0e})) // ping
		b.Write(myPacket(0, []byte{0x01})) // quit
		for p := b.Bytes(); len(p) > 0; {
			n := min(len(p), 1+len(p)%5)
			_, _ = w.Write(p[:n])
			p = p[n:]
		}
	})
	f.same(t, sent, got)

	rec := e.forwardRecord(t, f.port)
	want := store.ForwardDatabase{Kind: store.DatabaseMySQL, User: "app", Name: "shop", Statements: 6}
	if rec.Database == nil || *rec.Database != want {
		t.Fatalf("the forward's record: %+v", rec.Database)
	}
	type stmt struct {
		text, db string
		prepared bool
	}
	wantStmts := []stmt{{"SELECT 1", "shop", false}, {"SELECT name FROM customers WHERE id = ?", "billing", true}, {"SELECT 2", "billing", false},
		{"CREATE USER 'u'@'%' IDENTIFIED BY '***'", "billing", false}, {"USE `archive`", "billing", false}, {"SELECT 3", "archive", false}}
	stmts := e.statements(t, rec.ID)
	if len(stmts) != len(wantStmts) {
		t.Fatalf("statements: %+v", stmts)
	}
	for i, s := range stmts {
		if w := wantStmts[i]; s.Command != w.text || s.Database != w.db || s.Prepared != w.prepared || s.DatabaseUser != "app" {
			t.Errorf("statement %d: %+v, want %+v", i, s, w)
		}
	}
	e.noSecrets(t, "auth-secret-0123456789", "full-auth-secret", "exec-secret-777", "long-data-secret", "attr-secret-9999", "mysql-pw-secret")
}

func TestForwardMySQLEncryptedGarbageAndHuge(t *testing.T) {
	t.Parallel()
	e := setup(t)
	reply := noise(100<<10, 7)

	tls := startFakeDB(t, myHello(myCaps|mySSL), reply)
	e.declare(t, tls.port, store.DatabaseMySQL)
	sent, got := e.talk(t, tls.port, func(r io.Reader, w io.Writer) {
		readMyPacket(t, r)
		_, _ = w.Write(myPacket(1, le32(myCaps|mySSL), le32(16<<20), []byte{0xff}, make([]byte, 23)))
		_, _ = w.Write(append([]byte{0x16, 0x03, 0x01, 0x02, 0x00}, noise(512, 8)...))
	})
	tls.same(t, sent, got)
	if d := e.forwardRecord(t, tls.port).Database; d == nil || d.Unrecorded != store.UnrecordedEncrypted || d.Statements != 0 {
		t.Fatalf("TLS: %+v", d)
	}

	compressed := startFakeDB(t, myHello(myCaps|myCompress), reply)
	e.declare(t, compressed.port, store.DatabaseMySQL)
	sent, got = e.talk(t, compressed.port, func(r io.Reader, w io.Writer) {
		readMyPacket(t, r)
		_, _ = w.Write(myLoginPacket(myCaps|myCompress, "app", "x", "shop"))
		_, _ = w.Write(noise(1000, 9))
	})
	compressed.same(t, sent, got)
	if d := e.forwardRecord(t, compressed.port).Database; d == nil || d.Unrecorded != store.UnrecordedCompressed || d.User != "app" {
		t.Fatalf("compressed: %+v", d)
	}

	garbage := startFakeDB(t, myHello(myCaps), reply)
	e.declare(t, garbage.port, store.DatabaseMySQL)
	sent, got = e.talk(t, garbage.port, func(r io.Reader, w io.Writer) {
		readMyPacket(t, r)
		_, _ = w.Write(noise(200<<10, 10))
	})
	garbage.same(t, sent, got)
	if d := e.forwardRecord(t, garbage.port).Database; d == nil || d.Unrecorded != store.UnrecordedUnknown || d.Statements != 0 {
		t.Fatalf("garbage: %+v", d)
	}

	notMySQL := startFakeDB(t, func(_ io.Reader, w io.Writer) error { _, err := w.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n")); return err }, reply)
	e.declare(t, notMySQL.port, store.DatabaseMySQL)
	sent, got = e.talk(t, notMySQL.port, func(r io.Reader, w io.Writer) {
		_, _ = io.ReadFull(r, make([]byte, 21))
		_, _ = w.Write([]byte("SSH-2.0-client\r\n"))
	})
	notMySQL.same(t, sent, got)
	if d := e.forwardRecord(t, notMySQL.port).Database; d == nil || d.Unrecorded != store.UnrecordedUnknown {
		t.Fatalf("not MySQL: %+v", d)
	}

	huge := startFakeDB(t, myHello(myCaps), reply)
	e.declare(t, huge.port, store.DatabaseMySQL)
	sent, got = e.talk(t, huge.port, func(r io.Reader, w io.Writer) {
		readMyPacket(t, r)
		_, _ = w.Write(myLoginPacket(myCaps, "app", "x", "shop"))
		_, _ = w.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 'before'")))
		paced(w, myPacket(0, []byte{0x18}, le32(1), be16(0), noise(3<<19, 11))) // long data: passed over, whatever its size
		_, _ = w.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 'between'")))
		paced(w, myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT '"+strings.Repeat("y", 2<<20)+"'")))
		_, _ = w.Write(myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 'after'")))
	})
	huge.same(t, sent, got)
	rec := e.forwardRecord(t, huge.port)
	if d := rec.Database; d == nil || d.Unrecorded != "" || d.Statements != 4 {
		t.Fatalf("huge: %+v", d)
	}
	cut := fmt.Sprintf(" … [beacon: cut at 16 KiB of %d bytes]", 2<<20+len("SELECT ''"))
	if s := e.statements(t, rec.ID); len(s) != 4 || s[1].Command != "SELECT 'between'" || !strings.HasPrefix(s[2].Command, "SELECT 'yyy") ||
		!strings.HasSuffix(s[2].Command, cut) || s[3].Command != "SELECT 'after'" {
		t.Fatalf("statements around a huge one: %.200v", s)
	}
}

// ---- the tap

// slowReader is a protocol reader that waits on its first read until let is closed.
type slowReader struct {
	dbProtocol
	let     chan struct{}
	waiting bool
}

func (s *slowReader) client(p []byte) {
	if !s.waiting {
		s.waiting = true
		<-s.let
	}
	s.dbProtocol.client(p)
}

// A reader that falls behind is dropped, without the relay ever waiting for it, and the forward's record
// says so; what it had read before stays recorded.
func TestInspectorDroppedWhenBehind(t *testing.T) {
	t.Parallel()
	e := setup(t)
	m, _ := e.st.Machine("box")
	s := e.g.newSession(Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}, m, "20261203-120000-abcdef")
	let := make(chan struct{})
	tap := e.g.startTap(s, store.DatabasePostgres, &slowReader{dbProtocol: newPostgres(), let: let})
	within(t, "feeding a reader that does not read", testWait, func() { // one that waited for it would do so for ever
		tap.feed(false, pgStartup("user", "app"))
		for range dbQueueChunks + 8 {
			tap.feed(false, pgMsg('Q', cstr("SELECT 1")))
		}
	})
	close(let)
	d := tap.finish()
	if d.Unrecorded != store.UnrecordedDropped || d.Statements == 0 || d.Statements > dbQueueChunks || d.User != "app" {
		t.Fatalf("the forward's record: %+v", d)
	}
	tap.feed(false, pgMsg('Q', cstr("SELECT 2"))) // after the end: ignored, no panic
}

// ---- the readers, whatever they are given

// feedPieces gives a reader the client's and the server's bytes in pieces of every size, taking turns.
func feedPieces(p dbProtocol, client, server []byte, rng *rand.Rand) {
	for len(client) > 0 || len(server) > 0 {
		if len(server) > 0 && (len(client) == 0 || rng.IntN(2) == 0) {
			n := 1 + rng.IntN(len(server))
			p.server(server[:n])
			server = server[n:]
			continue
		}
		n := 1 + rng.IntN(len(client))
		p.client(client[:n])
		client = client[n:]
	}
}

// checkReading checks what a reader made of anything is bounded.
func checkReading(t *testing.T, r *dbReading) {
	t.Helper()
	for _, s := range r.found {
		if len(s.text) > maxDBMessage {
			t.Fatalf("a statement of %d bytes", len(s.text))
		}
	}
	if r.done && r.server {
		t.Fatal("a reader that stopped still wants the server's bytes")
	}
}

// validStreams are a client's and a server's bytes for each kind of database, as the tests above send
// them, for the fuzzing to start from.
func validStreams() map[string][2][]byte {
	pgClient := bytes.Join([][]byte{pgRequest(pgSSLRequest), pgStartup("user", "app", "database", "appdb"), pgMsg('p', cstr("pw")),
		pgMsg('Q', cstr("SELECT 1")), pgMsg('P', cstr("s"), cstr("SELECT $1"), be16(1), be32(23)), pgMsg('B', cstr(""), cstr("s"), be16(0), be16(0), be16(0)),
		pgMsg('E', cstr(""), be32(0)), pgMsg('S'), pgMsg('X')}, nil)
	myClient := bytes.Join([][]byte{myLoginPacket(myCaps, "app", "auth", "shop"), myPacket(0, []byte{myQuery, 0, 1}, []byte("SELECT 1")),
		myPacket(0, []byte{myQuery, 1, 1, 0, 1, 0x08, 0, 1}, []byte("t"), le32(7), le32(0), []byte("SELECT 2")),
		myPacket(0, []byte{myChangeUser}, cstr("other"), []byte{3}, []byte("abc"), cstr("db2")), myPacket(0, []byte{myStmtPrepare}, []byte("SELECT ?"))}, nil)
	return map[string][2][]byte{
		store.DatabasePostgres: {pgClient, []byte{'N'}},
		store.DatabaseMySQL:    {myClient, myGreetingPacket(myCaps)},
	}
}

func TestDBReadersSurviveAnything(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 11))
	streams := validStreams()
	for round := range 3000 {
		for kind, s := range streams {
			client, server := bytes.Clone(s[0]), bytes.Clone(s[1])
			switch round % 4 {
			case 0: // noise alone
				client, server = noise(rng.IntN(2000), rng.Uint64()), noise(rng.IntN(200), rng.Uint64())
			case 1: // some bytes changed
				for range 1 + rng.IntN(8) {
					client[rng.IntN(len(client))] = byte(rng.Uint32())
				}
				if len(server) > 0 {
					server[rng.IntN(len(server))] = byte(rng.Uint32())
				}
			case 2: // cut short, or noise after
				client = append(client[:rng.IntN(len(client))], noise(rng.IntN(500), rng.Uint64())...)
			case 3: // a length made huge
				copy(client[rng.IntN(len(client)-4):], []byte{0x7f, 0xff, 0xff, 0xff})
			}
			p := newDBProtocol(kind)
			feedPieces(p, client, server, rng)
			checkReading(t, p.state())
		}
	}
}

func FuzzPostgresReader(f *testing.F) {
	s := validStreams()[store.DatabasePostgres]
	f.Add(s[0], s[1], uint64(1))
	f.Add(pgStartup("user", "u"), []byte{}, uint64(2))
	f.Add([]byte{0x16, 3, 1}, []byte{'S'}, uint64(3))
	f.Fuzz(func(t *testing.T, client, server []byte, seed uint64) {
		p := newPostgres()
		feedPieces(p, client, server, rand.New(rand.NewPCG(seed, seed)))
		checkReading(t, p.state())
	})
}

func FuzzMySQLReader(f *testing.F) {
	s := validStreams()[store.DatabaseMySQL]
	f.Add(s[0], s[1], uint64(1))
	f.Add(myLoginPacket(myCaps|mySSL, "u", "", ""), myGreetingPacket(myCaps), uint64(2))
	f.Fuzz(func(t *testing.T, client, server []byte, seed uint64) {
		m := newMySQL()
		feedPieces(m, client, server, rand.New(rand.NewPCG(seed, seed)))
		checkReading(t, m.state())
	})
}

// ---- what a statement's record keeps

// TestScrubSecrets: a server's message that repeats a password the statement sets (PostgreSQL, MySQL and
// SQL Server each quote the statement where it went wrong) keeps none of it.
func TestScrubSecrets(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ stmt, msg, want string }{
		{"ALTER ROLE app PASSWORD 'n3w-Pa55word", `unterminated quoted string at or near "'n3w-Pa55word"`, `unterminated quoted string at or near "'***"`},
		{"ALTER USER 'app'@'%' IDENTIFIED BY 'n3w-Pa55word' REQUIRE NONE x",
			"You have an error in your SQL syntax; check the manual near 'IDENTIFIED BY 'n3w-Pa55word' REQUIRE NONE x' at line 1",
			"You have an error in your SQL syntax; check the manual near 'IDENTIFIED BY '***' REQUIRE NONE x' at line 1"},
		{"ALTER LOGIN app WITH PASSWORD = N'n3w-Pa55word", "Unclosed quotation mark after the character string 'n3w-Pa55'.",
			"[beacon: the server's message repeats part of a password the statement sets, and is not kept]"},
		{"ALTER ROLE nosuch PASSWORD 'n3w-Pa55word'", `role "nosuch" does not exist`, `role "nosuch" does not exist`},
		{"SELECT 1", "", ""},
	} {
		if got := scrubSecrets(c.stmt, c.msg); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.stmt, got, c.want)
		}
	}
}

// TestServerMessagesCut: a server's message is kept the same way whichever the engine: on one line,
// then cut at 500 characters, so that a message with many line breaks keeps as much of itself as any.
func TestServerMessagesCut(t *testing.T) {
	t.Parallel()
	msg := strings.Repeat("near \n\t  ", 120) // 120 words, 599 characters on one line
	want := strings.Repeat("near ", 100) + "…"
	if got := cutMessage(msg); got != want {
		t.Errorf("cut:\n got %q\nwant %q", got, want)
	}
	pg := append([]byte("SERROR\x00C42601\x00M"), msg...) // PostgreSQL's ErrorResponse
	if _, got := pgFields(append(pg, 0, 0)); got != want {
		t.Errorf("PostgreSQL's:\n got %q\nwant %q", got, want)
	}
	my := append([]byte{0xff, 0x28, 0x04, '#'}, "42000"+msg...) // MySQL's ERR packet: 1064, its SQLSTATE
	if got := myErr(my); got != "1064 42000 "+want {
		t.Errorf("MySQL's:\n got %q\nwant %q", got, "1064 42000 "+want)
	}
}

func TestSQLText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"SELECT 1":                    "SELECT 1",
		"ALTER USER app PASSWORD 'x'": "ALTER USER app PASSWORD '***'",
		"alter role app with encrypted password E'x'":                    "alter role app with encrypted password '***'",
		"SET PASSWORD FOR 'u'@'%' = 'x'":                                 "SET PASSWORD FOR 'u'@'%' = '***'",
		"SET PASSWORD = PASSWORD('x')":                                   "SET PASSWORD = PASSWORD('***')",
		"CREATE USER u IDENTIFIED WITH mysql_native_password BY 'it''s'": "CREATE USER u IDENTIFIED WITH mysql_native_password BY '***'",
		"CHANGE REPLICATION SOURCE TO SOURCE_PASSWORD = \"x\"":           "CHANGE REPLICATION SOURCE TO SOURCE_PASSWORD = '***'",
		"SELECT password FROM users":                                     "SELECT password FROM users",
		"ALTER ROLE app PASSWORD 'no closing quote":                      "ALTER ROLE app PASSWORD '***'",
		"CREATE LOGIN app WITH PASSWORD = N'it''s; GO":                   "CREATE LOGIN app WITH PASSWORD = '***'",
		// SQL Server's procedures that take a password by position too
		"EXEC sp_addlogin 'app', 'n3w-Pa55word'":                                 "EXEC sp_addlogin '***', '***'",
		"exec sp_password NULL, N'n3w-Pa55word', 'app'; SELECT 'kept'":           "exec sp_password NULL, N'***', '***'; SELECT 'kept'",
		"EXEC sp_addlogin @loginame = 'app', @passwd = 'n3w-Pa55word'":           "EXEC sp_addlogin @loginame = '***', @passwd = '***'",
		"EXEC sp_setapprole 'role', 'pa;55word'\nSELECT 'kept'":                  "EXEC sp_setapprole '***', '***'\nSELECT 'kept'",
		"EXEC master.dbo.sp_addlinkedsrvlogin 'srv', 'false', NULL, 'u', 'pa55'": "EXEC master.dbo.sp_addlinkedsrvlogin '***', '***', NULL, '***', '***'",
		"SELECT 1;\x1b[2J\x00 -- \xff":                                           "SELECT 1;�[2J� -- �",
		"SELECT\n\t1":                                                            "SELECT\n\t1",
	} {
		if got := sqlText(in); got != want {
			t.Errorf("sqlText(%q) = %q, want %q", in, got, want)
		}
	}
	long := "SELECT '" + strings.Repeat("é", 20<<10) + "'"
	got := sqlText(long)
	if !strings.HasPrefix(got, long[:maxStatement-1]) || !strings.HasSuffix(got, fmt.Sprintf(" … [beacon: cut at 16 KiB of %d bytes]", len(long))) ||
		len(got) > maxStatement+64 || !strings.Contains(got, "é …") {
		t.Errorf("a long statement: %d bytes, ending %q", len(got), got[len(got)-60:])
	}
}
