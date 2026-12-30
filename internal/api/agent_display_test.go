package api

import (
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAgentDisplayName: whoever may change an agent gives it a display name when it is made and later, and takes it
// away; it is on record with the agent's other changes, and the agent stays who it is.
func TestAgentDisplayName(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	const agents = "/api/v1/agents"
	code, out := x.do("alice", "POST", agents, `{"name": "ops-bot", "display_name": " Night watch ", "role": "operator", "machines": ["web"]}`)
	made, _ := out["agent"].(map[string]any)
	if code != 201 || made["display_name"] != "Night watch" || made["name"] != "ops-bot" || made["actor"] != "alice / ops-bot" {
		t.Fatalf("made: %d %v", code, out)
	}
	if a := x.audited("agent_create"); len(a) == 0 || a[0].Target != "ops-bot" || a[0].Detail != `alice operator named web; display name "Night watch"` {
		t.Errorf("on record: %+v", a)
	}
	if _, out := x.do("alice", "GET", agents+"/claude", ""); out["display_name"] != nil {
		t.Errorf("an agent without one: %v", out["display_name"])
	}

	bot := agents + "/ops-bot"
	set := func(who, body, want string) {
		t.Helper()
		code, out := x.do(who, "PATCH", bot, body)
		if got, _ := out["display_name"].(string); code != 200 || got != want || out["preset"] != "operator" {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	set("admin", `{"display_name": "Day \"watch\" -> owner all"}`, `Day "watch" -> owner all`) // alice's agent that administers
	set("alice", `{"machines": []}`, `Day "watch" -> owner all`)                               // left out, it stays
	set("alice", `{"display_name": ""}`, "")
	set("alice", `{"display_name": "ops-bot"}`, "")
	var details []string
	for _, a := range x.audited("agent_update") {
		details = append(details, a.Actor+": "+a.Detail)
	}
	if got := strings.Join(details, "\n"); got != `alice: operator none -> operator none; no display name
alice: operator named web -> operator none
alice / admin: operator named web -> operator named web; display name "Day \"watch\" -> owner all"` {
		t.Errorf("on record:\n%s", got)
	}
	chat := strings.Join(x.e.Bot.Texts, "\n")
	for _, want := range []string{`alice / admin set the display name of agent ops-bot to “Day "watch" -› owner all” via API`, "alice removed the display name of agent ops-bot via the console"} {
		if !strings.Contains(chat, want) {
			t.Errorf("the chat has no %q: %s", want, chat)
		}
	}

	x.refused("dana", "PATCH", bot, `{"display_name": "Mine"}`, 403, "auth.scope", "")
	x.refused("claude", "PATCH", bot, `{"display_name": "Mine"}`, 403, "auth.scope", "")
	x.refused("alice", "PATCH", bot, `{"display_name": "two\nlines"}`, 400, "bad_input", "the display name is at most 64 characters")
	x.refused("alice", "PATCH", bot, `{"display_name": "`+strings.Repeat("x", 65)+`"}`, 400, "bad_input", "")
	x.refused("alice", "PATCH", bot, `{"display_name": "Claude"}`, 409, "agent.display_name_taken", "alice's agent claude goes by it")
	x.refused("alice", "POST", agents, `{"name": "third", "display_name": "claude", "role": "readonly"}`, 409, "agent.display_name_taken", "")
	set("alice", `{"display_name": "Third"}`, "Third")
	x.refused("alice", "POST", agents, `{"name": "third", "role": "readonly"}`, 409, "agent.exists", "")
	if code, out := x.do("dana", "POST", agents, `{"name": "danas", "display_name": "Third", "role": "readonly"}`); code != 201 {
		t.Errorf("another person's agent of the same display name: %d %v", code, out)
	}
	before, _ := x.e.Store.Agent("ops-bot")
	x.refused("alice", "PATCH", bot, `{"display_name": "Late", "if_version": 1}`, 409, "agent.changed", "")
	if a, _ := x.e.Store.Agent("ops-bot"); a.DisplayName != before.DisplayName || a.Version != before.Version {
		t.Errorf("refused, and changed: %+v", a)
	}
}

// TestAgentDisplayNameKeepsWhoItIs: with a display name, an agent signs in as before, records and filters have its name,
// and a person takes an alert over from it. The console is told what to show in its place, of the agents a person
// reads of and no other.
func TestAgentDisplayNameKeepsWhoItIs(t *testing.T) {
	t.Parallel()
	x := newAccessEnv(t)
	for name, display := range map[string]string{"claude": "Night watch", "admin": "Desk", "helper": "Reader"} {
		if _, err := x.e.Store.UpdateAgent(name, func(a *store.Agent) error { a.DisplayName = display; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	names := func(who string) map[string]any {
		t.Helper()
		_, me := x.do(who, "GET", "/api/v1/me", "")
		out, _ := me["agent_names"].(map[string]any)
		return out
	}
	if _, me := x.do("claude", "GET", "/api/v1/me", ""); me["name"] != "alice / claude" || me["display_name"] != "Night watch" || me["agent_names"] != nil {
		t.Errorf("the agent about itself: %v", me)
	}
	if got := names("alice"); len(got) != 3 || got["dana / helper"] != "Reader" || got["alice / claude"] != "Night watch" {
		t.Errorf("an owner is told of %v", got)
	}
	if got := names("dana"); len(got) != 1 || got["dana / helper"] != "Reader" {
		t.Errorf("dana is told of %v", got)
	}

	alert := "/api/v1/alerts/" + testutil.GroupID()
	code, out := x.do("claude", "POST", alert+"/ack", `{"note": "looking into it"}`)
	if ack, _ := out["ack"].(map[string]any); code != 200 || ack["by"] != "alice / claude" {
		t.Fatalf("acknowledged: %d %v", code, out)
	}
	if got := names("dana"); len(got) != 2 || got["alice / claude"] != "Night watch" {
		t.Errorf("dana, who reads the alert, is told of %v", got)
	}
	for actor, want := range map[string]float64{"alice / claude": 1, "alice / Night watch": 0, "Night watch": 0} {
		code, out := x.do("alice", "GET", "/api/v1/audit?action=ack&actor="+url.QueryEscape(actor), "")
		if code != 200 || out["total"] != want {
			t.Errorf("the log of %s: %d %v", actor, code, out)
		}
	}
	code, out = x.do("dana", "POST", alert+"/ack", `{"takeover": true}`)
	if ack, _ := out["ack"].(map[string]any); code != 200 || ack["by"] != "dana" || ack["from"] != "alice / claude" {
		t.Errorf("a person takes it over: %d %v", code, out)
	}
	if a := x.audited("takeover"); len(a) != 1 || !strings.HasPrefix(a[0].Detail, "from alice / claude") {
		t.Errorf("on record: %+v", a)
	}
	if chat := x.e.Bot.Texts[len(x.e.Bot.Texts)-1]; !strings.Contains(chat, "from alice / Night watch") {
		t.Errorf("the chat: %s", chat)
	}
}
