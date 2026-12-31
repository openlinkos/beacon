package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/testutil"
)

type client struct {
	t   *testing.T
	srv *httptest.Server
}

func (c client) do(method, path, token, body string) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.srv.Client().Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if resp.StatusCode < 300 {
		takenAsDescribed(c.t, method, path, body)
	}
	return resp.StatusCode, out
}

func setup(t *testing.T) (*testutil.Env, client) {
	e := testutil.New(t)
	return e, serveTestAPI(t, e)
}

func serveTestAPI(t *testing.T, e *testutil.Env) client {
	t.Helper()
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default()}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return client{t, srv}
}

func TestAuth(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	read := e.Token(t, "reader", "status:read")
	if code, _ := c.do("GET", "/api/v1/openapi.yaml", "", ""); code != 200 {
		t.Errorf("the description is public: %d", code)
	}
	// a request without a valid token is pointed at the reference, which says how to get one
	if code, out := c.do("GET", "/api/v1/alerts", "", ""); code != 401 || out["code"] != "auth.required" || out["docs"] != DocsURL || out["error"] == nil {
		t.Errorf("no token: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/alerts", "lbt_wrong", ""); code != 401 || out["code"] != "auth.invalid" || out["docs"] != "https://beacon.openlinkos.com/reference/api" {
		t.Errorf("bad token: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/alerts/"+testutil.GroupID()+"/ack", read, ""); code != 403 || out["code"] != "auth.scope" || out["docs"] != nil {
		t.Errorf("read token writing: %d %v", code, out)
	}
	for range 20 {
		c.do("GET", "/api/v1/alerts", "lbt_wrong", "")
	}
	if code, out := c.do("GET", "/api/v1/alerts", "lbt_wrong", ""); code != 429 || out["code"] != "auth.too_many_failures" {
		t.Errorf("after many failures a bad token waits: %d %v", code, out)
	}
	// a token that already worked from this address is still checked; one that never did waits
	if code, out := c.do("GET", "/api/v1/alerts", read, ""); code != 200 {
		t.Errorf("a token that worked from here before: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/alerts", e.Token(t, "fresh", "status:read"), ""); code != 429 || out["code"] != "auth.too_many_failures" {
		t.Errorf("after many failures a token new here waits: %d %v", code, out)
	}
}

// TestLockoutNamesTheWait checks that a locked address is told it is locked and how long to wait,
// on the dedicated code, and that a good token does not get past the lockout.
func TestLockoutNamesTheWait(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	good := e.Token(t, "reader", "status:read")
	if code, out := c.do("GET", "/api/v1/alerts", "lbt_wrong", ""); code != http.StatusUnauthorized || out["code"] != "auth.invalid" {
		t.Fatalf("one bad token is not a lockout: %d %v", code, out)
	}
	for range 19 { // twenty failures in all, then the address is locked
		c.do("GET", "/api/v1/alerts", "lbt_wrong", "")
	}
	req, err := http.NewRequest(http.MethodGet, c.srv.URL+"/api/v1/alerts", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+good)
	resp, err := c.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	wait, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	msg, _ := out["error"].(string)
	if resp.StatusCode != http.StatusTooManyRequests || out["code"] != "auth.too_many_failures" ||
		!strings.Contains(msg, "too many failed attempts from this address") || !strings.Contains(msg, "try again in") ||
		err != nil || wait < 1 || wait > 600 {
		t.Fatalf("lockout: %d Retry-After=%q %s", resp.StatusCode, resp.Header.Get("Retry-After"), b)
	}
}

func TestOperations(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	read := e.Token(t, "reader", "status:read")
	write := e.Token(t, "claude-code", "status:read", "alerts:write")
	id := testutil.GroupID()

	code, out := c.do("GET", "/api/v1/alerts", read, "")
	alerts, _ := out["alerts"].([]any)
	if code != 200 || len(alerts) != 1 || alerts[0].(map[string]any)["id"] != id {
		t.Fatalf("alerts: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/alerts?state=odd", read, ""); code != 400 {
		t.Errorf("bad state: %d", code)
	}
	if code, out := c.do("GET", "/api/v1/alerts/nope", read, ""); code != 404 || out["code"] != "alert.not_found" {
		t.Errorf("unknown alert: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/alerts/"+id+"/ack", write, `{"note":"looking"}`)
	if ack, _ := out["ack"].(map[string]any); code != 200 || ack["via"] != "api" || ack["by"] != "claude-code" {
		t.Fatalf("ack: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/alerts/"+id+"/silence", write, `{"duration":"1h"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("silence without a comment: %d %v", code, out)
	}
	if code, _ := c.do("POST", "/api/v1/alerts/"+id+"/silence", write, `{"duration":"1h","comment":"x","extra":1}`); code != 400 {
		t.Errorf("unknown fields are refused: %d", code)
	}
	// a token's silence is recorded, muting nothing
	code, out = c.do("POST", "/api/v1/alerts/"+id+"/silence", write, `{"duration":"1h","comment":"harbor upgrade"}`)
	if code != 201 || out["silence"] == nil || len(e.AM.Created) != 0 || len(e.AM.Recorded) != 1 {
		t.Fatalf("silence: %d %v", code, out)
	}
	for _, duration := range []string{"", "720h", "forever"} {
		if code, out := c.do("POST", "/api/v1/alerts/"+id+"/silence", write, `{"duration":"`+duration+`","comment":"harbor upgrade"}`); code != 400 || out["code"] != "bad_input" {
			t.Errorf("silence for %q: %d %v", duration, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/silences", write, `{"duration":"resolved","matchers":{"service":"shop"},"comment":"harbor upgrade"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a silence by labels is for a time: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/silences", read, ""); code != 200 {
		t.Errorf("silences: %d", code)
	}
	if code, _ := c.do("DELETE", "/api/v1/silences/recorded-1", write, ""); code != 204 || len(e.AM.Expired) != 1 {
		t.Errorf("expire: %d", code)
	}
	code, out = c.do("GET", "/api/v1/audit?limit=10", read, "")
	if entries, _ := out["entries"].([]any); code != 200 || len(entries) != 3 || out["total"] != float64(3) {
		t.Errorf("audit: %d %v", code, out)
	}
	// the filter and pagination the event table makes possible
	if code, out = c.do("GET", "/api/v1/audit?action=ack", read, ""); code != 200 || out["total"] != float64(1) {
		t.Errorf("audit by action: %d %v", code, out)
	}
	if code, out = c.do("GET", "/api/v1/audit?actor=no-one", read, ""); code != 200 || out["total"] != float64(0) {
		t.Errorf("audit by a wrong actor: %d %v", code, out)
	}
	if code, out = c.do("GET", "/api/v1/audit?limit=2&offset=2", read, ""); code != 200 || out["total"] != float64(3) {
		t.Errorf("audit paged: %d %v", code, out)
	}
	if code, _ = c.do("GET", "/api/v1/audit?offset=-1", read, ""); code != 400 {
		t.Errorf("a negative offset: %d", code)
	}
	if code, _ = c.do("GET", "/api/v1/audit?from=yesterday", read, ""); code != 400 {
		t.Errorf("a bad from: %d", code)
	}
	if code, out = c.do("GET", "/api/v1/audit?target="+id, read, ""); code != 200 || out["total"] != float64(2) { // the ack and the silence; the expired silence names the silence
		t.Errorf("audit by target: %d %v", code, out)
	}
	if len(e.Bot.Texts) < 4 { // the alert itself, then ack, silence and expire echoed
		t.Errorf("echoes: %v", e.Bot.Texts)
	}
}

// TestOpenAPIInStep keeps the description and the routes together.
func TestOpenAPIInStep(t *testing.T) {
	t.Parallel()
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for p, ops := range doc.Paths {
		for m := range ops {
			documented[strings.ToUpper(m)+" /api/v1"+p] = true
		}
	}
	for _, r := range append(append([]string{}, Routes...), PublicRoutes...) {
		if !documented[r] {
			t.Errorf("%s is not in openapi.yaml", r)
		}
		delete(documented, r)
	}
	for r := range documented {
		t.Errorf("%s is documented but not served", r)
	}
}
