package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/resp"
	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/tds"
)

// Databases Beacon keeps the logins of, against real servers rather than the fakes, when the environment
// names them; the CI job "test (databases)" runs these with each server a service container:
//
//	BEACON_TEST_POSTGRES_DSN   postgres://USER:PASSWORD@HOST:PORT/DATABASE (as the storage tests')
//	BEACON_TEST_MYSQL_DSN      mysql://USER:PASSWORD@HOST:PORT/DATABASE?tls=off,require
//	BEACON_TEST_SQLSERVER_DSN  sqlserver://USER:PASSWORD@HOST:PORT/DATABASE?tls=off,require
//	BEACON_TEST_MONGODB_URI    mongodb://USER:PASSWORD@HOST:PORT/DATABASE?authSource=admin
//	BEACON_TEST_REDIS_URL      redis://[USER:PASSWORD@]HOST:PORT/DATABASE (no user: the test makes an ACL user)
//
// tls lists the modes to test, each a database of its own (none: off). For each, Beacon keeps the login
// and checks it, saying the server's version; runs a write, a read, a statement the server refuses and
// one that sets a password, each recorded with its outcome and the password ***; for SQL Server,
// MongoDB and Redis, whose custody is the newest, a client of its own signs in through the SSH channel
// and runs a statement; and no password, kept or typed, is anywhere Beacon keeps things.

// realEngine is how one engine is tested.
type realEngine struct {
	env, engine string
	// statements run in turn: a write, a read whose answer holds want, one the server refuses with the
	// error code fail, one that sets the password typed
	write, read, want, refused, fail, secret string
	// forward signs in through the SSH channel as a client of the engine's own and runs a statement
	forward func(t *testing.T, conn net.Conn, db string)
}

// typed is a password a statement sets, which no record may keep.
const typed = "Typed-s3cret-Pa55"

var realEngines = []realEngine{
	{env: "BEACON_TEST_POSTGRES_DSN", engine: store.DatabasePostgres,
		write: "CREATE TABLE IF NOT EXISTS beacon_t (id int PRIMARY KEY, v text); INSERT INTO beacon_t VALUES (1, 'a') ON CONFLICT (id) DO UPDATE SET v = 'a'",
		read:  "SELECT v FROM beacon_t WHERE id = 1", want: "a", refused: "SELECT nosuch FROM beacon_t", fail: "42703",
		secret: "ALTER ROLE beacon_nosuch PASSWORD '" + typed + "'"},
	{env: "BEACON_TEST_MYSQL_DSN", engine: store.DatabaseMySQL,
		write: "CREATE TABLE IF NOT EXISTS beacon_t (id int PRIMARY KEY, v text); REPLACE INTO beacon_t VALUES (1, 'a')",
		read:  "SELECT v FROM beacon_t WHERE id = 1", want: "a", refused: "SELECT nosuch FROM beacon_t", fail: "1054",
		secret: "ALTER USER 'beacon_nosuch'@'%' IDENTIFIED BY '" + typed + "'"},
	{env: "BEACON_TEST_SQLSERVER_DSN", engine: store.DatabaseSQLServer,
		write: "IF OBJECT_ID('beacon_t') IS NULL CREATE TABLE beacon_t (id int PRIMARY KEY, v nvarchar(10)); DELETE FROM beacon_t; INSERT INTO beacon_t VALUES (1, N'a')",
		read:  "SELECT v, SYSDATETIME() AS now, CAST(12.34 AS decimal(5, 2)) AS d, NEWID() AS g, CAST(1 AS bigint) AS n FROM beacon_t WHERE id = 1",
		want:  "a", refused: "SELECT nosuch", fail: "207", secret: "ALTER LOGIN beacon_nosuch WITH PASSWORD = '" + typed + "'",
		forward: forwardSQLServerClient},
	{env: "BEACON_TEST_MONGODB_URI", engine: store.DatabaseMongoDB,
		write: `{"insert": "beacon_t", "documents": [{"v": "a"}]}`, read: `{"find": "beacon_t", "filter": {"v": "a"}, "limit": 1}`, want: `"v":"a"`,
		refused: `{"nosuch": 1}`, fail: "59", secret: `{"updateUser": "beacon_nosuch", "pwd": "` + typed + `"}`, forward: forwardMongoClient},
	{env: "BEACON_TEST_REDIS_URL", engine: store.DatabaseRedis,
		write: `SET beacon:k "a"`, read: "GET beacon:k", want: `"a"`, refused: "INCR beacon:k", fail: "ERR",
		secret: "AUTH beacon_nosuch " + typed, forward: forwardRedisClient},
}

func TestRealDatabases(t *testing.T) {
	t.Parallel()
	ran := false
	for _, c := range realEngines {
		dsn := os.Getenv(c.env)
		if dsn == "" {
			continue
		}
		ran = true
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("%s: %v", c.env, err)
		}
		modes := strings.Split(u.Query().Get("tls"), ",")
		for _, mode := range modes {
			if mode == "" {
				mode = store.DatabaseTLSOff
			}
			t.Run(c.engine+"/tls "+mode, func(t *testing.T) { testRealDatabase(t, c, u, mode) })
		}
	}
	if !ran {
		t.Skip("no real database named: BEACON_TEST_POSTGRES_DSN, BEACON_TEST_MYSQL_DSN, BEACON_TEST_SQLSERVER_DSN, BEACON_TEST_MONGODB_URI, BEACON_TEST_REDIS_URL")
	}
}

func testRealDatabase(t *testing.T, c realEngine, u *url.URL, mode string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	user, password := u.User.Username(), ""
	if pw, ok := u.User.Password(); ok {
		password = pw
	}
	database := strings.TrimPrefix(u.Path, "/")
	if password != "" && (len(password) < 8 || strings.Contains("beacon "+user+" "+database+" "+u.Host, password)) {
		t.Fatalf("%s: the password must be one no name or path holds, so that Beacon's files can be searched for it", c.engine)
	}
	switch {
	case c.engine == store.DatabaseRedis && user == "" && password != "": // requirepass
		user = "default"
	case c.engine == store.DatabaseRedis && user == "": // an ACL user of the test's own, made by the server's default user
		user, password = "beacon-test", "Kept-"+hex.EncodeToString(randomBytes(t, 12))
		boot, err := sqlwire.Connect(ctx, sqlwire.Server{Engine: sqlwire.Redis, Address: u.Host, Dial: dialer(u.Host)}, sqlwire.Login{}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		r, err := boot.Query(ctx, "ACL SETUSER "+user+" on >"+password+" ~* &* +@all", sqlwire.Limits{})
		if err != nil || r.Error != nil {
			t.Fatalf("ACL SETUSER: %+v %v", r.Error, err)
		}
		_ = boot.Close()
	}
	e := setup(t)
	d := store.Database{Name: "orders", Engine: c.engine, Address: u.Host, Local: true, TLS: mode, Default: database,
		AuthSource: u.Query().Get("authSource"), Accounts: []store.DatabaseAccount{{Name: "ro"}}}
	if _, _, err := e.st.AddDatabase(d, false, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{User: &user, Password: &password}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "orders", Subjects: []store.Subject{{Kind: store.SubjectToken, Name: "claude-code"}},
		Databases: store.MachineSelector{Names: []string{"orders"}}}, 0, "alice", "cli", nil); err != nil {
		t.Fatal(err)
	}
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}

	check, err := e.g.CheckDatabase(ctx, who, "orders", "ro")
	if err != nil || check.Status != DatabaseCheckReady || check.Version == "" {
		t.Fatalf("check: %+v %v", check, err)
	}
	t.Logf("signed in to %s", check.Version)

	run := func(stmt string) (SQLResult, store.CommandRecord) {
		t.Helper()
		r, err := e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: stmt})
		if err != nil {
			t.Fatalf("%.80s: %v", stmt, err)
		}
		rec, ok := e.st.CommandRecord(r.Command)
		if !ok {
			t.Fatalf("%.80s: no record", stmt)
		}
		return r, rec
	}
	if r, rec := run(c.write); r.Error != nil || rec.Error != "" {
		t.Errorf("the write: %+v %+v", r.Error, rec)
	}
	r, rec := run(c.read)
	answer := string(r.Reply)
	for _, row := range r.Rows {
		for _, v := range row {
			if v != nil {
				answer += " " + *v
			}
		}
	}
	if r.Error != nil || !strings.Contains(answer, c.want) || rec.Rows == nil && rec.Reply == "" {
		t.Errorf("the read: %+v %q, record %+v", r, answer, rec)
	}
	if r, rec := run(c.refused); r.Error == nil || r.Error.Code != c.fail || !strings.HasPrefix(rec.Error, c.fail) {
		t.Errorf("refused: %+v, record %+v", r.Error, rec)
	}
	if r, rec := run(c.secret); strings.Contains(rec.Command, typed) || !strings.Contains(rec.Command, "***") {
		t.Errorf("a password set: %+v, record %q", r.Error, rec.Command)
	}
	switch c.engine {
	case store.DatabaseMongoDB: // mongosh's syntax, which Beacon does not read
		if _, rec := run(`{createUser: "beacon_nosuch", pwd: "` + typed + `", roles: []}`); strings.Contains(rec.Command, typed) {
			t.Errorf("mongosh's syntax: record %q", rec.Command)
		}
	case store.DatabaseRedis: // a line whose quote does not close
		if _, rec := run(`AUTH beacon_nosuch "` + typed); strings.Contains(rec.Command, typed) {
			t.Errorf("an unclosed quote: record %q", rec.Command)
		}
	default: // the password's quote not closed: the server's message quotes the statement
		if r, rec := run(strings.TrimSuffix(c.secret, "'")); r.Error == nil || strings.Contains(rec.Command+rec.Error, typed) {
			t.Errorf("an unclosed quote: %+v, record %q %q", r.Error, rec.Command, rec.Error)
		}
	}

	if c.forward != nil {
		cl, err := e.client(t, "claude-code", e.agentKey)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := cl.Dial("tcp", "orders:1")
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(time.Minute))
		c.forward(t, conn, database)
		_ = conn.Close()
		_ = cl.Close()
		deadline := time.Now().Add(testWait)
		for {
			got := e.st.Sessions(100, func(r store.SessionRecord) bool { return r.Via != who.Via && !r.Ended.IsZero() })
			if len(got) == 1 {
				if got[0].Database == nil || got[0].Database.Statements == 0 || got[0].Database.Unrecorded != "" {
					t.Errorf("the client's session: %+v", got[0].Database)
				}
				for _, s := range e.statements(t, got[0].ID) {
					if s.Rows == nil && s.Reply == "" && s.Error == "" {
						t.Errorf("a statement without its outcome: %+v", s)
					}
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d ended sessions of the client's", len(got))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	e.noSecrets(t, password, typed, "client-typed-Pa55")
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func dialer(addr string) func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "tcp", addr) }
}

// forwardSQLServerClient is sqlcmd's sign-in, as TDSAccept answers it, then a batch and a batch of
// several packets.
func forwardSQLServerClient(t *testing.T, conn net.Conn, db string) {
	t.Helper()
	c := &tds.Conn{W: conn, R: conn, Size: tds.PacketSize, Limit: 1 << 20}
	if err := c.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatal(err)
	}
	login := tds.Login7{TDSVersion: tds.Version74, PacketSize: tds.PacketSize, Option1: 0xe0, Option2: 0x03, LCID: 0x0409, Host: "laptop", User: "ro",
		Password: "client-typed-Pa55", App: "sqlcmd", Library: "ODBC", Database: db}
	if err := c.Send(tds.TypeLogin7, login.Bytes()); err != nil {
		t.Fatal(err)
	}
	if reply, err := c.Read(tds.TypeReply); err != nil || !bytes.Contains(reply, tds.UCS2("Microsoft SQL Server")) {
		t.Fatalf("LOGIN7: %q %v", reply, err)
	}
	for _, q := range []string{"SELECT N'forwarded' AS v", "SELECT N'long' AS v -- " + strings.Repeat("x", 2*tds.PacketSize)} {
		if err := c.Send(tds.TypeBatch, tds.BatchBody(q)); err != nil {
			t.Fatal(err)
		}
		want := "forwarded"
		if strings.Contains(q, "long") {
			want = "long"
		}
		if reply, err := c.Read(tds.TypeReply); err != nil || !bytes.Contains(reply, tds.UCS2(want)) {
			t.Fatalf("%.40s: %q %v", q, reply, err)
		}
	}
}

// forwardMongoClient is a driver's hello, then a find.
func forwardMongoClient(t *testing.T, conn net.Conn, db string) {
	t.Helper()
	rd := bufio.NewReader(conn)
	_, _ = conn.Write(mongoQueryMsg(1, bson.Document(bson.Int32("isMaster", 1), bson.Bool("helloOk", true), mongoClient())))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 || d.Num("maxWireVersion") < 6 {
		t.Fatalf("hello: %+v", d)
	}
	_, _ = conn.Write(mongoMsg(2, 0, bson.Document(bson.String("find", "beacon_t"), bson.Int32("limit", 1), bson.String("$db", db))))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 {
		t.Fatalf("find: %+v", d)
	}
}

// forwardRedisClient is redis-cli's AUTH, which names the account, then a read.
func forwardRedisClient(t *testing.T, conn net.Conn, _ string) {
	t.Helper()
	rd := bufio.NewReader(conn)
	for _, cmd := range [][]string{{"AUTH", "ro", "client-typed-Pa55"}, {"GET", "beacon:k"}} {
		if _, err := conn.Write(resp.AppendCommand(nil, cmd...)); err != nil {
			t.Fatal(err)
		}
		r, err := resp.Read(rd, resp.Limits{})
		if err != nil || r.Type == '-' {
			t.Fatalf("%s: %+v %v", cmd[0], r, err)
		}
	}
}
