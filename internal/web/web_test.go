package web

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/quick"
	"github.com/openlinkos/beacon/internal/version"
	"github.com/openlinkos/beacon/internal/web/link"
)

// fakeAM is the router: it numbers the silences it makes (sil-1, sil-2, …) and those it only records
// for agents and tokens (agent-sil-1, …), lists those a test gives it, and keeps the ids of those ended.
type fakeAM struct {
	mu       sync.Mutex
	made     int
	agents   int
	silences []alertmanager.Silence
	expired  []string
}

func (a *fakeAM) CreateSilence(context.Context, map[string]string, time.Time, time.Time, string, string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.made++
	return "sil-" + strconv.Itoa(a.made), nil
}

func (a *fakeAM) CreateAgentSilence(context.Context, map[string]string, time.Time, time.Time, string, string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.agents++
	return "agent-sil-" + strconv.Itoa(a.agents), nil
}

func (a *fakeAM) ExpireSilence(_ context.Context, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expired = append(a.expired, id)
	return nil
}

func (a *fakeAM) Silences(context.Context) ([]alertmanager.Silence, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.silences), nil
}

// fakeBot keeps what the chat would have been told.
type fakeBot struct {
	mu   sync.Mutex
	sent []string
}

func (b *fakeBot) Send(_ context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent = append(b.sent, text)
	return nil
}

// told reports whether the chat was told something containing all of parts.
func (b *fakeBot) told(parts ...string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.sent {
		all := true
		for _, p := range parts {
			all = all && strings.Contains(s, p)
		}
		if all {
			return true
		}
	}
	return false
}

const (
	groupKey  = `{}:{alertname="ServiceDown",service="git-example-com"}`
	sessionID = "20261102-095500-abcdef-1"
	hostile   = `<script>alert(1)</script>`
	publicURL = "https://beacon.example.com"
)

// env is a bridge with one firing alert on the machine edge-1, a recorded shell session of its agent, and the
// pages' server over both; now is fixed.
type env struct {
	t      *testing.T
	srv    *Server
	st     *store.Store
	b      *bridge.Bridge
	signer *link.Signer
	mux    *http.ServeMux
	now    time.Time
	id     string
	bot    *fakeBot
	am     *fakeAM
	cdb    *configdb.Service
}

func newEnv(t *testing.T, lang i18n.Lang) *env {
	t.Helper()
	return newEnvWithProbe(t, lang, nil)
}

func newEnvWithProbe(t *testing.T, lang i18n.Lang, board *probenow.Board) *env {
	t.Helper()
	return newEnvWithDeps(t, lang, func(d *bridge.Deps) { d.ProbeNow = board })
}

// newEnvWithDeps is newEnv with the bridge's collaborators as with says.
func newEnvWithDeps(t *testing.T, lang i18n.Lang, with func(*bridge.Deps)) *env {
	t.Helper()
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	e := &env{t: t, now: now, bot: &fakeBot{}, am: &fakeAM{}}
	cfg := &config.Config{Language: string(lang), Location: time.UTC, PublicURL: publicURL, AckTTL: config.Duration(4 * time.Hour),
		Feishu: config.Feishu{MonthlyBudget: 1000}, OnCallByID: map[string]config.OnCaller{},
		Escalation: map[string]config.Policy{"critical": {Channel: "webhook"}, "warning": {Channel: "webhook"}, "info": {Channel: "webhook"}}}
	st, _ := quick.Store(t)
	e.st = st
	// the store's clock held still with the rest of the env, but ticked a nanosecond a call: what it
	// stamps must never collide
	tick := new(atomic.Uint64)
	st.SetClock(func() time.Time { return e.now.Add(time.Duration(tick.Add(1))) })
	var err error
	e.signer, err = link.NewSigner(bytes.Repeat([]byte{1}, link.KeySize), time.Hour, func() time.Time { return e.now })
	if err != nil {
		t.Fatal(err)
	}
	pages := &link.Pages{Signer: e.signer, PublicURL: publicURL}
	deps := bridge.Deps{Config: cfg, Store: st, AM: e.am, Bot: e.bot, Pages: pages, Now: func() time.Time { return e.now }}
	if with != nil {
		with(&deps)
	}
	e.b = bridge.New(deps)
	err = e.b.HandleWebhook(context.Background(), alertmanager.Webhook{Version: "4", GroupKey: groupKey, Status: "firing",
		GroupLabels:       map[string]string{"alertname": "ServiceDown", "service": "git-example-com"},
		CommonLabels:      map[string]string{"alertname": "ServiceDown", "service": "git-example-com", "severity": "critical", "host": "edge-1", "note": hostile},
		CommonAnnotations: map[string]string{"summary": "git.example.com is down " + hostile, "description": "No answer from 2 locations"},
		Alerts:            []alertmanager.Alert{{Status: "firing", Fingerprint: "f1", StartsAt: now.Add(-10 * time.Minute)}}})
	if err != nil {
		t.Fatal(err)
	}
	e.id = bridge.GroupID(groupKey)
	if _, err := e.b.AddNote(context.Background(), e.id, bridge.Actor{Name: "claude-code", Via: "mcp"}, "restarting the relay "+hostile); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	gate, err := sshgate.New(sshgate.Deps{Store: st, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: dir, Lang: lang, Pages: pages, Bot: e.bot, LocalMachines: true, // the machines listen on loopback
		Now: func() time.Time { return e.now }})
	if err != nil {
		t.Fatal(err)
	}
	zero, one := 0, 1
	rec := store.SessionRecord{ID: sessionID, Agent: "claude-code", Via: "ssh", Machine: "edge-1", Kind: "shell", Run: e.id + "/d1",
		Started: now.Add(-5 * time.Minute), Ended: now.Add(-3 * time.Minute), Exit: &zero, Commands: 2, Recording: "2026/11/02/" + sessionID}
	if err := st.PutSession(rec); err != nil {
		t.Fatal(err)
	}
	day := filepath.Join(dir, "2026", "11", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	cast := strings.Join([]string{
		`{"version":3,"term":{"cols":80,"rows":24,"type":"xterm-256color"},"timestamp":1762073700,"command":"","title":"claude-code on edge-1"}`,
		`[0.5,"o","edge-1$ "]`,
		`[1.0,"i","systemctl restart relay\r"]`,
		`[0.1,"m","systemctl restart relay"]`,
		`[0.2,"o","systemctl restart relay\r\nrelay restarted\r\nedge-1$ "]`,
		`[0.3,"r","100x30"]`,
		`[0.4,"i","false\r"]`,
		`[0.1,"m","false"]`,
		`[0.1,"o","false\r\nedge-1$ exit\r\n"]`,
		`[0.2,"x","0"]`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(day, sessionID+".cast"), []byte(cast), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := sshgate.Transcript{SessionRecord: rec, Commands: []sshgate.Command{
		{Command: "systemctl restart relay", Output: "relay restarted", Exit: &zero, Started: rec.Started, Ms: 1200},
		{Command: "false " + hostile, Output: "", Exit: &one, Started: rec.Started.Add(2 * time.Second), Ms: 5},
	}}
	b, _ := json.Marshal(tr)
	if err := os.WriteFile(filepath.Join(day, sessionID+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	// a second session, of no run of the alert's
	other := store.SessionRecord{ID: "20261102-095600-abcdef-1", Agent: "codex", Via: "mcp", Machine: "edge-2", Kind: "exec", Command: "uptime",
		Started: now.Add(-4 * time.Minute), Ended: now.Add(-4 * time.Minute), Exit: &zero}
	_ = st.PutSession(other)

	// the console's: the configuration, machines, an agent's call, the hooks, the gateway's last writes
	e.cdb = configdb.Open(configdb.Deps{Store: st, Lang: lang, Now: func() time.Time { return e.now }})
	alice := configdb.Actor{Name: "alice", Via: "api"}
	for _, loc := range []kv{{"edge-1", `{"name": "Europe - Frankfurt", "region": "overseas"}`}, {"edge-2", `{"name": "Asia - Shanghai", "region": "mainland"}`}} {
		if _, err := e.cdb.Put(context.Background(), alice, "locations", loc.K, json.RawMessage(loc.V), "new location "+hostile); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []store.Machine{
		{Name: "edge-1", Address: "192.0.2.10:22", User: "beacon", Critical: true, Note: "the relay " + hostile, Added: now.Add(-48 * time.Hour), AddedBy: "alice"},
		{Name: "edge-2", Address: store.ConnectorAddress, User: "beacon", Added: now.Add(-24 * time.Hour)},
	} {
		if err := st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	g, _ := st.Group(e.id)
	g.Agents = append(g.Agents, store.AgentCall{Hook: "oncall", Kind: "webhook", Event: "firing", Delivery: "d1", Status: "ok", Attempts: 1, Code: 202,
		At: now.Add(-9 * time.Minute), Done: now.Add(-9 * time.Minute)})
	if err := st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutChange(store.Change{Time: now.Add(-20 * time.Minute), Source: "flux", Kind: "deploy", Service: "git-example-com",
		Summary: "relay 1.2.3 " + hostile, PostedBy: "ci"}, now.Add(-30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.srv = &Server{Bridge: e.b, SSH: gate, Auth: &api.Auth{Store: st, Now: func() time.Time { return e.now }}, Pages: pages, Lang: lang, Location: time.UTC, Now: func() time.Time { return e.now },
		Store: st, Config: e.cdb, Version: "v0.3.0-test"}
	e.mux = http.NewServeMux()
	e.srv.Register(e.mux)
	return e
}

// link is the signed relative link to path, as the pages hand them out.
func (e *env) link(path string) string { return path + "?" + e.signer.Query(path) }

func (e *env) get(path, token string) (int, string, http.Header) {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b), rec.Header()
}

// token makes a token with scopes; one with people's scopes reaches all machines, as a token from before
// machine access was explicit was moved to.
func (e *env) token(name string, scopes ...string) string {
	e.t.Helper()
	secret, _, err := e.st.CreateToken(name, scopes, time.Hour, "test")
	if err != nil {
		e.t.Fatal(err)
	}
	if slices.ContainsFunc(scopes, func(sc string) bool { return slices.Contains(store.PeopleScopes, sc) }) {
		if _, err := e.st.UpdateToken(name, func(t *store.Token) error { t.MachineAccess = store.AllAccess(); return nil }); err != nil {
			e.t.Fatal(err)
		}
	}
	return secret
}

var hrefRe = regexp.MustCompile(`href="([^"]+)"`)

// hrefs lists the links in a page that start with prefix, unescaped.
func hrefs(body, prefix string) []string {
	var out []string
	for _, m := range hrefRe.FindAllStringSubmatch(body, -1) {
		if u := html.UnescapeString(m[1]); strings.HasPrefix(u, prefix) {
			out = append(out, u)
		}
	}
	return out
}

func checkHeaders(t *testing.T, hd http.Header) {
	t.Helper()
	csp := hd.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'wasm-unsafe-eval'") || strings.Contains(csp, "unsafe-inline") || !strings.Contains(csp, "default-src 'none'") ||
		!strings.Contains(csp, "connect-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP %q", csp)
	}
	if hd.Get("X-Robots-Tag") == "" || !strings.Contains(hd.Get("X-Robots-Tag"), "noindex") {
		t.Errorf("X-Robots-Tag %q", hd.Get("X-Robots-Tag"))
	}
	if hd.Get("Referrer-Policy") != "no-referrer" || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("X-Frame-Options") != "DENY" {
		t.Errorf("headers %v", hd)
	}
}

// noInlineScript checks that every script on the page comes from a file, and nothing is styled inline.
func noInlineScript(t *testing.T, body string) {
	t.Helper()
	for _, m := range regexp.MustCompile(`<script[^>]*>`).FindAllString(body, -1) {
		if !strings.Contains(m, `src="/static/`) {
			t.Errorf("inline script: %s", m)
		}
	}
	if strings.Contains(body, " style=") || strings.Contains(body, "<style") || strings.Contains(body, "javascript:") {
		t.Error("the page has inline styles or javascript: links")
	}
	if strings.Contains(body, hostile) {
		t.Error("hostile text reached the page unescaped")
	}
	for _, u := range hrefs(body, "http") {
		if !strings.HasPrefix(u, publicURL) && !projectLink(u) {
			t.Errorf("a link leaves Beacon: %s", u)
		}
	}
}

// projectLink reports whether u is one of the project's own addresses, the only places outside
// Beacon a page of the console links to by itself.
func projectLink(u string) bool {
	const phone = "guide/drills#verify-phone-delivery-and-handover"
	const chat = "guide/drills#verify-chat-delivery"
	return slices.Contains([]string{docsURL(i18n.EN), docsURL(i18n.ZH), version.Repo, issuesURL,
		docsURL(i18n.EN) + phone, docsURL(i18n.ZH) + phone, docsURL(i18n.EN) + chat, docsURL(i18n.ZH) + chat}, u)
}

func TestAlertPage(t *testing.T) {
	e := newEnv(t, i18n.EN)
	path := link.AlertPath(e.id)
	code, body, hd := e.get(e.link(path), "")
	if code != 200 {
		t.Fatalf("alert page: %d %s", code, body)
	}
	checkHeaders(t, hd)
	noInlineScript(t, body)
	if ct := hd.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type %q", ct)
	}
	if hd.Get("Cache-Control") != "private, no-store" {
		t.Errorf("cache control %q", hd.Get("Cache-Control"))
	}
	for _, want := range []string{
		`<html lang="en">`, "git.example.com is down &lt;script&gt;", "Firing", "Critical", "Since 2026-11-02 09:50:00 (10 min)",
		"No answer from 2 locations", "edge-1", "claude-code", "restarting the relay &lt;script&gt;", // the note
		"Response record", "Alert started", "left a note via MCP", "Sign in to act on this alert",
		"This link is valid until 2026-11-02 11:00:00", `data-brand="beacon"`,
		`<dt>note</dt><dd class="ol-mono ol-break">&lt;script&gt;alert(1)&lt;/script&gt;</dd>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, no := range []string{`id="alert-evidence"`, `id="alert-sessions"`, "<dt>service</dt>", "<dt>severity</dt>", "imeline"} { // empty, or said at the top
		if strings.Contains(body, no) {
			t.Errorf("the page has %q", no)
		}
	}
	if strings.Contains(body, "codex") || strings.Contains(body, "edge-2") {
		t.Error("another machine's session is on the page")
	}
	if strings.Contains(body, "systemctl restart relay") || strings.Contains(body, "false &lt;script&gt;") || strings.Contains(body, sessionID) {
		t.Error("the signed alert exposed session records")
	}
	if len(hrefs(body, link.SignInPath(path))) == 0 {
		t.Fatal("the shared alert did not send a visitor back to this alert after sign-in")
	}
	// signed in, the console's page instead
	if page := e.owner().get(e.link(path)); page.code != http.StatusFound || page.header.Get("Location") != "/workspace/alerts/"+e.id {
		t.Errorf("the signed-in owner: %d %q", page.code, page.header.Get("Location"))
	}
}

// The page has the changes from before the alert started in a list of their own, each once with what it was
// about, and none made since; and no such list when there were none.
func TestAlertPageListsTheChangesBefore(t *testing.T) {
	e := newEnv(t, i18n.EN)
	if _, err := e.b.RecordChange(t.Context(), store.Change{Source: "ci", Kind: "deploy", Service: "git-example-com", Machine: "edge-1",
		Summary: "relay 1.4.2", URL: "https://ci.example.com/run/1", Time: e.now.Add(-15 * time.Minute)}, "ci-token"); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		t.Helper()
		code, body, _ := e.get(e.link(link.AlertPath(e.id)), "")
		if code != 200 {
			t.Fatalf("alert page: %d", code)
		}
		return body
	}
	body := page()
	_, list, _ := strings.Cut(body, `id="alert-changes"`)
	list, _, _ = strings.Cut(list, "</section>")
	for _, want := range []string{"Changes before it started", "Change by ci (Deploy) · git-example-com · edge-1", "relay 1.4.2",
		`<a href="https://ci.example.com/run/1" rel="noopener noreferrer">`} {
		if !strings.Contains(list, want) {
			t.Errorf("the changes before it lack %q", want)
		}
	}
	if n := strings.Count(body, "relay 1.4.2"); n != 1 || !strings.Contains(body, `href="#alert-changes"`) {
		t.Errorf("the change is on the page %d times", n)
	}

	e.now = e.now.Add(3 * time.Hour)
	if _, err := e.b.RecordChange(t.Context(), store.Change{Source: "ci", Kind: "deploy", Service: "git-example-com", Summary: "relay 1.4.3",
		Time: e.now.Add(-time.Hour)}, "ci-token"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page(), "relay 1.4.3") {
		t.Error("the page has a change made hours into the alert")
	}
	g, _ := e.st.Group(e.id)
	g.StartsAt = e.now
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	if body = page(); strings.Contains(body, "alert-changes") || strings.Contains(body, "Changes before it started") {
		t.Error("the page has an empty list of changes")
	}
}

// What was done about the alert is on its page once, in the record: its notes and the calls to agents.
func TestAlertPageHasItsRecordOnce(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, _ := e.st.Group(e.id)
	g.Agents = []store.AgentCall{{Hook: "claude-oncall", Kind: "webhook", Event: "firing", Delivery: "d-1", Status: "failed", At: e.now, Done: e.now}}
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		t.Helper()
		code, body, _ := e.get(e.link(link.AlertPath(e.id)), "")
		if code != 200 {
			t.Fatalf("alert page: %d", code)
		}
		return body
	}
	body := page()
	if n := strings.Count(body, "callback claude-oncall"); n != 1 || !strings.Contains(body, "Delivery to callback claude-oncall failed") {
		t.Errorf("the call to the agent is on the page %d times", n)
	}
	if n := strings.Count(body, "restarting the relay"); n != 1 {
		t.Errorf("the note is on the page %d times", n)
	}
	long := strings.Repeat("the relay is slow to start, ", 12) + "and that is the end of it"
	if _, err := e.b.AddNote(t.Context(), e.id, bridge.Actor{Name: "alice", Via: "console"}, long); err != nil {
		t.Fatal(err)
	}
	if body = page(); strings.Count(body, long) != 1 {
		t.Error("a long note is not on the page once, whole")
	}
}

// The top says that nobody was told while the alert fires and nobody was: neither a recipient, whom the record
// names, nor a notification channel, which only the record of notifications has.
func TestAlertPageSaysThatNobodyWasTold(t *testing.T) {
	e := newEnv(t, i18n.EN)
	untold := func() bool {
		t.Helper()
		return strings.Contains(alertResponse(t, e.shared(link.AlertPath(e.id))), "No channel has accepted a notification")
	}
	if untold() {
		t.Error("the group bot took the alert, and the page says that nobody was told")
	}
	g, _ := e.st.Group(e.id)
	g.Channel, g.ChannelAt = "", time.Time{}
	g.Notifications = []store.Notification{{At: e.now, Channel: "webhook", Result: "failed"}}
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.PruneNotifications(e.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !untold() {
		t.Error("nobody was told, and the page does not say so")
	}
	if err := e.st.PutNotification(store.NotificationRecord{ID: store.NoticeID(e.now, "ops"), Alert: g.ID, Episode: g.Episode, Event: "firing",
		To: store.NoticeToChannel, Channel: "ops", At: e.now, Result: store.NoticeDelivered, Attempts: 1}); err != nil {
		t.Fatal(err)
	}
	if untold() {
		t.Error("a notification channel took the alert, and the page says that nobody was told")
	}
}

// What each location sees is on the page of an alert that a monitor raised, with why it could not be read; of any
// other the page has no such part.
func TestAlertPageHasProbesOfAMonitorAlone(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, ev, record, err := e.b.IncidentPageFor(t.Context(), e.id, "", store.Principal{})
	if err != nil {
		t.Fatal(err)
	}
	ev.Probes.Error = "VictoriaMetrics: timeout"
	page := func() alertPage {
		return e.srv.alertPage(httptest.NewRequest(http.MethodGet, "/", nil), ev, record, g, access{})
	}
	if p := page(); p.ProbesError != "" || len(p.Probes) != 0 {
		t.Errorf("an alert of no monitor: %q", p.ProbesError)
	}
	ev.Alert.Labels["monitor"] = "git-example-com"
	if p := page(); p.ProbesError != ev.Probes.Error {
		t.Errorf("a monitor's alert: %q", p.ProbesError)
	}
}

// The page lists the latest of a long record, and says so.
func TestAlertPageCutsALongRecord(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, ev, record, err := e.b.IncidentPageFor(t.Context(), e.id, "", store.Principal{})
	if err != nil {
		t.Fatal(err)
	}
	if p := e.srv.alertPage(httptest.NewRequest(http.MethodGet, "/", nil), ev, record, g, access{}); p.RecordNote != "" || len(p.Record) != len(record) {
		t.Errorf("a short record: %d of %d, %q", len(p.Record), len(record), p.RecordNote)
	}
	for range 300 {
		record = append(record, bridge.Event{Kind: "note", By: "alice", Via: "console", At: e.now, Text: "again"})
	}
	p := e.srv.alertPage(httptest.NewRequest(http.MethodGet, "/", nil), ev, record, g, access{})
	if p.RecordNote != "Only the latest 300 entries are shown." || len(p.Record) != 300 || p.Record[0].Kind != "note" {
		t.Errorf("a long record: %d rows, %q, %+v", len(p.Record), p.RecordNote, p.Record[0])
	}
}

func TestSessionPage(t *testing.T) {
	e := newEnv(t, i18n.EN)
	path := link.SessionPath(sessionID)
	code, body, hd := e.get(e.link(path), "")
	if code != 200 {
		t.Fatalf("session page: %d %s", code, body)
	}
	checkHeaders(t, hd)
	noInlineScript(t, body)
	for _, want := range []string{
		"claude-code", "edge-1", sessionID, "interactive shell", "SSH", "2 min", "exit 0",
		"systemctl restart relay", "false &lt;script&gt;", "exit 1", "1.2 s", "5 ms",
		`<script src="/static/asciinema-player.min.js?v=`, `<script src="/static/beacon-player.js?v=`,
		`<link rel="stylesheet" href="/static/asciinema-player.css?v=`, `id="player"`, `data-src="/console/sessions/` + sessionID + `/recording?s=`,
		`data-error="The recording could not be loaded"`, "Download the recording",
		"Commands are parsed from the shell&#39;s output, which a program can fake.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	recs := hrefs(body, link.RecordingPath(sessionID))
	if len(recs) == 0 {
		t.Fatal("no recording link")
	}
	code, cast, hd := e.get(recs[0], "")
	if code != 200 || hd.Get("Content-Type") != "application/x-asciicast" || !strings.HasPrefix(cast, `{"version":3,`) || !strings.Contains(cast, `"x","0"`) {
		t.Errorf("recording: %d %q %q", code, hd.Get("Content-Type"), cast)
	}
	if code, _, _ := e.get(link.RecordingPath(sessionID), ""); code != 404 {
		t.Errorf("the recording without a signature: %d", code)
	}

	// a session still open, without a transcript: its record alone makes a page, without a player
	open := store.SessionRecord{ID: "20261102-095900-abcdef-1", Agent: "claude-code", Via: "mcp", Machine: "edge-1", Kind: "exec", Command: "journalctl -u relay",
		Started: e.now.Add(-time.Minute), Recording: "2026/11/02/20261102-095900-abcdef-1"}
	_ = e.st.PutSession(open)
	code, body, _ = e.get(e.link(link.SessionPath(open.ID)), "")
	if code != 200 || !strings.Contains(body, "No end recorded") || !strings.Contains(body, "Capture pending") || strings.Contains(body, `id="player"`) {
		t.Errorf("open session: %d %s", code, body)
	}
}

func TestSessionEvidenceExplainsIndependentCaptureStates(t *testing.T) {
	e := newEnv(t, i18n.EN)
	legacy, ok := e.st.Session(sessionID)
	if !ok {
		t.Fatal("session fixture missing")
	}
	for _, tt := range []struct {
		name       string
		change     func(*store.SessionRecord)
		labels     []string
		replayable bool
	}{
		{"legacy readable", func(*store.SessionRecord) {}, []string{"Capture status unknown"}, true},
		{"truncated replay only", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState = store.EvidenceTruncated, store.EvidenceUnavailable
		}, []string{"Truncated", "Unavailable"}, true},
		{"closed at the recording limit", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState, r.Stopped = store.EvidenceTruncated, store.EvidenceComplete, store.StoppedRecordingLimit
		}, []string{"Session closed: the recording reached its size limit."}, true},
		{"closed when the recording failed", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState, r.Stopped = store.EvidenceUnavailable, store.EvidenceComplete, store.StoppedRecordingFailed
		}, []string{"Session closed: the recording could not be written."}, false},
		{"interrupted as Beacon stopped", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState, r.Stopped = store.EvidenceTruncated, store.EvidenceUnavailable, store.StoppedInterrupted
		}, []string{"Interrupted", "Truncated"}, true},
		{"failed replay", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState = store.EvidenceUnavailable, store.EvidenceComplete
		}, []string{"Unavailable", "systemctl restart relay"}, false},
		{"missing backing files", func(r *store.SessionRecord) {
			r.Recording, r.RecordingState, r.TranscriptState = "2026/11/02/missing", store.EvidenceComplete, store.EvidenceComplete
		}, []string{"The recording cannot be opened from storage.", "Unavailable"}, false},
		{"metadata-only transfer", func(r *store.SessionRecord) {
			r.Kind, r.RecordingState, r.TranscriptState = "sftp", store.EvidenceMetadataOnly, store.EvidenceMetadataOnly
		}, []string{"Metadata only", "No transcript for this kind of session"}, false},
		{"metadata-only shell transcript", func(r *store.SessionRecord) {
			r.RecordingState, r.TranscriptState = store.EvidenceComplete, store.EvidenceMetadataOnly
		}, []string{"No command records from this shell"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := legacy
			tt.change(&rec)
			if err := e.st.PutSession(rec); err != nil {
				t.Fatal(err)
			}
			page := e.shared(link.SessionPath(rec.ID))
			if page.code != http.StatusOK {
				t.Fatalf("session page status %d", page.code)
			}
			for _, label := range tt.labels {
				if !strings.Contains(page.body, label) {
					t.Errorf("session page missing %q", label)
				}
			}
			if hasPlayer := strings.Contains(page.body, `id="player"`); hasPlayer != tt.replayable || (len(hrefs(page.body, link.RecordingPath(rec.ID))) != 0) != tt.replayable {
				t.Error("player and download visibility disagree with replay availability")
			}
		})
	}
}

func TestAccess(t *testing.T) {
	e := newEnv(t, i18n.EN)
	alert, session := link.AlertPath(e.id), link.SessionPath(sessionID)
	cases := []struct {
		name  string
		path  string
		token string
		code  int
	}{
		{"alert without a signature: the console's", alert, "", 302},
		{"alert with a signature for another path", alert + "?" + e.signer.Query(link.AlertPath("0cdfbada62de")), "", 404},
		{"alert with a tampered signature", e.link(alert) + "x", "", 404},
		{"unknown alert with a good signature", e.link(link.AlertPath("0cdfbada62de")), "", 404},
		{"unknown session with a good signature", e.link(link.SessionPath("20261102-000000-abcdef-1")), "", 404},
		{"session with a token lacking the scope", session, e.token("reader", "status:read"), 404},
		{"alert with a token lacking the scope", alert, e.token("ssh-only", "machines:ssh"), 404},
		{"a wrong token", alert, "lbt_wrong", 404},
		{"alert with status:read", alert, e.token("status", "status:read"), 200},
		{"session with sessions:read", session, e.token("sessions", "sessions:read"), 200},
		{"session with machines:ssh", session, e.token("ssh", "machines:ssh"), 200},
		{"recording with sessions:read", link.RecordingPath(sessionID), e.token("rec", "sessions:read"), 200},
		{"static needs nothing", "/static/beacon.css", "", 200},
		{"the icon browsers ask for", "/favicon.ico", "", 200},
		{"the icon pages name", "/static/favicon.svg", "", 200},
		{"nothing else under static", "/static/NOTICE", "", 404},
	}
	for _, c := range cases {
		code, body, hd := e.get(c.path, c.token)
		if code != c.code {
			t.Errorf("%s: %d, want %d", c.name, code, c.code)
		}
		if code == 404 && (strings.Contains(body, "edge-1") || strings.Contains(body, "git.example.com") || hd.Get("WWW-Authenticate") != "") {
			t.Errorf("%s: a 404 that says something: %s %v", c.name, body, hd)
		}
		checkHeaders(t, hd)
	}
	// A token-opened session page links to the recording with the same access requirements.
	code, body, _ := e.get(session, e.token("sessions2", "sessions:read"))
	if code != 200 || !strings.Contains(body, "Opened with API access") {
		t.Fatalf("token page: %d", code)
	}
	recs := hrefs(body, link.RecordingPath(sessionID))
	if len(recs) != 1 || recs[0] != link.RecordingPath(sessionID) {
		t.Fatalf("recording path of a token-opened page: %v", recs)
	}
	// the link expires
	signed := e.link(alert)
	e.now = e.now.Add(time.Hour)
	if code, _, _ := e.get(signed, ""); code != 404 {
		t.Errorf("an expired link opens the page: %d", code)
	}
	// without the SSH channel, session pages do not exist
	e.srv.SSH = nil
	if code, _, _ := e.get(e.link(session), ""); code != 404 {
		t.Errorf("a session page without the channel: %d", code)
	}
}

func TestStatic(t *testing.T) {
	e := newEnv(t, i18n.EN)
	for name, ct := range staticFiles {
		code, body, hd := e.get("/static/"+name, "")
		if code != 200 || hd.Get("Content-Type") != ct || hd.Get("ETag") == "" || len(body) == 0 || !strings.Contains(hd.Get("Cache-Control"), "max-age") {
			t.Errorf("%s: %d %q %q", name, code, hd.Get("Content-Type"), hd.Get("ETag"))
		}
		req := httptest.NewRequest(http.MethodGet, "/static/"+name, nil)
		req.Header.Set("If-None-Match", hd.Get("ETag"))
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotModified {
			t.Errorf("%s: If-None-Match answers %d", name, rec.Code)
		}
	}
	_, js, _ := e.get("/static/asciinema-player.min.js", "")
	if !strings.Contains(js, "asciicast v3") {
		t.Error("the player bundle does not mention asciicast v3")
	}
	if code, body, _ := e.get("/static/../web.go", ""); code == 200 || strings.Contains(body, "package web") {
		t.Errorf("a path outside static: %d", code) // the mux cleans the path and redirects; the cleaned path is 404
	}
}

func TestChinesePage(t *testing.T) {
	e := newEnv(t, i18n.ZH)
	code, body, _ := e.get(e.link(link.AlertPath(e.id)), "")
	if code != 200 || !strings.Contains(body, `<html lang="zh-CN">`) || !strings.Contains(body, i18n.T(i18n.ZH, "Response record")) ||
		!strings.Contains(body, i18n.T(i18n.ZH, "Firing")) || !strings.Contains(body, i18n.T(i18n.ZH, "Sign in to act on this alert")) {
		t.Errorf("Chinese page: %d", code)
	}
	code, body, _ = e.get(e.link(link.SessionPath(sessionID)), "")
	if code != 200 || !strings.Contains(body, i18n.T(i18n.ZH, "interactive shell")) || !strings.Contains(body, i18n.T(i18n.ZH, "Download the recording")) {
		t.Errorf("Chinese session page: %d", code)
	}
}

// findBrowser returns the browser BEACON_BROWSER names, or, for "auto", a Chrome, Chromium or Edge found
// where they are usually installed; "" when there is none.
func findBrowser() string {
	b := os.Getenv("BEACON_BROWSER")
	if b != "auto" {
		return b
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "msedge", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	for _, p := range []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// TestBrowser opens the session page in a headless browser (BEACON_BROWSER names a Chrome or Edge
// binary, or is "auto") and checks that the player rendered the recording under the pages'
// Content-Security-Policy: the terminal's text appears in the DOM only when the WebAssembly ran and the
// recording was fetched.
func TestBrowser(t *testing.T) {
	browser := findBrowser()
	if browser == "" {
		t.Skip("set BEACON_BROWSER to a Chrome or Edge binary, or to auto, to run the player under the CSP")
	}
	e := newEnv(t, i18n.EN)
	srv := httptest.NewServer(e.mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless=new", "--disable-gpu", "--no-sandbox", "--no-first-run", "--virtual-time-budget=8000",
		"--enable-logging=stderr", "--user-data-dir="+t.TempDir(), "--dump-dom", srv.URL+e.link(link.SessionPath(sessionID)))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", browser, err, stderr.String())
	}
	dom := string(out)
	if strings.TrimSpace(dom) == "" { // a browser always dumps at least <html>: it could not run here (a sandbox, say)
		t.Skipf("%s produced no DOM here\n%s", browser, stderr.String())
	}
	if !strings.Contains(dom, "ap-player") || !strings.Contains(dom, "relay restarted") {
		t.Errorf("the player did not render the recording (%s):\n%s\n%s", browser, dom, stderr.String())
	}
	if strings.Contains(stderr.String(), "Content Security Policy") || strings.Contains(stderr.String(), "Refused to") {
		t.Errorf("the browser reported a policy violation:\n%s", stderr.String())
	}
}
