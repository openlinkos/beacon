package sshgate

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A session on a database Beacon keeps the login of (databases.go): one connection, of kind database,
// whose Machine is the database's store.DatabaseTarget and whose Account is the database's account. It
// goes live and its record is stored before Beacon signs in to the server. Each statement is on its
// recording as what was sent (an input event) and what came of it (output: the result as Beacon showed
// it, for a statement Beacon ran; a line with the row count or the server's error and the time it took,
// for one the caller's own client sent), in its transcript with that output, and in a command record of
// kind sql with its row count or error and its duration. The pause switch and Recheck close it (it is
// tracked as a request of the Kubernetes proxy is), and a person ends it as any live session.

// maxDBTranscript is how many statements a database session's transcript keeps, with their output;
// their command records keep every one.
const maxDBTranscript = 1000

// maxDBEcho is how much of a statement a database session's recording shows; its command record keeps
// more (maxStatement).
const maxDBEcho = 4 << 10

// dbSession is one connection to a database, recorded.
type dbSession struct {
	g       *Gate
	s       *session
	d       store.Database
	account string

	mu         sync.Mutex
	user, name string // the server's user Beacon signed in as, and the database on the server now
	statements int
	untrack    func()
	ended      chan struct{} // closed as Beacon ends the session (until)
}

// dbStill is what keeps a connection to d as account open for who: the database is the one it was (its
// registration and route), and who may still use it as the account, with a credential that still works.
func (g *Gate) dbStill(who Actor, d store.Database, account string) func() bool {
	return func() bool {
		cur, ok := g.d.Store.Database(d.Name)
		if !ok || cur.Registration != d.Registration || cur.Address != d.Address || cur.Via != d.Via || cur.TLS != d.TLS ||
			cur.CA != d.CA || cur.TLSServerName != d.TLSServerName {
			return false
		}
		p, ok := g.livePrincipal(who)
		return ok && p.UsesDatabase(cur, account)
	}
}

// openDBSession starts recording a connection of who to d as account: its record is stored and it goes
// live before Beacon signs in. Command is what the session's record says it ran (a statement Beacon
// runs; none for a client's own connection). Terminate closes the connection, when a person ends it,
// its recording takes no more, the pause switch is pressed or who may no longer use the database.
func (g *Gate) openDBSession(who Actor, d store.Database, account, command string, terminate func()) (*dbSession, error) {
	if err := g.KubeReady(); err != nil {
		return nil, err
	}
	now := g.now()
	s := &session{g: g, who: who, cols: 120, rows: 40, rec: store.SessionRecord{ID: newID(now), Agent: who.Name, Principal: who.Key,
		Credential: who.Cred, Via: who.Via, Machine: store.DatabaseTarget(d.Name), Account: account, Critical: d.Critical, Gateway: d.Via,
		Started: now.UTC(), Address: who.Address, Run: who.Run, Reason: who.Reason, Database: &store.ForwardDatabase{Kind: d.Engine}}}
	ended := make(chan struct{})
	end := sync.OnceFunc(func() { // neither side is waited for long from then on (until)
		close(ended)
		go terminate()
	})
	s.terminate = end
	s.stop = func(error) { end() }
	if err := s.start(KindDatabase, command); err != nil {
		return nil, err
	}
	ds := &dbSession{g: g, s: s, d: d, account: account, ended: ended}
	ds.untrack = g.TrackKube(end, who, g.dbStill(who, d, account))
	return ds, nil
}

// id is the session's id.
func (ds *dbSession) id() string { return ds.s.record().ID }

// signedIn notes the server's user Beacon signed in as and the database it signed in to.
func (ds *dbSession) signedIn(user, name string) {
	ds.mu.Lock()
	ds.user, ds.name = user, name
	ds.mu.Unlock()
}

// prompt is what the recording shows before a statement, as a client's prompt would.
func (ds *dbSession) prompt(database string) string {
	if database == "" {
		database = ds.d.Name
	}
	return ds.account + "@" + database + "=> "
}

// crlf turns line ends into a terminal's, for the recording.
func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

// statement records one statement and what came of it: answer is its output (the result as Beacon
// showed it, or a line saying how it ended). It returns the command record's sequence number (0 when it
// could not be written).
func (ds *dbSession) statement(f dbStatement, answer string) uint64 {
	s := ds.s
	text := ""
	if ds.d.Engine == store.DatabaseRedis || ds.d.Engine == store.DatabaseMongoDB {
		text = recordTextOf(f.text, max(f.size, len(f.text)), f.size > 0) // a command as its reader wrote it, its secrets out already
	} else {
		text = sqlTextOf(f.text, f.size)
	}
	ds.mu.Lock()
	user, database := ds.user, ds.name
	ds.statements++
	ds.mu.Unlock()
	if f.user != "" {
		user = f.user
	}
	if f.database != "" {
		database = f.database
	}
	cast, _, _ := s.parts()
	off := cast.offset()
	echo := text
	if len(echo) > maxDBEcho {
		echo = short(echo, maxDBEcho) + " … [beacon: the record keeps more]"
	}
	ok := cast.event("o", crlf(ds.prompt(database)+echo+"\n"+answer+"\n"))
	if !ok {
		s.halt()
	}
	rec := s.record()
	s.mu.Lock()
	if len(s.ran) < maxDBTranscript {
		s.ran = append(s.ran, Command{Command: text, Output: answer, Started: f.at.UTC(), Ms: f.ms, Offset: off, Kind: store.KindSQL,
			Database: dbName(database), DatabaseUser: dbName(user), Prepared: f.prepared})
	} else {
		s.cut = true
	}
	s.mu.Unlock()
	person, agent := actorParts(rec.Agent, rec.Principal)
	at := f.at
	if at.IsZero() {
		at = ds.g.now()
	}
	seq, err := ds.g.d.Store.RecordCommandSeq(store.CommandRecord{Time: at.UTC(), Session: rec.ID, Offset: off, Actor: rec.Agent,
		Person: person, Agent: agent, Principal: rec.Principal, Via: rec.Via, Kind: store.KindSQL, Machine: rec.Machine, Account: rec.Account,
		Command: text, Database: dbName(database), DatabaseUser: dbName(user), Prepared: f.prepared, Rows: f.rows, Reply: f.reply, Error: f.err,
		Ms: f.ms, Run: rec.Run, Reason: rec.Reason})
	if err != nil {
		ds.g.d.Log.Error("a SQL statement was not recorded", "session", rec.ID, "err", err)
		return 0
	}
	return seq
}

// unread ends a session Beacon can read no further, for why (a store.Unrecorded* reason, which its record
// says too): nothing runs on a connection signed in with a login Beacon keeps without a record.
func (ds *dbSession) unread(why string) {
	ds.g.d.Log.Warn("a database session could not be read further; closed", "session", ds.id(), "database", ds.d.Name, "why", why)
	ds.halt(store.StoppedUnread, "beacon: what came next could not be read; Beacon closed the session")
}

// halt ends the session from Beacon's side: its record says why (a store.Stopped* value), and its recording
// ends with note.
func (ds *dbSession) halt(stopped, note string) {
	s := ds.s
	s.mu.Lock()
	first := s.stopped == ""
	if first {
		s.stopped = stopped
	}
	s.mu.Unlock()
	if cast, _, _ := s.parts(); first && cast != nil {
		cast.final("m", note)
	}
	s.terminate()
}

// outcomeLine is what the recording and the transcript say of a statement the caller's own client sent:
// how many rows, or the server's error, and how long the answer took.
func outcomeLine(f dbStatement) string {
	took := strconv.FormatInt(f.ms, 10) + " ms"
	switch {
	case !f.answered:
		return "-- no answer was read"
	case f.err != "":
		return "-- error " + f.err + " (" + took + ")"
	case f.prepared && f.rows == nil:
		return "-- prepared (" + took + ")"
	case f.reply != "":
		return "-- " + f.reply + " (" + took + ")"
	case f.rows != nil:
		n := *f.rows
		if n == 1 {
			return "-- 1 row (" + took + ")"
		}
		return fmt.Sprintf("-- %d rows (%s)", n, took)
	}
	return "-- done (" + took + ")"
}

// finish files the session as it ended: why is why Beacon stopped reading its statements before it
// ended (a store.Unrecorded* reason), reached whether Beacon signed in to the server.
func (ds *dbSession) finish(why string, reached bool) store.SessionRecord {
	ds.untrack()
	ds.mu.Lock()
	fd := &store.ForwardDatabase{Kind: ds.d.Engine, User: dbName(ds.user), Name: dbName(ds.name), Statements: ds.statements, Unrecorded: why}
	ds.mu.Unlock()
	ds.s.setDatabase(fd)
	return ds.s.finish(nil, reached).SessionRecord
}

// stopped reports whether Beacon closed the session itself, and why, in the record's words.
func (ds *dbSession) stopped() string {
	ds.s.mu.Lock()
	defer ds.s.mu.Unlock()
	return ds.s.stopped
}

// since is how long since t, in milliseconds.
func (g *Gate) since(t time.Time) int64 { return max(0, g.now().Sub(t).Milliseconds()) }
