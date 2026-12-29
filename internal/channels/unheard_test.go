package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestLastChannelSaysSo: the last channel for critical alerts may go, be switched off or be no default any
// more, and whoever does it is told that they reach nobody then: before, by last_for, and after, by a
// warning; and Unheard has them for as long as it is so. It used to happen without a word.
func TestLastChannelSaysSo(t *testing.T) {
	ms := []monitor.Monitor{{ID: "web", Name: "Website"}, {ID: "pay", Name: "Payments", Channels: []string{"night"}}, {ID: "cert", Name: "Certificate", Severity: "warning", Channels: []string{"gone"}}}
	s, _, _ := newService(t, ms)
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	add := func(name string, def bool) Input {
		t.Helper()
		in := Input{Name: name, Type: "discord", Default: def, Secrets: map[string]string{"webhook_url": "http://127.0.0.1:9/x"}}
		v, err := s.Save(ctx, who, in, false)
		if err != nil || v.Warning != "" {
			t.Fatalf("%s: %q %v", name, v.Warning, err)
		}
		in.ID, in.Secrets = v.ID, nil
		return in
	}
	unheard := func() string {
		var out []string
		for _, u := range s.Unheard() {
			out = append(out, u.Monitor+"/"+u.Name)
		}
		return strings.Join(out, " ")
	}
	lastFor := func(id string) string {
		t.Helper()
		v, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(v.LastFor, " ")
	}
	const nobody, ofPay = "critical alerts reach nobody now; let a channel take them, or add a recipient", "critical alerts of Payments reach nobody now; let a channel take them, or add a recipient"

	if got := unheard(); got != "/ pay/Payments" {
		t.Errorf("without a channel: %q", got)
	}
	day := add("Day", true)
	add("Night", false)
	if got := unheard(); got != "" {
		t.Errorf("with both: %q", got)
	}
	if d, n := lastFor("day"), lastFor("night"); d != "default" || n != "monitors" {
		t.Errorf("each is the last of a way: %q %q", d, n)
	}

	day.Disabled = true
	if v, err := s.Save(ctx, who, day, true); err != nil || v.Warning != nobody || len(v.LastFor) != 0 {
		t.Errorf("switched off: %+v %v", v, err)
	}
	if got := unheard(); got != "/" {
		t.Errorf("switched off: %q", got)
	}
	if v, err := s.Save(ctx, who, day, true); err != nil || v.Warning != "" {
		t.Errorf("a change that takes nobody away says nothing: %+v %v", v, err)
	}
	day.Disabled = false
	if v, err := s.Save(ctx, who, day, true); err != nil || v.Warning != "" || unheard() != "" {
		t.Errorf("on again: %+v %v", v, err)
	}
	day.Default = false
	if v, err := s.Save(ctx, who, day, true); err != nil || v.Warning != nobody {
		t.Errorf("no default any more: %+v %v", v, err)
	}
	day.Default = true
	if _, err := s.Save(ctx, who, day, true); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Delete(ctx, who, "night"); err != nil || w != ofPay || unheard() != "pay/Payments" {
		t.Errorf("a monitor's only channel: %q %v, %q", w, err, unheard())
	}

	// one of two is not the last; a channel left that takes no critical alert is refused as before
	second := add("Second", true)
	if d := lastFor("day"); d != "" {
		t.Errorf("one of two: %q", d)
	}
	second.Severities = []string{"warning"}
	if _, err := s.Save(ctx, who, second, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Delete(ctx, who, "day"); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "at any hour") {
		t.Errorf("only warnings would be heard: %v", err)
	}
	if _, err := s.Delete(ctx, who, second.ID); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Delete(ctx, who, "day"); err != nil || w != nobody || unheard() != "/ pay/Payments" {
		t.Errorf("the last one: %q %v, %q", w, err, unheard())
	}
}

// TestUnheardNeedsAlerts: where nothing makes a critical alert, nothing is said to be unheard; the first
// alert of any sender changes that.
func TestUnheardNeedsAlerts(t *testing.T) {
	s, st, now := newService(t, []monitor.Monitor{{ID: "web", Severity: "warning"}, {ID: "pay", Paused: true, Channels: []string{"gone"}}})
	if u := s.Unheard(); len(u) != 0 {
		t.Errorf("no critical monitor: %v", u)
	}
	if err := st.PutGroup(store.Group{ID: "g1", Status: "resolved", StartsAt: *now}); err != nil {
		t.Fatal(err)
	}
	if u := s.Unheard(); len(u) != 1 || u[0].Monitor != "" {
		t.Errorf("an alert of another sender: %v", u)
	}
}

// TestRecipientsHearCriticalAlerts: while the notification rules reach somebody, no channel is the last one.
func TestRecipientsHearCriticalAlerts(t *testing.T) {
	s, _, g, _ := remindEnv(t)
	if !s.d.Bridge.TellsRecipients("critical") {
		t.Fatal("the test's settings reach nobody")
	}
	s.d.Monitors = func() []monitor.Monitor {
		return []monitor.Monitor{{ID: g.Labels["service"], Channels: []string{"ops"}}}
	}
	if v, err := s.Get("ops"); err != nil || len(v.LastFor) != 0 || !s.NeedsRecipients() {
		t.Errorf("%+v %v", v, err)
	}
	if w, err := s.Delete(context.Background(), Actor{Name: "alice", Via: "api"}, "ops"); err != nil || w != "" || len(s.Unheard()) != 0 {
		t.Errorf("deleted: %q %v, %v", w, err, s.Unheard())
	}
}

// TestSettingsMayLeaveNobody: a change of the settings that takes the last recipient away says so too.
func TestSettingsMayLeaveNobody(t *testing.T) {
	var cfg *config.Config
	e := testutil.NewWith(t, func(d *bridge.Deps) { cfg = d.Config })
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	warning := s.Watch()
	if w := warning(); w != "" || len(s.Unheard()) != 0 {
		t.Errorf("nothing changed: %q %v", w, s.Unheard())
	}
	cfg.Escalation = map[string]config.Policy{"critical": {Channel: "none"}, "warning": {Channel: "none"}, "info": {Channel: "none"}}
	if w := warning(); w != "critical alerts reach nobody now; let a channel take them, or add a recipient" || len(s.Unheard()) != 1 {
		t.Errorf("no recipient any more: %q %v", w, s.Unheard())
	}
}

// TestFailingChannel: a channel that fails again and again is named for as long as nothing arrives: also
// while newer notices wait behind the one that fails, and after they were given up, when it used to look
// as if it worked.
func TestFailingChannel(t *testing.T) {
	s, _, now := newService(t, []monitor.Monitor{{ID: "web", Channels: []string{"ops"}}})
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	rcv := &receiver{fail: true}
	in := Input{Name: "Ops", Type: "discord", Secrets: map[string]string{"webhook_url": rcv.server(t).URL + secretURLPath}}
	if _, err := s.Save(ctx, who, in, false); err != nil {
		t.Fatal(err)
	}
	in.ID = "ops"
	failing := func() (names []string) {
		for _, f := range s.Failing() {
			names = append(names, f.ID+" "+f.Name)
		}
		return names
	}
	view := func() View {
		t.Helper()
		v, err := s.Get("ops")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	started := *now
	tr := bridge.Transition{Event: "firing", Group: "g1", Episode: "e1", Severity: "critical", Title: "down", Monitor: "web", StartsAt: started}
	s.Notify(tr)
	s.Deliver(ctx)
	if v := view(); v.Failures != 1 || v.LastError != "discord: HTTP 502" || len(failing()) != 0 {
		t.Errorf("once is not again and again: %+v %v", v, failing())
	}
	tr.Event, tr.Was = bridge.EventSeverityRaised, "warning"
	s.Notify(tr)
	*now = now.Add(2 * time.Minute)
	s.Deliver(ctx)
	if v := view(); v.Failures != 2 || v.LastError != "discord: HTTP 502" || !slices.Equal(failing(), []string{"ops Ops"}) || !s.Failing()[0].Since.Equal(started) {
		t.Errorf("twice, with a newer one waiting: %+v %v", v, s.Failing())
	}
	*now = now.Add(26 * time.Hour)
	s.Deliver(ctx)
	if v := view(); v.Pending != 0 || v.LastError == "" || len(failing()) != 1 {
		t.Errorf("given up: %+v %v", v, failing())
	}
	in.Name, in.Secrets = "Operations", nil
	if _, err := s.Save(ctx, who, in, true); err != nil || len(failing()) != 1 {
		t.Errorf("a new name mends nothing: %v %v", failing(), err)
	}
	in.Disabled = true
	if _, err := s.Save(ctx, who, in, true); err != nil || len(failing()) != 0 {
		t.Errorf("switched off, nobody waits for it: %v %v", failing(), err)
	}
	in.Disabled = false
	if _, err := s.Save(ctx, who, in, true); err != nil || len(failing()) != 1 {
		t.Errorf("on again: %v %v", failing(), err)
	}
	if res, err := s.Test(ctx, who, "ops"); err != nil || res.OK || len(failing()) != 1 {
		t.Errorf("a test that fails: %+v %v", res, err)
	}
	rcv.mu.Lock()
	rcv.fail = false
	rcv.mu.Unlock()
	if res, err := s.Test(ctx, who, "ops"); err != nil || !res.OK || len(failing()) != 0 || view().LastError != "" {
		t.Errorf("a test that arrives: %+v %v, %v", res, err, failing())
	}

	// what arrives ends it too, and so does another address, which has failed nothing yet
	fail := func(group string) {
		t.Helper()
		rcv.mu.Lock()
		rcv.fail = true
		rcv.mu.Unlock()
		tr.Event, tr.Group, tr.Was = "firing", group, ""
		s.Notify(tr)
		for range 2 {
			s.Deliver(ctx)
			*now = now.Add(2 * time.Minute)
		}
		if len(failing()) != 1 {
			t.Fatalf("%s: %v", group, failing())
		}
	}
	fail("g2")
	in.Secrets = map[string]string{"webhook_url": rcv.server(t).URL + "/another"}
	if _, err := s.Save(ctx, who, in, true); err != nil || len(failing()) != 0 {
		t.Errorf("another address: %v %v", failing(), err)
	}
	fail("g3")
	rcv.mu.Lock()
	rcv.fail = false
	rcv.mu.Unlock()
	*now = now.Add(time.Hour)
	s.Deliver(ctx)
	if v := view(); len(failing()) != 0 || v.Failures != 0 || v.LastError != "" || v.Pending != 0 {
		t.Errorf("delivered: %+v", v)
	}
}

// TestRecipientsNotReached: the recipients whom the Feishu app does not reach in their own chats are named for as long
// as nothing arrives, a test by the saved app that arrives ends it, and critical alerts that reach nobody by the app
// are not said to reach someone, whatever a test said before.
func TestRecipientsNotReached(t *testing.T) {
	app, now := &fakeFeishu{away: []string{"ou_b"}}, time.Now()
	var cfg *config.Config
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		cfg = d.Config
		cfg.Secrets = config.Secrets{FeishuAppID: "cli_1", FeishuAppSecret: "secret-1"}
		cfg.Escalation = map[string]config.Policy{"critical": {Channel: "app"}}
		cfg.Feishu.OnCall = []config.OnCaller{{OpenID: "ou_a", Name: "Alice"}, {OpenID: "ou_b", Name: "Bob"}}
		cfg.OnCallByID = map[string]config.OnCaller{"ou_a": cfg.Feishu.OnCall[0], "ou_b": cfg.Feishu.OnCall[1]}
		d.Feishu, d.Bot, d.Now = app, nil, func() time.Time { return now }
	})
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32), Feishu: func(string, string, string) feishu.API { return app }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	failing := func() string {
		var out []string
		for _, f := range s.Failing() {
			out = append(out, fmt.Sprintf("%s %s %v", f.ID, f.Name, f.Recipients))
		}
		return strings.Join(out, "; ")
	}
	takes := func() string {
		t.Helper()
		h, err := s.Heard(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return h.Takes
	}
	since := now
	if got := failing(); got != "" {
		t.Errorf("once is not again and again: %s", got)
	}
	now = now.Add(time.Minute)
	e.Bridge.Tick(ctx)
	if got := failing(); got != "feishu_app Bob true" || !s.Failing()[0].Since.Equal(since) {
		t.Errorf("twice: %s %v", got, s.Failing())
	}
	if res, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "feishu_app"}); err != nil || res.OK || failing() == "" {
		t.Errorf("a test that does not arrive: %+v %v", res, err)
	}
	app.away = nil
	if res, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "feishu_app", FeishuAppID: "cli_2"}); err != nil || !res.OK || failing() == "" {
		t.Errorf("a test by another app: %+v %v", res, err)
	}
	if res, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "feishu_app"}); err != nil || !res.OK || failing() != "" || takes() != "feishu_app" {
		t.Errorf("one that arrives: %+v %v, %s", res, err, failing())
	}

	app.away = []string{"ou_a", "ou_b"}
	if err := e.Bridge.HandleWebhook(ctx, deliveredAlert("shop", "firing")); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		now = now.Add(2 * time.Minute)
		e.Bridge.Tick(ctx)
	}
	if got := failing(); got != "feishu_app Alice, Bob true" || takes() != "" {
		t.Errorf("nobody is reached: %s, yet critical alerts are said to go by %q", got, takes())
	}
	if w := e.Bridge.Summarize().Unreached; !slices.Equal(w, []string{"Alice", "Bob"}) {
		t.Errorf("the summary: %v", w)
	}
}
