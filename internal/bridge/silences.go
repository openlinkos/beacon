package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// Silences by matchers, as Alertmanager has them: every alert whose labels match all of a silence's matchers
// (=, !=, =~, !~) is kept from people while the silence lasts, those that fire and those to come.

// matcherSilencer and alertLister are what the router does beyond Silencer; a stand-in without them makes
// silences of equalities only, and knows no alerts but the stored groups'.
type matcherSilencer interface {
	SilenceMatching(ctx context.Context, matchers matcher.Set, start, end time.Time, createdBy, kind, comment string, recordOnly bool) (string, error)
}

type alertLister interface {
	Alerts() []alertmanager.AlertStatus
}

// The bounds of a silence by matchers. A person's, or an agent's made for one, lasts as long as they say, or
// until somebody ends it; it may start later, within SilenceAhead. A standalone token's mutes nothing, starts
// now and is recorded for 24 hours at most, as before.
const (
	SilenceAhead    = 366 * 24 * time.Hour
	maxSilenceNote  = 1000
	maxPreviewAlert = 200
)

// SilenceInput is a silence to make: its matchers, when it starts (zero: now) and how it ends: at EndsAt,
// after Duration from its start, or, with UntilEnded, when somebody ends it.
type SilenceInput struct {
	Matchers   matcher.Set
	StartsAt   time.Time
	EndsAt     time.Time
	Duration   time.Duration
	UntilEnded bool
	Comment    string
}

// checkMatchers refuses what no silence may have.
func checkMatchers(ms matcher.Set) error {
	switch {
	case len(ms) == 0:
		return fmt.Errorf("%w: a silence needs at least one matcher, such as alertname=ServiceDown", ErrBadInput)
	case len(ms) > maxMatchers:
		return fmt.Errorf("%w: a silence has at most %d matchers", ErrBadInput, maxMatchers)
	case ms.MatchesEmpty():
		return fmt.Errorf("%w: %s", ErrBadInput, router.ErrMatchesAll.Error())
	}
	for _, m := range ms {
		if cleanLine(m.Value) != m.Value {
			return fmt.Errorf("%w: the value of %s is one line without control characters", ErrBadInput, m.Name)
		}
	}
	return nil
}

// SilenceMatchers makes a silence by matchers, as POST /api/v1/silences and `beacon silence create -matchers`
// do. A firing group every alert of which it covers is marked silenced at once when the silence has begun,
// and when it begins otherwise (adoptSilences).
func (b *Bridge) SilenceMatchers(ctx context.Context, in SilenceInput, who Actor) (alertmanager.Silence, error) {
	comment := strings.TrimSpace(in.Comment)
	if comment == "" {
		return alertmanager.Silence{}, fmt.Errorf("%w: say why in the comment", ErrBadInput)
	}
	if len(comment) > maxSilenceNote {
		return alertmanager.Silence{}, fmt.Errorf("%w: the comment has at most %d bytes", ErrBadInput, maxSilenceNote)
	}
	if err := checkMatchers(in.Matchers); err != nil {
		return alertmanager.Silence{}, err
	}
	mutes := pausesPeople(who)
	b.mu.Lock()
	defer b.release(ctx)
	now := b.now()
	start, later := now, false
	if in.StartsAt.After(now) {
		start, later = in.StartsAt, true
	}
	set := 0
	for _, is := range []bool{in.UntilEnded, in.Duration != 0, !in.EndsAt.IsZero()} {
		if is {
			set++
		}
	}
	var end time.Time
	switch {
	case set != 1:
		return alertmanager.Silence{}, fmt.Errorf("%w: say how the silence ends with one of duration, ends_at and until_ended", ErrBadInput)
	case in.UntilEnded:
		end = store.SilenceNoEnd
	case in.Duration != 0:
		end = start.Add(in.Duration)
	default:
		end = in.EndsAt
	}
	switch {
	case !end.After(start) || end.After(store.SilenceNoEnd):
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence ends after it starts, and after now", ErrBadInput)
	case start.Sub(now) > SilenceAhead:
		return alertmanager.Silence{}, fmt.Errorf("%w: a silence starts within 366 days", ErrBadInput)
	case !mutes && (later || in.UntilEnded || end.Sub(start) > maxSilence):
		return alertmanager.Silence{}, fmt.Errorf("%w: a standalone token's silence is only recorded: it starts now and lasts between 1 second and 24 hours", ErrBadInput)
	}
	var id string
	var err error
	if am, ok := b.d.AM.(matcherSilencer); ok {
		id, err = am.SilenceMatching(ctx, in.Matchers, start, end, who.Name, actorKind(who), comment, !mutes)
	} else {
		labels := map[string]string{}
		for _, m := range in.Matchers {
			if m.Op != matcher.Equal {
				return alertmanager.Silence{}, fmt.Errorf("%w: only matchers of the form label=value are taken here", ErrBadInput)
			}
			labels[m.Name] = m.Value
		}
		id, err = b.createSilence(ctx, labels, start, end, who, comment, "", mutes)
	}
	if err != nil {
		if errors.Is(err, router.ErrMatchesAll) {
			return alertmanager.Silence{}, fmt.Errorf("%w: %s", ErrBadInput, err.Error())
		}
		return alertmanager.Silence{}, err
	}
	s := alertmanager.Silence{ID: id, StartsAt: start, EndsAt: end, CreatedBy: who.Name, Comment: comment, UntilEnded: in.UntilEnded, RecordOnly: !mutes}
	for _, m := range in.Matchers {
		s.Matchers = append(s.Matchers, alertmanager.Matcher{Name: m.Name, Value: m.Value, IsRegex: m.IsRegex(), IsEqual: m.IsEqual()})
	}
	s.Status.State = "active"
	if later {
		s.Status.State = "pending"
	} else {
		for _, g := range b.d.Store.Groups() {
			if !g.Firing() || !everyAlertMatches(&g, in.Matchers) {
				continue
			}
			b.markSilence(&g, store.Silence{ID: id, By: who.Name, Until: end}, who)
			recordParticipation(&g, who, "silence", now)
			b.showCard(&g)
			_ = b.d.Store.PutGroup(g)
		}
	}
	covers := b.covered(in.Matchers)
	s.Covers = &covers
	text := auditMatchers(in.Matchers)
	var detail, said string
	switch {
	case later && in.UntilEnded:
		detail = "from " + start.UTC().Format(time.RFC3339) + " until ended: " + comment
		said = b.t("%s silenced \"%s\" from %s via %s: %s", who.Name, text, b.clock(start), b.viaName(who.Via), comment)
	case later:
		detail = "from " + start.UTC().Format(time.RFC3339) + " to " + end.UTC().Format(time.RFC3339) + ": " + comment
		said = b.t("%s silenced \"%s\" from %s to %s via %s: %s", who.Name, text, b.clock(start), b.clock(end), b.viaName(who.Via), comment)
	case in.UntilEnded:
		detail = "until ended: " + comment
		said = b.t("%s silenced \"%s\" until ended via %s: %s", who.Name, text, b.viaName(who.Via), comment)
	default:
		detail = end.Sub(start).String() + ": " + comment
		said = b.t("%s silenced \"%s\" for %s via %s: %s", who.Name, text, b.dur(end.Sub(start)), b.viaName(who.Via), comment)
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "silence", Target: text, Detail: detail})
	b.echo(ctx, said)
	return s, nil
}

// auditMatchers writes matchers as the audit log names a silence: label=value for equalities, as before, and
// Alertmanager's form for the others.
func auditMatchers(ms matcher.Set) string {
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		if m.Op == matcher.Equal {
			parts = append(parts, m.Name+"="+m.Value)
		} else {
			parts = append(parts, m.String())
		}
	}
	return strings.Join(parts, ",")
}

// everyAlertMatches reports whether each firing alert of the group matches all of ms; a group without
// alerts of its own is judged by its common labels.
func everyAlertMatches(g *store.Group, ms matcher.Set) bool {
	seen := false
	for _, a := range g.Alerts {
		if a.Status != "firing" {
			continue
		}
		if seen = true; !ms.Matches(a.Labels) {
			return false
		}
	}
	return seen || ms.Matches(g.Common)
}

// firingAlerts are the alerts that fire now with what mutes each: the router's, which knows those nobody is
// told of too, and those of the stored groups where the router holds none (an instance that does not lead).
func (b *Bridge) firingAlerts() []alertmanager.AlertStatus {
	var out []alertmanager.AlertStatus
	seen := map[string]bool{}
	if l, ok := b.d.AM.(alertLister); ok {
		out = l.Alerts()
		for _, a := range out {
			seen[a.Fingerprint] = true
		}
	}
	for _, g := range b.d.Store.Groups() {
		if !g.Firing() {
			continue
		}
		for _, a := range g.Alerts {
			if a.Status != "firing" || seen[a.Fingerprint] || a.Fingerprint == "" {
				continue
			}
			seen[a.Fingerprint] = true
			labels := a.Labels
			if len(labels) == 0 {
				labels = g.Labels // a record that kept only what its alerts share
			}
			st := alertmanager.AlertStatus{Alert: alertmanager.Alert{Status: "firing", Labels: labels, Annotations: a.Annotations, StartsAt: a.StartsAt, Fingerprint: a.Fingerprint},
				GroupKey: g.Key, State: "active", SilencedBy: []string{}, InhibitedBy: []string{}}
			if i := slices.IndexFunc(g.Inhibited, func(in store.Inhibited) bool { return in.Fingerprint == a.Fingerprint }); i >= 0 {
				st.State, st.InhibitedBy = "suppressed", []string{g.Inhibited[i].By}
			}
			out = append(out, st)
		}
	}
	return out
}

// covered is how many firing alerts match all of ms.
func (b *Bridge) covered(ms matcher.Set) int {
	n := 0
	for _, a := range b.firingAlerts() {
		if ms.Matches(a.Labels) {
			n++
		}
	}
	return n
}

// SilencePreview is what a set of matchers covers now: the firing alerts, the first maxPreviewAlert of Total.
type SilencePreview struct {
	Matchers  []string         `json:"matchers"`
	Total     int              `json:"total"`
	Alerts    []PreviewedAlert `json:"alerts"`
	Untrusted Untrusted        `json:"untrusted"`
}

// PreviewedAlert is one firing alert a silence would cover: its labels, the alert group it is in (Alert, as
// GET /alerts/{id} takes it; empty while the group waits to be told of), and what mutes it already.
type PreviewedAlert struct {
	Fingerprint string            `json:"fingerprint"`
	Labels      map[string]string `json:"labels"`
	Summary     string            `json:"summary,omitempty"`
	StartsAt    time.Time         `json:"starts_at"`
	Alert       string            `json:"alert,omitempty"`
	State       string            `json:"state"` // active, or suppressed by a silence or another alert
	SilencedBy  []string          `json:"silenced_by"`
	InhibitedBy []string          `json:"inhibited_by"`
}

// PreviewSilence answers the firing alerts that a silence with these matchers would cover. It makes nothing.
func (b *Bridge) PreviewSilence(ms matcher.Set) (SilencePreview, error) {
	if err := checkMatchers(ms); err != nil {
		return SilencePreview{}, err
	}
	out := SilencePreview{Matchers: ms.Strings(), Alerts: []PreviewedAlert{},
		Untrusted: untrusted("alerts[].labels", "alerts[].summary")}
	all := b.firingAlerts()
	sort.Slice(all, func(i, j int) bool { return all[i].StartsAt.After(all[j].StartsAt) })
	for _, a := range all {
		if !ms.Matches(a.Labels) {
			continue
		}
		out.Total++
		if len(out.Alerts) >= maxPreviewAlert {
			continue
		}
		p := PreviewedAlert{Fingerprint: a.Fingerprint, Labels: cleanLabels(a.Labels), Summary: cleanLine(a.Annotations["summary"]), StartsAt: a.StartsAt,
			State: a.State, SilencedBy: a.SilencedBy, InhibitedBy: a.InhibitedBy}
		if id := GroupID(a.GroupKey); a.GroupKey != "" {
			if _, ok := b.d.Store.Group(id); ok {
				p.Alert = id
			}
		}
		out.Alerts = append(out.Alerts, p)
	}
	return out, nil
}

// adoptSilence marks a firing group that no silence holds, and that a silence which began since covers
// wholly, as making a silence that starts now does: escalation pauses and a phone that rings is cancelled.
// It reports whether the group changed. The caller holds b.mu and saves it.
func (b *Bridge) adoptSilence(g *store.Group, silences []store.SilenceRecord, now time.Time) bool {
	if g.Quiet || g.Silence.Pauses(now) {
		return false
	}
	var by *store.SilenceRecord
	for _, s := range silences {
		if s.RecordOnly || now.Before(s.StartsAt) || !now.Before(s.EndsAt) || !coversAll(s, g) {
			continue
		}
		if by == nil || s.EndsAt.After(by.EndsAt) {
			by = &s
		}
	}
	if by == nil {
		return false
	}
	g.Silence = groupSilence(*by)
	b.queuePushoverCancellation(g)
	if !g.Ack.StopsEscalation() {
		g.Pushed, g.Receipt, g.ReceiptAt = time.Time{}, "", time.Time{}
		g.ReceiptRouteID, g.ReceiptExpiresAt = "", time.Time{}
	}
	b.showCard(g)
	return true
}
