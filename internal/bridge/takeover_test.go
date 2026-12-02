package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
)

// A person takes an alert over from an agent and from another person; an agent or a token may not take
// it over from anyone, and a takeover made on a view that has since changed is refused.
func TestTakeOver(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	agent := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	token := ActorOf(store.Principal{Token: "ci"}, "api")
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	bob := Actor{Name: "bob", Via: "console", Key: "user:bob"}

	byAgent, err := e.b.Ack(ctx, id, agent, "looking into it")
	if err != nil || byAgent.Ack.Kind != "agent" || byAgent.AckVersion == "" {
		t.Fatalf("agent acknowledgement: %+v, %v", byAgent.Ack, err)
	}
	for _, who := range []Actor{agent, token} {
		if _, err := e.b.AckWith(ctx, id, who, "mine now", AckOptions{TakeOver: true}); !errors.Is(err, ErrTakeOverDenied) {
			t.Fatalf("%s took the alert over: %v", who.Name, err)
		}
	}

	e.now = e.now.Add(time.Minute)
	byAlice, err := e.b.AckWith(ctx, id, alice, "taking it from the agent", AckOptions{TakeOver: true, Expected: byAgent.AckVersion})
	if err != nil {
		t.Fatal(err)
	}
	if a := byAlice.Ack; a.By != "alice" || a.From != "alex / oncall" || !a.StopsEscalation() || a.Note != "taking it from the agent" {
		t.Fatalf("person did not take over from the agent: %+v", a)
	}
	if byAlice.AckVersion == byAgent.AckVersion {
		t.Fatal("the acknowledgement version did not change")
	}

	// Bob read the alert while the agent held it: his takeover is refused, and nothing changes.
	if _, err := e.b.AckWith(ctx, id, bob, "stale", AckOptions{TakeOver: true, Expected: byAgent.AckVersion}); !errors.Is(err, ErrAckChanged) {
		t.Fatalf("a takeover on a stale view: %v", err)
	}
	// An agent cannot take over from a person; its plain acknowledgement is recorded beside hers.
	if _, err := e.b.AckWith(ctx, id, agent, "", AckOptions{TakeOver: true, Expected: byAlice.AckVersion}); !errors.Is(err, ErrTakeOverDenied) {
		t.Fatalf("an agent took over from a person: %v", err)
	}
	beside, err := e.b.Ack(ctx, id, agent, "still checking")
	if err != nil || beside.Ack.By != "alice" || beside.AckVersion != byAlice.AckVersion {
		t.Fatalf("an agent's acknowledgement displaced a person's: %+v, %v", beside.Ack, err)
	}

	e.now = e.now.Add(time.Minute)
	byBob, err := e.b.AckWith(ctx, id, bob, "next shift has it", AckOptions{TakeOver: true, Expected: byAlice.AckVersion})
	if err != nil || byBob.Ack.By != "bob" || byBob.Ack.From != "alice" {
		t.Fatalf("person did not take over from another person: %+v, %v", byBob.Ack, err)
	}
	// Taking over what one holds already is an acknowledgement, from nobody.
	again, err := e.b.AckWith(ctx, id, bob, "", AckOptions{TakeOver: true})
	if err != nil || again.Ack.From != "" {
		t.Fatalf("re-acknowledgement: %+v, %v", again.Ack, err)
	}

	entries, _, err := e.st.AuditQuery(store.AuditFilter{Action: "takeover", Limit: 10})
	if err != nil || len(entries) != 2 {
		t.Fatalf("takeovers audited: %+v, %v", entries, err)
	}
	if entries[0].Actor != "bob" || entries[0].Detail != "from alice: next shift has it" || entries[1].Detail != "from alex / oncall: taking it from the agent" {
		t.Fatalf("takeover audit: %+v", entries)
	}
	var echoed int
	for _, text := range e.bot.texts {
		if strings.Contains(text, "took over") {
			echoed++
		}
	}
	if echoed != 2 {
		t.Fatalf("takeovers echoed %d times: %q", echoed, e.bot.texts)
	}
	timeline, err := e.b.Timeline(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, ev := range timeline.Events {
		if ev.Kind == "acknowledged" && ev.From != "" {
			from = append(from, ev.By+"<"+ev.From)
		}
	}
	if strings.Join(from, ",") != "alice<alex / oncall,bob<alice" {
		t.Fatalf("timeline takeovers: %q", from)
	}

	// Resolved, nothing can be taken over.
	if err := e.b.HandleWebhook(ctx, hook("resolved", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.AckWith(ctx, id, alice, "", AckOptions{TakeOver: true}); !errors.Is(err, ErrNotFiring) {
		t.Fatalf("took over a resolved alert: %v", err)
	}
}

// An on-call person acknowledging on the card what an agent holds takes it over, as in the console.
func TestCardTakeOverFromAgent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	g, _ := e.st.Group(id)
	if _, err := e.b.Ack(ctx, id, ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp"), ""); err != nil {
		t.Fatal(err)
	}
	r := e.b.HandleAction(ctx, feishu.Action{OpenID: "ou_a", Value: map[string]any{"a": "ack", "g": id, "e": g.Episode}})
	if r.ToastKind != "success" {
		t.Fatalf("card acknowledgement: %+v", r)
	}
	g, _ = e.st.Group(id)
	if g.Ack.By != "Alice" || g.Ack.From != "alex / oncall" {
		t.Fatalf("card did not take over: %+v", g.Ack)
	}
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "takeover", Limit: 10})
	if len(entries) != 1 || entries[0].Via != "feishu" || !strings.HasPrefix(entries[0].Detail, "from alex / oncall: ") {
		t.Fatalf("card takeover audit: %+v", entries)
	}
}
