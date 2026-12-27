package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/slack"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/telegram"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// hasten shortens a service's listeners' timings for a test.
func hasten(s *Service) *Service {
	s.act.telegram = telegram.Timings{Wait: time.Second, RetryFirst: 20 * time.Millisecond, RetryMax: 100 * time.Millisecond, WebhookRecheck: 50 * time.Millisecond}
	s.act.slack = slack.Timings{RetryFirst: 20 * time.Millisecond, RetryMax: 100 * time.Millisecond, ReadIdle: 10 * time.Second, AgainPause: 10 * time.Millisecond}
	return s
}

// lead runs s as the leading instance until the returned stop is called, or the test ends; stop waits
// for it to have stopped.
func lead(t *testing.T, s *Service) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// eventually waits for cond, failing with what after half a minute, which nothing takes on a machine however
// busy.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// listening is how many listeners s has, once it has looked for the first time whether it needs any.
func listening(s *Service) (n int, looked bool) {
	s.act.mu.Lock()
	defer s.act.mu.Unlock()
	return len(s.act.running), s.act.running != nil
}

// pressEnv is a bridge with an alert firing and Alice on call in Telegram (1001) and Slack (U0ALICE),
// and the channels on the same store.
func pressEnv(t *testing.T) (*Service, *testutil.Env, store.Group) {
	t.Helper()
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		d.Config.Feishu.OnCall = []config.OnCaller{{Name: "Alice", TelegramID: "1001", SlackID: "U0ALICE"}}
	})
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	hasten(s)
	g, ok := e.Store.Group(testutil.GroupID())
	if !ok || g.Episode == "" {
		t.Fatal("no alert firing")
	}
	return s, e, g
}

func notifyFiring(s *Service, g store.Group) {
	s.Notify(bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "critical", Title: "hub.example.com is down", StartsAt: g.StartsAt})
}

// ---- A fake Telegram Bot API

type fakeTelegram struct {
	t       *testing.T
	token   string
	mu      sync.Mutex
	webhook string
	calls   map[string]int
	bodies  map[string][]map[string]any
	pending []telegram.Update
	next    int64
}

func newFakeTelegram(t *testing.T, token string) (*fakeTelegram, *httptest.Server) {
	f := &fakeTelegram{t: t, token: token, calls: map[string]int{}, bodies: map[string][]map[string]any{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeTelegram) answer(w http.ResponseWriter, result any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeTelegram) serve(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+f.token+"/")
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	f.calls[method]++
	f.bodies[method] = append(f.bodies[method], in)
	hooked := f.webhook != ""
	f.mu.Unlock()
	switch method {
	case "getWebhookInfo":
		f.answer(w, map[string]any{"url": f.webhook, "pending_update_count": 0})
	case "getUpdates":
		if hooked {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"ok":false,"error_code":409,"description":"Conflict: can't use getUpdates method while webhook is active"}`)
			return
		}
		offset := int64(in["offset"].(float64))
		deadline := time.Now().Add(time.Duration(in["timeout"].(float64))*time.Second + 50*time.Millisecond)
		for {
			f.mu.Lock()
			var out []telegram.Update
			for _, u := range f.pending {
				if u.UpdateID >= offset {
					out = append(out, u)
				}
			}
			f.mu.Unlock()
			if len(out) > 0 || time.Now().After(deadline) || r.Context().Err() != nil {
				f.answer(w, out)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	case "sendMessage":
		f.answer(w, telegram.Message{MessageID: 42, Chat: telegram.Chat{ID: -100123, Type: "supergroup"}, Text: fmt.Sprint(in["text"])})
	case "deleteWebhook", "answerCallbackQuery", "editMessageText":
		f.answer(w, true)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":404,"description":"Not Found"}`)
	}
}

// press queues a press by user of the button with data on the message sent, as getUpdates hands it out.
func (f *fakeTelegram) press(user int64, data, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	f.pending = append(f.pending, telegram.Update{UpdateID: f.next, CallbackQuery: &telegram.CallbackQuery{ID: fmt.Sprint("q", f.next),
		From: telegram.User{ID: user}, Data: data, Message: &telegram.Message{MessageID: 42, Chat: telegram.Chat{ID: -100123, Type: "supergroup"}, Text: text}}})
}

func (f *fakeTelegram) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

func (f *fakeTelegram) last(method string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.bodies[method]
	if len(b) == 0 {
		return nil
	}
	return b[len(b)-1]
}

func dataOf(t *testing.T, markup any, action string) string {
	t.Helper()
	raw, _ := json.Marshal(markup)
	var kb struct {
		Rows [][]telegram.Button `json:"inline_keyboard"`
	}
	_ = json.Unmarshal(raw, &kb)
	for _, row := range kb.Rows {
		for _, b := range row {
			if strings.HasPrefix(b.Data, "beacon:"+action+":") {
				return b.Data
			}
		}
	}
	return ""
}

func TestTelegramPressAcknowledgesForThePersonOnCall(t *testing.T) {
	f, srv := newFakeTelegram(t, "123:ABC")
	s, e, g := pressEnv(t)
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api", Administers: true}

	// with actions off, the channel sends as it always has, and nothing listens
	v, err := s.Save(ctx, who, Input{Name: "Ops chat", Type: "telegram", Default: true, Settings: map[string]string{"chat_id": "-100123", "api_url": srv.URL},
		Secrets: map[string]string{"bot_token": "123:ABC"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	notifyFiring(s, g)
	s.Deliver(ctx)
	if sent := f.last("sendMessage"); sent == nil || sent["reply_markup"] != nil {
		t.Fatalf("actions off: %v", sent)
	}
	stop := lead(t, s)
	eventually(t, "a look at what to listen to", func() bool { _, looked := listening(s); return looked })
	if n, _ := listening(s); n != 0 || f.count("getWebhookInfo")+f.count("getUpdates") != 0 {
		t.Fatal("a channel whose actions are off is listened to")
	}
	stop()

	// with actions on, the message carries the buttons
	if _, err := s.Save(ctx, who, Input{ID: v.ID, Name: "Ops chat", Default: true, Settings: map[string]string{"chat_id": "-100123", "api_url": srv.URL, "actions": "on"}}, true); err != nil {
		t.Fatal(err)
	}
	_ = e.Store.SetReminded(g.ID, store.Reminders{})
	notifyFiring(s, g)
	s.Deliver(ctx)
	sent := f.last("sendMessage")
	ack := dataOf(t, sent["reply_markup"], "ack")
	if ack != "beacon:ack:"+g.ID+":"+g.Episode || dataOf(t, sent["reply_markup"], "silence") == "" {
		t.Fatalf("the buttons: %v", sent["reply_markup"])
	}
	text := fmt.Sprint(sent["text"])

	lead(t, s)
	eventually(t, "the poll", func() bool { return f.count("getUpdates") > 0 })
	eventually(t, "the state", func() bool { got, _ := s.Get(v.ID); return got.ActionsState == telegram.Listening })

	// someone else is refused, and nothing is done
	f.press(999, ack, text)
	eventually(t, "the answer to a stranger", func() bool { return f.count("answerCallbackQuery") == 1 })
	if a := f.last("answerCallbackQuery"); a["text"] != "Only recipients can act on alerts" || a["show_alert"] != true {
		t.Errorf("answer to a stranger: %v", a)
	}
	if now, _ := e.Store.Group(g.ID); now.Ack != nil || f.count("editMessageText") != 0 {
		t.Fatalf("a stranger's press did something: %+v", now.Ack)
	}

	// Alice acknowledges: answered, audited, and the message says so with the silences left
	f.press(1001, ack, text)
	eventually(t, "the answer to Alice", func() bool { return f.count("editMessageText") == 1 })
	if a := f.last("answerCallbackQuery"); a["text"] != "Acknowledged" || a["show_alert"] != false {
		t.Errorf("answer to Alice: %v", a)
	}
	now, _ := e.Store.Group(g.ID)
	if now.Ack == nil || now.Ack.By != "Alice" || now.Ack.Via != "telegram" {
		t.Fatalf("acknowledgement: %+v", now.Ack)
	}
	if log := e.Store.AuditLog(5); !strings.Contains(fmt.Sprint(log), "telegram") || log[0].Action != "ack" || log[0].Actor != "Alice" || log[0].Via != "telegram" {
		t.Errorf("audit: %+v", log)
	}
	edit := f.last("editMessageText")
	if !strings.HasPrefix(fmt.Sprint(edit["text"]), text+stateMark+"Acknowledged by Alice at ") || !strings.HasSuffix(fmt.Sprint(edit["text"]), "via Telegram") ||
		dataOf(t, edit["reply_markup"], "ack") != "" || dataOf(t, edit["reply_markup"], "silence") == "" || edit["message_id"] != float64(42) {
		t.Errorf("the message changed to: %v", edit)
	}
	if n := len(e.Bot.Texts); n == 0 || !strings.Contains(e.Bot.Texts[n-1], "Alice acknowledged") {
		t.Errorf("echo: %q", e.Bot.Texts)
	}
	if f.count("deleteWebhook") != 0 {
		t.Error("the webhook was touched")
	}
}

// TestPressesFromAnotherServer: whoever pressed a button is whom the chat's server names, so a channel whose
// actions are on asks another server than Telegram's only as someone who administers set it up; everything
// else about such a channel, and either of the two alone, is anyone's who changes channels.
func TestPressesFromAnotherServer(t *testing.T) {
	s, _, _ := pressEnv(t)
	ctx := context.Background()
	admin, other := Actor{Name: "alice", Via: "api", Administers: true}, Actor{Name: "alice / tuner", Via: "api"}
	settings := func(api, actions string) map[string]string {
		return map[string]string{"chat_id": "-100123", "api_url": api, "actions": actions}
	}
	const own, elsewhere = "https://telegram.example.com", "https://telegram.example.net"
	token := map[string]string{"bot_token": "123:ABC"}
	add := func(who Actor, id, api, actions string) error {
		_, err := s.Save(ctx, who, Input{ID: id, Name: id, Type: "telegram", Settings: settings(api, actions), Secrets: token}, false)
		return err
	}
	for _, c := range []struct {
		id, api, actions string
		want             error
	}{
		{"both", own, "on", ErrPresses}, {"spaced", " " + own + "/", "on", ErrPresses},
		{"address", own, "off", nil}, {"actions", "", "on", nil}, {"default", telegram.DefaultAPI + "/", "on", nil},
	} {
		if err := add(other, c.id, c.api, c.actions); !errors.Is(err, c.want) {
			t.Errorf("%s, by someone who does not administer: %v", c.id, err)
		}
	}
	if err := add(admin, "owners", own, "on"); err != nil {
		t.Fatal(err)
	}
	change := func(who Actor, id string, settings, secrets map[string]string) error {
		_, err := s.Save(ctx, who, Input{ID: id, Name: "renamed", Settings: settings, Secrets: secrets}, true)
		return err
	}
	for what, err := range map[string]error{
		"switches actions on at another server": change(other, "address", settings(own, "on"), nil),
		"gives an address to one with actions":  change(other, "actions", settings(own, "on"), token),
		"changes the address":                   change(other, "owners", settings(elsewhere, "on"), token),
		"changes the bot":                       change(other, "owners", settings(own, "on"), map[string]string{"bot_token": "456:DEF"}),
	} {
		if !errors.Is(err, ErrPresses) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, c := range []struct {
		what string
		err  error
	}{
		{"renames it", change(other, "owners", settings(own, "on"), nil)},
		{"changes the bot, as an owner", change(admin, "owners", settings(own, "on"), map[string]string{"bot_token": "456:DEF"})},
		{"moves it, as an owner", change(admin, "owners", settings(elsewhere, "on"), token)},
		{"switches its actions off", change(other, "owners", settings(elsewhere, "off"), nil)},
	} {
		if c.err != nil {
			t.Errorf("%s: %v", c.what, c.err)
		}
	}
}

func TestTelegramWebhookIsReportedNotRemoved(t *testing.T) {
	f, srv := newFakeTelegram(t, "123:ABC")
	f.webhook = "https://hooks.example.com/telegram/secret-path"
	s, _, _ := pressEnv(t)
	ctx := context.Background()
	v, err := s.Save(ctx, Actor{Name: "alice", Via: "api", Administers: true}, Input{Name: "Ops chat", Type: "telegram", Settings: map[string]string{"chat_id": "-100123", "api_url": srv.URL, "actions": "on"},
		Secrets: map[string]string{"bot_token": "123:ABC"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	lead(t, s)
	eventually(t, "the webhook found", func() bool { got, _ := s.Get(v.ID); return got.ActionsState == telegram.WebhookSet })
	got, _ := s.Get(v.ID)
	if !strings.Contains(got.ActionsError, "webhook set") || strings.Contains(got.ActionsError, "secret-path") {
		t.Errorf("why: %q", got.ActionsError)
	}
	eventually(t, "a second look", func() bool { return f.count("getWebhookInfo") >= 2 })
	if f.count("getUpdates") != 0 || f.count("deleteWebhook") != 0 || f.count("setWebhook") != 0 {
		t.Error("the webhook was gone round or removed")
	}
	res, err := s.Test(ctx, Actor{Name: "alice", Via: "api"}, v.ID)
	if err != nil || res.OK || !strings.Contains(res.Error, "webhook set") {
		t.Errorf("a test says so: %+v %v", res, err)
	}
	if f.webhook == "" || f.count("deleteWebhook") != 0 {
		t.Error("the webhook was removed")
	}
}

func TestOnlyTheLeaderReceivesPresses(t *testing.T) {
	f, srv := newFakeTelegram(t, "123:ABC")
	leader, e, _ := pressEnv(t)
	standby, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	hasten(standby)
	ctx := context.Background()
	v, err := standby.Save(ctx, Actor{Name: "alice", Via: "api", Administers: true}, Input{Name: "Ops chat", Type: "telegram", Settings: map[string]string{"chat_id": "-100123", "api_url": srv.URL, "actions": "on"},
		Secrets: map[string]string{"bot_token": "123:ABC"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	// an instance that does not lead (Run is the leader's alone) receives nothing
	standby.Deliver(ctx)
	if n, looked := listening(standby); n != 0 || looked || f.count("getUpdates")+f.count("getWebhookInfo") != 0 {
		t.Fatalf("polled while nobody leads: %d listeners", n)
	}
	if got, _ := standby.Get(v.ID); got.ActionsState != "" {
		t.Errorf("a standby's state: %q", got.ActionsState)
	}
	// the leader polls while it leads, and stops when it no longer does
	lose := lead(t, leader)
	eventually(t, "the leader's poll", func() bool { return f.count("getUpdates") > 0 })
	lose() // returns once its listeners have stopped
	if got, _ := leader.Get(v.ID); got.ActionsState != "" {
		t.Errorf("a former leader's state: %q", got.ActionsState)
	}
	// a poll that went on would hand it this press at once
	f.press(999, "beacon:ack:"+testutil.GroupID()+":e", "hub.example.com is down")
	time.Sleep(100 * time.Millisecond)
	if n, _ := listening(leader); n != 0 || f.count("answerCallbackQuery") != 0 {
		t.Fatal("polled after leading ended")
	}
	// the next leader takes over, with what waits
	lead(t, standby)
	eventually(t, "the new leader's answer", func() bool { return f.count("answerCallbackQuery") == 1 })
}

// ---- A fake Slack: the Web API and Socket Mode

type fakeSlack struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	opens   int // apps.connections.open
	dialled int // connections made
	calls   map[string][]map[string]any
	acks    []string
	conns   chan *wsconn.Conn
}

func (f *fakeSlack) connections() (opens, dialled int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens, f.dialled
}

func newFakeSlack(t *testing.T) *fakeSlack {
	f := &fakeSlack{t: t, calls: map[string][]map[string]any{}, conns: make(chan *wsconn.Conn, 4)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	saved := apiURLs["slack"]
	apiURLs["slack"] = f.srv.URL + "/api"
	t.Cleanup(func() { apiURLs["slack"] = saved })
	return f
}

func (f *fakeSlack) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/link" {
		c, err := wsconn.Upgrade(w, r)
		if err != nil {
			return
		}
		_ = c.WriteJSON(map[string]any{"type": "hello", "num_connections": 1})
		f.mu.Lock()
		f.dialled++
		f.mu.Unlock()
		select {
		case f.conns <- c:
		default:
		}
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			var ack struct {
				EnvelopeID string `json:"envelope_id"`
			}
			_ = json.Unmarshal(data, &ack)
			f.mu.Lock()
			f.acks = append(f.acks, ack.EnvelopeID)
			f.mu.Unlock()
		}
	}
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	auth := r.Header.Get("Authorization")
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	f.calls[method] = append(f.calls[method], in)
	f.mu.Unlock()
	switch {
	case method == "apps.connections.open" && auth == "Bearer xapp-1-A1-secret":
		f.mu.Lock()
		f.opens++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "url": "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/link?ticket=t"})
	case strings.HasPrefix(method, "chat.") && auth == "Bearer xoxb-1-secret":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "channel": "C0123ABCD", "ts": "1700000000.000100"})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid_auth"})
	}
}

func (f *fakeSlack) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls[method])
}

func (f *fakeSlack) last(method string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls[method]
	if len(c) == 0 {
		return nil
	}
	return c[len(c)-1]
}

func (f *fakeSlack) acked(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.acks {
		if a == id {
			return true
		}
	}
	return false
}

// press sends a block_actions envelope on c: user pressed the button with value on the message posted.
func (f *fakeSlack) press(t *testing.T, c *wsconn.Conn, envelope, user, value string, message map[string]any) {
	t.Helper()
	err := c.WriteJSON(map[string]any{"envelope_id": envelope, "type": "interactive", "accepts_response_payload": false,
		"payload": map[string]any{"type": "block_actions", "user": map[string]any{"id": user}, "channel": map[string]any{"id": "C0123ABCD"},
			"container": map[string]any{"type": "message", "channel_id": "C0123ABCD", "message_ts": "1700000000.000100"},
			"message":   message, "actions": []any{map[string]any{"action_id": "beacon_ack", "block_id": slack.ActionsBlock, "value": value, "type": "button"}}}})
	if err != nil {
		t.Fatal(err)
	}
}

func valueOf(blocks any, action string) string {
	raw, _ := json.Marshal(blocks)
	var bs []struct {
		BlockID  string `json:"block_id"`
		Elements []struct {
			Value string `json:"value"`
		} `json:"elements"`
	}
	_ = json.Unmarshal(raw, &bs)
	for _, b := range bs {
		for _, el := range b.Elements {
			if strings.HasPrefix(el.Value, "beacon:"+action+":") {
				return el.Value
			}
		}
	}
	return ""
}

func TestSlackPressOverSocketMode(t *testing.T) {
	f := newFakeSlack(t)
	s, e, g := pressEnv(t)
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}

	if _, err := s.Save(ctx, who, Input{Name: "Ops", Type: "slack", Settings: map[string]string{"actions": "on"}, Secrets: map[string]string{"bot_token": "xoxb-1-secret"}}, false); !errors.Is(err, ErrBadInput) {
		t.Errorf("actions on without the channel and the app-level token: %v", err)
	}
	if _, err := s.Save(ctx, who, Input{Name: "Ops", Type: "slack"}, false); !errors.Is(err, ErrBadInput) {
		t.Errorf("neither a webhook nor a bot: %v", err)
	}
	v, err := s.Save(ctx, who, Input{Name: "Ops", Type: "slack", Default: true, Settings: map[string]string{"actions": "on", "channel_id": "C0123ABCD"},
		Secrets: map[string]string{"bot_token": "xoxb-1-secret", "app_token": "xapp-1-A1-secret"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(s.List())
	if strings.Contains(string(raw), "xapp-1") || strings.Contains(string(raw), "xoxb-1") {
		t.Fatalf("tokens are never read back: %s", raw)
	}
	if res, err := s.Test(ctx, who, v.ID); err != nil || !res.OK || f.count("apps.connections.open") != 1 || f.count("chat.postMessage") != 1 {
		t.Fatalf("a test posts and opens a connection: %+v %v", res, err)
	}

	notifyFiring(s, g)
	s.Deliver(ctx)
	posted := f.last("chat.postMessage")
	ack := valueOf(posted["blocks"], "ack")
	if posted["channel"] != "C0123ABCD" || ack != "beacon:ack:"+g.ID+":"+g.Episode || valueOf(posted["blocks"], "silence") == "" {
		t.Fatalf("posted: %v", posted)
	}
	message := map[string]any{"ts": "1700000000.000100", "text": posted["text"], "blocks": posted["blocks"]}

	lead(t, s)
	conn := <-f.conns
	eventually(t, "listening", func() bool { got, _ := s.Get(v.ID); return got.ActionsState == slack.Listening })

	// someone else: the envelope is acknowledged, they alone are told, and nothing is done
	f.press(t, conn, "env-1", "U0STRANGER", ack, message)
	eventually(t, "the envelope acknowledged", func() bool { return f.acked("env-1") })
	eventually(t, "the stranger told", func() bool { return f.count("chat.postEphemeral") == 1 })
	if eph := f.last("chat.postEphemeral"); eph["user"] != "U0STRANGER" || eph["text"] != "Only recipients can act on alerts" {
		t.Errorf("ephemeral: %v", eph)
	}
	if now, _ := e.Store.Group(g.ID); now.Ack != nil || f.count("chat.update") != 0 {
		t.Fatal("a stranger's press did something")
	}

	// the socket drops; Beacon opens another and takes Alice's press there
	opens, _ := f.connections()
	_ = conn.Close(1001, "going away")
	conn = <-f.conns
	if again, _ := f.connections(); again != opens+1 {
		t.Errorf("connections opened: %d, then %d", opens, again)
	}
	f.press(t, conn, "env-2", "U0ALICE", ack, message)
	eventually(t, "the message changed", func() bool { return f.count("chat.update") == 1 })
	if !f.acked("env-2") {
		t.Error("the envelope was not acknowledged")
	}
	now, _ := e.Store.Group(g.ID)
	if now.Ack == nil || now.Ack.By != "Alice" || now.Ack.Via != "slack" {
		t.Fatalf("acknowledgement: %+v", now.Ack)
	}
	if log := e.Store.AuditLog(1); log[0].Action != "ack" || log[0].Actor != "Alice" || log[0].Via != "slack" {
		t.Errorf("audit: %+v", log)
	}
	upd := f.last("chat.update")
	state, _ := json.Marshal(upd["blocks"])
	if upd["ts"] != "1700000000.000100" || upd["channel"] != "C0123ABCD" || !strings.Contains(string(state), "Acknowledged by Alice at") ||
		!strings.Contains(string(state), "via Slack") || valueOf(upd["blocks"], "ack") != "" || valueOf(upd["blocks"], "silence") == "" {
		t.Errorf("the message changed to: %v", upd)
	}
	if f.count("chat.postEphemeral") != 1 {
		t.Error("Alice was told besides the message")
	}
}

// A connection on which Slack falls quiet, not even pinging, is given up and another opened.
func TestSlackQuietConnectionIsReplaced(t *testing.T) {
	f := newFakeSlack(t)
	s, _, _ := pressEnv(t)
	s.act.slack.ReadIdle = 150 * time.Millisecond
	if _, err := s.Save(context.Background(), Actor{Name: "alice", Via: "api"}, Input{Name: "Ops", Type: "slack", Settings: map[string]string{"actions": "on", "channel_id": "C0123ABCD"},
		Secrets: map[string]string{"bot_token": "xoxb-1-secret", "app_token": "xapp-1-A1-secret"}}, false); err != nil {
		t.Fatal(err)
	}
	lead(t, s)
	eventually(t, "a third connection", func() bool { _, dialled := f.connections(); return dialled >= 3 })
}
