package bridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTokensDoNotStopPaging checks that a standalone token's acknowledgement, silence and maintenance
// window, whether through REST, MCP or the console, are recorded, but the buzz and the Pushover emergency
// still go out and nothing is muted, and that a person or an agent takes the alert over from it.
func TestTokensDoNotStopPaging(t *testing.T) {
	for _, via := range []string{"api", "mcp", "console"} {
		t.Run(via, func(t *testing.T) {
			e := newEnv(t)
			ctx := context.Background()
			w := hook("firing", "critical", "f1")
			if err := e.b.HandleWebhook(ctx, w); err != nil {
				t.Fatal(err)
			}
			id := GroupID(w.GroupKey)
			token := ActorOf(store.Principal{Token: "oncall-bot", Scopes: []string{"alerts:write", "maintenance:write"}}, via)

			e.now = e.now.Add(time.Minute)
			view, err := e.b.Ack(ctx, id, token, "looking")
			if err != nil || view.Ack == nil || view.Ack.StopsEscalation() {
				t.Fatalf("a token's acknowledgement: %+v %v", view.Ack, err)
			}
			view, err = e.b.Silence(ctx, id, 24*time.Hour, token, "expected while the deploy runs")
			if err != nil || view.Silence == nil || view.Silence.Pauses(e.now) {
				t.Fatalf("a token's silence: %+v %v", view.Silence, err)
			}
			m, err := e.b.ScheduleMaintenance(ctx, token, MaintenanceInput{Services: []string{"git-example-com"}, EndsAt: e.now.Add(time.Hour), Title: "Deploy"})
			if err != nil || !m.ByAgent {
				t.Fatalf("a token's maintenance window: %+v %v", m, err)
			}
			if _, err := e.b.SilenceLabels(ctx, map[string]string{"service": "git-example-com"}, time.Hour, token, "deploy"); err != nil {
				t.Fatal(err)
			}
			if len(e.am.created) != 0 || len(e.am.recorded) != 3 {
				t.Errorf("a token's silences muted alerts: muting %v, recorded %v", e.am.created, e.am.recorded)
			}
			if got := e.b.Summarize().Acknowledged; got != 0 {
				t.Errorf("a token's acknowledgement counted: %d", got)
			}
			g, _ := e.st.Group(id)
			card := cardText(e.b.card(ctx, &g))
			for _, want := range []string{"Unacknowledged · Token oncall-bot recorded an acknowledgement · Token oncall-bot recorded a silence until 10-31 10:01\\u003c/font", `"value":"ack"`, `"value":"1h"`} {
				if !strings.Contains(card, want) {
					t.Errorf("no %q on the card: %s", want, card)
				}
			}
			if said := strings.Join(e.bot.texts, "\n"); !strings.Contains(said, "(people still notified)") {
				t.Errorf("the chat: %s", said)
			}

			e.now = e.now.Add(15 * time.Minute)
			e.b.Tick(ctx)
			if len(e.fs.buzzes) != 1 || len(e.push.sent) != 1 {
				t.Fatalf("escalation stopped for a token: %d buzzes, %d pages", len(e.fs.buzzes), len(e.push.sent))
			}
			if _, err := e.b.Ack(ctx, id, token, "still on it"); err != nil {
				t.Fatal(err)
			}
			if g, _ := e.st.Group(id); len(e.push.cancelled) != 0 || g.Receipt == "" {
				t.Fatalf("a token cancelled the emergency: cancelled %v, %+v", e.push.cancelled, g)
			}

			// an agent's acknowledgement takes it from the token
			view, err = e.b.Ack(ctx, id, ActorOf(store.Principal{User: "alex", Agent: "oncall"}, "mcp"), "restarting it")
			if err != nil || !view.Ack.StopsEscalation() || view.Ack.From != "oncall-bot" || len(e.push.cancelled) != 1 {
				t.Fatalf("an agent's acknowledgement: %+v %v, cancelled %v", view.Ack, err, e.push.cancelled)
			}
			// and a person on the host's command line from the agent
			view, err = e.b.Ack(ctx, id, Actor{Name: "cli:root", Via: "cli"}, "on it")
			if err != nil || !view.Ack.StopsEscalation() || view.Ack.Kind != "person" || view.Ack.From != "alex / oncall" {
				t.Fatalf("a person's acknowledgement on the command line: %+v %v", view.Ack, err)
			}
			// and a token's later one does not take ownership from them
			if view, _ = e.b.Ack(ctx, id, token, "done"); view.Ack.By != "cli:root" {
				t.Errorf("a token's acknowledgement replaced the person's: %+v", view.Ack)
			}
			if said := e.bot.texts[len(e.bot.texts)-1]; !strings.Contains(said, "oncall-bot also acknowledged") || !strings.Contains(said, "cli:root has it") {
				t.Errorf("the chat: %s", said)
			}
		})
	}
}

// TestWhoPausesPaging checks whose acknowledgements and silences pause notifications to people: a person's
// signed in with an account, on a card or the phone, or at the command line, and an agent's; not those of a
// credential that names neither.
func TestWhoPausesPaging(t *testing.T) {
	for _, who := range []Actor{
		ActorOf(store.Principal{User: "alice"}, "console"),
		{Name: "Alice", Via: "feishu"},
		{Name: "alice", Via: "pushover"},
		{Name: "cli:root", Via: "cli"},
		ActorOf(store.Principal{User: "alice", Agent: "oncall"}, "mcp"),
		ActorOf(store.Principal{User: "alice", Agent: "oncall"}, "api"),
	} {
		if !pausesPeople(who) {
			t.Errorf("%s via %s does not pause paging", who.Name, who.Via)
		}
	}
	for _, who := range []Actor{
		ActorOf(store.Principal{Token: "oncall-bot"}, "api"),
		ActorOf(store.Principal{Token: "oncall-bot"}, "console"),
		{Name: "claude-code", Via: "mcp"},
		{Name: "oncall-bot", Via: "cli", Key: "token:oncall-bot"},
	} {
		if pausesPeople(who) {
			t.Errorf("%s via %s pauses paging", who.Name, who.Via)
		}
	}
}
