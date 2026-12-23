package sshgate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// A visit of the file manager: the console's file manager names its visit (a person opening it on a
// machine as an account), and every operation of the visit goes over one connection to the machine, in
// one session on record, rather than a session each. Each operation is still checked against the access
// rules as it starts and is a file transfer of the visit's session, as before. A call that names no visit
// is a visit of its own, of one operation.

// fileSession is one operation of the file manager: the visit's session, the SFTP channel the operation
// has to itself, and how to give it back.
type fileSession struct {
	s     *session
	c     *sftpClient
	done  func()
	m     store.Machine
	ended *atomic.Bool
}

// fileVisitIdle is how long a visit of the file manager stays open with nothing asked of it.
var fileVisitIdle = 5 * time.Minute

// fileVisit is one visit of the file manager to a machine as one account: one connection, one session
// on record, and the SFTP channels its operations take (one at rest between them, more while they
// overlap, as a listing during an upload does). A visit ends when the person leaves (EndFileVisit),
// after fileVisitIdle with nothing asked of it, and as any session ends: access ending (Recheck), the
// pause switch, a person ending its session.
type fileVisit struct {
	g      *Gate
	key    visitKey // its place among the visits; none (no visit) for a visit of one operation
	m      store.Machine
	ended  atomic.Bool
	once   sync.Once
	cancel context.CancelFunc

	mu      sync.Mutex
	cl      *ssh.Client
	s       *session
	rest    *sftpClient // the channel at rest, for the next operation
	busy    int
	timer   *time.Timer
	untrack func()
}

// visitSet is the visits of the file manager open now, by who, machine, account and visit.
type visitSet struct {
	mu sync.Mutex
	by map[visitKey]*fileVisit
}

// visitKey is where a visit sits: only the principal that opened it, with the same credential, finds it
// again, and only for the agent run and reason it was opened for, which its session and every transfer
// in it are recorded with; a call for another run or reason has a visit of its own.
type visitKey struct {
	principal, cred, run, reason string
	machine, account, visit      string
}

func keyOf(who Actor, machine, account, visit string) visitKey {
	return visitKey{principal: who.Key, cred: who.Cred, run: who.Run, reason: who.Reason, machine: machine, account: account, visit: visit}
}

// validVisit reports whether a visit's id, which the console makes, is one: 8 to 64 letters, digits,
// dashes and underscores.
func validVisit(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// errVisitOver is a visit that ended between its lookup and the operation's start.
var errVisitOver = errors.New("the file manager's visit ended")

// openFiles gives an operation of the file manager on machine as account for who: in the visit named,
// while it is open and on the machine as it was, else in a visit opened for it, which stays open for
// the next operations when it is named. Label is the session's command for a visit of one operation.
func (g *Gate) openFiles(ctx context.Context, who Actor, machine, account, visit, label string) (*fileSession, error) {
	if err := g.requireLeader(); err != nil {
		return nil, err
	}
	if visit != "" && !validVisit(visit) {
		return nil, fmt.Errorf("%w: visit is 8 to 64 letters, digits, dashes and underscores", ErrBadInput)
	}
	m, err := g.admit(who, machine, account)
	if err != nil {
		return nil, err
	}
	var key visitKey
	if visit != "" {
		key = keyOf(who, m.Name, m.User, visit)
		g.visits.mu.Lock()
		v := g.visits.by[key]
		g.visits.mu.Unlock()
		if v != nil && sameMachine(v.m, m) {
			if fs, err := v.take(ctx); err == nil {
				return fs, nil
			}
		}
		if v != nil {
			v.close() // the machine changed under it, or it broke: a new visit takes its place
		}
		label = "file manager"
	}
	v, err := g.openVisit(ctx, who, m, label)
	if err != nil {
		return nil, err
	}
	if key.visit != "" {
		g.visits.mu.Lock()
		if g.visits.by[key] == nil { // else another operation opened the visit meanwhile: this one is of one operation
			v.key = key
			g.visits.by[key] = v
			v.mu.Lock()
			v.timer = time.AfterFunc(fileVisitIdle, v.idle)
			v.mu.Unlock()
		}
		g.visits.mu.Unlock()
	}
	fs, err := v.take(ctx)
	if err != nil {
		v.close()
		return nil, g.endedError(who, m)
	}
	return fs, nil
}

// openVisit connects to m, as admitted, for who, and starts the visit's session once the machine's SFTP
// server answers.
func (g *Gate) openVisit(ctx context.Context, who Actor, m store.Machine, label string) (*fileVisit, error) {
	ctx, cancel := context.WithCancel(ctx)
	v := &fileVisit{g: g, m: m, cancel: cancel}
	v.untrack = g.track(v.close, who, m.Name, &m)
	fail := func(err error) (*fileVisit, error) { v.close(); return nil, err }
	if err := g.stillCheck(who, m); err != nil {
		return fail(err)
	}
	conn := newID(g.now())
	cl, err := g.dial(ctx, m, who, conn)
	if err != nil {
		return fail(err)
	}
	v.mu.Lock()
	v.cl = cl
	v.mu.Unlock()
	if v.ended.Load() { // closed while it connected
		_ = cl.Close()
		return nil, g.endedError(who, m)
	}
	c, err := openSFTP(cl)
	if err != nil {
		return fail(err)
	}
	s := g.newSession(who, m, conn+"-1")
	s.terminate = v.close
	if err := s.start("sftp", short(label, 100)); err != nil {
		return fail(err)
	}
	v.mu.Lock()
	v.s, v.rest = s, c
	v.mu.Unlock()
	if v.ended.Load() { // closed while the session started: finish it
		v.finish()
		return nil, g.endedError(who, m)
	}
	return v, nil
}

// openSFTP opens an SFTP channel on cl.
func openSFTP(cl *ssh.Client) (*sftpClient, error) {
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err) //nolint:errorlint // one wrapped error is enough
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{"sftp"})); err != nil || !ok {
		_ = ch.Close()
		return nil, fmt.Errorf("%w: the machine has no SFTP server", ErrUnreachable)
	}
	c := &sftpClient{ch: ch, r: bufio.NewReaderSize(ch, 64<<10)}
	_, err = c.send(fxpInit, uint32(3))
	if err == nil {
		_, _, err = c.reply()
	}
	if err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("%w: SFTP did not start: %v", ErrUnreachable, err) //nolint:errorlint // one wrapped error is enough
	}
	return c, nil
}

// take gives an operation a channel of the visit to itself until it is done: the one at rest, or a new
// one. Ctx ending closes the channel, which ends whatever waits on the machine.
func (v *fileVisit) take(ctx context.Context) (*fileSession, error) {
	v.mu.Lock()
	if v.ended.Load() || v.s == nil {
		v.mu.Unlock()
		return nil, errVisitOver
	}
	v.busy++
	if v.timer != nil {
		v.timer.Stop()
	}
	c, cl, s := v.rest, v.cl, v.s
	v.rest = nil
	v.mu.Unlock()
	filed := v.g.working()
	if c == nil {
		var err error
		if c, err = openSFTP(cl); err != nil {
			filed()
			v.give(nil)
			return nil, err
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = c.ch.Close() })
	return &fileSession{s: s, c: c, m: v.m, ended: &v.ended, done: func() {
		if !stop() {
			c.broken = true
		}
		v.give(c)
		if v.key.visit == "" {
			v.close()
		}
		filed()
	}}, nil
}

// give takes an operation's channel back: at rest for the next operation while it is sound and none is,
// else closed. The last operation to end starts the wait for the next.
func (v *fileVisit) give(c *sftpClient) {
	v.mu.Lock()
	v.busy--
	if c != nil && !c.broken && v.rest == nil && !v.ended.Load() {
		v.rest, c = c, nil
	}
	if v.busy == 0 && v.timer != nil && !v.ended.Load() {
		v.timer.Reset(fileVisitIdle)
	}
	v.mu.Unlock()
	if c != nil {
		_ = c.ch.Close()
	}
}

// idle ends the visit when nothing was asked of it for fileVisitIdle.
func (v *fileVisit) idle() {
	v.mu.Lock()
	quiet := v.busy == 0
	v.mu.Unlock()
	if quiet {
		v.close()
	}
}

// close ends the visit: its connection, its session and its place among the visits.
func (v *fileVisit) close() {
	v.once.Do(func() {
		v.ended.Store(true)
		v.cancel()
		if v.key.visit != "" {
			v.g.visits.mu.Lock()
			if v.g.visits.by[v.key] == v {
				delete(v.g.visits.by, v.key)
			}
			v.g.visits.mu.Unlock()
		}
		v.mu.Lock()
		cl, timer := v.cl, v.timer
		v.mu.Unlock()
		if timer != nil {
			timer.Stop()
		}
		if cl != nil {
			_ = cl.Close()
		}
		v.finish()
		v.untrack()
	})
}

// finish ends the visit's session, once it has one, and only once.
func (v *fileVisit) finish() {
	v.mu.Lock()
	s := v.s
	v.s = nil
	v.mu.Unlock()
	if s != nil {
		zero := 0
		s.finish(&zero, true)
	}
}

// EndFileVisit ends who's visit of the file manager on machine as the person leaves it, whatever runs it
// was used for: its connection closes and its session ends. A visit that is not open, or not who's, is
// left alone.
func (g *Gate) EndFileVisit(who Actor, machine, visit string) {
	if g == nil || visit == "" {
		return
	}
	g.visits.mu.Lock()
	var ending []*fileVisit
	for k, v := range g.visits.by {
		if k.principal == who.Key && k.cred == who.Cred && k.machine == machine && k.visit == visit {
			ending = append(ending, v)
		}
	}
	g.visits.mu.Unlock()
	for _, v := range ending {
		v.close()
	}
}
