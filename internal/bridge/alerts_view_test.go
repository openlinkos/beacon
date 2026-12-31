package bridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// alertOf is a group of one alert of a service, with more labels.
func alertOf(status, service string, at time.Time, labels map[string]string) alertmanager.Webhook {
	l := map[string]string{"alertname": "ServiceDown", "service": service, "severity": "critical"}
	for k, v := range labels {
		l[k] = v
	}
	return alertmanager.Webhook{Version: "4", GroupKey: `{}:{service="` + service + `"}`, Status: status,
		GroupLabels:       map[string]string{"alertname": "ServiceDown", "service": service},
		CommonLabels:      l,
		CommonAnnotations: map[string]string{"summary": service + " is down"},
		Alerts:            []alertmanager.Alert{{Status: status, Labels: l, Fingerprint: service, StartsAt: at}}}
}

func (e *env) hook(t *testing.T, w alertmanager.Webhook) string {
	t.Helper()
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	return GroupID(w.GroupKey)
}

func (e *env) enrol(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := e.st.PutMachine(store.Machine{Name: n, Address: n + ".example.com:22", User: "beacon"}); err != nil {
			t.Fatal(err)
		}
	}
}

func everyMachine() store.Principal {
	return store.Principal{User: "alice", Scopes: []string{"status:read", "machines:ssh"}, MachineAccess: store.MachineAccess{Access: store.AccessAll}}
}

// An alert says what helped last time: what its monitor's description says, and the last note anyone left on
// it before this incident.
func TestAlertSaysWhatHelpedLastTime(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.MonitorDescription = func(id string) string {
		return map[string]string{"shop": "Behind nginx on web-1.\nAsk \x1b[31mBob\x1b[0m."}[id]
	}
	p, alice := everyMachine(), ActorOf(store.Principal{User: "alice"}, "console")
	detail := func() AlertDetail {
		t.Helper()
		d, err := e.b.AlertDetail(ctx, p, GroupID(`{}:{service="shop"}`), "")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	id := e.hook(t, alertOf("firing", "shop", e.now, nil))
	first := detail()
	if first.LastNote != nil || first.MonitorDescription != "Behind nginx on web-1.\nAsk Bob." {
		t.Fatalf("the first incident: %+v %q", first.LastNote, first.MonitorDescription)
	}
	for _, text := range []string{"looking", "restarted nginx"} {
		e.now = e.now.Add(time.Minute)
		if _, err := e.b.AddNote(ctx, id, alice, text); err != nil {
			t.Fatal(err)
		}
	}
	if d := detail(); d.LastNote != nil {
		t.Fatalf("a note of this incident is no earlier one: %+v", d.LastNote)
	}
	e.now = e.now.Add(time.Minute)
	e.hook(t, alertOf("resolved", "shop", e.now, nil))
	e.now = e.now.Add(time.Hour)
	e.hook(t, alertOf("firing", "shop", e.now, nil))
	n := detail().LastNote
	if n == nil || n.Text != "restarted nginx" || n.By != "alice" || n.Episode != first.Alert.Episode || n.ResolvedAt.IsZero() {
		t.Fatalf("the last note of the incident before: %+v", n)
	}
	// an incident nobody wrote about does not hide the note of the one before it; a note of now is not earlier
	e.now = e.now.Add(time.Minute)
	e.hook(t, alertOf("resolved", "shop", e.now, nil))
	e.now = e.now.Add(time.Hour)
	e.hook(t, alertOf("firing", "shop", e.now, nil))
	e.now = e.now.Add(time.Minute)
	if _, err := e.b.AddNote(ctx, id, alice, "again"); err != nil {
		t.Fatal(err)
	}
	if n := detail().LastNote; n == nil || n.Text != "restarted nginx" || n.Episode != first.Alert.Episode {
		t.Fatalf("the last note before this incident: %+v", n)
	}
}

// The list says which machine each alert is on, and narrows to one, the resolved ones too; only to who
// reaches it.
func TestAlertsByMachine(t *testing.T) {
	e := newEnv(t)
	e.enrol(t, "web-1", "db-1")
	of := map[string]string{"shop": "web-1"}
	e.b.d.MonitorMachine = func(s targets.OutageScope, _ time.Time) (store.MonitorMachine, bool) {
		return store.MonitorMachine{Name: of[s.Service]}, of[s.Service] != ""
	}
	e.hook(t, alertOf("firing", "shop", e.now, nil))
	e.hook(t, alertOf("firing", "orders", e.now, map[string]string{"machine": "db-1", "location": "web-1"}))
	e.hook(t, alertOf("firing", "mail", e.now, map[string]string{"host": "web-1"})) // a probe's host
	list := func(p store.Principal, f AlertFilter) string {
		t.Helper()
		l, err := e.b.ListAlerts(p, f, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range l.Alerts {
			out = append(out, a.Service+"@"+strings.Join(a.Machines, ","))
		}
		if l.History != nil {
			for _, o := range l.History.Outcomes {
				out = append(out, "over:"+strings.Join(o.Services, ",")+"@"+strings.Join(o.Machines, ","))
			}
		}
		return strings.Join(slices.Sorted(slices.Values(out)), " ")
	}
	if got := list(everyMachine(), AlertFilter{}); got != "mail@ orders@db-1 shop@web-1" {
		t.Errorf("machines: %q", got)
	}
	if got := list(everyMachine(), AlertFilter{Machine: "web-1"}); got != "shop@web-1" {
		t.Errorf("on web-1: %q", got)
	}
	db := store.Principal{Scopes: []string{"status:read", "machines:ssh"}, Machines: []string{"db-1"}}
	if got := list(db, AlertFilter{}); got != "mail@ orders@db-1 shop@" {
		t.Errorf("who reaches db-1 alone reads %q", got)
	}
	if got := list(db, AlertFilter{Machine: "web-1"}); got != "" {
		t.Errorf("a machine out of reach narrows to nothing: %q", got)
	}
	e.now = e.now.Add(time.Minute)
	e.hook(t, alertOf("resolved", "shop", e.now, nil))
	e.hook(t, alertOf("resolved", "orders", e.now, map[string]string{"machine": "db-1"}))
	of["shop"] = "db-1" // its monitor has moved since
	if got := list(everyMachine(), AlertFilter{State: AlertsResolved, Machine: "web-1"}); !strings.Contains(got, "over:shop@web-1") || strings.Contains(got, "orders") {
		t.Errorf("resolved on web-1: %q", got)
	}
	e.now = e.now.Add(time.Hour)
	e.hook(t, alertOf("firing", "shop", e.now, nil))
	if got := list(everyMachine(), AlertFilter{State: AlertsResolved}); got != "orders@db-1 over:orders@db-1 over:shop@web-1" {
		t.Errorf("an incident that is over stays on its machine: %q", got)
	}
	if got := list(db, AlertFilter{State: AlertsResolved}); got != "orders@db-1 over:orders@db-1 over:shop@" {
		t.Errorf("the history of who reaches db-1 alone: %q", got)
	}
}

// Alerts on the same machine are related, those first, each with why and who has it.
func TestRelatedAlertsOfTheMachine(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.enrol(t, "web-1", "web-2")
	on := func(m string) map[string]string { return map[string]string{"machine": m} }
	id := e.hook(t, alertOf("firing", "shop", e.now, map[string]string{"machine": "web-1", "failure_domain": "fra"}))
	e.hook(t, alertOf("firing", "cdn", e.now, map[string]string{"failure_domain": "fra"}))
	disk := e.hook(t, alertOf("firing", "disk", e.now, on("web-1")))
	e.hook(t, alertOf("firing", "other", e.now, on("web-2")))
	if _, err := e.b.Ack(ctx, disk, ActorOf(store.Principal{User: "bob"}, "console"), ""); err != nil {
		t.Fatal(err)
	}
	read := func(p store.Principal) string {
		t.Helper()
		ev, err := e.b.EvidenceFor(ctx, p, id, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range ev.Related {
			out = append(out, r.Service+":"+r.Why+":"+r.AckedBy)
		}
		return strings.Join(out, " ")
	}
	if got := read(everyMachine()); got != "disk:machine=web-1:bob cdn:failure_domain=fra:" {
		t.Errorf("related: %q", got)
	}
	if got := read(store.Principal{Scopes: []string{"status:read"}}); got != "cdn:failure_domain=fra:" {
		t.Errorf("who reaches no machine reads %q", got)
	}
}

// Several alerts are acknowledged or silenced at once; the answer names those left out and why, and nobody's
// alert is taken over.
func TestSeveralAlertsAtOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice := ActorOf(store.Principal{User: "alice"}, "console")
	bob := ActorOf(store.Principal{User: "bob"}, "console")
	agent := ActorOf(store.Principal{User: "bob", Agent: "duty"}, "mcp")
	token := ActorOf(store.Principal{Token: "ci"}, "api")
	shop := e.hook(t, alertOf("firing", "shop", e.now, nil))
	noted := e.hook(t, alertOf("firing", "noted", e.now, nil))
	held := e.hook(t, alertOf("firing", "held", e.now, nil))
	watched := e.hook(t, alertOf("firing", "watched", e.now, nil))
	over := e.hook(t, alertOf("firing", "over", e.now, nil))
	e.hook(t, alertOf("resolved", "over", e.now, nil))
	if _, err := e.b.Ack(ctx, held, bob, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Ack(ctx, watched, agent, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Ack(ctx, noted, token, ""); err != nil { // which leaves nobody with it
		t.Fatal(err)
	}
	say := func(rs []AlertResult) string {
		var out []string
		for _, r := range rs {
			s := "ok"
			if !r.OK {
				s = r.Code + ":" + r.By
				if r.Error == "" {
					t.Errorf("no reason for %+v", r)
				}
			}
			out = append(out, r.Title+"="+s)
		}
		return strings.Join(out, " ")
	}
	audited := len(e.st.AuditLog(1000))
	e.bot.texts = nil
	rs, err := e.b.AckAlerts(ctx, []string{shop, held, watched, noted, over, "0123456789ab", shop}, alice, "on it")
	if err != nil {
		t.Fatal(err)
	}
	if got := say(rs); got != "shop is down=ok held is down=alert.acknowledged:bob watched is down=alert.acknowledged:bob / duty noted is down=ok over is down=alert.not_firing: =alert.not_found:" {
		t.Errorf("acknowledged: %q", got)
	}
	if g, _ := e.b.Group(held); g.Ack.By != "bob" {
		t.Errorf("bob's alert went to %s", g.Ack.By)
	}
	if g, _ := e.b.Group(watched); g.Ack.By != "bob / duty" {
		t.Errorf("the agent's alert went to %s", g.Ack.By)
	}
	if n := len(e.st.AuditLog(1000)) - audited; n != 2 {
		t.Errorf("%d entries of the audit log, one for each alert acknowledged expected", n)
	}
	if len(e.bot.texts) != 1 || !strings.Contains(e.bot.texts[0], "shop is down") || !strings.Contains(e.bot.texts[0], "noted is down") || strings.Contains(e.bot.texts[0], "watched") || !strings.Contains(e.bot.texts[0], "on it") || strings.Contains(e.bot.texts[0], "held") {
		t.Errorf("the chat gets one message for all: %q", e.bot.texts)
	}

	// silences: one that lasts longer stays
	if _, err := e.b.Silence(ctx, held, 8*time.Hour, bob, "until the morning"); err != nil {
		t.Fatal(err)
	}
	e.bot.texts = nil
	rs, err = e.b.SilenceAlerts(ctx, []string{shop, held, watched, over}, time.Hour, alice, "deploying")
	if err != nil {
		t.Fatal(err)
	}
	if got := say(rs); got != "shop is down=ok held is down=alert.silenced:bob watched is down=ok over is down=alert.not_firing:" {
		t.Errorf("silenced: %q", got)
	}
	if g, _ := e.b.Group(held); g.Silence.By != "bob" || !g.Silence.Until.Equal(e.now.Add(8*time.Hour)) {
		t.Errorf("bob's silence became %+v", g.Silence)
	}
	if len(e.bot.texts) != 1 || !strings.Contains(e.bot.texts[0], "deploying") {
		t.Errorf("the chat gets one message for all: %q", e.bot.texts)
	}

	for _, ids := range [][]string{nil, make([]string, maxAlertsAtOnce+1)} {
		if _, err := e.b.AckAlerts(ctx, ids, alice, ""); !errors.Is(err, ErrBadInput) {
			t.Errorf("%d alerts: %v", len(ids), err)
		}
	}
	if _, err := e.b.SilenceAlerts(ctx, []string{shop}, time.Hour, alice, " "); !errors.Is(err, ErrBadInput) {
		t.Errorf("a silence without a reason: %v", err)
	}
	// until each resolves is longer than any time, and no time replaces it
	e.bot.texts = nil
	rs, err = e.b.SilenceAlerts(ctx, []string{shop, held}, UntilResolved, alice, "the rack is moving")
	if got := say(rs); err != nil || got != "shop is down=ok held is down=ok" {
		t.Errorf("silenced until resolved: %q %v", got, err)
	}
	if g, _ := e.b.Group(held); g.Silence.By != "alice" || !g.Silence.UntilResolved {
		t.Errorf("held is silenced %+v", g.Silence)
	}
	if len(e.bot.texts) != 1 || !strings.HasPrefix(e.bot.texts[0], "alice silenced 2 alerts until resolved via ") {
		t.Errorf("the chat: %q", e.bot.texts)
	}
	rs, err = e.b.SilenceAlerts(ctx, []string{shop}, 24*time.Hour, bob, "for the day")
	if got := say(rs); err != nil || got != "shop is down=alert.silenced:alice" || rs[0].Error != "alice silenced it until it resolves" {
		t.Errorf("silenced for a day after: %q %v %+v", got, err, rs)
	}
	// none done, nothing said
	e.bot.texts = nil
	if _, err := e.b.AckAlerts(ctx, []string{over}, alice, ""); err != nil || len(e.bot.texts) != 0 {
		t.Errorf("nothing acknowledged: %v %q", err, e.bot.texts)
	}
}
