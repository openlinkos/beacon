package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Live sessions: what is open on the channel can be listed, watched as it happens (the same events its
// recording gets, without what is typed) and ended by a person.

// LiveEvent is one event of a live session as a watcher gets it: o output, r a resize ("COLSxROWS"),
// m a command starting (the command), x the exit status, and end when the session ends. T is seconds
// since the session started, as in its recording.
type LiveEvent struct {
	Type string  `json:"type"`
	T    float64 `json:"t"`
	Data string  `json:"data,omitempty"`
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
	ls := &liveSession{rec: s.rec, cols: s.cols, rows: s.rows, subs: map[chan LiveEvent]struct{}{}, session: s}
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

// LiveHeader is what a watcher gets first: the session and its terminal's size.
type LiveHeader struct {
	Type    string              `json:"type"` // header
	Session store.SessionRecord `json:"session"`
	Cols    int                 `json:"cols"`
	Rows    int                 `json:"rows"`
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
	c := make(chan LiveEvent, 1024)
	ls.mu.Lock()
	if ls.subs == nil {
		ls.mu.Unlock()
		return LiveHeader{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	h := LiveHeader{Type: "header", Session: ls.rec, Cols: ls.cols, Rows: ls.rows}
	for _, e := range ls.backlog {
		if len(c) == cap(c)-1 {
			break
		}
		c <- e
	}
	ls.subs[c] = struct{}{}
	ls.mu.Unlock()
	context.AfterFunc(ctx, func() {
		ls.mu.Lock()
		defer ls.mu.Unlock()
		if _, ok := ls.subs[c]; ok {
			delete(ls.subs, c)
			close(c)
		}
	})
	return h, c, nil
}

// LiveSessions lists the sessions open now that p may see, the newest first.
func (g *Gate) LiveSessions(p store.Principal) []store.SessionRecord {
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

// Live reports whether the session is open now.
func (g *Gate) Live(id string) bool { return g != nil && g.live.get(id) != nil }

// ErrTerminateForbidden is the answer to whoever may not end a session.
var ErrTerminateForbidden = errors.New("ending a session takes a person with machines:write who may see it, or the session's own principal")

// Terminate ends a live session at once, for reason: what it runs on the machine is closed, its record
// says who ended it and why, the audit log and the chat hear of it. It takes a person with
// machines:write who may see the session, or the principal the session is (its own work), or beacon on
// the host.
func (g *Gate) Terminate(ctx context.Context, who Actor, id, reason string) error {
	if g == nil {
		return ErrDisabled
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len([]rune(reason)) > 300 || strings.ContainsAny(reason, "\r\n") {
		return fmt.Errorf("%w: give a reason of one line, at most 300 characters", ErrBadInput)
	}
	ls := g.live.get(id)
	if ls == nil {
		if _, ok := g.d.Store.Session(id); ok {
			return fmt.Errorf("%w: %s has ended", ErrNotLive, id)
		}
		return fmt.Errorf("%w %q", ErrNoSession, id)
	}
	if !cli(who) {
		p, ok := g.principal(who)
		switch {
		case !ok:
			return ErrTerminateForbidden
		case p.Key() == ls.rec.Principal:
		case p.Person() && p.Has("machines:write") && g.d.Store.SessionAccess(p).Visible(ls.rec):
		default:
			return ErrTerminateForbidden
		}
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
