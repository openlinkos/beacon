package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// displayed is an environment with an alert that fires, and alice's agent ops-bot, which goes by display.
func displayed(t *testing.T, display string) (*env, string) {
	t.Helper()
	e := newEnv(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "ops-bot", DisplayName: display, Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	w := hook("firing", "critical", "f1")
	if err := e.b.HandleWebhook(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	return e, GroupID(w.GroupKey)
}

func (e *env) cardOf(t *testing.T, id string) string {
	t.Helper()
	g, ok := e.st.Group(id)
	if !ok {
		t.Fatal("no alert")
	}
	return cardText(e.b.card(context.Background(), &g))
}

// The card, the buttons' messages, the chat and the plain texts call an agent by its display name; the alert keeps who
// it is, so that a person takes it over and the agent still counts as its holder after the name changes.
func TestAgentDisplayNameOnAlerts(t *testing.T) {
	e, id := displayed(t, "Night watch")
	ctx := context.Background()
	agent := ActorOf(store.Principal{User: "alice", Agent: "ops-bot"}, "mcp")
	v, err := e.b.Ack(ctx, id, agent, "looking into it")
	if err != nil || v.Ack.By != "alice / ops-bot" {
		t.Fatalf("acknowledged: %+v %v", v.Ack, err)
	}
	if _, err := e.b.AddNote(ctx, id, agent, "The disk is full."); err != nil {
		t.Fatal(err)
	}
	if card := e.cardOf(t, id); !strings.Contains(card, "Acknowledged by alice / Night watch at") || strings.Contains(card, "ops-bot") {
		t.Errorf("the card: %s", card)
	}
	g, _ := e.st.Group(id)
	if said := strings.Join(e.b.chatState(&g), "\n"); !strings.Contains(said, "Acknowledged by alice / Night watch at") {
		t.Errorf("a message with buttons: %s", said)
	}
	if chat := strings.Join(e.bot.texts, "\n"); !strings.Contains(chat, "alice / Night watch acknowledged") || strings.Contains(chat, "ops-bot") {
		t.Errorf("the chat: %s", chat)
	}

	if _, err := e.st.UpdateAgent("ops-bot", func(a *store.Agent) error { a.DisplayName = "Day watch"; return nil }); err != nil {
		t.Fatal(err)
	}
	if card := e.cardOf(t, id); !strings.Contains(card, "Acknowledged by alice / Day watch at") || strings.Contains(card, "Night watch") {
		t.Errorf("the card after a new name: %s", card)
	}
	if again, err := e.b.AckWith(ctx, id, agent, "", AckOptions{TakeOver: true}); err != nil || again.Ack.From != "" {
		t.Errorf("the agent took the alert over from itself: %+v %v", again.Ack, err)
	}
	g, _ = e.st.Group(id)
	alice := Actor{Name: "alice", Via: "console", Key: "user:alice"}
	taken, err := e.b.AckWith(ctx, id, alice, "", AckOptions{TakeOver: true, Expected: ackVersion(&g)})
	if err != nil || taken.Ack.By != "alice" || taken.Ack.From != "alice / ops-bot" {
		t.Errorf("a person takes it over: %+v %v", taken.Ack, err)
	}
	if chat := e.bot.texts[len(e.bot.texts)-1]; !strings.Contains(chat, "from alice / Day watch via") {
		t.Errorf("the chat of the takeover: %s", chat)
	}
	log, _, err := e.st.AuditQuery(store.AuditFilter{Actor: "alice / ops-bot", Limit: 10})
	if err != nil || len(log) != 3 {
		t.Errorf("the log of the agent, two acknowledgements and a note: %+v %v", log, err)
	}
	if _, err := e.b.Silence(ctx, id, 2*time.Hour, agent, "maintenance"); err != nil {
		t.Fatal(err)
	}
	if card := e.cardOf(t, id); !strings.Contains(card, "by alice / Day watch") {
		t.Errorf("the card of a silence: %s", card)
	}
}

// A display name is text somebody typed: it draws nothing on a card and calls nobody in the chat.
func TestAgentDisplayNameIsText(t *testing.T) {
	name := "<at id=all></at> **[x](https://evil.example.com)**"
	e, id := displayed(t, name)
	if _, err := e.b.Ack(context.Background(), id, ActorOf(store.Principal{User: "alice", Agent: "ops-bot"}, "mcp"), ""); err != nil {
		t.Fatal(err)
	}
	g, _ := e.st.Group(id)
	raw := e.b.handling(&g, e.now, func(s string) string { return s })
	if len(raw) != 1 || !strings.Contains(raw[0], name) {
		t.Fatalf("who has it: %q", raw)
	}
	said := e.b.handling(&g, e.now, mdEscape)[0]
	quoted, err := json.Marshal(said) // as the card's JSON has it
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(said, "<at") || strings.Contains(said, "**[") || !strings.Contains(e.cardOf(t, id), string(quoted[1:len(quoted)-1])) {
		t.Errorf("on the card: %s", said)
	}
	if chat := strings.Join(e.bot.texts, "\n"); !strings.Contains(chat, "alice / ") || strings.Contains(chat, "<at") {
		t.Errorf("in the chat: %s", chat)
	}
}

// TestOwnerGivenCardNamesTheAgentAndTheGiver: the card of an owner role given on the host calls the agent by its
// display name, shows the last note under whose it is, and does not show how records name the host's command line.
func TestOwnerGivenCardNamesTheAgentAndTheGiver(t *testing.T) {
	e, _ := displayed(t, "Ops Bot")
	g := store.Group{ID: "own", Status: "firing", Severity: "warning", StartsAt: e.now,
		Labels:      map[string]string{"alertname": "OwnerRoleGiven", "service": "beacon"},
		Common:      map[string]string{"alertname": "OwnerRoleGiven", "service": "beacon"},
		Annotations: map[string]string{"summary": "alice / ops-bot was given the owner role"},
		Alerts: []store.Alert{{Fingerprint: "o1", Status: "firing", Annotations: map[string]string{"summary": "alice / ops-bot was given the owner role"},
			Labels: map[string]string{"alertname": "OwnerRoleGiven", "service": "beacon", "kind": "agent", "name": "alice / ops-bot", "by": "cli:nonroot"}}},
		Notes: []store.Note{{By: "alice / ops-bot", Via: "mcp", At: e.now, Text: "meant"}}}
	text := cardText(e.b.card(context.Background(), &g))
	for _, want := range []string{"alice / Ops Bot was given the owner role", "Given by the command line on the server", "**alice / Ops Bot**"} {
		if !strings.Contains(text, want) {
			t.Errorf("the card lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"cli:nonroot", "ops-bot"} {
		if strings.Contains(strings.ReplaceAll(text, "agents/ops-bot", ""), not) {
			t.Errorf("the card has %q:\n%s", not, text)
		}
	}
}

// TestNoteRedrawsTheCard: a note changes the card people have, which shows it under whoever left it.
func TestNoteRedrawsTheCard(t *testing.T) {
	e, id := displayed(t, "Ops Bot")
	before := len(e.fs.patches)
	if _, err := e.b.AddNote(context.Background(), id, Actor{Name: "alice / ops-bot", Via: "mcp"}, "restarted it"); err != nil {
		t.Fatal(err)
	}
	if len(e.fs.patches) != before+1 {
		t.Fatalf("the card was changed %d times for a note, not once", len(e.fs.patches)-before)
	}
	if last := cardText(e.fs.patches[len(e.fs.patches)-1]); !strings.Contains(last, "**alice / Ops Bot**") || !strings.Contains(last, "restarted it") {
		t.Errorf("the card lacks the note:\n%s", last)
	}
}
