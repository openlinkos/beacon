package bridge

import (
	"context"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Transition is a new firing episode of an alert group, or its recovery, as the notification channels
// (package channels) are told of it: what to say and where it leads. Its text is made from labels, so
// it is cleaned.
type Transition struct {
	Event      string    `json:"event"` // firing or resolved
	Group      string    `json:"group"`
	Episode    string    `json:"episode"`
	Severity   string    `json:"severity"`
	Title      string    `json:"title"`
	Service    string    `json:"service,omitempty"`
	Monitor    string    `json:"monitor,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Locations  string    `json:"locations,omitempty"` // the probe locations failing, by id, comma-separated
	Members    string    `json:"members,omitempty"`   // a group's monitors failing, by id with the reason: shop-api: connect, shop-web: http_status
	URL        string    `json:"url,omitempty"`
	StartsAt   time.Time `json:"starts_at"`
	ResolvedAt time.Time `json:"resolved_at,omitzero"`
}

// OnTransition makes fn hear of every new firing episode and recovery, after the group is stored.
func (b *Bridge) OnTransition(fn func(Transition)) { b.onTransition.Store(&fn) }

// OnChannelRoutes tells the bridge which notification channels hear of a service's alerts (with "", the
// default channels), so that the delivery summary and the first drill's check count them as a way to
// people.
func (b *Bridge) OnChannelRoutes(fn func(service string) []string) { b.channelRoutes.Store(&fn) }

func (b *Bridge) channelsFor(service string) []string {
	if fn := b.channelRoutes.Load(); fn != nil {
		return (*fn)(service)
	}
	return nil
}

func (b *Bridge) transition(g *store.Group, event string) {
	fn := b.onTransition.Load()
	if fn == nil {
		return
	}
	t := Transition{Event: event, Group: g.ID, Episode: g.Episode, Severity: g.Severity, Title: cleanLine(b.title(g)),
		Service: cleanLine(b.service(g)), Monitor: cleanLine(g.Common["monitor"]), Reason: cleanLine(g.Annotations["reason"]),
		Locations: cleanLine(g.Annotations["locations"]), Members: cleanLine(g.Annotations["members"]), URL: b.notificationPage(g), StartsAt: g.StartsAt, ResolvedAt: g.ResolvedAt}
	(*fn)(t)
}

// TransitionOf is the transition a firing group would make now, for reminders.
func (b *Bridge) TransitionOf(g GroupView) Transition {
	return Transition{Event: "reminder", Group: g.ID, Episode: g.Episode, Severity: g.Severity, Title: cleanLine(g.Title),
		Service: cleanLine(g.Service), Monitor: cleanLine(g.Labels["monitor"]), StartsAt: g.StartsAt,
		URL: b.notificationPage(&store.Group{ID: g.ID, Episode: g.Episode})}
}

// Echo posts a plain message to the alert chat, as every recorded change is.
func (b *Bridge) Echo(ctx context.Context, text string) { b.echo(ctx, text) }

// T translates a message into the language Beacon speaks in the chat.
func (b *Bridge) T(format string, args ...any) string { return b.t(format, args...) }
