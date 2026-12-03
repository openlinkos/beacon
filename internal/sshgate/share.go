package sshgate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Sharing a live session, as JumpServer shares one. Whoever may end a session with a terminal, if a
// person (its own person, or a person with machines:write who may see it), shares it with another person
// or makes a link that any person signed in to the console may use, to watch it or to watch and type in
// it, for 10 minutes to 24 hours and never beyond the session. People join from the console; an agent or
// a token never joins. A share widens nobody's access: joining takes seeing the session in detail as the
// joiner, as watching it does; typing takes the access rules' shell action on the machine as the
// session's account, checked as they join and again whenever access changes (Recheck closes them), and
// their lines go through the command rules, theirs and the session's. Without a shell of their own they
// watch, and are told why.
//
// What a participant types reaches the machine as the session's own input does, one typist at a time
// (typeIn): dropped while the session is locked, screened, recorded. The recording marks whose input
// follows whenever the typist changes ("beacon: input from NAME"), the transcript and the command records
// name who entered a command that was not the session's own user, and the session's record lists who
// joined. Everyone in the session sees a line when someone joins or leaves: its user in their terminal,
// participants and watchers in theirs (an n event), and the recording has it as a marker. The audit log
// has shares made (ssh_share) and ended (ssh_share_end), people joining (ssh_share_join), leaving
// (ssh_share_leave) and removed (ssh_share_remove); the chat hears of all but leaving after a share ended
// or expired. Shares live with the session, in memory: they end with it.

// The modes of a share: watching only, or watching and typing.
const (
	ShareWatch = "watch"
	ShareType  = "type"
)

const (
	maxSharesPerSession = 20
	maxJoinedRecorded   = 200 // a session's record of who joined keeps at most this many joins
)

// Errors of shares.
var (
	ErrShareForbidden = errors.New("sharing a session, and seeing or ending its shares, takes a person who may end it: its own person, or a person with machines:write who may see it")
	ErrNotShareable   = errors.New("only a live session with a terminal (a shell, or a command run with one) can be shared")
	ErrNoShare        = errors.New("no such share of this session for you: it ended, expired, or was made for someone else")
	ErrJoinForbidden  = errors.New("joining a shared session takes a person signed in to the console who may see the session themselves: a share does not widen anyone's access")
	ErrNoParticipant  = errors.New("no such person is in the session")
)

// ShareInput is a share to make: with a person (Person, an account's name), or a link (Link) any person
// signed in may use; Mode watch or type; for Minutes, 10 to 1440.
type ShareInput struct {
	Person  string `json:"person,omitempty"`
	Link    bool   `json:"link,omitempty"`
	Mode    string `json:"mode"`
	Minutes int    `json:"minutes"`
}

// SessionShare is a share of a live session: whose session on which machine and account, with whom (a
// person, or a link), to do what, made by whom and until when. Capped, for a person, says why they would
// only watch though the share lets them type, as their access stands: access.denied (no shell as that
// account) or machine.forbidden (not the machine at all). Code is a link's secret, given only when it is
// made: Beacon keeps its SHA-256 alone.
type SessionShare struct {
	ID      string    `json:"id"`
	Session string    `json:"session"`
	Machine string    `json:"machine"`
	Account string    `json:"account,omitempty"`
	Owner   string    `json:"owner"`
	Person  string    `json:"person,omitempty"`
	Link    bool      `json:"link,omitempty"`
	Mode    string    `json:"mode"`
	By      string    `json:"by"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Capped  string    `json:"capped,omitempty"`
	Code    string    `json:"code,omitempty"`
}

// Participant is someone in a shared session now: who, through which share, what they may do (Mode:
// type, or watch), since when, and, when the share lets them type but their access does not, why
// (Capped, as in SessionShare).
type Participant struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Share  string    `json:"share"`
	Mode   string    `json:"mode"`
	Joined time.Time `json:"joined"`
	Capped string    `json:"capped,omitempty"`
}

// SessionShares is what a live session is shared with: its shares and who is in it through them now.
type SessionShares struct {
	Shares       []SessionShare `json:"shares"`
	Participants []Participant  `json:"participants"`
}

// Joined is what a participant gets first: the session as a watcher gets it, their own place in it, and
// what the console's terminal lets them do (copy, paste, as the access rules say for them) and the name
// for its watermark (none: no watermark).
type Joined struct {
	LiveHeader
	You       Participant `json:"you"`
	Copy      bool        `json:"copy"`
	Paste     bool        `json:"paste"`
	Watermark string      `json:"watermark,omitempty"`
}

// share is a share as Beacon keeps it: a link's code as its SHA-256 only, and the timer that ends it.
type share struct {
	SessionShare
	hash  [sha256.Size]byte
	timer *time.Timer
}

// participant is someone's place in a shared session: what they follow, how to end it, and their entry in
// the session's record (-1: none, the record being full).
type participant struct {
	Participant
	who    Actor
	events chan LiveEvent
	cancel context.CancelFunc
	index  int
}

// Why someone leaves a shared session.
const (
	partLeft    = "left"    // they closed it
	partRemoved = "removed" // someone removed them
	partEnded   = "ended"   // someone ended their share
	partExpired = "expired" // their share expired
	partAccess  = "access"  // their access to the machine ended
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// modeWords is a mode as the lines in the session say it.
func modeWords(mode string) string {
	if mode == ShareType {
		return "watch and type"
	}
	return "watch"
}

// capCode is why someone's own access gives them no shell on a machine, as a stable code.
func capCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDenied):
		return "access.denied"
	case errors.Is(err, ErrPaused):
		return "ssh.paused"
	}
	return "machine.forbidden"
}

// sessionMachine is the machine a session is on, with User the account it signed in as.
func (g *Gate) sessionMachine(rec store.SessionRecord) store.Machine {
	m, _ := g.d.Store.Machine(rec.Machine)
	m.Name, m.User = rec.Machine, rec.Account
	return m
}

// mayShare reports whether who may share ls, see its shares and end them: a person who may end it.
func (g *Gate) mayShare(who Actor, ls *liveSession) bool {
	p, ok := g.principal(who)
	return ok && p.Person() && g.mayStop(who, ls, ls.rec.Principal)
}

// shareable finds the live session id that who may share, or says why not.
func (g *Gate) shareable(who Actor, id string) (*liveSession, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	ls, err := g.liveFor(id)
	if err != nil {
		return nil, err
	}
	if !g.mayShare(who, ls) {
		return nil, ErrShareForbidden
	}
	return ls, nil
}

// Share shares the live session id with a person or as a link, for who, a person who may end it. For a
// link, the answer has its code, once.
func (g *Gate) Share(ctx context.Context, who Actor, id string, in ShareInput) (SessionShare, error) {
	in.Person = strings.TrimSpace(in.Person)
	switch {
	case in.Mode != ShareWatch && in.Mode != ShareType:
		return SessionShare{}, fmt.Errorf("%w: mode is watch or type", ErrBadInput)
	case in.Link == (in.Person != ""):
		return SessionShare{}, fmt.Errorf("%w: share with a person (person) or make a link (link), one of the two", ErrBadInput)
	case in.Minutes < 10 || in.Minutes > 24*60:
		return SessionShare{}, fmt.Errorf("%w: minutes is 10 to 1440 (24 hours)", ErrBadInput)
	}
	ls, err := g.shareable(who, id)
	if err != nil {
		return SessionShare{}, err
	}
	s := ls.session
	s.mu.Lock()
	ending, rec := s.finished || s.stopped != "", s.rec
	s.mu.Unlock()
	switch {
	case ending:
		return SessionShare{}, fmt.Errorf("%w: %s is ending", ErrNotLive, id)
	case !lockable(rec):
		return SessionShare{}, ErrNotShareable
	}
	now := g.now().UTC()
	sh := &share{SessionShare: SessionShare{ID: randomHex(6), Session: id, Machine: rec.Machine, Account: rec.Account, Owner: rec.Agent,
		Person: in.Person, Link: in.Link, Mode: in.Mode, By: who.Name, Created: now, Expires: now.Add(time.Duration(in.Minutes) * time.Minute)}}
	var code string
	if in.Link {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		code = base64.RawURLEncoding.EncodeToString(b)
		sh.hash = sha256.Sum256([]byte(code))
	} else {
		a, found := g.d.Store.Account(in.Person)
		p, live := g.d.Store.AccountPrincipal(in.Person)
		switch {
		case !found || !live || a.Disabled:
			return SessionShare{}, fmt.Errorf("%w: no account called %q may sign in", ErrBadInput, in.Person)
		case p.Key() == rec.Principal:
			return SessionShare{}, fmt.Errorf("%w: the session is %s's own", ErrBadInput, in.Person)
		}
		if access := g.d.Store.SessionAccess(p); !access.Details() || !access.Visible(rec) {
			return SessionShare{}, fmt.Errorf("%w: %s may not see sessions on %s", ErrJoinForbidden, in.Person, rec.Machine)
		}
		if in.Mode == ShareType {
			sh.Capped = capCode(g.stillCheck(Actor{Name: p.Name(), Via: "console", Key: p.Key()}, g.sessionMachine(rec), store.ActionShell))
		}
	}
	ls.sharing.Lock()
	if len(ls.shares) >= maxSharesPerSession {
		ls.sharing.Unlock()
		return SessionShare{}, fmt.Errorf("%w: a session has at most %d shares; end one first", ErrBadInput, maxSharesPerSession)
	}
	ls.shares[sh.ID] = sh
	sh.timer = time.AfterFunc(sh.Expires.Sub(now), func() { g.expireShares(g.now()) })
	ls.sharing.Unlock()

	with, withChat := in.Person, in.Person
	if in.Link {
		with, withChat = "a link", i18n.T(g.lang(), "anyone signed in with the link")
	}
	until := sh.Expires.Format("2006-01-02 15:04 MST")
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_share", Target: rec.Machine,
		Detail: fmt.Sprintf("%s (%s): share %s with %s, to %s, until %s", id, rec.Agent, sh.ID, with, modeWords(in.Mode), until)})
	g.post(ctx, i18n.T(g.lang(), "%s shared %s's session on %s with %s (%s) until %s", who.Name, rec.Agent, rec.Machine, withChat,
		g.modeText(in.Mode), until))
	if notify := s.notify; notify != nil && who.Key != rec.Principal {
		notify(fmt.Sprintf("beacon: %s shared this session with %s, to %s, until %s.", who.Name, with, modeWords(in.Mode), until))
	}
	out := sh.SessionShare
	out.Code = code
	return out, nil
}

// modeText is a mode as the chat says it.
func (g *Gate) modeText(mode string) string {
	if mode == ShareType {
		return i18n.T(g.lang(), "watch and type")
	}
	return i18n.T(g.lang(), "watch only")
}

// Shares lists what the live session id is shared with and who is in it, for who, a person who may end
// it. Links' codes are not kept, so not given.
func (g *Gate) Shares(who Actor, id string) (SessionShares, error) {
	ls, err := g.shareable(who, id)
	if err != nil {
		return SessionShares{}, err
	}
	ls.sharing.Lock()
	defer ls.sharing.Unlock()
	out := SessionShares{Shares: make([]SessionShare, 0, len(ls.shares)), Participants: ls.participantsLocked()}
	for _, sh := range ls.shares {
		out.Shares = append(out.Shares, sh.SessionShare)
	}
	slices.SortFunc(out.Shares, func(a, b SessionShare) int { return a.Created.Compare(b.Created) })
	return out, nil
}

// EndShare ends a share of the live session id, for who, a person who may end the session: whoever
// joined through it leaves.
func (g *Gate) EndShare(ctx context.Context, who Actor, id, shareID string) error {
	ls, err := g.shareable(who, id)
	if err != nil {
		return err
	}
	ls.sharing.Lock()
	sh := ls.shares[shareID]
	if sh == nil {
		ls.sharing.Unlock()
		return fmt.Errorf("%w: %s", ErrNoShare, shareID)
	}
	delete(ls.shares, shareID)
	sh.timer.Stop()
	leaving := ls.through(shareID)
	ls.sharing.Unlock()
	for _, p := range leaving {
		g.part(ctx, ls, p, who, partEnded)
	}
	with, withChat := sh.Person, sh.Person
	if sh.Link {
		with, withChat = "a link", i18n.T(g.lang(), "anyone signed in with the link")
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_share_end", Target: sh.Machine,
		Detail: fmt.Sprintf("%s (%s): share %s with %s", id, sh.Owner, sh.ID, with)})
	g.post(ctx, i18n.T(g.lang(), "%s ended the share of %s's session on %s with %s", who.Name, sh.Owner, sh.Machine, withChat))
	return nil
}

// RemoveParticipant removes the person called name from the live session id, for who, a person who may
// end it: each place they have in it closes, and none of its shares lets them in again.
func (g *Gate) RemoveParticipant(ctx context.Context, who Actor, id, name string) error {
	ls, err := g.shareable(who, id)
	if err != nil {
		return err
	}
	ls.sharing.Lock()
	var leaving []*participant
	for _, p := range ls.people {
		if p.Name == name {
			leaving = append(leaving, p)
			ls.barred[p.who.Key] = true
		}
	}
	ls.sharing.Unlock()
	if len(leaving) == 0 {
		return fmt.Errorf("%w: %s", ErrNoParticipant, name)
	}
	for _, p := range leaving {
		g.part(ctx, ls, p, who, partRemoved)
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_share_remove", Target: ls.rec.Machine,
		Detail: fmt.Sprintf("%s (%s): removed %s", id, ls.rec.Agent, name)})
	g.post(ctx, i18n.T(g.lang(), "%s removed %s from %s's session on %s", who.Name, name, ls.rec.Agent, ls.rec.Machine))
	return nil
}

// SharedWith lists the shares made to who, a person, of live sessions they may see, as their access
// stands: each with Capped when they would only watch though the share lets them type.
func (g *Gate) SharedWith(who Actor) []SessionShare {
	if g == nil {
		return nil
	}
	p, ok := g.principal(who)
	if !ok || !p.Person() {
		return nil
	}
	access := g.d.Store.SessionAccess(p)
	g.live.mu.Lock()
	all := make([]*liveSession, 0, len(g.live.by))
	for _, ls := range g.live.by {
		all = append(all, ls)
	}
	g.live.mu.Unlock()
	now := g.now()
	out := []SessionShare{}
	for _, ls := range all {
		if !access.Details() || !access.Visible(ls.rec) {
			continue
		}
		ls.sharing.Lock()
		var mine []SessionShare
		if !ls.barred[p.Key()] {
			for _, sh := range ls.shares {
				if !sh.Link && sh.Person == p.User && now.Before(sh.Expires) {
					mine = append(mine, sh.SessionShare)
				}
			}
		}
		ls.sharing.Unlock()
		for _, sh := range mine {
			if sh.Mode == ShareType {
				sh.Capped = capCode(g.stillCheck(who, g.sessionMachine(ls.rec), store.ActionShell))
			}
			out = append(out, sh)
		}
	}
	slices.SortFunc(out, func(a, b SessionShare) int { return b.Created.Compare(a.Created) })
	return out
}

// Join puts who, a person signed in to the console, in the live session id through its share shareID
// (with the link's code for a link) until ctx ends, they are removed, the share ends or expires, their
// access to the machine ends, or the session does. They get what a watcher gets, from the current
// screen; with a share to type and a shell of their own on the machine as the session's account, what
// they send on typed reaches it as the session's own input does; else it is dropped. The channel closes
// when their place ends; the last event before it says why, when Beacon ended it.
func (g *Gate) Join(ctx context.Context, who Actor, id, shareID, code string, typed <-chan ShellEvent) (Joined, <-chan LiveEvent, error) {
	if g == nil {
		return Joined{}, nil, ErrDisabled
	}
	p, ok := g.principal(who)
	if !ok || !p.Person() {
		return Joined{}, nil, ErrJoinForbidden
	}
	ls := g.live.get(id)
	if ls == nil {
		if _, err := g.sessionRecordFor(p, id); err != nil {
			return Joined{}, nil, err
		}
		return Joined{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	now := g.now()
	ls.sharing.Lock()
	sh := ls.shares[shareID]
	switch {
	case sh == nil || !now.Before(sh.Expires):
		sh = nil
	case sh.Link:
		sum := sha256.Sum256([]byte(code))
		if subtle.ConstantTimeCompare(sum[:], sh.hash[:]) != 1 {
			sh = nil
		}
	case sh.Person != p.User:
		sh = nil
	}
	barred := ls.barred[p.Key()]
	var mode, shareMode string
	if sh != nil {
		shareMode = sh.Mode
	}
	ls.sharing.Unlock()
	access := g.d.Store.SessionAccess(p)
	switch {
	case sh == nil:
		return Joined{}, nil, fmt.Errorf("%w: %s", ErrNoShare, shareID)
	case p.Key() == ls.rec.Principal:
		return Joined{}, nil, fmt.Errorf("%w: the session is your own", ErrBadInput)
	case !access.Details() || !access.Visible(ls.rec):
		return Joined{}, nil, fmt.Errorf("%w: you may not see sessions on %s", ErrJoinForbidden, ls.rec.Machine)
	case barred:
		return Joined{}, nil, fmt.Errorf("%w: you were removed from this session", ErrJoinForbidden)
	}
	m := g.sessionMachine(ls.rec)
	mode = shareMode
	var capped string
	if mode == ShareType {
		if capped = capCode(g.stillCheck(who, m, store.ActionShell)); capped != "" {
			mode = ShareWatch
		}
	}

	pctx, cancel := context.WithCancel(ctx)
	h, events, ok := ls.follow(pctx)
	if !ok {
		cancel()
		return Joined{}, nil, fmt.Errorf("%w: %s", ErrNotLive, id)
	}
	pt := &participant{Participant: Participant{ID: randomHex(4), Name: p.Name(), Share: shareID, Mode: mode, Joined: g.now().UTC(), Capped: capped},
		who: who, events: events, cancel: cancel, index: -1}
	s := ls.session
	ls.sharing.Lock()
	if ls.shares[shareID] == nil { // ended meanwhile
		ls.sharing.Unlock()
		ls.unfollow(events, LiveEvent{})
		cancel()
		return Joined{}, nil, fmt.Errorf("%w: %s", ErrNoShare, shareID)
	}
	s.mu.Lock() // on the record before anyone can see them in it, and so make them leave it
	if len(s.joined) < maxJoinedRecorded {
		s.joined = append(s.joined, store.SessionParticipant{Name: pt.Name, Principal: p.Key(), Share: shareID, Mode: mode, Joined: pt.Joined})
		pt.index = len(s.joined) - 1
	}
	cast := s.cast
	s.mu.Unlock()
	ls.people[pt.ID] = pt
	people := ls.participantsLocked()
	ls.sharing.Unlock()

	after := context.WithoutCancel(ctx) // for what is said as they leave, once their place has ended
	untrack := func() {}
	if mode == ShareType { // Recheck closes it when their access to the machine ends
		untrack = g.trackPart(func() { g.part(after, ls, pt, Actor{}, partAccess) }, who, &m, store.ActionShell)
	}
	line := "beacon: " + pt.Name + " joined the session to " + modeWords(mode)
	if !cast.event("m", line) {
		s.halt()
	}
	g.tellSession(ls, line, people)
	detail := fmt.Sprintf("%s (%s): through share %s, to %s", id, ls.rec.Agent, shareID, modeWords(mode))
	if capped != "" {
		detail += " (the share allows typing; their access does not: " + capped + ")"
	}
	_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "ssh_share_join", Target: ls.rec.Machine, Detail: detail})
	g.post(ctx, i18n.T(g.lang(), "%s joined %s's session on %s (%s)", pt.Name, ls.rec.Agent, ls.rec.Machine, g.modeText(mode)))

	tell := func(msg string) { ls.tellOne(events, msg) }
	go func() {
		defer untrack()
		typing := mode == ShareType
		for {
			select {
			case <-pctx.Done():
				g.part(after, ls, pt, Actor{}, partLeft)
				return
			case ev, open := <-typed:
				switch {
				case !open:
					g.part(after, ls, pt, Actor{}, partLeft)
					return
				case !typing || ev.Resize || len(ev.Input) == 0: // a watcher's keys, and their size, go nowhere
				case ev.Paste && !g.mayClipboard(who, m, store.ActionPaste): // read afresh: a rule may have changed
					tell("beacon: the access rules do not allow pasting into this terminal")
				default:
					typing = s.typeIn(&typist{who: who, tell: tell}, ev.Input)
				}
			}
		}
	}()

	h.Participants = people
	out := Joined{LiveHeader: h, You: pt.Participant, Copy: g.mayClipboard(who, m, store.ActionCopy),
		Paste: mode == ShareType && g.mayClipboard(who, m, store.ActionPaste)}
	if g.watermark(m) {
		out.Watermark = pt.Name
	}
	return out, events, nil
}

// tellSession tells everyone in ls a line, and who is in it now: its user in their terminal and their
// frontend, participants and watchers in theirs.
func (g *Gate) tellSession(ls *liveSession, line string, people []Participant) {
	s := ls.session
	if n := s.notify; n != nil {
		n(line + ".")
	}
	if n := s.peopleNote; n != nil {
		n(people)
	}
	ls.announce(LiveEvent{Type: "n", Data: line})
	ls.announce(LiveEvent{Type: "p", Participants: people})
}

// part ends p's place in ls, once, for why: what they follow ends, with a last line that says why when
// Beacon ended it; the session's record has when they left; everyone in the session sees a line; the
// audit log has it and the chat hears of someone leaving of their own accord. by is who removed them or
// ended their share. Nothing more is said once the session has ended: its end says it all.
func (g *Gate) part(ctx context.Context, ls *liveSession, p *participant, by Actor, why string) {
	ls.sharing.Lock()
	if ls.people[p.ID] != p {
		ls.sharing.Unlock()
		return
	}
	delete(ls.people, p.ID)
	people := ls.participantsLocked()
	ls.sharing.Unlock()

	var line, last string
	switch why {
	case partRemoved:
		line, last = "beacon: "+by.Name+" removed "+p.Name+" from the session", "beacon: "+by.Name+" removed you from the session"
	case partEnded:
		line, last = "beacon: "+p.Name+" left the session: "+by.Name+" ended the share", "beacon: "+by.Name+" ended the share you joined through"
	case partExpired:
		line, last = "beacon: "+p.Name+" left the session: the share expired", "beacon: the share you joined through expired"
	case partAccess:
		line, last = "beacon: "+p.Name+" left the session: their access to the machine ended", "beacon: your access to this machine ended"
	default:
		line = "beacon: " + p.Name + " left the session"
	}
	end := LiveEvent{}
	if last != "" {
		end = LiveEvent{Type: "n", Data: last}
	}
	ls.unfollow(p.events, end)
	p.cancel()

	s := ls.session
	s.mu.Lock()
	finished, cast := s.finished, s.cast
	if !finished && p.index >= 0 && p.index < len(s.joined) {
		s.joined[p.index].Left = g.now().UTC()
	}
	s.mu.Unlock()
	if finished {
		return
	}
	if !cast.event("m", line) {
		s.halt()
	}
	g.tellSession(ls, line, people)
	if why == partRemoved { // RemoveParticipant has it on record, once for all their places
		return
	}
	how := map[string]string{partLeft: "left", partEnded: "left: the share ended", partExpired: "left: the share expired",
		partAccess: "left: their access to the machine ended"}[why]
	_ = g.d.Store.Audit(store.AuditEntry{Actor: p.who.Name, Via: p.who.Via, Action: "ssh_share_leave", Target: ls.rec.Machine,
		Detail: fmt.Sprintf("%s (%s): %s", ls.rec.ID, ls.rec.Agent, how)})
	if why == partLeft || why == partAccess {
		g.post(ctx, i18n.T(g.lang(), "%s left %s's session on %s", p.Name, ls.rec.Agent, ls.rec.Machine))
	}
}

// expireShares ends the shares that expired by now, in every live session: whoever joined through them
// leaves.
func (g *Gate) expireShares(now time.Time) {
	g.live.mu.Lock()
	all := make([]*liveSession, 0, len(g.live.by))
	for _, ls := range g.live.by {
		all = append(all, ls)
	}
	g.live.mu.Unlock()
	for _, ls := range all {
		ls.sharing.Lock()
		var gone []*share
		var leaving []*participant
		for id, sh := range ls.shares {
			if !now.Before(sh.Expires) {
				delete(ls.shares, id)
				sh.timer.Stop()
				gone = append(gone, sh)
				leaving = append(leaving, ls.through(id)...)
			}
		}
		ls.sharing.Unlock()
		for _, p := range leaving {
			g.part(context.Background(), ls, p, Actor{}, partExpired)
		}
		for _, sh := range gone {
			with := sh.Person
			if sh.Link {
				with = "a link"
			}
			_ = g.d.Store.Audit(store.AuditEntry{Actor: "beacon", Via: "beacon", Action: "ssh_share_end", Target: sh.Machine,
				Detail: fmt.Sprintf("%s (%s): share %s with %s expired", sh.Session, sh.Owner, sh.ID, with)})
		}
	}
}

// unshare ends ls's shares as the session ends: those in it leave with its watchers, hearing its end, and
// nothing more is said (the session's end says it).
func (ls *liveSession) unshare() {
	ls.sharing.Lock()
	defer ls.sharing.Unlock()
	for id, sh := range ls.shares {
		sh.timer.Stop()
		delete(ls.shares, id)
	}
	ls.people = map[string]*participant{}
}

// through lists who is in ls through the share id. ls.sharing is held.
func (ls *liveSession) through(id string) []*participant {
	var out []*participant
	for _, p := range ls.people {
		if p.Share == id {
			out = append(out, p)
		}
	}
	return out
}

// participants lists who is in ls through a share now, in the order they joined.
func (ls *liveSession) participants() []Participant {
	ls.sharing.Lock()
	defer ls.sharing.Unlock()
	return ls.participantsLocked()
}

func (ls *liveSession) participantsLocked() []Participant {
	out := make([]Participant, 0, len(ls.people))
	for _, p := range ls.people {
		out = append(out, p.Participant)
	}
	slices.SortFunc(out, func(a, b Participant) int {
		if c := a.Joined.Compare(b.Joined); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// tellOne gives one follower of ls a line, if it still follows and has room for it.
func (ls *liveSession) tellOne(c chan LiveEvent, msg string) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if _, ok := ls.subs[c]; ok {
		select {
		case c <- LiveEvent{Type: "n", Data: msg}:
		default:
		}
	}
}

// joinedSoFar is who joined the live session id so far, for its record while it runs.
func (g *Gate) joinedSoFar(id string) []store.SessionParticipant {
	ls := g.live.get(id)
	if ls == nil {
		return nil
	}
	s := ls.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.joined)
}
