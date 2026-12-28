//go:build !windows

package main

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// TestBuiltinProbe starts a new Beacon with no probe anywhere, gives it one HTTP
// monitor, and sees the monitor judged from Beacon's own location: its results pushed through the
// gateway to VictoriaMetrics with the location's labels, and up in the monitor's state.
func TestBuiltinProbe(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer site.Close()
	var vmMu sync.Mutex
	var imported []string // what the gateway passed on, with its labels
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/import/prometheus" {
			var body io.Reader = r.Body
			if r.Header.Get("Content-Encoding") == "gzip" {
				zr, err := gzip.NewReader(r.Body)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				body = zr
			}
			b, _ := io.ReadAll(body)
			vmMu.Lock()
			imported = append(imported, r.URL.RawQuery+"\n"+string(b))
			vmMu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer vm.Close()

	h := newHost(t)
	t.Setenv("BEACON_VM_URL", vm.URL)
	h.start("-gateway-listen", "127.0.0.1:0")
	monitors := "monitors:\n  - {id: web, name: web, type: http, target: '" + site.URL + "/', interval: 30, timeout: 5, severity: warning}\n"
	h.put("files/monitors/monitors.yaml", monitors)
	h.ok("config", "import", filepath.Join(h.dir, "files"))
	secret, _ := h.ok("token", "create", "reader", "-scopes", "status:read")
	// Nobody enrols the location: it is Beacon's own.
	if code, _, errs := h.cli("enroll", "probe", "beacon"); code == 0 || !strings.Contains(errs, "Beacon's own") {
		t.Errorf("enrolling Beacon's own location: %d %s", code, errs)
	}
	// Started again, the probe's first cycle has the monitor at once rather than a minute on.
	h.stop()
	h.start("-gateway-listen", "127.0.0.1:0")

	var state struct {
		Locations []struct {
			Location, Status string
		} `json:"location_results"`
	}
	h.wait("Beacon's own location has a result", func() bool {
		req, _ := http.NewRequest(http.MethodGet, h.url()+"/api/v1/monitors/web", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		_ = json.NewDecoder(resp.Body).Decode(&state)
		return len(state.Locations) == 1 && state.Locations[0].Location == "beacon" && state.Locations[0].Status == "up"
	})
	// The gateway judges a result before it passes it on, so the verdict may be there first.
	h.wait("VictoriaMetrics has probe_success of location beacon", func() bool {
		vmMu.Lock()
		defer vmMu.Unlock()
		return slices.ContainsFunc(imported, func(b string) bool {
			return strings.Contains(b, "extra_label=location%3Dbeacon") && strings.Contains(b, `probe_success{`) && strings.Contains(b, `instance="`+site.URL+`/"`)
		})
	})
}
