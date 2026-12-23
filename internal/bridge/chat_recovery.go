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

func currentChatRecovery(g *store.Group, notice store.ChatRecovery) bool {
	return !g.Firing() && g.Episode == notice.Episode && g.ResolvedAt.Equal(notice.At) &&
		g.Channel == notice.Channel && g.MessageID == notice.MessageID
}

func hasCurrentChatRecovery(g *store.Group) bool {
	return !g.Firing() && slices.ContainsFunc(g.ChatRecoveries, func(n store.ChatRecovery) bool {
		return currentChatRecovery(g, n)
	})
}

func (b *Bridge) queueChatRecovery(ctx context.Context, g *store.Group) bool {
	if g.Channel != "app" && g.Channel != "webhook" {
		return false
	}
	route := chatRoute(g)
	if route == "" {
		if g.Channel == "webhook" {
			b.d.Log.Warn("cannot verify the group bot destination for recovery", "group", g.ID, "episode", g.Episode)
		}
		return false
	}
	n := store.ChatRecovery{At: g.ResolvedAt, Episode: g.Episode, Channel: g.Channel, RouteID: route, MessageID: g.MessageID}
	if g.Channel == "app" {
		if g.MessageID == "" {
			return false
		}
		card, err := json.Marshal(b.card(ctx, g))
		if err != nil {
			b.d.Log.Warn("cannot prepare the Feishu recovery card", "group", g.ID, "episode", g.Episode)
			return false
		}
		n.Card = card
	} else {
		n.Text = b.plainResolved(g)
	}
	b.keepChatRecovery(g, n)
	b.recordQueued(g, n.Channel, EventResolved, chatRecoveryID(n), n.At)
	return true
}

// keepChatRecovery queues what the chat is still to be told of a message it accepted.
func (b *Bridge) keepChatRecovery(g *store.Group, n store.ChatRecovery) {
	g.ChatRecoveries = slices.DeleteFunc(g.ChatRecoveries, func(old store.ChatRecovery) bool {
		return !old.At.Add(keepResolved).After(n.At)
	})
	if len(g.ChatRecoveries) >= keepNotifications {
		g.ChatRecoveries = g.ChatRecoveries[1:]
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

// sendChatRecovery has the chat told what became of a message it accepted, when that is due. It uses only
// the original destination. A replacement episode never inherits its predecessor's card, payload or provider
// outcome. The caller holds mu and saves the queue.
func (b *Bridge) sendChatRecovery(g *store.Group, n store.ChatRecovery, now time.Time) bool {
	what := "recovery " + chatRecoveryID(n) + " " + n.MessageID
	if !b.chatRecoveryDue(n, now) || b.lanes.find(func(d *delivery) bool { return d.group == g.ID && d.what == what }) != nil {
		return false
	}
	at := func(g *store.Group) int {
		return slices.IndexFunc(g.ChatRecoveries, func(x store.ChatRecovery) bool {
			return x.At.Equal(n.At) && x.Channel == n.Channel && x.MessageID == n.MessageID
		})
	}
	lane := laneApp
	if n.Channel == "webhook" {
		lane = laneBot
	}
	b.dispatch(g, delivery{lane: lane, what: what, within: upkeepWithin, make: func(ctx context.Context, _ *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
		i := at(g)
		if i < 0 || !b.chatRecoveryDue(g.ChatRecoveries[i], b.now()) {
			return nil, nil
		}
		return b.makeRecovery(ctx, g, g.ChatRecoveries[i], at)
	}})
	return true
}

func (b *Bridge) makeRecovery(ctx context.Context, g *store.Group, n store.ChatRecovery, at func(*store.Group) int) (func(context.Context) error, func(*store.Group, error) bool) {
	current := currentChatRecovery(g, n)
	var sessions cardSessions
	var hash string
	var call func(context.Context) error
	switch n.Channel {
	case "app":
		var card feishu.Card
		if current {
			sessions, hash = b.sessionSummary(g), cardHash(g)
			card = b.cardWithSessions(ctx, g, sessions)
		} else if err := json.Unmarshal(n.Card, &card); err != nil {
			b.d.Log.Error("invalid saved Feishu recovery card", "group", g.ID, "episode", n.Episode)
			call = func(context.Context) error { return err }
			break
		}
		api := b.d.Feishu
		call = func(ctx context.Context) error { return api.PatchCard(ctx, n.MessageID, card) }
	case "webhook":
		bot := b.d.Bot
		call = func(ctx context.Context) error { return bot.Send(ctx, n.Text) }
	}
	return call, func(g *store.Group, err error) bool {
		if n.Channel == "app" {
			b.feishuResult(err)
			b.count("feishu-patch", map[bool]string{true: "ok", false: "error"}[err == nil])
		}
		b.recordSent(g.ID, chatRecoveryID(n), err, b.now())
		current := current && currentChatRecovery(g, n)
		result, i := "ok", at(g)
		if err == nil {
			if n.Channel == "app" && current {
				g.CardAt, g.CardHash, g.CardSessionHash = b.now(), hash, sessions.fingerprint()
			}
			if i >= 0 {
				g.ChatRecoveries = slices.Delete(g.ChatRecoveries, i, i+1)
			}
		} else {
			result = "failed"
			if i >= 0 {
				g.ChatRecoveries[i].RetryAt = b.now().Add(notificationRetry)
			}
			b.d.Log.Warn("Feishu recovery submission failed", "group", g.ID, "episode", n.Episode, "channel", n.Channel)
		}
		if current {
			appendNotification(g, store.Notification{At: b.now(), Channel: n.Channel, Event: "resolved", Result: result, RouteID: n.RouteID})
		} else if err == nil {
			b.d.Log.Info("Feishu accepted the change of an earlier message", "group", g.ID, "episode", n.Episode, "channel", n.Channel)
		}
		return true
	}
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
