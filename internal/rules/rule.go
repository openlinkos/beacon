// Package rules has the alert rules Beacon evaluates itself: a Prometheus alerting rule (an expression
// with its comparison, for, keep_firing_for, labels and annotations) with what Nightingale adds to one
// (its own evaluation interval, the machines and machine groups it is about, the time it is effective,
// a no-data alert). The expressions are PromQL, evaluated by VictoriaMetrics (package vm); the alerts are
// posted to the router as Beacon's monitors post theirs, so that grouping, inhibition, silences,
// notification and self-healing are the same for both.
//
// The rules are kept with the rest of the configuration (package configdb): every change is a version
// with a history and can be reverted. The built-in rules (builtin.go) are in force without being stored;
// one that somebody changes is stored like any other, and removing that change brings the built-in back.
// A file of rules in Prometheus' format is read and written by file.go.
package rules

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The severities of an alert.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Severities are the severities a rule may have, the gravest first.
var Severities = []string{SeverityCritical, SeverityWarning, SeverityInfo}

// The limits of a rule.
const (
	DefaultInterval = 15 * time.Second
	MinInterval     = 5 * time.Second
	MaxInterval     = time.Hour
	MaxFor          = 30 * 24 * time.Hour
	DefaultNoData   = 5 * time.Minute
	maxExpr         = 8000
	maxText         = 2000
	maxName         = 100
	maxLabels       = 30
	maxMachines     = 500
)

// Rule is an alert rule. Several thresholds are several rules of one name, as in Prometheus: the critical
// one inhibits the warning of the same machine.
type Rule struct {
	ID      string `json:"id" yaml:"id"`
	Name    string `json:"name" yaml:"name"` // the alert's name (alertname)
	Enabled *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Expr is the PromQL expression with its comparison: each series it returns is an alert.
	Expr string `json:"expr" yaml:"expr"`
	// For is how long a series must keep meeting the expression before its alert fires, and KeepFiringFor
	// how long the alert goes on firing once the series no longer does.
	For           Duration `json:"for,omitzero" yaml:"for,omitempty"`
	KeepFiringFor Duration `json:"keep_firing_for,omitzero" yaml:"keep_firing_for,omitempty"`
	// Interval is the evaluation interval: 5 seconds to an hour, 15 seconds when left out.
	Interval    Duration          `json:"interval,omitzero" yaml:"interval,omitempty"`
	Severity    string            `json:"severity,omitempty" yaml:"severity,omitempty"`
	Labels      map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	Summary     string            `json:"summary,omitempty" yaml:"summary,omitempty"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	// Machines and Groups narrow the rule to the series whose host label is one of these machines or of
	// the machines in these machine groups (and the groups under them). Neither: every series.
	Machines []string `json:"machines,omitempty" yaml:"machines,omitempty"`
	Groups   []string `json:"groups,omitempty" yaml:"groups,omitempty"`
	// Effective is the time the rule is evaluated in; nil: always.
	Effective *Effective `json:"effective,omitempty" yaml:"effective,omitempty"`
	// NoData raises an alert when the metrics the expression names have no series; nil: none.
	NoData *NoData `json:"no_data,omitempty" yaml:"no_data,omitempty"`
	// NotifyAtOnce has the rule's alerts notified without the group wait.
	NotifyAtOnce bool `json:"notify_at_once,omitempty" yaml:"notify_at_once,omitempty"`
	// Builtin names the set a built-in rule came from (BuiltinHost); Beacon sets it, nobody else.
	Builtin string `json:"builtin,omitempty" yaml:"builtin,omitempty"`
}

// Effective is the time a rule is evaluated in: on Days (0 Sunday to 6 Saturday; none: every day), from
// From to To (HH:MM; neither: the whole day) in TimeZone (an IANA name; UTC when left out). A time that
// ends before it starts runs past midnight, and belongs to the day it starts on: Friday from 22:00 to
// 06:00 ends on Saturday morning.
type Effective struct {
	Days     []int  `json:"days,omitempty" yaml:"days,omitempty"`
	From     string `json:"from,omitempty" yaml:"from,omitempty"`
	To       string `json:"to,omitempty" yaml:"to,omitempty"`
	TimeZone string `json:"timezone,omitempty" yaml:"timezone,omitempty"`
}

// NoData is the no-data alert of a rule: raised with Severity (the rule's when left out) once the metrics
// its expression names have had no series for After (5 minutes when left out). A rule that names machines
// or groups has one such alert for each of those machines; any other has one.
type NoData struct {
	Severity string   `json:"severity,omitempty" yaml:"severity,omitempty"`
	After    Duration `json:"after,omitzero" yaml:"after,omitempty"`
}

var (
	idRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
	labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	machineRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	clockRe     = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
)

// ownLabels are the labels Beacon sets on a rule's alerts itself, which a rule's own labels cannot be.
var ownLabels = []string{"alertname", "severity", RuleLabel, "sender", NoDataLabel}

// RuleLabel is the label of an alert that names the rule it came from, by its id.
const RuleLabel = "rule"

// NoDataLabel is the label a no-data alert has, with the value true.
const NoDataLabel = "no_data"

// ValidID reports whether s may be a rule's id: lower case letters, digits, dots, underscores and dashes.
func ValidID(s string) bool { return idRe.MatchString(s) }

// On reports whether the rule is evaluated: enabled is true unless it says false.
func (r Rule) On() bool { return r.Enabled == nil || *r.Enabled }

// Every is the rule's evaluation interval.
func (r Rule) Every() time.Duration {
	if r.Interval <= 0 {
		return DefaultInterval
	}
	return r.Interval.D()
}

// Normalize trims the rule's texts and fills what was left out: enabled, the interval, the severity, the
// summary (the name) and the no-data alert's severity and wait.
func (r *Rule) Normalize() {
	r.ID, r.Name, r.Expr = strings.TrimSpace(r.ID), strings.TrimSpace(r.Name), strings.TrimSpace(r.Expr)
	r.Summary, r.Description = strings.TrimSpace(r.Summary), strings.TrimSpace(r.Description)
	r.Severity = strings.ToLower(strings.TrimSpace(r.Severity))
	if r.Enabled == nil {
		on := true
		r.Enabled = &on
	}
	if r.Interval == 0 {
		r.Interval = Duration(DefaultInterval)
	}
	if r.Severity == "" {
		r.Severity = SeverityWarning
	}
	if r.Summary == "" {
		r.Summary = r.Name
	}
	if len(r.Labels) == 0 {
		r.Labels = nil
	}
	r.Machines, r.Groups = list(r.Machines), list(r.Groups)
	if e := r.Effective; e != nil {
		e.From, e.To, e.TimeZone = strings.TrimSpace(e.From), strings.TrimSpace(e.To), strings.TrimSpace(e.TimeZone)
		e.Days = slices.Compact(slices.Sorted(slices.Values(e.Days)))
		if len(e.Days) == 0 || len(e.Days) == 7 {
			e.Days = nil
		}
		if e.TimeZone == "" {
			e.TimeZone = "UTC"
		}
		if e.Days == nil && e.From == "" && e.To == "" {
			r.Effective = nil
		}
	}
	if n := r.NoData; n != nil {
		n.Severity = strings.ToLower(strings.TrimSpace(n.Severity))
		if n.Severity == "" {
			n.Severity = r.Severity
		}
		if n.After == 0 {
			n.After = Duration(DefaultNoData)
		}
	}
}

// list is the names trimmed, sorted and each once; nil when there are none.
func list(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

func oneLine(s string, most int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

// Check says what is wrong with a normalised rule, everything at once; nil when nothing is. The
// expression is only scanned (Scan): VictoriaMetrics says whether it evaluates.
func (r Rule) Check() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !ValidID(r.ID) {
		bad("id %q: lower case letters, digits, dots, underscores and dashes, at most 100", r.ID)
	}
	if !oneLine(r.Name, maxName) {
		bad("name: the alert's name, one line of at most %d characters", maxName)
	}
	metrics, unnamed, err := Scan(r.Expr)
	switch {
	case r.Expr == "":
		bad("expr: a PromQL expression with its comparison, such as node_load1 > 4")
	case len(r.Expr) > maxExpr:
		bad("expr: at most %d bytes", maxExpr)
	case err != nil:
		bad("expr: %w", err)
	}
	if r.For < 0 || r.For.D() > MaxFor {
		bad("for: 0 to 30d")
	}
	if r.KeepFiringFor < 0 || r.KeepFiringFor.D() > MaxFor {
		bad("keep_firing_for: 0 to 30d")
	}
	if r.Interval.D() < MinInterval || r.Interval.D() > MaxInterval {
		bad("interval: 5s to 1h")
	}
	if !slices.Contains(Severities, r.Severity) {
		bad("severity: critical, warning or info")
	}
	if len(r.Labels) > maxLabels {
		bad("labels: at most %d", maxLabels)
	}
	for _, k := range slices.Sorted(maps.Keys(r.Labels)) {
		v := r.Labels[k]
		switch {
		case !labelNameRe.MatchString(k) || strings.HasPrefix(k, "__"):
			bad("label %q: a name of letters, digits and underscores that does not begin with a digit or two underscores", k)
		case slices.Contains(ownLabels, strings.ToLower(k)):
			bad("label %s: Beacon sets it itself", k)
		case !oneLine(v, 300):
			bad("label %s: a value on one line of at most 300 characters", k)
		default:
			if err := CheckTemplate(v); err != nil {
				bad("label %s: %w", k, err)
			}
		}
	}
	for what, t := range map[string]string{"summary": r.Summary, "description": r.Description} {
		switch {
		case len(t) > maxText || !utf8.ValidString(t):
			bad("%s: at most %d bytes of text", what, maxText)
		default:
			if err := CheckTemplate(t); err != nil {
				bad("%s: %w", what, err)
			}
		}
	}
	if len(r.Machines)+len(r.Groups) > maxMachines {
		bad("machines and groups: at most %d together", maxMachines)
	}
	for _, m := range r.Machines {
		if !machineRe.MatchString(m) {
			bad("machine %q: a machine's name", m)
		}
	}
	for _, g := range r.Groups {
		if !oneLine(g, 200) {
			bad("group %q: a machine group's id", g)
		}
	}
	if e := r.Effective; e != nil {
		if err := e.check(); err != nil {
			bad("effective: %w", err)
		}
	}
	if n := r.NoData; n != nil {
		switch {
		case !slices.Contains(Severities, n.Severity):
			bad("no_data.severity: critical, warning or info")
		case n.After.D() < r.Interval.D() || n.After.D() > MaxFor:
			bad("no_data.after: from the rule's interval to 30d")
		case err == nil && (len(metrics) == 0 || unnamed):
			bad("no_data: the expression must name every metric it reads by its name, since the alert is about those metrics having no series")
		}
	}
	return errors.Join(errs...)
}

func (e *Effective) check() error {
	for _, d := range e.Days {
		if d < 0 || d > 6 {
			return errors.New("days are 0 (Sunday) to 6 (Saturday)")
		}
	}
	switch {
	case (e.From == "") != (e.To == ""):
		return errors.New("give both from and to, or neither for the whole day")
	case e.From != "" && (!clockRe.MatchString(e.From) || !clockRe.MatchString(e.To)):
		return errors.New("from and to are times of day as HH:MM")
	case e.From != "" && e.From == e.To:
		return errors.New("from and to are the same time; leave both out for the whole day")
	}
	if _, err := time.LoadLocation(e.TimeZone); err != nil {
		return fmt.Errorf("timezone %q is not an IANA time zone such as Asia/Shanghai", e.TimeZone)
	}
	return nil
}

func minutes(clock string) int {
	m := clockRe.FindStringSubmatch(clock)
	if m == nil {
		return 0
	}
	return (int(m[1][0]-'0')*10+int(m[1][1]-'0'))*60 + int(m[2][0]-'0')*10 + int(m[2][1]-'0')
}

// At reports whether the time is effective at t. nil is always.
func (e *Effective) At(t time.Time) bool {
	if e == nil {
		return true
	}
	loc, err := time.LoadLocation(e.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	t = t.In(loc)
	day := func(d time.Weekday) bool { return len(e.Days) == 0 || slices.Contains(e.Days, int(d)) }
	if e.From == "" {
		return day(t.Weekday())
	}
	from, to, now := minutes(e.From), minutes(e.To), t.Hour()*60+t.Minute()
	if from < to {
		return day(t.Weekday()) && now >= from && now < to
	}
	// past midnight: the evening belongs to today, the morning to the day before
	if now >= from {
		return day(t.Weekday())
	}
	return now < to && day((t.Weekday()+6)%7)
}

// Hash says whether two rules would raise the same alerts from the same series: a change of it begins a
// rule's alerts anew.
func (r Rule) Hash() string {
	labels := make([]string, 0, len(r.Labels))
	for _, k := range slices.Sorted(maps.Keys(r.Labels)) {
		labels = append(labels, k+"="+r.Labels[k])
	}
	return strings.Join([]string{r.Name, r.Expr, r.Severity, strings.Join(labels, "\x01"), strings.Join(r.Machines, ","), strings.Join(r.Groups, ",")}, "\x00")
}
