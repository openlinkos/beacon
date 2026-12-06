package bridge

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/store"
)

// What REST and MCP read of alerts, in one place: the alert groups in a state, and one group with its
// evidence, timeline, silences and the outcomes of its resolved episodes.

// The states a list of alerts may ask for.
const (
	AlertsFiring         = "firing"
	AlertsUnacknowledged = "unacknowledged"
	AlertsSilenced       = "silenced"
	AlertsResolved       = "resolved"
	AlertsAll            = "all"
)

// AlertStates are the states a list may ask for.
var AlertStates = []string{AlertsFiring, AlertsUnacknowledged, AlertsSilenced, AlertsResolved, AlertsAll}

// AlertFilter chooses alert groups: by state (firing by default), severity, service (a monitor's id),
// a text in the title or the service, and those started since a time.
type AlertFilter struct {
	State, Severity, Service, Query string
	Since                           time.Time
	Limit                           int
}

// AlertList is the alert groups a filter chooses, the newest first, with the count of each state over
// the groups Beacon holds; with resolved, also a page of the retained history of resolved episodes.
type AlertList struct {
	Alerts  []GroupView    `json:"alerts"`
	Counts  map[string]int `json:"counts"`
	History *OutcomePage   `json:"history,omitempty"`
}

// ListAlerts lists the alert groups f chooses. The history of resolved episodes, when asked for, is
// paged with before (a cursor from the page before) and filtered by severity and since.
func (b *Bridge) ListAlerts(p store.Principal, f AlertFilter, before string) (AlertList, error) {
	if f.State == "" {
		f.State = AlertsFiring
	}
	if !slices.Contains(AlertStates, f.State) {
		return AlertList{}, fmt.Errorf("%w: state is one of %s", ErrBadInput, strings.Join(AlertStates, ", "))
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	now := b.now()
	out := AlertList{Alerts: []GroupView{}, Counts: map[string]int{}}
	for _, st := range AlertStates[:4] {
		out.Counts[st] = 0
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	for _, g := range b.Groups(false) {
		states := alertStates(g, now)
		for _, st := range states {
			out.Counts[st]++
		}
		switch {
		case f.State != AlertsAll && !slices.Contains(states, f.State),
			f.Severity != "" && g.Severity != f.Severity,
			f.Service != "" && g.Service != f.Service && g.Labels["monitor"] != f.Service,
			!f.Since.IsZero() && g.StartsAt.Before(f.Since),
			q != "" && !strings.Contains(strings.ToLower(g.Title+"\n"+g.Service), q):
			continue
		}
		if len(out.Alerts) < f.Limit {
			out.Alerts = append(out.Alerts, g)
		}
	}
	if f.State == AlertsResolved {
		since := ""
		if !f.Since.IsZero() {
			since = f.Since.UTC().Format(time.RFC3339)
		}
		page, err := b.IncidentOutcomesFor(p, OutcomeQuery{Before: before, Severity: f.Severity, Since: since, Limit: min(f.Limit, 200)})
		if err != nil {
			return AlertList{}, err
		}
		out.History = &page
	}
	return out, nil
}

// alertStates are the states a group is in: firing (and then unacknowledged or silenced) or resolved.
func alertStates(g GroupView, now time.Time) []string {
	if g.Status != "firing" {
		return []string{AlertsResolved}
	}
	out := []string{AlertsFiring}
	switch {
	case g.Silence != nil && g.Silence.Until.After(now):
		out = append(out, AlertsSilenced)
	case g.Ack == nil:
		out = append(out, AlertsUnacknowledged)
	}
	return out
}

// AlertDetail is one alert group with everything about it: the group, its evidence (each location's
// result and reason, related alerts, changes, what was done), its timeline, the silences that cover it
// and the outcomes of its resolved episodes.
type AlertDetail struct {
	Alert    GroupView               `json:"alert"`
	Evidence Evidence                `json:"evidence"`
	Timeline Timeline                `json:"timeline"`
	Silences []alertmanager.Silence  `json:"silences"`
	Outcomes []store.IncidentOutcome `json:"outcomes"`
}

// AlertDetail reads one alert group with its evidence and timeline over a window opening before (such
// as 30m, the default) its start, for whoever p is. The timeline is a page: cursor continues from the
// page before (its next).
func (b *Bridge) AlertDetail(ctx context.Context, p store.Principal, id, before, cursor string) (AlertDetail, error) {
	g, err := b.Group(id)
	if err != nil {
		return AlertDetail{}, err
	}
	out := AlertDetail{Alert: g, Silences: []alertmanager.Silence{}, Outcomes: []store.IncidentOutcome{}}
	if out.Evidence, err = b.EvidenceFor(ctx, p, id, before); err != nil {
		return AlertDetail{}, err
	}
	if out.Timeline, err = b.AlertTimelineFor(ctx, p, id, before, cursor, alertTimelinePage); err != nil {
		return AlertDetail{}, err
	}
	if ss, err := b.Silences(ctx); err == nil {
		for _, s := range ss {
			if silenceCovers(s, g.Labels) {
				out.Silences = append(out.Silences, s)
			}
		}
	}
	if page, err := b.IncidentOutcomesFor(p, OutcomeQuery{Group: id, Limit: 20}); err == nil {
		out.Outcomes = page.Outcomes
	}
	return out, nil
}

// silenceCovers reports whether every matcher of a silence matches the labels, as the router matches
// them.
func silenceCovers(s alertmanager.Silence, labels map[string]string) bool {
	for _, m := range s.Matchers {
		v := labels[m.Name]
		ok := v == m.Value
		if m.IsRegex {
			re, err := regexp.Compile("^(?:" + m.Value + ")$")
			ok = err == nil && re.MatchString(v)
		}
		if ok != m.IsEqual {
			return false
		}
	}
	return len(s.Matchers) > 0
}
