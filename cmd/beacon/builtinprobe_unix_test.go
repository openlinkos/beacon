//go:build !windows

package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestBuiltinProbe starts a new Beacon with no probe anywhere, gives it one HTTP
// monitor, and sees the monitor judged from Beacon's own location: its results pushed through the
// gateway to VictoriaMetrics with the location's labels, and up in the monitor's state.
func TestBuiltinProbe(t *testing.T) {
	hold := make(chan os.Signal, 16)
	signal.Notify(hold, syscall.SIGTERM)
	defer signal.Stop(hold)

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

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := ln.Addr().String()
	_ = ln.Close()

	d, err := os.MkdirTemp("", "beacon") // short: the admin socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	data := filepath.Join(d, "data")
	t.Setenv("BEACON_DATA_DIR", data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_VM_URL", vm.URL)
	var logs syncBuffer
	start := func() chan int {
		done := make(chan int, 1)
		go func() {
			done <- run([]string{"serve", "-data-dir", data, "-listen", listen, "-gateway-listen", "127.0.0.1:0", "-ssh-listen", "off"}, &logs, &logs)
		}()
		return done
	}
	stop := func(done chan int) {
		t.Helper()
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("serve ended with %d:\n%s", code, logs.String())
			}
		case <-time.After(15 * time.Second):
			t.Fatal("serve did not stop on SIGTERM")
		}
	}
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	ready := func() {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if code, _, _ := cli("config", "history"); code == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("the service did not answer on its socket:\n%s", logs.String())
			}
		}
	}

	done := start()
	ready()
	files := filepath.Join(d, "files")
	if err := os.MkdirAll(filepath.Join(files, "monitors"), 0o700); err != nil {
		t.Fatal(err)
	}
	monitors := "monitors:\n  - {id: web, name: web, type: http, target: '" + site.URL + "/', interval: 30, timeout: 5, severity: warning}\n"
	if err := os.WriteFile(filepath.Join(files, "monitors", "monitors.yaml"), []byte(monitors), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := cli("config", "import", files); code != 0 {
		t.Fatalf("import: %d %s %s", code, out, errs)
	}
	code, secret, errs := cli("token", "create", "reader", "-scopes", "status:read")
	if code != 0 {
		t.Fatalf("token: %d %s", code, errs)
	}
	// Nobody enrols the location: it is Beacon's own.
	if code, _, errs := cli("enroll", "probe", "beacon"); code == 0 || !strings.Contains(errs, "Beacon's own") {
		t.Errorf("enrolling Beacon's own location: %d %s", code, errs)
	}
	// Started again, the probe's first cycle has the monitor at once rather than a minute on.
	stop(done)
	done = start()
	defer stop(done)
	ready()

	var state struct {
		Locations []struct {
			Location, Status string
		} `json:"location_results"`
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		req, _ := http.NewRequest(http.MethodGet, "http://"+listen+"/api/v1/monitors/web", nil)
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(secret))
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = json.NewDecoder(resp.Body).Decode(&state)
			_ = resp.Body.Close()
		}
		if len(state.Locations) == 1 && state.Locations[0].Location == "beacon" && state.Locations[0].Status == "up" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no result from Beacon's own location: %+v\n%s", state, logs.String())
		}
	}
	vmMu.Lock()
	defer vmMu.Unlock()
	for _, b := range imported {
		if strings.Contains(b, "extra_label=location%3Dbeacon") && strings.Contains(b, `probe_success{`) && strings.Contains(b, `instance="`+site.URL+`/"`) {
			return
		}
	}
	t.Errorf("VictoriaMetrics got no probe_success of location beacon: %q", imported)
}
