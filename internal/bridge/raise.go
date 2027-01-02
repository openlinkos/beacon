package bridge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// An alert that a person or an agent raises: what it saw, said to the people who handle alerts. It goes
// through the router like any alert (grouping, silences, notification rules, recipients), under the name of
// who raised it, and its text is text from outside Beacon wherever it is shown. It stands until who raised it,
// or whoever administers, ends it, or for as long as it was given.

const (
	raisedFor    = 4 * time.Hour // how long an alert stands when nothing is said
	maxRaisedFor = 7 * 24 * time.Hour
	minRaisedFor = time.Minute
	raisedLabels = 20 // labels on one alert, beside its name, severity and machine
	raisedHourly = 30 // alerts one raiser raises within an hour, those said anew aside
)

var (
	raisedNameRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
	raisedLabelRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

	// ErrNotRaised means that no alert the caller may end still stands under this name.
	ErrNotRaised = errors.New("you raised no alert of this name and these labels that still stands; whoever raised one ends it, or an owner")
	// ErrRaisedFull means the caller has as many alerts firing as one may.
	ErrRaisedFull = router.ErrSenderFull
	// ErrRaisedOften means the caller raised as many alerts within the hour as one may.
	ErrRaisedOften = fmt.Errorf("you raised %d alerts within the hour, as many as one may; raise one alert for what belongs together, and wait for the rest", raisedHourly)
)

// RaiseInput is an alert as it is raised, or, with Resolved, the one to end.
type RaiseInput struct {
	Name     string            `json:"name"`
	Severity string            `json:"severity,omitempty"` // critical, warning or info; warning when empty
	Summary  string            `json:"summary,omitempty"`
	Details  string            `json:"details,omitempty"`
	Machine  string            `json:"machine,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	For      string            `json:"for,omitempty"` // such as 30m, 4h or 2d
	Resolved bool              `json:"resolved,omitempty"`
}

// Raised is an alert after it was raised or ended.
type Raised struct {
	Status string `json:"status"` // firing or resolved
	// AlertID is the group it is in, which people are told of within the routing's group_wait and which can
	// be read from then on.
	AlertID  string            `json:"alert_id"`
	Name     string            `json:"name"`
	Severity string            `json:"severity"`
	Labels   map[string]string `json:"labels"`
	RaisedAt time.Time         `json:"raised_at"`
	EndsAt   time.Time         `json:"ends_at"`
	Ended    int               `json:"ended,omitempty"` // how many were ended
}

// raiser is who, as the router's sender. A token of its own is its name, as at the gateway. An agent
// ("person / agent") and a person are written as no token can be called, so that none ends or rewrites theirs.
func raiser(who Actor) string {
	if user, ok := strings.CutPrefix(who.Key, "user:"); ok {
		return "user:" + user
	}
	return who.Name
}

// raisedBy is who raised or sent g's alerts: a person, an agent or a token. Empty for Beacon's own and the rule
// engine's. Everything that tells people or agents of g says it, or what somebody wrote passes for what
// Beacon judged.
func raisedBy(g *store.Group) string {
	return cleanLine(strings.TrimPrefix(cmp.Or(g.Common[router.SenderLabel], g.Labels[router.SenderLabel]), "user:"))
}

// RaiseAlert raises an alert, says it anew, or ends it. The same name and labels are the same alert: raised
// again it keeps when it began and takes the new words, severity and end. Who raised it ends it, and so does
// whoever administers (store.Principal.Administers), who also ends Beacon's own about accounts and records.
func (b *Bridge) RaiseAlert(_ context.Context, who Actor, in RaiseInput) (Raised, error) {
	if in.Resolved && slices.Contains(config.OwnAlerts, in.Name) {
		return b.endOwn(who, in)
	}
	if b.d.Raise == nil {
		return Raised{}, errors.New("this Beacon has no router to raise an alert with")
	}
	labels, err := raisedLabelsOf(in)
	if err != nil {
		return Raised{}, err
	}
	b.raising.Lock()
	defer b.raising.Unlock()
	now := b.now().UTC()
	if in.Resolved {
		return b.endRaised(who, labels, now)
	}
	summary, details := cleanLine(in.Summary), clean(in.Details, maxLong, true)
	if summary == "" {
		return Raised{}, fmt.Errorf("%w: summary says in one line what is wrong", ErrBadInput)
	}
	stands := raisedFor
	if in.For != "" {
		if stands, err = standsFor(in.For); err != nil {
			return Raised{}, err
		}
	}
	severity := in.Severity
	switch severity {
	case "":
		severity = "warning"
	case "critical", "warning", "info":
	default:
		return Raised{}, fmt.Errorf("%w: severity is critical, warning or info", ErrBadInput)
	}

	sender := raiser(who)
	was := b.standing(sender, labels, true, now)
	labels["severity"] = severity
	a := store.RaisedAlert{Fingerprint: raisedPrint(sender, labels), Sender: sender, Labels: labels,
		Annotations: map[string]string{"summary": summary}, Raised: now, Until: now.Add(stands)}
	if details != "" {
		a.Annotations["description"] = details
	}
	said := slices.ContainsFunc(was, func(old store.RaisedAlert) bool { return old.Fingerprint == a.Fingerprint })
	hourly := raisedHourly
	if said {
		hourly = 0
	} else if b.d.Store.RaisedSince(sender, now.Add(-time.Hour)) >= raisedHourly { // before the router has it; the write below decides
		return Raised{}, ErrRaisedOften
	}
	var drop []string
	for _, old := range was {
		if old.Raised.Before(a.Raised) {
			a.Raised = old.Raised
		}
		if old.Fingerprint != a.Fingerprint {
			drop = append(drop, old.Fingerprint)
		}
	}
	key, err := b.d.Raise(sender, router.Postable{Labels: labels, Annotations: a.Annotations, StartsAt: a.Raised, EndsAt: a.Until})
	if err != nil {
		return Raised{}, err
	}
	id := GroupID(key)
	entry := store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Action: "raise_alert", Target: id, Run: who.Run, Reason: who.Reason,
		Detail: clean(fmt.Sprintf("%s, %s, until %s: %s", labels["alertname"], severity, a.Until.Format(time.RFC3339), summary), 500, false)}
	if err := b.d.Store.ChangeRaisedAlerts([]store.RaisedAlert{a}, hourly, drop, now, entry); err != nil {
		if !said { // it is on no record, so it is not raised
			_, _ = b.d.Raise(sender, router.Postable{Labels: labels, EndsAt: now})
		}
		if errors.Is(err, store.ErrRaisedOften) {
			err = ErrRaisedOften
		}
		return Raised{}, err
	}
	for _, old := range was { // another severity makes it another alert to the router
		if old.Fingerprint != a.Fingerprint {
			_, _ = b.d.Raise(sender, router.Postable{Labels: old.Labels, EndsAt: now})
		}
	}
	return Raised{Status: "firing", AlertID: id, Name: labels["alertname"], Severity: severity, Labels: shownLabels(sender, labels),
		RaisedAt: a.Raised, EndsAt: a.Until}, nil
}

// endRaised ends every alert who raised that has these labels or, where they raised none and administer,
// everyone's.
func (b *Bridge) endRaised(who Actor, labels map[string]string, now time.Time) (Raised, error) {
	own := raiser(who)
	was := b.standing(own, labels, false, now)
	if len(was) == 0 {
		if p, ok := b.caller(who); ok && p.Administers() {
			was = b.standing("", labels, false, now)
		}
	}
	if len(was) == 0 {
		return Raised{}, ErrNotRaised
	}
	var drop []string
	var entries []store.AuditEntry
	var last Raised
	for _, a := range was {
		key, err := b.d.Raise(a.Sender, router.Postable{Labels: a.Labels, EndsAt: now})
		if err != nil {
			return Raised{}, err
		}
		id := GroupID(key)
		drop = append(drop, a.Fingerprint)
		what := a.Labels["alertname"]
		if a.Sender != own {
			what += ", raised by " + strings.TrimPrefix(a.Sender, "user:")
		}
		entries = append(entries, store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Action: "end_alert", Target: id, Run: who.Run, Reason: who.Reason,
			Detail: clean(what+": "+a.Annotations["summary"], 500, false)})
		last = Raised{Status: "resolved", AlertID: id, Name: a.Labels["alertname"], Severity: a.Labels["severity"], Labels: shownLabels(a.Sender, a.Labels),
			RaisedAt: a.Raised, EndsAt: now, Ended: len(was)}
	}
	return last, b.d.Store.ChangeRaisedAlerts(nil, 0, drop, now, entries...)
}

// endOwn ends Beacon's own alerts of a name about accounts, records or a machine's security events that have
// these labels, for whoever administers; a machine named selects that machine's. Only those that a group has:
// people have been told of them.
func (b *Bridge) endOwn(who Actor, in RaiseInput) (Raised, error) {
	if p, ok := b.caller(who); !ok || !p.Administers() || b.d.EndOwn == nil {
		return Raised{}, ErrNotRaised
	}
	now := b.now().UTC()
	var out Raised
	for _, g := range b.d.Store.Groups() {
		for _, a := range g.Alerts {
			if a.Status != "firing" || !g.Firing() || sent(&g, a) || a.Labels["alertname"] != in.Name || !hasLabels(a.Labels, in.Labels) ||
				in.Machine != "" && a.Labels["machine"] != in.Machine {
				continue
			}
			ended, err := b.d.EndOwn(a.Labels)
			if err != nil {
				return Raised{}, err
			}
			if !ended {
				continue
			}
			if err := b.d.Store.Audit(store.AuditEntry{Time: now, Actor: who.Name, Via: who.Via, Action: "end_alert", Target: g.ID, Run: who.Run, Reason: who.Reason,
				Detail: clean(in.Name+": "+a.Annotations["summary"], 500, false)}); err != nil {
				return Raised{}, err
			}
			out = Raised{Status: "resolved", AlertID: g.ID, Name: in.Name, Severity: a.Labels["severity"], Labels: a.Labels, RaisedAt: a.StartsAt, EndsAt: now, Ended: out.Ended + 1}
		}
	}
	if out.Ended == 0 {
		return Raised{}, ErrNotRaised
	}
	return out, nil
}

func hasLabels(has, asked map[string]string) bool {
	for k, v := range asked {
		if has[k] != v {
			return false
		}
	}
	return true
}

// standing are the alerts sender raised, or anyone where it is "", that stand and have labels: these and no
// others with exactly, apart from the severity.
func (b *Bridge) standing(sender string, labels map[string]string, exactly bool, now time.Time) []store.RaisedAlert {
	return slices.DeleteFunc(b.d.Store.RaisedAlerts(now), func(a store.RaisedAlert) bool {
		if sender != "" && a.Sender != sender || exactly && len(a.Labels) != len(labels)+1 {
			return true
		}
		return !hasLabels(a.Labels, labels)
	})
}

// RestoreRaised gives the router the raised alerts that still stand, after a restart or as another instance
// takes the lead: the router keeps a sender's alert no longer than its resolve_timeout by itself.
func (b *Bridge) RestoreRaised() {
	if b.d.Raise == nil {
		return
	}
	b.raising.Lock()
	defer b.raising.Unlock()
	for _, a := range b.d.Store.RaisedAlerts(b.now()) {
		if _, err := b.d.Raise(a.Sender, router.Postable{Labels: a.Labels, Annotations: a.Annotations, StartsAt: a.Raised, EndsAt: a.Until}); err != nil {
			b.d.Log.Error("an alert that was raised could not be taken up again", "sender", a.Sender, "alertname", a.Labels["alertname"], "err", err)
		}
	}
}

func raisedPrint(sender string, labels map[string]string) string {
	return router.Fingerprint(shownLabels(sender, labels))
}

func shownLabels(sender string, labels map[string]string) map[string]string {
	out := maps.Clone(labels)
	out[router.SenderLabel] = sender
	return out
}

// raisedLabelsOf are the labels of the alert, its name and machine among them, without the severity.
func raisedLabelsOf(in RaiseInput) (map[string]string, error) {
	switch {
	case !raisedNameRe.MatchString(in.Name):
		return nil, fmt.Errorf("%w: name is one word of at most 64 letters, digits, dots, dashes and underscores that begins with a letter, such as UnusualCommands", ErrBadInput)
	case ownName(in.Name):
		return nil, fmt.Errorf("%w: %s is the name of an alert of Beacon's own; give yours another", ErrBadInput, in.Name)
	case in.Machine != "" && !store.MachineName.MatchString(in.Machine):
		return nil, fmt.Errorf("%w: machine is a machine's name, as list_machines gives it", ErrBadInput)
	case len(in.Labels) > raisedLabels:
		return nil, fmt.Errorf("%w: at most %d labels", ErrBadInput, raisedLabels)
	}
	out := map[string]string{"alertname": in.Name}
	for _, k := range slices.Sorted(maps.Keys(in.Labels)) {
		v := cleanLine(in.Labels[k])
		switch {
		case !raisedLabelRe.MatchString(k):
			return nil, fmt.Errorf("%w: a label's name is letters, digits and underscores", ErrBadInput)
		case monitor.ReservedLabel(k) || strings.EqualFold(k, "machine"):
			return nil, fmt.Errorf("%w: %s is not given as a label: name, severity and machine have fields of their own, and the others Beacon sets on what it judges itself", ErrBadInput, k)
		case v == "":
			continue
		}
		out[k] = v
	}
	if in.Machine != "" {
		out["machine"] = in.Machine
	}
	return out, nil
}

// ownName reports whether an alert of this name is one Beacon or its rules raise: a page or a notification
// rule that counts on the name must not take what somebody says for what Beacon judged.
func ownName(name string) bool {
	plain := func(s string) string {
		return strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "").Replace(s))
	}
	for own := range ownAlerts {
		if plain(own) == plain(name) {
			return true
		}
	}
	return false
}

func standsFor(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		n, err = strconv.Atoi(days)
		d = time.Duration(min(max(n, 0), 1000)) * 24 * time.Hour
	}
	if err != nil || d < minRaisedFor || d > maxRaisedFor {
		return 0, fmt.Errorf("%w: for is how long the alert stands unless you end it, between 1m and 7d, such as 30m, 4h or 2d", ErrBadInput)
	}
	return d, nil
}
