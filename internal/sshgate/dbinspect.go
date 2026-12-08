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
// protocol, a message over maxDBMessage) stops the reading, not the forward, and the forward's record
// says why (store.ForwardDatabase). Statements are recorded, never screened.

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
// A reader of the server's answers too (on a database Beacon keeps the login of) adds when it was sent,
// whether its answer was read, how many rows it returned or affected, the server's error, and how long
// the answer took.
type dbStatement struct {
	text           string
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
}

// dbUnit is statements one answer ends, and what the answer said so far: each command's rows (-1 for
// one that says none), the first error and how many commands had completed before it, and when it last
// said something.
type dbUnit struct {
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
	empty := len(bytes.TrimSpace(text)) == 0
	if !r.answers {
		if !empty {
			r.found = append(r.found, dbStatement{text: string(text), prepared: prepared, user: r.user, database: r.database})
		}
		return
	}
	u := &dbUnit{}
	if !empty {
		u.statements = []dbStatement{{text: string(text), prepared: prepared, user: r.user, database: r.database, at: r.at}}
	}
	switch {
	case own:
		r.pending = append(r.pending, u)
	case r.open == nil:
		r.open = u
	default:
		r.open.statements = append(r.open.statements, u.statements...)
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
	r.statementIn([]byte(st.text), st.prepared, true)
}

// unanswered adds a statement no answer is asked for (a MongoDB message with moreToCome): found at once.
func (r *dbReading) unanswered(text string) {
	if len(bytes.TrimSpace([]byte(text))) > 0 {
		r.found = append(r.found, dbStatement{text: text, user: r.user, database: r.database, at: r.at})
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
	r.pending, r.open = append(r.pending, u), nil
}

// command starts a MySQL command's unit, the previous ones ended (MySQL answers one command at a time).
func (r *dbReading) command() {
	if !r.answers {
		return
	}
	for _, u := range r.pending {
		r.answered(u, u.seen)
	}
	r.open = &dbUnit{}
	r.pending = []*dbUnit{r.open}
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
		u.counts, u.seen, u.last = append(u.counts, rows), true, r.at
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
		r.pending = r.pending[1:]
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
		if u != r.open || u.seen {
			r.answered(u, u.seen)
		}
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
// reads the client's commands itself (Redis's) found, untracked as dbReading.sent says.
type dbChunk struct {
	server    bool
	at        time.Time
	b         []byte
	stmt      *dbStatement
	untracked bool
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

	// custody, on a connection Beacon signed in on itself, records each statement with its answer in
	// that session (dbsession.go), and feeding waits for the reader rather than drop it: the record is
	// complete, at the reader's pace.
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
	if t.custody != nil {
		t.q <- c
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

// sent queues a statement the relay found itself, before it passes the statement's last bytes on, so
// that the reader has it before its answer.
func (t *dbTap) sent(st dbStatement, untracked bool) {
	if t.off.Load() {
		return
	}
	c := dbChunk{at: t.g.now(), stmt: &st, untracked: untracked}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed && !t.off.Load() {
		t.q <- c
	}
}

// run reads what is queued until the forward ends, recording the statements found.
func (t *dbTap) run() {
	defer close(t.done)
	if c, ok := t.proto.(interface{ close() }); ok {
		defer c.close()
	}
	r := t.proto.state()
	for c := range t.q {
		if r.done {
			continue // what was queued before it stopped is let go
		}
		if c.stmt != nil {
			r.at = c.at
			r.sent(*c.stmt, c.untracked)
			t.record(c.at, r.found)
			r.found = nil
			continue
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
	t.proto.state().at = c.at
	if c.server {
		t.proto.server(c.b)
	} else {
		t.proto.client(c.b)
	}
}

// record writes the statements found in one chunk as command records of kind sql, in one write; on a
// connection Beacon signed in on, each in its session with its answer.
func (t *dbTap) record(at time.Time, found []dbStatement) {
	if t.custody != nil {
		for _, f := range found {
			f.err = scrubSecrets(f.text, f.err) // a server's message may repeat a password the statement sets
			t.custody.statement(f, outcomeLine(f))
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
			Machine: rec.Machine, Account: rec.Account, Command: sqlText(f.text), Database: dbName(f.database),
			DatabaseUser: dbName(f.user), Prepared: f.prepared, Run: rec.Run, Reason: rec.Reason})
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

// secretLiteral finds the literal a statement sets a password or a secret with: PASSWORD 'x', PASSWORD =
// 'x', PASSWORD('x'), MASTER_PASSWORD = 'x', OLD_PASSWORD = N'x' and the like, SECRET = 'x' (SQL
// Server's credentials), @passwd = 'x' (sp_addlogin's), SET PASSWORD FOR user = 'x', IDENTIFIED BY 'x'
// and IDENTIFIED WITH plugin BY or AS 'x'. A literal without its closing quote runs to the end of the
// text, as the server reads it.
var secretLiteral = regexp.MustCompile(`(?i)(\b\w*(?:password|passwd|secret)\s*(?:=\s*)?(?:password\s*\(\s*)?|` +
	`\bpassword\s+for\s+\S+?\s*=\s*(?:password\s*\(\s*)?|` +
	`\bidentified\s+(?:with\s+\S+\s+)?(?:by|as)\s+(?:password\s*\(\s*)?)` +
	`([en]?'(?:[^'\\]|\\.|'')*(?:'|\z)|"(?:[^"\\]|\\.|"")*(?:"|\z))`)

// sqlLiteral is a quoted literal, as secretLiteral reads one.
const sqlLiteral = `'(?:[^'\\]|\\.|'')*(?:'|\z)|"(?:[^"\\]|\\.|"")*(?:"|\z)`

// secretCall finds a call of a SQL Server procedure that takes a password among its arguments, by
// position as well as by name (sp_addlogin 'app', 'x'; sp_password NULL, 'x', 'app'), up to the end of
// its line or statement; every literal it is given is hidden, since which is the password cannot be told.
var secretCall = regexp.MustCompile(`(?i)\bsp_(?:addlogin|password|setapprole|approlepassword|addapprole|addlinkedsrvlogin)\b` +
	`(?:[^;'"\n]|` + sqlLiteral + `)*`)

var quotedLiteral = regexp.MustCompile(sqlLiteral)

// sqlText is a statement's text as it is recorded: valid UTF-8 without control characters other than
// tabs and line breaks, the literals that set passwords hidden as far as they can be told, and cut at
// maxStatement bytes, with a marker that says how long it was.
func sqlText(raw string) string {
	raw = secretCall.ReplaceAllStringFunc(raw, func(call string) string { return quotedLiteral.ReplaceAllString(call, "'***'") })
	return recordText(secretLiteral.ReplaceAllString(raw, "${1}'***'"))
}

// scrubSecrets is a server's message about statement without the secrets the statement sets
// (secretLiteral's literals), which a server may repeat in a message about the statement (PostgreSQL's
// "unterminated quoted string at or near", MySQL's "near", SQL Server's "Unclosed quotation mark after
// the character string"): each is ***. A message that still holds the start of one, as a server that cuts
// what it repeats leaves it, is not kept. A secret shorter than 4 characters is left, as sqlwire leaves
// it: it would be found in ordinary words.
func scrubSecrets(statement, message string) string {
	if message == "" {
		return message
	}
	for _, m := range secretLiteral.FindAllStringSubmatch(statement, -1) {
		v := strings.TrimLeft(m[2], "eEnN")
		if v == "" {
			continue
		}
		v = strings.TrimSuffix(v[1:], v[:1]) // its quotes
		if len(v) < 4 {
			continue
		}
		message = strings.ReplaceAll(message, v, "***")
		if strings.Contains(message, v[:4]) {
			return "[beacon: the server's message repeats part of a password the statement sets, and is not kept]"
		}
	}
	return message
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
func recordText(raw string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return utf8.RuneError
		}
		return r
	}, strings.ToValidUTF8(raw, string(utf8.RuneError)))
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
