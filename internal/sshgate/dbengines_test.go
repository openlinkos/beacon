package sshgate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/resp"
	"github.com/openlinkos/beacon/internal/sqlwire/wiretest"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/tds"
)

// SQL Server, MongoDB and Redis in custody: the client's own sign-in through a forward, each command
// recorded with its outcome and its secrets out, run_command, the check, and the password nowhere.

// engineEnv is dbEnv for an engine, with its default database.
func engineEnv(t *testing.T, engine, addr, user, password, def string) *env {
	t.Helper()
	e := setup(t)
	d := store.Database{Name: "orders", Engine: engine, Address: addr, Local: true, Default: def,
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

// forward is a connection through the SSH channel to the database orders, as the agent claude-code.
func (e *env) forward(t *testing.T, port string) net.Conn {
	t.Helper()
	cl, err := e.client(t, "claude-code", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	conn, err := cl.Dial("tcp", "orders:"+port)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// record is a command record's text, its rows (-1 for none), its reply and its error.
func record(c store.CommandRecord) string {
	rows := int64(-1)
	if c.Rows != nil {
		rows = *c.Rows
	}
	return c.Command + " | " + itoa64(rows) + " | " + c.Reply + " | " + c.Error
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// selfSigned is a server's TLS configuration with a certificate of its own, as a SQL Server makes when it
// starts without one.
func selfSigned(t *testing.T) *tls.Config {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "SSL_Self_Signed_Fallback"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
}

// ---- Redis

// TestDatabaseForwardRedis: redis-cli's AUTH names the account and is passed on with the kept login;
// each command is recorded, its written values and its secrets out, with its reply's type.
func TestDatabaseForwardRedis(t *testing.T) {
	t.Parallel()
	const password = "r3dis-s3cret-Pa55"
	srv := wiretest.Redis(t, "orders_ro", password, nil)
	e := engineEnv(t, store.DatabaseRedis, srv.Addr, "orders_ro", password, "1")
	conn := e.forward(t, "6379")
	rd := bufio.NewReader(conn)
	send := func(args ...string) string {
		t.Helper()
		if _, err := conn.Write(resp.AppendCommand(nil, args...)); err != nil {
			t.Fatal(err)
		}
		r, err := resp.Read(rd, resp.Limits{})
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if r.Type == '-' {
			return "-" + r.Text
		}
		return r.Text
	}
	if got := send("AUTH", "ro", "client-pa55word"); got != "OK" {
		t.Fatalf("AUTH: %q", got)
	}
	if got := send("SET", "greeting", "v4lue-not-kept"); got != "OK" {
		t.Fatalf("SET: %q", got)
	}
	if got := send("GET", "greeting"); got != "v4lue-not-kept" {
		t.Fatalf("GET: %q", got)
	}
	send("HSET", "user:1", "email", "a@example.com")
	send("CONFIG", "SET", "requirepass", "n3w-requirepass")
	if got := send("NOPE"); !strings.HasPrefix(got, "-ERR unknown command") {
		t.Fatalf("NOPE: %q", got)
	}
	// a pipeline, and an inline command
	_, _ = conn.Write(append(append(resp.AppendCommand(nil, "INCR", "n"), resp.AppendCommand(nil, "INCR", "n")...), "PING\r\n"...))
	for range 3 {
		if _, err := resp.Read(rd, resp.Limits{}); err != nil {
			t.Fatal(err)
		}
	}
	// an inline command whose quotes do not close, which Redis refuses before it hangs up: its words
	// are not read, and none of them is kept
	_, _ = conn.Write([]byte(`AUTH ro "pa55-unbalanced` + "\r\n"))
	if r, err := resp.Read(rd, resp.Limits{}); err != nil || !strings.Contains(r.Text, "unbalanced quotes") {
		t.Fatalf("an unbalanced quote: %+v %v", r, err)
	}
	_ = conn.Close()

	rec := e.databaseSession(t)
	if rec.Kind != KindDatabase || rec.Account != "ro" || rec.Database == nil || rec.Database.Kind != store.DatabaseRedis || rec.Database.Statements != 10 ||
		rec.Database.User != "orders_ro" || rec.Database.Unrecorded != "" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	got := e.statements(t, rec.ID)
	var lines []string
	for _, c := range got {
		lines = append(lines, record(c))
	}
	want := []string{
		"AUTH ro *** | -1 | OK | ",
		"SET greeting [14 bytes] | -1 | OK | ",
		"GET greeting | -1 | bulk string of 14 bytes | ",
		"HSET user:1 email [13 bytes] | -1 | integer | ",
		"CONFIG SET requirepass *** | -1 | OK | ",
		"NOPE | -1 |  | ERR unknown command 'NOPE', with args beginning with:",
		"INCR n | -1 | integer | ",
		"INCR n | -1 | integer | ",
		"PING | -1 | PONG | ",
		"AUTH [beacon: not read as a command, 24 bytes] | -1 |  | ERR Protocol error: unbalanced quotes in request",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// Beacon signed in, then passed the client's AUTH on with the login it keeps
	if saw := srv.Saw(); !strings.HasPrefix(saw, "auth orders_ro\nSELECT 1\nauth orders_ro\nSET greeting v4lue-not-kept") {
		t.Fatalf("the server saw %q", saw)
	}
	e.noSecrets(t, password, "client-pa55word", "n3w-requirepass", "v4lue-not-kept", "pa55-unbalanced")
}

// TestDatabaseForwardRedisRefusals: an account no rule gives is refused with a reply that says why.
func TestDatabaseForwardRedisRefusals(t *testing.T) {
	t.Parallel()
	srv := wiretest.Redis(t, "orders_ro", "pw-for-redis", nil)
	e := engineEnv(t, store.DatabaseRedis, srv.Addr, "orders_ro", "pw-for-redis", "")
	conn := e.forward(t, "6379")
	_, _ = conn.Write(resp.AppendCommand(nil, "AUTH", "rw", "x"))
	r, err := resp.Read(bufio.NewReader(conn), resp.Limits{})
	if err != nil || r.Type != '-' || !strings.Contains(r.Text, "beacon: ") || !strings.Contains(r.Text, "no access rule") {
		t.Fatalf("%+v %v", r, err)
	}
}

// ---- MongoDB

func mongoMsg(id int32, flags uint32, doc []byte, seq ...[]byte) []byte {
	body := append([]byte{0}, doc...)
	if len(seq) > 0 {
		s := append([]byte("documents"), 0)
		for _, d := range seq {
			s = append(s, d...)
		}
		body = append(body, 1)
		body = binary.LittleEndian.AppendUint32(body, uint32(4+len(s)))
		body = append(body, s...)
	}
	out := binary.LittleEndian.AppendUint32(nil, uint32(16+4+len(body)))
	out = binary.LittleEndian.AppendUint32(out, uint32(id))
	out = binary.LittleEndian.AppendUint32(out, 0)
	out = binary.LittleEndian.AppendUint32(out, mongowire.OpMsg)
	out = binary.LittleEndian.AppendUint32(out, flags)
	return append(out, body...)
}

func mongoQueryMsg(id int32, doc []byte) []byte {
	q := binary.LittleEndian.AppendUint32(nil, 0)
	q = append(append(q, "admin.$cmd"...), 0)
	q = append(binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint32(q, 0), 0xffffffff), doc...)
	out := binary.LittleEndian.AppendUint32(nil, uint32(16+len(q)))
	out = binary.LittleEndian.AppendUint32(out, uint32(id))
	out = binary.LittleEndian.AppendUint32(out, 0)
	out = binary.LittleEndian.AppendUint32(out, mongowire.OpQuery)
	return append(out, q...)
}

// mongoClient is a hello's client metadata as mongosh sends it, with what MongoDB requires of it.
func mongoClient() []byte {
	return bson.Elem(bson.TypeDocument, "client", bson.Document(
		bson.Elem(bson.TypeDocument, "application", bson.Document(bson.String("name", "mongosh 2.14.3"))),
		bson.Elem(bson.TypeDocument, "driver", bson.Document(bson.String("name", "nodejs|mongosh"), bson.String("version", "7.5.0|2.14.3"))),
		bson.Elem(bson.TypeDocument, "os", bson.Document(bson.String("type", "Darwin"))), bson.String("platform", "Node.js v24")))
}

// mongoAnswer reads an answer: OP_MSG's body, or OP_REPLY's document.
func mongoAnswer(t *testing.T, r io.Reader) bson.Doc {
	t.Helper()
	h, rest, err := mongowire.ReadMessage(r, 1<<24)
	if err != nil {
		t.Fatal(err)
	}
	doc := rest[5:]
	if binary.LittleEndian.Uint32(h[12:]) == mongowire.OpReply {
		doc = rest[20:]
	}
	d, err := bson.Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDatabaseForwardMongo: mongosh's hello is answered by the server, without what would sign in or
// compress; PLAIN names the account and is answered by Beacon; SCRAM is refused saying what to do;
// each command is recorded with its collection and filter, secrets out, and its documents or error.
func TestDatabaseForwardMongo(t *testing.T) {
	t.Parallel()
	const password = "m0ngo-s3cret-Pa55"
	srv := wiretest.Mongo(t, "orders_ro", password, nil)
	e := engineEnv(t, store.DatabaseMongoDB, srv.Addr, "orders_ro", password, "shop")

	// a driver's watching connection: hello and nothing else, no session
	watch := e.forward(t, "27017")
	_, _ = watch.Write(mongoQueryMsg(1, bson.Document(bson.Int32("isMaster", 1), bson.Bool("helloOk", true),
		mongoClient())))
	if d := mongoAnswer(t, watch); d.Num("ok") != 1 || !d.Flag("isWritablePrimary") {
		t.Fatalf("hello: %+v", d)
	}
	_ = watch.Close()

	conn := e.forward(t, "27017")
	rd := bufio.NewReader(conn)
	hello := bson.Document(bson.Int32("hello", 1), mongoClient(),
		bson.String("saslSupportedMechs", "admin.ro"), bson.Elem(bson.TypeArray, "compression", bson.Document(bson.String("0", "zlib"))),
		bson.String("$db", "admin"))
	_, _ = conn.Write(mongoMsg(1, 0, hello))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 || d["saslSupportedMechs"] != nil {
		t.Fatalf("hello: %+v", d)
	}
	scram := bson.Document(bson.Int32("saslStart", 1), bson.String("mechanism", "SCRAM-SHA-256"), bson.Binary("payload", []byte("n,,n=ro,r=abc")),
		bson.String("$db", "admin"))
	_, _ = conn.Write(mongoMsg(2, 0, scram))
	if d := mongoAnswer(t, rd); d.Num("ok") != 0 || !strings.Contains(d.Str("errmsg"), "authMechanism=PLAIN") {
		t.Fatalf("SCRAM: %+v", d)
	}
	plain := bson.Document(bson.Int32("saslStart", 1), bson.String("mechanism", "PLAIN"), bson.Binary("payload", []byte("\x00ro\x00client-pa55word")),
		bson.String("$db", "$external"))
	_, _ = conn.Write(mongoMsg(3, 0, plain))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 || !d.Flag("done") {
		t.Fatalf("PLAIN: %+v", d)
	}
	commands := [][]byte{
		mongoMsg(4, 0, bson.Document(bson.String("find", "orders"), bson.Elem(bson.TypeDocument, "filter",
			bson.Document(bson.String("state", "open"), bson.String("password", "filter-s3cret"))), bson.String("$db", "shop"),
			bson.Elem(bson.TypeDocument, "lsid", bson.Document(bson.Int32("id", 1))))),
		mongoMsg(5, 0, bson.Document(bson.String("insert", "orders"), bson.String("$db", "shop")),
			bson.Document(bson.String("v", "doc-v4lue-1")), bson.Document(bson.String("v", "doc-v4lue-2"))),
		mongoMsg(6, 0, bson.Document(bson.String("createUser", "bob"), bson.String("pwd", "b0b-s3cret"), bson.Elem(bson.TypeArray, "roles", bson.Document()),
			bson.String("$db", "admin"))),
		mongoMsg(7, 0, bson.Document(bson.String("find", "nope"), bson.String("$db", "shop"))),
	}
	for _, c := range commands {
		_, _ = conn.Write(c)
		mongoAnswer(t, rd)
	}
	_ = conn.Close()

	rec := e.databaseSession(t)
	if rec.Account != "ro" || rec.Database == nil || rec.Database.Kind != store.DatabaseMongoDB || rec.Database.Statements != 4 || rec.Database.Unrecorded != "" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	var lines []string
	for _, c := range e.statements(t, rec.ID) {
		lines = append(lines, record(c)+" | "+c.Database)
	}
	want := []string{
		`find orders {"state":"open","password":"***"} | 3 |  |  | shop`,
		`insert orders [2 documents] | 2 |  |  | shop`,
		`createUser bob {"pwd":"***","roles":[]} | -1 |  |  | admin`,
		`find nope | -1 |  | 26 NamespaceNotFound ns does not exist: shop.nope | shop`,
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	saw := srv.Saw()
	if strings.Contains(saw, "compression") || strings.Contains(saw, "admin.ro") || !strings.Contains(saw, "signed in orders_ro SCRAM-SHA-256") {
		t.Fatalf("the server saw %q", saw)
	}
	if got := e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Machine == store.DatabaseTarget("orders") }); len(got) != 1 {
		t.Fatalf("%d sessions: the watching connection is none", len(got))
	}
	e.noSecrets(t, password, "client-pa55word", "filter-s3cret", "b0b-s3cret", "doc-v4lue-1")
}

// TestDatabaseForwardMongoWatching: a driver's watching connection lives as long as the driver keeps
// it, past the handshake's time, and an awaited hello it lets the server stream is streamed (MongoDB 4.4's
// streaming protocol, which Node's driver and mongosh speak): an answer that ended the stream would be,
// to the driver, a failure of the server, and it would drop its connections and start over.
func TestDatabaseForwardMongoWatching(t *testing.T) { // not beside others: it changes a time all share
	defer func(was time.Duration) { dbHandshakeWait = was }(dbHandshakeWait)
	dbHandshakeWait = 300 * time.Millisecond
	srv := wiretest.Mongo(t, "orders_ro", "m0ngo-s3cret-Pa55", nil)
	e := engineEnv(t, store.DatabaseMongoDB, srv.Addr, "orders_ro", "m0ngo-s3cret-Pa55", "shop")
	watch := e.forward(t, "27017")
	rd := bufio.NewReader(watch)
	_, _ = watch.Write(mongoQueryMsg(1, bson.Document(bson.Int32("isMaster", 1), bson.Bool("helloOk", true),
		mongoClient())))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 {
		t.Fatalf("hello: %+v", d)
	}
	time.Sleep(2 * dbHandshakeWait) // a heartbeat later
	_, _ = watch.Write(mongoMsg(2, 0, bson.Document(bson.Int32("hello", 1), bson.String("$db", "admin"))))
	if d := mongoAnswer(t, rd); d.Num("ok") != 1 {
		t.Fatalf("a hello a heartbeat later: %+v", d)
	}
	awaited := bson.Document(bson.Int32("hello", 1), bson.Int32("maxAwaitTimeMS", 100),
		bson.Elem(bson.TypeDocument, "topologyVersion", bson.Document(bson.Int64("counter", 0))), bson.String("$db", "admin"))
	_, _ = watch.Write(mongoMsg(3, 1<<16, awaited)) // exhaustAllowed
	for i := range 5 {                              // half a second of answers, past the handshake's time
		h, rest, err := mongowire.ReadMessage(rd, 1<<20)
		if err != nil {
			t.Fatalf("streamed answer %d: %v", i, err)
		}
		if flags := binary.LittleEndian.Uint32(rest); binary.LittleEndian.Uint32(h[12:]) != mongowire.OpMsg || flags&2 == 0 {
			t.Fatalf("streamed answer %d says no more is to come: flags %#x", i, flags)
		}
	}
	_ = watch.Close()
	if saw := srv.Saw(); !strings.Contains(saw, "hello streamed") {
		t.Errorf("the server saw %q", saw)
	}
	if got := e.st.Sessions(10, func(r store.SessionRecord) bool { return r.Machine == store.DatabaseTarget("orders") }); len(got) != 0 {
		t.Errorf("%d sessions: a watching connection is none", len(got))
	}
}

// ---- SQL Server

// TestDatabaseForwardSQLServer: sqlcmd's PRELOGIN is answered without encryption, its LOGIN7's user
// names the account and its password is passed over; Beacon signs in (LOGIN7 alone inside TLS here),
// and each batch and sp_executesql is recorded with its rows or error, a password set out.
func TestDatabaseForwardSQLServer(t *testing.T) {
	t.Parallel()
	const password = "mssql-s3cret-Pa55"
	cfg := selfSigned(t)
	srv := wiretest.SQLServer(t, "orders_ro", password, tds.EncryptOff, cfg)
	e := engineEnv(t, store.DatabaseSQLServer, srv.Addr, "orders_ro", password, "orders")
	conn := e.forward(t, "1433")
	c := &tds.Conn{W: conn, R: conn, Size: tds.PacketSize}
	if err := c.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff)); err != nil {
		t.Fatal(err)
	}
	answer, err := c.Read(tds.TypeReply)
	if enc, _ := tds.PreloginEncryption(answer); err != nil || enc != tds.EncryptNotSup {
		t.Fatalf("PRELOGIN: %d %v", enc, err)
	}
	login := tds.Login7{TDSVersion: tds.Version74, PacketSize: 4096, Option1: 0xe0, Option2: 0x03, LCID: 0x0409, Host: "laptop", User: "ro",
		Password: "client-pa55word", App: "sqlcmd", Library: "ODBC"}
	if err := c.Send(tds.TypeLogin7, login.Bytes()); err != nil {
		t.Fatal(err)
	}
	if reply, err := c.Read(tds.TypeReply); err != nil || !strings.Contains(string(reply), string(tds.UCS2("Microsoft SQL Server"))) {
		t.Fatalf("LOGIN7: % x %v", reply, err)
	}
	batch := func(q string) {
		t.Helper()
		if err := c.Send(tds.TypeBatch, tds.BatchBody(q)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Read(tds.TypeReply); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	batch("SELECT 1")
	batch("SELECT bad")
	batch("UPDATE t SET x = 1")
	batch("CREATE LOGIN app WITH PASSWORD = 'n3w-l0gin-Pa55'")
	// sp_executesql, its statement an nvarchar(max) in chunks
	stmt := tds.UCS2("SELECT * FROM t")
	rpc := binary.LittleEndian.AppendUint32(nil, 22)
	rpc = binary.LittleEndian.AppendUint32(rpc, 18)
	rpc = binary.LittleEndian.AppendUint16(rpc, 2)
	rpc = binary.LittleEndian.AppendUint64(rpc, 0)
	rpc = binary.LittleEndian.AppendUint32(rpc, 1)
	rpc = binary.LittleEndian.AppendUint16(rpc, 0xffff)
	rpc = binary.LittleEndian.AppendUint16(rpc, 10)
	rpc = binary.LittleEndian.AppendUint16(rpc, 0)
	rpc = append(rpc, 0, 0)                                           // no name, status 0
	rpc = append(rpc, 0xe7, 0xff, 0xff, 0x09, 0x04, 0xd0, 0x00, 0x34) // nvarchar(max)
	rpc = binary.LittleEndian.AppendUint64(rpc, uint64(len(stmt)))
	rpc = binary.LittleEndian.AppendUint32(rpc, uint32(len(stmt)))
	rpc = append(rpc, stmt...)
	rpc = binary.LittleEndian.AppendUint32(rpc, 0)
	if err := c.Send(tds.TypeRPC, rpc); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()

	rec := e.databaseSession(t)
	if rec.Account != "ro" || rec.Database == nil || rec.Database.Kind != store.DatabaseSQLServer || rec.Database.Statements != 5 ||
		rec.Database.User != "orders_ro" || rec.Database.Name != "orders" || rec.Database.Unrecorded != "" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	var lines []string
	for _, c := range e.statements(t, rec.ID) {
		lines = append(lines, record(c))
	}
	want := []string{
		"SELECT 1 | 1 |  | ",
		"SELECT bad | -1 |  | 207 Invalid column name 'bad'.",
		"UPDATE t SET x = 1 | 3 |  | ",
		"CREATE LOGIN app WITH PASSWORD = '***' | -1 |  | ",
		"SELECT * FROM t | 2 |  | ",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if saw := srv.Saw(); !strings.Contains(saw, "login orders_ro database orders app sqlcmd") {
		t.Fatalf("the server saw %q", saw)
	}
	e.noSecrets(t, password, "client-pa55word", "n3w-l0gin-Pa55")

	// a client that requires encryption gives up; an account no rule gives is refused, saying why
	conn = e.forward(t, "1433")
	c = &tds.Conn{W: conn, R: conn, Size: tds.PacketSize}
	_ = c.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff))
	_, _ = c.Read(tds.TypeReply)
	login.User = "rw"
	_ = c.Send(tds.TypeLogin7, login.Bytes())
	reply, err := c.Read(tds.TypeReply)
	if err != nil {
		t.Fatal(err)
	}
	tr := tds.TokensOf(reply)
	if kind, _ := tr.Kind(); kind != tds.TokenError {
		t.Fatalf("a refusal: % x", reply)
	}
	if m, _ := tr.Message(); m.Number != 18456 || !strings.Contains(m.Message, "no access rule") {
		t.Fatalf("a refusal: %+v", m)
	}
}

// TestDatabaseForwardSQLServerEncrypted: to a server that encrypts everything, the client's TDS packets
// go on each in a TLS record of its own, as SQL Server reads them, however the client's bytes come: a
// batch of several packets in one write, here.
func TestDatabaseForwardSQLServerEncrypted(t *testing.T) {
	t.Parallel()
	const password = "mssql-s3cret-Pa55"
	srv := wiretest.SQLServer(t, "orders_ro", password, tds.EncryptReq, selfSigned(t))
	e := engineEnv(t, store.DatabaseSQLServer, srv.Addr, "orders_ro", password, "orders")
	conn := e.forward(t, "1433")
	c := &tds.Conn{W: conn, R: conn, Size: tds.PacketSize}
	if err := c.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatal(err)
	}
	login := tds.Login7{TDSVersion: tds.Version74, PacketSize: 4096, Option1: 0xe0, Option2: 0x03, LCID: 0x0409, User: "ro", Password: "any", App: "sqlcmd"}
	if err := c.Send(tds.TypeLogin7, login.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer // a batch of three packets, written at once
	long := &tds.Conn{W: &buf, Size: tds.PacketSize}
	if err := long.Send(tds.TypeBatch, tds.BatchBody("SELECT 2 -- "+strings.Repeat("x", tds.PacketSize))); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatalf("a batch of several packets: %v", err)
	}
	if err := c.Send(tds.TypeBatch, tds.BatchBody("SELECT 1")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(tds.TypeReply); err != nil {
		t.Fatalf("after it: %v", err)
	}
	_ = conn.Close()
	rec := e.databaseSession(t)
	if rec.Database == nil || rec.Database.Statements != 2 || rec.Database.Unrecorded != "" {
		t.Fatalf("session: %+v %+v", rec, rec.Database)
	}
	if saw := srv.Saw(); strings.Contains(saw, "not one TDS packet") || !strings.HasSuffix(saw, "\nSELECT 1") {
		t.Fatalf("the server saw %q", saw)
	}
	e.noSecrets(t, password)
}

// ---- run_command and the check

// TestRunCommandEngines: one command on each engine, its result as data, recorded, its output kept.
func TestRunCommandEngines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	who := Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code"}
	p := func(e *env) store.Principal { pr, _ := e.st.Principal("token:claude-code"); return pr }

	redis := wiretest.Redis(t, "orders_ro", "r3dis-pw-Pa55", nil)
	e := engineEnv(t, store.DatabaseRedis, redis.Addr, "orders_ro", "r3dis-pw-Pa55", "")
	r, err := e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: `SET k "a v4lue-not-kept"`})
	if err != nil || string(r.Reply) != `"OK"` || r.ReplyType != "OK" {
		t.Fatalf("SET: %+v %v", r, err)
	}
	if r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "GET k"}); err != nil || string(r.Reply) != `"a v4lue-not-kept"` || r.RowCount != 1 {
		t.Fatalf("GET: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); c.Command != "GET k" || c.Reply != "bulk string of 16 bytes" {
		t.Errorf("record: %+v", c)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "AUTH someone pa55-given-by-hand"})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := e.st.CommandRecord(r.Command); c.Command != "AUTH someone ***" {
		t.Errorf("AUTH's record: %+v", c)
	}
	if out, err := e.g.CommandOutputFor(ctx, p(e), r.Command, "", 0, 0); err != nil || strings.Contains(out.Output, "pa55-given-by-hand") {
		t.Errorf("AUTH's output: %+v %v", out, err)
	}
	// a line redis-cli would not read is not run, and its words are not kept: one may be a password
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: `AUTH someone "pa55-unbalanced`})
	if err != nil || r.Error == nil {
		t.Fatalf("an unbalanced quote: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); c.Command != "AUTH [beacon: not read as a command, 29 bytes]" {
		t.Errorf("an unbalanced quote's record: %+v", c)
	}
	// CONFIG GET answers requirepass, the password Beacon keeps for the default user: neither the answer
	// nor the output holds it
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "config get *"})
	if err != nil || string(r.Reply) != `["requirepass","***","maxmemory","0"]` {
		t.Fatalf("CONFIG GET: %s %+v %v", r.Reply, r, err)
	}
	if out, err := e.g.CommandOutputFor(ctx, p(e), r.Command, "", 0, 0); err != nil || strings.Contains(out.Output, "r3dis-pw-Pa55") || !strings.Contains(out.Output, `"***"`) {
		t.Errorf("CONFIG GET's output: %+v %v", out, err)
	}
	if got := redisReplySecrets("CONFIG GET requirepass", json.RawMessage(`{"requirepass":"pw","maxmemory":"0"}`)); string(got) != `{"maxmemory":"0","requirepass":"***"}` {
		t.Errorf("CONFIG GET's map in RESP3: %s", got)
	}
	if got := redisReplySecrets("GET requirepass", json.RawMessage(`"pw"`)); string(got) != `"pw"` {
		t.Errorf("another command's reply: %s", got)
	}
	// ACL GETUSER and ACL LIST answer the password's hash: neither the answer nor the output holds it
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("r3dis-pw-Pa55")))
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "ACL GETUSER orders_ro"})
	if err != nil || string(r.Reply) != `["flags",["on"],"passwords",["***"],"commands","+@all"]` {
		t.Fatalf("ACL GETUSER: %s %+v %v", r.Reply, r, err)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "acl list"})
	if err != nil || string(r.Reply) != `["user orders_ro on #`+strings.Repeat("*", 64)+` ~* &* +@all"]` {
		t.Fatalf("ACL LIST: %s %+v %v", r.Reply, r, err)
	}
	if got := redisReplySecrets("ACL GETUSER app", json.RawMessage(`{"flags":["on"],"passwords":["`+hash+`"],"commands":"+@all"}`)); string(got) != `{"commands":"+@all","flags":["on"],"passwords":["***"]}` {
		t.Errorf("ACL GETUSER's map in RESP3: %s", got)
	}
	e.noSecrets(t, "r3dis-pw-Pa55", "pa55-given-by-hand", "pa55-unbalanced", hash)

	mongo := wiretest.Mongo(t, "orders_ro", "m0ngo-pw-Pa55", nil)
	e = engineEnv(t, store.DatabaseMongoDB, mongo.Addr, "orders_ro", "m0ngo-pw-Pa55", "shop")
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: `{"find": "orders", "filter": {"state": "open"}}`})
	if err != nil || r.RowCount != 3 || !json.Valid(r.Reply) || !strings.Contains(string(r.Reply), `"$oid"`) || r.Name != "shop" {
		t.Fatalf("find: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); c.Command != `find orders {"state":"open"}` || c.Rows == nil || *c.Rows != 3 || c.Database != "shop" {
		t.Errorf("record: %+v", c)
	}
	if out, err := e.g.CommandOutputFor(ctx, p(e), r.Command, "", 0, 0); err != nil || !strings.Contains(out.Output, `"firstBatch"`) {
		t.Errorf("output: %+v %v", out, err)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: `{"find": "big"}`, Rows: 5})
	if err != nil || !r.Truncated || r.Next == "" {
		t.Fatalf("big: %+v %v", r, err)
	}
	// mongosh's syntax, which is not JSON, is not run, and its fields are not kept: one may be a password
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: `{createUser: "app", pwd: "m0ngo-shell-Pa55", roles: []}`})
	if err != nil || r.Error == nil || r.Error.Code != "BadValue" {
		t.Fatalf("mongosh's syntax: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); c.Command != "createUser [beacon: not read as a command, 55 bytes]" {
		t.Errorf("mongosh's syntax's record: %+v", c)
	}
	e.noSecrets(t, "m0ngo-pw-Pa55", "m0ngo-shell-Pa55")

	mssql := wiretest.SQLServer(t, "orders_ro", "mssql-pw-Pa55", tds.EncryptNotSup, nil)
	e = engineEnv(t, store.DatabaseSQLServer, mssql.Addr, "orders_ro", "mssql-pw-Pa55", "orders")
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT * FROM t"})
	if err != nil || len(r.Columns) != 7 || len(r.Rows) != 2 || r.RowCount != 2 || *r.Rows[0][0] != "ä1" || r.Name != "orders" {
		t.Fatalf("SELECT: %+v %v", r, err)
	}
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "SELECT bad"})
	if err != nil || r.Error == nil || r.Error.Code != "207" {
		t.Fatalf("an error: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); !strings.HasPrefix(c.Error, "207 ") {
		t.Errorf("record: %+v", c)
	}
	// the server's message quotes the statement, a password it sets with it, as SQL Server's "Incorrect
	// syntax near" does: the record keeps the message without it
	r, err = e.g.RunSQL(ctx, who, "orders", SQLInput{Statement: "ALTER LOGIN app WITH PASSWORD = 'mssql-typed-Pa55'"})
	if err != nil || r.Error == nil || r.Error.Code != "102" {
		t.Fatalf("a password set, refused: %+v %v", r, err)
	}
	if c, _ := e.st.CommandRecord(r.Command); !strings.Contains(c.Error, "Incorrect syntax near") || strings.Contains(c.Error, "mssql-typed-Pa55") {
		t.Errorf("record: %+v", c)
	}
	e.noSecrets(t, "mssql-pw-Pa55", "mssql-typed-Pa55")
}

// TestCheckDatabaseEngines: the check signs in to each engine and says its version, or why not.
func TestCheckDatabaseEngines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	for _, c := range []struct {
		engine, version string
		addr            func(password string) string
	}{
		{store.DatabaseRedis, "Redis 7.2.4", func(pw string) string { return wiretest.Redis(t, "orders_ro", pw, nil).Addr }},
		{store.DatabaseMongoDB, "MongoDB 7.0.5", func(pw string) string { return wiretest.Mongo(t, "orders_ro", pw, nil).Addr }},
		{store.DatabaseSQLServer, "Microsoft SQL Server 16.0.4135", func(pw string) string {
			return wiretest.SQLServer(t, "orders_ro", pw, tds.EncryptNotSup, nil).Addr
		}},
	} {
		addr := c.addr("right-Pa55word")
		def := ""
		if c.engine == store.DatabaseSQLServer {
			def = "orders"
		}
		e := engineEnv(t, c.engine, addr, "orders_ro", "right-Pa55word", def)
		r, err := e.g.CheckDatabase(ctx, agent, "orders", "ro")
		if err != nil || r.Status != DatabaseCheckReady || r.Version != c.version || r.Engine != c.engine {
			t.Errorf("%s: %+v %v", c.engine, r, err)
		}
		wrong := "Wr0ng-pa55word"
		if _, err := e.st.PutDatabaseLogin("orders", "ro", store.DatabaseLoginChange{Password: &wrong}, nil, nil); err != nil {
			t.Fatal(err)
		}
		r, err = e.g.CheckDatabase(ctx, agent, "orders", "ro")
		if err != nil || r.Status != DatabaseCheckLoginRefused || strings.Contains(r.Problem, wrong) {
			t.Errorf("%s, a wrong password: %+v %v", c.engine, r, err)
		}
		if got := e.st.Sessions(10, func(store.SessionRecord) bool { return true }); len(got) != 0 {
			t.Errorf("%s: a check opened sessions", c.engine)
		}
		e.noSecrets(t, "right-Pa55word", wrong)
	}
}
