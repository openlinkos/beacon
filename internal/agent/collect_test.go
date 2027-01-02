package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/hostevents"
	"github.com/openlinkos/beacon/internal/hostmetrics"
	"github.com/openlinkos/beacon/internal/targets"
)

// machineGateway is the gateway as a machine's collector meets it: a host token has no targets or
// modules (403 auth.scope, as the real one answers), and is told its settings.
type machineGateway struct {
	mu        sync.Mutex
	settings  string // "" answers old: what a gateway before the collection configuration says to a host token
	paths     map[string]int
	pushes    []string
	events    []targets.Event
	eventCode int // 0: 204
	down      bool
}

func (g *machineGateway) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.paths == nil {
			g.paths = map[string]int{}
		}
		g.paths[r.URL.Path]++
		scope := func() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":"the token lacks the scope probe:write","code":"auth.scope"}`+"\n")
		}
		if g.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/api/v1/targets", "/api/v1/modules", "/api/v1/agent/requests":
			scope()
		case "/api/v1/agent":
			if g.settings == "" {
				scope()
				return
			}
			_, _ = io.WriteString(w, g.settings)
		case "/api/v1/import/prometheus":
			zr, err := gzip.NewReader(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(zr)
			g.pushes = append(g.pushes, string(b))
			w.WriteHeader(http.StatusNoContent)
		case targets.EventsPath:
			if g.eventCode != 0 {
				w.WriteHeader(g.eventCode)
				return
			}
			zr, err := gzip.NewReader(r.Body)
			if err != nil || r.Header.Get("Content-Encoding") != "gzip" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			dec := json.NewDecoder(zr)
			for {
				var e targets.Event
				if dec.Decode(&e) != nil {
					break
				}
				g.events = append(g.events, e)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (g *machineGateway) set(f func(*machineGateway)) { g.mu.Lock(); f(g); g.mu.Unlock() }

func (g *machineGateway) asked(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.paths[path]
}

func (g *machineGateway) takePushes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.pushes
	g.pushes = nil
	return out
}

func (g *machineGateway) takeEvents() []targets.Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.events
	g.events = nil
	return out
}

// syncBuffer is a log the agent's goroutines write and the test reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func machineAgent(t *testing.T, gw *machineGateway) (*Agent, *syncBuffer, string) {
	t.Helper()
	srv := gw.server(t)
	proc := t.TempDir()
	for name, body := range map[string]string{
		"loadavg": "0.5 0.4 0.3 1/2 3\n", "stat": "cpu0 1 0 1 1 0 0 0 0 0 0\nctxt 9\nbtime 1793400000\n", "sys/fs/file-nr": "10\t0\t100\n",
		"7/stat": "7 (nginx) S 1 7 7 0 -1 0 0 0 0 0 5 5 0 0 20 0 1 0 100 1000 10 0\n",
	} {
		p := filepath.Join(proc, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := &syncBuffer{}
	logger := slog.New(slog.NewTextHandler(log, nil))
	a := New(Config{Gateway: srv.URL, Token: "lbt_host", StateDir: t.TempDir(), Interval: time.Hour,
		Host:   &hostmetrics.Collector{ProcRoot: proc, SysRoot: t.TempDir()},
		Events: &hostevents.Collector{ProcRoot: proc, JournalDirs: []string{}, AuthLogs: []string{}, Poll: time.Millisecond, Recheck: 10 * time.Millisecond, Log: logger},
		Log:    logger})
	return a, log, proc
}

func run(t *testing.T, a *Agent) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the agent did not stop")
		}
	})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

func fast(t *testing.T) {
	t.Helper()
	every, settle := settingsEvery, eventsSettle
	settingsEvery, eventsSettle = 50*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { settingsEvery, eventsSettle = every, settle })
}

// TestMachineWithAnOlderGateway: a collector with a machine's token at a gateway older than the
// collection configuration (no settings for a host token, no targets) sends the first host metrics
// once a probing cycle, as it always did, asks for no targets or modules and says nothing of it.
func TestMachineWithAnOlderGateway(t *testing.T) {
	fast(t)
	gw := &machineGateway{}
	a, log, _ := machineAgent(t, gw)
	run(t, a)
	eventually(t, "a push", func() bool { return len(gw.pushes0()) > 0 })
	time.Sleep(200 * time.Millisecond) // several fetches of the settings
	pushes := gw.takePushes()
	if len(pushes) != 1 {
		t.Fatalf("%d pushes in a probing cycle of an hour", len(pushes))
	}
	if !strings.Contains(pushes[0], `node_load1{job="node"} 0.5 `) || strings.Contains(pushes[0], "node_filefd") || strings.Contains(pushes[0], "namedprocess") {
		t.Fatalf("the first host metrics, and only they:\n%s", pushes[0])
	}
	if n := gw.asked("/api/v1/targets"); n != 0 {
		t.Errorf("targets asked for %d times", n)
	}
	if n := gw.asked("/api/v1/modules"); n != 0 {
		t.Errorf("modules asked for %d times", n)
	}
	if n := gw.asked("/api/v1/agent/requests"); n != 0 {
		t.Errorf("requests polled %d times", n)
	}
	if n := gw.asked("/api/v1/agent"); n < 2 {
		t.Errorf("settings asked for %d times", n)
	}
	if out := log.String(); strings.Contains(out, "WARN") || strings.Contains(out, "targets") || strings.Contains(out, "modules") || strings.Contains(out, "scope") {
		t.Errorf("the log says something of it:\n%s", out)
	}
}

func (g *machineGateway) pushes0() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.pushes...)
}

const collectEverything = `{"location":"","collection":{"interval_seconds":5,"processes":[{"name":"web","comm":"nginx"},{"name":"db","comm":"postgres"}],
 "security":{"logins":true,"processes":true,"ports":true,"files":[%q]}}}`

// TestCollectionCycle: with a collection configuration the host's metrics have a cycle of their own,
// with the plugins, and a change of the configuration is in force at the next fetch of the settings.
func TestCollectionCycle(t *testing.T) {
	fast(t)
	gw := &machineGateway{settings: `{"location":"","collection":{"interval_seconds":5,"plugins":{"filefd":false},"processes":[{"name":"web","comm":"nginx"},{"name":"db","comm":"postgres"}]}}`}
	a, log, _ := machineAgent(t, gw)
	run(t, a)
	eventually(t, "a push of the collection cycle", func() bool { return len(gw.pushes0()) > 0 })
	body := strings.Join(gw.takePushes(), "")
	for _, want := range []string{
		`node_load1{job="node"} 0.5 `, `node_context_switches_total{job="node"} 9 `,
		`namedprocess_namegroup_num_procs{job="node",groupname="web"} 1 `, `namedprocess_namegroup_num_procs{job="node",groupname="db"} 0 `,
		`beacon_probe_build_info{job="probe-agent",`, `beacon_probe_collection_interval_seconds{job="probe-agent"} 5 `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	if strings.Contains(body, "node_filefd") {
		t.Error("a plugin switched off is collected")
	}
	if n := strings.Count(body, "node_load1{"); n != 1 {
		t.Errorf("the host's metrics were pushed %d times at once: by the probing cycle too?", n)
	}
	if !strings.Contains(log.String(), "collecting as Beacon configures it") {
		t.Errorf("log:\n%s", log.String())
	}
	if _, err := os.Stat(filepath.Join(a.cfg.StateDir, "agent.json")); err != nil {
		t.Error("the settings are kept on disk")
	}

	// the plugin is switched on in Beacon: within the settings' interval it is collected. The interval
	// of 5 s has not passed, so nothing is pushed yet; shorten it by taking the configuration away.
	gw.set(func(g *machineGateway) { g.settings = `{"location":""}` })
	eventually(t, "the configuration is gone", func() bool { return strings.Contains(log.String(), "the collection configuration is gone") })
	if a.collecting.Load() {
		t.Fatal("still collecting")
	}
	gw.set(func(g *machineGateway) { g.settings = `{"location":"","collection":{"interval_seconds":5}}` })
	eventually(t, "a push with the plugin", func() bool { return strings.Contains(strings.Join(gw.pushes0(), ""), "node_filefd_allocated") })
}

// TestCollectionSurvivesARestartWithoutTheGateway: a collector that starts while Beacon is out of reach
// collects as it was last configured.
func TestCollectionSurvivesARestartWithoutTheGateway(t *testing.T) {
	fast(t)
	gw := &machineGateway{down: true}
	a, _, _ := machineAgent(t, gw)
	if err := os.WriteFile(filepath.Join(a.cfg.StateDir, "agent.json"), []byte(`{"location":"","collection":{"interval_seconds":5}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, a)
	eventually(t, "collecting", func() bool { return a.collecting.Load() })
	eventually(t, "a batch queued for the gateway", func() bool { files, _ := a.queued(); return len(files) > 0 })
	gw.set(func(g *machineGateway) {
		g.down = false
		g.settings = `{"location":"","collection":{"interval_seconds":5}}`
	})
}

// TestSecurityEventsAreSent: what the security collection emits reaches the gateway as JSON lines; a
// post that fails waits on disk and goes when the gateway takes posts again; and the collector's own
// metrics say how each kind is collected.
func TestSecurityEventsAreSent(t *testing.T) {
	fast(t)
	watched := filepath.Join(t.TempDir(), "authorized_keys")
	gw := &machineGateway{settings: strings.Replace(collectEverything, "%q", `"`+watched+`"`, 1)}
	a, log, _ := machineAgent(t, gw)
	run(t, a)
	// each kind says how it is collected once its source has started, which is not all at one moment
	eventually(t, "a push that says how every kind is collected", func() bool {
		body := strings.Join(gw.pushes0(), "")
		return strings.Contains(body, `beacon_probe_security_collecting{job="probe-agent",kind="files"`) &&
			strings.Contains(body, `beacon_probe_security_collecting{job="probe-agent",kind="logins",source="none"} 0 `) &&
			strings.Contains(body, `beacon_probe_security_collecting{job="probe-agent",kind="ports",source="none"} 0 `)
	})
	body := strings.Join(gw.takePushes(), "")
	for _, want := range []string{
		`beacon_probe_security_collecting{job="probe-agent",kind="logins",source="none"} 0 `, // no journal, no auth log here
		`beacon_probe_security_collecting{job="probe-agent",kind="ports",source="none"} 0 `,  // no /proc/net in the fixture
		`beacon_probe_events_dropped_total{job="probe-agent"} 0 `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	if !strings.Contains(log.String(), "cannot collect logins") {
		t.Errorf("the log says once what cannot be collected:\n%s", log.String())
	}

	time.Sleep(50 * time.Millisecond) // the first reading of the watched files is done
	if err := os.WriteFile(watched, []byte("ssh-ed25519 AAAA secret-comment\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the file's event", func() bool { g := gw.events0(); return len(g) > 0 })
	got := gw.takeEvents()
	if len(got) != 1 || got[0].Kind != targets.EventFile || got[0].Path != watched || got[0].Change != "created" || len(got[0].SHA256) != 64 || got[0].At.IsZero() {
		t.Fatalf("events %+v", got)
	}

	// the gateway cannot keep events: they wait on disk, and go once it can
	gw.set(func(g *machineGateway) { g.eventCode = http.StatusServiceUnavailable })
	a.emit(targets.Event{Kind: targets.EventLogin, Result: "failed", User: "admin", At: time.Now()})
	eventually(t, "a queued batch", func() bool { files, _ := a.queuedEvents(); return len(files) == 1 })
	gw.set(func(g *machineGateway) { g.eventCode = 0 })
	a.emit(targets.Event{Kind: targets.EventLogin, Result: "accepted", User: "root", At: time.Now()})
	eventually(t, "both events", func() bool { return len(gw.events0()) == 2 })
	if both := gw.events0(); both[0].ID == "" || both[0].ID == both[1].ID || both[0].ID == got[0].ID || !strings.HasPrefix(both[1].ID, a.events.start+"-") {
		t.Fatalf("each event has an ID of its own: %q %q %q", got[0].ID, both[0].ID, both[1].ID)
	}
	if files, _ := a.queuedEvents(); len(files) != 0 {
		t.Fatalf("still queued: %v", files)
	}

	// a gateway older than security events (404): dropped, said once
	gw.set(func(g *machineGateway) { g.events = nil; g.eventCode = http.StatusNotFound })
	a.emit(targets.Event{Kind: targets.EventLogin, Result: "failed", At: time.Now()})
	eventually(t, "the log", func() bool { return strings.Contains(log.String(), "the gateway takes no security events") })
	a.emit(targets.Event{Kind: targets.EventLogin, Result: "failed", At: time.Now()})
	time.Sleep(50 * time.Millisecond)
	if files, _ := a.queuedEvents(); len(files) != 0 || strings.Count(log.String(), "the gateway takes no security events") != 1 {
		t.Fatalf("queued %v, log:\n%s", files, log.String())
	}
}

func (g *machineGateway) events0() []targets.Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]targets.Event(nil), g.events...)
}

// TestEventsBufferIsBounded: events that come faster than they are sent are counted, not kept.
func TestEventsBufferIsBounded(t *testing.T) {
	a := New(Config{Gateway: "http://127.0.0.1:1", StateDir: t.TempDir()})
	for range eventsBuffer + 7 {
		a.emit(targets.Event{Kind: targets.EventProcess})
	}
	if got := a.events.dropped.Load(); got != 7 {
		t.Fatalf("dropped %d", got)
	}
	batches := a.takeEvents()
	if len(batches) != eventsBuffer/(targets.MaxEvents/2) {
		t.Fatalf("%d batches", len(batches))
	}
	zr, err := gzip.NewReader(bytes.NewReader(batches[0]))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if n := strings.Count(string(b), "\n"); n != targets.MaxEvents/2 || len(b) > targets.MaxEventsBytes {
		t.Fatalf("%d lines, %d bytes", n, len(b))
	}
}
