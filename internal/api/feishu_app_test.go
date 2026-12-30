package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/fakefeishu"
)

const appPath = "/api/v1/settings/alerting/feishu-app"

// scanned is a server whose Feishu app is created at a fake Feishu and Lark.
type scanned struct {
	t      *testing.T
	e      *testutil.Env
	s      *Server
	c      client
	f      *fakefeishu.Server
	alice  signedIn // the owner; bob is none
	hears  atomic.Bool
	logged *testutil.Heard
	seen   []string // every answer, as text
}

// scannedApp is the open platform for the app in force: its permissions and whom its cards do not reach.
type scannedApp struct {
	granted map[string]bool
	err     error
	refused map[string]string
	sent    []string
}

func (a *scannedApp) Granted(context.Context) (map[string]bool, error) { return a.granted, a.err }
func (a *scannedApp) SendCard(_ context.Context, to string, _ feishu.Card, _ string) (string, error) {
	if no := a.refused[to]; no != "" {
		return "", errors.New("feishu send: " + no)
	}
	a.sent = append(a.sent, to)
	return "om_1", nil
}
func (a *scannedApp) PatchCard(context.Context, string, feishu.Card) error { return nil }
func (a *scannedApp) UrgentApp(context.Context, string, []string) error    { return nil }
func (a *scannedApp) grant(scopes ...string) *scannedApp {
	a.granted = map[string]bool{}
	for _, x := range scopes {
		a.granted[x] = true
	}
	return a
}

func newScanned(t *testing.T, app *scannedApp) *scanned {
	t.Helper()
	x := &scanned{t: t, f: fakefeishu.New(t), logged: testutil.Listen(t)}
	x.e, x.s, x.c = wholeServer(t)
	x.s.Feishu = &feishu.Registrar{Accounts: x.f.Address, Pause: x.f.Pause}
	ch, err := channels.New(channels.Deps{Store: x.e.Store, Bridge: x.e.Bridge, Key: bytes.Repeat([]byte{0x5a}, 32),
		Feishu: func(string, string, string) feishu.API { return app }})
	if err != nil {
		t.Fatal(err)
	}
	x.s.Channels = ch
	x.hears.Store(true)
	x.s.Settings.OnChange(func(cfg *config.Config) {
		x.e.Bridge.UpdateConfig(bridge.RuntimeDeps{Config: cfg, Lang: i18n.EN, Feishu: app, Bot: x.e.Bot, WSReady: x.hears.Load})
	})
	x.alice = signIn(t, x.e.Store, "alice")
	return x
}

func (x *scanned) as(who signedIn, method, path, body string) (int, map[string]any) {
	x.t.Helper()
	code, out := x.c.as(who, method, path, body)
	x.seen = append(x.seen, jsonOf(out))
	return code, out
}

// until reads the state until it is not that one any more, and nothing is checked.
func (x *scanned) until(not string) map[string]any {
	x.t.Helper()
	for range 20_000 {
		code, out := x.as(x.alice, "GET", appPath, "")
		if code != 200 {
			x.t.Fatalf("the state: %d %v", code, out)
		}
		if out["state"] != not && out["checking"] == nil {
			return out
		}
		time.Sleep(time.Millisecond)
	}
	x.t.Fatalf("still %s", not)
	return nil
}

// audited are the entries with these actions, oldest first.
func (x *scanned) audited(actions ...string) (out []string) {
	x.t.Helper()
	es, err := x.e.Store.AuditWhere(events.Filter{Limit: 500})
	if err != nil {
		x.t.Fatal(err)
	}
	for _, a := range es {
		if slices.Contains(actions, a.Action) {
			out = append(out, fmt.Sprintf("%s %s %s: %s", a.Actor, a.Action, a.Target, a.Detail))
		}
	}
	slices.Reverse(out)
	return out
}

func stepsOf(out map[string]any) (steps []string) {
	list, _ := out["steps"].([]any)
	for _, s := range list {
		m := s.(map[string]any)
		steps = append(steps, fmt.Sprint(m["id"], " ", m["state"]))
	}
	return steps
}

var allGranted = []string{"im:message:send_as_bot", "im:message:update", "im:message.urgent"}

// TestFeishuAppByScanning: an owner starts it, confirms in Feishu, and the app and they as its recipient are in the
// settings; the secret is in no answer, no log line and no entry of the operation log.
func TestFeishuAppByScanning(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-of-the-app"
	app := (&scannedApp{}).grant(allGranted...)
	x := newScanned(t, app)
	written := journal(t, x.e)
	code, out := x.as(x.alice, "POST", appPath, "")
	link, _ := out["url"].(string)
	if code != 201 || out["state"] != "waiting" || !strings.HasPrefix(link, "https://open.feishu.cn/page/launcher?") || out["recipient"] != "alice" || out["expires"] == nil || out["started_by"] != "alice" {
		t.Fatalf("started: %d %v", code, out)
	}
	// a second start while one is open answers the same page, or says whose it is
	if code, again := x.as(x.alice, "POST", appPath, `{}`); code != 200 || again["url"] != link {
		t.Errorf("started again: %d %v", code, again)
	}
	if code, out := x.as(x.alice, "POST", appPath, `{"domain": "lark"}`); code != 409 || out["code"] != "feishu_app.open" || !strings.HasPrefix(out["error"].(string), "alice is creating a Feishu app already, until ") {
		t.Errorf("another one: %d %v", code, out)
	}
	x.f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: secret, OpenID: "ou_alice", Brand: "feishu"})
	out = x.until("waiting")
	if out["state"] != "connected" || out["app_id"] != "cli_a1" || out["recipient"] != "alice" || out["url"] != nil {
		t.Fatalf("confirmed: %v", out)
	}
	if got := stepsOf(out); !slices.Equal(got, []string{"permissions done", "connection done", "test done", "availability optional"}) {
		t.Errorf("the steps: %v", out["steps"])
	}
	if at := out["steps"].([]any)[3].(map[string]any)["url"]; at != "https://open.feishu.cn/app/cli_a1/version" {
		t.Errorf("the page of its availability: %v", at)
	}
	if !slices.Equal(app.sent, []string{"ou_alice"}) {
		t.Errorf("the test went to %v", app.sent)
	}
	cfg, _ := x.s.Settings.Current()
	if cfg.Secrets.FeishuAppID != "cli_a1" || cfg.Secrets.FeishuAppSecret != secret || cfg.Feishu.Domain != "feishu" || cfg.Policy("critical").Channel != "app" ||
		!slices.Equal(cfg.Feishu.OnCall, []config.OnCaller{{Name: "alice", OpenID: "ou_alice"}}) {
		t.Errorf("the settings: %+v", cfg.Feishu)
	}
	want := []string{
		"alice feishu_app_start feishu: recipient alice",
		`alice settings.update system: settings; secrets(feishu_app_id,feishu_app_secret): connected the Feishu app cli_a1 with "alice" as a recipient`,
		"alice channel_test feishu_app: to each recipient: feishu_app: Feishu app: ok",
	}
	if got := x.audited("feishu_app_start", "settings.update", "channel_test"); !slices.Equal(got, want) {
		t.Errorf("the operation log:\n%s", strings.Join(got, "\n"))
	}
	// the setup's step is done by it
	_, out = x.as(x.alice, "GET", "/api/v1/setup", "")
	if !slices.ContainsFunc(out["steps"].([]any), func(s any) bool {
		return s.(map[string]any)["id"] == "channel" && s.(map[string]any)["title"] == "Critical alerts reach someone" && s.(map[string]any)["done"] == true
	}) {
		t.Errorf("the setup: %v", out)
	}
	for _, path := range []string{"/api/v1/settings", "/api/v1/audit?limit=500", "/api/v1/timeline"} {
		x.as(x.alice, "GET", path, "")
	}
	for where, text := range written() {
		x.seen = append(x.seen, where+": "+text)
	}
	for _, text := range append(x.seen, x.logged.String(), strings.Join(x.e.Bot.Texts, "\n")) {
		if strings.Contains(text, secret) || strings.Contains(text, fakefeishu.DeviceCode) {
			t.Errorf("a secret shows: %s", text)
		}
	}
}

// TestFeishuAppEnds: a refusal, an expiry and an answer nobody knows end it with nothing saved, and it can be started
// again; so does whoever ends it.
func TestFeishuAppEnds(t *testing.T) {
	t.Parallel()
	x := newScanned(t, &scannedApp{})
	for code, want := range map[string]string{"access_denied": "denied", "expired_token": "expired", "tenant_blocked": "failed"} {
		if code, out := x.as(x.alice, "POST", appPath, ""); code != 201 {
			t.Fatalf("started: %d %v", code, out)
		}
		x.f.Refuse(code)
		out := x.until("waiting")
		if text, _ := out["error"].(string); out["state"] != want || out["url"] != nil || (want == "failed") != strings.HasPrefix(text, "an unexpected answer from Feishu: HTTP 400, tenant_blocked") {
			t.Errorf("%s: %v", code, out)
		}
		x.f.Again()
	}
	// an app without the open ID of whoever confirmed is not connected: they are shown where its credentials are
	x.as(x.alice, "POST", appPath, "")
	x.f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: "s3cret", Brand: "feishu"})
	if out := x.until("waiting"); out["state"] != "failed" || !slices.Equal(stepsOf(out), []string{"credentials todo"}) || !strings.Contains(jsonOf(out), "https://open.feishu.cn/app/cli_a1/baseinfo") {
		t.Errorf("without an open ID: %v", out)
	}
	x.f.Again()
	x.as(x.alice, "POST", appPath, "")
	if code, out := x.as(x.alice, "DELETE", appPath, ""); code != 200 || out["state"] != "none" {
		t.Errorf("ended: %d %v", code, out)
	}
	x.f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: "s3cret", OpenID: "ou_alice", Brand: "feishu"})
	x.f.AnswerBegin(func() (int, any) { return 404, "gone" })
	if code, out := x.as(x.alice, "POST", appPath, ""); code != 502 || out["code"] != "upstream" || !strings.Contains(out["error"].(string), "HTTP 404") {
		t.Errorf("no page: %d %v", code, out)
	}
	if code, out := x.as(x.alice, "GET", appPath, ""); code != 200 || out["state"] != "none" {
		t.Errorf("afterwards: %d %v", code, out)
	}
	if code, out := x.as(x.alice, "POST", appPath+"/check", ""); code != 409 || out["code"] != "feishu_app.none" {
		t.Errorf("a check of no app: %d %v", code, out)
	}
	if cfg, _ := x.s.Settings.Current(); cfg.Secrets.FeishuAppID != "" || len(cfg.Feishu.OnCall) != 0 {
		t.Errorf("saved all the same: %+v", cfg.Feishu)
	}
	if got := x.audited("feishu_app_stop"); !slices.Equal(got, []string{"alice feishu_app_stop feishu: started by alice"}) {
		t.Errorf("the operation log: %v", got)
	}
}

// TestFeishuAppSaysWhatFeishuAnswers: while it waits, whoever reads it sees what Feishu last answered and when, in a word
// of Beacon's own, and the log says so once for each other answer; once it ends there is none.
func TestFeishuAppSaysWhatFeishuAnswers(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-in-an-answer"
	x := newScanned(t, (&scannedApp{}).grant(allGranted...))
	logged := &lockedBuffer{}
	x.s.Log = slog.New(slog.NewTextHandler(logged, nil))
	began := time.Now()
	code, out := x.as(x.alice, "POST", appPath, "")
	if code != 201 || out["last_answer"] != nil || out["last_answer_at"] != nil {
		t.Errorf("before Feishu was asked: %d %v", code, out)
	}
	says := func(want string) time.Time {
		t.Helper()
		for range 20_000 {
			_, out := x.as(x.alice, "GET", appPath, "")
			if out["state"] != "waiting" {
				t.Fatalf("it waits no more: %v", out)
			}
			if out["last_answer"] == want {
				text, _ := out["last_answer_at"].(string)
				at, err := time.Parse(time.RFC3339, text)
				if err != nil || at.Before(began) || at.After(time.Now()) {
					t.Fatalf("%s at %q: %v", want, text, err)
				}
				return at
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("it never says %s", want)
		return time.Time{}
	}
	first := says("pending")
	for range 20_000 { // the same answer again has a later time
		if says("pending").After(first) {
			first = time.Time{}
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !first.IsZero() {
		t.Error("the time of the last answer stands still")
	}
	x.f.Answer(func(string) (int, any) { return 503, `{"client_secret": "` + secret + `"}` })
	says("unreachable")
	x.f.Answer(func(string) (int, any) { return 200, `{"note": "` + secret + `"}` })
	says("empty")
	x.f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: secret, OpenID: "ou_alice", Brand: "feishu"})
	if out := x.until("waiting"); out["state"] != "connected" || out["last_answer"] != nil || out["last_answer_at"] != nil {
		t.Errorf("connected: %v", out)
	}
	var lines []string
	for line := range strings.Lines(logged.String()) {
		if _, answer, ok := strings.Cut(line, `level=INFO msg="waiting for the Feishu app to be confirmed" `); ok {
			lines = append(lines, strings.TrimSpace(answer))
		}
	}
	if !slices.Equal(lines, []string{"answer=pending", "answer=unreachable", "answer=empty"}) {
		t.Errorf("the log says %q", lines)
	}
	for _, text := range append(x.seen, logged.String()) {
		if strings.Contains(text, secret) {
			t.Errorf("a secret shows: %s", text)
		}
	}
}

// TestFeishuAppTakesAnOwner: whoever may not choose the recipients connects no app and reads no link, whatever else of
// the settings they change; an owner's agent with the owner role does, for its person; and who loses the right while
// the page is open adds nobody.
func TestFeishuAppTakesAnOwner(t *testing.T) {
	t.Parallel()
	x := newScanned(t, (&scannedApp{}).grant(allGranted...))
	agent := func(name, preset string, scopes ...string) string {
		t.Helper()
		out, err := x.e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: "alice",
			Preset: preset, Scopes: scopes, Machines: store.AllAccess(), TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return out.Secret
	}
	tuner := agent("tuner", store.PresetCustom, "status:read", "config:write", "accounts:write")
	admin := agent("admin", store.PresetOwner)
	script := x.e.Token(t, "script", "status:read", "config:write", "accounts:write")
	for who, secret := range map[string]string{"a custom agent": tuner, "a script": script} {
		for _, method := range []string{"POST", "GET", "DELETE"} {
			if code, out := x.c.do(method, appPath, secret, ""); code != 403 || out["code"] != "auth.scope" || out["error"] != config.ErrRecipients.Error() {
				t.Errorf("%s: %s %d %v", who, method, code, out)
			}
		}
	}
	if code, out := x.as(signIn(t, x.e.Store, "bob"), "POST", appPath, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a person who is no owner: %d %v", code, out)
	}
	if len(x.f.Asked()) != 0 {
		t.Errorf("Feishu was asked for them: %v", x.f.Asked())
	}

	code, out := x.c.do("POST", appPath, admin, `{"recipient": "Alice"}`)
	link, _ := out["url"].(string)
	if code != 201 || link == "" || out["started_by"] != "alice / admin" {
		t.Fatalf("an owner's agent: %d %v", code, out)
	}
	if _, out := x.as(x.alice, "GET", appPath, ""); out["url"] != link {
		t.Errorf("its person reads %v", out)
	}
	if _, err := x.e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Role = "owner"; return nil }); err != nil {
		t.Fatal(err)
	}
	bob := signIn(t, x.e.Store, "bob")
	if _, out := x.as(bob, "GET", appPath, ""); out["state"] != "waiting" || out["url"] != nil || out["started_by"] != "alice / admin" {
		t.Errorf("another owner reads %v", out)
	}
	if code, out := x.as(bob, "POST", appPath, ""); code != 409 || out["code"] != "feishu_app.open" {
		t.Errorf("another owner starts one: %d %v", code, out)
	}
	off := true
	if _, err := x.e.Bridge.UpdateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "admin", bridge.AgentUpdate{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	x.f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: "s3cret", OpenID: "ou_alice", Brand: "feishu"})
	if out := x.until("waiting"); out["state"] != "failed" || !strings.HasPrefix(out["error"].(string), "whoever started it may no longer choose the recipients") {
		t.Errorf("the agent was switched off meanwhile: %v", out)
	}
	if cfg, _ := x.s.Settings.Current(); cfg.Secrets.FeishuAppID != "" {
		t.Errorf("connected all the same: %+v", cfg.Feishu)
	}
}

// TestFeishuAppReplaces: an app that is there stays unless its replacement is asked for. Then its recipients stay too,
// and those whose open IDs were of it are named.
func TestFeishuAppReplaces(t *testing.T) {
	t.Parallel()
	app := (&scannedApp{}).grant(allGranted...)
	x := newScanned(t, app)
	if code, out := x.as(x.alice, "PATCH", "/api/v1/settings/alerting", `{"settings": {"feishu": {"on_call": [{"name": "Alice", "open_id": "ou_old1"}, {"name": "Bob", "open_id": "ou_old2"}]},
		"escalation": {"critical": {"channel": "app"}}}, "secrets": {"feishu_app_id": "cli_old", "feishu_app_secret": "old"}}`); code != 200 {
		t.Fatalf("an app by hand: %d %v", code, out)
	}
	if code, out := x.as(x.alice, "POST", appPath, ""); code != 409 || out["code"] != "feishu_app.exists" || !strings.Contains(out["error"].(string), "replace: true") {
		t.Fatalf("over the one there is: %d %v", code, out)
	}
	if code, out := x.as(x.alice, "POST", appPath, `{"replace": true, "recipient": "alice"}`); code != 201 {
		t.Fatalf("in its place: %d %v", code, out)
	}
	app.refused = map[string]string{"ou_old2": "code 99992361: open_id cross app"}
	x.f.Confirm(fakefeishu.App{ID: "cli_new", Secret: "s3cret", OpenID: "ou_new1", Brand: "lark"})
	out := x.until("waiting")
	if out["state"] != "connected" || !slices.Equal(stepsOf(out), []string{"permissions done", "connection done", "test todo", "recipients todo", "availability optional"}) {
		t.Errorf("replaced: %v", out)
	}
	if text := jsonOf(out); !strings.Contains(text, "Enter new open IDs for Bob") || !strings.Contains(text, "Bob: feishu send: code 99992361") || !strings.Contains(text, "https://open.larksuite.com/app/cli_new/version") {
		t.Errorf("what is left to do: %s", text)
	}
	cfg, _ := x.s.Settings.Current()
	if cfg.Secrets.FeishuAppID != "cli_new" || cfg.Feishu.Domain != "lark" || !slices.Equal(cfg.Feishu.OnCall, []config.OnCaller{{Name: "Alice", OpenID: "ou_new1"}, {Name: "Bob", OpenID: "ou_old2"}}) {
		t.Errorf("the settings: %+v", cfg.Feishu)
	}
	// once the app is another's work, the page says nothing of it any more
	if code, out := x.as(x.alice, "PATCH", "/api/v1/settings/alerting", `{"secrets": {"feishu_app_id": "cli_third", "feishu_app_secret": "third"}}`); code != 200 {
		t.Fatalf("by hand again: %d %v", code, out)
	}
	if _, out := x.as(x.alice, "GET", appPath, ""); out["state"] != "none" {
		t.Errorf("afterwards: %v", out)
	}
}

// TestFeishuAppSteps: what the app in force still needs, by what Feishu says of it, each with the page where it is done.
func TestFeishuAppSteps(t *testing.T) {
	t.Parallel()
	app := &scannedApp{}
	x := newScanned(t, app)
	for _, body := range []string{
		`{"settings": {"feishu": {"on_call": [{"name": "Alice", "open_id": "ou_1"}]}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": "x"}}`,
		`{"settings": {"escalation": {"critical": {"channel": "none", "buzz": "0s"}, "warning": {"channel": "none", "buzz": "0s"}, "info": {"channel": "none", "buzz": "0s"}}}}`, // rules that use none of it
	} {
		if code, out := x.as(x.alice, "PATCH", "/api/v1/settings/alerting", body); code != 200 {
			t.Fatalf("an app by hand: %d %v", code, out)
		}
	}
	check := func(want ...string) string {
		t.Helper()
		code, out := x.as(x.alice, "POST", appPath+"/check", "")
		if want = append(want, "rules todo"); !slices.Contains(want, "availability todo") {
			want = append(want, "availability optional")
		}
		if got := stepsOf(out); code != 200 || !slices.Equal(got, want) {
			t.Errorf("%d %v, not %v", code, got, want)
		}
		return jsonOf(out)
	}
	app.grant("im:message") // which does for sending and changing
	if text := check("permissions todo", "connection done", "test done"); !strings.Contains(text, "Give the app im:message.urgent") || !strings.Contains(text, "/app/cli_1/auth?op_from=openapi\\u0026q=im%3Amessage.urgent") {
		t.Error(text)
	}
	app.granted = map[string]bool{"im:message:send_as_bot": false, "im:message:update": false, "im:message.urgent": false}
	app.sent = nil
	if text := check("approval todo", "connection done", "test todo"); !strings.Contains(text, "/app/cli_1/version") || len(app.sent) != 0 {
		t.Error(text, app.sent)
	}
	app.granted, app.err = nil, feishu.ErrNotInstalled
	check("approval todo", "connection done", "test todo")
	app.err = errors.New("feishu permissions: code 1: busy")
	x.hears.Store(false)
	if text := check("permissions unknown", "connection todo", "test done"); !strings.Contains(text, "code 1: busy") {
		t.Error(text)
	}
	app.err = nil
	app.grant(allGranted...)
	x.hears.Store(true)
	app.refused = map[string]string{"ou_1": "code 230013: Bot has NO availability to this user."}
	if text := check("permissions done", "connection done", "availability todo"); !strings.Contains(text, "Alice: feishu send: code 230013") {
		t.Error(text)
	}
	if code, out := x.as(x.alice, "PATCH", "/api/v1/settings/alerting", `{"settings": {"feishu": {"chat_id": "oc_1"}}}`); code != 200 {
		t.Fatalf("a group: %d %v", code, out)
	}
	app.refused["oc_1"] = "code 230002: Bot/User can NOT be out of the chat."
	check("permissions done", "connection done", "group todo")
	// whoever may send a test may check the app, and reads no more than that
	script := x.e.Token(t, "script", "status:read", "config:write", "accounts:write")
	if code, out := x.c.do("POST", appPath+"/check", script, ""); code != 200 || out["app_id"] != "cli_1" {
		t.Errorf("a script: %d %v", code, out)
	}
	var steps []AppStep
	b, _ := json.Marshal(appSteps(i18n.ZH, mustCurrent(x.s), nil, nil))
	if err := json.Unmarshal(b, &steps); err != nil || len(steps) != 2 {
		t.Errorf("unchecked: %s %v", b, err)
	}
}

func mustCurrent(s *Server) *config.Config {
	cfg, _ := s.Settings.Current()
	return cfg
}

// TestFeishuAppStoppedAsItIsConfirmed: ending the creation and the person's confirmation may cross. Whoever ended it was
// told that nothing is connected, and an app that is being saved is no longer ended.
func TestFeishuAppStoppedAsItIsConfirmed(t *testing.T) {
	t.Parallel()
	x := newScanned(t, (&scannedApp{}).grant(feishu.Scopes...))
	x.f.Confirm(fakefeishu.App{ID: "cli_crossed", Secret: "crossed-secret", OpenID: "ou_alice", Brand: "feishu"})
	begin := func() (*feishuConnect, *feishu.Registration) {
		reg, err := x.s.Feishu.Begin(t.Context(), "feishu", "Beacon", "")
		if err != nil {
			t.Fatal(err)
		}
		return &feishuConnect{state: appWaiting, recipient: "Alice", domain: "feishu", url: reg.URL, stop: func() {}}, reg
	}

	gone, reg := begin()
	x.s.awaitFeishuApp(t.Context(), gone, reg) // the flow holds another, or none
	if x.s.feishuAppID() != "" || gone.state != appWaiting {
		t.Errorf("an app was connected after its creation was ended: %q, %s", x.s.feishuAppID(), gone.state)
	}

	saved, _ := begin()
	saved.saving, saved.stop = true, func() { t.Error("an app was dropped while it was saved") }
	x.s.feishuApp.now = saved
	if code, out := x.as(x.alice, "DELETE", appPath, ""); code != 200 || out["state"] != appWaiting || x.s.feishuApp.now != saved {
		t.Errorf("ending an app that is being saved: %d %v", code, out)
	}
	if got := x.audited("feishu_app_stop"); len(got) != 0 {
		t.Errorf("nothing was ended, and the log says so: %q", got)
	}
}
