package channels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// fakeFeishu is the Feishu app a test sends with; it keeps the card and whom it went to.
type fakeFeishu struct {
	feishu.API
	id, secret, domain, chat string
	card                     feishu.Card
	err                      error
}

func (f *fakeFeishu) SendCard(_ context.Context, chat string, card feishu.Card, _ string) (string, error) {
	f.chat, f.card = chat, card
	return "m1", f.err
}

// testsLogged are the tests in the operation log, the oldest first, as "target detail".
func testsLogged(st *store.Store) []string {
	var out []string
	for _, a := range st.AuditLog(100) {
		if a.Action == "channel_test" {
			out = append([]string{a.Target + " " + a.Detail}, out...)
		}
	}
	return out
}

// TestRuleChannels: what the notification rules send with can be tested as the channels are, as saved
// or as the form stands. The message names itself as a test and wakes nobody: no emergency's priority
// for Pushover, no ringing through silent mode for Bark, and no buttons on Feishu's card.
func TestRuleChannels(t *testing.T) {
	s, st, _ := newService(t, nil)
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "console"}
	var path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.Path, string(b)
		_, _ = io.WriteString(w, map[string]string{"/device-1": `{"code":200}`, "/hook-1": `{"code":0}`, "/1/messages.json": `{"status":1}`}[path])
	}))
	defer srv.Close()
	app := &fakeFeishu{}
	s.d.Feishu = func(id, secret, domain string) feishu.API {
		app.id, app.secret, app.domain = id, secret, domain
		return app
	}
	cfg := &config.Config{}
	cfg.Feishu.WebhookKeyword = "Beacon"
	cfg.Pushover.API = srv.URL

	if _, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "slack"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("an unknown one: %v", err)
	}
	for _, c := range RuleChannels {
		if _, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: c}); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), c+" needs ") {
			t.Errorf("%s not set up: %v", c, err)
		}
	}
	if n := len(testsLogged(st)); n != 0 {
		t.Errorf("%d tests recorded that were not sent", n)
	}

	// the forms as they stand, before anything is saved
	try := func(in RuleForm) {
		t.Helper()
		if res, err := s.TestRule(ctx, who, cfg, in); err != nil || !res.OK || res.Error != "" {
			t.Fatalf("%s: %+v %v", in.Channel, res, err)
		}
	}
	try(RuleForm{Channel: "pushover", PushoverUserKey: "user-1", PushoverToken: "app-1"})
	form, _ := url.ParseQuery(body)
	if form.Get("priority") != "0" || form.Has("retry") || form.Get("user") != "user-1" || form.Get("token") != "app-1" || form.Get("title") != "Test from Beacon" ||
		form.Get("message") != "alice sent this test to notification channel Pushover." {
		t.Errorf("pushover: %v", form)
	}
	try(RuleForm{Channel: "bark", BarkURL: srv.URL + "/device-1"})
	var bark map[string]string
	_ = json.Unmarshal([]byte(body), &bark)
	if path != "/device-1" || bark["level"] != "active" || bark["call"] != "" || bark["title"] != "Test from Beacon" {
		t.Errorf("bark: %s %v", path, bark)
	}
	try(RuleForm{Channel: "feishu_group_bot", FeishuWebhookURL: srv.URL + "/hook-1", FeishuSecret: "sign-1"})
	if path != "/hook-1" || !strings.Contains(body, "Test from Beacon") || !strings.Contains(body, `"sign"`) || strings.Contains(body, "sign-1") {
		t.Errorf("the group bot: %s %s", path, body)
	}
	try(RuleForm{Channel: "feishu_app", FeishuAppID: "cli_1", FeishuAppSecret: "secret-1", FeishuChatID: "oc_1", FeishuDomain: "lark"})
	card, _ := json.Marshal(app.card)
	if app.id != "cli_1" || app.secret != "secret-1" || app.domain != "lark" || app.chat != "oc_1" || strings.Contains(string(card), `"button"`) || !strings.Contains(string(card), "Test from Beacon") {
		t.Errorf("the Feishu app: %+v %s", app, card)
	}

	// what the form leaves empty is as the settings have it
	cfg.Secrets = config.Secrets{PushoverUserKey: "user-1", PushoverToken: "app-1", BarkURL: srv.URL + "/device-1", FeishuAppID: "cli_1", FeishuAppSecret: "secret-1"}
	cfg.Feishu.ChatID, cfg.Feishu.Domain = "oc_1", "feishu"
	try(RuleForm{Channel: "pushover", PushoverUserKey: "user-2"})
	if form, _ = url.ParseQuery(body); form.Get("user") != "user-2" || form.Get("token") != "app-1" {
		t.Errorf("another user: %v", form)
	}
	try(RuleForm{Channel: "feishu_app"})
	if app.domain != "feishu" || app.chat != "oc_1" {
		t.Errorf("as saved: %+v", app)
	}

	// Lark is another destination: the saved app does not go there, and the form's own does
	for _, in := range []RuleForm{{FeishuDomain: "lark"}, {FeishuDomain: "lark", FeishuAppID: "cli_2"}, {FeishuDomain: "lark", FeishuAppSecret: "secret-2"}} {
		in.Channel, app.domain = "feishu_app", ""
		if _, err := s.TestRule(ctx, who, cfg, in); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "the destination changed: give") || strings.Contains(err.Error(), "secret-1") || app.domain != "" {
			t.Errorf("the saved app at another address: %v", err)
		}
	}

	// a failure says why, without an address or a secret
	cfg.Secrets.BarkURL = "http://" + ports.Refusing(t) + "/device-1"
	res, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "bark"})
	if err != nil || res.OK || res.Error == "" || strings.Contains(res.Error, "device-1") || strings.Contains(res.Error, "127.0.0.1") {
		t.Errorf("nobody there: %+v %v", res, err)
	}
	if _, err := s.TestRule(ctx, who, cfg, RuleForm{Channel: "bark", BarkURL: "file:///etc/passwd"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("not a web address: %v", err)
	}

	got := testsLogged(st)
	want := []string{"pushover the form, unsaved: pushover: Pushover: ok", "bark the form, unsaved: bark: Bark: ok", "feishu_group_bot the form, unsaved: feishu_group_bot: Feishu group bot: ok",
		"feishu_app the form, unsaved: feishu_app: Feishu app: ok", "pushover the form, unsaved: pushover: Pushover: ok", "feishu_app feishu_app: Feishu app: ok",
		"bark bark: Bark: failed: " + res.Error}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("the log:\n got %q\nwant %q", got, want)
	}
}
