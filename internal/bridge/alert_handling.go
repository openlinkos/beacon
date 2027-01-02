package bridge

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What the alert list and an alert's view say of how it is handled: what inhibits it, and the notification
// rule that decides who is told of it and how often; and the repeats themselves.

// InhibitedView is an alert of a group that another firing alert inhibits, with that alert: its labels, the
// alert group it is in (Alert, as GET /alerts/{id} takes it) and that group's title.
type InhibitedView struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	By          InhibitingView    `json:"by"`
}

// InhibitingView is the alert that inhibits another.
type InhibitingView struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	Alert       string            `json:"alert,omitempty"`
	Title       string            `json:"title,omitempty"`
}

// RuleRef names a notification rule: its id (default for the default rule) and its name, none for the default.
type RuleRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// alertName is the alertname the group's alerts share; empty when they differ.
func alertName(g *store.Group) string {
	return cmp.Or(g.Labels["alertname"], g.Common["alertname"])
}

type handling struct {
	inhibited bool
	by        []InhibitedView
	rule      *RuleRef
}

func (b *Bridge) viewHandling(l i18n.Lang, g *store.Group) (h handling) {
	if !g.Firing() {
		return h
	}
	for _, in := range g.Inhibited {
		v := InhibitedView{Fingerprint: in.Fingerprint, Labels: cleanLabels(in.Labels),
			By: InhibitingView{Fingerprint: in.By, Labels: cleanLabels(in.ByLabels)}}
		if by, ok := b.d.Store.Group(in.ByGroup); ok && in.ByGroup != "" {
			v.By.Alert, v.By.Title = by.ID, cleanLine(b.titleIn(l, &by))
		}
		h.by = append(h.by, v)
	}
	h.inhibited = allInhibited(g)
	r := b.ruleOf(g, b.now())
	h.rule = &RuleRef{ID: r.ID, Name: r.Name}
	return h
}

// ruleLabels are the labels a notification rule is asked with: those the group's alerts share.
func ruleLabels(g *store.Group) map[string]string {
	labels := maps.Clone(g.Common)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, g.Labels)
	return labels
}

// ruleOf is the notification rule that decides for the group at now.
func (b *Bridge) ruleOf(g *store.Group, now time.Time) config.RuleInForce {
	return b.rt().Config.NotificationRule(g.Severity, ruleLabels(g), now)
}

// toldBy reports whether the group's notification rule tells the recipient with this open_id.
func (b *Bridge) toldBy(r config.RuleInForce, openID string) bool {
	return len(r.Recipients) == 0 || r.Tells(b.d.Config.OnCallByID[openID].Name)
}

// repeatDue reports whether people are to be told again of a firing group that nobody holds: its rule asks
// for repeats, the time since they were last told has passed, fewer notifications than the rule allows went
// out, and no other alert inhibits all of it. The caller has seen that no acknowledgement or silence holds it.
func (b *Bridge) repeatDue(g *store.Group, now time.Time) bool {
	if g.Quiet || g.NotifiedAt.IsZero() || allInhibited(g) {
		return false
	}
	r := b.ruleOf(g, now)
	if r.RepeatInterval <= 0 || r.MaxNotifications > 0 && 1+g.Repeats >= r.MaxNotifications {
		return false
	}
	last := g.NotifiedAt
	if g.RepeatedAt.After(last) {
		last = g.RepeatedAt
	}
	return now.Sub(last) >= r.RepeatInterval.D()
}

// repeat tells people again of a firing group, as its notification rule's repeat_interval asks: the
// recipients by the rule's own ways, as of a new alert but for the phone's turn, which is not put off, and
// the notification channels as a reminder. The caller holds b.mu and saves the group.
func (b *Bridge) repeat(g *store.Group) {
	g.Repeats++
	g.RepeatedAt = b.now()
	g.Telling = EventReminder
	b.transition(g, EventReminder)
	from := g.EscalatesFrom
	if from.IsZero() {
		from = g.NotifiedAt
	}
	b.tellAgain(g)
	g.EscalatesFrom = from
}

// rulePlaces are the places of places that the group's notification rule tells: the alert chat, and the
// recipients the rule names.
func (b *Bridge) rulePlaces(g *store.Group, places []cardPlace) []cardPlace {
	r := b.ruleOf(g, b.now())
	if len(r.Recipients) == 0 {
		return places
	}
	return slices.DeleteFunc(places, func(p cardPlace) bool { return p.to != "" && !r.Tells(p.name) })
}
