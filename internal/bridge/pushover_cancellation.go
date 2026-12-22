package bridge

import (
	"context"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

const maxPushoverLifetime = 3 * time.Hour

func pushoverLifetime(expire time.Duration) time.Duration {
	if expire <= 0 || expire > maxPushoverLifetime {
		return maxPushoverLifetime
	}
	return expire.Truncate(time.Second)
}

func pushoverReceiptRoute(g *store.Group) string {
	if g.ReceiptRouteID != "" {
		return g.ReceiptRouteID
	}
	// Earlier releases recorded the provider destination on the accepted page.
	for _, n := range slices.Backward(g.Notifications) {
		if n.Channel == "pushover" && n.Event == "" && n.Result == "ok" && !n.At.After(g.Pushed) {
			return n.RouteID
		}
	}
	return ""
}

func (b *Bridge) pushoverReceiptRouteMatches(g *store.Group) bool {
	route := pushoverReceiptRoute(g)
	return route == "" || route == b.deliveryRoutes["pushover"]
}

func (b *Bridge) queuePushoverCancellation(g *store.Group) {
	if !pushoverAccepted(g) || g.Receipt == "" || g.PushoverCancelStatus != "" {
		return
	}
	now := b.now()
	b.expirePushoverCancellations(g, now)
	expires := g.ReceiptExpiresAt
	if expires.IsZero() {
		expires = g.Pushed.Add(maxPushoverLifetime)
	}
	if !expires.After(now) {
		g.PushoverCancelStatus = "expired"
		return
	}
	route := pushoverReceiptRoute(g)
	if route == "" {
		g.PushoverCancelStatus = "unconfirmed"
		b.d.Log.Warn("cannot verify the Pushover destination for cancellation", "group", g.ID, "episode", g.Episode)
		return
	}
	g.PushoverCancelID, g.PushoverCancelStatus = b.cancelPage(g, g.Episode, g.Receipt, route, expires), "pending"
}

// cancelPage queues the end of a page that rings until expires, and answers the cancellation's id.
func (b *Bridge) cancelPage(g *store.Group, episode, receipt, route string, expires time.Time) string {
	if len(g.PushoverCancellations) >= keepNotifications {
		g.PushoverCancellations = g.PushoverCancellations[1:]
		b.d.Log.Warn("discarded oldest pending Pushover cancellation", "group", g.ID)
	}
	id := newDelivery()
	g.PushoverCancellations = append(g.PushoverCancellations, store.PushoverCancellation{
		ID: id, Episode: episode, Receipt: receipt, RouteID: route, ExpiresAt: expires,
	})
	return id
}

func (b *Bridge) expirePushoverCancellations(g *store.Group, now time.Time) bool {
	before := len(g.PushoverCancellations)
	g.PushoverCancellations = slices.DeleteFunc(g.PushoverCancellations, func(n store.PushoverCancellation) bool {
		if n.ExpiresAt.After(now) {
			return false
		}
		if n.ID == g.PushoverCancelID {
			g.PushoverCancelStatus = "expired"
		}
		return true
	})
	return len(g.PushoverCancellations) != before
}

// submitNewPushoverCancellation keeps the first attempt prompt after the caller saves the intent.
// Repeated actions reuse the same intent and leave retries to leader upkeep.
func (b *Bridge) submitNewPushoverCancellation(g *store.Group) {
	if n := len(g.PushoverCancellations); n > 0 && g.PushoverCancellations[n-1].RetryAt.IsZero() {
		b.sendPushoverCancellation(g, g.PushoverCancellations[n-1], b.now())
	}
}

func (b *Bridge) cancellationDue(n store.PushoverCancellation, now time.Time) bool {
	return b.d.Pushover != nil && n.RouteID != "" && n.RouteID == b.deliveryRoutes["pushover"] && !n.RetryAt.After(now) && n.ExpiresAt.After(now)
}

// sendPushoverCancellation has a page stop ringing, when that is due. The caller holds mu and saves g.
func (b *Bridge) sendPushoverCancellation(g *store.Group, n store.PushoverCancellation, now time.Time) bool {
	what := "cancel " + n.ID
	if !b.cancellationDue(n, now) || b.lanes.find(func(d *delivery) bool { return d.group == g.ID && d.what == what }) != nil {
		return false
	}
	b.dispatch(g, delivery{lane: lanePhone, what: what, within: upkeepWithin, make: func(_ context.Context, _ *delivery, g *store.Group) (func(context.Context) error, func(*store.Group, error) bool) {
		return b.makeCancellation(g, n.ID)
	}})
	return true
}

// makeCancellation requires a persisted receipt and route.
func (b *Bridge) makeCancellation(g *store.Group, id string) (func(context.Context) error, func(*store.Group, error) bool) {
	at := func(g *store.Group) int {
		return slices.IndexFunc(g.PushoverCancellations, func(n store.PushoverCancellation) bool { return n.ID == id })
	}
	i, now := at(g), b.now()
	if i < 0 || !b.cancellationDue(g.PushoverCancellations[i], now) {
		return nil, nil
	}
	n := g.PushoverCancellations[i]
	// Persist the next eligible time before the call. A restart after an ambiguous result
	// must keep the backoff and retry only this receipt.
	g.PushoverCancellations[i].RetryAt = now.Add(notificationRetry)
	if err := b.keep(*g, nil); err != nil {
		b.d.Log.Error("schedule Pushover cancellation", "group", g.ID, "episode", n.Episode, "err", err)
		return nil, nil
	}
	phone, lasts := b.d.Pushover, n.ExpiresAt.Sub(now)
	call := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, lasts)
		defer cancel()
		return phone.Cancel(ctx, n.Receipt)
	}
	return call, func(g *store.Group, err error) bool {
		result := "ok"
		if err == nil {
			if i := at(g); i >= 0 {
				g.PushoverCancellations = slices.Delete(g.PushoverCancellations, i, i+1)
			}
			if n.ID == g.PushoverCancelID {
				g.PushoverCancelStatus = "confirmed"
			}
			b.count("pushover-cancel", "ok")
		} else {
			result = "failed"
			b.count("pushover-cancel", "error")
			b.d.Log.Warn("Pushover cancellation submission failed", "group", g.ID, "episode", n.Episode)
		}
		if err != nil && !n.RetryAt.IsZero() {
			return false
		}
		if n.Episode == g.Episode {
			appendNotification(g, store.Notification{At: b.now(), Channel: "pushover", Event: "cancel", Result: result, RouteID: n.RouteID})
		}
		target := g.ID
		if n.Episode != g.Episode {
			// The current episode's related audit shows group-targeted entries after it began.
			target = link.IncidentPath(g.ID, n.Episode)
		}
		entry := store.AuditEntry{Time: b.now(), Actor: "beacon", Via: "pushover", Action: "pushover_cancel", Target: target, Detail: result}
		if n.Episode != "" {
			entry.Detail += " episode " + n.Episode
		}
		if err := b.d.Store.PutGroupAndAudit(*g, nil, entry); err != nil {
			b.d.Log.Error("save Pushover cancellation", "group", g.ID, "episode", n.Episode, "err", err)
			return true
		}
		return false
	}
}

func (b *Bridge) retryPushoverCancellation(ctx context.Context, groups []store.Group, now time.Time) {
	if len(groups) == 0 {
		return
	}
	start := b.pushoverCancelCursor % len(groups)
	for offset := range len(groups) {
		if ctx.Err() != nil {
			return
		}
		index := (start + offset) % len(groups)
		g := &groups[index]
		if !g.Firing() && now.Sub(g.ResolvedAt) > keepResolved {
			continue // already archived by this tick
		}
		if b.expirePushoverCancellations(g, now) {
			if err := b.keep(*g, nil); err != nil {
				b.d.Log.Error("save expired Pushover cancellations", "group", g.ID, "err", err)
			}
		}
		for _, n := range g.PushoverCancellations {
			if b.sendPushoverCancellation(g, n, now) {
				b.pushoverCancelCursor = (index + 1) % len(groups)
				return
			}
		}
	}
}
