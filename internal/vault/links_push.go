package vault

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// How an item's value reaches the places linked to it (links.go): after each change of the item, by whoever made
// it, and by the sweep for what did not arrive.

const (
	placeTime   = 20 * time.Second // the longest anybody waits for a place (Service.placeTime)
	pendingTime = 10 * time.Minute // a link still being made after this was interrupted
	sweepLinks  = time.Minute
	maxLinkWait = 6 * time.Hour // the longest until a place that did not take a value is asked again
)

// pushContext is ctx for what is done once the change that asked for it is made: it outlives the request, and
// expects nothing of the vault as it was before (Expecting).
func (s *Service) pushContext(ctx context.Context) context.Context {
	return context.WithValue(context.WithoutCancel(ctx), keptKey{}, nil)
}

// lockPlace has one push, link or unlink at a time touch a place, and returns what lets go of it, or an error when
// another holds it for longer than placeTime or ctx ends. It is taken before s.mu, never while holding it.
func (s *Service) lockPlace(ctx context.Context, kind, id string) (unlock func(), err error) {
	m, _ := s.placeLocks.LoadOrStore(kind+"\x00"+id, make(chan struct{}, 1))
	held := m.(chan struct{})
	ctx, cancel := context.WithTimeout(ctx, s.placeTime)
	defer cancel()
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// heldTells are lines for the chat about a place that is locked. They are sent once it is not: the chat may be slow,
// and the next change of the place does not wait for it.
type heldTells struct {
	mu    sync.Mutex
	lines []string
}

type heldTellsKey struct{}

// holdTells has the writes made with the context it returns keep their lines for the chat until send. Within another
// holdTells the outer one sends them.
func (s *Service) holdTells(ctx context.Context) (_ context.Context, send func()) {
	if ctx.Value(heldTellsKey{}) != nil {
		return ctx, func() {}
	}
	h := &heldTells{}
	return context.WithValue(ctx, heldTellsKey{}, h), func() {
		h.mu.Lock()
		lines := h.lines
		h.lines = nil
		h.mu.Unlock()
		s.say(ctx, lines)
	}
}

// tellChat sends lines to the chat, or keeps them for who holds them back.
func (s *Service) tellChat(ctx context.Context, lines []string) {
	h, ok := ctx.Value(heldTellsKey{}).(*heldTells)
	if !ok {
		s.say(ctx, lines)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, lines...)
}

func (s *Service) say(ctx context.Context, lines []string) {
	if len(lines) == 0 {
		return
	}
	_, bot, _ := s.settings()
	if bot == nil {
		return
	}
	for _, t := range lines {
		if err := bot.Send(ctx, s.d.Store.CalledIn(t)); err != nil {
			s.d.Log.WarnContext(ctx, "could not echo the vault action")
		}
	}
}

// peek runs fn on the vault as it is, for Beacon itself, and changes nothing.
func (s *Service) peek(fn func(*state) error) error {
	return s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		return fn(st)
	})
}

// hiddenField refuses an item's secret for a field that a place shows (LinkField.Sealed).
type hiddenField struct{ error }

func (e hiddenField) Unwrap() error { return e.error }

// linkValues are the values of an item's fields by the place's names, and those among them that are secret. What the
// item keeps secret goes only to a field the place never shows.
func (s *Service) linkValues(it *itemRow, fields []LinkField) (map[string]string, []string, error) {
	c, err := s.unseal(it)
	if err != nil {
		return nil, nil, err
	}
	values := map[string]string{}
	var secret []string
	for _, f := range fields {
		v, err := fieldOf(it.Type, &c, f.From, func() (string, error) {
			return "", inputErr("a TOTP code changes every half minute, so it cannot be linked")
		})
		if err == nil && v.secret && !f.Sealed {
			err = hiddenField{inputErr(quoteName(f.To) + " is shown to whoever sees this place, so it takes no field the item keeps secret, as it does " + quoteName(v.name))}
		}
		if err != nil {
			if f.Optional {
				continue
			}
			return nil, nil, err
		}
		if values[f.To] = v.value; v.secret {
			secret = append(secret, v.value)
		}
	}
	if len(values) == 0 {
		return nil, nil, inputErr("the item has none of the fields this takes")
	}
	return values, secret, nil
}

// linkDigest tells one value of a link from another without keeping either: keyed, and of no use for another link.
func (s *Service) linkDigest(link string, values map[string]string) []byte {
	b, _ := json.Marshal(values)
	defer clear(b)
	m := hmac.New(sha256.New, s.linkMAC)
	m.Write([]byte(link + "\x00"))
	m.Write(b)
	return m.Sum(nil)
}

// withoutValue is a place's error for whoever asked: err itself, or one that says no more when it holds a value, as
// the item has it, trimmed, or escaped or encoded in one of the ways programs write one (mask).
func withoutValue(err error, secret []string) error {
	text := err.Error()
	var forms []mask.Secret
	holds := false
	for _, v := range secret {
		tidy := strings.TrimSpace(v)
		holds = holds || tidy != "" && strings.Contains(text, tidy) // also what is too short for a mask
		forms = append(forms, mask.Secret{Value: v}, mask.Secret{Value: tidy})
	}
	if !holds {
		_, holds = mask.New(forms...).Answer([]byte(text), true)
	}
	if holds {
		return inputErr("the item's value was not accepted there")
	}
	return err
}

// maker is who made l, as they are now: with the credential they made it with, still working, and not somebody
// else under their name.
func (st *state) maker(l *linkRow) (who, bool) {
	p, a, ok := st.s.d.Store.TeamMaker(st.tx, l.Maker, l.Cred, l.Created)
	switch {
	case !ok:
		return who{}, false
	case p.Agent == "":
		return st.s.personWho(st.tx, p.User)
	case !p.Has(UseScope):
		return who{}, false
	}
	return who{p: p, user: p.User, agent: &a, owner: st.s.administers(p, st.s.groupsOf(st.tx, p.User))}, true
}

// linkCheck is a link as the vault has it now, before its place is looked at.
type linkCheck struct {
	link   linkRow
	item   itemRow
	gone   bool // the item is no more
	digest []byte
	maker  store.Principal
	reason string // why nothing may be pushed; "" when it may
	pushed bool   // the place was given the value just now
	name   string // what the place is called now
}

func (st *state) checkLink(l *linkRow) linkCheck {
	c := linkCheck{link: *l, name: l.Name}
	it := st.item(l.Item)
	if it == nil || !it.Created.Equal(l.ItemCreated) {
		_, named := st.h.Head.Entries[l.Item]
		c.gone, c.reason = !named || it != nil, LinkItemGone
		return c
	}
	c.item = *it
	values, _, err := st.s.linkValues(it, l.Fields)
	if err != nil {
		if c.reason = LinkNoField; errors.As(err, new(hiddenField)) {
			c.reason = LinkHidden
		}
		return c
	}
	c.digest = st.s.linkDigest(l.ID, values)
	w, ok := st.maker(l)
	c.maker = w.p
	switch {
	case it.Owner != "" || !it.Deleted.IsZero():
		c.reason = LinkItemGone
	case it.Reprompt:
		c.reason = LinkReprompt
	case !ok:
		c.reason = LinkMaker
	case !st.itemAccess(w, it).canSecrets():
		c.reason = LinkMakerItem
	}
	return c
}

// errLinkOver is a link that ended while its value was on the way.
var errLinkOver = errors.New("the link has ended")

// pushAll pushes the links whose items a change saved, one after another, so that whoever made it sees what became of
// each. They wait placeTime for all of them: the rest goes on without them, and what does not arrive the sweep brings.
func (s *Service) pushAll(ctx context.Context, links []string, by doer) {
	if len(links) == 0 {
		return
	}
	s.within(func() {
		for _, id := range links {
			s.pushWithin(ctx, id, by, false)
		}
	})
}

// pushWithin is push, left to itself when the place takes longer than placeTime: the next one does not wait for it.
func (s *Service) pushWithin(ctx context.Context, id string, by doer, sweep bool) {
	if !s.within(func() { s.push(ctx, id, by, sweep) }) {
		s.d.Log.WarnContext(ctx, "a place takes long to store the value of the item it is linked to; the others go on without it", "link", id)
	}
}

// within runs fn and waits placeTime for it at most. It reports whether fn is done, which goes on by itself when not.
func (s *Service) within(fn func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	t := time.NewTimer(s.placeTime)
	defer t.Stop()
	select {
	case <-done:
		return true
	case <-t.C:
		return false
	}
}

// push gives the place of the link id the item's value as it is now, if it does not have it, for by, who changed the
// item. Whoever made the link, the item and the place are looked at afresh first: when any of them is not what it
// was, nothing goes there, the place keeps the value it has, and the link says why. The record is committed before
// the value is unsealed for the place, and what became of it afterwards.
func (s *Service) push(ctx context.Context, id string, by doer, sweep bool) {
	ctx = s.pushContext(ctx)
	var kind, at string
	err := s.peek(func(st *state) error {
		if l := st.links[id]; l != nil && !l.Pending {
			kind, at = l.Kind, l.Place
		}
		return nil
	})
	place := s.placeOf(kind)
	if err != nil || place == nil {
		return
	}
	ctx, tell := s.holdTells(ctx)
	defer tell() // once the lock is let go of
	unlock, err := s.lockPlace(ctx, kind, at)
	if err != nil {
		s.d.Log.WarnContext(ctx, "a place is still taking an earlier value; it is brought up to date later", "kind", kind, "place", at)
		return
	}
	defer unlock()
	if err := s.pushTo(ctx, place, id, by, sweep); err != nil && !errors.Is(err, errLinkOver) {
		s.d.Log.WarnContext(ctx, "could not bring a place's credential up to date with the vault; it is tried again", "kind", kind, "place", at, "err", err)
	}
}

func (s *Service) pushTo(ctx context.Context, place LinkPlace, id string, by doer, sweep bool) error {
	var c linkCheck
	err := s.peek(func(st *state) error {
		l := st.links[id]
		if l == nil || l.Pending {
			return errLinkOver
		}
		c = st.checkLink(l)
		return nil
	})
	if err != nil {
		return err
	}
	if c.gone {
		if err := place.Clear(ctx, c.link.Place, id); err != nil && !errors.Is(err, ErrNoPlace) {
			return err
		}
		return s.over(ctx, id, by, "the item is gone")
	}
	at, err := place.Describe(c.link.Place)
	switch {
	case errors.Is(err, ErrNoPlace):
		return s.over(ctx, id, by, "it is no longer there")
	case err != nil && c.link.Reason == "" && c.link.Revision == c.item.Version: // it has the value
		return err
	case err != nil:
		return s.outcome(ctx, c, by, LinkUnavailable)
	case at.Link != id:
		return s.over(ctx, id, by, "its value or its address was changed there")
	}
	c.name = at.Name
	switch {
	case at.Destination != c.link.Destination || at.Registration != c.link.Registration:
		return s.outcome(ctx, c, by, LinkMoved)
	case c.digest != nil && hmac.Equal(c.digest, c.link.Digest): // it has this value: another part of the item changed
		return s.outcome(ctx, c, by, "")
	case c.reason != "":
		return s.outcome(ctx, c, by, c.reason)
	case c.link.Reason == LinkAddress && c.link.Tried == c.item.Version: // no less of another address since
		return nil
	case sweep && c.link.Reason == LinkRefused && c.link.Tried == c.item.Version && s.d.Now().Before(c.link.Next):
		return nil
	}
	switch refused := place.MayChange(c.maker, c.link.Place); {
	case errors.Is(refused, ErrPlaceUnread):
		return s.outcome(ctx, c, by, LinkUnavailable)
	case refused != nil:
		return s.outcome(ctx, c, by, LinkMakerPlace)
	}
	err = s.write(ctx, nil, func(st *state, _ who) error {
		l := st.links[id]
		if l == nil {
			return errLinkOver
		}
		if c = st.checkLink(l); c.reason != "" {
			return nil
		}
		st.uses = true
		st.record(by.did("vault.item.push", l, l.fieldNames()+" to "+l.at()+", revision "+itoa(int(c.item.Version))+" by "+c.item.UpdatedBy))
		return nil
	})
	if err != nil {
		return err
	}
	c.name = at.Name
	if c.reason != "" {
		return s.outcome(ctx, c, by, c.reason)
	}
	values, secret, err := s.linkValues(&c.item, c.link.Fields)
	if err != nil {
		return err
	}
	c.digest = s.linkDigest(id, values)
	bounded, cancel := context.WithTimeout(ctx, s.placeTime)
	defer cancel()
	err = place.Apply(bounded, c.link.Place, LinkValue{Link: id, Destination: c.link.Destination, Registration: c.link.Registration,
		Fields: values, By: c.item.UpdatedBy})
	switch {
	case err == nil:
		c.pushed = true
		return s.outcome(ctx, c, by, "")
	case errors.Is(err, ErrPlaceMoved):
		return s.outcome(ctx, c, by, LinkMoved)
	case errors.Is(err, ErrOtherAddress): // whoever may change the place says whether its credential may go there
		return s.outcome(ctx, c, by, LinkAddress)
	case errors.Is(err, ErrPlaceTaken):
		return s.over(ctx, id, by, "its value or its address was changed there")
	case errors.Is(err, ErrNoPlace):
		return s.over(ctx, id, by, "it is no longer there")
	}
	s.d.Log.WarnContext(ctx, "a place did not take the value of the item it is linked to", "kind", c.link.Kind, "place", c.link.Place, "err", withoutValue(err, secret))
	return s.outcome(ctx, c, by, LinkRefused)
}

// outcome keeps what became of a push of c: reason "" when the place has the value of c.item. What is as it was is
// neither written nor recorded again.
func (s *Service) outcome(ctx context.Context, c linkCheck, by doer, reason string) error {
	at := c.link.Tried
	if reason == "" {
		at = c.link.Revision
	}
	if !c.pushed && reason != LinkRefused && reason == c.link.Reason && at == c.item.Version && c.name == c.link.Name {
		return nil
	}
	return s.write(ctx, nil, func(st *state, _ who) error {
		l := st.links[c.link.ID]
		if l == nil {
			return errLinkOver
		}
		next := *l
		next.Name = c.name
		if reason == "" {
			next.Revision, next.Digest, next.Reason, next.Tried, next.Tries, next.Next = c.item.Version, c.digest, "", 0, 0, time.Time{}
			if c.pushed {
				next.Pushed = st.now
				st.record(by.did("vault.item.push_result", l, next.at()+": updated"))
			}
			return st.saveLink(&next)
		}
		news := l.Reason != reason || l.Tried != c.item.Version
		if news {
			next.Tries = 0
			st.record(by.did("vault.item.push_result", l, next.at()+": not updated, "+reasonWords(i18n.EN, reason)))
			if it := st.item(l.Item); it != nil {
				st.tell(i18n.T(st.lang, "The new value of vault item %s did not reach %s: %s", it.Name, st.nameOf(&next), reasonWords(st.lang, reason)))
			}
		}
		next.Reason, next.Tried = reason, c.item.Version
		if reason == LinkRefused {
			next.Next = st.now.Add(min(sweepLinks<<min(next.Tries, 10), maxLinkWait))
			next.Tries++
		}
		return st.saveLink(&next)
	})
}

// over ends a link whose place has another value, or is not there any more.
func (s *Service) over(ctx context.Context, id string, by doer, why string) error {
	return s.write(ctx, nil, func(st *state, _ who) error {
		if l := st.links[id]; l != nil {
			st.endLink(l, by, why)
		}
		return nil
	})
}

// LinkEnded tells the vault that what is at a place's id was changed by p: a value was typed, where it is sent was
// changed, or it was removed. A link whose mark is not there any more ends; one whose mark still is stays. It
// answers nothing, since the change is made: what it could not do the sweep does.
func (s *Service) LinkEnded(ctx context.Context, p store.Principal, via, kind, id string) {
	place := (LinkPlace)(nil)
	if s != nil && !store.Rehearsing(ctx) {
		place = s.placeOf(kind)
	}
	if place == nil {
		return
	}
	ctx = s.pushContext(ctx)
	linked := func() (ids []string, err error) {
		err = s.peek(func(st *state) error {
			for _, l := range st.links {
				if l.Kind == kind && l.Place == id && !l.Pending {
					ids = append(ids, l.ID)
				}
			}
			return nil
		})
		return ids, err
	}
	ids, err := linked()
	if err != nil || len(ids) == 0 {
		return
	}
	unlock, err := s.lockPlace(ctx, kind, id)
	if err != nil {
		return
	}
	defer unlock()
	if ids, err = linked(); err != nil {
		return
	}
	at, err := place.Describe(id)
	why := "its value or its address was changed there"
	switch {
	case errors.Is(err, ErrNoPlace):
		why = "it is no longer there"
	case err != nil:
		return
	}
	for _, link := range ids {
		if link == at.Link {
			continue
		}
		if err := s.over(ctx, link, doerOf(p, via), why); err != nil {
			s.d.Log.WarnContext(ctx, "could not end the link of a place that changed; it is tried again", "kind", kind, "place", id, "err", err)
		}
	}
}

// SweepLinks brings every place up to date with the item it is linked to, ends the links of places that have another
// value or are gone, and takes back links whose making was interrupted.
func (s *Service) SweepLinks(ctx context.Context) error {
	if s == nil {
		return nil
	}
	var links, left []linkRow
	err := s.peek(func(st *state) error {
		for _, l := range st.links {
			switch {
			case !l.Pending:
				links = append(links, *l)
			case st.now.Sub(l.Created) >= pendingTime:
				left = append(left, *l)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, l := range left {
		s.takeBack(ctx, l)
	}
	for _, l := range links {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.pushWithin(ctx, l.ID, beaconItself, true)
	}
	return nil
}

// takeBack forgets a link nobody was told was made. Its place may have the value, which stays there as a typed one.
func (s *Service) takeBack(ctx context.Context, l linkRow) {
	if place := s.placeOf(l.Kind); l.Place != "" && place != nil {
		unlock, err := s.lockPlace(ctx, l.Kind, l.Place)
		if err != nil {
			return
		}
		defer unlock()
		pending := false
		if err := s.peek(func(st *state) error { now := st.links[l.ID]; pending = now != nil && now.Pending; return nil }); err != nil || !pending {
			return // it was made after all
		}
		if err := place.Clear(s.pushContext(ctx), l.Place, l.ID); err != nil && !errors.Is(err, ErrNoPlace) {
			s.d.Log.WarnContext(ctx, "a place kept the mark of a link that was not made", "kind", l.Kind, "place", l.Place, "err", err)
		}
	}
	s.unmake(ctx, l.ID, beaconItself)
}

// RunLinks sweeps the links every minute until ctx ends.
func (s *Service) RunLinks(ctx context.Context) {
	t := time.NewTicker(sweepLinks)
	defer t.Stop()
	for {
		if err := s.SweepLinks(ctx); err != nil && ctx.Err() == nil {
			s.d.Log.WarnContext(ctx, "could not look at the vault's links", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
