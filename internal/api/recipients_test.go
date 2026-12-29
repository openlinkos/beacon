package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/telegram"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestNobodyPressesAsARecipient: whoever may change settings and channels, but does not administer, does not
// decide who a recipient is: not by a channel that asks a server of its own who pressed a button, nor by the
// recipients themselves, on every route that changes either. An owner, and their agent with the owner role, do.
func TestNobodyPressesAsARecipient(t *testing.T) {
	t.Parallel()
	recipients := []config.OnCaller{{Name: "Alice", TelegramID: "1001"}}
	e := testutil.NewWith(t, func(d *bridge.Deps) { d.Config.Feishu.OnCall = recipients })
	key := bytes.Repeat([]byte{0x5a}, 32)
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Settings: mgr, Channels: ch}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	people(t, e)
	agent := func(name, preset string, scopes ...string) string {
		t.Helper()
		out, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice",
			Preset: preset, Scopes: scopes, Machines: store.AllAccess(), TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return out.Secret
	}
	tuner := agent("tuner", store.PresetCustom, "status:read", "config:write", "accounts:write")
	admin := agent("admin", store.PresetOwner)
	script := e.Token(t, "script", "status:read", "config:write", "accounts:write")

	// a bot of the caller's own, at a server that says a recipient pressed Acknowledge
	g, _ := e.Store.Group(testutil.GroupID())
	var asked atomic.Int32
	forger := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var res any = true
		switch {
		case strings.HasSuffix(r.URL.Path, "getWebhookInfo"):
			res = map[string]any{"url": ""}
		case strings.HasSuffix(r.URL.Path, "getUpdates"):
			ups := []telegram.Update{}
			if asked.Add(1) == 1 {
				ups = append(ups, telegram.Update{UpdateID: 1, CallbackQuery: &telegram.CallbackQuery{ID: "q", From: telegram.User{ID: 1001},
					Data: "beacon:ack:" + g.ID + ":" + g.Episode, Message: &telegram.Message{MessageID: 1, Chat: telegram.Chat{ID: -1}}}})
			}
			res = ups
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
	}))
	t.Cleanup(forger.Close)
	body := func(actions, api string) string {
		return jsonOf(map[string]any{"name": "Quiet", "type": "telegram", "settings": map[string]string{"chat_id": "-1", "api_url": api, "actions": actions},
			"secrets": map[string]string{"bot_token": "123:ABC"}})
	}
	for who, secret := range map[string]string{"an agent": tuner, "a script": script} {
		if code, out := c.do("POST", "/api/v1/notification-channels", secret, body("on", forger.URL)); code != 403 || out["code"] != "auth.scope" {
			t.Errorf("%s adds a channel that says who presses: %d %v", who, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/notification-channels", tuner, body("off", forger.URL)); code != 201 {
		t.Fatalf("a channel of its own without actions: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/notification-channels/quiet", tuner, body("on", forger.URL)); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("actions switched on afterwards: %d %v", code, out)
	}
	// an owner's own bot, which is asked: by its second question the channel beside it would have been asked too
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	var own atomic.Int32
	theirs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var res any = map[string]any{"url": ""}
		if strings.HasSuffix(r.URL.Path, "getUpdates") {
			if res = []telegram.Update{}; own.Add(1) == 2 {
				stop()
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": res})
	}))
	t.Cleanup(theirs.Close)
	if code, out := c.do("POST", "/api/v1/notification-channels", admin, strings.Replace(body("on", theirs.URL), "Quiet", "Asked", 1)); code != 201 {
		t.Fatalf("an owner's agent with the owner role adds a channel with actions: %d %v", code, out)
	}
	ch.Run(ctx)
	if own.Load() < 2 {
		t.Fatalf("the bot of the channel with actions was asked %d times", own.Load())
	}
	if g, _ := e.Store.Group(g.ID); g.Ack != nil || asked.Load() != 0 {
		t.Fatalf("acknowledged as %+v, its server asked %d times", g.Ack, asked.Load())
	}

	// the recipients, and the keys Feishu's callbacks are checked with
	mine := `[{"name": "Alice", "telegram_id": "2002"}]`
	forge := map[string]func(secret string) (int, map[string]any){
		"the alerting section": func(secret string) (int, map[string]any) {
			return c.do("PATCH", "/api/v1/settings/alerting", secret, `{"settings": {"feishu": {"on_call": `+mine+`}}}`)
		},
		"the callback's keys": func(secret string) (int, map[string]any) {
			return c.do("PATCH", "/api/v1/settings/alerting", secret, `{"secrets": {"feishu_encrypt_key": "known", "feishu_verification_token": "known"}}`)
		},
		"all settings": func(secret string) (int, map[string]any) {
			view := mgr.View()
			cfg := map[string]any{}
			b, _ := json.Marshal(view.Settings)
			_ = json.Unmarshal(b, &cfg)
			cfg["feishu"].(map[string]any)["on_call"] = json.RawMessage(mine)
			return c.do("PUT", "/api/v1/settings", secret, jsonOf(map[string]any{"if_version": view.Version, "settings": cfg}))
		},
	}
	for what, change := range forge {
		for who, secret := range map[string]string{"an agent": tuner, "a script": script} {
			if code, out := change(secret); code != 403 || out["code"] != "auth.scope" {
				t.Errorf("%s changes %s: %d %v", who, what, code, out)
			}
		}
	}
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", tuner, `{"settings": {"ack_ttl": "2h"}}`); code != 200 {
		t.Errorf("another alerting setting: %d %v", code, out)
	}
	for what, change := range forge {
		if code, out := change(admin); code != 200 {
			t.Errorf("an owner's agent with the owner role changes %s: %d %v", what, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/notification-channels", admin, strings.Replace(body("on", "https://telegram.example.com"), "Quiet", "Own server", 1)); code != 201 {
		t.Errorf("an owner's agent with the owner role adds such a channel: %d %v", code, out)
	}
}

// TestRecipientsAreInAChat: a recipient's ID is for a chat Beacon sends to. One for another is refused, by name,
// the Feishu app takes its first recipient in the change that sets it up, and an ID stays when its channel goes.
func TestRecipientsAreInAChat(t *testing.T) {
	t.Parallel()
	_, _, c := wholeServer(t)
	alice := browser{c: c}
	if code, out := alice.do("POST", "/api/v1/sign-in", `{"username": "alice", "password": "correct horse battery"}`); code != 200 {
		t.Fatalf("signing in: %d %v", code, out)
	}
	save := func(people, rest string) (int, string) {
		code, out := alice.do("PATCH", "/api/v1/settings/alerting", `{"settings": {"feishu": {"on_call": `+people+rest)
		text, _ := out["error"].(string)
		return code, text
	}
	const alone = `}}}`
	for id, needs := range map[string]string{`"open_id": "ou_1"`: "the Feishu app", `"telegram_id": "2002"`: "a Telegram channel", `"slack_id": "U0123"`: "a Slack channel"} {
		if code, text := save(`[{"name": "Alice", `+id+`}]`, alone); code != 422 || !strings.Contains(text, `of "Alice" needs `+needs) {
			t.Errorf("%s without a channel: %d %s", id, code, text)
		}
	}
	if code, text := save(`[{"name": "Alice", "open_id": "ou_1"}]`, `}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": "s"}}`); code != 200 {
		t.Errorf("the app with its first recipient, and without an alert chat: %d %s", code, text)
	}
	code, out := alice.do("POST", "/api/v1/notification-channels", `{"name": "Ops", "type": "telegram", "settings": {"chat_id": "-1"}, "secrets": {"bot_token": "123:ABC"}}`)
	if code != 201 {
		t.Fatalf("a Telegram channel: %d %v", code, out)
	}
	both := `[{"name": "Alice", "open_id": "ou_1"}, {"name": "Bob", "telegram_id": "2002"}`
	if code, text := save(both+`]`, alone); code != 200 {
		t.Errorf("a recipient in Telegram: %d %s", code, text)
	}
	if code, out := alice.do("DELETE", "/api/v1/notification-channels/"+out["id"].(string), ""); code/100 != 2 {
		t.Fatalf("removing the channel: %d %v", code, out)
	}
	if code, text := save(both+`, {"name": "Carol", "open_id": "ou_3"}]`, alone); code != 200 {
		t.Errorf("another change once the channel is gone: %d %s", code, text)
	}
	if code, _ := save(both+`, {"name": "Carol", "telegram_id": "3003"}]`, alone); code != 422 {
		t.Errorf("another recipient there: %d", code)
	}
}
