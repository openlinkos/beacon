package bridge

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// How far back from the moment the drill's monitor was judged down its checks are read. The moment comes
// from Beacon's own judgement of the monitor (or the rule engine), the only senders allowed to set the
// annotation; each location is judged by its failures since its last success in this window.
const exerciseRuleWindow = 3 * time.Minute

// exerciseSettle is how long after the drill is armed a probe may still check it without the drill's
// challenge: it fetches its settings, and with them the challenge, once a cycle.
const exerciseSettle = 2 * time.Minute

type exerciseQueries interface {
	QuerySamplesAt(context.Context, string, time.Time) ([]vm.Series, error)
}

func (b *Bridge) exerciseOrigin(ctx context.Context, id string, w alertmanager.Webhook) string {
	if w.Status != "firing" || b.d.Config.Gateway.ExerciseTarget == "" {
		return ""
	}
	member, ok := singleFiringAlert(w)
	if !ok || member.Fingerprint == "" || member.Labels["alertname"] != "ServiceDown" || member.Labels["service"] != "drill" {
		return ""
	}
	run, why := b.exerciseRun(ctx, id, member)
	if run == "" {
		// Say why the drill's incident is not marked as the rehearsal: an operator asks, and so does the
		// reference smoke test.
		b.d.Log.Info("the drill's alert is not marked as an exercise", "group", id, "why", why)
	}
	return run
}

// exerciseRun is the drill run that explains the firing drill alert member, or "" and why not.
func (b *Bridge) exerciseRun(ctx context.Context, id string, member alertmanager.Alert) (string, string) {
	at, err := strconv.ParseInt(member.Annotations[exercise.ActiveAtAnnotation], 10, 64)
	if err != nil || at <= 0 {
		return "", "no time the monitor was judged down"
	}
	active := time.UnixMilli(at)
	severity, domain := member.Labels["severity"], member.Labels["failure_domain"]
	if active.After(b.now()) || member.StartsAt.Before(active) || severity == "" || domain == "" {
		return "", "the alert's start, severity or failure domain does not fit"
	}
	if group, exists := b.d.Store.Group(id); exists && group.Firing() {
		return "", "the incident was already open"
	}
	vmq, ok := b.d.VM.(exerciseQueries)
	if !ok {
		return "", "no metrics store to read the checks from"
	}
	run, observations, err := b.d.Store.DrillEvidence()
	switch {
	case err != nil || run.ID == "":
		return "", "no drill run"
	case active.Before(run.Armed):
		return "", "judged down before the drill was armed"
	case len(observations) == 0:
		return "", "no probe reported the drill's receipt"
	}
	verifyCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	selector := `probe_success{job="probe",service="drill",severity=` + strconv.Quote(severity) +
		`,failure_domain=` + strconv.Quote(domain) + `}[3m]`
	samples, err := vmq.QuerySamplesAt(verifyCtx, selector, active)
	if err != nil {
		return "", "the checks could not be read: " + err.Error()
	}
	// Receipts count when recorded before the judgement: the rule engine's evaluation (active), or the
	// moment Beacon judged its own monitor, after the check that decided it and its receipt arrived.
	judged := active
	if ms, err := strconv.ParseInt(member.Annotations[exercise.JudgedAtAnnotation], 10, 64); err == nil {
		if t := time.UnixMilli(ms); !t.Before(active) && !t.After(b.now()) && t.Sub(active) <= exerciseRuleWindow {
			judged = t
		}
	}
	if why := exerciseQuorum(run, observations, samples, active, judged); why != "" {
		return "", why
	}
	return run.ID, ""
}

func singleFiringAlert(w alertmanager.Webhook) (alertmanager.Alert, bool) {
	var match alertmanager.Alert
	count := 0
	for _, member := range w.Alerts {
		if member.Status == "firing" {
			match = member
			count++
		}
	}
	return match, w.TruncatedAlerts == 0 && count == 1
}

// A continuing episode remains an exercise only while the same alert is firing. A second member
// or a replacement firing within the group may be a separate outage.
func sameExerciseAlert(g store.Group, w alertmanager.Webhook) bool {
	member, ok := singleFiringAlert(w)
	if !ok || member.Fingerprint == "" {
		return false
	}
	for _, old := range g.Alerts {
		anchor := old.Annotations[exercise.ActiveAtAnnotation]
		if old.Status == "firing" && old.Fingerprint == member.Fingerprint && old.StartsAt.Equal(member.StartsAt) &&
			anchor != "" && anchor == member.Annotations[exercise.ActiveAtAnnotation] {
			return true
		}
	}
	return false
}

type exercisePoint struct {
	location string
	target   exercise.Target
	sampled  int64
}

type exerciseLocation struct {
	region string
	points []exercisePoint
	ok     []bool // whether each point passed
}

// exerciseQuorum says why the checks do not prove the drill's failures were the rehearsal's, or "" when
// they do.
func exerciseQuorum(run exercise.Run, observations []exercise.Observation, samples []vm.Series, active, judged time.Time) string {
	from := active.Add(-exerciseRuleWindow)
	verified := make(map[exercisePoint]bool)
	for _, o := range observations {
		if o.Run == run.ID && o.Sampled.After(from) && !o.Sampled.Before(run.Armed) &&
			!o.Recorded.IsZero() && !o.Recorded.After(judged) {
			verified[exercisePoint{o.Location, o.Target, o.Sampled.UnixMilli()}] = true
		}
	}
	locations := make(map[string]*exerciseLocation)
	for _, series := range samples {
		id, region := series.Labels["location"], series.Labels["region"]
		if id == "" || region == "" || id != series.Labels["host"] || len(series.Points) == 0 {
			return "a check result without its location"
		}
		group := locations[id]
		if group == nil {
			group = &exerciseLocation{region: region}
			locations[id] = group
		}
		if group.region != region {
			return "a location in two regions"
		}
		labels := maps.Clone(series.Labels)
		for _, added := range []string{"__name__", "job", "instance", "location", "region", "network", "host"} {
			delete(labels, added)
		}
		target := exercise.Target{URL: series.Labels["instance"], Module: labels["module"], Assignment: exercise.Assignment(labels)}
		for _, point := range series.Points {
			if !point.T.After(from) || point.T.After(active) || (point.V != 0 && point.V != 1) {
				return "a check result outside the window"
			}
			group.points = append(group.points, exercisePoint{id, target, point.T.UnixMilli()})
			group.ok = append(group.ok, point.V == 1)
		}
	}
	// A location fails when its checks since its last success in the window all failed, and every one
	// of those failures is a verified exercise observation. Beacon judges a monitor down after a few
	// failures in a row, which may begin less than the window after the last success.
	failing := 0
	for _, group := range locations {
		idx := make([]int, len(group.points))
		for i := range idx {
			idx[i] = i
		}
		slices.SortFunc(idx, func(a, b int) int { return cmp.Compare(group.points[a].sampled, group.points[b].sampled) })
		var streak []exercisePoint
		for _, i := range idx {
			if group.ok[i] {
				streak = streak[:0]
				continue
			}
			streak = append(streak, group.points[i])
		}
		if len(streak) == 0 {
			continue
		}
		// Every failure needs its receipt, except at the streak's start a few made after the drill was
		// armed but before the probe fetched the drill's challenge with its settings.
		settled := run.Armed.Add(exerciseSettle).UnixMilli()
		receipted := false
		for _, point := range streak {
			switch {
			case verified[point]:
				receipted = true
			case !receipted && point.sampled >= run.Armed.UnixMilli() && point.sampled < settled:
			default:
				return fmt.Sprintf("a failure at %s from %s has no receipt (%d receipts for %d failures)", time.UnixMilli(point.sampled).UTC().Format(time.RFC3339Nano), point.location, len(verified), len(streak))
			}
		}
		if !receipted {
			return "no failure from " + streak[0].location + " has a receipt"
		}
		failing++
	}
	if failing < 2 || failing*2 < len(locations) {
		return fmt.Sprintf("%d of %d locations failed", failing, len(locations))
	}
	return ""
}
