//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestOneAddress starts Beacon without the gateway's port and without a metrics store, and does at its one
// address what probes, jobs, senders of changes and a rule engine do: the push monitor is up, the location
// gets its targets, and what is the REST API's stays the REST API's.
func TestOneAddress(t *testing.T) {
	const public = "http://localhost:17001"
	h := newHost(t)
	t.Setenv("BEACON_PUBLIC_URL", public)
	h.start()
	call := func(method, path, token, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, h.url()+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	h.put("files/catalog/locations.yaml", "locations:\n  - {id: paris-1, name: France - Paris, region: overseas}\n")
	h.put("files/monitors/monitors.yaml", "monitors:\n  - {id: backup, name: Backup, type: push, interval: 3600}\n")
	h.ok("config", "import", filepath.Join(h.dir, "files"))
	reader, _ := h.ok("token", "create", "reader", "-scopes", "status:read")
	editor, _ := h.ok("token", "create", "editor", "-scopes", "config:write")

	// a probe: its token, the command that starts it, and its first request
	probe, said := h.ok("enroll", "probe", "paris-1")
	if !strings.Contains(said, "docker run -d --name beacon-probe") || !strings.Contains(said, "BEACON_PROBE_GATEWAY="+public+" ") ||
		!strings.Contains(said, "BEACON_PROBE_TOKEN=TOKEN ") || !strings.Contains(said, "another machine cannot reach") || strings.Contains(said, probe) {
		t.Errorf("enroll probe says, and its output does not go to a terminal: %s", said)
	}
	if code, body := call("GET", "/api/v1/targets", probe, ""); code != 200 {
		t.Errorf("targets: %d %s", code, body)
	}
	if code, body := call("GET", "/api/v1/targets", "", ""); code != 401 || !strings.Contains(body, "auth.required") {
		t.Errorf("targets without a token: %d %s", code, body)
	}
	if code, body := call("GET", "/api/v1/targets", reader, ""); code != 403 {
		t.Errorf("targets with a token of another scope: %d %s", code, body)
	}

	// a job that pushes, at the address the API gives
	code, body := call("POST", "/api/v1/monitors/backup/push-token", editor, "")
	var push struct {
		URL string `json:"push_url"`
	}
	if err := json.Unmarshal([]byte(body), &push); err != nil || code != 200 || !strings.HasPrefix(push.URL, public+"/api/v1/push/lbt_") {
		t.Fatalf("push token: %d %s", code, body)
	}
	if code, body := call("GET", strings.TrimPrefix(push.URL, public)+"?status=up&msg=done", "", ""); code != 200 {
		t.Fatalf("push: %d %s", code, body)
	}
	if code, body := call("GET", "/api/v1/monitors/backup", reader, ""); code != 200 || !strings.Contains(body, `"status": "up"`) {
		t.Errorf("the push monitor, with no metrics store: %d %s", code, body)
	}

	// a sender of changes, beside the REST API's list of them
	changes, _ := h.ok("token", "create", "deploys", "-scopes", "changes:write")
	if code, body := call("POST", "/api/v1/changes", changes, `{"source":"ci","kind":"deploy","service":"web","summary":"Release 12"}`); code >= 300 {
		t.Errorf("a change: %d %s", code, body)
	}
	if code, body := call("GET", "/api/v1/changes", reader, ""); code != 200 || !strings.Contains(body, "Release 12") {
		t.Errorf("the changes: %d %s", code, body)
	}

	// the metrics store's own API is the gateway port's alone, and /api/v1/alerts is Beacon's
	metrics, _ := h.ok("token", "create", "graphs", "-scopes", "metrics:read")
	if code, _ := call("GET", "/api/v1/query?query=up", metrics, ""); code != 404 {
		t.Errorf("a query at Beacon's address: %d", code)
	}
	if code, body := call("GET", "/api/v1/alerts", reader, ""); code != 200 || strings.Contains(body, `"status":"success"`) {
		t.Errorf("the alerts: %d %s", code, body)
	}

	// a rule engine: from its first Watchdog on, Beacon waits for the next
	expected := func() bool {
		_, body := call("GET", "/api/v1/settings/storage", editor, "")
		var section struct {
			Settings struct {
				RuleEngine struct {
					Expected bool `json:"expected"`
				} `json:"rule_engine"`
			} `json:"settings"`
		}
		if err := json.Unmarshal([]byte(body), &section); err != nil {
			t.Fatal(err, body)
		}
		return section.Settings.RuleEngine.Expected
	}
	if expected() {
		t.Error("a new install expects a rule engine")
	}
	rules, _ := h.ok("config", "rules-token")
	if code, body := call("POST", "/api/v2/alerts", rules, `[{"labels":{"alertname":"Watchdog","severity":"none"}}]`); code != 200 {
		t.Errorf("a Watchdog: %d %s", code, body)
	}
	if !expected() {
		t.Error("the Watchdog did not say that a rule engine is in use")
	}
}

// The image's health check asks whichever of its two programs the container runs.
func TestHealthcheckOfTheProbe(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked = append(asked, r.URL.Path) }))
	defer srv.Close()
	var errb bytes.Buffer
	if code := healthcheck([]string{"-url", srv.URL + "/x"}, &errb); code != 0 || len(asked) != 1 {
		t.Fatalf("an address of its own: %d %s", code, errb.String())
	}
	t.Setenv("BEACON_PROBE_GATEWAY", "https://beacon.example.com")
	if code := healthcheck(nil, &errb); code != 0 && !strings.Contains(errb.String(), "127.0.0.1:17009/healthz") {
		t.Fatalf("in a probe's container: %d %s", code, errb.String())
	}
}
