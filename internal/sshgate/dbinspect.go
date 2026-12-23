package sshgate

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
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
// protocol) stops the reading, not the forward, and the forward's record says why (store.ForwardDatabase).
// Statements are recorded, never screened.
//
// On a connection Beacon signed in on with a login it keeps (dbproxy.go), nothing runs unrecorded: what
// the client sends goes on to the server once the reader has read it, and what the reader cannot read ends
// the session, which says why.

const (
	// maxDBMessage is how much of a statement's message the inspector reads: the rest of a larger one is
	// counted, and the statement recorded cut. A larger message of another kind that it must read whole
	// (signing in) stops it. Messages it has no use for (bound parameters, COPY data) are passed over at
	// any size.
	maxDBMessage = 1 << 20
	// maxStatement is how much of a statement's text a record keeps; the rest is cut, with a marker.
	maxStatement = 16 << 10
	// maxHeldStatement is how much of a statement's text is held until its answer: more than its record
	// keeps, since the secrets in it are taken out of it then.
	maxHeldStatement = 2 * maxStatement
	// maxDBHeld is how much statements that wait for their answers may hold, each counted with
	// dbHeldEach more; past it they are recorded before their answers.
	maxDBHeld  = 8 << 20
	dbHeldEach = 256
	// maxDBCounts is how many commands' rows are kept of one answer; those after are added to the last.
	maxDBCounts = 1 << 16
	// dbQueueChunks is how many reads of the relay (each at most its 32 KiB buffer) the inspector may
	// be behind by before it is dropped.
	dbQueueChunks = 128
)

// dbStatement is a statement an inspector found: its text as sent, whether it was prepared (to run
// later with parameters, not recorded), and the user and database it went to as far as the client said.
// A reader of the server's answers too (on a database Beacon keeps the login of) adds when it was sent,
// whether its answer was read, how many rows it returned or affected, the server's error, and how long
// the answer took. Size is its length as sent, where text holds only the start of it.
type dbStatement struct {
	text           string
	size           int
	prepared       bool
	user, database string

	at       time.Time
	answered bool
	rows     *int64
	reply    string // a Redis reply's type and size
	err      string
	ms       int64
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

	// answers says the reader reads the server's answers too, on a connection Beacon signed in on itself
	// (dbproxy.go): a statement is found once its answer has been read. At is when the bytes being read
	// passed. Pending are the units of statements sent and not yet answered, oldest first, each ended by
	// one answer (a simple query; the messages up to a sync; a MySQL command); open is the unit being
	// sent, before its sync.
	answers bool
	at      time.Time
	pending []*dbUnit
	open    *dbUnit
	held    int // what the statements of pending and open hold (maxDBHeld)
}

// dbUnit is statements one answer ends, and what the answer said so far: each command's rows (-1 for
// one that says none), the first error and how many commands had completed before it, and when it last
// said something. More units without a statement follow it, counted rather than kept; and told says its
// statements were recorded before its answer (dbReading.early), as those still to come are at once.
type dbUnit struct {
	more       int
	told       bool
	statements []dbStatement
	counts     []int64
	reply      string
	err        string
	errAt      int
	seen       bool
	last       time.Time
}

// statementIn adds a statement found, unless it is empty: to found at once, or, for a reader of the
// answers, to the unit whose answer it waits for: a unit of its own (own, as a simple query is), or the
// open one. An empty simple query has an answer all the same, and so a unit.
func (r *dbReading) statementIn(text []byte, prepared, own bool) {
	r.statementOf(text, 0, prepared, own)
}

// statementOf is statementIn for a statement of size bytes, of which text may be only the start.
func (r *dbReading) statementOf(text []byte, size int, prepared, own bool) {
	empty := len(bytes.TrimSpace(text)) == 0
	st := dbStatement{prepared: prepared, user: r.user, database: r.database}
	st.text, st.size = heldText(text, size)
	if !r.answers {
		if !empty {
			r.found = append(r.found, st)
		}
		return
	}
	st.at = r.at
	u := &dbUnit{}
	if !empty {
		u.statements = []dbStatement{st}
	}
	switch {
	case own:
		r.push(u)
	case r.open == nil:
		r.open = u
	case r.open.told:
		r.found = append(r.found, u.statements...)
		return
	default:
		r.open.statements = append(r.open.statements, u.statements...)
	}
	if !empty {
		if r.held += len(st.text) + dbHeldEach; r.held > maxDBHeld {
			r.early()
		}
	}
}

// part adds a call to the open unit, whose message holds several (SQL Server's RPCs), each with its own
// part of the answer; one without a statement (text empty) keeps its place among them.
func (r *dbReading) part(text string, size int, prepared bool) {
	st := dbStatement{prepared: prepared, user: r.user, database: r.database, at: r.at}
	st.text, st.size = heldText([]byte(text), size)
	if r.open == nil {
		r.open = &dbUnit{}
	}
	if r.open.told {
		if st.text != "" {
			r.found = append(r.found, st)
		}
		return
	}
	r.open.statements = append(r.open.statements, st)
	if r.held += len(st.text) + dbHeldEach; r.held > maxDBHeld {
		r.early()
	}
}

// heldText is what is held of a statement of size bytes (0: text is all of it) until its record: its
// first maxHeldStatement bytes, and its size when that is not all of it.
func heldText(text []byte, size int) (string, int) {
	size = max(size, len(text))
	if len(text) > maxHeldStatement {
		text = text[:maxHeldStatement]
	}
	if size == len(text) {
		size = 0
	}
	return string(text), size
}

// push adds a unit whose answer comes after those that wait; one without a statement is counted on the
// last when that has none either.
func (r *dbReading) push(u *dbUnit) {
	if n := len(r.pending); n > 0 && len(u.statements) == 0 && len(r.pending[n-1].statements) == 0 {
		r.pending[n-1].more += 1 + u.more
		return
	}
	r.pending = append(r.pending, u)
}

// early finds every statement that waits for its answer before it comes, since together they hold more
// than is kept of a connection (a client that sends on without waiting, or without a sync): each is
// recorded as unanswered, and the answers still to come end units that hold none.
func (r *dbReading) early() {
	waiting := &dbUnit{more: -1}
	for _, u := range r.pending {
		r.answered(u, false)
		waiting.more += 1 + u.more
		if u == r.open {
			r.open = nil
		}
	}
	r.pending = nil
	if waiting.more >= 0 {
		r.pending = []*dbUnit{waiting}
	}
	if r.open != nil {
		r.answered(r.open, false)
		r.open = &dbUnit{told: true}
	}
}

// sent adds a statement a reader of the client found whole (a Redis command, read as it was relayed),
// as a unit of its own; untracked says its answers can no longer be told apart from what the server
// sends of itself (SUBSCRIBE, MONITOR, CLIENT REPLY OFF), so that neither it nor what follows waits for
// one: they are found as they come, unanswered, and the server's bytes are no longer read.
func (r *dbReading) sent(st dbStatement, untracked bool) {
	if untracked && r.answers {
		r.flush()
		r.answers, r.server = false, false
	}
	r.statementOf([]byte(st.text), st.size, st.prepared, true)
}

// unanswered adds a statement no answer is asked for (a MongoDB message with moreToCome): found at once.
func (r *dbReading) unanswered(text string) {
	if len(bytes.TrimSpace([]byte(text))) > 0 {
		st := dbStatement{user: r.user, database: r.database, at: r.at}
		st.text, st.size = heldText([]byte(text), 0)
		r.found = append(r.found, st)
	}
}

// replied notes what the head unit's answer was, as Redis's reply's type and size.
func (r *dbReading) replied(reply string) {
	if u := r.head(); u != nil {
		u.reply, u.seen, u.last = reply, true, r.at
	}
}

// sync ends the open unit: its answer comes next (PostgreSQL's Sync).
func (r *dbReading) sync() {
	if !r.answers {
		return
	}
	u := r.open
	if u == nil {
		u = &dbUnit{}
	}
	r.open = nil
	r.push(u)
}

// command starts a MySQL command's unit, whose answer comes after those of the commands before it.
func (r *dbReading) command() {
	if r.answers {
		r.open = &dbUnit{}
		r.pending = append(r.pending, r.open)
	}
}

// head is the unit the server is answering; nil when none waits.
func (r *dbReading) head() *dbUnit {
	if len(r.pending) == 0 {
		return nil
	}
	return r.pending[0]
}

// completed notes a command the answer completed, with its rows (-1: it says none).
func (r *dbReading) completed(rows int64) {
	if u := r.head(); u != nil {
		if n := len(u.counts); n < maxDBCounts {
			u.counts = append(u.counts, rows)
		} else if rows >= 0 { // a procedure's loop, say
			u.counts[n-1] = max(u.counts[n-1], 0) + rows
		}
		u.seen, u.last = true, r.at
	}
}

// failed notes the answer's error, the first only.
func (r *dbReading) failed(msg string) {
	if u := r.head(); u != nil {
		if u.err == "" {
			u.err, u.errAt = msg, len(u.counts)
		}
		u.seen, u.last = true, r.at
	}
}

// ended ends the head unit's answer.
func (r *dbReading) ended() {
	if u := r.head(); u != nil {
		u.last = r.at
		if u.more > 0 {
			r.pending[0] = &dbUnit{more: u.more - 1}
		} else {
			r.pending = r.pending[1:]
		}
		if u == r.open {
			r.open = nil
		}
		r.answered(u, true)
	}
}

// flush finds what still waits for its answer, as unanswered: the connection ended first.
func (r *dbReading) flush() {
	if !r.answers {
		return
	}
	for _, u := range r.pending {
		r.answered(u, u.seen)
	}
	if r.open != nil && !slices.Contains(r.pending, r.open) {
		r.answered(r.open, false)
	}
	r.pending, r.open = nil, nil
}

// answered finds u's statements, with what its answer said: one statement takes all of it (the rows of
// all its commands, a simple query holding several), several take each command's rows in turn and the
// error the one whose turn it was.
func (r *dbReading) answered(u *dbUnit, answered bool) {
	for i, st := range u.statements {
		r.held -= len(st.text) + dbHeldEach
		if st.text == "" { // a call that has no statement
			continue
		}
		st.answered = answered
		if answered && !u.last.IsZero() && !st.at.IsZero() {
			st.ms = max(0, u.last.Sub(st.at).Milliseconds())
		}
		if answered && len(u.statements) == 1 {
			st.reply = u.reply
		}
		switch {
		case !answered:
		case len(u.statements) == 1:
			if u.err != "" {
				st.err = u.err
			} else if n, ok := sumRows(u.counts); ok {
				st.rows = &n
			}
		case u.err != "" && i == min(u.errAt, len(u.statements)-1):
			st.err = u.err
		case i < len(u.counts) && u.counts[i] >= 0 && (u.err == "" || i < u.errAt):
			n := u.counts[i]
			st.rows = &n
		}
		r.found = append(r.found, st)
	}
}

// sumRows adds the rows commands said; false when none said any.
func sumRows(counts []int64) (int64, bool) {
	var n int64
	said := false
	for _, c := range counts {
		if c >= 0 {
			n, said = n+c, true
		}
	}
	return n, said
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

// dbChunk is one read of the relay: from the server or the client, when; or a statement a relay that
// reads the client's commands itself (Redis's) found, untracked as dbReading.sent says; or why that relay
// can read no more (stop). Read is closed once it has been read, for a relay that waits for that.
type dbChunk struct {
	server    bool
	at        time.Time
	b         []byte
	stmt      *dbStatement
	untracked bool
	stop      string
	read      chan struct{}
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

	statements int  // recorded so far; read once done is closed
	lost       bool // some could not be written; read once done is closed

	// custody, on a connection Beacon signed in on itself, records each statement with its answer in
	// that session (dbsession.go), and feeding waits for the reader rather than drop it: the record is
	// complete, at the reader's pace. What the client sends waits until it has been read, and goes no
	// further once the reader has stopped, when the session ends.
	custody *dbSession
}

// newDBTap starts reading a forward of s as kind.
func (g *Gate) newDBTap(s *session, kind string) *dbTap {
	return g.startTap(s, kind, newDBProtocol(kind))
}

// startTap starts reading a forward of s, of kind, with proto.
func (g *Gate) startTap(s *session, kind string, proto dbProtocol) *dbTap {
	return g.runTap(&dbTap{g: g, s: s, id: s.record().ID, kind: kind, proto: proto})
}

// startCustodyTap starts reading a connection Beacon signed in on for the session ds, with proto, which
// reads the server's answers too.
func (g *Gate) startCustodyTap(ds *dbSession, proto dbProtocol) *dbTap {
	return g.runTap(&dbTap{g: g, s: ds.s, id: ds.id(), kind: ds.d.Engine, proto: proto, custody: ds})
}

func (g *Gate) runTap(t *dbTap) *dbTap {
	t.q, t.done = make(chan dbChunk, dbQueueChunks), make(chan struct{})
	t.server.Store(true)
	go t.run()
	return t
}

// feed queues a copy of p, from the server or the client. The relay calls it before it writes p on, so
// that the reader has a request before the answer it provokes, and an answer before what the client
// sends after it. It reports whether p may go on: not what a client sends that Beacon could not read, or
// would not record, on a connection it signed in on itself.
func (t *dbTap) feed(server bool, p []byte) bool {
	if t.custody != nil && !server {
		return t.give(dbChunk{at: t.g.now(), b: p})
	}
	if t.off.Load() || server && !t.server.Load() {
		return true
	}
	c := dbChunk{server: server, at: t.g.now(), b: bytes.Clone(p)}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.off.Load() {
		return true
	}
	if t.custody != nil {
		t.q <- c
		return true
	}
	select {
	case t.q <- c:
	default:
		t.dropped = true
		t.off.Store(true)
		t.g.d.Log.Warn("the database inspector fell behind the forward; statements on it are not recorded beyond this point",
			"session", t.id, "kind", t.kind)
	}
	return true
}

// give queues what a client sent on a connection Beacon signed in on, and waits until it has been read; it
// reports whether it may go on.
func (t *dbTap) give(c dbChunk) bool {
	c.read = make(chan struct{})
	t.mu.Lock()
	if t.closed || t.off.Load() {
		t.mu.Unlock()
		return false
	}
	t.q <- c
	t.mu.Unlock()
	<-c.read
	return !t.off.Load()
}

// sent queues a statement the relay found itself, before it passes the statement's last bytes on, so
// that the reader has it before its answer. It reports whether they may go on, as feed does.
func (t *dbTap) sent(st dbStatement, untracked bool) bool {
	return t.custody == nil || t.give(dbChunk{at: t.g.now(), stmt: &st, untracked: untracked})
}

// stop says a relay that reads the client's commands itself can read no more of them, and why.
func (t *dbTap) stop(why string) {
	if t.custody != nil {
		t.give(dbChunk{at: t.g.now(), stop: why})
	}
}

// run reads what is queued until the forward ends, recording the statements found. A reader that stops on
// a connection Beacon signed in on ends the session.
func (t *dbTap) run() {
	defer close(t.done)
	if c, ok := t.proto.(interface{ close() }); ok {
		defer c.close()
	}
	r := t.proto.state()
	for c := range t.q {
		if !r.done { // what was queued before it stopped is let go
			t.read(c)
			if !r.server {
				t.server.Store(false)
			}
			if r.done {
				t.off.Store(true)
				if t.custody != nil && r.why != "" {
					t.custody.unread(r.why)
				}
			}
		}
		if c.read != nil {
			close(c.read)
		}
	}
}

// read hands the reader one chunk, and records what it found. A panic, which a reader must never have,
// stops the reading and nothing else.
func (t *dbTap) read(c dbChunk) {
	r := t.proto.state()
	defer func() {
		if v := recover(); v != nil {
			t.g.d.Log.Error("the database inspector failed; statements on the forward are not recorded beyond this point",
				"session", t.id, "kind", t.kind, "panic", fmt.Sprint(v))
			r.stop(store.UnrecordedUnknown)
		}
	}()
	r.at = c.at
	switch {
	case c.stop != "":
		r.stop(c.stop)
	case c.stmt != nil:
		r.sent(*c.stmt, c.untracked)
	case c.server:
		t.proto.server(c.b)
	default:
		t.proto.client(c.b)
	}
	if found := r.found; len(found) > 0 {
		r.found = nil
		t.record(c.at, found)
	}
}

// record writes the statements found in one chunk as command records of kind sql, in one write; on a
// connection Beacon signed in on, each in its session with its answer.
func (t *dbTap) record(at time.Time, found []dbStatement) {
	if t.custody != nil {
		for _, f := range found {
			f.err = scrubSecrets(f.text, f.err) // a server's message may repeat a password the statement sets
			if f.size > 0 {                     // or one in the part of the statement that is not held
				f.err = quotesHidden(f.err)
			}
			if t.custody.statement(f, outcomeLine(f)) == 0 { // not stored: nothing more runs
				t.off.Store(true)
				t.custody.halt(store.StoppedRecordingFailed, "beacon: a statement could not be recorded; Beacon closed the session")
			}
		}
		t.statements += len(found)
		return
	}
	rec := t.s.record()
	person, agent := actorParts(rec.Agent, rec.Principal)
	out := make([]store.CommandRecord, 0, len(found))
	for _, f := range found {
		out = append(out, store.CommandRecord{Time: at.UTC(), Session: rec.ID, Offset: max(0, at.Sub(rec.Started).Seconds()),
			Actor: rec.Agent, Person: person, Agent: agent, Principal: rec.Principal, Via: rec.Via, Kind: store.KindSQL,
			Machine: rec.Machine, Account: rec.Account, Command: sqlTextOf(f.text, f.size), Database: dbName(f.database),
			DatabaseUser: dbName(f.user), Prepared: f.prepared, Run: rec.Run, Reason: rec.Reason})
	}
	err := t.g.d.Store.RecordCommands(out)
	if err != nil {
		t.g.d.Log.Warn("SQL statements could not be recorded; trying once more", "session", rec.ID, "statements", len(out), "err", err)
		err = t.g.d.Store.RecordCommands(out)
	}
	if err != nil { // the forward goes on, and its record says so
		t.g.d.Log.Error("SQL statements were not recorded", "session", rec.ID, "statements", len(out), "err", err)
		t.lost = true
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
	if r.answers { // what waited for its answer when the connection ended
		r.flush()
		if len(r.found) > 0 {
			t.record(t.g.now(), r.found)
			r.found = nil
		}
	}
	out := &store.ForwardDatabase{Kind: t.kind, User: dbName(r.signedUser), Name: dbName(r.signedDatabase), Statements: t.statements, Unrecorded: r.why}
	if !r.done && dropped {
		out.Unrecorded = store.UnrecordedDropped
	}
	if t.lost { // before the others, which say that all until then is recorded
		out.Unrecorded = store.UnrecordedWriteFailed
	}
	return out
}

// copyTapped copies src to dst as io.Copy does, handing tap (when there is one) each piece before it
// is written on, and no further once it may not go on. It returns the bytes written.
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
			if !tap.feed(server, buf[:n]) {
				return total
			}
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

// sqlText is a statement's text as it is recorded: valid UTF-8 without control characters other than
// tabs and line breaks, the literals that set passwords hidden as far as they can be told (sqlSecrets), and
// cut at maxStatement bytes, with a marker that says how long it was.
func sqlText(raw string) string { return sqlTextOf(raw, 0) }

// sqlTextOf is sqlText of a statement of size bytes, of which raw may be only the start.
func sqlTextOf(raw string, size int) string {
	var b strings.Builder
	at := 0
	for _, f := range sqlSecrets(raw) {
		b.WriteString(raw[at:f.from])
		b.WriteString("'***'")
		at = f.to
	}
	b.WriteString(raw[at:])
	return recordTextOf(b.String(), max(size, len(raw)), size > len(raw))
}

// scrubSecrets is a server's message about statement without the secrets the statement sets (sqlSecrets),
// which a server may repeat in a message about the statement (PostgreSQL's "unterminated quoted string at
// or near", MySQL's "near", SQL Server's "Unclosed quotation mark after the character string"): each is ***.
// A message that still holds the start of one, as a server that cuts what it repeats leaves it, is not
// kept. A secret shorter than 4 characters is left, as sqlwire leaves it: it would be found in ordinary
// words.
func scrubSecrets(statement, message string) string {
	if message == "" {
		return message
	}
	for _, f := range sqlSecrets(statement) {
		v := statement[f.in:max(f.in, f.inTo)]
		if len(v) < 4 {
			continue
		}
		message = strings.ReplaceAll(message, v, "***")
		plain := doubledQuotes.ReplaceAllString(v, "$1$2$3") // as the server holds it, its quotes not doubled
		if len(plain) >= 4 {
			message = strings.ReplaceAll(message, plain, "***")
		}
		if strings.Contains(message, v[:4]) || len(plain) >= 4 && strings.Contains(message, plain[:4]) {
			return "[beacon: the server's message repeats part of a password the statement sets, and is not kept]"
		}
	}
	return message
}

// doubledQuotes are quotes doubled or escaped in a literal.
var doubledQuotes = regexp.MustCompile(`(')'|(")"|\\(['"\\])`)

// quotesHidden is a server's message without what it quotes, from its first quote to its last: a server
// repeats parts of a statement in quotes.
func quotesHidden(message string) string {
	from, to := strings.IndexAny(message, "'\"`"), strings.LastIndexAny(message, "'\"`")
	if from < 0 {
		return message
	}
	if from == to { // one quote, the message cut before the next
		return message[:from+1] + "***"
	}
	return message[:from+1] + "***" + message[to:]
}

// commandName is the word a command Beacon could not read begins with: a MongoDB command document's
// first key, quoted or not, or a Redis command line's first word.
var commandName = regexp.MustCompile(`^[\s{"']*([A-Za-z_$][\w.$-]{0,63})`)

// unreadable is a MongoDB or Redis command Beacon could not read (JSON that is not a command document, as
// mongosh's own syntax is not; a command line whose quotes do not close), as its record keeps it: the
// word it begins with, which says what was tried, and its size. Its other words are not kept: Beacon
// cannot tell which of them is a password (createUser's pwd, AUTH's), as it can once it reads them.
func unreadable(raw string) string {
	name := ""
	if m := commandName.FindStringSubmatch(raw); m != nil {
		name = m[1] + " "
	}
	return fmt.Sprintf("%s[beacon: not read as a command, %d bytes]", name, len(raw))
}

// recordText is a statement's or a command's text as it is recorded: valid UTF-8 without control
// characters other than tabs and line breaks, cut at maxStatement bytes with a marker that says how long
// it was.
func recordText(raw string) string { return recordTextOf(raw, len(raw), false) }

// recordTextOf is recordText of a text of size bytes, of which raw is what is kept so far, cut from it or
// not.
func recordTextOf(raw string, size int, cut bool) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return utf8.RuneError
		}
		return r
	}, strings.ToValidUTF8(raw, string(utf8.RuneError)))
	if len(s) > maxStatement || cut {
		n := min(maxStatement, len(s))
		for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + fmt.Sprintf(" … [beacon: cut at %d KiB of %d bytes]", maxStatement>>10, size)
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
