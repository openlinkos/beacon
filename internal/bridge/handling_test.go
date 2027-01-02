package bridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// handled is a bridge behind a router that groups by alert name, service and machine and has one inhibit
// rule: a critical alert inhibits the warnings of its service.
func newHandled(t *testing.T) *routed {
	t.Helper()
	e := newRouted(t)
	src, _ := matcher.ParseAll([]string{`severity="critical"`})
	dst, _ := matcher.ParseAll([]string{`severity=~"warning|info"`})
	e.r = router.New(router.Config{GroupBy: []string{"alertname", "service", "machine"}, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute,
		Inhibit: []router.Inhibit{{Source: src, Target: dst, Equal: []string{"service"}}}}, e.st, e.b, func() time.Time { return e.now }, nil)
	e.b.d.AM = e.r
	return e
}

// fire posts an alert as Beacon's own judges do, firing or ended, without a group wait.
func (e *routed) fire(name, service, machine, sev string, firing bool, annotations map[string]string) {
	e.t.Helper()
	wait := time.Duration(0)
	p := router.Postable{Labels: map[string]string{"alertname": name, "service": service, "severity": sev}, StartsAt: e.now, EndsAt: e.now, GroupWait: &wait}
	if machine != "" {
		p.Labels["machine"] = machine
	}
	if firing {
		p.EndsAt, p.Annotations = e.now.Add(48*time.Hour), map[string]string{"summary": name + " on " + service}
		for k, v := range annotations {
			p.Annotations[k] = v
		}
	}
	if err := e.r.Ingest("", []router.Postable{p}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *routed) named(name string) store.Group {
	e.t.Helper()
	for _, g := range e.st.Groups() {
		if g.Labels["alertname"] == name {
			return g
		}
	}
	e.t.Fatalf("no group of %s among %d", name, len(e.st.Groups()))
	return store.Group{}
}

var everything = store.Principal{User: "alice", Scopes: []string{"status:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}

func (e *routed) list(f AlertFilter) AlertList {
	e.t.Helper()
	out, err := e.b.ListAlerts(everything, f, "")
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// An inhibited alert's whole life: it is kept and shown with what inhibits it, nobody is told of it, and
// once the inhibiting alert ends it notifies as a new alert does.
func TestInhibitedAlertsLife(t *testing.T) {
	e := newHandled(t)
	e.fire("ServiceDown", "shop", "", "critical", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != 1 || e.heard() != "firing critical" {
		t.Fatalf("the source: %d cards", len(e.fs.sends))
	}
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.after(time.Second)
	g := e.named("DiskSpaceLow")
	if !g.Firing() || !g.Quiet || len(g.Inhibited) != 1 || len(e.fs.sends) != 1 || e.heard() != "" {
		t.Fatalf("inhibited: quiet %v, %+v, %d cards", g.Quiet, g.Inhibited, len(e.fs.sends))
	}
	v := e.b.view(e.b.lang, &g)
	if !v.Inhibited || len(v.InhibitedBy) != 1 || v.InhibitedBy[0].By.Labels["alertname"] != "ServiceDown" || v.InhibitedBy[0].By.Alert != e.named("ServiceDown").ID ||
		v.InhibitedBy[0].Labels["machine"] != "web-1" || v.Name != "DiskSpaceLow" {
		t.Errorf("its view: %+v", v)
	}
	if l := e.list(AlertFilter{State: AlertsInhibited}); len(l.Alerts) != 1 || l.Alerts[0].ID != g.ID || l.Counts[AlertsInhibited] != 1 || l.Counts[AlertsFiring] != 2 || l.Counts[AlertsUnacknowledged] != 1 {
		t.Errorf("the list of the inhibited: %d, counts %v", len(l.Alerts), l.Counts)
	}
	if l := e.list(AlertFilter{State: AlertsUnacknowledged}); len(l.Alerts) != 1 || l.Alerts[0].Name != "ServiceDown" {
		t.Errorf("unacknowledged: %+v", l.Alerts)
	}
	// time passes: nobody is told, neither by escalation nor by a repeat
	e.b.d.Config.DefaultNotification = config.Repeat{RepeatInterval: config.Duration(10 * time.Minute)}
	e.after(3 * time.Minute)
	e.after(30 * time.Minute)
	if g := e.named("DiskSpaceLow"); !g.Quiet || g.Repeats != 0 || strings.Contains(e.heard(), "warning") {
		t.Fatalf("while inhibited: %+v", g)
	}
	cards := len(e.fs.sends)
	// the source ends: the warning is a new alert
	e.fire("ServiceDown", "shop", "", "critical", false, nil)
	e.after(time.Second)
	e.after(5 * time.Second)
	g = e.named("DiskSpaceLow")
	if g.Quiet || len(g.Inhibited) != 0 || g.NotifiedAt.IsZero() || len(e.fs.sends) != cards+1 {
		t.Fatalf("after the source ended: quiet %v, %+v, %d cards more", g.Quiet, g.Inhibited, len(e.fs.sends)-cards)
	}
	if heard := e.heard(); !strings.Contains(heard, "firing warning") {
		t.Errorf("the channels heard %q", heard)
	}
	if v := e.b.view(e.b.lang, &g); v.Inhibited || len(v.InhibitedBy) != 0 {
		t.Errorf("its view afterwards: %+v", v)
	}
	if l := e.list(AlertFilter{State: AlertsInhibited}); len(l.Alerts) != 0 || l.Counts[AlertsInhibited] != 0 {
		t.Errorf("still listed as inhibited: %v", l.Counts)
	}
}

// One that ends while it is inhibited is an incident on record of which nobody heard.
func TestInhibitedAlertEnds(t *testing.T) {
	e := newHandled(t)
	e.fire("ServiceDown", "shop", "", "critical", true, nil)
	e.after(time.Second)
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.after(time.Second)
	e.heard()
	cards := len(e.fs.sends)
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", false, nil)
	e.after(time.Second)
	e.after(5 * time.Second)
	if g := e.named("DiskSpaceLow"); g.Firing() || e.heard() != "" || len(e.fs.sends) != cards {
		t.Errorf("ended while inhibited: %s, %d cards more", g.Status, len(e.fs.sends)-cards)
	}
}

// A silence by matchers covers what fires and what is to come, a regular expression among them; it may last
// until somebody ends it, and the list says how many alerts it covers.
func TestSilenceByMatchers(t *testing.T) {
	e := newHandled(t)
	ctx := context.Background()
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.fire("DiskSpaceLow", "shop", "db-1", "warning", true, nil)
	e.after(time.Second)
	ms, err := matcher.ParseAll([]string{`alertname="DiskSpaceLow"`, `machine=~"web-.*"`})
	if err != nil {
		t.Fatal(err)
	}
	pre, err := e.b.PreviewSilence(ms)
	if err != nil || pre.Total != 1 || len(pre.Alerts) != 1 || pre.Alerts[0].Labels["machine"] != "web-1" || pre.Alerts[0].Alert == "" {
		t.Fatalf("the preview: %+v %v", pre, err)
	}
	for what, in := range map[string]SilenceInput{
		"no end":        {Matchers: ms, Comment: "x"},
		"two ends":      {Matchers: ms, Comment: "x", Duration: time.Hour, UntilEnded: true},
		"no comment":    {Matchers: ms, Duration: time.Hour},
		"every alert":   {Matchers: matcher.Set{{Name: "machine", Op: matcher.Regexp, Value: ".*"}}, Duration: time.Hour, Comment: "x"},
		"no matchers":   {Duration: time.Hour, Comment: "x"},
		"ended already": {Matchers: ms, EndsAt: e.now.Add(-time.Minute), Comment: "x"},
		"too far ahead": {Matchers: ms, StartsAt: e.now.Add(400 * 24 * time.Hour), Duration: time.Hour, Comment: "x"},
	} {
		if _, err := e.b.SilenceMatchers(ctx, in, alice); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	token := Actor{Name: "token:ci", Via: "api", Key: "token:ci"}
	for what, in := range map[string]SilenceInput{
		"a token's for two days":  {Matchers: ms, Duration: 48 * time.Hour, Comment: "x"},
		"a token's without end":   {Matchers: ms, UntilEnded: true, Comment: "x"},
		"a token's to come later": {Matchers: ms, StartsAt: e.now.Add(time.Hour), Duration: time.Hour, Comment: "x"},
	} {
		if _, err := e.b.SilenceMatchers(ctx, in, token); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	rec, err := e.b.SilenceMatchers(ctx, SilenceInput{Matchers: ms, Duration: time.Hour, Comment: "a token's"}, token)
	if err != nil || !rec.RecordOnly {
		t.Fatalf("a token's: %+v %v", rec, err)
	}
	e.after(5 * time.Second)
	if g := e.st.Groups(); slices.ContainsFunc(g, func(g store.Group) bool { return g.Silence.Pauses(e.now) || g.Quiet }) {
		t.Fatal("a token's silence muted an alert")
	}
	e.fire("DiskSpaceLow", "shop", "web-9", "warning", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != 3 {
		t.Fatalf("under a token's silence a new alert is told: %d cards", len(e.fs.sends))
	}
	e.fire("DiskSpaceLow", "shop", "web-9", "warning", false, nil)
	e.after(time.Second)
	sil, err := e.b.SilenceMatchers(ctx, SilenceInput{Matchers: ms, UntilEnded: true, Comment: "the disks are being replaced"}, alice)
	if err != nil || !sil.UntilEnded || sil.ID == "" {
		t.Fatalf("until ended: %+v %v", sil, err)
	}
	var web, db store.Group
	for _, g := range e.st.Groups() {
		if g.Labels["machine"] == "web-1" {
			web = g
		} else {
			db = g
		}
	}
	if web.Silence == nil || web.Silence.By != "Alice" || web.Silence.Until.Before(store.SilenceNoEnd) || db.Silence != nil {
		t.Fatalf("what it covers: %+v, %+v", web.Silence, db.Silence)
	}
	listed, err := e.b.Silences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range listed {
		if s.ID == sil.ID && (s.Covers == nil || *s.Covers != 1 || !s.UntilEnded) {
			t.Errorf("as listed: %+v", s)
		}
	}
	if a := e.st.AuditLog(1)[0]; a.Action != "silence" || !strings.Contains(a.Target, `machine=~"web-.*"`) || !strings.Contains(a.Detail, "the disks are being replaced") {
		t.Errorf("the audit entry: %+v", a)
	}
	// one that begins under it is silenced from its start, a year on as well
	e.after(300 * 24 * time.Hour)
	cards := len(e.fs.sends)
	e.heard()
	e.fire("DiskSpaceLow", "shop", "web-2", "warning", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != cards || strings.Contains(e.heard(), "firing") {
		t.Errorf("an alert under the silence was told: %d cards more", len(e.fs.sends)-cards)
	}
	// ended by hand, what still fires is told
	if err := e.b.ExpireSilence(ctx, sil.ID, alice); err != nil {
		t.Fatal(err)
	}
	e.after(time.Second)
	e.after(5 * time.Second)
	if len(e.fs.sends) == cards {
		t.Error("nothing was told once the silence was ended")
	}
}

// A silence that starts later covers nothing until then, and marks the alerts it covers once it has begun.
func TestSilenceThatStartsLater(t *testing.T) {
	e := newHandled(t)
	ctx := context.Background()
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.after(time.Second)
	ms, _ := matcher.ParseAll([]string{`machine="web-1"`})
	sil, err := e.b.SilenceMatchers(ctx, SilenceInput{Matchers: ms, StartsAt: e.now.Add(time.Hour), EndsAt: e.now.Add(3 * time.Hour), Comment: "tonight's work"}, alice)
	if err != nil || sil.Status.State != "pending" {
		t.Fatalf("pending: %+v %v", sil, err)
	}
	e.after(time.Minute)
	if g := e.named("DiskSpaceLow"); g.Silence != nil {
		t.Fatalf("silenced before it starts: %+v", g.Silence)
	}
	e.after(time.Hour)
	e.after(time.Minute)
	if g := e.named("DiskSpaceLow"); g.Silence == nil || g.Silence.By != "Alice" {
		t.Fatalf("not silenced once it started: %+v", g.Silence)
	}
	e.after(2 * time.Hour)
	e.after(time.Minute)
	if g := e.named("DiskSpaceLow"); g.Silence != nil {
		t.Errorf("silenced after it ended: %+v", g.Silence)
	}
}

// The default rule's repeats tell people again while an alert fires, as often as it says and no more; an
// acknowledgement, a silence and the end stop them.
func TestNotificationRepeats(t *testing.T) {
	e := newHandled(t)
	ctx := context.Background()
	e.b.d.Config.DefaultNotification = config.Repeat{RepeatInterval: config.Duration(30 * time.Minute), MaxNotifications: 3}
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != 1 || e.heard() != "firing warning" {
		t.Fatalf("the first: %d cards", len(e.fs.sends))
	}
	e.after(29 * time.Minute)
	if len(e.fs.sends) != 1 || e.heard() != "" {
		t.Fatalf("before the interval: %d cards", len(e.fs.sends))
	}
	e.after(time.Minute)
	if g := e.named("DiskSpaceLow"); len(e.fs.sends) != 2 || e.heard() != EventReminder+" warning" || g.Repeats != 1 {
		t.Fatalf("the second: %d cards, %d repeats", len(e.fs.sends), g.Repeats)
	}
	if v := e.b.view(e.b.lang, ptr(e.named("DiskSpaceLow"))); v.Repeats != 1 || v.NotificationRule == nil || v.NotificationRule.ID != config.DefaultRuleID {
		t.Errorf("its view: %+v", v)
	}
	e.after(30 * time.Minute)
	if len(e.fs.sends) != 3 || e.heard() != EventReminder+" warning" {
		t.Fatalf("the third: %d cards", len(e.fs.sends))
	}
	e.after(30 * time.Minute)
	e.after(30 * time.Minute)
	if len(e.fs.sends) != 3 || e.heard() != "" {
		t.Fatalf("beyond max_notifications: %d cards", len(e.fs.sends))
	}

	// an acknowledgement stops them, while it holds
	e.b.d.Config.DefaultNotification.MaxNotifications = 0
	e.after(30 * time.Minute)
	if len(e.fs.sends) != 4 {
		t.Fatalf("without a limit: %d cards", len(e.fs.sends))
	}
	e.heard()
	id := e.named("DiskSpaceLow").ID
	if _, err := e.b.Ack(ctx, id, alice, "on it"); err != nil {
		t.Fatal(err)
	}
	cards := len(e.fs.sends)
	e.after(31 * time.Minute)
	e.after(31 * time.Minute)
	if len(e.fs.sends) != cards || strings.Contains(e.heard(), EventReminder) {
		t.Fatalf("acknowledged: %d cards more", len(e.fs.sends)-cards)
	}
	// so does the end
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", false, nil)
	e.after(time.Second)
	e.heard()
	cards = len(e.fs.sends)
	e.after(2 * time.Hour)
	if len(e.fs.sends) != cards || strings.Contains(e.heard(), EventReminder) {
		t.Errorf("resolved: %d cards more", len(e.fs.sends)-cards)
	}
}

// A silence stops the repeats.
func TestSilenceStopsRepeats(t *testing.T) {
	e := newHandled(t)
	ctx := context.Background()
	e.b.d.Config.DefaultNotification = config.Repeat{RepeatInterval: config.Duration(30 * time.Minute)}
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.after(time.Second)
	e.after(30 * time.Minute)
	if len(e.fs.sends) != 2 {
		t.Fatalf("a repeat: %d cards", len(e.fs.sends))
	}
	if _, err := e.b.Silence(ctx, e.named("DiskSpaceLow").ID, 6*time.Hour, alice, "known"); err != nil {
		t.Fatal(err)
	}
	e.heard()
	cards := len(e.fs.sends)
	e.after(time.Hour)
	e.after(time.Hour)
	if len(e.fs.sends) != cards || strings.Contains(e.heard(), EventReminder) {
		t.Errorf("silenced: %d cards more", len(e.fs.sends)-cards)
	}
}

// A rule decides for the alerts it applies to: who of the recipients is told, each in their own chat with
// the app, and how often; the others have the default rule.
func TestNotificationRuleDecides(t *testing.T) {
	e := newHandled(t)
	cfg := e.b.d.Config
	cfg.Feishu.ChatID = ""
	cfg.Feishu.OnCall = []config.OnCaller{{OpenID: "ou_a", Name: "Alice"}, {OpenID: "ou_b", Name: "Bob"}}
	cfg.OnCallByID = map[string]config.OnCaller{"ou_a": cfg.Feishu.OnCall[0], "ou_b": cfg.Feishu.OnCall[1]}
	if err := cfg.ReadNotificationRules([]config.NotificationRule{
		{ID: "nr-off", Name: "Off", Disabled: true, Recipients: []string{"Alice"}},
		{ID: "nr-db", Name: "Databases", Labels: []string{`machine=~"db-.*"`}, Severities: []string{"critical"}, Recipients: []string{"Bob"},
			Repeat: config.Repeat{RepeatInterval: config.Duration(5 * time.Minute), MaxNotifications: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	e.fire("DiskSpaceLow", "shop", "web-1", "critical", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != 2 {
		t.Fatalf("under the default rule both are told: %d cards", len(e.fs.sends))
	}
	e.fire("DiskSpaceLow", "warehouse", "db-1", "critical", true, nil)
	e.after(time.Second)
	if len(e.fs.sends) != 3 {
		t.Fatalf("under the rule one is told: %d cards", len(e.fs.sends))
	}
	var db store.Group
	for _, g := range e.st.Groups() {
		if g.Labels["machine"] == "db-1" {
			db = g
		}
	}
	if v := e.b.view(e.b.lang, &db); v.NotificationRule == nil || v.NotificationRule.ID != "nr-db" || v.NotificationRule.Name != "Databases" {
		t.Errorf("the rule in its view: %+v", v.NotificationRule)
	}
	// the urgent message goes to the rule's recipients alone (the rule's repeat comes first, on a tick of its own)
	e.after(11 * time.Minute)
	e.after(5 * time.Second)
	var ids []string
	for _, b := range e.fs.buzzes {
		ids = append(ids, b...)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"ou_a", "ou_b", "ou_b"}) { // each in their own chat: two of the default rule's alert, one of the rule's
		t.Errorf("urgent messages: %v", e.fs.buzzes)
	}
	// and the rule's repeats are its own: one more, and the default rule's alert has none
	e.after(30 * time.Minute)
	for _, g := range e.st.Groups() {
		if want := map[string]int{"db-1": 1, "web-1": 0}[g.Labels["machine"]]; g.Repeats != want {
			t.Errorf("%s: %d repeats, want %d", g.Labels["machine"], g.Repeats, want)
		}
	}
	// everyone who is a recipient may still act on it
	if _, err := e.b.Ack(context.Background(), db.ID, alice, "mine"); err != nil {
		t.Errorf("a recipient the rule does not name acknowledges: %v", err)
	}
}

// What an agent is sent says which rule the alert came from, what its expression was, and on which machines.
func TestAlertBriefOfARule(t *testing.T) {
	e := newHandled(t)
	e.r = router.New(router.Config{GroupBy: []string{"alertname", "service"}, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute}, e.st, e.b, func() time.Time { return e.now }, nil)
	e.b.d.AM = e.r
	ann := map[string]string{"expr": "cpu_usage_percent > 90", "for": "1m", "value": "97.5"}
	e.fire("CPUHigh", "hosts", "web-1", "critical", true, ann)
	e.after(time.Second)
	g := e.named("CPUHigh")
	g.Labels["rule"] = "ar-1"
	br := e.b.brief(e.b.lang, &g)
	if br.Rule == nil || br.Rule.ID != "ar-1" || br.Rule.Expr != "cpu_usage_percent > 90" || br.Rule.For != "1m" || br.Value != "97.5" || !slices.Equal(br.Machines, []string{"web-1"}) {
		t.Errorf("the brief: %+v %+v", br, br.Rule)
	}
	// an alert that names none of them has none
	e.fire("ServiceDown", "shop", "", "critical", true, nil)
	e.after(time.Second)
	g = e.named("ServiceDown")
	if br := e.b.brief(e.b.lang, &g); br.Rule != nil || br.Value != "" || br.Machines != nil {
		t.Errorf("without a rule: %+v", br)
	}
}

// The list counts the chosen groups by service and by alert name, and each is a filter.
func TestAlertListCounts(t *testing.T) {
	e := newHandled(t)
	e.fire("DiskSpaceLow", "shop", "web-1", "warning", true, nil)
	e.fire("DiskSpaceLow", "shop", "web-2", "warning", true, nil)
	e.fire("DiskSpaceLow", "warehouse", "db-1", "warning", true, nil)
	e.fire("CPUHigh", "warehouse", "db-1", "warning", true, nil)
	e.after(time.Second)
	l := e.list(AlertFilter{})
	if len(l.Alerts) != 4 || !slices.Equal(l.ByService, []AlertCount{{"shop", 2}, {"warehouse", 2}}) || !slices.Equal(l.ByName, []AlertCount{{"DiskSpaceLow", 3}, {"CPUHigh", 1}}) {
		t.Fatalf("all: %d, %+v, %+v", len(l.Alerts), l.ByService, l.ByName)
	}
	l = e.list(AlertFilter{Name: "DiskSpaceLow"})
	if len(l.Alerts) != 3 || !slices.Equal(l.ByService, []AlertCount{{"shop", 2}, {"warehouse", 1}}) || !slices.Equal(l.ByName, []AlertCount{{"DiskSpaceLow", 3}, {"CPUHigh", 1}}) {
		t.Errorf("by name: %d, %+v, %+v", len(l.Alerts), l.ByService, l.ByName)
	}
	l = e.list(AlertFilter{Service: "warehouse", Name: "CPUHigh"})
	if len(l.Alerts) != 1 || !slices.Equal(l.ByService, []AlertCount{{"warehouse", 1}}) || !slices.Equal(l.ByName, []AlertCount{{"CPUHigh", 1}, {"DiskSpaceLow", 1}}) {
		t.Errorf("by both: %d, %+v, %+v", len(l.Alerts), l.ByService, l.ByName)
	}
}
