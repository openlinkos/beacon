package bridge

import (
	"context"

	"github.com/openlinkos/beacon/internal/store"
)

// IncidentPageFor reads an alert group, its evidence as p may see it and its whole record from one snapshot of
// the group.
func (b *Bridge) IncidentPageFor(ctx context.Context, id, episode string, p store.Principal) (GroupView, Evidence, []Event, error) {
	g, ok := b.d.Store.Group(id)
	if !ok || (episode != "" && g.Episode != episode) {
		return GroupView{}, Evidence{}, nil, ErrNotFound
	}
	access := b.d.Store.SessionAccess(p)
	ev := b.evidence(ctx, p.Lang, &g, b.window(&g, defaultBefore), &access, func(m string) bool { return !p.NoMachines() && p.Reaches(m) })
	return b.view(p.Lang, &g), ev, b.record(&g), nil
}
