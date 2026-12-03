package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Live sessions: what is open on the channel can be listed, watched as it happens (the same events its
// recording gets, without what is typed), locked and unlocked, and ended by a person.

// LiveEvent is one event of a live session as a watcher gets it: o output, r a resize ("COLSxROWS"),
// m a command starting (the command) or a marker from Beacon, x the exit status, l the session locked
// (Locked) or unlocked (none), and end when the session ends. A shared session (share.go) adds n, a line
// for everyone in it (someone joined or left, locked or unlocked it), and p, who is in it now
// (Participants). T is seconds since the session started, as in its recording.
type LiveEvent struct {
	Type         string        `json:"type"`
	T            float64       `json:"t"`
	Data         string        `json:"data,omitempty"`
	Participants []Participant `json:"participants,omitempty"`
	Locked       *SessionLock  `json:"locked,omitempty"`
}

// liveBacklog is how much output a watcher who joins late is given first, so the screen makes sense.
const liveBacklog = 256 << 10

// liveSession is a session open on the channel.
type liveSession struct {
	mu      sync.Mutex
	rec     store.SessionRecord
	cols    int
	rows    int
	backlog []LiveEvent
	size    int
	subs    map[chan LiveEvent]struct{}
	session *session

	// What it is shared with (share.go), under sharing, which is taken before, never while, ls.mu, the
	// session's or the recording's lock is held: its shares by ID, who is in it through them by
	// participant ID, and the people removed from it, who may not join it again (by principal).
	sharing sync.Mutex
	shares  map[string]*share
	people  map[string]*participant
	barred  map[string]bool
}

// ErrTerminated is the answer to a tool call whose session someone ended.
var ErrTerminated = errors.New("the session was ended by a person")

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
	ls.backlog = append(ls.backlog, e)
	ls.size += len(e.Data)
	for ls.size > liveBacklog && len(ls.backlog) > 1 {
		ls.size -= len(ls.backlog[0].Data)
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

// LiveHeader is what a watcher gets first: the session, its terminal's size, who locked it when it is
// locked, and who is in it through a share (share.go).
type LiveHeader struct {
	Type         string              `json:"type"` // header
	Session      store.SessionRecord `json:"session"`
	Cols         int                 `json:"cols"`
	Rows         int                 `json:"rows"`
	Locked       *SessionLock        `json:"locked,omitempty"`
	Participants []Participant       `json:"participants,omitempty"`
}

// follow subscribes to ls: the header, then the output so far (up to liveBacklog), then each event as it
// comes, ending with end. The channel closes when the session ends, ctx ends, or the follower falls
// behind. It reports false for a session that has ended.
func (ls *liveSession) follow(ctx context.Context) (LiveHeader, chan LiveEvent, bool) {
	c := make(chan LiveEvent, 1024)
	locked := ls.session.locked() // before ls.mu, which the recording takes while the session's lock is held
	people := ls.participants()   // before ls.mu too (share.go)
	ls.mu.Lock()
	if ls.subs == nil {
		ls.mu.Unlock()
		return LiveHeader{}, nil, false
	}
	h := LiveHeader{Type: "header", Session: ls.rec, Cols: ls.cols, Rows: ls.rows, Locked: locked, Participants: people}
	for _, e := range ls.backlog {
		if len(c) == cap(c)-1 {
			break
		}
		c <- e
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

// Watch follows a live session that p may see in detail: the header, then the output so far (up to
// liveBacklog), then each event as it comes, ending with end. The channel closes when the session ends,
// ctx ends, or the watcher falls behind.
func (g *Gate) Watch(ctx context.Context, p store.Principal, id string) (LiveHeader, <-chan LiveEvent, error) {
	if g == nil {
		return LiveHeader{}, nil, ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	ls := g.live.get(id)
	if ls == nil || !access.Details() || !access.Visible(ls.rec) {
		if _, err := g.sessionRecordFor(p, id); err != nil {
			return LiveHeader{}, nil, err
		}
		return LiveHeader{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	h, c, ok := ls.follow(ctx)
	if !ok {
		return LiveHeader{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	return h, c, nil
}

// Live reports whether the session is open now.
func (g *Gate) Live(id string) bool { return g != nil && g.live.get(id) != nil }

// ErrTerminateForbidden is the answer to whoever may not end a session.
var ErrTerminateForbidden = errors.New("ending a session takes a person with machines:write who may see it, or the session's own principal")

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

// mayStop reports whether who may end, lock or unlock ls: beacon on the host, a person with
// machines:write who may see the session, or the principal own names (the session's own, to end or
// lock it; the one that locked it, to unlock it).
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
	case p.Person() && p.Has("machines:write") && g.d.Store.SessionAccess(p).Visible(ls.rec):
		return true
	}
	return false
}

// Terminate ends a live session at once, for reason: what it runs on the machine is closed, its record
// says who ended it and why, the audit log and the chat hear of it. It takes a person with
// machines:write who may see the session, or the principal the session is (its own work), or beacon on
// the host. A locked session ends the same way.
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
		ls.session.terminate()
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_terminate", Target: ls.rec.Machine,
		Detail: id + " (" + ls.rec.Agent + "): " + reason})
	g.post(ctx, i18n.T(g.lang(), "%s ended %s's session on %s: %s", who.Name, ls.rec.Agent, ls.rec.Machine, reason))
	return nil
}

// SessionLock is who locked a live session, when and why (Reason may be empty).
type SessionLock struct {
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

// ErrLockForbidden is the answer to whoever may not lock or unlock a session.
var ErrLockForbidden = errors.New("locking a session takes a person with machines:write who may see it, or the session's own principal; unlocking it, such a person or whoever locked it")

// ErrNotLockable is the answer to locking a session without a terminal: its input and output are data
// (a copy, a forwarded port, a tool's command), which a lock would cut, so it can only be ended.
var ErrNotLockable = errors.New("only a session with a terminal (a shell, or a command run with one) can be locked; end other sessions instead")

// lockable reports whether a session with rec can be locked: one with a terminal, a shell or a command.
func lockable(rec store.SessionRecord) bool {
	return rec.PTY != nil && *rec.PTY && (rec.Kind == "shell" || rec.Kind == "exec")
}

// Lock locks a live session with a terminal, as JumpServer locks one, until someone unlocks it: what its
// user types is dropped rather than sent to the machine (nothing of it arrives later), and what the
// machine prints is recorded, and seen by those who watch, but not sent to the user. The connection stays
// open; the user's terminal says who locked it, and the recording has a marker. Ending the session, the
// pause switch and Recheck close a locked session as any other. It takes whoever may end the session
// (mayStop); reason, which may be empty, is one line. A session locked already stays as it was locked.
func (g *Gate) Lock(ctx context.Context, who Actor, id, reason string) (SessionLock, error) {
	if g == nil {
		return SessionLock{}, ErrDisabled
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 300 || strings.ContainsAny(reason, "\r\n") {
		return SessionLock{}, fmt.Errorf("%w: a reason is one line, at most 300 characters", ErrBadInput)
	}
	ls, err := g.liveFor(id)
	if err != nil {
		return SessionLock{}, err
	}
	if !g.mayStop(who, ls, ls.rec.Principal) {
		return SessionLock{}, ErrLockForbidden
	}
	key := who.Key
	if p, ok := g.principal(who); ok {
		key = p.Key()
	}
	s := ls.session
	s.lockOps.Lock()
	defer s.lockOps.Unlock()
	s.mu.Lock()
	switch {
	case s.finished || s.stopped != "":
		s.mu.Unlock()
		return SessionLock{}, fmt.Errorf("%w: %s is ending", ErrNotLive, id)
	case !lockable(s.rec):
		s.mu.Unlock()
		return SessionLock{}, ErrNotLockable
	case s.lock != nil:
		l := *s.lock
		s.mu.Unlock()
		return l, nil
	}
	l := SessionLock{By: who.Name, At: g.now().UTC(), Reason: reason}
	s.lock, s.lockKey = &l, key
	cast := s.cast
	s.mu.Unlock()
	why := ""
	if reason != "" {
		why = ": " + reason
	}
	if !cast.event("m", "beacon: "+who.Name+" locked the session"+why) {
		s.halt()
	}
	if n := s.notify; n != nil {
		n("beacon: " + who.Name + " locked this session" + why + ". Nothing you type reaches the machine until it is unlocked.")
	}
	ls.announce(LiveEvent{Type: "n", Data: "beacon: " + who.Name + " locked the session" + why + ". Nothing typed reaches the machine until it is unlocked."})
	ls.announce(LiveEvent{Type: "l", Locked: &l})
	if n := s.lockNote; n != nil {
		n(&l)
	}
	detail := id + " (" + ls.rec.Agent + ")" + why
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_lock", Target: ls.rec.Machine, Detail: detail})
	if reason != "" {
		g.post(ctx, i18n.T(g.lang(), "%s locked %s's session on %s: %s", who.Name, ls.rec.Agent, ls.rec.Machine, reason))
	} else {
		g.post(ctx, i18n.T(g.lang(), "%s locked %s's session on %s", who.Name, ls.rec.Agent, ls.rec.Machine))
	}
	return l, nil
}

// Unlock lets a locked session go on: what its user types reaches the machine again, and what the
// machine prints reaches the user from then on (what it printed while locked is in the recording). It
// takes a person with machines:write who may see the session, beacon on the host, or whoever locked it.
// A session that is not locked stays as it is.
func (g *Gate) Unlock(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	ls, err := g.liveFor(id)
	if err != nil {
		return err
	}
	s := ls.session
	s.lockOps.Lock()
	defer s.lockOps.Unlock()
	s.mu.Lock()
	by := s.lockKey
	s.mu.Unlock()
	if !g.mayStop(who, ls, by) {
		return ErrLockForbidden
	}
	s.mu.Lock()
	if s.lock == nil {
		s.mu.Unlock()
		return nil
	}
	cast, notify := s.cast, s.notify
	s.mu.Unlock()
	// Tell the user first, while what the machine prints is still held back, so that the line comes
	// before the output it lets through.
	if notify != nil {
		notify("beacon: " + who.Name + " unlocked this session.")
	}
	s.mu.Lock()
	s.lock, s.lockKey = nil, ""
	s.mu.Unlock()
	if !cast.event("m", "beacon: "+who.Name+" unlocked the session") {
		s.halt()
	}
	ls.announce(LiveEvent{Type: "n", Data: "beacon: " + who.Name + " unlocked the session."})
	ls.announce(LiveEvent{Type: "l"})
	if n := s.lockNote; n != nil {
		n(nil)
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_unlock", Target: ls.rec.Machine,
		Detail: id + " (" + ls.rec.Agent + ")"})
	g.post(ctx, i18n.T(g.lang(), "%s unlocked %s's session on %s", who.Name, ls.rec.Agent, ls.rec.Machine))
	return nil
}

// LockOf is who locked the live session id, or nil when it is not locked (or not live).
func (g *Gate) LockOf(id string) *SessionLock {
	if g == nil {
		return nil
	}
	ls := g.live.get(id)
	if ls == nil {
		return nil
	}
	return ls.session.locked()
}

// liveSessions lists the sessions open now that p may see, the newest first.
func (g *Gate) liveSessions(p store.Principal) []store.SessionRecord {
	if g == nil {
		return nil
	}
	access := g.d.Store.SessionAccess(p)
	g.live.mu.Lock()
	out := make([]store.SessionRecord, 0, len(g.live.by))
	for _, ls := range g.live.by {
		if access.Visible(ls.rec) {
			r := ls.rec
			r.BytesIn, r.BytesOut = ls.session.in.Load(), ls.session.out.Load()
			if !access.Details() {
				r.Command, r.Recording = "", ""
			}
			out = append(out, r)
		}
	}
	g.live.mu.Unlock()
	slices.SortFunc(out, func(a, b store.SessionRecord) int { return strings.Compare(b.ID, a.ID) })
	return out
}
