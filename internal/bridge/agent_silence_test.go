package bridge

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAgentPausesPeople checks that an agent's acknowledgement and its silence do what a person's do: the
// Pushover emergency in flight is cancelled, nobody is called while it holds, the card says who has the alert
// and offers no button that is done with, and once it ends people are told again.
func TestAgentPausesPeople(t *testing.T) {
	person, agent := Actor{Name: "alex", Via: "console", Key: "user:alex"}, ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	for _, who := range []Actor{person, agent} {
		for _, silence := range []bool{false, true} {
			t.Run(who.Name+map[bool]string{false: " acknowledges", true: " silences"}[silence], func(t *testing.T) {
				e := newEnv(t)
				ctx := context.Background()
				w := hook("firing", "critical", "f1")
				if err := e.b.HandleWebhook(ctx, w); err != nil {
					t.Fatal(err)
				}
				id := GroupID(w.GroupKey)
				e.now = e.now.Add(15 * time.Minute)
				e.b.Tick(ctx)
				if len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 {
					t.Fatalf("nobody has it: %d buzzes, %d pages", len(e.fs.buzzes), len(e.push.sent))
				}

				view, err := e.b.Ack(ctx, id, who, "looking")
				if silence {
					view, err = e.b.Silence(ctx, id, 4*time.Hour, who, "expected while the deploy runs")
				}
				if err != nil || !view.Ack.StopsEscalation() || view.Ack.By != who.Name || view.Ack.Kind != actorKind(who) || len(e.push.cancelled) != 1 {
					t.Fatalf("acknowledged %+v %v, cancelled %v", view.Ack, err, e.push.cancelled)
				}
				if silence && (!view.Silence.Pauses(e.now) || view.Silence.Kind != actorKind(who) || len(e.am.created) != 1 || len(e.am.recorded) != 0) {
					t.Fatalf("silenced %+v, muting %v, recorded %v", view.Silence, e.am.created, e.am.recorded)
				}
				if got := e.b.Summarize().Acknowledged; got != 1 {
					t.Errorf("%d acknowledged", got)
				}
				g, _ := e.st.Group(id)
				card := cardText(e.b.card(ctx, &g))
				state := "**Handling**: Acknowledged by " + who.Name + " at 10:15: looking"
				if silence {
					state += " · Silenced until 14:15 by " + who.Name
				}
				if !strings.Contains(card, state) || strings.Contains(card, `"value":"ack"`) || strings.Contains(card, `"value":"1h"`) == silence {
					t.Errorf("the card: %s", card)
				}
				if said := e.bot.texts[len(e.bot.texts)-1]; strings.Contains(said, "still notified") {
					t.Errorf("the chat: %s", said)
				}

				e.now = e.now.Add(4*time.Hour - time.Minute)
				e.b.Tick(ctx)
				if g, _ = e.st.Group(id); len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 || len(e.fs.sends) != 1 || !g.Ack.StopsEscalation() {
					t.Fatalf("within four hours: %d buzzes, %d pages, %d cards, acknowledged %+v", len(e.fs.buzzes), len(e.push.sent), len(e.fs.sends), g.Ack)
				}
				e.now = e.now.Add(2 * time.Minute)
				e.b.Tick(ctx)
				if g, _ = e.st.Group(id); g.Ack != nil || g.Silence != nil || len(e.fs.sends) != 2 {
					t.Fatalf("after four hours: acknowledged %+v, silenced %+v, %d cards", g.Ack, g.Silence, len(e.fs.sends))
				}
				e.now = e.now.Add(15 * time.Minute)
				e.b.Tick(ctx)
				if len(e.fs.buzzes) != 2 || len(e.push.sent) != 2 {
					t.Errorf("escalation starts over: %d buzzes, %d pages", len(e.fs.buzzes), len(e.push.sent))
				}
			})
		}
	}
}

// TestSilenceAgainReplaces checks that silencing a silenced alert again replaces its silence (ending
// the one before, so that the new end holds, sooner or later), a person's and an agent's alike, that a token's
// silence is recorded beside one that holds without taking its place or ending it, and that a silence made by
// labels, which may cover other alerts, is never ended for one alert.
func TestSilenceAgainReplaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	token := ActorOf(store.Principal{Token: "ci"}, "api")
	agent := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	// a person's silence replaces a token's, which muted nothing
	if _, err := e.b.Silence(ctx, id, time.Hour, token, "expected while the deploy runs"); err != nil {
		t.Fatal(err)
	}
	view, err := e.b.Silence(ctx, id, 4*time.Hour, alice, "deploy runs long")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-1" || view.Silence.Kind != "person" || !slices.Equal(e.am.expired, []string{"recorded-1"}) {
		t.Fatalf("a person over a token: %+v %v, ended %v", view.Silence, err, e.am.expired)
	}

	// a token's silence leaves a person's in place, and in force
	view, err = e.b.Silence(ctx, id, 24*time.Hour, token, "still expected")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-1" || len(e.am.recorded) != 2 || len(e.am.expired) != 1 {
		t.Fatalf("a token over a person: %+v %v, recorded %v, ended %v", view.Silence, err, e.am.recorded, e.am.expired)
	}

	// an agent's replaces a person's, as another person's does
	view, err = e.b.Silence(ctx, id, 2*time.Hour, agent, "the deploy is nearly done")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-2" || view.Silence.Kind != "agent" || !slices.Equal(e.am.expired, []string{"recorded-1", "sil-1"}) {
		t.Fatalf("an agent over a person: %+v %v, ended %v", view.Silence, err, e.am.expired)
	}

	// silencing again sets a new end, sooner than the one before
	e.now = e.now.Add(time.Minute)
	view, err = e.b.Silence(ctx, id, 30*time.Minute, bob, "fixed; watching it for half an hour")
	if err != nil || view.Silence == nil || view.Silence.ID != "sil-3" || view.Silence.By != "bob" || !view.Silence.Until.Equal(e.now.Add(30*time.Minute)) ||
		!slices.Equal(e.am.expired, []string{"recorded-1", "sil-1", "sil-2"}) {
		t.Fatalf("a person over an agent: %+v %v, ended %v", view.Silence, err, e.am.expired)
	}
	entries, _, err := e.st.AuditQuery(store.AuditFilter{Action: "expire_silence", Limit: 10})
	if err != nil || len(entries) != 3 || entries[0].Actor != "bob" || entries[0].Target != "sil-2" || entries[0].Detail != "replaced by sil-3" {
		t.Errorf("the replaced silences' audit: %+v %v", entries, err)
	}

	// a silence made by labels may cover other alerts too: a silence for this one does not end it
	if _, err := e.b.SilenceLabels(ctx, map[string]string{"alertname": "ServiceDown"}, time.Hour, alice, "every ServiceDown"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Silence(ctx, id, time.Hour, alice, "this one"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(e.am.expired, "sil-4") {
		t.Errorf("a silence made by labels was ended for one alert: %v", e.am.expired)
	}
}
