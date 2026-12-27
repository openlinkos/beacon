package sshgate

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"runtime"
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

// On a connection signed in with a login Beacon keeps, whichever the engine, nothing runs without a
// record: a statement of any size is recorded, cut with its size, and those after it too; what Beacon
// cannot read does not reach the server and ends the session, whose record says why.

// commands are the texts of a session's command records.
func (e *env) commands(t *testing.T, id string) []string {
	t.Helper()
	var out []string
	for _, c := range e.statements(t, id) {
		out = append(out, c.Command)
	}
	return out
}

// unread checks that the session on the database was ended because it could not be read further, for why.
func (e *env) unread(t *testing.T, why string) store.SessionRecord {
	t.Helper()
	rec := e.databaseSession(t)
	if rec.Stopped != store.StoppedUnread || rec.Database == nil || rec.Database.Unrecorded != why {
		t.Errorf("the session was stopped %q, its statements unrecorded for %+v; want %q for %q", rec.Stopped, rec.Database, store.StoppedUnread, why)
	}
	return rec
}

// hangsUp checks that Beacon closes the connection, and is what the client read until then.
func hangsUp(t *testing.T, conn net.Conn) string {
	t.Helper()
	read := make(chan string, 1)
	go func() { b, _ := io.ReadAll(conn); read <- string(b) }()
	select {
	case s := <-read:
		return s
	case <-time.After(testWait):
		t.Error("the connection stayed open")
		_ = conn.Close()
		return <-read
	}
}

func TestCustodyPostgresLargeStatement(t *testing.T) {
	t.Parallel()
	const password = "pg-s3cret-Pa55"
	f := pgCustodyServer(t, "orders_ro", password)
	e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
	conn := e.forward(t, "5432")
	r := bufio.NewReader(conn)
	_, _ = conn.Write(pgStartup("user", "ro", "database", "orders"))
	pgUntilReady(t, r)
	large := "SELECT 1 -- " + strings.Repeat("x", 3<<20)
	for _, q := range []string{large, "UPDATE t SET x = 1"} {
		_, _ = conn.Write(pgMsg('Q', cstr(q)))
		pgUntilReady(t, r)
	}
	_, _ = conn.Write(pgMsg('P', cstr("s"), cstr(large), be16(0)))
	_, _ = conn.Write(pgMsg('S'))
	pgUntilReady(t, r)
	_, _ = conn.Write(pgMsg('Q', cstr("UPDATE t SET x = 1")))
	pgUntilReady(t, r)
	_ = conn.Close()

	rec := e.databaseSession(t)
	got := e.commands(t, rec.ID)
	if len(got) != 4 || !strings.HasSuffix(got[0], fmt.Sprintf("[beacon: cut at 16 KiB of %d bytes]", len(large))) || got[1] != "UPDATE t SET x = 1" ||
		!strings.Contains(got[2], "[beacon: cut at 16 KiB of ") || got[3] != "UPDATE t SET x = 1" || rec.Stopped != "" || rec.Database.Unrecorded != "" {
		t.Fatalf("records %.300q, the session %+v", got, rec.Database)
	}
}

// What of PostgreSQL's messages Beacon cannot read ends the session, and does not reach the server.
func TestCustodyPostgresUnread(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		message []byte
		why     string
	}{
		"a message of no type a client sends": {pgMsg('y', cstr("UPDATE t SET x = 1")), store.UnrecordedUnknown},
		"a prepared statement's name over 1 MiB": {pgMsg('P', cstr(strings.Repeat("n", 1<<20)), cstr("UPDATE t SET x = 1"), be16(0)),
			store.UnrecordedTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			const password = "pg-s3cret-Pa55"
			f := pgCustodyServer(t, "orders_ro", password)
			e := dbEnv(t, store.DatabasePostgres, f.addr, "orders_ro", password)
			conn := e.forward(t, "5432")
			r := bufio.NewReader(conn)
			_, _ = conn.Write(pgStartup("user", "ro", "database", "orders"))
			pgUntilReady(t, r)
			_, _ = conn.Write(pgMsg('Q', cstr("SELECT 1")))
			pgUntilReady(t, r)
			_, _ = conn.Write(append(c.message, pgMsg('Q', cstr("UPDATE t SET x = 2"))...))
			hangsUp(t, conn)
			rec := e.unread(t, c.why)
			if got := e.commands(t, rec.ID); len(got) != 1 || strings.Contains(f.all(), "UPDATE") {
				t.Fatalf("records %q; the server saw %q", got, f.all())
			}
		})
	}
}

// A function call runs a function by its number, without a statement: it is recorded with that.
func TestPostgresFunctionCall(t *testing.T) {
	t.Parallel()
	p := newPostgresAnswers("u", "d")
	arg := []byte("DELETE FROM orders RETURNING 1") // query_to_xml's
	body := append(append(append(append(append(be32(2923), be16(1)...), be16(0)...), be16(1)...), be32(len(arg))...), arg...)
	p.client(pgMsg('F', append(body, be16(0)...)))
	p.server(pgMsg('V', be32(4), []byte("done")))
	p.server(pgMsg('Z', []byte{'I'}))
	if len(p.r.found) != 1 || p.r.found[0].text != "-- a function call, of the function numbered 2923 (pg_proc's oid)" || !p.r.found[0].answered || p.r.done {
		t.Fatalf("found %+v, stopped %t %q", p.r.found, p.r.done, p.r.why)
	}
}

func heapMiB() int {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int(m.HeapAlloc >> 20)
}

// A client that sends on without a sync, or without waiting for an answer, holds a bounded amount of
// Beacon's memory: what waits is recorded before its answer, in its order, and nothing is lost.
func TestDatabaseWaitingBounded(t *testing.T) { // not beside others: it reads what memory the whole process has taken
	before := heapMiB()
	p := newPostgresAnswers("u", "d")
	large := append(pgMsg('P', cstr(""), cstr("SELECT 1 -- "+strings.Repeat("x", 1<<20-100)), be16(0)), pgMsg('H')...)
	found := 0
	for range 600 {
		p.client(large)
		found, p.r.found = found+len(p.r.found), nil
	}
	if took := heapMiB() - before; took > 40 {
		t.Errorf("600 MiB of statements without a sync hold %d MiB", took)
	}
	p.client(pgMsg('S'))
	p.server(pgMsg('Z', []byte{'I'}))
	p.r.flush()
	if found += len(p.r.found); found != 600 {
		t.Errorf("%d of 600 statements found", found)
	}
	// the statements after are told their own answers
	p.r.found = nil
	p.client(pgMsg('Q', cstr("UPDATE t SET x = 1")))
	p.server(append(pgMsg('C', cstr("UPDATE 3")), pgMsg('Z', []byte{'I'})...))
	if len(p.r.found) != 1 || p.r.found[0].rows == nil || *p.r.found[0].rows != 3 {
		t.Errorf("after them: %+v", p.r.found)
	}
	runtime.KeepAlive(p)

	p = newPostgresAnswers("u", "d") // syncs alone, 5 bytes each
	before = heapMiB()
	syncs := bytes.Repeat(pgMsg('S'), 1<<16)
	for range 32 {
		p.client(syncs)
	}
	if took := heapMiB() - before; took > 8 {
		t.Errorf("two million syncs hold %d MiB", took)
	}
	for range 32 {
		p.server(bytes.Repeat(pgMsg('Z', []byte{'I'}), 1<<16))
	}
	if len(p.r.pending) != 0 || p.r.held != 0 {
		t.Errorf("%d units wait after every answer, holding %d", len(p.r.pending), p.r.held)
	}

	q := newPullProtocol("u", "d", nil, readRedisReplies) // Redis's, without reading a reply
	defer q.close()
	found = 0
	for i := range 100_000 {
		q.r.sent(dbStatement{text: fmt.Sprintf("GET k%d", i)}, false)
		for _, f := range q.r.found {
			if want := fmt.Sprintf("GET k%d", found); f.text != want {
				t.Fatalf("found %q, want %q", f.text, want)
			}
			found++
		}
		q.r.found = nil
	}
	if q.r.held > maxDBHeld || found == 0 {
		t.Errorf("%d bytes held, %d found", q.r.held, found)
	}
	q.server(bytes.Repeat([]byte("+OK\r\n"), found))
	if len(q.r.found) != 0 {
		t.Errorf("the replies of commands recorded before gave %+v", q.r.found[0])
	}
	q.server([]byte("+LAST\r\n"))
	if want := fmt.Sprintf("GET k%d", found); len(q.r.found) != 1 || q.r.found[0].text != want || q.r.found[0].reply != "simple string" {
		t.Errorf("the next reply: %+v", q.r.found)
	}
}

// A procedure's loop answers with as many results as it likes: each is counted, not kept.
func TestAnswerCountsBounded(t *testing.T) {
	t.Parallel()
	r := dbReading{answers: true}
	r.statementIn([]byte("CALL loop()"), false, true)
	for range maxDBCounts * 4 {
		r.completed(1)
	}
	if n := cap(r.pending[0].counts); n > 2*maxDBCounts {
		t.Errorf("%d counts kept", n)
	}
	r.ended()
	if len(r.found) != 1 || r.found[0].rows == nil || *r.found[0].rows != maxDBCounts*4 {
		t.Errorf("found %+v", r.found)
	}
}

func TestCustodyMySQL(t *testing.T) {
	t.Parallel()
	const password = "my-s3cret-Pa55"
	open := func(t *testing.T) (*env, *custodyDB, net.Conn) {
		f := myCustodyServer(t, "orders_ro", password)
		e := dbEnv(t, store.DatabaseMySQL, f.addr, "orders_ro", password)
		conn := e.forward(t, "3306")
		if _, _, err := myRead(conn); err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write(myLoginPacket(uint32(myProtocol41|mySecureConnection|myConnectWithDB|1<<19), "ro", "", "orders"))
		if _, _, err := myRead(conn); err != nil {
			t.Fatal(err)
		}
		return e, f, conn
	}
	t.Run("a large statement", func(t *testing.T) {
		e, _, conn := open(t)
		large := "UPDATE t SET y = '" + strings.Repeat("y", 2<<20) + "'"
		for _, q := range []string{large, "UPDATE t SET x = 1"} {
			_, _ = conn.Write(myPacket(0, []byte{myQuery}, []byte(q)))
			if _, _, err := myRead(conn); err != nil {
				t.Fatal(err)
			}
		}
		_ = conn.Close()
		rec := e.databaseSession(t)
		got := e.commands(t, rec.ID)
		if len(got) != 2 || !strings.HasSuffix(got[0], fmt.Sprintf("[beacon: cut at 16 KiB of %d bytes]", len(large))) || got[1] != "UPDATE t SET x = 1" || rec.Stopped != "" {
			t.Fatalf("records %.300q, stopped %q", got, rec.Stopped)
		}
	})
	// a command without a statement is recorded; one sent as the client leaves, unanswered, too
	t.Run("commands", func(t *testing.T) {
		e, _, conn := open(t)
		for _, c := range [][]byte{append([]byte{myDropDB}, "shop"...), {myProcessKill, 7, 0, 0, 0}, {0x0e}} {
			_, _ = conn.Write(myPacket(0, c))
			if _, _, err := myRead(conn); err != nil {
				t.Fatal(err)
			}
		}
		_, _ = conn.Write(myPacket(0, []byte{myQuery}, []byte("UPDATE t SET x = 1")))
		_ = conn.Close()
		rec := e.databaseSession(t)
		if got := e.commands(t, rec.ID); strings.Join(got, "\n") != "DROP DATABASE `shop` -- COM_DROP_DB\nKILL 7 -- COM_PROCESS_KILL\nUPDATE t SET x = 1" {
			t.Fatalf("records %q", got)
		}
	})
	for name, message := range map[string][]byte{
		"a command MySQL has not":                 myPacket(0, []byte{0x40}, []byte("UPDATE t SET x = 1")),
		"another protocol (COM_CLONE)":            myPacket(0, []byte{myClone}),
		"a packet numbered as none asked for was": myPacket(3, []byte{myQuery}, []byte("UPDATE t SET x = 1")),
	} {
		t.Run(name, func(t *testing.T) {
			e, f, conn := open(t)
			_, _ = conn.Write(append(message, myPacket(0, []byte{myQuery}, []byte("UPDATE t SET x = 2"))...))
			hangsUp(t, conn)
			e.unread(t, store.UnrecordedUnknown)
			if strings.Contains(f.all(), "UPDATE") {
				t.Errorf("the server saw %q", f.all())
			}
		})
	}
}

// A file sent for LOAD DATA LOCAL INFILE is no command, however many packets it has (their numbers start
// over after 255), and commands sent before the first is answered each take their own answer.
func TestMySQLFileAndPipeline(t *testing.T) {
	t.Parallel()
	m := newMySQLAnswers("u", "d", myProtocol41|mySecureConnection)
	const load = "LOAD DATA LOCAL INFILE 'orders.csv' INTO TABLE orders"
	m.client(myPacket(0, []byte{myQuery}, []byte(load)))
	m.server(myPacket(1, []byte{0xfb}, []byte("orders.csv")))
	seq := byte(2)
	for range 600 {
		m.client(myPacket(seq, []byte("1,DROP TABLE orders\n")))
		seq++
	}
	m.client(myPacket(seq))
	m.server(myPacket(seq+1, []byte{0, 200, 0, 2, 0, 0, 0}))
	m.client(append(myPacket(0, []byte{myQuery}, []byte("SELECT NULL")), myPacket(0, []byte{myQuery}, []byte("DELETE FROM t"))...))
	m.server(bytes.Join([][]byte{myPacket(1, []byte{1}), myPacket(2, []byte("\x03defcolumn")), myPacket(3, []byte{0xfe, 0, 0, 2, 0}),
		myPacket(4, []byte{0xfb}), myPacket(5, []byte{0xfe, 0, 0, 2, 0}), // a row that is NULL: no file is asked for
		myPacket(1, []byte{0, 7, 0, 2, 0, 0, 0})}, nil))
	m.client(myPacket(0, []byte{myQuery}, []byte("DELETE FROM u")))
	m.r.flush()
	var got []string
	for _, f := range m.r.found {
		rows := int64(-1)
		if f.rows != nil {
			rows = *f.rows
		}
		got = append(got, fmt.Sprintf("%s: %d %t", f.text, rows, f.answered))
	}
	want := load + ": 200 true\nSELECT NULL: 1 true\nDELETE FROM t: 7 true\nDELETE FROM u: -1 false"
	if m.r.done || strings.Join(got, "\n") != want {
		t.Fatalf("stopped %t %q, found\n%s\nwant\n%s", m.r.done, m.r.why, strings.Join(got, "\n"), want)
	}
}

func TestCustodyMongoUnread(t *testing.T) {
	t.Parallel()
	const password = "m0ngo-s3cret-Pa55"
	ping := mongoMsg(4, 0, bson.Document(bson.Int32("ping", 1), bson.String("$db", "shop")))
	insert := bson.Document(bson.String("insert", "orders"), bson.String("$db", "shop"))
	compressed := mongoMsg(5, 0, insert)
	binary.LittleEndian.PutUint32(compressed[12:], mongowire.OpCompressed)
	legacy := mongoMsg(5, 0, insert)
	binary.LittleEndian.PutUint32(legacy[12:], 2002) // OP_INSERT, which has no answer
	for name, c := range map[string]struct {
		message []byte
		why     string
	}{"compressed": {compressed, store.UnrecordedCompressed}, "of a protocol of old": {legacy, store.UnrecordedUnknown}} {
		t.Run(name, func(t *testing.T) {
			srv := wiretest.Mongo(t, "orders_ro", password, nil)
			e := engineEnv(t, store.DatabaseMongoDB, srv.Addr, "orders_ro", password, "shop")
			conn := e.forward(t, "27017")
			_, _ = conn.Write(ping)
			mongoAnswer(t, conn)
			_, _ = conn.Write(append(c.message, mongoMsg(6, 0, insert)...))
			hangsUp(t, conn)
			rec := e.unread(t, c.why)
			if got := e.commands(t, rec.ID); len(got) != 1 || strings.Contains(srv.Saw(), "insert") {
				t.Fatalf("records %q; the server saw %q", got, srv.Saw())
			}
		})
	}
}

// A command's statements are recorded wherever the message holds them: a driver sends an update's and a
// delete's as a document sequence.
func TestMongoSequences(t *testing.T) {
	t.Parallel()
	section := func(name string, docs ...[]byte) []byte {
		s := append([]byte(name), 0)
		for _, d := range docs {
			s = append(s, d...)
		}
		return append(binary.LittleEndian.AppendUint32([]byte{1}, uint32(4+len(s))), s...)
	}
	message := func(doc []byte, sections ...[]byte) []byte {
		m := append(mongoMsg(4, 0, doc), bytes.Join(sections, nil)...)
		binary.LittleEndian.PutUint32(m, uint32(len(m)))
		return m
	}
	q := func(state string, more ...[]byte) []byte {
		return bson.Document(append([][]byte{bson.Elem(bson.TypeDocument, "q", bson.Document(bson.String("state", state)))}, more...)...)
	}
	big := bson.Elem(bson.TypeDocument, "u", bson.Document(bson.String("v", strings.Repeat("v", 200<<10))))
	for want, m := range map[string][]byte{
		`delete orders {"state":"paid"}`: message(bson.Document(bson.String("delete", "orders")), section("deletes", q("paid", bson.Int32("limit", 0)))),
		`update orders {"state":"open"} … and 2 more`: message(bson.Document(bson.String("update", "orders")),
			section("updates", q("open", big), q("b", big), q("c"))),
		`insert orders [2 documents]`: message(bson.Document(bson.String("insert", "orders")), section("documents", q("a"), q("b"))),
		`bulkWrite shop.orders shop.items {"delete":0,"filter":{"state":"paid"},"multi":true} … and 1 more`: message(bson.Document(bson.Int32("bulkWrite", 1)),
			section("ops", bson.Document(bson.Int32("delete", 0), bson.Elem(bson.TypeDocument, "filter", bson.Document(bson.String("state", "paid"))), bson.Bool("multi", true)),
				bson.Document(bson.Int32("insert", 1), bson.Elem(bson.TypeDocument, "document", q("x")))),
			section("nsInfo", bson.Document(bson.String("ns", "shop.orders")), bson.Document(bson.String("ns", "shop.items")))),
	} {
		p := newPullProtocol("u", "d", readMongoRequests, readMongoReplies)
		p.client(m)
		p.r.flush()
		if len(p.r.found) != 1 || p.r.found[0].text != want {
			t.Errorf("found %.300v, want %q", p.r.found, want)
		}
		p.close()
	}
}

// rpcName is a procedure called by its name, and options none.
func rpcName(name string) []byte {
	u := tds.UCS2(name)
	return append(append(binary.LittleEndian.AppendUint16(nil, uint16(len(u)/2)), u...), 0, 0)
}

// rpcNumber is a procedure called by its number.
func rpcNumber(n uint16) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{0xff, 0xff}, n), 0, 0)
}

func rpcParam(name string, typeInfo, value []byte) []byte {
	u := tds.UCS2(name)
	return append(append(append(append([]byte{byte(len(u) / 2)}, u...), 0), typeInfo...), value...)
}

func rpcText(name, v string) []byte {
	u := tds.UCS2(v)
	return rpcParam(name, []byte{0xe7, 0x40, 0x1f, 9, 4, 0xd0, 0, 0x34}, append(binary.LittleEndian.AppendUint16(nil, uint16(len(u))), u...))
}

func rpcInt(name string, v uint32) []byte {
	return rpcParam(name, []byte{0x26, 4}, append([]byte{4}, binary.LittleEndian.AppendUint32(nil, v)...))
}

// tdsMessage is a request of type typ with its headers, in packets of at most 4096 bytes.
func tdsMessage(t *testing.T, typ byte, body []byte) []byte {
	t.Helper()
	head := binary.LittleEndian.AppendUint32(nil, 22)
	head = binary.LittleEndian.AppendUint32(head, 18)
	head = binary.LittleEndian.AppendUint16(head, 2)
	head = binary.LittleEndian.AppendUint64(head, 0)
	head = binary.LittleEndian.AppendUint32(head, 1)
	var b bytes.Buffer
	c := &tds.Conn{W: &b, R: &b, Size: tds.PacketSize}
	if err := c.Send(typ, append(head, body...)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The calls of SQL Server's RPC messages: a statement given to one of its own procedures by name or by
// number, under a parameter's name or its place, in whatever type; each call of a message that holds
// several; and past the parameters that are none, tables among them.
func TestSQLServerCalls(t *testing.T) {
	t.Parallel()
	ntext := func(v string) []byte { // as FreeTDS sends a statement: four bytes of length, no pointer
		u := tds.UCS2(v)
		return rpcParam("", []byte{0x63, 0xff, 0xff, 0xff, 0x7f, 9, 4, 0xd0, 0, 0x34}, append(binary.LittleEndian.AppendUint32(nil, uint32(len(u))), u...))
	}
	plp := func(v string) []byte {
		u := tds.UCS2(v)
		b := binary.LittleEndian.AppendUint64(nil, 0xfffffffffffffffe) // of unknown length, in two chunks
		b = append(binary.LittleEndian.AppendUint32(b, 10), u[:10]...)
		b = append(binary.LittleEndian.AppendUint32(b, uint32(len(u)-10)), u[10:]...)
		return rpcParam("", []byte{0xe7, 0xff, 0xff, 9, 4, 0xd0, 0, 0x34}, append(b, 0, 0, 0, 0))
	}
	table := rpcParam("@rows", []byte{0xf3, 0, 3, 'd', 0, 'b', 0, 'o', 0, 2, 'i', 0, 'd', 0}, bytes.Join([][]byte{
		{2, 0}, {0, 0, 0, 0, 0, 0, 0x26, 4, 0}, {0, 0, 0, 0, 0, 0, 0xe7, 20, 0, 9, 4, 0xd0, 0, 0x34, 0}, {0x10, 1, 0, 1, 0, 1}, {0},
		{1, 4, 7, 0, 0, 0, 2, 0, 'x', 0}, {1, 0, 0xff, 0xff}, {0}}, nil))
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	long := "SELECT '" + strings.Repeat("s", 100<<10) + "'"
	for _, c := range []struct {
		name string
		body []byte
		want []string
	}{
		{"by name", join(rpcName("sp_executesql"), rpcText("", "DELETE FROM dbo.orders")), []string{"DELETE FROM dbo.orders"}},
		{"by its whole name", join(rpcName("[master].[sys].[SP_ExecuteSQL];1"), rpcText("@statement", "DELETE FROM a")), []string{"DELETE FROM a"}},
		{"under the statement's name", join(rpcNumber(13), rpcInt("@handle", 0), rpcText("@stmt", "DELETE FROM b"), rpcText("@params", "")), []string{"DELETE FROM b"}},
		{"as ntext", join(rpcNumber(10), ntext("DELETE FROM c"), ntext("@p int"), rpcInt("@p", 1)), []string{"DELETE FROM c"}},
		{"in chunks", join(rpcNumber(10), plp("DELETE FROM d")), []string{"DELETE FROM d"}},
		{"several", join(rpcNumber(10), rpcText("", "INSERT 1"), rpcInt("@p", 1), []byte{0xff}, rpcNumber(12), rpcInt("", 3), []byte{0xff}, rpcNumber(10), table,
			[]byte{0xff}, rpcName("dbo.add_rows"), table, []byte{0xff}, rpcNumber(10), rpcText("", "DELETE FROM e")),
			[]string{"INSERT 1", "EXEC sp_executesql", "EXEC dbo.add_rows", "DELETE FROM e"}},
		{"a cursor's rows changed", join(rpcNumber(1), rpcInt("", 3)), []string{"EXEC sp_cursor"}},
		{"a statement prepared before", join(rpcNumber(12), rpcInt("", 3)), nil},
		{"a procedure's own", join(rpcName("dbo.close_day"), rpcText("@day", "2026-12-22")), []string{"EXEC dbo.close_day"}},
		{"a number not known", rpcNumber(99), []string{"EXEC -- the procedure numbered 99"}},
		{"long", join(rpcNumber(10), func() []byte {
			u := tds.UCS2(long)
			b := binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint64(nil, uint64(len(u))), uint32(len(u)))
			return rpcParam("", []byte{0xe7, 0xff, 0xff, 9, 4, 0xd0, 0, 0x34}, append(append(b, u...), 0, 0, 0, 0))
		}()), []string{long[:maxStatement] + fmt.Sprintf(" … [beacon: cut at 16 KiB of %d bytes]", len(long))}},
	} {
		p := newPullProtocol("u", "d", readTDSRequests, readTDSReplies)
		p.client(tdsMessage(t, tds.TypeRPC, c.body))
		if p.r.done || len(p.r.pending) != 1 || p.r.open != nil {
			t.Errorf("%s: stopped %t %q, %d units wait", c.name, p.r.done, p.r.why, len(p.r.pending))
		}
		p.r.flush()
		var got []string
		for _, f := range p.r.found {
			got = append(got, sqlTextOf(f.text, f.size))
		}
		if strings.Join(got, "\n") != strings.Join(c.want, "\n") || p.r.held != 0 {
			t.Errorf("%s: found %.200q, want %.200q (%d held)", c.name, got, c.want, p.r.held)
		}
		p.close()
	}

	p := newPullProtocol("u", "d", readTDSRequests, readTDSReplies) // a batch's text past what is kept
	defer p.close()
	p.client(tdsMessage(t, tds.TypeBatch, tds.UCS2(long)))
	p.client(tdsMessage(t, tds.TypeBatch, tds.UCS2("DELETE FROM f")))
	p.r.flush()
	if len(p.r.found) != 2 || p.r.found[0].size != len(long) || p.r.found[1].text != "DELETE FROM f" {
		t.Errorf("a long batch: %.200v", p.r.found)
	}
}

// The readers of MongoDB's, SQL Server's and Redis's messages take whatever comes: none panics, none loses
// its place for good, and what each finds stays within what a record keeps.
func TestPullReadersSurviveAnything(t *testing.T) {
	t.Parallel()
	type reader = func(*pullProtocol, io.Reader) error
	filter := bson.Document(bson.Elem(bson.TypeDocument, "q", bson.Document(bson.String("state", "open"))), bson.Int32("limit", 1))
	section := append(binary.LittleEndian.AppendUint32([]byte{1}, uint32(4+len("deletes")+1+2*len(filter))), "deletes\x00"...)
	mongo := append(append(append(mongoMsg(4, 0, bson.Document(bson.String("delete", "orders"), bson.String("$db", "shop"))), section...), filter...), filter...)
	binary.LittleEndian.PutUint32(mongo, uint32(len(mongo)))
	mongo = append(mongo, mongoMsg(5, 0, nestedExplain(3))...)
	calls := bytes.Join([][]byte{rpcName("sp_executesql"), rpcText("@stmt", "DELETE FROM t"), rpcInt("@p", 1), {0xff}, rpcNumber(11), rpcInt("", 0), rpcText("", ""), rpcText("", "SELECT 1")}, nil)
	sqlserver := append(tdsMessage(t, tds.TypeRPC, calls), tdsMessage(t, tds.TypeBatch, tds.UCS2("SELECT 1; SELECT 2"))...)
	answer := bson.Document(bson.Double("ok", 1), bson.Int32("n", 2), bson.Elem(bson.TypeDocument, "cursor", bson.Document(bson.Int64("id", 7))))
	reply := mongoMsg(9, 4, answer)
	redis := []byte("*2\r\n$3\r\nGET\r\n%1\r\n+k\r\n:1\r\n-ERR no\r\n>2\r\n+message\r\n$1\r\nx\r\n_\r\n")
	rng := rand.New(rand.NewPCG(13, 17))
	for name, c := range map[string]struct {
		read  reader
		valid []byte
	}{
		"MongoDB's requests": {readMongoRequests, mongo}, "MongoDB's replies": {readMongoReplies, reply},
		"SQL Server's requests": {readTDSRequests, sqlserver}, "SQL Server's replies": {readTDSReplies, tdsMessage(t, tds.TypeReply, calls)},
		"Redis's replies": {readRedisReplies, redis},
	} {
		for round := range 4000 {
			b := bytes.Clone(c.valid)
			switch round % 4 {
			case 0:
				b = append(b[:rng.IntN(len(b))], noise(rng.IntN(500), rng.Uint64())...)
			case 1:
				for range 1 + rng.IntN(8) {
					b[rng.IntN(len(b))] = byte(rng.Uint32())
				}
			case 2:
				copy(b[rng.IntN(len(b)-4):], []byte{0xff, 0xff, 0xff, 0x7f})
			case 3:
				i := rng.IntN(len(b))
				b = append(b[:i:i], b[rng.IntN(len(b)):]...)
			}
			p := newPullProtocol("u", "d", nil, nil)
			func() {
				defer func() {
					if v := recover(); v != nil {
						t.Fatalf("%s: %v, given % x", name, v, b)
					}
				}()
				_ = c.read(p, bytes.NewReader(b))
			}()
			p.r.flush()
			checkReading(t, &p.r)
			p.close()
		}
	}
}

func TestCustodySQLServerUnread(t *testing.T) {
	t.Parallel()
	p := newPullProtocol("u", "d", readTDSRequests, readTDSReplies)
	defer p.close()
	p.client(tdsMessage(t, 0x09, tds.UCS2("DELETE FROM t"))) // of a type a client does not send
	if !p.r.done || p.r.why != store.UnrecordedUnknown {
		t.Errorf("stopped %t %q", p.r.done, p.r.why)
	}
	// a client of TDS 7.1, whose requests have no headers: its first characters would be read as those
	srv := wiretest.SQLServer(t, "orders_ro", "mssql-s3cret-Pa55", tds.EncryptOff, selfSigned(t))
	e := engineEnv(t, store.DatabaseSQLServer, srv.Addr, "orders_ro", "mssql-s3cret-Pa55", "orders")
	conn := e.forward(t, "1433")
	c := &tds.Conn{W: conn, R: conn, Size: tds.PacketSize}
	_ = c.Send(tds.TypePrelogin, tds.PreloginBody(tds.EncryptOff))
	_, _ = c.Read(tds.TypeReply)
	login := tds.Login7{TDSVersion: 0x71000001, PacketSize: 4096, Host: "laptop", User: "ro", Password: "x", App: "old", Library: "old"}
	_ = c.Send(tds.TypeLogin7, login.Bytes())
	reply, err := c.Read(tds.TypeReply)
	if err != nil || !strings.Contains(tds.FromUCS2(reply[1:])+tds.FromUCS2(reply), "older than 7.2") {
		t.Errorf("TDS 7.1: % x %v", reply, err)
	}
}

// ---- Redis: the kept password goes to the server alone

// redisHelloAnswer is how Redis's own helloCommand reads HELLO's options, comparing them up to a NUL.
func redisHelloAnswer(args []string) string {
	word := func(s string) string { s, _, _ = strings.Cut(s, "\x00"); return s }
	for j := 2; j < len(args); j++ {
		more := len(args) - 1 - j
		switch {
		case strings.EqualFold(word(args[j]), "AUTH") && more >= 2:
			j += 2
		case strings.EqualFold(word(args[j]), "SETNAME") && more > 0:
			j++
		default:
			return "-ERR Syntax error in HELLO option '" + word(args[j]) + "'"
		}
	}
	return "+OK"
}

// redisOf is a Redis that answers HELLO as hello does, everything else with +OK, and says what it was sent.
func redisOf(t *testing.T, hello func([]string) string) (addr string, seen *custodyDB) {
	seen = &custodyDB{}
	return serveCustody(t, func(c net.Conn) {
		r := bufio.NewReader(c)
		for {
			v, err := resp.Read(r, resp.Limits{})
			if err != nil {
				return
			}
			args := make([]string, len(v.Elems))
			for i, e := range v.Elems {
				args[i] = e.Text
			}
			seen.saw(strings.Join(args, " "))
			answer := "+OK"
			if strings.EqualFold(args[0], "HELLO") {
				answer = hello(args)
			}
			_, _ = io.WriteString(c, answer+"\r\n")
		}
	}), seen
}

func TestRedisHelloOdd(t *testing.T) {
	t.Parallel()
	const password = "kept-s3cret-Pa55"
	for name, args := range map[string][]string{
		"a NUL in AUTH":      {"HELLO", "3", "AUTH\x00", "AUTH", "ro", "y"},
		"AUTH twice":         {"HELLO", "3", "AUTH", "ro", "y", "AUTH", "ro", "y"},
		"an option between":  {"HELLO", "3", "AUTH", "ro", "y", "OTHER"},
		"no version":         {"HELLO", "AUTH", "ro", "y"},
		"AUTH as the name":   {"HELLO", "3", "SETNAME", "AUTH", "ro", "y"},
		"half of what it is": {"HELLO", "3", "AUTH", "ro"},
	} {
		t.Run(name, func(t *testing.T) {
			addr, seen := redisOf(t, redisHelloAnswer)
			e := engineEnv(t, store.DatabaseRedis, addr, "orders_ro", password, "0")
			conn := e.forward(t, "6379")
			_, _ = conn.Write(append(resp.AppendCommand(nil, args...), resp.AppendCommand(nil, "FLUSHALL")...))
			got := hangsUp(t, conn)
			e.unread(t, store.UnrecordedUnknown)
			if strings.Contains(got, password) || strings.Contains(seen.all(), "HELLO") || strings.Contains(seen.all(), "FLUSHALL") {
				t.Errorf("the client read %q; the server saw %q", got, seen.all())
			}
			e.noSecrets(t, password)
		})
	}
}

// A Redis before 6 answers HELLO with an error that repeats its arguments: the kept password in it does
// not reach the client or the record.
func TestRedisHelloRepeated(t *testing.T) {
	t.Parallel()
	const password = "kept-s3cret-Pa55"
	addr, seen := redisOf(t, func(args []string) string {
		s := "-ERR unknown command `HELLO`, with args beginning with: "
		for _, a := range args[1:] {
			s += "`" + a + "`, "
		}
		return s
	})
	e := engineEnv(t, store.DatabaseRedis, addr, "orders_ro", password, "0")
	conn := e.forward(t, "6379")
	r := bufio.NewReader(conn)
	_, _ = conn.Write(resp.AppendCommand(nil, "HELLO", "3", "AUTH", "ro", "x", "SETNAME", "app"))
	if line, err := r.ReadString('\n'); err != nil || line != "-ERR unknown command `HELLO`, with ***\r\n" {
		t.Errorf("the client read %q %v", line, err)
	}
	_, _ = conn.Write(resp.AppendCommand(nil, "AUTH", "ro", "x")) // and goes on without it, as clients do
	if line, err := r.ReadString('\n'); err != nil || line != "+OK\r\n" {
		t.Errorf("then %q %v", line, err)
	}
	_ = conn.Close()
	rec := e.databaseSession(t)
	if got := e.commands(t, rec.ID); len(got) != 2 || !strings.Contains(seen.all(), "HELLO 3 AUTH orders_ro "+password) {
		t.Errorf("records %q; the server saw %q", got, seen.all())
	}
	e.noSecrets(t, password)

	replies := &redisReplies{password: password} // queued in a transaction, and after replies are told apart no more
	for _, a := range []redisAsk{askMulti, askSignIn, askExec, askSignIn, askUntracks, askSignIn} {
		replies.ask(a)
	}
	repeats := "-ERR unknown command `HELLO`, with args beginning with: `3`, `AUTH`, `orders_ro`, `" + password + "`\r\n"
	var got bytes.Buffer
	replies.relay(nil, strings.NewReader("+OK\r\n+QUEUED\r\n*1\r\n"+repeats+"!"+fmt.Sprint(len("ERR "+password))+"\r\nERR "+password+"\r\n+OK\r\n"+repeats), &got)
	hidden := "-ERR unknown command `HELLO`, with ***\r\n"
	if want := "+OK\r\n+QUEUED\r\n*1\r\n" + hidden + "-ERR ***\r\n+OK\r\n" + hidden; got.String() != want {
		t.Errorf("the client read %q, want %q", got.String(), want)
	}
}

// A line that ends for Redis where it holds a NUL is not one Beacon passes on as unreadable.
func TestRedisInlineNUL(t *testing.T) {
	t.Parallel()
	addr, seen := redisOf(t, redisHelloAnswer)
	e := engineEnv(t, store.DatabaseRedis, addr, "orders_ro", "kept-s3cret-Pa55", "0")
	conn := e.forward(t, "6379")
	_, _ = conn.Write([]byte("FLUSHALL\x00 \"\r\n"))
	hangsUp(t, conn)
	e.unread(t, store.UnrecordedUnknown)
	if strings.Contains(seen.all(), "FLUSHALL") {
		t.Errorf("the server saw %q", seen.all())
	}
}

// Replies nested without an end are no Redis's: the relay stops there.
func TestRedisRepliesNested(t *testing.T) {
	t.Parallel()
	r := &redisReplies{}
	r.ask(askPlain)
	n := r.relay(nil, io.LimitReader(endless("*1\r\n"), 64<<20), io.Discard)
	if n > 1<<20 {
		t.Errorf("%d bytes of nested arrays relayed", n)
	}
}

// endless is s over and over.
type endless string

func (s endless) Read(b []byte) (int, error) {
	n := 0
	for n+len(s) <= len(b) {
		n += copy(b[n:], s)
	}
	return n, nil
}
