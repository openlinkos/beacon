package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/matcher"
)

// Notification rules say who is told of which alerts, and how often while one fires. The first rule an alert
// matches decides; an alert that matches none has the default rule, which is what the settings had before
// there were rules: every recipient (feishu.on_call), with DefaultNotification for its repeats. How an alert
// goes out, by severity (escalation), and how long an acknowledgement holds (ack_ttl) are the same under
// every rule.

// NotificationRule is one rule: the alerts it applies to (their severities, their labels, and the times of
// the week), the recipients told of them, and the repeats.
type NotificationRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
	// Severities are the severities it applies to; none is all.
	Severities []string `json:"severities,omitempty"`
	// Labels are matchers as Alertmanager writes them (service="shop", env=~"prod|stage"), all of which the
	// alert's labels must match; none matches every alert.
	Labels []string `json:"labels,omitempty"`
	// Times are the times of the week it applies in, in Timezone (the settings' when empty); none is always.
	Times    []TimeRange `json:"times,omitempty"`
	Timezone string      `json:"timezone,omitempty"`
	// Recipients are the recipients told, by their names among feishu.on_call; none is all of them. Who may act
	// on an alert in the chat stays every recipient.
	Recipients []string `json:"recipients,omitempty"`
	Repeat
}

// Repeat is how people are told again of an alert that still fires and that nobody has acknowledged or
// silenced: every RepeatInterval after they were last told (0: not again), until MaxNotifications
// notifications went out in the incident, the first one counted (0: without a limit).
type Repeat struct {
	RepeatInterval   Duration `json:"repeat_interval,omitempty"`
	MaxNotifications int      `json:"max_notifications,omitempty"`
}

// TimeRange is a part of the week: on Days (mon to sun; none is every day) from From to To, each HH:MM. A
// To that is not after From ends on the next day: 22:00 to 06:00 on fri is Friday night.
type TimeRange struct {
	Days []string `json:"days,omitempty"`
	From string   `json:"from"`
	To   string   `json:"to"`
}

// Weekdays are the days a TimeRange names, Monday first.
var Weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// The bounds of the notification rules.
const (
	MaxNotificationRules = 50
	MinRepeatInterval    = time.Minute
	MaxRepeatInterval    = 7 * 24 * time.Hour
	MaxMaxNotifications  = 1000
	MaxRuleMatchers      = 20
	// DefaultRuleID names the default rule where rules are named by their id.
	DefaultRuleID = "default"
)

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$|^24:00$`)

// notificationRule is a rule ready to be asked.
type notificationRule struct {
	labels matcher.Set
	loc    *time.Location
	times  []timeRange
}

type timeRange struct {
	days     [7]bool // by time.Weekday
	from, to int     // minutes of the day
}

func minutes(clock string) int {
	var h, m int
	_, _ = fmt.Sscanf(clock, "%d:%d", &h, &m)
	return h*60 + m
}

// in reports whether t, in the rule's time zone, is within the range.
func (r timeRange) in(t time.Time) bool {
	day, at := t.Weekday(), t.Hour()*60+t.Minute()
	if r.to > r.from {
		return r.days[day] && at >= r.from && at < r.to
	}
	// past midnight: the evening of a day it names, or the morning after one
	return r.days[day] && at >= r.from || r.days[(day+6)%7] && at < r.to
}

func newID(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// notificationDefaults gives each rule without an id one, and trims what people typed.
func (c *Config) notificationDefaults() {
	if c.NotificationRules == nil {
		c.NotificationRules = []NotificationRule{}
	}
	taken := map[string]bool{DefaultRuleID: true}
	for i := range c.NotificationRules {
		r := &c.NotificationRules[i]
		r.ID, r.Name = strings.TrimSpace(r.ID), strings.TrimSpace(r.Name)
		taken[r.ID] = true
	}
	for i := range c.NotificationRules {
		for r := &c.NotificationRules[i]; r.ID == ""; {
			if id := newID("nr-"); !taken[id] {
				r.ID, taken[id] = id, true
			}
		}
	}
}

var ruleIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// validateNotifications checks the notification rules and prepares them to be asked.
func (c *Config) validateNotifications() (errs []error) {
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	checkRepeat := func(what string, r Repeat) {
		if d := r.RepeatInterval.D(); d != 0 && (d < MinRepeatInterval || d > MaxRepeatInterval) {
			bad("%s.repeat_interval is 0 (people are not told again) or between 1m and 168h", what)
		}
		if r.MaxNotifications < 0 || r.MaxNotifications > MaxMaxNotifications {
			bad("%s.max_notifications is between 0 (no limit) and %d", what, MaxMaxNotifications)
		}
	}
	checkRepeat("notification_default", c.DefaultNotification)
	if len(c.NotificationRules) > MaxNotificationRules {
		bad("notification_rules: at most %d rules", MaxNotificationRules)
	}
	names, ids := map[string]bool{}, map[string]bool{}
	c.notificationRules = make([]notificationRule, len(c.NotificationRules))
	for i, r := range c.NotificationRules {
		what := fmt.Sprintf("notification_rules[%d]", i)
		switch {
		case r.Name == "":
			bad("%s needs a name", what)
		case len(r.Name) > 64 || strings.ContainsAny(r.Name, "\r\n\t"):
			bad("%s.name is one line of at most 64 bytes", what)
		case names[r.Name]:
			bad("%s.name: another rule is called %q", what, r.Name)
		}
		names[r.Name] = true
		if !ruleIDRe.MatchString(r.ID) || r.ID == DefaultRuleID || ids[r.ID] {
			bad("%s.id %q is not an id of its own (lower-case letters, digits and -; default is the default rule's)", what, r.ID)
		}
		ids[r.ID] = true
		for _, s := range r.Severities {
			if !slices.Contains(Severities, s) {
				bad("%s.severities: %q is not a severity (%s)", what, s, strings.Join(Severities, ", "))
			}
		}
		if len(r.Labels) > MaxRuleMatchers {
			bad("%s.labels: at most %d matchers", what, MaxRuleMatchers)
		}
		set, err := matcher.ParseAll(r.Labels)
		if err != nil {
			bad("%s.labels: %v", what, err)
		}
		ready := notificationRule{labels: set, loc: c.Location}
		if r.Timezone != "" {
			if ready.loc, err = time.LoadLocation(r.Timezone); err != nil {
				bad("%s.timezone %q is not a time zone such as Asia/Shanghai", what, r.Timezone)
			}
		}
		if ready.loc == nil {
			ready.loc = time.UTC
		}
		for j, tr := range r.Times {
			if !clockRe.MatchString(tr.From) || !clockRe.MatchString(tr.To) || tr.From == "24:00" {
				bad("%s.times[%d]: from and to are times of the day such as 09:00 and 18:30 (to may be 24:00)", what, j)
				continue
			}
			x := timeRange{from: minutes(tr.From), to: minutes(tr.To)}
			for _, d := range tr.Days {
				k := slices.Index(Weekdays, d)
				if k < 0 {
					bad("%s.times[%d].days: %q is not one of %s", what, j, d, strings.Join(Weekdays, ", "))
					continue
				}
				x.days[(k+1)%7] = true // Weekdays begins on Monday, time.Weekday on Sunday
			}
			if len(tr.Days) == 0 {
				x.days = [7]bool{true, true, true, true, true, true, true}
			}
			ready.times = append(ready.times, x)
		}
		for _, name := range r.Recipients {
			if !slices.ContainsFunc(c.Feishu.OnCall, func(p OnCaller) bool { return p.Name == name }) {
				bad("%s.recipients: %q is not the name of a recipient; take it off the rule before removing the recipient", what, name)
			}
		}
		checkRepeat(what, r.Repeat)
		c.notificationRules[i] = ready
	}
	return errs
}

// RuleInForce is the notification rule that decides for an alert: its id and name (DefaultRuleID for the
// default rule), the recipients told (nil: all of them) and the repeats.
type RuleInForce struct {
	ID         string
	Name       string
	Recipients []string
	Repeat
}

// Tells reports whether the rule tells the recipient called name.
func (r RuleInForce) Tells(name string) bool {
	return len(r.Recipients) == 0 || slices.Contains(r.Recipients, name)
}

// ReadNotificationRules puts rules in place of the notification rules and makes them ready to decide, as
// Compile does for the settings as a whole.
func (c *Config) ReadNotificationRules(rules []NotificationRule) error {
	c.NotificationRules = rules
	return errors.Join(c.validateNotifications()...)
}

// NotificationRule is the rule that decides for an alert of a severity with these labels at now: the first
// one that is on and applies, or the default rule.
func (c *Config) NotificationRule(severity string, labels map[string]string, now time.Time) RuleInForce {
	for i, r := range c.NotificationRules {
		if r.Disabled || i >= len(c.notificationRules) {
			continue
		}
		ready := c.notificationRules[i]
		if len(r.Severities) > 0 && !slices.Contains(r.Severities, severity) || !ready.labels.Matches(labels) {
			continue
		}
		if len(ready.times) > 0 {
			t := now.In(ready.loc)
			if !slices.ContainsFunc(ready.times, func(tr timeRange) bool { return tr.in(t) }) {
				continue
			}
		}
		return RuleInForce{ID: r.ID, Name: r.Name, Recipients: r.Recipients, Repeat: r.Repeat}
	}
	return RuleInForce{ID: DefaultRuleID, Repeat: c.DefaultNotification}
}

// ---- Inhibit rules

// Sets are the rule's source and target as matchers: those of Source and Target, which name a regular
// expression for each label as the settings of before did, and SourceMatchers and TargetMatchers.
func (in Inhibit) Sets() (source, target matcher.Set, err error) {
	read := func(m map[string]string, texts []string) (matcher.Set, error) {
		var out matcher.Set
		for _, k := range slices.Sorted(maps.Keys(m)) {
			x, err := matcher.New(k, matcher.Regexp, m[k])
			if err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		more, err := matcher.ParseAll(texts)
		return append(out, more...), err
	}
	if source, err = read(in.Source, in.SourceMatchers); err != nil {
		return nil, nil, fmt.Errorf("source: %w", err)
	}
	if target, err = read(in.Target, in.TargetMatchers); err != nil {
		return nil, nil, fmt.Errorf("target: %w", err)
	}
	return source, target, nil
}

// Key is the rule's id: the one it was given, or one made of what it says, for a rule saved before rules
// had ids, which stays the same until the rule changes.
func (in Inhibit) Key() string {
	if in.ID != "" {
		return in.ID
	}
	b, _ := json.Marshal(struct {
		S, T   map[string]string
		SM, TM []string
		E      []string
	}{in.Source, in.Target, in.SourceMatchers, in.TargetMatchers, in.Equal})
	sum := sha256.Sum256(b)
	return "ir-" + hex.EncodeToString(sum[:4])
}

// MaxInhibitRules is how many inhibit rules there may be.
const MaxInhibitRules = 100

func (c *Config) validateInhibit() (errs []error) {
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if len(c.Routing.Inhibit) > MaxInhibitRules {
		bad("routing.inhibit: at most %d rules", MaxInhibitRules)
	}
	ids := map[string]bool{}
	for i, in := range c.Routing.Inhibit {
		what := fmt.Sprintf("routing.inhibit[%d]", i)
		src, dst, err := in.Sets()
		if err != nil {
			bad("%s.%v", what, err)
			continue
		}
		if len(src) == 0 || len(dst) == 0 {
			bad("%s needs source and target", what)
		}
		if len(src) > MaxRuleMatchers || len(dst) > MaxRuleMatchers || len(in.Equal) > MaxRuleMatchers {
			bad("%s: at most %d matchers each in source and target, and as many labels in equal", what, MaxRuleMatchers)
		}
		for _, k := range in.Equal {
			if !labelRe.MatchString(k) {
				bad("%s.equal: %q is not a label name", what, k)
			}
		}
		if len(in.Name) > 64 || strings.ContainsAny(in.Name, "\r\n\t") {
			bad("%s.name is one line of at most 64 bytes", what)
		}
		if in.ID != "" && !ruleIDRe.MatchString(in.ID) {
			bad("%s.id %q: lower-case letters, digits and -", what, in.ID)
		}
		if ids[in.Key()] {
			bad("%s: another inhibit rule has the id %s, or says the same", what, in.Key())
		}
		ids[in.Key()] = true
	}
	return errs
}

var labelRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
