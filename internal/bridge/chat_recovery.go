package bridge

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
)

// chatRoute also recognises firing attempts saved before the destination had a dedicated field.
func chatRoute(g *store.Group) string {
	if g.ChatRouteID != "" {
		return g.ChatRouteID
	}
	for _, n := range slices.Backward(g.Notifications) {
		if n.Channel == g.Channel && n.Result == "ok" && n.Event == "" {
			return n.RouteID
		}
	}
	return ""
}

// currentChatRecovery reports whether a queued change is of a message that shows g as it is, of the alert chat or
// of one recipient.
func currentChatRecovery(g *store.Group, notice store.ChatRecovery) bool {
	id := g.MessageID
	if notice.To != "" {
		id = ""
		if c := ownCard(g, notice.To); c != nil {
			id = c.MessageID
		}
	}
	return !g.Firing() && g.Episode == notice.Episode && g.ResolvedAt.Equal(notice.At) &&
		g.Channel == notice.Channel && id == notice.MessageID
}

// queueChatRecovery queues the end of g for the messages that told of it: cards, or the group bot's.
func (b *Bridge) queueChatRecovery(ctx context.Context, g *store.Group, cards []store.Card) bool {
	n := store.ChatRecovery{At: g.ResolvedAt, Episode: g.Episode, Channel: g.Channel}
	switch g.Channel {
	case "webhook":
		if n.RouteID = chatRoute(g); n.RouteID == "" {
			b.d.Log.Warn("cannot verify the group bot destination for recovery", "group", g.ID, "episode", g.Episode)
			return false
		}
		n.Text = b.plainResolved(g)
		b.keepChatRecovery(g, n)
		b.recordQueued(g, n, EventResolved)
		return true
	case "app":
	default:
		return false
	}
	cards = slices.DeleteFunc(slices.Clone(cards), func(c store.Card) bool {
		if !b.mayHave(c.To) {
			g.Cards = slices.DeleteFunc(g.Cards, func(x store.Card) bool { return x.To == c.To })
			b.outdateCard(g, c)
			return true
		}
		return c.MessageID == "" || c.RouteID == ""
	})
	if len(cards) == 0 {
		return false
	}
	card, err := json.Marshal(b.card(ctx, g))
	if err != nil {
		b.d.Log.Warn("cannot prepare the Feishu recovery card", "group", g.ID, "episode", g.Episode)
		return false
	}
	for _, c := range cards {
		n.RouteID, n.To, n.MessageID, n.Card = c.RouteID, c.To, c.MessageID, card
		b.keepChatRecovery(g, n)
		b.recordQueued(g, n, EventResolved)
	}
	return true
}

// keepChatRecovery queues what the chat is still to be told of a message it accepted.
func (b *Bridge) keepChatRecovery(g *store.Group, n store.ChatRecovery) {
	g.ChatRecoveries = slices.DeleteFunc(g.ChatRecoveries, func(old store.ChatRecovery) bool {
		return !old.At.Add(keepResolved).After(n.At)
	})
	same := func(old store.ChatRecovery) bool { return old.To == n.To }
	kept := 0
	for _, old := range g.ChatRecoveries {
		if same(old) {
			kept++
		}
	}
	if kept >= keepNotifications {
		i := slices.IndexFunc(g.ChatRecoveries, same)
		g.ChatRecoveries = slices.Delete(g.ChatRecoveries, i, i+1)
		b.d.Log.Warn("discarded oldest undelivered Feishu recovery", "group", g.ID)
	}
	g.ChatRecoveries = append(g.ChatRecoveries, n)
}

func (b *Bridge) chatRecoveryDue(n store.ChatRecovery, now time.Time) bool {
	if n.RouteID == "" || b.deliveryRoutes[n.Channel] != n.RouteID || n.RetryAt.After(now) || !n.At.Add(keepResolved).After(now) {
		return false
	}
	switch n.Channel {
	case "app":
		return b.d.Feishu != nil && n.MessageID != "" && b.quota() < 1
	case "webhook":
		return b.d.Bot != nil
	default:
		return false
	}
}

// sendChatRecovery has the chat told what became of a message it accepted, when that is due; the recipients who
// have a card each, all of those for whom it is. It uses only the original destination. A replacement episode
// never inherits its predecessor's card, payload or provider outcome. The caller holds mu and saves the queue.
func (b *Bridge) sendChatRecovery(g *store.Group, n store.ChatRecovery, now time.Time) bool {
	what := "recovery " + chatRecoveryID(n) + " " + n.MessageID
	same := func(x store.ChatRecovery) bool {
		return x.At.Equal(n.At) && x.Channel == n.Channel && x.MessageID == n.MessageID
	}
	if n.To != "" {
		what = "recovery of cards " + store.NoticeID(n.At, n.Episode)
		same = func(x store.ChatRecovery) bool {
			return x.At.Equal(n.At) && x.Channel == n.Channel && x.Episode == n.Episode && x.To != ""
		}
	}
	due := func(g *store.Group, now time.Time) []store.ChatRecovery {
		return slices.DeleteFunc(slices.Clone(g.ChatRecoveries), func(x store.ChatRecovery) bool { return !same(x) || !b.chatRecoveryDue(x, now) })
	}
	if len(due(g, now)) == 0 || b.lanes.find(func(d *delivery) bool { return d.group == g.ID && d.what == what }) != nil {
		return false
	}
	lane := laneApp
	if n.Channel == "webhook" {
		lane = laneBot
	}
	b.dispatch(g, delivery{lane: lane, what: what, within: upkeepWithin, make: func(ctx context.Context, _ *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
		if ns := due(g, b.now()); len(ns) > 0 {
			return b.makeRecovery(ctx, g, ns)
		}
		return nil, nil
	}})
	return true
}

// makeRecovery makes the changes of messages queued at one moment, one or one for each recipient.
func (b *Bridge) makeRecovery(ctx context.Context, g *store.Group, ns []store.ChatRecovery) (func(context.Context) error, func(*store.Group, error) bool) {
	var sessions cardSessions
	var hash string
	var live feishu.Card
	calls, current := make([]func(context.Context) error, len(ns)), make([]bool, len(ns))
	api, bot := b.d.Feishu, b.d.Bot
	for i, n := range ns {
		current[i] = currentChatRecovery(g, n)
		switch n.Channel {
		case "app":
			var card feishu.Card
			if current[i] {
				if live == nil {
					sessions, hash = b.sessionSummary(g), cardHash(g)
					live = b.cardWithSessions(ctx, g, sessions)
				}
				card = live
			} else if err := json.Unmarshal(n.Card, &card); err != nil {
				b.d.Log.Error("invalid saved Feishu recovery card", "group", g.ID, "episode", n.Episode)
				calls[i] = func(context.Context) error { return err }
				break
			}
			calls[i] = func(ctx context.Context) error { return api.PatchCard(ctx, n.MessageID, card) }
		case "webhook":
			calls[i] = func(ctx context.Context) error { return bot.Send(ctx, n.Text) }
		}
	}
	var errs []error
	call := func(ctx context.Context) error {
		errs = Each(ctx, len(calls), func(ctx context.Context, i int) error { return calls[i](ctx) })
		return allFailed(errs)
	}
	return call, func(g *store.Group, err error) bool {
		if ns[0].Channel == "app" {
			b.feishuResult(err)
		}
		shown := false
		for i, n := range ns {
			current := current[i] && currentChatRecovery(g, n)
			b.recovered(g, n, errs[i])
			if current && errs[i] == nil && n.Channel == "app" {
				b.drawn(g, n.To, n.MessageID, hash, sessions.fingerprint())
			}
			shown = shown || current
			if !current && errs[i] == nil {
				b.d.Log.Info("Feishu accepted the change of an earlier message", "group", g.ID, "episode", n.Episode, "channel", n.Channel)
			}
		}
		if shown && (ns[0].To == "" || !slices.ContainsFunc(g.Notifications, endTold)) { // of several recipients, the first who sees it
			appendNotification(g, store.Notification{At: b.now(), Channel: ns[0].Channel, Event: "resolved", Result: map[bool]string{true: "ok", false: "failed"}[err == nil], RouteID: ns[0].RouteID})
		}
		return true
	}
}

func endTold(n store.Notification) bool { return n.Event == "resolved" && n.Result == "ok" }

// recovered writes down what came of a queued change: it leaves the queue, or is tried again.
func (b *Bridge) recovered(g *store.Group, n store.ChatRecovery, err error) {
	if n.Channel == "app" {
		b.count("feishu-patch", map[bool]string{true: "ok", false: "error"}[err == nil])
	}
	i := slices.IndexFunc(g.ChatRecoveries, func(x store.ChatRecovery) bool {
		return x.At.Equal(n.At) && x.Channel == n.Channel && x.MessageID == n.MessageID
	})
	wait := notificationRetry
	switch {
	case err == nil && i >= 0:
		g.ChatRecoveries = slices.Delete(g.ChatRecoveries, i, i+1)
	case err != nil:
		if i >= 0 {
			q := &g.ChatRecoveries[i]
			if n.To != "" { // one recipient who left does not use up the month's calls
				q.Failed++
				wait = retryAfter(q.Failed, cardRetryMax)
			}
			q.RetryAt = b.now().Add(wait)
		}
		b.d.Log.Warn("Feishu recovery submission failed", "group", g.ID, "episode", n.Episode, "channel", n.Channel)
	}
	b.recordSent(g.ID, chatRecoveryID(n), err, b.now(), b.now().Add(wait))
}

// Retry after scheduled escalation and share the upkeep patch slot with session card refresh.
func (b *Bridge) retryChatRecovery(ctx context.Context, groups []store.Group, now time.Time) bool {
	if len(groups) == 0 {
		return false
	}
	start := b.chatRecoveryCursor % len(groups)
	for i := range len(groups) {
		if ctx.Err() != nil {
			return false
		}
		index := (start + i) % len(groups)
		g := &groups[index]
		if !g.Firing() && now.Sub(g.ResolvedAt) > keepResolved {
			continue // already archived by this tick
		}
		for _, n := range g.ChatRecoveries {
			if b.sendChatRecovery(g, n, now) {
				b.chatRecoveryCursor = (index + 1) % len(groups)
				return true
			}
		}
	}
	return false
}
