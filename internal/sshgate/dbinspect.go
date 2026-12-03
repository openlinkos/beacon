package sshgate

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// Statements sent to a database through a forwarded port. A forward to a port the machine declares as
// a database's (store.Machine.DatabaseOn: PostgreSQL's 5432 and MySQL's 3306 when it declares none) is
// read as that database's wire protocol while it is relayed: the user and the database the client signs
// in to, then each statement it sends, a command record of kind sql. Passwords, the rest of signing in
// and the parameters bound to prepared statements are skipped, never kept. Reading happens on a copy, on
// a goroutine of its own, through a bounded queue: the relay never waits for it and passes every byte
// as it came. Whatever Beacon cannot read (TLS, the compressed protocol, bytes that are not the
// protocol, a message over maxDBMessage) stops the reading, not the forward, and the forward's record
// says why (store.ForwardDatabase). Command rules do not apply to statements: they are recorded, not
// screened.

const (
	// maxDBMessage is the largest message the inspector reads whole (a statement, signing in); a larger
	// one stops it. Messages it has no use for (bound parameters, COPY data) are passed over at any size.
	maxDBMessage = 1 << 20
	// maxStatement is how much of a statement's text a record keeps; the rest is cut, with a marker.
	maxStatement = 16 << 10
	// dbQueueChunks is how many reads of the relay (each at most its 32 KiB buffer) the inspector may
	// be behind by before it is dropped.
	dbQueueChunks = 128
)

// dbStatement is a statement an inspector found: its text as sent, whether it was prepared (to run
// later with parameters, not recorded), and the user and database it went to as far as the client said.
type dbStatement struct {
	text           string
	prepared       bool
	user, database string
}

// dbReading is what a protocol reader made of a connection so far: the user and the database it signed
// in to (signedUser, signedDatabase), and those of the statements now (user, database), which a change
// of database or of user moves on.
type dbReading struct {
	signedUser, signedDatabase string
	user, database             string
	found                      []dbStatement // since the tap last took them
	done                       bool          // it reads no more
	why                        string        // why it stopped: a store.Unrecorded* reason, or "" when there was nothing more to read
	// server says the reader still needs the server's bytes; once false it stays so.
	server bool
}

// signedIn notes the user and the database the client signed in to.
func (r *dbReading) signedIn(user, database string) {
	r.signedUser, r.signedDatabase, r.user, r.database = user, database, user, database
}

// stop ends the reading, for why (the first reason given stands).
func (r *dbReading) stop(why string) {
	if !r.done {
		r.done, r.why, r.server = true, why, false
	}
}

// statement adds a statement found, unless it is empty.
func (r *dbReading) statement(text []byte, prepared bool) {
	if len(bytes.TrimSpace(text)) == 0 {
		return
	}
	r.found = append(r.found, dbStatement{text: string(text), prepared: prepared, user: r.user, database: r.database})
}

// dbProtocol reads one database protocol: the client's bytes and the server's, each in the order they
// were sent, in pieces of any size. It must never panic, whatever the bytes.
type dbProtocol interface {
	client(p []byte)
	server(p []byte)
	state() *dbReading
}

func newDBProtocol(kind string) dbProtocol {
	switch kind {
	case store.DatabasePostgres:
		return newPostgres()
	case store.DatabaseMySQL:
		return newMySQL()
	}
	return nil
}

// unit gathers one protocol unit (a header, a message) as its bytes come, in pieces.
type unit struct {
	buf  []byte
	need int
}

// want starts a unit of n bytes.
func (u *unit) want(n int) {
	if cap(u.buf) > 64<<10 { // a large statement's buffer is not kept for the rest of the connection
		u.buf = nil
	}
	u.buf, u.need = u.buf[:0], n
}

// fill takes from p what the unit still needs, and returns what is left of p and whether the unit is
// complete.
func (u *unit) fill(p []byte) ([]byte, bool) {
	k := min(u.need-len(u.buf), len(p))
	u.buf = append(u.buf, p[:k]...)
	return p[k:], len(u.buf) >= u.need
}

// cutNUL splits b at its first NUL: what comes before, and what after; false without one.
func cutNUL(b []byte) ([]byte, []byte, bool) {
	before, after, ok := bytes.Cut(b, []byte{0})
	return before, after, ok
}

// dbChunk is one read of the relay: from the server or the client, when.
type dbChunk struct {
	server bool
	at     time.Time
	b      []byte
}

// dbTap hands a protocol reader copies of what passes through a forward, through a queue of at most
// dbQueueChunks reads. Feeding it never waits: when the queue is full the reader is dropped, and the
// statements after that point are not recorded.
type dbTap struct {
	g     *Gate
	s     *session
	id    string // the forward's session, for the log
	kind  string
	proto dbProtocol

	mu      sync.Mutex
	q       chan dbChunk
	closed  bool
	dropped bool

	off    atomic.Bool // it takes nothing more
	server atomic.Bool // it still takes the server's bytes
	done   chan struct{}

	statements int // recorded so far; read once done is closed
}

// newDBTap starts reading a forward of s as kind.
func (g *Gate) newDBTap(s *session, kind string) *dbTap {
	return g.startTap(s, kind, newDBProtocol(kind))
}

// startTap starts reading a forward of s, of kind, with proto.
func (g *Gate) startTap(s *session, kind string, proto dbProtocol) *dbTap {
	t := &dbTap{g: g, s: s, id: s.record().ID, kind: kind, proto: proto, q: make(chan dbChunk, dbQueueChunks), done: make(chan struct{})}
	t.server.Store(true)
	go t.run()
	return t
}

// feed queues a copy of p, from the server or the client. The relay calls it before it writes p on, so
// that the reader has a request before the answer it provokes, and an answer before what the client
// sends after it.
func (t *dbTap) feed(server bool, p []byte) {
	if t.off.Load() || server && !t.server.Load() {
		return
	}
	c := dbChunk{server: server, at: t.g.now(), b: bytes.Clone(p)}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.off.Load() {
		return
	}
	select {
	case t.q <- c:
	default:
		t.dropped = true
		t.off.Store(true)
		t.g.d.Log.Warn("the database inspector fell behind the forward; statements on it are not recorded beyond this point",
			"session", t.id, "kind", t.kind)
	}
}

// run reads what is queued until the forward ends, recording the statements found.
func (t *dbTap) run() {
	defer close(t.done)
	r := t.proto.state()
	for c := range t.q {
		if r.done {
			continue // what was queued before it stopped is let go
		}
		t.read(c)
		if len(r.found) > 0 {
			t.record(c.at, r.found)
			r.found = nil
		}
		if !r.server {
			t.server.Store(false)
		}
		if r.done {
			t.off.Store(true)
		}
	}
}

// read hands the reader one chunk. A panic, which a reader must never have, stops the reading and
// nothing else.
func (t *dbTap) read(c dbChunk) {
	defer func() {
		if v := recover(); v != nil {
			t.g.d.Log.Error("the database inspector failed; statements on the forward are not recorded beyond this point",
				"session", t.id, "kind", t.kind, "panic", fmt.Sprint(v))
			t.proto.state().stop(store.UnrecordedUnknown)
		}
	}()
	if c.server {
		t.proto.server(c.b)
	} else {
		t.proto.client(c.b)
	}
}

// record writes the statements found in one chunk as command records of kind sql, in one write.
func (t *dbTap) record(at time.Time, found []dbStatement) {
	rec := t.s.record()
	person, agent := actorParts(rec.Agent, rec.Principal)
	out := make([]store.CommandRecord, 0, len(found))
	for _, f := range found {
		out = append(out, store.CommandRecord{Time: at.UTC(), Session: rec.ID, Offset: max(0, at.Sub(rec.Started).Seconds()),
			Actor: rec.Agent, Person: person, Agent: agent, Principal: rec.Principal, Via: rec.Via, Kind: store.KindSQL,
			Machine: rec.Machine, Account: rec.Account, Command: sqlText(f.text), Database: dbName(f.database),
			DatabaseUser: dbName(f.user), Prepared: f.prepared})
	}
	if err := t.g.d.Store.RecordCommands(out); err != nil {
		t.g.d.Log.Error("SQL statements were not recorded", "session", rec.ID, "statements", len(out), "err", err)
		return
	}
	t.statements += len(out)
}

// finish stops the feeding, waits until the reader has read what is queued, and says what the forward's
// record keeps of it.
func (t *dbTap) finish() *store.ForwardDatabase {
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.q)
	}
	dropped := t.dropped
	t.mu.Unlock()
	<-t.done
	r := t.proto.state()
	out := &store.ForwardDatabase{Kind: t.kind, User: dbName(r.signedUser), Name: dbName(r.signedDatabase), Statements: t.statements, Unrecorded: r.why}
	if !r.done && dropped {
		out.Unrecorded = store.UnrecordedDropped
	}
	return out
}

// copyTapped copies src to dst as io.Copy does, handing tap (when there is one) each piece before it
// is written on. It returns the bytes written.
func copyTapped(dst io.Writer, src io.Reader, tap *dbTap, server bool) int64 {
	if tap == nil {
		n, _ := io.Copy(dst, src)
		return n
	}
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			tap.feed(server, buf[:n])
			w, werr := dst.Write(buf[:n])
			total += int64(w)
			if werr != nil || w != n {
				return total
			}
		}
		if err != nil {
			return total
		}
	}
}

// secretLiteral finds the literal a statement sets a password with: PASSWORD 'x', PASSWORD = 'x',
// PASSWORD('x'), MASTER_PASSWORD = 'x' and the like, SET PASSWORD FOR user = 'x', IDENTIFIED BY 'x' and
// IDENTIFIED WITH plugin BY or AS 'x'.
var secretLiteral = regexp.MustCompile(`(?i)(\b\w*password\s*(?:=\s*)?(?:password\s*\(\s*)?|` +
	`\bpassword\s+for\s+\S+?\s*=\s*(?:password\s*\(\s*)?|` +
	`\bidentified\s+(?:with\s+\S+\s+)?(?:by|as)\s+(?:password\s*\(\s*)?)` +
	`([en]?'(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.|"")*")`)

// sqlText is a statement's text as it is recorded: valid UTF-8 without control characters other than
// tabs and line breaks, the literals that set passwords hidden as far as they can be told, and cut at
// maxStatement bytes, with a marker that says how long it was.
func sqlText(raw string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return utf8.RuneError
		}
		return r
	}, strings.ToValidUTF8(raw, string(utf8.RuneError)))
	s = secretLiteral.ReplaceAllString(s, "${1}'***'")
	if len(s) > maxStatement {
		cut := maxStatement
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut] + fmt.Sprintf(" … [beacon: cut at %d KiB of %d bytes]", maxStatement>>10, len(raw))
	}
	return s
}

// dbName is a database's or a user's name as it is recorded: valid UTF-8 without control characters,
// at most 128 characters.
func dbName(raw string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, string(utf8.RuneError)))
	if r := []rune(s); len(r) > 128 {
		s = string(r[:128])
	}
	return s
}
