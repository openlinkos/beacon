package sshgate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Live sessions: what is open on the channel can be listed, watched as it happens (the same events its
// recording gets, without what is typed), and ended by who may (mayStop).

// LiveEvent is one event of a live session as a watcher gets it: o output, r a resize ("COLSxROWS"),
// m a command starting (the command) or a marker from Beacon, x the exit status, and end when the
// session ends. A shared session (share.go) adds n, a line for everyone in it (someone joined or left
// it), and p, who is in it now (Participants). T is seconds since the session started, as in its
// recording.
type LiveEvent struct {
	Type         string        `json:"type"`
	T            float64       `json:"t"`
	Data         string        `json:"data,omitempty"`
	Participants []Participant `json:"participants,omitempty"`
}

// liveBacklog is how much output a watcher who joins late is given first, so the screen makes sense: as
// few events, output that follows output in one of at most livePiece. liveEvents is how many they are at
// most, which leaves a watcher's channel (liveQueue) room for what comes next.
const (
	liveBacklog = 256 << 10
	livePiece   = 16 << 10
	liveEvents  = 512
	liveQueue   = 1024
)

// backlogEvent is an event of the backlog, its data still growing.
type backlogEvent struct {
	typ  string
	t    float64
	data []byte
}

// liveSession is a session open on the channel.
type liveSession struct {
	mu      sync.Mutex
	rec     store.SessionRecord
	cols    int
	rows    int
	backlog []backlogEvent
	size    int
	subs    map[chan LiveEvent]struct{}
	session *session

	// What it is shared with (share.go), under sharing, which is taken before, never while, ls.mu or the
	// recording's lock is held: its shares by ID, who is in it through them by
	// participant ID, and the people removed from it, who may not join it again (by principal).
	sharing sync.Mutex
	shares  map[string]*share
	people  map[string]*participant
	barred  map[string]bool
}

// ErrTerminated is the answer to a tool call whose session someone ended.
var ErrTerminated = errors.New("the session was ended")

// ErrNotLive is a session that is not open (any more).
var ErrNotLive = errors.New("the session is not open")

type liveSet struct {
	mu sync.Mutex
	by map[string]*liveSession
}

func (l *liveSet) get(id string) *liveSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.by[id]
}

// goLive makes the session visible as live once its recording has started.
func (g *Gate) goLive(s *session, cast *recorder) {
	ls := &liveSession{rec: s.rec, cols: s.cols, rows: s.rows, subs: map[chan LiveEvent]struct{}{}, session: s,
		shares: map[string]*share{}, people: map[string]*participant{}, barred: map[string]bool{}}
	if ls.cols <= 0 || ls.rows <= 0 {
		ls.cols, ls.rows = 120, 40
	}
	cast.tap = ls.publish
	g.live.mu.Lock()
	g.live.by[s.rec.ID] = ls
	g.live.mu.Unlock()
}

// endLive ends the session's watchers and forgets it.
func (g *Gate) endLive(id string) {
	g.live.mu.Lock()
	ls := g.live.by[id]
	delete(g.live.by, id)
	g.live.mu.Unlock()
	if ls == nil {
		return
	}
	ls.unshare() // its shares end with it; those in it leave as its watchers do
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for c := range ls.subs {
		select {
		case c <- LiveEvent{Type: "end"}:
		default:
		}
		close(c)
	}
	ls.subs = nil
}

// publish passes an event to the watchers and keeps the latest output for those who join later. It
// never waits: a watcher too slow to keep up is dropped.
func (ls *liveSession) publish(e LiveEvent) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if e.Type == "r" {
		var c, r int
		if _, err := fmt.Sscanf(e.Data, "%dx%d", &c, &r); err == nil {
			ls.cols, ls.rows = c, r
		}
	}
	if n := len(ls.backlog); n > 0 && e.Type == "o" && ls.backlog[n-1].typ == "o" && len(ls.backlog[n-1].data)+len(e.Data) <= livePiece {
		ls.backlog[n-1].data = append(ls.backlog[n-1].data, e.Data...)
	} else {
		ls.backlog = append(ls.backlog, backlogEvent{typ: e.Type, t: e.T, data: []byte(e.Data)})
	}
	ls.size += len(e.Data)
	for (ls.size > liveBacklog || len(ls.backlog) > liveEvents) && len(ls.backlog) > 1 {
		ls.size -= len(ls.backlog[0].data)
		ls.backlog = ls.backlog[1:]
	}
	for c := range ls.subs {
		select {
		case c <- e:
		default:
			delete(ls.subs, c)
			close(c)
		}
	}
}

// LiveHeader is what a watcher gets first: the session, its terminal's size, and who is in it through a
// share (share.go).
type LiveHeader struct {
	Type         string              `json:"type"` // header
	Session      store.SessionRecord `json:"session"`
	Cols         int                 `json:"cols"`
	Rows         int                 `json:"rows"`
	Participants []Participant       `json:"participants,omitempty"`
}

// follow subscribes to ls: the header, then the output so far (up to liveBacklog), then each event as it
// comes, ending with end. The channel closes when the session ends, ctx ends, or the follower falls
// behind. It reports false for a session that has ended.
func (ls *liveSession) follow(ctx context.Context) (LiveHeader, chan LiveEvent, bool) {
	c := make(chan LiveEvent, liveQueue)
	people := ls.participants() // before ls.mu (share.go)
	ls.mu.Lock()
	if ls.subs == nil {
		ls.mu.Unlock()
		return LiveHeader{}, nil, false
	}
	h := LiveHeader{Type: "header", Session: ls.rec, Cols: ls.cols, Rows: ls.rows, Participants: people}
	for _, e := range ls.backlog {
		c <- LiveEvent{Type: e.typ, T: e.t, Data: string(e.data)}
	}
	ls.subs[c] = struct{}{}
	ls.mu.Unlock()
	context.AfterFunc(ctx, func() { ls.unfollow(c, LiveEvent{}) })
	return h, c, true
}

// unfollow ends a follower's subscription, with last as its last event when it has a type and there is
// room for it.
func (ls *liveSession) unfollow(c chan LiveEvent, last LiveEvent) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if _, ok := ls.subs[c]; !ok {
		return
	}
	if last.Type != "" {
		select {
		case c <- last:
		default:
		}
	}
	delete(ls.subs, c)
	close(c)
}

// announce passes an event to every follower, without keeping it for those who come later: a line
// about who joined or left, or who is in the session now. A follower too slow for it is dropped.
func (ls *liveSession) announce(e LiveEvent) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for c := range ls.subs {
		select {
		case c <- e:
		default:
			delete(ls.subs, c)
			close(c)
		}
	}
}

// watches reports whether p may watch the live session with record rec: see it in detail.
func (g *Gate) watches(p store.Principal, rec store.SessionRecord) bool {
	access := g.d.Store.SessionAccess(p)
	return access.Details() && access.Visible(rec)
}

// stillWatches is watches for who as they are now, with a credential that still works.
func (g *Gate) stillWatches(who Actor, rec store.SessionRecord) bool {
	p, ok := g.livePrincipal(who)
	return ok && g.watches(p, rec)
}

// watcherLeaves is what someone in a session sees last when their access to it ended.
var watcherLeaves = LiveEvent{Type: "n", Data: "beacon: your access to this machine ended"}

// Watch follows a live session that p may see in detail: the header, then the output so far (up to
// liveBacklog), then each event as it comes, ending with end. The channel closes when the session ends,
// ctx ends, the watcher falls behind, or p may see it no longer (Recheck).
func (g *Gate) Watch(ctx context.Context, p store.Principal, id string) (LiveHeader, <-chan LiveEvent, error) {
	if g == nil {
		return LiveHeader{}, nil, ErrDisabled
	}
	ls := g.live.get(id)
	if ls == nil || !g.watches(p, ls.rec) {
		if _, err := g.sessionRecordFor(p, id); err != nil {
			return LiveHeader{}, nil, err
		}
		return LiveHeader{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	h, c, ok := ls.follow(ctx)
	if !ok {
		return LiveHeader{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	who, rec := Actor{Name: p.Name(), Key: p.Key(), Cred: p.Cred()}, h.Session
	untrack := g.trackWatcher(func() { ls.unfollow(c, watcherLeaves) }, who, func() bool { return g.stillWatches(who, rec) })
	context.AfterFunc(ctx, untrack)
	return h, c, nil
}

// Live reports whether the session is open now.
func (g *Gate) Live(id string) bool { return g != nil && g.live.get(id) != nil }

// ErrTerminateForbidden is the answer to whoever may not end a session.
var ErrTerminateForbidden = errors.New("ending a session takes machines:write and seeing it, or being the session's own principal")

// liveFor is the live session id, or why there is none: ErrNotLive for one that has ended, ErrNoSession
// for one that never was.
func (g *Gate) liveFor(id string) (*liveSession, error) {
	ls := g.live.get(id)
	if ls == nil {
		if _, ok := g.d.Store.Session(id); ok {
			return nil, fmt.Errorf("%w: %s has ended", ErrNotLive, id)
		}
		return nil, fmt.Errorf("%w %q", ErrNoSession, id)
	}
	return ls, nil
}

// mayStop reports whether who may end ls: beacon on the host, a person or an agent with machines:write who
// may see the session (by its machine: an auditor's reading does not count), or the principal own names (the
// session's own).
func (g *Gate) mayStop(who Actor, ls *liveSession, own string) bool {
	if cli(who) {
		return true
	}
	p, ok := g.principal(who)
	switch {
	case !ok:
		return false
	case own != "" && p.Key() == own:
		return true
	case p.ActsForPerson() && p.Has("machines:write") && g.d.Store.SessionReach(p).Visible(ls.rec):
		return true
	}
	return false
}

// Terminate ends a live session at once, for reason: what it runs on the machine is closed, its record
// says who ended it and why, the audit log and the chat hear of it. It takes a person or an
// agent with machines:write who may see the session, or the principal the session is (its own work), or beacon
// on the host.
func (g *Gate) Terminate(ctx context.Context, who Actor, id, reason string) error {
	if g == nil {
		return ErrDisabled
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len([]rune(reason)) > 300 || strings.ContainsAny(reason, "\r\n") {
		return fmt.Errorf("%w: give a reason of one line, at most 300 characters", ErrBadInput)
	}
	ls, err := g.liveFor(id)
	if err != nil {
		return err
	}
	if !g.mayStop(who, ls, ls.rec.Principal) {
		return ErrTerminateForbidden
	}
	ls.session.mu.Lock()
	if ls.session.stopped == "" {
		ls.session.stopped, ls.session.stoppedBy, ls.session.stopReason = store.StoppedTerminated, who.Name, reason
	}
	ls.session.mu.Unlock()
	if cast, _, _ := ls.session.parts(); cast != nil {
		cast.final("m", "beacon: "+who.Name+" ended the session: "+reason)
	}
	if n := ls.session.notify; n != nil {
		n(fmt.Sprintf("beacon: %s ended this session: %s", who.Name, reason))
	}
	if ls.session.terminate != nil {
		closeEach([]tracked{{close: ls.session.terminate}})
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "ssh_terminate", Target: ls.rec.Machine,
		Detail: id + " (" + ls.rec.Agent + "): " + reason})
	g.post(ctx, i18n.T(g.lang(), "%s ended %s's session on %s: %s", who.Name, ls.rec.Agent, ls.rec.Machine, reason))
	return nil
}

// withTerminal reports whether a session with rec has a terminal people can share: a shell, or a command
// run with one.
func withTerminal(rec store.SessionRecord) bool {
	return rec.PTY != nil && *rec.PTY && (rec.Kind == "shell" || rec.Kind == "exec")
}
