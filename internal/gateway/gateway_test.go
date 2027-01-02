package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/testutil/ports"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func (s *seen) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, r)
		s.body = append(s.body, string(b))
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *seen) last() (*http.Request, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reqs) == 0 {
		return nil, ""
	}
	return s.reqs[len(s.reqs)-1], s.body[len(s.body)-1]
}

type env struct {
	h       http.Handler
	st      *store.Store
	vm      *seen
	posted  []router.Postable
	refuse  error    // what the router answers
	senders []string // who posted each request of alerts: an alerts:send token's name, "" for the rule engine
	m       *metrics.Metrics
	board   *probenow.Board
	probe   string // edge-a-us1
	probe2  string // edge-a-de1
	expired string // edge-a-cn1, whose machine expired
	host    string
	beat    string
	reader  string
	flux    string
	human   string
	auth    *api.Auth // the Auth the gateway was given, which the API shares
	deps    Deps      // what the gateway was built with
}

// Handler builds the gateway's router.
func Handler(d Deps) http.Handler {
	_, h := New(d)
	return h
}

func newEnv(t *testing.T, withAM bool) *env {
	t.Helper()
	c, err := catalog.Parse(map[string][]byte{"c.yaml": []byte(`
locations:
  - {id: edge-a-us1, name: United States - Los Angeles CN2 GIA, region: overseas, network: CN2 GIA, probe: {timeout: 45s, retries: 1}}
  - {id: edge-a-cn1, name: Mainland China - Zhejiang Telecom, region: mainland, network: Telecom}
  - {id: edge-a-de1, name: Germany - Frankfurt, region: overseas}
resources:
  - {name: edge-a-us1, kind: vps, expires: 2027-04-02}
  - {name: edge-a-cn1, kind: vps, expires: 2026-11-02}
heartbeats:
  - {name: edge-backup, max_age: 1h, severity: warning, machine: edge-a-us1}
  - {name: worker-backup, max_age: 1h, severity: warning, machine: worker-us}
  - {name: nas, max_age: 1h, severity: warning}
`)})
	if err != nil {
		t.Fatal(err)
	}
	set, err := targets.Parse(map[string][]byte{
		"all-web.yaml":         []byte("- targets: [https://linkos.org/]\n  labels: {module: http_head, service: linkos.org}\n"),
		"mainland-only.yaml":   []byte("- targets: [https://cn.example/]\n  labels: {module: http_head, service: cn}\n"),
		"edge-a-us1-node.yaml": []byte("- targets: ['203.0.113.1:443']\n  labels: {module: tcp_443, service: node}\n"),
		"overseas-nodes.yaml":  []byte("- targets: ['203.0.113.2:443']\n  labels: {module: tcp_443, service: node2}\n"),
	}, []string{"edge-a-us1", "edge-a-cn1", "edge-a-de1"})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := quick.Store(t)
	e := &env{st: st, vm: &seen{}, m: metrics.New("test")}
	vmURL, _ := url.Parse(e.vm.server(t).URL + "/prefix")
	var alerts func(string, []router.Postable) error
	if withAM {
		alerts = func(sender string, ps []router.Postable) error {
			e.senders = append(e.senders, sender)
			e.posted = append(e.posted, ps...)
			return e.refuse
		}
	}
	mk := func(name, subject string, scopes ...string) string {
		s, _, err := st.CreateSubjectToken(name, subject, scopes, time.Hour, "test")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	e.probe = mk("probe-edge-a-us1", "edge-a-us1", "probe:write")
	e.probe2 = mk("probe-edge-a-de1", "edge-a-de1", "probe:write")
	e.expired = mk("probe-edge-a-cn1", "edge-a-cn1", "probe:write")
	e.host = mk("host-worker-us", "worker-us", "host:write")
	e.beat = mk("heartbeat-nas", "nas", "heartbeat:write")
	e.reader = mk("mcp-vm", "", "metrics:read")
	e.flux = mk("flux", "", "alerts:send")
	e.human = mk("claude-code", "", "status:read", "alerts:write")
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC) // edge-a-cn1 expired on 11-02
	e.board = probenow.New(probenow.Deps{Catalog: func() *catalog.Catalog { return c }, Targets: func() *targets.Set { return set },
		Metrics: e.m, Now: func() time.Time { return now }})
	e.auth = &api.Auth{Store: st, Now: func() time.Time { return now }}
	e.deps = Deps{Auth: e.auth, Catalog: func() *catalog.Catalog { return c },
		Targets: func() *targets.Set { return set }, Modules: func(int) []byte { return []byte("modules: {}\n") }, VM: vmURL, Alerts: alerts, RulesToken: "rules-0123456789abcdef0123456789",
		Metrics: e.m, Now: func() time.Time { return now }, Requests: e.board}
	e.h = Handler(e.deps)
	return e
}

func (e *env) do(method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Cookie", "a=b")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func code(t *testing.T, rec *httptest.ResponseRecorder, want int, errCode string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
	}
	if errCode != "" && !strings.Contains(rec.Body.String(), `"code":"`+errCode+`"`) {
		t.Fatalf("body %s lacks code %s", rec.Body, errCode)
	}
}

func TestProbeWriteIsLabelledByTheGateway(t *testing.T) {
	e := newEnv(t, false)
	// the probe tries to pass its own extra_label: the gateway drops the client's query entirely, and
	// leaves out the labels it sets itself
	body := writeRequest([]string{"__name__", "probe_success", "location", "evil"})
	rec := e.do("POST", "/api/v1/write?extra_label=location=evil", e.probe, body)
	code(t, rec, http.StatusNoContent, "")
	r, fwd := e.vm.last()
	if got := writtenSeries(t, fwd); r.URL.Path != "/prefix/api/v1/write" || !slices.Equal(got, []string{"__name__=probe_success"}) {
		t.Fatalf("forwarded %s %q", r.URL.Path, got)
	}
	got := r.URL.Query()["extra_label"]
	want := []string{"location=edge-a-us1", "region=overseas", "network=CN2 GIA", "host=edge-a-us1", "job=probe"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("extra_label = %v", got)
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Fatal("the token and cookies must not reach VictoriaMetrics")
	}
	if !strings.Contains(scrape(e), `beacon_gateway_last_write_timestamp_seconds{subject="edge-a-us1"}`) ||
		!strings.Contains(scrape(e), `beacon_gateway_requests_total{route="write",code="204"} 1`) {
		t.Fatalf("metrics:\n%s", scrape(e))
	}
}

// TestWriteWithoutVictoriaMetrics: when VictoriaMetrics does not answer, the machine is told where to look
// and Beacon's log says what failed, once a minute at most, whatever the machines keep sending.
func TestWriteWithoutVictoriaMetrics(t *testing.T) {
	e := newEnv(t, false)
	down, _ := url.Parse("http://" + ports.Refusing(t))
	var logged bytes.Buffer
	e.deps.VM, e.deps.Log = down, slog.New(slog.NewTextHandler(&logged, nil))
	e.h = Handler(e.deps)
	for range 3 {
		rec := e.do("POST", "/api/v1/write", e.probe, writeRequest([]string{"__name__", "probe_success"}))
		code(t, rec, http.StatusBadGateway, "upstream")
		if !strings.Contains(rec.Body.String(), "VictoriaMetrics did not answer") || !strings.Contains(rec.Body.String(), "victoriametrics.url") {
			t.Fatalf("the machine is not told where to look: %s", rec.Body)
		}
	}
	if n := strings.Count(logged.String(), "VictoriaMetrics did not answer the gateway"); n != 1 || !strings.Contains(logged.String(), down.Host) {
		t.Fatalf("logged %d times: %s", n, logged.String())
	}
}

func scrape(e *env) string {
	rec := httptest.NewRecorder()
	e.m.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	return rec.Body.String()
}

func TestExpiredMachineCannotWrite(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.do("POST", "/api/v1/write", e.expired, "x"), http.StatusForbidden, "location.inactive")
	code(t, e.do("GET", "/api/v1/targets", e.expired, ""), http.StatusForbidden, "location.inactive")
	if r, _ := e.vm.last(); r != nil {
		t.Fatal("nothing may reach VictoriaMetrics")
	}
}

func TestHostWrite(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.do("POST", "/api/v1/write", e.host, writeRequest([]string{"__name__", "up"})), http.StatusNoContent, "")
	r, _ := e.vm.last()
	if got := r.URL.Query()["extra_label"]; strings.Join(got, "|") != "host=worker-us|job=host" {
		t.Fatalf("extra_label = %v", got)
	}
	code(t, e.do("GET", "/api/v1/targets", e.host, ""), http.StatusForbidden, "auth.scope")
}

func TestAgentSettings(t *testing.T) {
	e := newEnv(t, false)
	rec := e.do("GET", "/api/v1/agent", e.probe, "")
	code(t, rec, http.StatusOK, "")
	var s targets.Settings
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || s.Location != "edge-a-us1" || s.ProbeTimeoutSeconds != 45 || s.ProbeRetries != 1 {
		t.Fatalf("settings %+v %v", s, err)
	}
	code(t, e.do("GET", "/api/v1/agent", e.expired, ""), http.StatusForbidden, "location.inactive")
	if strings.Contains(rec.Body.String(), "collection") {
		t.Fatalf("no collection configuration without Deps.Collection: %s", rec.Body)
	}
	// a machine's token has no targets or modules, and is told its settings: nothing yet
	rec = e.do("GET", "/api/v1/agent", e.host, "")
	code(t, rec, http.StatusOK, "")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"location":""}` {
		t.Fatalf("a machine's settings %s", got)
	}
	code(t, e.do("GET", "/api/v1/targets", e.host, ""), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/modules", e.host, ""), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/agent/requests", e.host, ""), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/agent", e.beat, ""), http.StatusForbidden, "auth.scope")
}

func TestTargetsForTheLocation(t *testing.T) {
	e := newEnv(t, false)
	rec := e.do("GET", "/api/v1/targets", e.probe, "")
	code(t, rec, http.StatusOK, "")
	var groups []targets.Group
	if err := json.Unmarshal(rec.Body.Bytes(), &groups); err != nil {
		t.Fatal(err)
	}
	var svc []string
	for _, g := range groups {
		svc = append(svc, g.Labels["service"])
	}
	// all-web, edge-a-us1-node and overseas-nodes; not mainland-only
	if strings.Join(svc, ",") != "linkos.org,node,node2" {
		t.Fatalf("services %v", svc)
	}
}

func TestHeartbeatReadAndAlerts(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.do("POST", "/api/v1/import/prometheus", e.beat, "beacon_heartbeat_last_success_timestamp_seconds{name=\"x\"} 1"), http.StatusNoContent, "")
	r, _ := e.vm.last()
	if r.URL.Path != "/prefix/api/v1/import/prometheus" || strings.Join(r.URL.Query()["extra_label"], ",") != "job=heartbeat,heartbeat=nas,source=heartbeat,sender=nas" {
		t.Fatalf("heartbeat forwarded as %s?%s", r.URL.Path, r.URL.RawQuery)
	}
	code(t, e.do("GET", "/api/v1/query?query=up", e.reader, ""), http.StatusNoContent, "")
	if r, _ := e.vm.last(); r.URL.Path != "/prefix/api/v1/query" || r.URL.Query().Get("query") != "up" {
		t.Fatalf("query forwarded as %s?%s", r.URL.Path, r.URL.RawQuery)
	}
	code(t, e.do("GET", "/api/v1/label/job/values", e.reader, ""), http.StatusNoContent, "")
	// a reader cannot write, a writer cannot read
	code(t, e.do("POST", "/api/v1/write", e.reader, "x"), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/query?query=up", e.probe, ""), http.StatusForbidden, "auth.scope")
	// nothing takes alerts here
	code(t, e.do("POST", "/api/v2/alerts", e.flux, "[]"), http.StatusServiceUnavailable, "upstream")
}

func TestAlertsToTheRouter(t *testing.T) {
	e := newEnv(t, true)
	body := `[{"labels":{"alertname":"ServiceDown","service":"git"},"startsAt":"2026-11-03T00:00:00Z"}]`
	code(t, e.do("POST", "/api/v2/alerts", e.flux, body), http.StatusOK, "")
	code(t, e.do("POST", "/api/v2/alerts", "rules-0123456789abcdef0123456789", body), http.StatusOK, "")
	if len(e.posted) != 2 || e.posted[0].Labels["service"] != "git" {
		t.Fatalf("posted %+v", e.posted)
	}
	// the rule engine's posts are counted too: a deployment checks there that its alerts arrive
	if !strings.Contains(scrape(e), `beacon_gateway_requests_total{route="alerts",code="200"} 2`) {
		t.Errorf("alert posts not counted:\n%s", scrape(e))
	}
	code(t, e.do("POST", "/api/v2/alerts", "rules-wrong", body), http.StatusUnauthorized, "auth.invalid")
	code(t, e.do("POST", "/api/v2/alerts", e.probe, body), http.StatusForbidden, "auth.scope")
	code(t, e.do("POST", "/api/v2/alerts", e.flux, "{not json"), http.StatusBadRequest, "bad_input")
}

// TestLockoutNamesTheWait checks the gateway says how long a locked address waits, with Retry-After,
// and that a request which sent no token is still 401.
func TestLockoutNamesTheWait(t *testing.T) {
	e := newEnv(t, false)
	one := e.do("POST", "/api/v1/write", "lbt_nope", "x")
	code(t, one, http.StatusUnauthorized, "auth.invalid")
	if one.Header().Get("Retry-After") != "" {
		t.Errorf("one bad token carries Retry-After %q", one.Header().Get("Retry-After"))
	}
	for range 19 {
		e.do("POST", "/api/v1/write", "lbt_nope", "x")
	}
	rec := e.do("POST", "/api/v1/write", e.probe, "x")
	code(t, rec, http.StatusTooManyRequests, "auth.too_many_failures")
	if rec.Header().Get("Retry-After") != "600" || !strings.Contains(rec.Body.String(), "too many failed attempts from this address; try again in 10 minutes") {
		t.Fatalf("lockout: Retry-After=%q %s", rec.Header().Get("Retry-After"), rec.Body)
	}
	bare := e.do("POST", "/api/v1/write", "", "x")
	code(t, bare, http.StatusUnauthorized, "auth.required")
	if bare.Header().Get("Retry-After") != "" {
		t.Errorf("no token during a lockout: Retry-After %q %s", bare.Header().Get("Retry-After"), bare.Body)
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.do("POST", "/api/v1/write", "", "x"), http.StatusUnauthorized, "auth.required")
	if rec := e.do("POST", "/api/v1/write", "lbt_nope", "x"); !strings.Contains(rec.Body.String(), `"docs":"https://beacon.openlinkos.com/reference/api"`) {
		t.Errorf("a 401 does not point at the reference: %s", rec.Body)
	}
	code(t, e.do("POST", "/api/v1/write", "lbt_nope", "x"), http.StatusUnauthorized, "auth.invalid")
	if rec := e.do("POST", "/api/v1/write", e.human, "x"); strings.Contains(rec.Body.String(), `"docs"`) {
		t.Errorf("a 403 carries docs: %s", rec.Body)
	}
	code(t, e.do("POST", "/api/v1/write", e.human, "x"), http.StatusForbidden, "auth.scope")
	code(t, e.do("GET", "/api/v1/nothing", e.probe, ""), http.StatusNotFound, "not_found")
	code(t, e.do("DELETE", "/api/v1/admin/tsdb/delete_series", e.reader, ""), http.StatusNotFound, "not_found")
}

func TestProbeImportAndModules(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.do("POST", "/api/v1/import/prometheus?extra_label=location=evil", e.probe, "probe_success 1 1793436000000"), http.StatusNoContent, "")
	r, body := e.vm.last()
	if r.URL.Path != "/prefix/api/v1/import/prometheus" || body != "probe_success 1 1793436000000" ||
		strings.Join(r.URL.Query()["extra_label"], "|") != "location=edge-a-us1|region=overseas|network=CN2 GIA|host=edge-a-us1|job=probe" {
		t.Fatalf("imported as %s?%s %q", r.URL.Path, r.URL.RawQuery, body)
	}
	code(t, e.do("POST", "/api/v1/import/prometheus", e.expired, "x 1"), http.StatusForbidden, "location.inactive")
	rec := e.do("GET", "/api/v1/modules", e.probe, "")
	code(t, rec, http.StatusOK, "")
	if rec.Body.String() != "modules: {}\n" {
		t.Fatalf("modules %q", rec.Body)
	}
	code(t, e.do("GET", "/api/v1/modules", e.beat, ""), http.StatusForbidden, "auth.scope")
}
