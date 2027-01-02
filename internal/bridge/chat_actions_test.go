package bridge

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

func TestChatButtonData(t *testing.T) {
	for _, c := range []ChatButton{{Action: "ack"}, {Action: "silence", For: time.Hour}, {Action: "silence", For: 24 * time.Hour}, {Action: "silence", For: UntilResolved}} {
		data := c.Data("0123456789ab", "0123456789abcdef")
		if len(data) > 64 {
			t.Errorf("%s is longer than Telegram's 64 bytes", data)
		}
		p, ok := ParseChatData(data)
		if !ok || p.Action != c.Action || p.For != c.For || p.Group != "0123456789ab" || p.Episode != "0123456789abcdef" {
			t.Errorf("%s read back as %+v %v", data, p, ok)
		}
	}
	for _, bad := range []string{"", "ack:g:e", "beacon:ack:g", "beacon:note:g:e", "beacon:silence:g:e", "beacon:silence:g:e:48h", "beacon:silence:g:e:720h", "beacon:silence:g:e:-1h", "beacon:ack::e"} {
		if p, ok := ParseChatData(bad); ok {
			t.Errorf("%q read as %+v", bad, p)
		}
	}
}

// chatEnv is newEnv with Alice on call in Telegram and Slack too, and an alert firing.
func chatEnv(t *testing.T) (*env, store.Group) {
	t.Helper()
	e := newEnv(t)
	alice := config.OnCaller{OpenID: "ou_a", Name: "Alice", TelegramID: "1001", SlackID: "U0ALICE"}
	e.b.d.Config.Feishu.OnCall = []config.OnCaller{alice, {Name: "Bob", TelegramID: "1002"}}
	if err := e.b.HandleWebhook(context.Background(), hook("firing", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	g, _ := e.st.Group(GroupID(hook("firing", "critical").GroupKey))
	return e, g
}

func TestChatActionAcknowledgesForThePersonOnCall(t *testing.T) {
	e, g := chatEnv(t)
	ctx := context.Background()
	if got := e.b.ChatButtons(g.ID, g.Episode); len(got) != 5 || got[0].Action != "ack" || got[1].For != UntilResolved || got[4].For != 24*time.Hour {
		t.Fatalf("a firing alert's buttons: %+v", got)
	}
	if got := e.b.ChatButtons(g.ID, "earlier"); got != nil {
		t.Errorf("another episode's buttons: %+v", got)
	}
	audits := len(e.st.AuditLog(100))

	// a stranger, and an on-call person by another chat's id, are refused and change nothing
	for _, p := range []ChatPress{
		{Via: "telegram", UserID: "999", Action: "ack", Group: g.ID, Episode: g.Episode},
		{Via: "slack", UserID: "1001", Action: "ack", Group: g.ID, Episode: g.Episode},
		{Via: "feishu", UserID: "ou_a", Action: "ack", Group: g.ID, Episode: g.Episode},
	} {
		a := e.b.ChatAction(ctx, p)
		if !a.Refused || a.Update || a.Text != "Only recipients can act on alerts" {
			t.Errorf("%+v: %+v", p, a)
		}
	}
	if now, _ := e.st.Group(g.ID); now.Ack != nil || len(e.st.AuditLog(100)) != audits {
		t.Fatalf("a refused press did something: %+v", now.Ack)
	}
	// an earlier episode's message is refused
	if a := e.b.ChatAction(ctx, ChatPress{Via: "telegram", UserID: "1001", Action: "ack", Group: g.ID, Episode: "earlier"}); !a.Refused || a.Update {
		t.Errorf("earlier episode: %+v", a)
	}

	patches := len(e.fs.patches)
	a := e.b.ChatAction(ctx, ChatPress{Via: "telegram", UserID: "1001", Action: "ack", Group: g.ID, Episode: g.Episode})
	if a.Refused || !a.Update || a.Text != "Acknowledged" || len(a.State) != 1 || a.State[0] != "Acknowledged by Alice at 10:00" {
		t.Fatalf("ack: %+v", a)
	}
	if len(a.Buttons) != 4 || slices.ContainsFunc(a.Buttons, func(b ChatButton) bool { return b.Action == "ack" }) {
		t.Errorf("an acknowledged alert's buttons: %+v", a.Buttons)
	}
	now, _ := e.st.Group(g.ID)
	if now.Ack == nil || now.Ack.By != "Alice" || now.Ack.Via != "telegram" || !now.Ack.StopsEscalation() {
		t.Fatalf("acknowledgement: %+v", now.Ack)
	}
	if now.HumanAcknowledgement == nil || now.HumanAcknowledgement.Via != "telegram" {
		t.Errorf("a person's acknowledgement in the outcome: %+v", now.HumanAcknowledgement)
	}
	log := e.st.AuditLog(1)
	if len(log) != 1 || log[0].Actor != "Alice" || log[0].Via != "telegram" || log[0].Action != "ack" || log[0].Target != g.ID {
		t.Errorf("audit: %+v", log)
	}
	if len(e.fs.patches) != patches+1 || !strings.Contains(cardText(e.fs.patches[len(e.fs.patches)-1]), "**Alice**") {
		t.Errorf("the Feishu card shows the acknowledgement: %d patches", len(e.fs.patches)-patches)
	}
	if n := len(e.bot.texts); n == 0 || e.bot.texts[n-1] != `Alice acknowledged "git.example.com is down" via Telegram` {
		t.Errorf("echo: %q", e.bot.texts)
	}

	// Bob is on call in Telegram only: refused in Slack, he takes the alert over from Telegram
	if a := e.b.ChatAction(ctx, ChatPress{Via: "slack", UserID: "U0BOB", Action: "silence", For: time.Hour, Group: g.ID, Episode: g.Episode}); !a.Refused {
		t.Errorf("Bob has no Slack id: %+v", a)
	}
	a = e.b.ChatAction(ctx, ChatPress{Via: "telegram", UserID: "1002", Action: "ack", Group: g.ID, Episode: g.Episode})
	if a.Refused || e.st.AuditLog(1)[0].Action != "takeover" || !strings.Contains(e.st.AuditLog(1)[0].Detail, "from Alice") {
		t.Errorf("takeover: %+v %+v", a, e.st.AuditLog(1))
	}

	// Alice silences it from Slack: no buttons are left
	a = e.b.ChatAction(ctx, ChatPress{Via: "slack", UserID: "U0ALICE", Action: "silence", For: 4 * time.Hour, Group: g.ID, Episode: g.Episode})
	if a.Refused || a.Text != "Silenced for 4 h" || len(a.Buttons) != 0 || !slices.ContainsFunc(a.State, func(s string) bool { return strings.HasPrefix(s, "Silenced until") }) {
		t.Fatalf("silence: %+v", a)
	}
	if log := e.st.AuditLog(1); log[0].Via != "slack" || log[0].Action != "silence" || log[0].Actor != "Alice" {
		t.Errorf("silence audit: %+v", log)
	}
	if len(e.am.created) != 1 || len(e.am.recorded) != 0 {
		t.Errorf("a person's silence mutes the alert: %+v %+v", e.am.created, e.am.recorded)
	}

	// once resolved, the message says so and a press does nothing
	e.now = e.now.Add(time.Minute)
	_ = e.b.HandleWebhook(ctx, hook("resolved", "critical", "f1"))
	a = e.b.ChatAction(ctx, ChatPress{Via: "telegram", UserID: "1001", Action: "ack", Group: g.ID, Episode: g.Episode})
	if !a.Refused || !a.Update || len(a.Buttons) != 0 || len(a.State) != 1 || !strings.HasPrefix(a.State[0], "Resolved at") {
		t.Errorf("resolved: %+v", a)
	}
}

// Silenced until the alert resolves from a chat: the message and the alert chat say so, and no button that silences is
// left.
func TestChatActionSilencesUntilResolved(t *testing.T) {
	e, g := chatEnv(t)
	a := e.b.ChatAction(t.Context(), ChatPress{Via: "telegram", UserID: "1001", Action: "silence", For: UntilResolved, Group: g.ID, Episode: g.Episode})
	if a.Refused || a.Text != "Silenced until resolved" || len(a.Buttons) != 0 || !slices.Equal(a.State, []string{"Silenced by Alice until resolved"}) {
		t.Fatalf("%+v", a)
	}
	if now, _ := e.st.Group(g.ID); !now.Silence.UntilResolved || !now.Silence.Pauses(e.now) || e.am.made[0].UntilResolved != g.ID {
		t.Errorf("silence %+v, made %+v", now.Silence, e.am.made)
	}
	if n := len(e.bot.texts); e.bot.texts[n-1] != `Alice silenced "git.example.com is down" until resolved via Telegram` {
		t.Errorf("echo: %q", e.bot.texts)
	}
}
