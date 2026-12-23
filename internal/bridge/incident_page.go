package bridge

import (
	"context"

	"github.com/openlinkos/beacon/internal/store"
)

// IncidentPageFor reads the evidence and timeline from one group snapshot under the same session policy.
func (b *Bridge) IncidentPageFor(ctx context.Context, id, episode string, p store.Principal) (GroupView, Evidence, Timeline, error) {
	g, ok := b.d.Store.Group(id)
	if !ok || (episode != "" && g.Episode != episode) {
		return GroupView{}, Evidence{}, Timeline{}, ErrNotFound
	}
	w := b.window(&g, defaultBefore)
	access := b.d.Store.SessionAccess(p)
	tl, err := b.alertTimelineOf(ctx, &p, &g, "", "", allEvents)
	if err != nil {
		return GroupView{}, Evidence{}, Timeline{}, err
	}
	return b.view(p.Lang, &g), b.evidence(ctx, p.Lang, &g, w, &access, func(m string) bool { return !p.NoMachines() && p.Reaches(m) }), tl, nil
}
