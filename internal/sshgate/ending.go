package sshgate

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// How sessions end when neither their client nor their machine need take part in it: one that reads
// nothing any more, or answers nothing, holds up neither the end nor anyone else's.

const (
	// endWait is how long a session Beacon ends waits for its client and its machine to take the end; then
	// it is filed without them.
	endWait = 2 * time.Second
	// closeWait is how long closing several things at once waits for the slowest of them.
	closeWait = 3 * time.Second
	// maxNotices is how many lines may wait for a client that reads nothing.
	maxNotices = 32
	// stopWait is how long a Beacon that stops, or gives up the lease, waits for its sessions to be filed:
	// less than the ten seconds Docker gives a container before it kills it, and those the lease waits.
	stopWait = 8 * time.Second
)

// closeEach closes each of items beside the others, so that one whose closing waits holds up none of
// them, and returns when all are closed, or after closeWait.
func closeEach(items []tracked) {
	if len(items) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, t := range items {
		wg.Go(t.close)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWait):
	}
}

// until runs f, which passes what a session's client and its machine say until both are done. Once ended
// is closed (Beacon ended the session) it is waited for no longer than endWait: f then goes on by itself
// until their connections close, and what it passes is neither recorded nor waited for. It reports
// whether f is done.
func until(ended <-chan struct{}, f func()) bool {
	over := make(chan struct{})
	go func() {
		defer close(over)
		f()
	}()
	select {
	case <-over:
		return true
	case <-ended:
	}
	select {
	case <-over:
		return true
	case <-time.After(endWait):
		return false
	}
}

// notices are the lines Beacon says in a session's terminal of its own accord. Whoever says one never
// waits for the client: they are written one after another beside them, and a client that reads nothing
// misses those said once maxNotices wait.
type notices struct {
	mu   sync.Mutex
	todo []func()
	busy bool
	free chan struct{} // closed once nothing is left to write; made when writing starts
}

// say has write, which writes one line, run after those said before it.
func (n *notices) say(write func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.todo) >= maxNotices {
		return
	}
	n.todo = append(n.todo, write)
	if !n.busy {
		n.busy, n.free = true, make(chan struct{})
		go n.run()
	}
}

func (n *notices) run() {
	for {
		n.mu.Lock()
		if len(n.todo) == 0 {
			n.busy = false
			close(n.free)
			n.mu.Unlock()
			return
		}
		write := n.todo[0]
		n.todo = n.todo[1:]
		n.mu.Unlock()
		write()
	}
}

// wait returns once what was said is written, or after endWait.
func (n *notices) wait() {
	n.mu.Lock()
	busy, free := n.busy, n.free
	n.mu.Unlock()
	if !busy {
		return
	}
	select {
	case <-free:
	case <-time.After(endWait):
	}
}

// counted adds what w takes to n as it does, so that a session ended without its client counts it too.
type counted struct {
	w io.Writer
	n *atomic.Int64
}

func (c counted) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// oneWriter passes one write at a time to w: an SSH channel's stderr, which takes no two at once.
type oneWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (o *oneWriter) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.w.Write(p)
}

// errClientLeft is a write to a client that took nothing for endWait after its session ended.
var errClientLeft = errors.New("the client takes nothing any more")

// patient gives a client what is for it, one thing at a time. Once gone is closed, the client is waited
// for no longer than endWait, and after that never again.
type patient struct {
	mu   sync.Mutex
	gone <-chan struct{} // nil: the client is waited for as long as it takes
	left bool
}

// give runs f, which may wait for the client.
func (p *patient) give(f func() error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.left {
		return errClientLeft
	}
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-p.gone:
	}
	select {
	case err := <-done:
		return err
	case <-time.After(endWait):
		p.left = true
		return errClientLeft
	}
}

// filing is the sessions open here that are not on record as ended yet, and what writes the records of a
// session after its end (its command, its file transfer), so that a Beacon that stops waits for them, and
// so that a session of this instance is never taken for one an earlier Beacon left open.
type filing struct {
	mu       sync.Mutex
	stopping bool // nothing starts any more
	sessions map[string]bool
	work     int
}

// begin counts session id, before its record is first stored. It reports false once Beacon is stopping.
func (f *filing) begin(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopping {
		return false
	}
	if f.sessions == nil {
		f.sessions = map[string]bool{}
	}
	f.sessions[id] = true
	return true
}

// end says session id is on record as it ended.
func (f *filing) end(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, id)
}

func (f *filing) has(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[id]
}

// closed reports whether Beacon is stopping.
func (f *filing) closed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopping
}

func (f *filing) left() (sessions, work int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions), f.work
}

// working counts the caller among what a Beacon that stops waits for, until the function returned is
// called: it writes records of a session once the session has ended.
func (g *Gate) working() func() {
	g.filing.mu.Lock()
	g.filing.work++
	g.filing.mu.Unlock()
	return func() {
		g.filing.mu.Lock()
		g.filing.work--
		g.filing.mu.Unlock()
	}
}

// Hold is this instance's hold on the channel, until ctx ends (the HA lease is lost, or Beacon stops): it
// ends the sessions an earlier Beacon left open here, and as ctx ends it closes what is open and waits
// until it is on record, so that the lease is not given up before.
func (g *Gate) Hold(ctx context.Context) {
	if g == nil {
		return
	}
	g.EndInterrupted()
	<-ctx.Done()
	g.shut()
}

// Stop closes everything open on the channel as Beacon stops, and returns once each session is on record
// with its recording sealed, or after stopWait; the next start ends what is left (EndInterrupted). Nothing
// starts from then on.
func (g *Gate) Stop() {
	if g == nil {
		return
	}
	g.filing.mu.Lock()
	g.filing.stopping = true
	g.filing.mu.Unlock()
	if sessions, work := g.shut(); sessions+work > 0 {
		g.d.Log.Warn("some sessions were not on record when Beacon stopped; the next start ends them", "sessions", sessions, "records", work)
	}
}

// shut closes what is open and waits until it is on record, for at most stopWait. It closes again what
// opened as it closed. It reports what is left.
func (g *Gate) shut() (sessions, work int) {
	deadline := time.Now().Add(stopWait)
	var again time.Time
	for {
		if now := time.Now(); !now.Before(again) {
			g.interrupt()
			again = time.Now().Add(500 * time.Millisecond)
		}
		if sessions, work = g.filing.left(); sessions+work == 0 || time.Now().After(deadline) {
			return sessions, work
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// interrupt closes everything open because this instance stops serving the channel, which the sessions'
// and the jobs' records then say. It reports how many connections and calls it closed. The sessions are
// marked before anything ends: a job's, ended with its job, would otherwise be filed without the reason.
func (g *Gate) interrupt() int {
	g.live.mu.Lock()
	open := slices.Collect(maps.Values(g.live.by))
	g.live.mu.Unlock()
	for _, ls := range open {
		s := ls.session
		s.mu.Lock()
		if s.stopped == "" && !s.finished {
			s.stopped = store.StoppedInterrupted
		}
		s.mu.Unlock()
	}
	g.jobs.interrupt()
	return g.closeAll()
}
