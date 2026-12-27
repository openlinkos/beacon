package channels

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

func hours(weekdays []int, start, end string) store.ChannelHours {
	return store.ChannelHours{Weekdays: weekdays, StartTime: start, EndTime: end}
}

func workdays(start, end string) []store.ChannelHours {
	return []store.ChannelHours{hours([]int{1, 2, 3, 4, 5}, start, end)}
}

// mondayAfter is the beginning of the next Monday, in UTC. An alert of remindEnv begins when the test runs: a date
// written here would lie before it one day.
func mondayAfter(t time.Time) time.Time {
	day := t.UTC().Truncate(24 * time.Hour)
	return day.AddDate(0, 0, 7-(int(day.Weekday())+6)%7)
}

// TestLimitsHold: what the severities and the hours of a channel say of an alert at a time, in Beacon's
// time zone; hours that end no later than they begin go on into the next day.
func TestLimitsHold(t *testing.T) {
	s, _, _ := newService(t, nil)
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	s.d.Zone = func() *time.Location { return zone }
	at := func(day, clock string) time.Time {
		tt, err := time.ParseInLocation("2006-01-02 15:04", "2026-12-"+day+" "+clock, zone) // the 7th is a Monday
		if err != nil {
			t.Fatal(err)
		}
		return tt.UTC()
	}
	night := []store.ChannelHours{hours([]int{5}, "22:00", "06:00")}
	for _, c := range []struct {
		sevs  []string
		hours []store.ChannelHours
		sev   string
		at    time.Time
		want  string
	}{
		{nil, nil, "info", at("07", "03:00"), ""},
		{[]string{"critical"}, nil, "critical", at("07", "03:00"), ""},
		{[]string{"critical"}, nil, "warning", at("07", "03:00"), "severity"},
		{nil, workdays("09:00", "18:00"), "warning", at("07", "08:59"), "hours"},
		{nil, workdays("09:00", "18:00"), "warning", at("07", "09:00"), ""},
		{nil, workdays("09:00", "18:00"), "warning", at("07", "17:59"), ""},
		{nil, workdays("09:00", "18:00"), "warning", at("07", "18:00"), "hours"},
		{nil, workdays("09:00", "18:00"), "warning", at("06", "12:00"), "hours"},
		{nil, night, "warning", at("11", "23:00"), ""},
		{nil, night, "warning", at("12", "05:59"), ""},
		{nil, night, "warning", at("12", "06:00"), "hours"},
		{nil, night, "warning", at("11", "05:00"), "hours"},
		{nil, []store.ChannelHours{hours([]int{6}, "00:00", "00:00")}, "warning", at("12", "23:59"), ""},
		{nil, []store.ChannelHours{hours([]int{6}, "00:00", "00:00")}, "warning", at("13", "00:00"), "hours"},
		{nil, []store.ChannelHours{hours([]int{6}, "20:00", "08:00")}, "warning", at("13", "07:00"), ""},
		{nil, append(workdays("09:00", "12:00"), hours(nil, "20:00", "21:00")), "warning", at("13", "20:30"), ""},
	} {
		if got := s.limit(store.NotificationChannel{Severities: c.sevs, Hours: c.hours}, c.sev, c.at); got != c.want {
			t.Errorf("%v %v: %s at %s: %q, want %q", c.sevs, c.hours, c.sev, c.at.In(zone), got, c.want)
		}
	}
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	in := Input{Name: "Ops", Type: "discord", Secrets: map[string]string{"webhook_url": "http://127.0.0.1:9/x"}}
	for _, bad := range []Input{{Severities: []string{"urgent"}}, {Severities: []string{"critical", "critical"}}, {Hours: []store.ChannelHours{hours(nil, "9:00", "18:00")}},
		{Hours: []store.ChannelHours{hours(nil, "09:00", "24:00")}}, {Hours: []store.ChannelHours{hours([]int{7}, "09:00", "18:00")}},
		{Hours: []store.ChannelHours{hours([]int{1, 1}, "09:00", "18:00")}}, {Hours: slices.Repeat(workdays("09:00", "18:00"), 21)}} {
		bad.Name, bad.Type, bad.Secrets = in.Name, in.Type, in.Secrets
		if _, err := s.Save(ctx, who, bad, false); !errors.Is(err, ErrBadInput) {
			t.Errorf("%v %v: %v", bad.Severities, bad.Hours, err)
		}
	}
	in.Severities, in.Hours = []string{"info", "critical", "warning"}, workdays("09:00", "18:00")
	v, err := s.Save(ctx, who, in, false)
	if err != nil || v.Severities != nil || len(v.Hours) != 1 || v.Hours[0].EndTime != "18:00" {
		t.Errorf("every severity is no limit: %+v %v", v, err)
	}
}

// TestLimitedChannel: a channel hears only of what it takes, the record says what it did not and why, and
// a recovery follows its alert at any hour. Of an alert that fires on, a channel hears when its hours
// begin: one that fires at night used to be nowhere for a channel of the day.
func TestLimitedChannel(t *testing.T) {
	s, e, g, now := remindEnv(t)
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	*now = mondayAfter(*now).Add(3 * time.Hour)
	rcv := &receiver{}
	url := map[string]string{"webhook_url": rcv.server(t).URL}
	ms := []monitor.Monitor{{ID: g.Labels["service"], Interval: 60, Channels: []string{"ops", "day", "worst"}}}
	s.d.Monitors = func() []monitor.Monitor { return ms }
	for _, in := range []Input{{ID: "day", Name: "Day", Hours: workdays("09:00", "18:00")}, {ID: "worst", Name: "Worst", Severities: []string{"critical"}}} {
		in.Type, in.Secrets = "discord", url
		if _, err := s.Save(ctx, who, in, false); err != nil {
			t.Fatal(err)
		}
	}
	tr := bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "warning", Service: g.Labels["service"], Title: "down", StartsAt: *now}
	ofTwo := func() []string {
		return slices.DeleteFunc(told(t, e.Store, g.ID, g.Episode), func(l string) bool { return strings.HasPrefix(l, "ops ") })
	}
	sorted := func() []string { out := ofTwo(); slices.Sort(out); return out }
	s.Notify(tr)
	s.Deliver(ctx)
	same(t, "a warning at night", sorted(), "day firing skipped 0 hours", "worst firing skipped 0 severity")

	*now = now.Add(5 * time.Hour)
	tr.Event, tr.Severity, tr.Was = bridge.EventSeverityRaised, "critical", "warning"
	s.Notify(tr)
	s.remind()
	s.Deliver(ctx)
	same(t, "it becomes critical at 08:00", sorted(), "day firing skipped 0 hours", "day severity_raised skipped 0 hours", "worst firing skipped 0 severity", "worst severity_raised delivered 1")

	*now = now.Add(59 * time.Minute)
	s.remind()
	if n := len(e.Store.Notices()); n != 0 {
		t.Fatalf("told at 08:59: %d", n)
	}
	*now = now.Add(time.Minute)
	for range 3 { // once, however often the leader looks
		s.remind()
		s.Deliver(ctx)
	}
	same(t, "it still fires at 09:00", sorted(), "day firing delivered 1", "day firing skipped 0 hours", "day severity_raised skipped 0 hours", "worst firing skipped 0 severity", "worst severity_raised delivered 1")

	*now = now.Add(12 * time.Hour)
	tr.Event, tr.ResolvedAt = "resolved", *now
	s.Notify(tr)
	s.Deliver(ctx)
	if got := sorted(); !slices.Contains(got, "day resolved delivered 1") || !slices.Contains(got, "worst resolved delivered 1") {
		t.Errorf("the recovery at 21:00: %q", got)
	}

	// the next one is a warning and is over before the day begins: neither hears anything
	tr = bridge.Transition{Event: "firing", Group: "0123456789ab", Episode: "e2", Severity: "warning", Service: g.Labels["service"], Title: "down", StartsAt: *now}
	s.Notify(tr)
	tr.Event, tr.ResolvedAt = "resolved", *now
	s.Notify(tr)
	got := told(t, e.Store, "0123456789ab", "e2")
	slices.Sort(got)
	same(t, "over in the night", got, "day firing skipped 0 hours", "ops firing waiting 0", "ops resolved waiting 0", "worst firing skipped 0 severity")
}

// TestNoCatchUpWhileHeld: when a channel's hours begin, an alert that somebody has is not news.
func TestNoCatchUpWhileHeld(t *testing.T) {
	s, e, g, now := remindEnv(t)
	ctx := context.Background()
	*now = mondayAfter(*now).Add(3 * time.Hour)
	c, _ := e.Store.Channel("ops")
	c.Hours = workdays("09:00", "18:00")
	if err := e.Store.PutChannel(c, nil, store.AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	s.Deliver(ctx)
	s.Notify(bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "critical", Service: g.Labels["service"], Title: "down", StartsAt: g.StartsAt})
	*now = now.Add(5*time.Hour + 30*time.Minute)
	if _, err := e.Bridge.Ack(ctx, g.ID, bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}, ""); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	before := len(told(t, e.Store, g.ID, g.Episode))
	s.remind()
	if got := told(t, e.Store, g.ID, g.Episode); len(got) != before {
		t.Errorf("told of what alice has: %q", got)
	}
}

// TestIncidentToolIsToldOfARise: a rise in severity opens a second incident where the first is open, and the
// first one in a channel that did not take the alert before.
func TestIncidentToolIsToldOfARise(t *testing.T) {
	ms := []monitor.Monitor{{ID: "web", Channels: []string{"all", "worst"}}}
	s, st, _ := newService(t, ms)
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	rcv := &receiver{}
	for name, sevs := range map[string][]string{"All": nil, "Worst": {"critical"}} {
		if _, err := s.Save(ctx, who, Input{Name: name, Type: "squadcast", Severities: sevs, Secrets: map[string]string{"webhook_url": rcv.server(t).URL}}, false); err != nil {
			t.Fatal(err)
		}
	}
	tr := bridge.Transition{Event: "firing", Group: "g1", Episode: "e1", Severity: "warning", Monitor: "web", Title: "Website is slow"}
	s.Notify(tr)
	s.Deliver(ctx)
	tr.Event, tr.Severity, tr.Was = bridge.EventSeverityRaised, "critical", "warning"
	s.Notify(tr)
	s.Deliver(ctx)
	got := told(t, st, "g1", "e1")
	slices.Sort(got)
	same(t, "the two tools", got, "all firing delivered 1", "all severity_raised delivered 1", "worst firing skipped 0 severity", "worst severity_raised delivered 1")
	slices.Sort(rcv.bodies[1:])
	if len(rcv.bodies) != 3 || !strings.Contains(rcv.bodies[1], "[Severity raised] Website is slow") || !strings.Contains(rcv.bodies[1], "Warning to Critical") {
		t.Fatalf("sent: %q", rcv.bodies)
	}
	if all := rcv.bodies[1] + rcv.bodies[2]; strings.Count(all, `"beacon-g1-e1"`) != 1 || strings.Count(all, `"beacon-g1-e1-2"`) != 1 {
		t.Errorf("the rise's keys: %q", all)
	}
}

// TestCriticalAlertsKeepAChannel: a change that would leave critical alerts with nobody at some hour is
// refused, and says when: of a channel, of what the monitors name, and of the recipients.
func TestCriticalAlertsKeepAChannel(t *testing.T) {
	ms := []monitor.Monitor{{ID: "shop", Name: "Shop", Severity: "critical", Channels: []string{"day", "night"}}, {ID: "blog", Severity: "warning", Channels: []string{"day"}}}
	s, _, _ := newService(t, ms)
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	save := func(existing bool, in Input) error {
		in.Type, in.Secrets = "discord", map[string]string{"webhook_url": "http://127.0.0.1:9/x"}
		_, err := s.Save(ctx, who, in, existing)
		return err
	}
	ok := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused := func(what string, err error, words string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), words) {
			t.Errorf("%s: %v, want %q", what, err, words)
		}
	}
	ok("a channel for the shop", save(false, Input{Name: "Night"}))
	ok("one that adds nothing by night", save(false, Input{Name: "Day", Hours: workdays("09:00", "18:00")}))
	refused("the other by night only", save(true, Input{ID: "night", Name: "Night", Hours: workdays("18:00", "08:30")}),
		"critical alerts of Shop would reach nobody from Saturday 08:30 to Monday 09:00 (UTC)")
	refused("no hour at the weekend", save(true, Input{ID: "night", Name: "Night", Hours: workdays("18:00", "09:00")}),
		"critical alerts of Shop would reach nobody from Saturday 09:00 to Monday 09:00 (UTC)")
	full := []store.ChannelHours{hours([]int{0, 1, 2, 3, 4, 5, 6}, "18:00", "09:00"), hours([]int{0, 6}, "09:00", "18:00")}
	ok("both together, at every hour", save(true, Input{ID: "night", Name: "Night", Hours: full}))
	refused("not for critical alerts", save(true, Input{ID: "night", Name: "Night", Hours: full, Severities: []string{"warning"}}), "from Friday 18:00 to Monday 09:00")
	refused("switched off", save(true, Input{ID: "night", Name: "Night", Hours: full, Disabled: true}), "from Friday 18:00 to Monday 09:00")
	_, err := s.Delete(ctx, who, "night")
	refused("removed", err, "from Friday 18:00 to Monday 09:00")
	refused("the default one for warnings only", save(false, Input{Name: "Standard", Default: true, Severities: []string{"warning"}}), "critical alerts would reach nobody at any hour")
	ok("a default one that takes everything", save(false, Input{Name: "Standard", Default: true}))
	_, err = s.Delete(ctx, who, "standard")
	ok("removed again: nobody is told, which the console says", err)

	named := func(channels ...string) []monitor.Monitor {
		out := slices.Clone(ms)
		out[0].Channels = channels
		return out
	}
	refused("the shop by day only", s.CheckMonitors(ms, named("day")), "critical alerts of Shop would reach nobody from Friday 18:00 to Monday 09:00")
	refused("a new monitor by day only", s.CheckMonitors(ms[1:], named("day")), "critical alerts of Shop")
	refused("a monitor that becomes critical", s.CheckMonitors(ms, []monitor.Monitor{ms[0], {ID: "blog", Severity: "critical", Channels: []string{"day"}}}), "critical alerts of blog")
	ok("without a channel, as before", s.CheckMonitors(ms, named()))
	ok("as it was", s.CheckMonitors(named("day"), named("day")))
	ok("no worse than it was", s.CheckMonitors(named("day"), named("day", "night")))
}

// TestRecipientsCloseAGap: with recipients the channels may leave hours to them, and then the recipients
// cannot go.
func TestRecipientsCloseAGap(t *testing.T) {
	s, _, _, _ := remindEnv(t) // its group bot tells the recipients
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	if _, err := s.Save(ctx, who, Input{ID: "ops", Name: "Ops", Type: "discord", Hours: workdays("09:00", "18:00")}, true); err != nil {
		t.Fatalf("the recipients have the rest: %v", err)
	}
	with, without := &config.Config{}, &config.Config{}
	with.Escalation = map[string]config.Policy{"critical": {Channel: "webhook"}}
	with.Secrets.FeishuWebhookURL = "https://bot.example.com/x"
	without.Escalation = map[string]config.Policy{"critical": {Channel: "none"}}
	if err := s.CheckSettings(with); err != nil {
		t.Errorf("another recipient: %v", err)
	}
	if err := s.CheckSettings(without); err == nil || !strings.Contains(err.Error(), "would reach nobody from Friday 18:00 to Monday 09:00") {
		t.Errorf("the last recipient goes: %v", err)
	}
	with.Escalation["critical"] = config.Policy{Channel: "none", Bark: config.Duration(time.Minute)}
	if err := s.CheckSettings(with); err == nil {
		t.Error("Bark is named and not set up")
	}
	with.Secrets.BarkURL = "https://bark.example.com/x"
	if err := s.CheckSettings(with); err != nil {
		t.Errorf("by Bark: %v", err)
	}
}
