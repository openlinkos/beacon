package sshgate

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// ---- database servers that check the login Beacon keeps

// custodyDB is a fake database server that wants one user and password, and answers a few statements:
// SELECT 1 (one row), SELECT bad (an error), UPDATE t SET x = 1 (three rows), SELECT sleep (an answer
// that takes two seconds), SELECT flood (rows without an end). seen holds what it saw: the user and the parameters each connection signed in
// with, the statements, and cancel requests.
type custodyDB struct {
	addr string
	mu   sync.Mutex
	seen []string
}

func (f *custodyDB) saw(s string) {
	f.mu.Lock()
	f.seen = append(f.seen, s)
	f.mu.Unlock()
}

func (f *custodyDB) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.seen, "\n")
}

func serveCustody(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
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
				serve(c)
				// Close as a server does, its last words read before the end: a socket closed with
				// unread input sends a reset, and on Windows a reset discards what the client has not
				// read yet (wsarecv: forcibly closed), so a client sent the wrong protocol would see
				// the connection fail rather than the answer it was given.
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
					_ = c.SetReadDeadline(time.Now().Add(testWait))
					_, _ = io.Copy(io.Discard, c)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// ---- PostgreSQL

func pgRead(r *bufio.Reader) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	b := make([]byte, binary.BigEndian.Uint32(h[1:])-4)
	_, err := io.ReadFull(r, b)
	return h[0], b, err
}

func pgCustodyServer(t *testing.T, user, password string) *custodyDB {
	f := &custodyDB{}
	f.addr = serveCustody(t, func(c net.Conn) {
		r := bufio.NewReader(c)
		var first []byte
		for {
			var n [4]byte
			if _, err := io.ReadFull(r, n[:]); err != nil {
				return
			}
			first = make([]byte, binary.BigEndian.Uint32(n[:])-4)
			if _, err := io.ReadFull(r, first); err != nil {
				return
			}
			if binary.BigEndian.Uint32(first) == pgSSLRequest {
				_, _ = c.Write([]byte{'N'})
				continue
			}
			break
		}
		if binary.BigEndian.Uint32(first) == pgCancelRequest {
			f.saw("cancel " + hex.EncodeToString(first[4:]))
			return
		}
		params := map[string]string{}
		for kv := first[4:]; len(kv) > 1; {
			k, rest, _ := cutNUL(kv)
			v, rest, _ := cutNUL(rest)
			params[string(k)], kv = string(v), rest
		}
		f.saw("startup user=" + params["user"] + " database=" + params["database"] + " application_name=" + params["application_name"])
		salt := []byte{1, 2, 3, 4}
		_, _ = c.Write(pgMsg('R', be32(5), salt))
		typ, body, err := pgRead(r)
		inner := md5.Sum([]byte(password + user))
		outer := md5.Sum(append([]byte(hex.EncodeToString(inner[:])), salt...))
		if err != nil || typ != 'p' || string(body) != "md5"+hex.EncodeToString(outer[:])+"\x00" || params["user"] != user {
			_, _ = c.Write(pgMsg('E', []byte("SFATAL\x00C28P01\x00Mpassword authentication failed\x00\x00")))
			return
		}
		_, _ = c.Write(pgMsg('R', be32(0)))
		_, _ = c.Write(pgMsg('S', cstr("server_version"), cstr("16.4")))
		_, _ = c.Write(pgMsg('S', cstr("client_encoding"), cstr("UTF8")))
		_, _ = c.Write(pgMsg('K', be32(4242), be32(77)))
		_, _ = c.Write(pgMsg('Z', []byte{'I'}))
		answer := func(q string) {
			switch strings.TrimSpace(q) {
			case "SELECT 1":
				_, _ = c.Write(pgMsg('T', be16(1), cstr("one"), be32(0), be16(0), be32(23), be16(4), be32(0xffffffff), be16(0)))
				_, _ = c.Write(pgMsg('D', be16(1), be32(1), []byte("1")))
				_, _ = c.Write(pgMsg('C', cstr("SELECT 1")))
			case "UPDATE t SET x = 1":
				_, _ = c.Write(pgMsg('C', cstr("UPDATE 3")))
			case "SELECT sleep":
				time.Sleep(2 * time.Second)
				_, _ = c.Write(pgMsg('C', cstr("SELECT 0")))
			case "SELECT flood": // rows without an end
				row := pgMsg('D', be16(1), be32(8<<10), make([]byte, 8<<10))
				for err := error(nil); err == nil; {
					_, err = c.Write(row)
				}
			default:
				_, _ = c.Write(pgMsg('E', []byte("SERROR\x00C42703\x00Mcolumn \"bad\" does not exist\x00\x00")))
			}
		}
		var parsed string
		for {
			typ, body, err := pgRead(r)
			if err != nil || typ == 'X' {
				return
			}
			switch typ {
			case 'Q':
				q, _, _ := cutNUL(body)
				f.saw("query " + string(q))
				answer(string(q))
				_, _ = c.Write(pgMsg('Z', []byte{'I'}))
			case 'P':
				_, rest, _ := cutNUL(body)
				q, _, _ := cutNUL(rest)
				parsed = string(q)
				f.saw("parse " + parsed)
				_, _ = c.Write(pgMsg('1'))
			case 'B':
				_, _ = c.Write(pgMsg('2'))
			case 'E':
				answer(parsed)
			case 'S':
				_, _ = c.Write(pgMsg('Z', []byte{'I'}))
			}
		}
	})
	return f
}

// dbEnv is an env with a database, a login kept for its account ro, and a rule that lets the test's
// token use it as ro.
func dbEnv(t *testing.T, engine, addr, user, password string) *env {
	t.Helper()
	e := setup(t)
	d := store.Database{Name: "orders", Engine: engine, Address: addr, Local: true, Default: "orders",
		Accounts: []store.DatabaseAccount{{Name: "ro"}, {Name: "rw"}}}
	if _, _, err := e.st.AddDatabase(d, false, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{User: &user, Password: &password}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "orders, reading", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "claude-code"}},
		Databases: store.MachineSelector{Names: []string{"orders"}}, DatabaseAccounts: []string{"ro"}}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	return e
}

// databaseSession waits for the database's one ended session and returns it.
func (e *env) databaseSession(t *testing.T) store.SessionRecord {
	t.Helper()
	deadline := time.Now().Add(testWait)
	for {
		got := e.st.Sessions(10, func(r store.SessionRecord) bool {
			return r.Machine == store.DatabaseTarget("orders") && !r.Ended.IsZero()
		})
		if len(got) == 1 {
			return got[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d ended sessions on the database", len(got))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// pgUntilReady reads messages until ReadyForQuery and returns their types and bodies.
func pgUntilReady(t *testing.T, r *bufio.Reader) (string, [][]byte) {
	t.Helper()
	var types []byte
	var bodies [][]byte
	for {
		typ, body, err := pgRead(r)
		if err != nil {
			t.Fatalf("after %q: %v", types, err)
		}
		types, bodies = append(types, typ), append(bodies, body)
		if typ == 'Z' {
			return string(types), bodies
		}
	}
}

// TestDatabaseForwardPostgres: the caller's own client, through the SSH channel to a database by its
// name, signs in as its account without a password; Beacon signs in with the login it keeps and records
// each statement with its rows or its error; the password is nowhere Beacon keeps things.
func TestDatabaseForwardPostgres(t *testing.T) {
	t.Parallel()
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)

	cl, err := e.client(t, "claude-code", e.agentKey) // signed in as itself, as for the menu
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	var refused *ssh.OpenChannelError
	if _, err := cl.Dial("tcp", "nowhere:5432"); !errors.As(err, &refused) || refused.Reason != ssh.Prohibited {
		t.Fatalf("a forward to a name that is no database: %v", err)
	}
	conn, err := cl.Dial("tcp", "orders:5432")
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	_, _ = conn.Write(pgRequest(pgSSLRequest))
	if b, err := r.ReadByte(); err != nil || b != 'N' {
		t.Fatalf("Beacon answered the request for TLS with %q %v", b, err)
	}
	_, _ = conn.Write(pgStartup("user", "ro", "database", "orders", "application_name", "psql"))
	types, bodies := pgUntilReady(t, r)
	if !strings.HasPrefix(types, "R") || binary.BigEndian.Uint32(bodies[0]) != 0 || !strings.Contains(types, "K") || !strings.Contains(types, "S") {
		t.Fatalf("signing in: %q", types)
	}
	for _, q := range []string{"SELECT 1", "SELECT bad", "UPDATE t SET x = 1"} {
		_, _ = conn.Write(pgMsg('Q', cstr(q)))
		types, _ := pgUntilReady(t, r)
		if q == "SELECT bad" && !strings.Contains(types, "E") || q == "SELECT 1" && !strings.Contains(types, "D") {
			t.Fatalf("%s: %q", q, types)
		}
	}
	// the extended protocol: a parse, a bind, an execute and a sync
	_, _ = conn.Write(append(append(append(pgMsg('P', cstr(""), cstr("SELECT 1"), be16(0)), pgMsg('B', cstr(""), cstr(""), be16(0), be16(0), be16(0))...),
		pgMsg('E', cstr(""), be32(0))...), pgMsg('S')...))
	pgUntilReady(t, r)
	_, _ = conn.Write(pgMsg('X'))
	_ = conn.Close()

	rec := e.databaseSession(t)
	if rec.Kind != KindDatabase || rec.Account != "ro" || rec.Via != "ssh" || rec.Database == nil || rec.Database.Statements != 4 ||
		rec.Database.User != "orders_ro" || rec.Database.Name != "orders" || rec.Database.Unrecorded != "" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	if !strings.Contains(f.all(), "startup user=orders_ro database=orders application_name=psql") {
		t.Fatalf("the server saw %q", f.all())
	}
	got := e.statements(t, rec.ID)
	if len(got) != 4 {
		t.Fatalf("%d statements: %+v", len(got), got)
	}
	rows := func(c store.CommandRecord) int64 {
		if c.Rows == nil {
			return -1
		}
		return *c.Rows
	}
	if got[0].Command != "SELECT 1" || rows(got[0]) != 1 || got[0].Error != "" || got[0].DatabaseUser != "orders_ro" || got[0].Database != "orders" ||
		got[0].Machine != store.DatabaseTarget("orders") || got[0].Account != "ro" {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].Command != "SELECT bad" || !strings.HasPrefix(got[1].Error, "42703 ") || got[1].Rows != nil {
		t.Errorf("second: %+v", got[1])
	}
	if rows(got[2]) != 3 || !got[3].Prepared || rows(got[3]) != 1 {
		t.Errorf("third and fourth: %+v %+v", got[2], got[3])
	}
	p, _ := e.st.Principal("token:claude-code")
	out, err := e.g.CommandOutputFor(context.Background(), p, got[0].Seq, "", 0, 0)
	if err != nil || !strings.Contains(out.Output, "1 row") || out.Source != SourceTranscript {
		t.Errorf("output: %+v %v", out, err)
	}
	// The chat hears of the session as it closes, which may come after its record: wait for it.
	waitFor(t, "the chat's echo of the session", func() bool {
		e.g.echo.flush(context.Background(), true)
		return strings.Contains(e.bot.all(), "used database orders as ro: 4 SQL statements")
	})
	e.noSecrets(t, password)
}

// TestDatabaseForwardRefusals: an account no rule gives, an account without a login and a login the
// server refuses are each a client's sign-in refused, saying why.
func TestDatabaseForwardRefusals(t *testing.T) {
	t.Parallel()
	f := pgCustodyServer(t, "orders_ro", "right")
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", "wrong")
	cl, err := e.client(t, "claude-code", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	refused := func(user, want string) {
		t.Helper()
		conn, err := cl.Dial("tcp", "orders:5432")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_, _ = conn.Write(pgStartup("user", user))
		typ, body, err := pgRead(bufio.NewReader(conn))
		if err != nil || typ != 'E' || !strings.Contains(string(body), want) {
			t.Errorf("%s: %q %q %v", user, typ, body, err)
		}
	}
	refused("rw", "no access rule lets")
	refused("ro", "could not sign in")
	if _, _, err := e.st.DeleteDatabaseLogin("orders", "ro", nil, nil); err != nil {
		t.Fatal(err)
	}
	refused("ro", "keeps no login")
}

// TestRunSQL: one statement on a connection of its own, its result as data and as its output; the
// pause switch stops it; an account without a login is said so.
func TestRunSQL(t *testing.T) {
	t.Parallel()
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code", Run: "a1/d1", Reason: "checking orders"}

	r, err := e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT 1"})
	if err != nil || r.Account != "ro" || len(r.Columns) != 1 || r.Columns[0].Name != "one" || len(r.Rows) != 1 || r.Rows[0][0] == nil ||
		*r.Rows[0][0] != "1" || r.RowCount != 1 || r.Error != nil || r.Command == 0 || r.Session == "" {
		t.Fatalf("%+v %v", r, err)
	}
	c, ok := e.st.CommandRecord(r.Command)
	if !ok || c.Kind != store.KindSQL || c.Via != "mcp" || c.Run != "a1/d1" || c.Rows == nil || *c.Rows != 1 {
		t.Fatalf("record: %+v", c)
	}
	p, _ := e.st.Principal("token:claude-code")
	out, err := e.g.CommandOutputFor(ctx, p, r.Command, "", 0, 0)
	if err != nil || !strings.Contains(out.Output, "one\n---\n1\n(1 row)") {
		t.Fatalf("output: %+v %v", out, err)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT bad"})
	if err != nil || r.Error == nil || r.Error.Code != "42703" {
		t.Fatalf("error: %+v %v", r, err)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT sleep", Timeout: 1})
	if err != nil || !r.TimedOut {
		t.Fatalf("timeout: %+v %v", r, err)
	}
	if _, err := e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT 1", Account: "rw"}); !errors.Is(err, ErrDenied) {
		t.Fatalf("rw: %v", err)
	}
	if _, err := e.g.RunSQL(ctx, who, "nope", SQLInput{Statement: "SELECT 1"}); !errors.Is(err, ErrNoDatabase) {
		t.Fatalf("no database: %v", err)
	}
	if err := e.g.SetPaused(ctx, Actor{Name: "alice", Via: "cli"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT 1"}); !errors.Is(err, ErrPaused) {
		t.Fatalf("paused: %v", err)
	}
	e.noSecrets(t, password)
}

// TestDatabaseCancel: a cancel request through the forward reaches the server with the key it carries.
func TestDatabaseCancel(t *testing.T) {
	t.Parallel()
	f := pgCustodyServer(t, "orders_ro", "pw")
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", "pw")
	cl, err := e.client(t, "claude-code", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	conn, err := cl.Dial("tcp", "orders:5432")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write(append(append(be32(16), be32(pgCancelRequest)...), append(be32(4242), be32(77)...)...))
	_, _ = io.Copy(io.Discard, conn)
	deadline := time.Now().Add(testWait)
	for !strings.Contains(f.all(), "cancel 000010920000004d") {
		if time.Now().After(deadline) {
			t.Fatalf("the server saw %q", f.all())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ---- MySQL

func myRead(r io.Reader) ([]byte, byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, 0, err
	}
	b := make([]byte, le24(h[:]))
	_, err := io.ReadFull(r, b)
	return b, h[3], err
}

func myCustodyServer(t *testing.T, user, password string) *custodyDB {
	f := &custodyDB{}
	f.addr = serveCustody(t, func(c net.Conn) {
		nonce := make([]byte, 20)
		_, _ = rand.Read(nonce)
		for i := range nonce {
			nonce[i] = nonce[i]%90 + 33
		}
		caps := uint32(myProtocol41 | mySecureConnection | myConnectWithDB | 1<<19 | 1<<17 | 1<<16 | 1)
		g := append([]byte{10}, cstr("8.0.36-fake")...)
		g = append(g, le32(7)...)
		g = append(append(g, nonce[:8]...), 0)
		g = binary.LittleEndian.AppendUint16(g, uint16(caps))
		g = append(g, 45)
		g = binary.LittleEndian.AppendUint16(g, 2)
		g = binary.LittleEndian.AppendUint16(g, uint16(caps>>16))
		g = append(append(g, 21), make([]byte, 10)...)
		g = append(append(g, nonce[8:]...), 0)
		g = append(g, cstr("mysql_native_password")...)
		_, _ = c.Write(myPacket(0, g))
		resp, _, err := myRead(c)
		if err != nil || len(resp) < 33 {
			return
		}
		got, rest, _ := cutNUL(resp[32:])
		auth := rest[1 : 1+int(rest[0])]
		s1 := sha1.Sum([]byte(password))
		s2 := sha1.Sum(s1[:])
		s3 := sha1.Sum(append(append([]byte{}, nonce...), s2[:]...))
		for i := range s1 {
			s1[i] ^= s3[i]
		}
		db, _, _ := cutNUL(rest[1+int(rest[0]):])
		f.saw("login user=" + string(got) + " database=" + string(db))
		if string(got) != user || string(auth) != string(s1[:]) {
			_, _ = c.Write(myPacket(2, []byte{0xff}, []byte{0x15, 0x04}, []byte("#28000Access denied")))
			return
		}
		_, _ = c.Write(myPacket(2, []byte{0, 0, 0, 2, 0, 0, 0}))
		for {
			cmd, _, err := myRead(c)
			if err != nil || len(cmd) == 0 || cmd[0] == 0x01 {
				return
			}
			q := string(cmd[1:])
			f.saw("query " + q)
			switch q {
			case "SELECT 1":
				col := append(append(append(append([]byte{3}, "def"...), 0, 0, 0, 3), "one"...), 0, 0x0c, 0x3f, 0, 1, 0, 0, 0, 8, 0x81, 0, 0, 0, 0)
				_, _ = c.Write(append(append(append(append(myPacket(1, []byte{1}), myPacket(2, col)...), myPacket(3, []byte{0xfe, 0, 0, 2, 0})...),
					myPacket(4, []byte{1, '1'})...), myPacket(5, []byte{0xfe, 0, 0, 2, 0})...))
			case "UPDATE t SET x = 1":
				_, _ = c.Write(myPacket(1, []byte{0, 3, 0, 2, 0, 0, 0}))
			default:
				_, _ = c.Write(myPacket(1, []byte{0xff, 0x1e, 0x04}, []byte("#42S22Unknown column 'bad'")))
			}
		}
	})
	return f
}

// TestDatabaseForwardMySQL: as for PostgreSQL, with MySQL's client: Beacon greets it, takes its sign-in
// without a password, signs in to the server with the login it keeps, and records each statement.
func TestDatabaseForwardMySQL(t *testing.T) {
	t.Parallel()
	const password = "my-s3cret-Pa55"
	f := myCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabaseMySQL, f.addr, "orders_ro", password)
	cl, err := e.client(t, "claude-code", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	conn, err := cl.Dial("tcp", "orders:3306")
	if err != nil {
		t.Fatal(err)
	}
	greeting, _, err := myRead(conn)
	if err != nil || len(greeting) == 0 || greeting[0] != 10 || !strings.Contains(string(greeting), "8.0.36-fake") {
		t.Fatalf("greeting: %q %v", greeting, err)
	}
	caps := uint32(myProtocol41 | mySecureConnection | myConnectWithDB | 1<<19)
	_, _ = conn.Write(myLoginPacket(caps, "ro", "", "orders"))
	ok, seq, err := myRead(conn)
	if err != nil || len(ok) == 0 || ok[0] != 0 || seq != 2 {
		t.Fatalf("sign-in: %q %d %v", ok, seq, err)
	}
	// the answers' packets: a result (its column count, its column, an EOF, its row, an EOF), an error, an OK
	for _, q := range []struct {
		text    string
		packets int
	}{{"SELECT 1", 5}, {"SELECT bad", 1}, {"UPDATE t SET x = 1", 1}} {
		_, _ = conn.Write(myPacket(0, []byte{0x03}, []byte(q.text)))
		for range q.packets {
			if _, _, err := myRead(conn); err != nil {
				t.Fatalf("%s: %v", q.text, err)
			}
		}
	}
	_, _ = conn.Write(myPacket(0, []byte{0x01}))
	_ = conn.Close()

	rec := e.databaseSession(t)
	if rec.Kind != KindDatabase || rec.Database == nil || rec.Database.Statements != 3 || rec.Database.User != "orders_ro" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	if !strings.Contains(f.all(), "login user=orders_ro database=orders") {
		t.Fatalf("the server saw %q", f.all())
	}
	got := e.statements(t, rec.ID)
	if len(got) != 3 || got[0].Rows == nil || *got[0].Rows != 1 || !strings.HasPrefix(got[1].Error, "1054 42S22") || got[2].Rows == nil || *got[2].Rows != 3 {
		t.Fatalf("statements: %+v", got)
	}
	e.noSecrets(t, password)
}
