package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// An alert's Feishu cards. With an alert chat (feishu.chat_id) there is one, the chat's, kept in the group's own
// fields (MessageID, CardAt, CardHash, CardSessionHash). Without one, each recipient has a card in their own chat
// with the app (store.Card): what one of them does shows on all, each is buzzed about their own, and one who
// cannot be reached holds up nobody.

const (
	cardsAtOnce = 5 // calls for one alert's cards under way together
	// cardWithin is how long one of several has: less than a critical alert's phone waits for its card (phoneAfter),
	// which then rings only when nobody has it.
	cardWithin = 8 * time.Second
	// cardRetryMax is the longest wait before a recipient who could not be reached is tried again for an alert that
	// others have, so that one who left does not use up the month's API calls.
	cardRetryMax = time.Hour
)

// cardPlace is where cards go: the alert chat, or without one the own chat of the recipient to.
type cardPlace struct {
	to, name string
	receiver string // whom Feishu is given: the chat's id, or the recipient's open_id
}

func (b *Bridge) cardPlaces() []cardPlace {
	f := b.d.Config.Feishu
	if f.ChatID != "" {
		return []cardPlace{{receiver: f.ChatID}}
	}
	var out []cardPlace
	for _, p := range f.OnCall {
		if p.OpenID != "" { // a recipient only in Telegram or Slack
			out = append(out, cardPlace{to: p.OpenID, name: p.Name, receiver: p.OpenID})
		}
	}
	return out
}

// tag tells a recipient's rows and messages from another's; "" for the alert chat's.
func tag(to string) string {
	if to == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(to))
	return "-" + hex.EncodeToString(sum[:4])
}

// cardsOf are the cards that people have of g.
func cardsOf(g *store.Group) []store.Card {
	var out []store.Card
	if g.MessageID != "" {
		out = append(out, store.Card{MessageID: g.MessageID, RouteID: chatRoute(g), At: g.CardAt, Hash: g.CardHash, SessionHash: g.CardSessionHash, Buzzed: g.Buzzed})
	}
	for _, c := range g.Cards {
		if c.MessageID != "" {
			out = append(out, c)
		}
	}
	return out
}

// ownCard is the card of g for a recipient, for changing; nil when there is none, reached or not.
func ownCard(g *store.Group, to string) *store.Card {
	if i := slices.IndexFunc(g.Cards, func(c store.Card) bool { return c.To == to }); i >= 0 {
		return &g.Cards[i]
	}
	return nil
}

// drawn notes that the card message of to shows g as hash and session say.
func (b *Bridge) drawn(g *store.Group, to, message, hash, session string) bool {
	if to == "" {
		if g.MessageID != message {
			return false
		}
		g.CardAt, g.CardHash, g.CardSessionHash = b.now(), hash, session
		return true
	}
	c := ownCard(g, to)
	if c == nil || c.MessageID != message {
		return false
	}
	c.At, c.Hash, c.SessionHash = b.now(), hash, session
	return true
}

// mayHave reports whether a card of to is still for whoever has it: a recipient taken off the list learns no more.
func (b *Bridge) mayHave(to string) bool {
	_, ok := b.d.Config.OnCallByID[to]
	return to == "" || ok
}

// patchable are the cards of g that an update may change: not one whose recovery is still to be shown, which
// carries what is new.
func (b *Bridge) patchable(g *store.Group) []store.Card {
	return slices.DeleteFunc(cardsOf(g), func(c store.Card) bool {
		return !b.mayHave(c.To) || !g.Firing() && slices.ContainsFunc(g.ChatRecoveries, func(n store.ChatRecovery) bool {
			return n.MessageID == c.MessageID && currentChatRecovery(g, n)
		})
	})
}

// behind are the recipients' cards that do not show g as hash and session say. The alert chat's one is always
// drawn when an update is asked for.
func (b *Bridge) behind(g *store.Group, hash, session string) []store.Card {
	return slices.DeleteFunc(b.patchable(g), func(c store.Card) bool { return c.To != "" && c.Hash == hash && c.SessionHash == session })
}

// cardsDue are the places where the card of what people are told now is still to go. Whoever became a recipient
// after it went out is told of the next.
func (b *Bridge) cardsDue(g *store.Group, now time.Time) []cardPlace {
	told := chatTold(g) && g.Channel == "app"
	return slices.DeleteFunc(b.cardPlaces(), func(p cardPlace) bool {
		if p.to == "" {
			return false // the alert chat is asked again only until it has it (chatRetryDue)
		}
		c := ownCard(g, p.to)
		if c == nil {
			return told
		}
		return told && c.Told.Equal(g.NotifiedAt) || now.Before(c.RetryAt)
	})
}

// toBuzz are the cards whose readers are still to be buzzed about g.
func (b *Bridge) toBuzz(g *store.Group, now time.Time) []store.Card {
	return slices.DeleteFunc(cardsOf(g), func(c store.Card) bool { return !c.Buzzed.IsZero() || !b.mayHave(c.To) || now.Before(c.RetryAt) })
}

// failedCard counts a failure on c, and puts the next try off: twice as long each time, up to longest.
func (b *Bridge) failedCard(c *store.Card, longest time.Duration) {
	c.Failed++
	c.RetryAt = b.now().Add(retryAfter(c.Failed, longest))
}

func retryAfter(failed int, longest time.Duration) time.Duration {
	return min(longest, notificationRetry<<min(max(failed-1, 0), 10))
}

// Each makes n calls, a few at a time, and answers what came of each.
func Each(ctx context.Context, n int, call func(ctx context.Context, i int) error) []error {
	errs := make([]error, n)
	if n == 1 {
		errs[0] = call(ctx, 0)
		return errs
	}
	var wg sync.WaitGroup
	free := make(chan struct{}, cardsAtOnce)
	for i := range n {
		free <- struct{}{}
		wg.Go(func() {
			defer func() { <-free }()
			ctx, cancel := context.WithTimeout(ctx, cardWithin)
			defer cancel()
			errs[i] = call(ctx, i)
		})
	}
	wg.Wait()
	return errs
}

// allFailed is the first error when every call failed, and nil once one went through.
func allFailed(errs []error) error {
	if len(errs) == 0 || slices.Contains(errs, nil) {
		return nil
	}
	return errs[0]
}

// tried is what came of telling one recipient; of the alert chat with no to. next is when a failure is tried
// again, a minute later when it is zero.
type tried struct {
	to, name string
	err      error
	next     time.Time
}

func outcomes(g *store.Group, places []cardPlace, errs []error) []tried {
	out := make([]tried, len(places))
	for i, p := range places {
		out[i] = tried{to: p.to, name: p.name, err: errs[i]}
		if c := ownCard(g, p.to); c != nil && errs[i] != nil {
			out[i].next = c.RetryAt
		}
	}
	return out
}

// countEach counts what came of each call, and logs those that failed.
func (b *Bridge) countEach(g *store.Group, channel, failed string, each []tried) {
	for _, t := range each {
		if t.err == nil {
			b.count(channel, "ok")
			continue
		}
		b.count(channel, "error")
		log := b.d.Log.With("group", g.ID, "err", t.err)
		if t.name != "" {
			log = log.With("recipient", t.name)
		}
		if channel == "feishu" {
			log.Error(failed)
		} else {
			log.Warn(failed)
		}
	}
}

func (b *Bridge) makeCard(ctx context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api := b.d.Feishu
	if api == nil || !d.tells(g) {
		return nil, nil
	}
	places := b.cardsDue(g, b.now())
	if len(places) == 0 {
		return nil, nil
	}
	key := g.Episode
	if key == "" {
		key = g.StartsAt.UTC().Format("20060102T150405")
	}
	if g.Telling != "" { // Feishu drops a second message with the key of the first
		key += fmt.Sprintf("-%d", g.NotifiedAt.Unix())
	}
	sessions, hash, firing := b.sessionSummary(g), cardHash(g), g.Firing()
	card, route := b.cardWithSessions(ctx, g, sessions), b.deliveryRoutes["app"]
	ids, errs := make([]string, len(places)), []error(nil)
	call := func(ctx context.Context) error {
		errs = Each(ctx, len(places), func(ctx context.Context, i int) (err error) {
			ids[i], err = api.SendCard(ctx, places[i].receiver, card, d.group+"-"+key+tag(places[i].to))
			if err == nil && ids[i] == "" {
				err = errors.New("feishu send: response did not confirm acceptance")
			}
			return err
		})
		return allFailed(errs)
	}
	return call, func(g *store.Group, err error) bool {
		b.feishuResult(err)
		b.countEach(g, "feishu", "feishu card failed", outcomes(g, places, errs))
		told := places[0].to != "" && d.tells(g) && chatTold(g) // others have it, and these are the ones it did not reach before
		if err != nil {
			b.notReached(d, g, places, errs)
			b.recordDelivery(d, g, route, err, outcomes(g, places, errs)...)
			if d.tells(g) && g.Firing() && !told {
				phone := b.phoneFallback(g)
				if !b.tryBot(g) && !phone {
					b.undelivered(g)
				}
			}
			return true
		}
		now, past := b.now(), cardsOf(g)
		var sent []store.Card
		for i, p := range places {
			if errs[i] == nil {
				sent = append(sent, store.Card{To: p.to, MessageID: ids[i], RouteID: route, Told: d.notified, At: now, Hash: hash, SessionHash: sessions.fingerprint()})
			}
		}
		if d.episode != g.Episode || !d.tells(g) && g.ChannelAt.After(d.notified) { // people have a newer message already
			b.recordDelivery(d, g, route, err, outcomes(g, places, errs)...)
			for _, c := range sent {
				b.outdateCard(g, c)
			}
			return true
		}
		if !told {
			g.Channel, g.ChannelAt, g.ChatRouteID = "app", now, route
			if !d.tells(g) {
				g.ChannelAt = d.notified // the message of what they are told now is still to come
			}
		}
		b.replaceCards(g, past, sent)
		b.notReached(d, g, places, errs)
		b.recordDelivery(d, g, route, err, outcomes(g, places, errs)...)
		b.catchUp(d, g, sent, firing)
		return true
	}
}

// replaceCards puts cards that were just sent in the place of those people had, which say then that they are out
// of date: each recipient's of their own, all of them when the alert chat came or went, and that of whoever is a
// recipient no more.
func (b *Bridge) replaceCards(g *store.Group, past, sent []store.Card) {
	if c := sent[0]; c.To == "" {
		g.MessageID, g.CardAt, g.CardHash, g.CardSessionHash, g.Cards = c.MessageID, c.At, c.Hash, c.SessionHash, nil
	} else {
		g.MessageID, g.CardAt, g.CardHash, g.CardSessionHash = "", time.Time{}, "", ""
		g.Cards = slices.DeleteFunc(g.Cards, func(c store.Card) bool {
			return !b.mayHave(c.To) || slices.ContainsFunc(sent, func(s store.Card) bool { return s.To == c.To })
		})
		g.Cards = append(g.Cards, sent...)
	}
	now := cardsOf(g)
	for _, c := range past {
		if !slices.ContainsFunc(now, func(x store.Card) bool { return x.MessageID == c.MessageID }) {
			b.outdateCard(g, c)
		}
	}
}

// notReached notes the recipients a card did not reach, and when each is tried again. While nobody has it they
// are tried about as often, taken together, as the alert chat would be.
func (b *Bridge) notReached(d *delivery, g *store.Group, places []cardPlace, errs []error) {
	if d.episode != g.Episode {
		return
	}
	longest := cardRetryMax
	if !chatTold(g) {
		longest = time.Duration(len(b.cardPlaces())) * notificationRetry
	}
	for i, p := range places {
		if errs[i] == nil || p.to == "" {
			continue
		}
		c := ownCard(g, p.to)
		if c == nil {
			g.Cards = append(g.Cards, store.Card{To: p.to})
			c = &g.Cards[len(g.Cards)-1]
		}
		if d.tells(g) && !errors.Is(errs[i], context.Canceled) { // Beacon stopping is nobody's failure
			b.failedCard(c, longest)
		}
	}
}

func (b *Bridge) makePatch(ctx context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api := b.d.Feishu
	if api == nil || g.Channel != "app" {
		return nil, nil
	}
	sessions, hash := b.sessionSummary(g), cardHash(g)
	cards := b.behind(g, hash, sessions.fingerprint())
	if len(cards) == 0 {
		return nil, nil
	}
	card, errs := b.cardWithSessions(ctx, g, sessions), []error(nil)
	call := func(ctx context.Context) error {
		errs = Each(ctx, len(cards), func(ctx context.Context, i int) error { return api.PatchCard(ctx, cards[i].MessageID, card) })
		return allFailed(errs)
	}
	return call, func(g *store.Group, err error) bool {
		b.feishuResult(err)
		b.countEach(g, "feishu-patch", "feishu card update failed", b.triedCards(g, cards, errs))
		changed := false
		for i, c := range cards {
			if errs[i] == nil && b.drawn(g, c.To, c.MessageID, hash, sessions.fingerprint()) {
				changed = true
			}
		}
		if changed {
			b.catchUp(d, g, nil, false)
		}
		return changed
	}
}

func (b *Bridge) makeBuzz(_ context.Context, d *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
	api, cards := b.d.Feishu, b.toBuzz(g, b.now())
	if api == nil || len(cards) == 0 || !d.tells(g) || !rings(g) {
		return nil, nil
	}
	people, route, errs := b.onCallIDs(), b.deliveryRoutes["feishu-buzz"], []error(nil)
	call := func(ctx context.Context) error {
		errs = Each(ctx, len(cards), func(ctx context.Context, i int) error {
			if to := cards[i].To; to != "" { // Feishu buzzes only who is in the message's chat
				return api.UrgentApp(ctx, cards[i].MessageID, []string{to})
			}
			return api.UrgentApp(ctx, cards[i].MessageID, people)
		})
		return allFailed(errs)
	}
	return call, func(g *store.Group, err error) bool {
		b.feishuResult(err)
		b.countEach(g, "feishu-buzz", "feishu buzz failed", b.triedCards(g, cards, errs))
		for i, x := range cards {
			c := ownCard(g, x.To)
			switch {
			case c == nil || c.MessageID != x.MessageID || !d.tells(g):
			case errs[i] == nil:
				c.Buzzed, c.Failed, c.RetryAt = b.now(), 0, time.Time{}
			case !errors.Is(errs[i], context.Canceled):
				b.failedCard(c, cardRetryMax)
			}
		}
		b.recordDelivery(d, g, route, err, b.triedCards(g, cards, errs)...)
		if err == nil && d.tells(g) && g.Buzzed.IsZero() {
			g.Buzzed = b.now()
			b.showCard(g)
		}
		return true
	}
}

// triedCards is what came of a call about each of these cards.
func (b *Bridge) triedCards(g *store.Group, cards []store.Card, errs []error) []tried {
	places := make([]cardPlace, len(cards))
	for i, c := range cards {
		places[i] = cardPlace{to: c.To, name: b.d.Config.OnCallByID[c.To].Name}
	}
	return outcomes(g, places, errs)
}
