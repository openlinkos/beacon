package bridge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/store"
)

// What REST and MCP read of alerts, in one place: the alert groups in a state, and one group with its
// evidence, its record, silences and the outcomes of its resolved episodes.

// The states a list of alerts may ask for.
const (
	AlertsFiring         = "firing"
	AlertsUnacknowledged = "unacknowledged"
	AlertsSilenced       = "silenced"
	AlertsInhibited      = "inhibited"
	AlertsResolved       = "resolved"
	AlertsAll            = "all"
)

// AlertStates are the states a list may ask for.
var AlertStates = []string{AlertsFiring, AlertsUnacknowledged, AlertsSilenced, AlertsInhibited, AlertsResolved, AlertsAll}

// AlertFilter chooses alert groups: by state (firing by default), severity, service (a monitor's id), the
// alert name (Name, the alertname label), the machine they are about, a text in the title or the service, and
// those started since a time.
type AlertFilter struct {
	State, Severity, Service, Name, Machine, Query string
	Since                                          time.Time
	Limit                                          int
}

// AlertList is the alert groups a filter chooses, the newest first, with the count of each state over
// the groups Beacon holds; with resolved, also a page of the retained history of resolved episodes.
// ByService and ByName count the groups the filter chooses by their service and by their alert name, each
// without the filter on itself, so that either is a filter to press: the most first, 50 at most.
type AlertList struct {
	Alerts    []GroupView    `json:"alerts"`
	Counts    map[string]int `json:"counts"`
	ByService []AlertCount   `json:"by_service"`
	ByName    []AlertCount   `json:"by_name"`
	History   *OutcomePage   `json:"history,omitempty"`
}

// AlertCount is how many alert groups have a value: a service, or an alert name.
type AlertCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// maxAlertCounts is how many services, and alert names, a list counts.
const maxAlertCounts = 50

func alertCounts(m map[string]int) []AlertCount {
	out := make([]AlertCount, 0, len(m))
	for v, n := range m {
		out = append(out, AlertCount{v, n})
	}
	slices.SortFunc(out, func(a, b AlertCount) int { return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Value, b.Value)) })
	return out[:min(len(out), maxAlertCounts)]
}

// ListAlerts lists the alert groups f chooses. The history of resolved episodes, when asked for, is
// paged with before (a cursor from the page before) and filtered by severity, machine and since. Each alert
// names the machines it is about, of those p reaches.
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
	for _, st := range AlertStates[:len(AlertStates)-1] {
		out.Counts[st] = 0
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	services, names := map[string]int{}, map[string]int{}
	for _, group := range b.d.Store.Groups() {
		g := b.view(p.Lang, &group)
		states := alertStates(g, now)
		for _, st := range states {
			out.Counts[st]++
		}
		switch {
		case f.State != AlertsAll && !slices.Contains(states, f.State),
			f.Severity != "" && g.Severity != f.Severity,
			!f.Since.IsZero() && g.StartsAt.Before(f.Since),
			q != "" && !strings.Contains(strings.ToLower(g.Title+"\n"+g.Service+"\n"+g.Annotations["summary"]), q):
			continue
		}
		g.Machines, g.About = reached(p, b.alertMachines(&group)), b.aboutOf(p, &group)
		if f.Machine != "" && !slices.Contains(g.Machines, f.Machine) {
			continue
		}
		ofService := f.Service == "" || g.Service == f.Service || g.Labels["monitor"] == f.Service
		ofName := f.Name == "" || g.Name == f.Name
		if ofName && g.Service != "" {
			services[g.Service]++
		}
		if ofService && g.Name != "" {
			names[g.Name]++
		}
		if ofService && ofName && len(out.Alerts) < f.Limit {
			out.Alerts = append(out.Alerts, g)
		}
	}
	out.ByService, out.ByName = alertCounts(services), alertCounts(names)
	if f.State == AlertsResolved {
		since := ""
		if !f.Since.IsZero() {
			since = f.Since.UTC().Format(time.RFC3339)
		}
		page, err := b.IncidentOutcomesFor(p, OutcomeQuery{Before: before, Severity: f.Severity, Machine: f.Machine, Since: since, Limit: min(f.Limit, 200)})
		if err != nil {
			return AlertList{}, err
		}
		out.History = &page
	}
	return out, nil
}

// reached are the machines of names that p reaches, never nil.
func reached(p store.Principal, names []string) []string {
	out := []string{}
	for _, name := range names {
		if !p.NoMachines() && p.Reaches(name) {
			out = append(out, name)
		}
	}
	return out
}

// alertStates are the states a group is in: firing (and then unacknowledged, silenced or inhibited) or
// resolved. One that other alerts inhibit waits for nobody to take it.
func alertStates(g GroupView, now time.Time) []string {
	if g.Status != "firing" {
		return []string{AlertsResolved}
	}
	out := []string{AlertsFiring}
	switch {
	case g.Silence != nil && g.Silence.Until.After(now):
		out = append(out, AlertsSilenced)
	case g.Inhibited:
		out = append(out, AlertsInhibited)
	case g.Ack == nil:
		out = append(out, AlertsUnacknowledged)
	}
	return out
}

// AlertDetail is one alert group with everything about it: the group, its evidence (each location's
// result and reason, related alerts, the changes made before it started, what was done), its own record
// (alert_record.go), the silences that cover it and the outcomes of its resolved episodes.
type AlertDetail struct {
	Alert    GroupView `json:"alert"`
	Evidence Evidence  `json:"evidence"`
	// Record is what happened to the alert itself, the oldest event first; RecordTruncated says that it has
	// more, of which these are the latest (LatestOfRecord).
	Record          []Event                 `json:"record"`
	RecordTruncated bool                    `json:"record_truncated,omitempty"`
	Silences        []alertmanager.Silence  `json:"silences"`
	Outcomes        []store.IncidentOutcome `json:"outcomes"`
	// Machines are the enrolled machines its alerts are about, those the reader reaches: where a healing rule
	// for the alert's machine runs, and where one runs a job from the alert.
	Machines []string `json:"machines"`
	// MonitorDescription is what whoever made the monitor wrote about it. LastNote is the last note left on
	// the alert before this incident: what helped then.
	MonitorDescription string       `json:"monitor_description,omitempty"`
	LastNote           *EarlierNote `json:"last_note,omitempty"`
	Untrusted          Untrusted    `json:"untrusted"` // of the fields here; the evidence lists its own
	// Notifications are the latest rows of the record of notifications of the current episode, the newest
	// first, and NotificationsBefore the cursor to the rest (NotificationRecords).
	Notifications       []store.NotificationRecord `json:"notifications"`
	NotificationsBefore string                     `json:"notifications_before,omitempty"`
}

// AlertDetail reads one alert group with its record, and its evidence over a window opening before (such as
// 30m, the default) its start, for whoever p is.
func (b *Bridge) AlertDetail(ctx context.Context, p store.Principal, id, before string) (AlertDetail, error) {
	group, ok := b.d.Store.Group(id)
	if !ok {
		return AlertDetail{}, ErrNotFound
	}
	var err error
	g := b.view(p.Lang, &group)
	g.About = b.aboutOf(p, &group)
	out := AlertDetail{Alert: g, Machines: b.reachedAlertMachines(p, id), Silences: []alertmanager.Silence{}, Outcomes: []store.IncidentOutcome{}}
	if out.Evidence, err = b.EvidenceFor(ctx, p, id, before); err != nil {
		return AlertDetail{}, err
	}
	out.Record, out.RecordTruncated = LatestOfRecord(b.record(&group))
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
	if b.d.MonitorDescription != nil && g.Service != "" {
		out.MonitorDescription = clean(b.d.MonitorDescription(g.Service), maxNote, true)
	}
	out.LastNote = b.lastNote(g, out.Outcomes)
	out.Untrusted = untrusted("alert.title", "alert.description", "alert.annotations", "alert.labels", "alert.name", "alert.inhibited_by[].labels", "alert.inhibited_by[].by.labels",
		"alert.inhibited_by[].by.title", "alert.ack.note", "alert.notes[].text", "monitor_description",
		"last_note.by", "last_note.text", "silences[].comment", "outcomes[].title", "notifications[].error",
		"record[].by", "record[].text", "record[].reason", "record[].service", "record[].summary",
		"record[].probes[].instance", "record[].probes[].module", "record[].probes[].reason")
	told, err := b.NotificationRecords(id, g.Episode, "", 0)
	if err != nil {
		return AlertDetail{}, err
	}
	out.Notifications, out.NotificationsBefore = told.Notifications, told.Before
	return out, nil
}

// EarlierNote is a note left on an alert in an earlier incident, with that incident: Episode is empty when
// Beacon no longer keeps it.
type EarlierNote struct {
	By         string    `json:"by"`
	Via        string    `json:"via"`
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
	Episode    string    `json:"episode,omitempty"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	ResolvedAt time.Time `json:"resolved_at,omitzero"`
}

// lastNote is the last note the audit log has of the alert group g before those of its present incident, which
// is one of outcomes (the newest first) unless it is no longer kept.
func (b *Bridge) lastNote(g GroupView, outcomes []store.IncidentOutcome) *EarlierNote {
	f := store.AuditFilter{Action: "add_note", Target: g.ID, Limit: 1}
	if len(g.Notes) > 0 {
		f.To = g.Notes[0].At.Add(-time.Nanosecond)
	}
	es, _, err := b.d.Store.AuditQuery(f)
	if err != nil {
		b.d.Log.Error("read the alert's earlier notes", "group", g.ID, "err", err)
	}
	if len(es) == 0 {
		return nil
	}
	n := &EarlierNote{By: cleanLine(es[0].Actor), Via: es[0].Via, At: es[0].Time, Text: clean(es[0].Detail, maxNote, true)}
	for _, o := range outcomes {
		if episode := o.Episode(); episode != g.Episode && !o.Started.After(n.At) {
			n.Episode, n.StartedAt, n.ResolvedAt = episode, o.Started, o.Resolved
			break
		}
	}
	return n
}

// silenceCovers reports whether every matcher of a silence matches the labels, as the router matches
// them.
func silenceCovers(s alertmanager.Silence, labels map[string]string) bool {
	return len(s.Matchers) > 0 && !slices.ContainsFunc(s.Matchers, func(m alertmanager.Matcher) bool {
		return !store.Matcher(m).Matches(labels[m.Name])
	})
}
