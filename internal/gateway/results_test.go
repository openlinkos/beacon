package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/targets"
)

type observed struct {
	mu      sync.Mutex
	results []monitor.Result
}

func (o *observed) take(rs []monitor.Result) {
	o.mu.Lock()
	o.results = append(o.results, rs...)
	o.mu.Unlock()
}

func withResults(t *testing.T) (*env, *observed) {
	t.Helper()
	e := newEnv(t, false)
	o := &observed{}
	e.deps.Results = o.take
	e.h = Handler(e.deps)
	return e, o
}

// A probe's push becomes its monitors' results, at the probe's location whatever the samples say, even
// when VictoriaMetrics does not take it.
func TestImportHandsResultsToTheMonitors(t *testing.T) {
	e, o := withResults(t)
	body := `probe_success{monitor="web",service="web",module="monitor-web",instance="https://example.com/",location="evil"} 0 1793500000000
probe_duration_seconds{monitor="web",instance="https://example.com/"} 0.25 1793500000000
probe_failure_info{monitor="web",instance="https://example.com/",reason="http_status"} 1 1793500000000
probe_http_status_code{monitor="web",instance="https://example.com/"} 503 1793500000000
probe_ssl_earliest_cert_expiry{monitor="web",instance="https://example.com/"} 1800000000 1793500000000
probe_success{service="legacy",instance="https://x.example/"} 1 1793500000000
probe_duration_seconds{monitor="half",instance="https://y.example/"} 0.1 1793500000000
probe_success{monitor="mc",instance="mc.example.com"} 1 1793500000000
probe_game_players{monitor="mc",instance="mc.example.com"} 3 1793500000000
probe_game_max_players{monitor="mc",instance="mc.example.com"} 20 1793500000000
probe_success{monitor="nas",instance="nas"} 1 1793500000000
probe_tailscale_direct{monitor="nas",instance="nas"} 0 1793500000000
probe_success{monitor="nas2",instance="nas2"} 1 1793500000000
probe_tailscale_direct{monitor="nas2",instance="nas2"} 1 1793500000000
`
	vmURL := e.deps.VM
	e.deps.VM = nil // VictoriaMetrics is not there: the results still count
	e.h = Handler(e.deps)
	e.do("POST", "/api/v1/import/prometheus", e.probe, body)
	if len(o.results) != 4 {
		t.Fatalf("results: %+v", o.results)
	}
	// a tailscale ping's path comes with its result
	if r, d := o.results[2], o.results[3]; r.Monitor != "nas" || r.Path != monitor.PathRelayed || d.Path != monitor.PathDirect || o.results[0].Path != "" {
		t.Fatalf("tailscale results: %+v %+v", r, d)
	}
	r := o.results[0]
	if r.Monitor != "web" || r.Location != "edge-a-us1" || r.OK || r.Reason != "http_status" || r.HTTPStatus != 503 ||
		r.Latency != 250*time.Millisecond || r.CertExpiry.Unix() != 1800000000 || r.At.UnixMilli() != 1793500000000 || r.Players != nil {
		t.Fatalf("result: %+v", r)
	}
	// a game server's players come with its result
	if g := o.results[1]; g.Monitor != "mc" || !g.OK || g.Players == nil || g.Players.Online != 3 || g.Players.Max != 20 {
		t.Fatalf("game result: %+v", g)
	}
	// a heartbeat's sample is a push of its monitor
	o.results = nil
	e.deps.VM = vmURL
	e.h = Handler(e.deps)
	code(t, e.do("POST", "/api/v1/import/prometheus", e.beat, `beacon_heartbeat_last_success_timestamp_seconds{heartbeat="other"} 1793499000`+"\n"), http.StatusNoContent, "")
	if len(o.results) != 1 || o.results[0].Monitor != "nas" || !o.results[0].OK || o.results[0].At.Unix() != 1793499000 || o.results[0].Location != "" {
		t.Fatalf("heartbeat: %+v", o.results)
	}
}

// What a failed check saw comes with its result to the monitors, and goes no further: a server said it.
func TestWhatACheckSawIsNotStored(t *testing.T) {
	e, o := withResults(t)
	body := `probe_success{monitor="dns",instance="example.com"} 0 1793500000000
probe_failure_info{monitor="dns",instance="example.com",reason="dns_answer"} 1 1793500000000
beacon_probe_seen{monitor="dns",instance="example.com",seen="say \"hi\", 198.51.100.7"} 1 1793500000000
probe_duration_seconds{monitor="dns",instance="example.com"} 0.1 1793500000000
`
	code(t, e.do("POST", "/api/v1/import/prometheus", e.probe, body), http.StatusNoContent, "")
	if len(o.results) != 1 || o.results[0].Reason != "dns_answer" || o.results[0].Seen != `say "hi", 198.51.100.7` {
		t.Fatalf("results: %+v", o.results)
	}
	if _, stored := e.vm.last(); strings.Contains(stored, "seen") || strings.Count(stored, "\n") != 3 || !strings.Contains(stored, "probe_duration_seconds") {
		t.Errorf("VictoriaMetrics got:\n%s", stored)
	}
	rec := e.do("GET", "/api/v1/agent", e.probe, "")
	if !strings.Contains(rec.Body.String(), `"seen":true`) {
		t.Errorf("a probe is not asked for it: %s", rec.Body)
	}
}

func TestPushRoute(t *testing.T) {
	e, o := withResults(t)
	rec := e.do("GET", "/api/v1/push/"+e.beat+"?status=up&msg=done&ping=12.5", "", "")
	code(t, rec, http.StatusOK, "")
	var out map[string]bool
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || !out["ok"] {
		t.Fatalf("answer: %s", rec.Body)
	}
	if len(o.results) != 1 || o.results[0].Monitor != "nas" || !o.results[0].OK || o.results[0].Message != "done" || o.results[0].Latency != 12500*time.Microsecond {
		t.Fatalf("push: %+v", o.results)
	}
	code(t, e.do("POST", "/api/v1/push?status=down&msg=disk+full", e.beat, ""), http.StatusOK, "")
	if len(o.results) != 2 || o.results[1].OK || o.results[1].Message != "disk full" {
		t.Fatalf("down: %+v", o.results)
	}
	code(t, e.do("GET", "/api/v1/push/"+e.probe, "", ""), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/push/nonsense", "", ""), http.StatusUnauthorized, "auth.invalid")
	code(t, e.do("GET", "/api/v1/push/"+e.beat+"?status=sideways", "", ""), http.StatusBadRequest, "bad_input")
}

// A probe gets the modules and targets of the protocol it asks with (?protocol=5) and the older ones; an
// older probe only those it reads.
func TestProtocolFiltersTargets(t *testing.T) {
	e := newEnv(t, false)
	set, err := targets.Build(map[string][]targets.Group{"all-monitors": {
		{Targets: []string{"https://a.example/"}, Labels: map[string]string{"module": "monitor-a", "service": "a"}},
		{Targets: []string{"b.example"}, Labels: map[string]string{"module": "monitor-b", "service": "b"}},
		{Targets: []string{"db.example:5432"}, Labels: map[string]string{"module": "monitor-c", "service": "c"}},
		{Targets: []string{"web-container"}, Labels: map[string]string{"module": "monitor-d", "service": "d"}},
		{Targets: []string{"https://partner.example/"}, Labels: map[string]string{"module": "monitor-e", "service": "e"}},
	}}, []string{"edge-a-us1"})
	if err != nil {
		t.Fatal(err)
	}
	e.deps.Targets = func() *targets.Set { return set }
	e.deps.ModuleProtocol = func(name string) int {
		return map[string]int{"monitor-a": 1, "monitor-b": 2, "monitor-c": 3, "monitor-d": 4, "monitor-e": 5}[name]
	}
	e.deps.Modules = func(p int) []byte { return []byte("modules: {} # protocol " + string(rune('0'+p)) + "\n") }
	e.h = Handler(e.deps)
	old := e.do("GET", "/api/v1/targets", e.probe, "")
	if !strings.Contains(old.Body.String(), "a.example") || strings.Contains(old.Body.String(), "b.example") {
		t.Fatalf("an older probe: %s", old.Body)
	}
	two := e.do("GET", "/api/v1/targets?protocol=2", e.probe, "")
	if !strings.Contains(two.Body.String(), "b.example") || strings.Contains(two.Body.String(), "db.example") {
		t.Fatalf("a probe of protocol 2 skips the service monitors: %s", two.Body)
	}
	three := e.do("GET", "/api/v1/targets?protocol=3", e.probe, "")
	if !strings.Contains(three.Body.String(), "db.example") || strings.Contains(three.Body.String(), "web-container") {
		t.Fatalf("a probe of protocol 3 skips the gRPC and Docker monitors: %s", three.Body)
	}
	if four := e.do("GET", "/api/v1/targets?protocol=4", e.probe, ""); !strings.Contains(four.Body.String(), "web-container") ||
		strings.Contains(four.Body.String(), "partner.example") {
		t.Fatalf("a probe of protocol 4 skips the monitors with a proxy, a client certificate or OAuth 2: %s", four.Body)
	}
	if now := e.do("GET", "/api/v1/targets?protocol=5", e.probe, ""); !strings.Contains(now.Body.String(), "partner.example") {
		t.Fatalf("a probe of protocol 5: %s", now.Body)
	}
	if m := e.do("GET", "/api/v1/modules?protocol=2", e.probe, ""); !strings.Contains(m.Body.String(), "protocol 2") {
		t.Fatalf("modules: %s", m.Body)
	}
}

// Results are judged before the push goes on to VictoriaMetrics: one that takes the request and never
// answers holds up neither them nor the news that the location is at work.
func TestResultsDoNotWaitForVictoriaMetrics(t *testing.T) {
	e, o := withResults(t)
	asked, release := make(chan struct{}), make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(asked)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hanging.Close()
	e.deps.VM, _ = url.Parse(hanging.URL)
	now := time.UnixMilli(1793500060000)
	e.deps.Now = func() time.Time { return now }
	heard := map[string]time.Time{}
	e.deps.Heard = func(location string, at time.Time) { heard[location] = at }
	e.h = Handler(e.deps)
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- e.do("POST", "/api/v1/import/prometheus", e.probe, `probe_success{monitor="web",instance="https://example.com/"} 0 1793500000000`+"\n"+
			`beacon_probe_targets 1 1793500000000`+"\n")
	}()
	<-asked
	o.mu.Lock()
	n := len(o.results)
	o.mu.Unlock()
	if n != 1 || !heard["edge-a-us1"].Equal(time.UnixMilli(1793500000000)) {
		t.Fatalf("while VictoriaMetrics hangs: %d results, heard %v", n, heard)
	}
	close(release)
	code(t, <-done, http.StatusNoContent, "")

	// a location's word is dated by what it measured, never later than now; a host's or a heartbeat's is none
	heard = map[string]time.Time{}
	e.deps.VM = nil
	e.h = Handler(e.deps)
	e.do("POST", "/api/v1/import/prometheus", e.probe, "beacon_probe_targets 0 1793900000000\n")
	e.do("POST", "/api/v1/import/prometheus", e.probe2, "node_load1 1 1793500000000\n")
	e.do("POST", "/api/v1/import/prometheus", e.host, "probe_success 1 1793500000000\n")
	if len(heard) != 1 || !heard["edge-a-us1"].Equal(now) {
		t.Fatalf("heard %v", heard)
	}
}
