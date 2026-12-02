package bridge

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAgentSilenceKeepsEscalating checks that an agent's silence, like its acknowledgement, leaves the
// escalation to people in force: the buzz and the Pushover emergency still go out, and an emergency in
// flight is not cancelled. Only a person's silence pauses them.
func TestAgentSilenceKeepsEscalating(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	agent := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")

	e.now = e.now.Add(time.Minute)
	view, err := e.b.Silence(ctx, id, 24*time.Hour, agent, "expected while the deploy runs")
	if err != nil || view.Silence == nil || view.Silence.Kind != "agent" {
		t.Fatalf("an agent's silence: %+v %v", view.Silence, err)
	}
	if len(e.am.created) != 0 || len(e.am.agent) != 1 {
		t.Errorf("an agent's silence was made to mute alerts: muting %v, recorded %v", e.am.created, e.am.agent)
	}
	if view.Ack == nil || view.Ack.StopsEscalation() {
		t.Errorf("an agent's silence took ownership: %+v", view.Ack)
	}

	e.now = e.now.Add(15 * time.Minute)
	e.b.Tick(ctx)
	if len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 {
		t.Fatalf("escalation stopped under an agent's silence: %d buzzes, %d pages", len(e.fs.buzzes), len(e.push.sent))
	}
	// a second agent silence does not cancel the emergency in flight either
	if _, err := e.b.Silence(ctx, id, time.Hour, agent, "still expected"); err != nil {
		t.Fatal(err)
	}
	g, _ := e.st.Group(id)
	if len(e.push.cancelled) != 0 || g.Receipt == "" || g.Pushed.IsZero() {
		t.Fatalf("an agent's silence cancelled the emergency: cancelled %v, %+v", e.push.cancelled, g)
	}
	card := cardText(e.b.card(ctx, &g))
	if !strings.Contains(card, "Silenced by agent alex / oncall") || !strings.Contains(card, "people are still notified") ||
		!strings.Contains(card, `"a":"silence"`) {
		t.Errorf("the card under an agent's silence: %s", card)
	}

	// a person's silence pauses escalation and cancels the emergency
	person := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	view, err = e.b.Silence(ctx, id, time.Hour, person, "maintenance window")
	if err != nil || view.Silence.Kind != "person" || len(e.am.created) != 1 || len(e.push.cancelled) != 1 {
		t.Fatalf("a person's silence: %+v %v, muting %v, cancelled %v", view.Silence, err, e.am.created, e.push.cancelled)
	}
	e.now = e.now.Add(30 * time.Minute)
	e.b.Tick(ctx)
	if len(e.push.sent) != 1 {
		t.Error("paged during a person's silence")
	}
}

// TestAgentSilenceNeedsAgentSilencer checks that an agent's silence is refused, rather than muting
// alerts, when the silencer cannot keep it apart.
func TestAgentSilenceNeedsAgentSilencer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	e.b.d.AM = plainSilencer{Silencer: e.am}
	agent := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	if _, err := e.b.Silence(ctx, GroupID(w.GroupKey), time.Hour, agent, "expected"); err == nil || len(e.am.created) != 0 {
		t.Fatalf("an agent's silence went to a plain silencer: %v %v", err, e.am.created)
	}
}

// TestSilenceAgainReplaces checks that silencing a silenced alert again replaces its silence (ending
// the one before, so that the new end holds, sooner or later), that an agent's silence is recorded
// beside a person's without taking its place or ending it, and that a silence made by labels, which may
// cover other alerts, is never ended for one alert.
func TestSilenceAgainReplaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	agent := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	// a person's silence replaces an agent's, which muted nothing
	if _, err := e.b.Silence(ctx, id, time.Hour, agent, "expected while the deploy runs"); err != nil {
		t.Fatal(err)
	}
	view, err := e.b.Silence(ctx, id, 4*time.Hour, alice, "deploy runs long")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-1" || view.Silence.Kind != "person" || !slices.Equal(e.am.expired, []string{"agent-sil-1"}) {
		t.Fatalf("a person over an agent: %+v %v, ended %v", view.Silence, err, e.am.expired)
	}

	// an agent's silence leaves a person's in place, and in force
	view, err = e.b.Silence(ctx, id, 24*time.Hour, agent, "still expected")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-1" || len(e.am.agent) != 2 || len(e.am.expired) != 1 {
		t.Fatalf("an agent over a person: %+v %v, recorded %v, ended %v", view.Silence, err, e.am.agent, e.am.expired)
	}

	// a person silencing again sets a new end, sooner than the one before
	e.now = e.now.Add(time.Minute)
	view, err = e.b.Silence(ctx, id, 30*time.Minute, bob, "fixed; watching it for half an hour")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-2" || view.Silence.By != "bob" || !view.Silence.Until.Equal(e.now.Add(30*time.Minute)) ||
		!slices.Equal(e.am.expired, []string{"agent-sil-1", "sil-1"}) {
		t.Fatalf("a person over a person: %+v %v, ended %v", view.Silence, err, e.am.expired)
	}
	entries, _, err := e.st.AuditQuery(store.AuditFilter{Action: "expire_silence", Limit: 10})
	if err != nil || len(entries) != 2 || entries[0].Actor != "bob" || entries[0].Target != "sil-1" || entries[0].Detail != "replaced by sil-2" {
		t.Errorf("the replaced silences' audit: %+v %v", entries, err)
	}

	// a silence made by labels may cover other alerts too: a silence for this one does not end it
	if _, err := e.b.SilenceLabels(ctx, map[string]string{"alertname": "ServiceDown"}, time.Hour, alice, "every ServiceDown"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Silence(ctx, id, time.Hour, alice, "this one"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(e.am.expired, "sil-3") {
		t.Errorf("a silence made by labels was ended for one alert: %v", e.am.expired)
	}
}

// plainSilencer offers only what Silencer has.
type plainSilencer struct{ Silencer }
