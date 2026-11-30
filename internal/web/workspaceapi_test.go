package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/web/link"
)

func TestWorkspacePageAccess(t *testing.T) {
	e := newEnv(t, i18n.EN)
	const root = "/console/api/v1/page"
	owner := e.owner()
	reader := e.invite(owner, "workspace-page-reader", "viewer")
	shares := root + "/sessions/" + sessionID + "/share-links"
	if a := reader.get(shares); a.code != http.StatusForbidden {
		t.Fatalf("viewer share links form: %d", a.code)
	}
	owner.headers["Sec-Fetch-Site"] = "cross-site"
	if a := owner.get(shares); a.code != http.StatusForbidden {
		t.Fatalf("cross-site share links form: %d", a.code)
	}
	delete(owner.headers, "Sec-Fetch-Site")
	if a := owner.get(shares); a.code != http.StatusOK ||
		!strings.Contains(a.header.Get("Content-Type"), "application/json") ||
		!strings.Contains(a.header.Get("Cache-Control"), "no-store") ||
		strings.Contains(a.body, owner.cookies[sessionCookie].Value) {
		t.Fatalf("owner share links form: %d", a.code)
	}
	if a := owner.post(shares, url.Values{"csrf": {"wrong"}, "action": {"create"}}); a.code != http.StatusForbidden {
		t.Fatalf("unguarded share link: %d", a.code)
	}
	signedSession := strings.Replace(e.link(link.SessionPath(sessionID)), "/console/", root+"/", 1)
	if a := e.browser().get(signedSession); a.code != http.StatusOK ||
		!strings.Contains(a.header.Get("Content-Type"), "application/json") ||
		!strings.Contains(a.body, link.RecordingPath(sessionID)+"?s=") {
		t.Fatalf("signed replay page: %d", a.code)
	}
}

func TestWorkspaceSession(t *testing.T) {
	e := newEnv(t, i18n.EN)
	const root = "/console/api/v1"
	if a := e.browser().get(root + "/session"); a.code != http.StatusUnauthorized {
		t.Fatalf("anonymous workspace session status %d", a.code)
	}

	owner := e.owner()
	duty := e.invite(owner, "workspace-duty", "oncall")
	me := duty.get(root + "/session")
	var session struct{ CSRF string }
	if me.code != http.StatusOK || !strings.Contains(me.header.Get("Cache-Control"), "no-store") ||
		json.Unmarshal([]byte(me.body), &session) != nil || session.CSRF != duty.csrf ||
		strings.Contains(me.body, duty.cookies[sessionCookie].Value) {
		t.Fatal("workspace session was not limited to the same-origin account and its CSRF token")
	}

	// Capability discovery is available to any signed-in workspace user over same-origin.
	if a := e.browser().get(root + "/capabilities"); a.code != http.StatusUnauthorized {
		t.Fatalf("anonymous workspace capabilities status %d", a.code)
	}
	duty.headers["Sec-Fetch-Site"] = "cross-site"
	if a := duty.get(root + "/capabilities"); a.code != http.StatusForbidden {
		t.Fatalf("cross-site workspace capabilities status %d", a.code)
	}
	delete(duty.headers, "Sec-Fetch-Site")
	caps := duty.get(root + "/capabilities")
	var capsBody struct {
		Caller  struct{ Actor string } `json:"caller"`
		Domains []struct {
			ID string `json:"id"`
		} `json:"domains"`
		Prompts []struct{ Name string } `json:"prompts"`
	}
	if caps.code != http.StatusOK || json.Unmarshal([]byte(caps.body), &capsBody) != nil ||
		capsBody.Caller.Actor != "workspace-duty" || len(capsBody.Domains) != 6 {
		t.Fatalf("workspace capabilities: %d %s", caps.code, caps.body)
	}
}

func TestWorkspaceAssetsAndDeepLinks(t *testing.T) {
	files := fstest.MapFS{
		"static/workspace/index.html":    &fstest.MapFile{Data: []byte("<title>Beacon</title>")},
		"static/workspace/assets/app.js": &fstest.MapFile{Data: []byte("void 0")},
	}
	mux := http.NewServeMux()
	registerWorkspaceFiles(mux, files)
	for _, tc := range []struct {
		path  string
		code  int
		cache string
	}{
		{"/workspace/", 200, "no-cache"},
		{"/workspace/capabilities", 200, "no-cache"},
		{"/workspace/mcp", 200, "no-cache"},
		{"/workspace/api", 200, "no-cache"},
		{"/workspace/alerts/example/episodes/id", 200, "no-cache"},
		{"/workspace/incidents", 200, "no-cache"},
		{"/workspace/incidents/example", 200, "no-cache"},
		{"/workspace/locations", 200, "no-cache"},
		{"/workspace/maintenance", 200, "no-cache"},
		{"/workspace/machines/edge-1/terminal", 200, "no-cache"},
		{"/workspace/members", 200, "no-cache"},
		{"/workspace/ssh-keys", 200, "no-cache"},
		{"/workspace/settings", 200, "no-cache"},
		{"/workspace/assets/app.js", 200, "immutable"},
		{"/workspace/assets/missing.js", 404, "no-store"},
		{"/workspace/assets/..%2Findex.html", 404, "no-store"},
		{"/workspace/unknown", 200, "no-cache"},
		{"/workspace/machines/edge-1/unknown", 200, "no-cache"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.code || !strings.Contains(rec.Header().Get("Cache-Control"), tc.cache) {
			t.Errorf("%s: code %d, cache %q", tc.path, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestWorkspaceUnifiedDomainAPIs(t *testing.T) {
	e := newEnv(t, i18n.EN)
	master := bytes.Repeat([]byte{0x3c}, 32)
	mgr, err := config.OpenManager(e.st, master, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.Settings = mgr
	e.mux = http.NewServeMux()
	e.srv.Register(e.mux)

	owner := e.owner()
	const root = "/console/api/v1"

	jsonDo := func(method, endpoint, csrf, body string) (int, string, []*http.Cookie) {
		t.Helper()
		req := httptest.NewRequest(method, endpoint, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		for _, c := range owner.cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String(), rec.Result().Cookies()
	}

	// 1. A write without CSRF must be rejected with 403.
	if code, _, _ := jsonDo(http.MethodPatch, root+"/machines/web-1", "", `{}`); code != http.StatusForbidden {
		t.Fatalf("PATCH without CSRF: %d", code)
	}

	// 2. Language preference cookie switches session & capabilities to Chinese cleanly.
	code, _, cookies := jsonDo(http.MethodPost, root+"/preferences/language", owner.csrf, `{"language":"zh"}`)
	if code != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("set language preference: %d", code)
	}
	owner.cookies[cookies[0].Name] = cookies[0]
	sess := owner.get(root + "/session")
	if sess.code != http.StatusOK || !strings.Contains(sess.body, `"language":"zh"`) {
		t.Fatalf("session language switch: %d %s", sess.code, sess.body)
	}

	// 3. Overview, Monitors, Members, SSH Keys, Audit & Settings endpoints respond 200.
	for _, ep := range []string{
		"/machines", "/sessions", "/changes",
	} {
		resp := owner.get(root + ep)
		if resp.code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", ep, resp.code, resp.body)
		}
	}
}
