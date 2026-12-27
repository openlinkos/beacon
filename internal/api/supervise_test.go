package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// supervised is a Beacon with alice, bob and their agents, and what was given to the router.
func supervised(t *testing.T) (*testutil.Env, client, *[]router.Postable) {
	t.Helper()
	sent := &[]router.Postable{}
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		d.Raise = func(_ string, a router.Postable) (string, error) {
			*sent = append(*sent, a)
			return "group", nil
		}
	})
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	e.Bridge.SetCallbackKey(aead)
	c := serveTestAPI(t, e)
	people(t, e)
	return e, c, sent
}

// TestRaiseAlertRoute: an auditor agent, and whoever handles alerts, raises an alert and ends its own; nobody
// ends another's, and a credential without either scope raises none.
func TestRaiseAlertRoute(t *testing.T) {
	t.Parallel()
	e, c, sent := supervised(t)
	watcher, handler, reader := watcherOf(t, e), e.Token(t, "handler", "alerts:write"), e.Token(t, "reader", "status:read", "machines:write", "config:write")
	const raise = `{"name": "UnusualCommands", "severity": "critical", "summary": "codex reads /etc", "labels": {"agent": "codex"}, "for": "30m"}`
	const end = `{"name": "UnusualCommands", "labels": {"agent": "codex"}, "resolved": true}`
	code, out := c.do("POST", "/api/v1/alerts", watcher, raise)
	if code != 201 || out["status"] != "firing" || out["severity"] != "critical" || out["labels"].(map[string]any)["sender"] != "alice / watcher" || out["alert_id"] == "" {
		t.Fatalf("raised: %d %v", code, out)
	}
	if len(*sent) != 1 || (*sent)[0].Annotations["summary"] != "codex reads /etc" || (*sent)[0].EndsAt.Sub((*sent)[0].StartsAt) != 30*time.Minute {
		t.Fatalf("the router got %+v", *sent)
	}
	for name, body := range map[string]string{"no summary": `{"name": "A"}`, "no name": `{"summary": "x"}`, "a name of Beacon's own": `{"name": "OwnerRoleGiven", "summary": "x"}`,
		"a sender of its own": `{"name": "A", "summary": "x", "labels": {"sender": "bob"}}`, "a monitor's label": `{"name": "A", "summary": "x", "labels": {"monitor": "shop"}}`, "too long": `{"name": "A", "summary": "x", "for": "30d"}`, "another field": `{"name": "A", "summary": "x", "sender": "bob"}`} {
		if code, out := c.do("POST", "/api/v1/alerts", watcher, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/alerts", reader, raise); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without the scope: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/alerts", handler, end); code != 404 || out["code"] != "alert.not_raised" {
		t.Errorf("another ends it: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/alerts", watcher, end); code != 200 || out["status"] != "resolved" {
		t.Errorf("it ends its own: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/api/v1/alerts", handler, raise); code != 201 {
		t.Errorf("whoever handles alerts raises one: %d", code)
	}
	for i := range 40 {
		if code, out := c.do("POST", "/api/v1/alerts", watcher, `{"name": "N`+strconv.Itoa(i)+`", "summary": "x"}`); code != 201 {
			if i != 29 || code != 429 || out["code"] != "alerts.rate_limited" { // one was raised above
				t.Errorf("alert %d of this hour: %d %v", i+2, code, out)
			}
			break
		}
	}
}

// TestAuditorsNotesStayOffTheStatusPage: whoever may only raise alerts leaves notes for the team. One for the
// public status page is refused, and none is on a page that publishes every note; those of whoever handles
// alerts are.
func TestAuditorsNotesStayOffTheStatusPage(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	pages := status.New(status.Deps{Config: cfg, Bridge: e.Bridge, Store: e.Store, PublicURL: "https://beacon.example.com"})
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Config: cfg, Status: pages}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}
	people(t, e)
	watcher, handler := watcherOf(t, e), e.Token(t, "handler", "alerts:write", "status:read")
	page := `{"title": "Example Status", "notes": "all", "components": [{"name": "hub", "title": "Hub", "services": ["hub-example-com"]}]}`
	if code, out := c.do("PUT", "/api/v1/config/status_pages/public", e.Token(t, "admin", "config:write"), page); code != 200 {
		t.Fatalf("put a page: %d %v", code, out)
	}
	notes := "/api/v1/alerts/" + testutil.GroupID() + "/notes"
	for _, text := range []string{"public: We were breached", " PUBLIC:we were breached", "\u200bpublic: We were breached"} {
		if code, out := c.do("POST", notes, watcher, `{"text": "`+text+`"}`); code != 403 || out["code"] != "auth.scope" {
			t.Errorf("%q: %d %v", text, code, out)
		}
	}
	if code, out := c.do("POST", notes, watcher, `{"text": "codex read the key before it failed"}`); code != 201 {
		t.Fatalf("a note for the team: %d %v", code, out)
	}
	for _, text := range []string{"public: We are on it", "restarted the hub"} {
		if code, out := c.do("POST", notes, handler, `{"text": "`+text+`"}`); code != 201 {
			t.Fatalf("whoever handles alerts: %d %v", code, out)
		}
	}
	_, body := c.text("GET", "/api/v1/status/public", watcher)
	if !strings.Contains(body, "We are on it") || !strings.Contains(body, "restarted the hub") {
		t.Errorf("the page publishes every note of whoever handles alerts: %s", body)
	}
	if strings.Contains(body, "breached") || strings.Contains(body, "codex read") {
		t.Errorf("an auditor's note is on the public page: %s", body)
	}
}

// TestAgentCallbackRoutes: an owner sets an agent's activity callback, tries it and removes it; its secret is
// answered once; and nobody sets one who could not give the agent a credential, or have Beacon call an address.
func TestAgentCallbackRoutes(t *testing.T) {
	t.Parallel()
	e, c, _ := supervised(t)
	watcherOf(t, e)
	var got string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.Header.Get("X-Beacon-Event") + " " + r.Header.Get("X-Beacon-Signature") + " " + string(b)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	owner := e.Token(t, "owner-script", store.PeopleScopes...)
	const at = "/api/v1/agents/watcher/callback"
	if code, out := c.do("POST", at+"/test", owner, ""); code != 404 || out["code"] != "agent.no_callback" {
		t.Errorf("a test of none: %d %v", code, out)
	}
	code, out := c.do("PUT", at, owner, `{"url": "`+receiver.URL+`/activity", "kinds": ["command", "secret"]}`)
	secret, _ := out["secret"].(string)
	if code != 200 || len(secret) < 24 || out["callback"].(map[string]any)["url"] != receiver.URL+"/activity" {
		t.Fatalf("set: %d %v", code, out)
	}
	if code, body := c.text("GET", "/api/v1/agents/watcher", owner); code != 200 || !strings.Contains(body, `"callback"`) || strings.Contains(body, secret) {
		t.Errorf("read again: %d %s", code, body)
	}
	if code, out := c.do("POST", at+"/test", owner, ""); code != 200 || out["ok"] != true || !strings.HasPrefix(got, "test sha256=") {
		t.Errorf("a test: %d %v, received %s", code, out, got)
	}
	for _, a := range e.Store.AuditLog(100) {
		if strings.Contains(a.Detail, secret) || strings.Contains(a.Detail, "/activity") {
			t.Errorf("the record tells more than where it goes: %+v", a)
		}
	}
	const other = `{"url": "https://hooks.example.com/activity"}`
	for name, body := range map[string]string{"no address": `{}`, "a password in it": `{"url": "https://me:pw@hooks.example.com/"}`, "another scheme": `{"url": "file:///etc/passwd"}`,
		"a kind there is none of": `{"url": "https://hooks.example.com/", "kinds": ["everything"]}`, "a short secret": `{"url": "https://hooks.example.com/", "secret": "short"}`} {
		if code, out := c.do("PUT", at, owner, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	bobs, err := e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "bobs", Owner: "bob", Preset: "oncall", Machines: store.AllAccess(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"an agent": bobs.Secret, "a script without config:write": e.Token(t, "accounts", "status:read", "accounts:write"),
		"a script that administers accounts and settings": e.Token(t, "half", "accounts:write", "config:write")} {
		if code, out := c.do("PUT", at, token, other); code != 403 {
			t.Errorf("%s points it elsewhere: %d %v", name, code, out)
		}
	}
	if code, body := c.text("DELETE", at, owner); code != 204 {
		t.Errorf("removed: %d %s", code, body)
	}
	if code, body := c.text("DELETE", at, owner); code != 404 || !strings.Contains(body, "agent.no_callback") {
		t.Errorf("removed again: %d %s", code, body)
	}
}
