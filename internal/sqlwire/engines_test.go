package sqlwire

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bson"
	"github.com/openlinkos/beacon/internal/mongowire"
	"github.com/openlinkos/beacon/internal/sqlwire/wiretest"
	"github.com/openlinkos/beacon/internal/tds"
)

// Redis, MongoDB and SQL Server: signing in with the kept login (over TLS as the database says), running
// one statement or command, and the server's sides that answer a client's own sign-in.

func connectTo(t *testing.T, s Server, l Login, database string) (*Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return Connect(ctx, s, l, database, nil)
}

func query(t *testing.T, c *Conn, statement string, lim Limits) Result {
	t.Helper()
	r, err := c.Query(context.Background(), statement, lim)
	if err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
	return r
}

func TestRedis(t *testing.T) {
	const password = "r3dis-Pa55-word"
	cfg, ca := testPKI(t)
	acl := wiretest.Redis(t, "app", password, nil)
	legacy := wiretest.Redis(t, "", password, nil)
	secure := wiretest.Redis(t, "app", password, cfg)

	c, err := connectTo(t, server(Redis, acl.Addr), Login{User: "app", Password: password}, "2")
	if err != nil {
		t.Fatal(err)
	}
	if v := c.ServerVersion(); v != "Redis 7.2.4" {
		t.Errorf("version %q", v)
	}
	for _, cs := range []struct{ cmd, reply, typ string }{
		{`SET greeting "hello world"`, `"OK"`, "OK"},
		{"GET greeting", `"hello world"`, "bulk string of 11 bytes"},
		{"GET nothing", `null`, "nil"},
		{"INCR n", `1`, "integer"},
		{"RPUSH l a b c", `3`, "integer"},
		{"LRANGE l 0 -1", `["a","b","c"]`, "array of 3 elements"},
		{"HSET h f1 v1 f2 v2", `2`, "integer"},
		{"HGETALL h", `["f1","v1","f2","v2"]`, "array of 4 elements"},
	} {
		r := query(t, c, cs.cmd, Limits{})
		if string(r.Reply) != cs.reply || r.ReplyType != cs.typ || r.Error != nil {
			t.Errorf("%s: %s %q %+v", cs.cmd, r.Reply, r.ReplyType, r.Error)
		}
	}
	if r := query(t, c, "LRANGE l 0 -1", Limits{Rows: 2}); !r.Truncated || string(r.Reply) != `["a","b"]` || r.RowCount != 3 {
		t.Errorf("cut: %s %+v", r.Reply, r)
	}
	if r := query(t, c, "NOPE x", Limits{}); r.Error == nil || r.Error.Code != "ERR" || !strings.Contains(r.Error.Message, "unknown command") {
		t.Errorf("an error: %+v", r.Error)
	}
	if r := query(t, c, `GET "unterminated`, Limits{}); r.Error == nil || !strings.Contains(r.Error.Message, "quote") {
		t.Errorf("a line redis-cli does not read: %+v", r.Error)
	}
	_ = c.Close()
	if !strings.Contains(acl.Saw(), "auth app\nSELECT 2\nINFO server\nSET greeting hello world") {
		t.Errorf("the server saw %q", acl.Saw())
	}

	// the password alone, as the user default, which a login keeps as its user name (or none): AUTH
	// with the password alone, which a Redis before 6 also reads; and refused, without the password in
	// the error
	for _, user := range []string{"", "default"} {
		if c, err := connectTo(t, server(Redis, legacy.Addr), Login{User: user, Password: password}, ""); err != nil {
			t.Errorf("requirepass as %q: %v", user, err)
		} else {
			_ = c.Close()
		}
	}
	// a user that may not run INFO (+@read alone) still says the version, from HELLO
	reader := wiretest.Redis(t, "reader", password, nil)
	if c, err := connectTo(t, server(Redis, reader.Addr), Login{User: "reader", Password: password}, ""); err != nil {
		t.Errorf("reader: %v", err)
	} else {
		if v := c.ServerVersion(); v != "Redis 7.2.4" {
			t.Errorf("reader's version %q", v)
		}
		_ = c.Close()
	}
	_, err = connectTo(t, server(Redis, acl.Addr), Login{User: "app", Password: "wrong-pa55word"}, "")
	if !errors.Is(err, ErrSignIn) {
		t.Errorf("a wrong password: %v", err)
	}
	noPassword(t, "redis", err, "wrong-pa55word")
	if _, err := connectTo(t, server(Redis, acl.Addr), Login{User: "app", Password: password}, "99"); !errors.Is(err, ErrSignIn) {
		t.Errorf("a database out of range: %v", err)
	}

	// TLS from the start, checked
	s := server(Redis, secure.Addr)
	s.TLS, s.CA = TLSVerify, ca
	if c, err := connectTo(t, s, Login{User: "app", Password: password}, ""); err != nil {
		t.Errorf("TLS: %v", err)
	} else {
		_ = c.Close()
	}
	s.CA = ""
	if _, err := connectTo(t, s, Login{User: "app", Password: password}, ""); !errors.Is(err, ErrTLS) {
		t.Errorf("an unknown CA: %v", err)
	}
}

func TestRedisJSON(t *testing.T) {
	for _, cs := range []struct {
		r    string
		want string
	}{
		{"%2\r\n+a\r\n:1\r\n$1\r\nb\r\n#t\r\n", `{"a":1,"b":true}`},
		{",3.5\r\n", `3.5`},
		{",inf\r\n", `"inf"`},
		{"~2\r\n+x\r\n_\r\n", `["x",null]`},
		{"$3\r\na\xffb\r\n", `"a\\xffb"`},
		{"(123456789012345678901234567890\r\n", `"123456789012345678901234567890"`},
		{":9007199254740991\r\n", `9007199254740991`},
		{":9007199254740993\r\n", `"9007199254740993"`},
		{":-9007199254740993\r\n", `"-9007199254740993"`},
		{"=7\r\ntxt:abc\r\n", `"abc"`},
	} {
		c := &Conn{engine: Redis, rd: bufio.NewReader(strings.NewReader(cs.r))}
		c.conn = discardConn{}
		r, err := c.redisQuery("X", Limits{}.orDefaults())
		if err != nil || string(r.Reply) != cs.want || !json.Valid(r.Reply) {
			t.Errorf("%q: %s %v", cs.r, r.Reply, err)
		}
	}
}

// discardConn takes what is written and reads nothing.
type discardConn struct{ net.Conn }

func (discardConn) Write(b []byte) (int, error) { return len(b), nil }

func TestMongoDB(t *testing.T) {
	const password = "m0ngo-Pa55-word"
	cfg, ca := testPKI(t)
	srv := wiretest.Mongo(t, "app", password, nil)
	secure := wiretest.Mongo(t, "app", password, cfg)

	c, err := connectTo(t, server(MongoDB, srv.Addr), Login{User: "app", Password: password}, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if v := c.ServerVersion(); v != "MongoDB 7.0.5" {
		t.Errorf("version %q", v)
	}
	r := query(t, c, `{"find": "orders", "filter": {"state": "open", "at": {"$gte": {"$date": "2026-12-07T00:00:00Z"}}}}`, Limits{})
	var got struct {
		Cursor struct {
			FirstBatch []map[string]any `json:"firstBatch"`
			ID         int64            `json:"id"`
		} `json:"cursor"`
		OK float64 `json:"ok"`
	}
	if err := json.Unmarshal(r.Reply, &got); err != nil || len(got.Cursor.FirstBatch) != 3 || r.RowCount != 3 || r.Error != nil || got.OK != 1 {
		t.Fatalf("find: %s %v %+v", r.Reply, err, r)
	}
	if !strings.Contains(string(r.Reply), `"_id":{"$oid":"000000000000000000000001"}`) || !strings.Contains(string(r.Reply), `"at":{"$date":"2024-12-07T09:30:00.001Z"}`) {
		t.Errorf("relaxed Extended JSON: %s", r.Reply)
	}
	// a cursor left open: its first batch, cut to the rows asked for, the cursor closed
	r = query(t, c, `{"find": "big"}`, Limits{Rows: 10})
	if !r.Truncated || r.RowCount != 101 || strings.Count(string(r.Reply), `"$oid"`) != 10 {
		t.Errorf("big: %d %t %s", r.RowCount, r.Truncated, r.Reply)
	}
	if !strings.Contains(srv.Saw(), `{"killCursors":"big","cursors":[42],"$db":"shop"}`) {
		t.Errorf("the cursor was not closed: %s", srv.Saw())
	}
	if r := query(t, c, `{"insert": "orders", "documents": [{"a": 1}, {"a": 2}]}`, Limits{}); r.RowCount != 2 || r.Error != nil {
		t.Errorf("insert: %+v", r)
	}
	if r := query(t, c, `{"find": "nope"}`, Limits{}); r.Error == nil || r.Error.Code != "26" || r.Error.State != "NamespaceNotFound" {
		t.Errorf("an error: %+v", r.Error)
	}
	if r := query(t, c, `{"find": `, Limits{}); r.Error == nil || r.Error.Code != "BadValue" {
		t.Errorf("not JSON: %+v", r.Error)
	}
	_ = c.Close()
	if !strings.Contains(srv.Saw(), "signed in app SCRAM-SHA-256") || !strings.Contains(srv.Saw(), "hello asked the mechanisms of admin.app") {
		t.Errorf("the server saw %q", srv.Saw())
	}

	_, err = connectTo(t, server(MongoDB, srv.Addr), Login{User: "app", Password: "wrong-pa55word"}, "")
	if !errors.Is(err, ErrSignIn) {
		t.Errorf("a wrong password: %v", err)
	}
	noPassword(t, "mongodb", err, "wrong-pa55word")

	s := server(MongoDB, secure.Addr)
	s.TLS, s.CA = TLSVerify, ca
	if c, err := connectTo(t, s, Login{User: "app", Password: password}, ""); err != nil {
		t.Errorf("TLS: %v", err)
	} else {
		_ = c.Close()
	}
}

// The server's side of MongoDB: a client's request read, answered, and passed on without what would
// sign it in.
func TestMongoRequest(t *testing.T) {
	doc := bson.Document(bson.Int32("hello", 1), bson.String("saslSupportedMechs", "admin.ro"), bson.Elem(bson.TypeArray, "compression",
		bson.Document(bson.String("0", "zlib"))), bson.String("$db", "admin"))
	msg := mongowire.Message(5, 0, 1<<16, doc)
	req, err := ReadMongoRequest(bufio.NewReader(strings.NewReader(string(msg))), 1<<20)
	if err != nil || req.Name() != "hello" || req.DB != "admin" || req.ID() != 5 {
		t.Fatalf("%+v %v", req, err)
	}
	out := req.Without(1<<16, "saslSupportedMechs", "compression")
	again, err := ReadMongoRequest(bufio.NewReader(strings.NewReader(string(out.Raw))), 1<<20)
	if err != nil || again.Flags != 0 || again.Name() != "hello" {
		t.Fatalf("without: %+v %v", again, err)
	}
	if _, _, ok := bson.Find(again.Doc, "saslSupportedMechs"); ok {
		t.Error("the user's mechanisms are still asked for")
	}
	// OP_QUERY, as drivers say their first hello, answered with OP_REPLY
	q := binary.LittleEndian.AppendUint32(nil, 0)
	q = append(append(q, "admin.$cmd"...), 0)
	q = append(q, make([]byte, 8)...)
	q = append(q, bson.Document(bson.Int32("isMaster", 1))...)
	full := binary.LittleEndian.AppendUint32(nil, uint32(16+len(q)))
	full = binary.LittleEndian.AppendUint32(full, 9)
	full = binary.LittleEndian.AppendUint32(full, 0)
	full = binary.LittleEndian.AppendUint32(full, mongowire.OpQuery)
	req, err = ReadMongoRequest(bufio.NewReader(strings.NewReader(string(append(full, q...)))), 1<<20)
	if err != nil || req.Name() != "isMaster" || req.DB != "admin" {
		t.Fatalf("OP_QUERY: %+v %v", req, err)
	}
	var b strings.Builder
	if err := MongoAnswer(&b, req, bson.Document(bson.Double("ok", 1))); err != nil {
		t.Fatal(err)
	}
	if h := []byte(b.String()); binary.LittleEndian.Uint32(h[12:]) != mongowire.OpReply || binary.LittleEndian.Uint32(h[8:]) != 9 {
		t.Errorf("OP_REPLY: % x", h[:16])
	}
}

func TestSQLServer(t *testing.T) {
	const password = "mssql-Pa55-word"
	cfg, ca := testPKI(t)
	plain := wiretest.SQLServer(t, "app", password, tds.EncryptNotSup, nil)
	loginOnly := wiretest.SQLServer(t, "app", password, tds.EncryptOff, cfg)
	required := wiretest.SQLServer(t, "app", password, tds.EncryptReq, cfg)

	for name, addr := range map[string]string{"plain": plain.Addr, "login only": loginOnly.Addr, "required": required.Addr} {
		c, err := connectTo(t, server(SQLServer, addr), Login{User: "app", Password: password}, "orders")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v := c.ServerVersion(); v != "Microsoft SQL Server 16.0.4135" || c.Database() != "orders" {
			t.Errorf("%s: version %q, database %q", name, v, c.Database())
		}
		if r := query(t, c, "SELECT 1", Limits{}); len(r.Rows) != 1 || *r.Rows[0][0] != "1" || r.RowCount != 1 || r.Columns[0].Type != "int" {
			t.Errorf("%s: %+v", name, r)
		}
		// a batch of several packets, each a TLS record of its own when encrypted, as SQL Server reads them
		long := "SELECT 2 -- " + strings.Repeat("x", 3*tds.PacketSize)
		if r := query(t, c, long, Limits{}); r.Error == nil || r.Error.Code != "102" {
			t.Errorf("%s: a long batch: %+v", name, r.Error)
		}
		if r := query(t, c, "SELECT 1", Limits{}); r.RowCount != 1 {
			t.Errorf("%s: after a long batch: %+v", name, r)
		}
		_ = c.Close()
	}
	for _, srv := range []*wiretest.Server{loginOnly, required} {
		if strings.Contains(srv.Saw(), "not one TDS packet") {
			t.Errorf("the server saw %q", srv.Saw())
		}
	}
	c, err := connectTo(t, server(SQLServer, plain.Addr), Login{User: "app", Password: password}, "")
	if err != nil {
		t.Fatal(err)
	}
	r := query(t, c, "SELECT * FROM t", Limits{})
	want := []string{"ä1", "2026-12-07 09:30:00.1234567", "12.34", "6F9619FF-8B86-D011-B42D-00C04FC964FF", "0x0102", "1.0000", "1"}
	if len(r.Rows) != 2 || r.RowCount != 2 || len(r.Columns) != 7 {
		t.Fatalf("rows: %+v", r)
	}
	for i, w := range want {
		if r.Rows[0][i] == nil || *r.Rows[0][i] != w || r.Rows[1][i] != nil {
			got := "<nil>"
			if r.Rows[0][i] != nil {
				got = *r.Rows[0][i]
			}
			t.Errorf("column %s: %q, want %s", r.Columns[i].Name, got, w)
		}
	}
	if types := []string{r.Columns[0].Type, r.Columns[1].Type, r.Columns[2].Type, r.Columns[3].Type, r.Columns[4].Type}; strings.Join(types, " ") !=
		"nvarchar datetime2 decimal uniqueidentifier varbinary" {
		t.Errorf("types: %v", types)
	}
	if r := query(t, c, "SELECT * FROM t", Limits{Rows: 1}); len(r.Rows) != 1 || !r.Truncated || r.RowCount != 2 {
		t.Errorf("cut: %+v", r)
	}
	if r := query(t, c, "UPDATE t SET x = 1", Limits{}); r.RowCount != 3 || r.Columns != nil {
		t.Errorf("update: %+v", r)
	}
	if r := query(t, c, "SELECT bad", Limits{}); r.Error == nil || r.Error.Code != "207" || !strings.Contains(r.Error.Message, "Invalid column") {
		t.Errorf("an error: %+v", r.Error)
	}
	if query(t, c, "USE other", Limits{}); c.Database() != "other" {
		t.Errorf("the database: %q", c.Database())
	}
	_ = c.Close()

	_, err = connectTo(t, server(SQLServer, plain.Addr), Login{User: "app", Password: "wrong-pa55word"}, "")
	if !errors.Is(err, ErrSignIn) || !strings.Contains(err.Error(), "18456") {
		t.Errorf("a wrong password: %v", err)
	}
	noPassword(t, "sqlserver", err, "wrong-pa55word")
	s := server(SQLServer, required.Addr)
	s.TLS, s.CA, s.ServerName = TLSVerify, ca, "db.example.com"
	if c, err := connectTo(t, s, Login{User: "app", Password: password}, ""); err != nil {
		t.Errorf("TLS verified: %v", err)
	} else {
		_ = c.Close()
	}
	s = server(SQLServer, plain.Addr)
	s.TLS = TLSRequire
	if _, err := connectTo(t, s, Login{User: "app", Password: password}, ""); !errors.Is(err, ErrTLS) {
		t.Errorf("TLS of a server that cannot: %v", err)
	}
}

// The server's side of SQL Server: a client's PRELOGIN answered without encryption, its LOGIN7 read
// without its password, Beacon signed in mirroring it, and the client told with the server's answer.
func TestTDSAccept(t *testing.T) {
	const password = "mssql-Pa55-word"
	cfg, _ := testPKI(t)
	srv := wiretest.SQLServer(t, "app", password, tds.EncryptOff, cfg)
	client, beacon := tcpPair(t)
	done := make(chan error, 1)
	go func() {
		login, err := TDSAccept(beacon)
		if err != nil {
			done <- err
			return
		}
		if login.User != "ro" || login.Database != "orders" || login.App != "sqlcmd" {
			done <- errors.New("the LOGIN7 read: " + login.User + " " + login.Database + " " + login.App)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := ConnectAs(ctx, server(SQLServer, srv.Addr), Login{User: "app", Password: password}, login.Database, login)
		if err != nil {
			done <- err
			return
		}
		done <- TDSWelcome(beacon, c)
	}()
	tc := &tds.Conn{W: client, R: client, Size: tds.PacketSize}
	if err := tc.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff)); err != nil {
		t.Fatal(err)
	}
	answer, err := tc.Read(tds.TypeReply)
	if err != nil {
		t.Fatal(err)
	}
	if enc, err := tds.PreloginEncryption(answer); err != nil || enc != tds.EncryptNotSup {
		t.Fatalf("encryption %d %v", enc, err)
	}
	login := tds.Login7{TDSVersion: tds.Version74, PacketSize: 4096, Option1: 0xe0, Option2: 0x03, LCID: 0x0409, Host: "laptop", User: "ro",
		Password: "anything", App: "sqlcmd", Server: "127.0.0.1,11433", Library: "ODBC", Database: "orders"}
	if err := tc.Send(tds.TypeLogin7, login.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	reply, err := tc.Read(tds.TypeReply)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reply), string(tds.UCS2("Microsoft SQL Server"))) {
		t.Errorf("the welcome is not the server's answer: % x", reply)
	}
	if !strings.Contains(srv.Saw(), "login app database orders app sqlcmd") {
		t.Errorf("the server saw %q", srv.Saw())
	}
	var b strings.Builder
	if err := TDSRefuse(&b, 18456, "beacon: no"); err != nil {
		t.Fatal(err)
	}
	tr := tds.TokensOf([]byte(b.String())[8:])
	if kind, _ := tr.Kind(); kind != tds.TokenError {
		t.Fatalf("a refusal: %x", kind)
	}
	if m, err := tr.Message(); err != nil || m.Number != 18456 || m.Message != "beacon: no" {
		t.Errorf("a refusal: %+v %v", m, err)
	}
}
