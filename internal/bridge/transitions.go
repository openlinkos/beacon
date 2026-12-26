package bridge

import (
	"context"
	"time"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// What the notification channels are told of an alert group, and what a record of a notification says
// it was about.
const (
	EventFiring         = "firing"          // a new firing episode
	EventSeverityRaised = "severity_raised" // the same episode, worse than it was
	EventAlertAdded     = "alert_added"     // the same episode, and other alerts fire in it now
	EventSilenceEnded   = "silence_ended"   // a person's silence ended and the alert still fires
	EventAckEnded       = "ack_ended"       // a person's acknowledgement ran out and the alert still fires
	EventReminder       = "reminder"        // it still fires, for a monitor that asks to be reminded
	EventResolved       = "resolved"        // the episode is over
)

// Transition is a new firing episode of an alert group, a change people are told of while it fires, or
// its recovery, as the notification channels (package channels) are told of it: what to say and where
// it leads. Its text is made from labels, so it is cleaned.
type Transition struct {
	Event         string    `json:"event"`
	Group         string    `json:"group"`
	Episode       string    `json:"episode"`
	Severity      string    `json:"severity"`
	Was           string    `json:"was,omitempty"` // the severity before, for severity_raised
	Title         string    `json:"title"`
	RaisedBy      string    `json:"raised_by,omitempty"` // who raised or sent it: a person, an agent or a token; empty when Beacon judged
	Service       string    `json:"service,omitempty"`
	Monitor       string    `json:"monitor,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	monitor.Facts           // what its check saw and expected, where the reason alone hides it
	Locations     string    `json:"locations,omitempty"`    // the probe locations failing, by id, comma-separated
	Members       string    `json:"members,omitempty"`      // a group's monitors failing, by id with the reason: shop-api: connect, shop-web: http_status
	MembersHTTP   string    `json:"members_http,omitempty"` // and by id with the HTTP status that reason saw: shop-web: 502
	Added         string    `json:"added,omitempty"`        // the alerts that joined the group, by their titles, for alert_added
	URL           string    `json:"url,omitempty"`
	StartsAt      time.Time `json:"starts_at"`
	ResolvedAt    time.Time `json:"resolved_at,omitzero"`
}

// OnTransition makes prepare hear of every new firing episode, of its rises in severity, added alerts and
// ended silences, and of its recovery, when the group is saved. What it answers is stored with the group,
// and then wake is called. Neither calls anything of the bridge's that takes its lock.
func (b *Bridge) OnTransition(prepare func(Transition) store.ChannelQueue, wake func()) {
	b.onTransition.Store(&channelQueue{prepare, wake})
}

type channelQueue struct {
	prepare func(Transition) store.ChannelQueue
	wake    func()
}

// keep saves a group that people were told of, with what its channels are to be told of it: all at once,
// so that neither is there without the other, and in memory while the database refuses it, so that nobody
// is told twice. An error means that nothing was kept: the router delivers the group again. The caller
// holds b.mu.
func (b *Bridge) keep(g store.Group, outcome *store.IncidentOutcome) error {
	told := b.untold[g.ID]
	delete(b.untold, g.ID)
	var queues []store.ChannelQueue
	l := b.onTransition.Load()
	for _, t := range told {
		queues = append(queues, l.prepare(t))
	}
	if err := b.d.Store.KeepGroup(g, outcome, queues...); err != nil {
		return err
	}
	if len(told) > 0 {
		l.wake()
	}
	return nil
}

// OnChannelRoutes tells the bridge which notification channels hear of a service's alerts (with "", the
// default channels), so that the delivery summary and the first drill's check count them as a way to
// people.
func (b *Bridge) OnChannelRoutes(fn func(service string) []string) { b.channelRoutes.Store(&fn) }

// OnNotReady tells the bridge how to ask why the notification channels may not reach people (Ready): one of
// the reasons below, or "".
func (b *Bridge) OnNotReady(fn func() string) { b.notReady.Store(&fn) }

// Of the webhook and Slack settings from before there were notification channels: they are not channels yet,
// or the channel of one has failed an alert that waits. The console translates them, as Ready's.
const (
	NotTakenOver  = "the older webhook and Slack settings are not channels yet"
	ChannelBehind = "a notification channel has a failed delivery waiting to retry"
)

func (b *Bridge) channelsFor(service string) []string {
	if fn := b.channelRoutes.Load(); fn != nil {
		return (*fn)(service)
	}
	return nil
}

// severityRaised tells the notification channels that a firing group is worse than it was (was is the
// severity before, g.Severity the one now), and has what the recipients are told from here on recorded
// as that (recordDelivery). The caller holds b.mu, and tells the recipients after it.
func (b *Bridge) severityRaised(g *store.Group, was string) {
	g.Telling = EventSeverityRaised
	b.transitionFrom(g, EventSeverityRaised, was)
}

// alertAdded is severityRaised for other alerts that began to fire in the group.
func (b *Bridge) alertAdded(g *store.Group) {
	g.Telling = EventAlertAdded
	b.transitionFrom(g, EventAlertAdded, "")
}

// ackEnded is severityRaised for an acknowledgement that ran out while the group still fires.
func (b *Bridge) ackEnded(g *store.Group) {
	g.Telling = EventAckEnded
	b.transitionFrom(g, EventAckEnded, "")
}

// silenceEnded is severityRaised for a silence that ended while the group still fires.
func (b *Bridge) silenceEnded(g *store.Group) {
	g.Telling = EventSilenceEnded
	b.transitionFrom(g, EventSilenceEnded, "")
}

func (b *Bridge) transition(g *store.Group, event string) { b.transitionFrom(g, event, "") }

func (b *Bridge) transitionFrom(g *store.Group, event, was string) {
	if b.onTransition.Load() == nil {
		return
	}
	t := b.transitionOf(g)
	t.Event, t.Was = event, was
	b.untold[g.ID] = append(b.untold[g.ID], t)
}

// transitionOf is what a transition of g says, whichever it is.
func (b *Bridge) transitionOf(g *store.Group) Transition {
	t := Transition{Group: g.ID, Episode: g.Episode, Severity: g.Severity, Title: cleanLine(b.title(g)), RaisedBy: raisedBy(g),
		Service: cleanLine(b.service(g)), Monitor: cleanLine(g.Common["monitor"]), Reason: cleanLine(g.Annotations["reason"]),
		Locations: cleanLine(g.Annotations["locations"]), Members: cleanLine(g.Annotations["members"]),
		MembersHTTP: cleanLine(g.Annotations["members_http"]), Facts: monitor.Facts{Seen: cleanLine(g.Annotations["seen"]), Expected: cleanLine(g.Annotations["expected"])}, URL: b.notificationPage(g), StartsAt: g.StartsAt, ResolvedAt: g.ResolvedAt}
	if n, r := len(g.Joins), len(g.Rises); n > 0 && g.Firing() && (r == 0 || !g.Joins[n-1].At.Before(g.Rises[r-1].At)) {
		t.Added = b.addedWords(g.Joins[n-1], cleanLine)
	}
	return t
}

// TransitionOf is the transition a firing group would make now, for reminders and for a channel whose
// hours begin: it says why and from where as the first one did, and what the last rise or added alert was.
func (b *Bridge) TransitionOf(v GroupView) Transition {
	g, ok := b.d.Store.Group(v.ID)
	if !ok || g.Episode != v.Episode { // it ended meanwhile; its labels name who raised it
		g = store.Group{ID: v.ID, Status: v.Status, Episode: v.Episode, Severity: v.Severity, StartsAt: v.StartsAt, Common: v.Labels, Labels: v.Labels,
			Annotations: map[string]string{"summary": v.Title}}
	}
	t := b.transitionOf(&g)
	t.Event = EventReminder
	if n := len(g.Rises); n > 0 {
		t.Was = g.Rises[n-1].From
	}
	return t
}

// Echo posts a plain message to the alert chat, as every recorded change is.
func (b *Bridge) Echo(ctx context.Context, text string) { b.echo(ctx, text) }
