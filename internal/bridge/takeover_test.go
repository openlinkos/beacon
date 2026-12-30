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

// A person takes an alert over from an agent and from another person; a token of its own may not take it
// over from anyone, and a takeover made on a view that has since changed is refused.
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
	if _, err := e.b.AckWith(ctx, id, token, "mine now", AckOptions{TakeOver: true}); !errors.Is(err, ErrTakeOverDenied) {
		t.Fatalf("a token took the alert over: %v", err)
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
	// A token cannot take over from a person; an agent's acknowledgement that does not ask to is recorded beside hers.
	if _, err := e.b.AckWith(ctx, id, token, "", AckOptions{TakeOver: true, Expected: byAlice.AckVersion}); !errors.Is(err, ErrTakeOverDenied) {
		t.Fatalf("a token took over from a person: %v", err)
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
	var from []string
	for _, ev := range recordOf(t, e.b, id) {
		if ev.Kind == "acknowledged" && ev.From != "" {
			from = append(from, ev.By+"<"+ev.From)
		}
	}
	if strings.Join(from, ",") != "alice<alex / oncall,bob<alice" {
		t.Fatalf("takeovers in the record: %q", from)
	}

	// Resolved, nothing can be taken over.
	if err := e.b.HandleWebhook(ctx, hook("resolved", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.AckWith(ctx, id, alice, "", AckOptions{TakeOver: true}); !errors.Is(err, ErrNotFiring) {
		t.Fatalf("took over a resolved alert: %v", err)
	}
}

// An agent takes an alert over from another agent and from a person as a person does: it holds the alert then,
// and pauses notifications for four hours of its own. Without asking to take over, its acknowledgement is
// recorded beside the holder's.
func TestAgentTakesOver(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	oncall := ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp")
	claude := ActorOf(store.Principal{User: "alice", Agent: "claude"}, "mcp")
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	take := func(who Actor, note string) *store.Ack {
		t.Helper()
		v, err := e.b.AckWith(ctx, id, who, note, AckOptions{TakeOver: true})
		if err != nil {
			t.Fatal(err)
		}
		return v.Ack
	}
	if a := take(oncall, ""); a.By != "alex / oncall" || a.From != "" || !a.StopsEscalation() {
		t.Errorf("held by nobody: %+v", a)
	}
	beside, err := e.b.Ack(ctx, id, claude, "")
	if err != nil || beside.Ack.By != "alex / oncall" {
		t.Errorf("an agent's acknowledgement is recorded beside another agent's: %+v %v", beside.Ack, err)
	}
	if a := take(claude, "I know this one"); a.By != "alice / claude" || a.From != "alex / oncall" || !a.StopsEscalation() {
		t.Errorf("from an agent: %+v", a)
	}

	e.now = e.now.Add(time.Minute)
	if v, err := e.b.Ack(ctx, id, alice, "on it"); err != nil || v.Ack.From != "alice / claude" {
		t.Fatalf("a person from an agent: %+v %v", v.Ack, err)
	}
	e.now = e.now.Add(time.Hour)
	if a := take(claude, "taking it from here"); a.By != "alice / claude" || a.Kind != "agent" || a.From != "alice" || !a.At.Equal(e.now) || !a.StopsEscalation() {
		t.Fatalf("from a person: %+v", a)
	}
	e.now = e.now.Add(time.Hour)
	if beside, err = e.b.Ack(ctx, id, oncall, "here too"); err != nil || beside.Ack.By != "alice / claude" {
		t.Errorf("another agent's acknowledgement is recorded beside it: %+v %v", beside.Ack, err)
	}
	if said := e.bot.texts[len(e.bot.texts)-1]; !strings.Contains(said, "alex / oncall also acknowledged") || !strings.Contains(said, "alice / claude has it") {
		t.Errorf("the chat: %s", said)
	}
	own, err := e.b.Ack(ctx, id, claude, "restarting")
	if err != nil || own.Ack.Note != "restarting" || own.Ack.From != "" || !own.Ack.At.Equal(e.now) {
		t.Errorf("the holder's own again: %+v %v", own.Ack, err)
	}
	token := Actor{Name: "alice / claude", Via: "api", Key: "token:alice"} // named as the holder
	if v, err := e.b.Ack(ctx, id, token, ""); err != nil || v.Ack.Kind != "agent" {
		t.Errorf("a token named as the holder replaces it: %+v %v", v.Ack, err)
	}
	acked := e.now
	e.now = acked.Add(4*time.Hour - time.Minute)
	e.b.Tick(ctx)
	if g, _ := e.st.Group(id); !g.Ack.StopsEscalation() || len(e.fs.sends) != 1 {
		t.Errorf("within the agent's four hours: %+v, %d cards", g.Ack, len(e.fs.sends))
	}
	e.now = acked.Add(4*time.Hour + time.Second)
	e.b.Tick(ctx)
	if g, _ := e.st.Group(id); g.Ack != nil || len(e.fs.sends) != 2 {
		t.Errorf("the agent's acknowledgement has lapsed: %+v, %d cards", g.Ack, len(e.fs.sends))
	}
	entries, _, err := e.st.AuditQuery(store.AuditFilter{Action: "takeover", Limit: 10})
	if err != nil || len(entries) != 3 || entries[0].Actor != "alice / claude" || entries[0].Detail != "from alice: taking it from here" ||
		entries[1].Actor != "alice" || entries[2].Detail != "from alex / oncall: I know this one" {
		t.Errorf("audited: %+v %v", entries, err)
	}
}

// What an agent took over is its own, as a person's is: a rise in severity ends it, and the end of the silence
// that made the acknowledgement before it does not.
func TestAgentTakesOverForItself(t *testing.T) {
	ctx := context.Background()
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	for _, who := range []Actor{ActorOf(store.Principal{User: "alice", Agent: "claude"}, "mcp"), {Name: "bob", Via: "console", Key: "user:bob"}} {
		e := newEnv(t)
		if err := e.b.HandleWebhook(ctx, hook("firing", "warning", "f1")); err != nil {
			t.Fatal(err)
		}
		id := GroupID(hook("firing", "warning", "f1").GroupKey)
		if _, err := e.b.Ack(ctx, id, alice, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := e.b.AckWith(ctx, id, who, "", AckOptions{TakeOver: true}); err != nil {
			t.Fatal(err)
		}
		if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f1")); err != nil {
			t.Fatal(err)
		}
		if g, _ := e.st.Group(id); g.Severity != "critical" || g.Ack != nil {
			t.Errorf("%s, a rise in severity: %s %+v", who.Name, g.Severity, g.Ack)
		}

		e = newEnv(t)
		if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f1")); err != nil {
			t.Fatal(err)
		}
		id = GroupID(hook("firing", "critical", "f1").GroupKey)
		v, err := e.b.Silence(ctx, id, time.Hour, alice, "deploy")
		if err != nil {
			t.Fatal(err)
		}
		if v, err = e.b.AckWith(ctx, id, who, "", AckOptions{TakeOver: true}); err != nil || v.Ack.Silence != "" {
			t.Fatalf("%s, over the silence's own: %+v %v", who.Name, v.Ack, err)
		}
		if err := e.b.ExpireSilence(ctx, v.Silence.ID, alice); err != nil {
			t.Fatal(err)
		}
		if g, _ := e.st.Group(id); g.Ack == nil || g.Ack.By != who.Name || g.Silence != nil || len(e.fs.sends) != 1 {
			t.Errorf("%s, the silence ended: %+v %+v, %d cards", who.Name, g.Ack, g.Silence, len(e.fs.sends))
		}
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
