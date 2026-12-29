package bridge

import (
	"context"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

const sessionCardsPerTick = 32

// refreshSessionCards reconciles the Feishu cards with the stored sessions on the leader's tick.
// A persisted summary survives a restart or takeover, and several closes can share one patch.
// This runs after escalation, rotates through the groups and draws the cards of at most one alert per tick.
func (b *Bridge) refreshSessionCards(ctx context.Context, groups []store.Group, now time.Time) {
	if b.d.Feishu == nil || len(groups) == 0 {
		return
	}
	start := b.sessionCardCursor % len(groups)
	for i := range min(len(groups), sessionCardsPerTick) {
		if ctx.Err() != nil {
			return
		}
		index := (start + i) % len(groups)
		b.sessionCardCursor = (index + 1) % len(groups)
		g := groups[index]
		if (!g.Firing() && now.Sub(g.ResolvedAt) > keepResolved) ||
			now.Sub(g.CardSessionAttemptAt) < patchEvery || !b.patchAllowed(&g, false) {
			continue
		}
		cards := slices.DeleteFunc(b.patchable(&g), func(c store.Card) bool { return now.Sub(c.At) < patchEvery })
		if len(cards) == 0 {
			continue
		}
		sessions := b.sessionSummary(&g).fingerprint()
		if !slices.ContainsFunc(cards, func(c store.Card) bool { return c.SessionHash != sessions }) {
			continue
		}
		g.CardSessionAttemptAt = now
		b.drawCard(&g)
		if err := b.keep(g, nil); err != nil {
			b.d.Log.Error("save session card state", "group", g.ID, "err", err)
		}
		return
	}
}
