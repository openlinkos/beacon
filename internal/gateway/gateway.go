// Package gateway is the one door for machines (metrics.<domain>): probes and hosts write their samples
// (Prometheus remote write) and fetch the targets they check, job hosts push heartbeats, agents query
// metrics, the rule engine and Flux post alerts (Alertmanager's API v2, taken by the router), and CI and
// Flux post change events (deployments, reconciliations). It replaces a separate auth proxy: every request carries a token from
// this service's store with the scope for what it does, so the tokens are created, listed, revoked and
// audited in one place.
//
// Probe and host tokens name the location or host they speak for. The gateway, not the machine, puts
// that name (and the location's region and network, from the catalogue) on every sample, and whatever
// labels or parameters the machine sends cannot change it. A location whose machine has expired (see
// catalog.Expected) cannot write any more.
package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Deps are what the gateway needs. Alerts takes posted alerts (the router), with the name of the
// alerts:send token that posted them, or "" for the rule engine's; RulesToken is the bearer the rule
// engine sends, accepted for posting alerts besides tokens with the alerts:send scope. Auth checks the
// tokens; the gateway counts failed attempts on its own (api.Auth.Separate), apart from the API's.
type Deps struct {
	Auth    *api.Auth
	Catalog func() *catalog.Catalog
	// Builtin is the id of Beacon's own probe location, "" while it is off: its probe reaches the
	// gateway in process (local.go), and no token from the network speaks for it. nil: there is none.
	Builtin func() string
	Targets func() *targets.Set
	// Modules is the probe module file for a probe of the protocol it asks with (0: the first): the
	// modules it can read. ModuleProtocol says which protocol a module needs, so that a probe gets only
	// the targets whose modules it has; nil: every module is of the first protocol.
	Modules        func(protocol int) []byte
	ModuleProtocol func(name string) int
	VM             *url.URL
	// VMTransport carries what the gateway sends to VM, such as VictoriaMetrics' basic auth
	// (vm.BasicAuth); nil is http.DefaultTransport.
	VMTransport    http.RoundTripper
	Alerts         func(sender string, in []router.Postable) error
	Changes        ChangeSink // takes change events (changes.go); nil refuses them
	RulesToken     string
	Metrics        *metrics.Metrics
	Log            *slog.Logger
	Now            func() time.Time
	Requests       *probenow.Board     // probing on demand (requests.go); nil answers 404 as an older gateway
	Exercise       *exercise.Authority // nil leaves drill observation disabled
	ExerciseTarget string
	// Leader, when set, is whether this instance holds the HA lease. Writes are refused on a
	// standby; reads of targets and modules still answer.
	Leader func() bool
	// Results takes the monitors' results as probes and jobs push them (results.go); nil drops them.
	Results func([]monitor.Result)
	// Heard is told that a probe location reported, and when what it sent was measured (never later than
	// now), whether or not VictoriaMetrics takes it; nil drops it.
	Heard func(location string, at time.Time)
	// Screenshots keeps a probe's screenshot of a page (screenshots.go), refusing one of a monitor the
	// location does not check in a browser with ErrNotChecked; nil answers 404, as an older gateway.
	Screenshots func(store.Screenshot) error
	// Collection is the collection configuration of the machine or probe location a token speaks for
	// (subject), which GET /api/v1/agent answers as Settings.Collection. A nil func or a nil answer
	// leaves the field out, and the collector then does what it did before there was one.
	Collection func(subject string) *targets.Collection
	// Events keeps the security events a machine's collector sent (events.go); host is the token's
	// machine. An error has the collector send them again. nil answers 404, as an older gateway.
	Events func(host string, events []targets.Event) error
	// Collectors keeps what each machine's collector last said, read from what host tokens push
	// (collectors.go); nil keeps nothing. HeardMachine is told that a host token's machine wrote; nil drops it.
	Collectors   *collectors.Tracker
	HeardMachine func(machine string, at time.Time)
}

// MaxBody is the largest request body accepted (a remote-write batch is compressed and far smaller).
const MaxBody = 32 << 20

// readPaths are the VictoriaMetrics query endpoints open to metrics:read.
var readPaths = []string{
	"GET /api/v1/query", "POST /api/v1/query", "GET /api/v1/query_range", "POST /api/v1/query_range",
	"GET /api/v1/series", "POST /api/v1/series", "GET /api/v1/labels", "GET /api/v1/label/{name}/values",
	"GET /api/v1/metadata", "GET /api/v1/status/{what}", "GET /api/v1/export", "GET /api/v1/rules", "GET /api/v1/alerts",
}

// MachineRoutes are what machines call, which Beacon's own address answers as well as the gateway's port
// (package server). The reads of the metrics store are the port's alone: some of their paths are the REST
// API's there.
var MachineRoutes = []string{
	"POST /api/v1/write", "GET /api/v1/targets", "GET /api/v1/modules", "GET /api/v1/agent",
	"GET /api/v1/agent/requests", "POST /api/v1/agent/requests/{id}", "POST /api/v1/import/prometheus",
	"GET /api/v1/push/{token}", "POST /api/v1/push/{token}", "POST /api/v1/push",
	"POST /api/v2/alerts", "POST /api/v1/changes", "POST /api/v1/changes/flux",
	"POST " + exercise.ObservationPath, "POST " + targets.ScreenshotPath, "POST " + targets.EventsPath,
}

type gateway struct {
	Deps
	cfgMu             sync.RWMutex
	vm                *httputil.ReverseProxy
	rulesTokenPresent bool
	rulesHash         [sha256.Size]byte // of RulesToken, compared in constant time

	mu        sync.Mutex
	lastWrite map[string]time.Time // by location or host

	dropLogged sync.Map // machine and reason of dropped samples already logged (dropped)
	capLogged  sync.Map // alerts:send tokens whose capped posts were logged (capPost)

	changeRate limiter // change events per token (limit.go)
	alertRate  limiter // alert posts per alerts:send token (limit.go)
	shotRate   limiter // screenshots per location (screenshots.go)
}

// Runtime controls a live gateway handler's runtime configuration without restarting its listener.
type Runtime struct {
	g   *gateway
	mux http.Handler
}

// Update atomically swaps the VictoriaMetrics proxy, rules engine token and built-in exercise target.
func (rt *Runtime) Update(vmURL *url.URL, vmTransport http.RoundTripper, rulesToken, exerciseTarget string) {
	if rt == nil || rt.g == nil {
		return
	}
	var px *httputil.ReverseProxy
	if vmURL != nil && vmURL.Host != "" {
		px = proxy(vmURL, vmTransport, rt.g.Log)
	}
	h := sha256.Sum256([]byte(rulesToken))
	rt.g.cfgMu.Lock()
	rt.g.vm = px
	rt.g.rulesTokenPresent = rulesToken != ""
	rt.g.rulesHash = h
	rt.g.ExerciseTarget = exerciseTarget
	rt.g.cfgMu.Unlock()
}

// New builds the gateway's router and a Runtime handle for live settings updates.
func New(d Deps) (*Runtime, http.Handler) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Auth != nil {
		d.Auth = d.Auth.Separate()
	}
	g := &gateway{Deps: d, lastWrite: map[string]time.Time{}}
	g.rulesTokenPresent = d.RulesToken != ""
	g.rulesHash = sha256.Sum256([]byte(d.RulesToken))
	if d.VM != nil && d.VM.Host != "" {
		g.vm = proxy(d.VM, d.VMTransport, d.Log)
	}
	if d.Metrics != nil {
		d.Metrics.Register("beacon_gateway_last_write_timestamp_seconds", "When a probe location or host last wrote through the gateway", "gauge", g.lastWrites)
	}
	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/write", g.with("write", []string{"probe:write", "host:write"}, g.write))
	mux.Handle("GET /api/v1/targets", g.with("targets", []string{"probe:write"}, g.targets))
	mux.Handle("GET /api/v1/modules", g.with("modules", []string{"probe:write"}, g.modules))
	mux.Handle("GET /api/v1/agent", g.with("agent", []string{"probe:write", "host:write"}, g.agent))
	mux.Handle("POST /api/v1/import/prometheus", g.with("import", []string{"probe:write", "host:write", "heartbeat:write"}, g.importText))
	for _, p := range readPaths {
		mux.Handle(p, g.with("read", []string{"metrics:read"}, g.read(p)))
	}
	mux.HandleFunc("POST /api/v2/alerts", g.rulesAlerts)
	mux.Handle("POST /api/v1/changes", g.with("changes", []string{"changes:write"}, g.change))
	mux.Handle("POST /api/v1/changes/flux", g.with("changes", []string{"changes:write"}, g.fluxChange))
	mux.HandleFunc("GET /api/v1/push/{token}", g.push)
	mux.HandleFunc("POST /api/v1/push/{token}", g.push)
	mux.HandleFunc("POST /api/v1/push", g.push)
	mux.Handle("GET /api/v1/agent/requests", g.with("requests", []string{"probe:write"}, g.requests))
	mux.Handle("POST /api/v1/agent/requests/{id}", g.with("answers", []string{"probe:write"}, g.answer))
	if d.Exercise != nil {
		mux.Handle("POST "+exercise.ObservationPath, g.with("exercise_observations", []string{"probe:write"}, g.observeExercise))
	}
	if d.Screenshots != nil {
		mux.Handle("POST "+targets.ScreenshotPath, g.with("screenshots", []string{"probe:write"}, g.screenshot))
	}
	if d.Events != nil {
		mux.Handle("POST "+targets.EventsPath, g.with("events", []string{"host:write", "probe:write"}, g.events))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "no such endpoint on the metrics gateway")
	})
	return &Runtime{g: g, mux: mux}, mux
}

// vmDown is what a machine is told when VictoriaMetrics does not answer the gateway: where to look, for
// whoever reads the machine's log. The code stays upstream.
const vmDown = "VictoriaMetrics did not answer Beacon's gateway: check that it runs at the address in Beacon's settings (System settings › Storage, victoriametrics.url); Beacon's log says what failed"

// proxy forwards to base, keeping the path and the query that the handler set, and never the token. The
// path is the handler's alone: not the request's own spelling of it (RawPath). When base does not answer,
// log hears why, at most once a minute.
func proxy(base *url.URL, transport http.RoundTripper, log *slog.Logger) *httputil.ReverseProxy {
	var logged atomic.Int64 // when the last failure was logged, unix seconds
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host = base.Scheme, base.Host
			r.Out.URL.Path = strings.TrimSuffix(base.Path, "/") + r.In.URL.Path
			r.Out.URL.RawPath = ""
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Host = base.Host
			r.Out.Header.Del("Authorization")
			r.Out.Header.Del("Cookie")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			var refused *importError // the import's own text broke its limits on the way (imports.go)
			if errors.As(err, &refused) {
				fail(w, http.StatusBadRequest, refused.code, refused.msg)
				return
			}
			if now := time.Now().Unix(); log != nil && now-logged.Load() >= 60 {
				logged.Store(now)
				log.Warn("VictoriaMetrics did not answer the gateway: what machines send is not stored until it does",
					"victoriametrics", base.Redacted(), "err", err)
			}
			fail(w, http.StatusBadGateway, "upstream", vmDown)
		},
	}
}

type handler func(w http.ResponseWriter, r *http.Request, t store.Token)

// refuseStandby answers 503 when this instance does not hold the leader lease.
func (g *gateway) refuseStandby(w http.ResponseWriter) bool {
	if g.Leader == nil || g.Leader() {
		return false
	}
	fail(w, http.StatusServiceUnavailable, "standby", "this instance does not hold the leader lease")
	return true
}

// counted wraps w to record the status; done counts the request by route and status.
func (g *gateway) counted(route string, w http.ResponseWriter) (rec *status, done func()) {
	rec = &status{ResponseWriter: w, code: http.StatusOK}
	return rec, func() {
		if g.Metrics != nil {
			g.Metrics.Inc("beacon_gateway_requests_total", "Requests to the metrics gateway by route and status",
				metrics.Labels("route", route, "code", strconv.Itoa(rec.code)))
		}
	}
}

// with checks the token for one of scopes, then counts the request by route and status.
func (g *gateway) with(route string, scopes []string, h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec, done := g.counted(route, w)
		defer done()
		if t, ok := r.Context().Value(localToken{}).(store.Token); ok { // Beacon's own probe (local.go)
			serve(rec, r, t, scopes, h)
			return
		}
		secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || secret == "" {
			fail(rec, http.StatusUnauthorized, "auth.required", "send a bearer token")
			return
		}
		t, wait, err := g.Auth.CheckToken(r, secret)
		if !admitted(rec, wait, err) {
			return
		}
		if g.builtin(t) {
			fail(rec, http.StatusForbidden, "location.inactive", "location "+t.Subject+" is Beacon's own: its probe runs in Beacon, and no token speaks for it")
			return
		}
		serve(rec, r, t, scopes, h)
	})
}

// builtin reports whether t, a token from the network, is a probe's for Beacon's own probe location,
// such as one enrolled for a stored location of that id before Beacon's own took it: only the probe in
// Beacon's process writes as that location.
func (g *gateway) builtin(t store.Token) bool {
	if g.Builtin == nil || t.Subject == "" || !t.Has("probe:write") {
		return false
	}
	id := g.Builtin()
	return id != "" && id == t.Subject
}

// admitted answers a credential the lockout or the check refused: 429 with the wait, or 401.
func admitted(w http.ResponseWriter, wait time.Duration, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, api.ErrBlocked):
		w.Header().Set("Retry-After", api.RetryAfter(wait))
		fail(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed attempts from this address; try again in "+api.WaitWords(wait))
	default:
		fail(w, http.StatusUnauthorized, "auth.invalid", "the token is unknown or expired")
	}
	return false
}

// serve hands the request to h when the token has one of scopes.
func serve(w http.ResponseWriter, r *http.Request, t store.Token, scopes []string, h handler) {
	for _, sc := range scopes {
		if t.Has(sc) {
			r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
			h(w, r, t)
			return
		}
	}
	fail(w, http.StatusForbidden, "auth.scope", "the token lacks the scope "+strings.Join(scopes, " or "))
}

// labels are the labels the gateway puts on what the token writes, or a reason it may not write. job
// is the kind of token, probe or host (heartbeat in importText), whatever the machine says, so that
// the rules can tell a probe's results from what anything else writes.
func (g *gateway) labels(t store.Token) ([][2]string, string) {
	if t.Has("probe:write") {
		cat := g.Catalog()
		l, ok := cat.Location(t.Subject)
		switch {
		case !ok:
			return nil, "location " + t.Subject + " is not in the catalogue"
		case !cat.Expected(l, g.Now()):
			return nil, "the machine of location " + t.Subject + " has expired"
		}
		return [][2]string{{"location", l.ID}, {"region", l.Region}, {"network", l.Network}, {"host", l.ID}, {"job", "probe"}}, ""
	}
	return [][2]string{{"host", t.Subject}, {"job", "host"}}, ""
}

// names are the names of labels.
func names(labels [][2]string) []string {
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = l[0]
	}
	return out
}

// machineCheck is what a probe or a host may not write (imports.go): a name the rule engine keeps for
// itself (reservedName), and a heartbeat's sample unless the catalogue gives that heartbeat to the
// token's machine (its location, or its host). A heartbeat that names no machine is written by its own
// heartbeat token alone.
func (g *gateway) machineCheck(t store.Token) func(textSample) string {
	mine := map[string]bool{}
	for _, h := range g.Catalog().Heartbeats {
		if h.Machine != "" && h.Machine == t.Subject {
			mine[h.Name] = true
		}
	}
	return func(s textSample) string {
		if reservedName(s.name) {
			return dropReserved
		}
		if s.name != heartbeatMetric {
			return ""
		}
		if v, _ := s.label("heartbeat"); mine[v] {
			return ""
		}
		return dropHeartbeat
	}
}

// dropped counts a sample a probe or a host sent that does not pass, by its machine and why, and logs
// the first of each.
func (g *gateway) dropped(t store.Token) func(reason string) {
	return func(reason string) {
		if g.Metrics != nil {
			g.Metrics.Inc("beacon_gateway_samples_dropped_total", "Samples from probes and hosts the gateway dropped: not in the plain text format, naming their metric with __name__, giving a label twice, with more than 64 labels, a heartbeat the catalogue does not give the machine, or a name the rule engine keeps for itself",
				metrics.Labels("subject", t.Subject, "reason", reason))
		}
		if _, seen := g.dropLogged.LoadOrStore(t.Subject+"\x00"+reason, true); !seen && g.Log != nil {
			g.Log.Warn("gateway dropping samples", "subject", t.Subject, "token", t.Name, "reason", reason,
				"see", "beacon_gateway_samples_dropped_total; a heartbeat counts from a probe or a host only when the catalogue names that machine for it, and names with a colon, ALERTS and ALERTS_FOR_STATE are the rule engine's")
		}
	}
}

// write takes remote write from a probe or a host (remotewrite.go): read, checked as imports are, and
// passed on as the gateway writes it again.
func (g *gateway) write(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.refuseStandby(w) {
		return
	}
	labels, why := g.labels(t)
	if why != "" {
		fail(w, http.StatusForbidden, "location.inactive", why)
		return
	}
	if enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc != "" && enc != "snappy" {
		fail(w, http.StatusUnsupportedMediaType, "write.encoding", "send remote write compressed with snappy, Prometheus' protocol, not with Content-Encoding "+strconv.Quote(enc))
		return
	}
	if proto := writeProtocol(r.Header.Get("Content-Type")); proto != "" {
		fail(w, http.StatusUnsupportedMediaType, "write.protocol", "send remote write version 1 ("+writeV1+"), not "+strconv.Quote(proto[:min(len(proto), 100)]))
		return
	}
	compressed, err := readBody(w, r, maxWriteBody)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusBadRequest, "import.too_large", "a remote-write request holds at most "+strconv.Itoa(maxWriteBytes>>20)+" MiB once decompressed; send less at once")
		} else {
			fail(w, http.StatusBadRequest, "bad_input", "the body could not be read: "+err.Error())
		}
		return
	}
	var raw []byte // an empty body is an empty request
	if len(compressed) > 0 {
		raw, err = snappyDecode(compressed, maxWriteBytes)
	}
	if err == nil {
		raw, err = filterWrite(raw, names(labels), g.machineCheck(t), g.dropped(t))
	}
	if refused(w, err) {
		return
	}
	body := literalBlock(raw) // read as it is sent, not copied once more
	n := blockLen(body)
	r.Body, r.ContentLength = io.NopCloser(&body), int64(n)
	r.Header.Set("Content-Length", strconv.Itoa(n))
	r.Header.Set("Content-Encoding", "snappy")
	r.Header.Set("Content-Type", "application/x-protobuf")
	r.Header.Set("X-Prometheus-Remote-Write-Version", "0.1.0")
	q := url.Values{}
	for _, l := range labels {
		q.Add("extra_label", l[0]+"="+l[1])
	}
	r.URL.Path, r.URL.RawQuery = "/api/v1/write", q.Encode()
	g.wrote(t)
	g.hostWrote(t)
	if g.Heard != nil && t.Has("probe:write") {
		g.Heard(t.Subject, g.Now())
	}
	g.serveVM(w, r)
}

// wrote notes that the token's location or host wrote now.
func (g *gateway) wrote(t store.Token) {
	g.mu.Lock()
	g.lastWrite[t.Subject] = g.Now()
	g.mu.Unlock()
}

// readBody reads a request's body of at most limit bytes: at once, into a buffer of its length, when the
// request says how long it is, rather than into one that grows (and is copied) as it is read.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	body := http.MaxBytesReader(w, r.Body, limit)
	switch {
	case r.ContentLength < 0:
		return io.ReadAll(body)
	case r.ContentLength > limit:
		return nil, &http.MaxBytesError{Limit: limit}
	}
	b := make([]byte, r.ContentLength)
	if _, err := io.ReadFull(body, b); err != nil {
		return nil, err
	}
	return b, nil
}

// active is the token's location when it is in the catalogue and its machine has not expired; otherwise
// it answers 403 and reports false.
func (g *gateway) active(w http.ResponseWriter, t store.Token) (*catalog.Catalog, catalog.Location, bool) {
	cat := g.Catalog()
	l, ok := cat.Location(t.Subject)
	if !ok || !cat.Expected(l, g.Now()) {
		fail(w, http.StatusForbidden, "location.inactive", "location "+t.Subject+" is not active")
		return nil, catalog.Location{}, false
	}
	return cat, l, true
}

// agent tells a collector its settings: a probe location's from the catalogue, and for a location or a
// machine (a host token, which has nothing else to be told) its collection configuration.
func (g *gateway) agent(w http.ResponseWriter, _ *http.Request, t store.Token) {
	w.Header().Set("Cache-Control", "no-store")
	if !t.Has("probe:write") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(targets.Settings{Collection: g.collection(t)})
		return
	}
	cat, l, ok := g.active(w, t)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	settings := targets.Settings{Location: l.ID, ProbeTimeoutSeconds: l.Probe.Timeout.D().Seconds(), ProbeRetries: l.Probe.Retries, Seen: true,
		Collection: g.collection(t)}
	if g.Exercise != nil {
		now := g.Now()
		run := g.Auth.Store.DrillRun()
		if run.ID != "" && run.Active(now) {
			settings.Exercise = g.Exercise.Issue(run, g.exerciseAssignment(cat, l), l.ID, t.Hash, now)
		}
	}
	_ = json.NewEncoder(w).Encode(settings)
}

// collection is the collection configuration of the token's machine, nil when there is none.
func (g *gateway) collection(t store.Token) *targets.Collection {
	if g.Collection == nil || t.Subject == "" {
		return nil
	}
	return g.Collection(t.Subject)
}

func (g *gateway) targets(w http.ResponseWriter, r *http.Request, t store.Token) {
	cat, l, ok := g.active(w, t)
	if !ok {
		return
	}
	ids := make([]string, 0, len(cat.Locations))
	for _, x := range cat.Locations {
		ids = append(ids, x.ID)
	}
	groups := g.Targets().For(l.ID, l.Region, ids)
	if p := protocol(r); g.ModuleProtocol != nil {
		kept := groups[:0]
		for _, gr := range groups {
			if g.ModuleProtocol(gr.Labels["module"]) <= max(p, 1) {
				kept = append(kept, gr)
			}
		}
		groups = kept
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(groups)
}

// protocol is the probe protocol a probe asks with (?protocol=2); 0 when it names none, as a probe
// older than the second protocol does.
func protocol(r *http.Request) int {
	p, _ := strconv.Atoi(r.URL.Query().Get("protocol"))
	return max(p, 0)
}

// storeWait is how long an import waits for VictoriaMetrics to take it: less than a probe waits for the
// gateway's answer, so that a store that hangs costs the probe one queued batch and not its next checks.
var storeWait = 15 * time.Second

// importText takes samples in the Prometheus text format (what beacon-probe pushes, and heartbeats),
// labelled like remote write: a probe's with its location, a host's with its name. A probe or a host
// writes a heartbeat's sample only for a heartbeat the catalogue gives its machine (machineCheck). A
// heartbeat token writes only its heartbeat's sample, labelled with the heartbeat it was enrolled for.
//
// The text is bounded and checked twice (imports.go): once to judge what is in it, before anything is sent
// on, so that no alert waits for VictoriaMetrics or is lost with it; then on its way there. When
// VictoriaMetrics does not take the batch the probe is told so, and sends it again later: the evaluation
// passes over results it has judged and any older than a location's last (monitor.Evaluator.Observe).
func (g *gateway) importText(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.refuseStandby(w) {
		return
	}
	var labels [][2]string
	var results *collector
	var lim importLimits
	if t.Has("probe:write") || t.Has("host:write") {
		var why string
		if labels, why = g.labels(t); why != "" {
			fail(w, http.StatusForbidden, "location.inactive", why)
			return
		}
		location := ""
		if t.Has("probe:write") {
			location = t.Subject
		}
		results = newCollector(location, "", g.Now())
		lim = importLimits{bytes: maxImportBytes, samples: maxImportSamples, forced: names(labels), check: g.machineCheck(t)}
	} else {
		if t.Subject == "" {
			fail(w, http.StatusForbidden, "heartbeat.unnamed", "this heartbeat token names no heartbeat; enrol the heartbeat with beacon enroll heartbeat NAME and send with its token")
			return
		}
		labels = [][2]string{{"job", "heartbeat"}, {"heartbeat", t.Subject}, {"source", "heartbeat"}, {"sender", t.Subject}}
		results = newCollector("", t.Subject, g.Now())
		lim = importLimits{bytes: maxHeartbeatBytes, samples: maxHeartbeatSamples, forced: names(labels), check: heartbeatOnly, refuse: heartbeatRefusal}
	}
	sent, err := readBody(w, r, MaxBody)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = bodyTooLarge(tooLarge)
		}
		refused(w, err)
		return
	}
	judge := lim
	judge.observe, judge.drop = results.observe, g.dropped(t)
	said := g.hostPush(t) // what a machine's collector says of itself (collectors.go); nil for any other token
	if said != nil {
		judge.observe = func(s textSample) {
			results.observe(s)
			said.Observe(s.name, s.label, s.value, s.ts)
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(sent))
	body, err := importBody(r, judge)
	if err == nil {
		_, err = io.Copy(io.Discard, body)
	}
	if lim.refuse == nil {
		g.wrote(t)
	}
	said.End()
	if g.Heard != nil && !results.heard.IsZero() {
		g.Heard(results.location, results.heard)
	}
	if g.Results != nil && (err == nil || lim.refuse == nil) { // a heartbeat's import is refused whole
		g.Results(results.results())
	}
	if refused(w, err) {
		return
	}

	r.Body = io.NopCloser(bytes.NewReader(sent))
	if body, err = importBody(r, lim); refused(w, err) {
		return
	}
	q := url.Values{}
	for _, l := range labels {
		q.Add("extra_label", l[0]+"="+l[1])
	}
	ctx, cancel := context.WithTimeout(r.Context(), storeWait)
	defer cancel()
	r = r.WithContext(ctx)
	r.Body, r.ContentLength = io.NopCloser(body), -1 // decompressed, of a length not known in advance
	r.Header.Del("Content-Length")
	r.Header.Del("Content-Encoding")
	r.URL.Path, r.URL.RawQuery = "/api/v1/import/prometheus", q.Encode()
	g.serveVM(w, r)
}

// refused answers an import's error, if there is one, and reports whether it did.
func refused(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	var ie *importError
	if errors.As(err, &ie) {
		fail(w, http.StatusBadRequest, ie.code, ie.msg)
	} else {
		fail(w, http.StatusBadRequest, "bad_input", "the body could not be read: "+err.Error())
	}
	return true
}

func (g *gateway) modules(w http.ResponseWriter, r *http.Request, _ store.Token) {
	if g.Modules == nil {
		fail(w, http.StatusNotFound, "not_found", "no module file here")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(g.Modules(protocol(r)))
}

// readName is what a read route's wildcard takes: a label name, or a status page's name. Nothing that
// could spell out a path of its own: no slashes, backslashes, percent signs or dot segments.
var readName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.:-]{0,255}$`)

// read passes a query to VictoriaMetrics on the path of the route that matched (pattern), rebuilt from
// it, so that a request reaches no other route there whatever its path spells out.
func (g *gateway) read(pattern string) handler {
	_, path, _ := strings.Cut(pattern, " ")
	return func(w http.ResponseWriter, r *http.Request, _ store.Token) {
		out := path
		for _, name := range []string{"name", "what"} {
			wildcard := "{" + name + "}"
			if !strings.Contains(out, wildcard) {
				continue
			}
			v := r.PathValue(name)
			if !readName.MatchString(v) {
				fail(w, http.StatusBadRequest, "bad_input", "a "+name+" in the path is a plain name: letters, digits, underscores, dots, colons and dashes")
				return
			}
			out = strings.Replace(out, wildcard, v, 1)
		}
		r.URL.Path, r.URL.RawPath = out, ""
		g.serveVM(w, r)
	}
}

func (g *gateway) serveVM(w http.ResponseWriter, r *http.Request) {
	px := g.vmProxy()
	if px == nil {
		fail(w, http.StatusBadGateway, "upstream", vmDown)
		return
	}
	px.ServeHTTP(w, r)
}

func (g *gateway) vmProxy() *httputil.ReverseProxy {
	g.cfgMu.RLock()
	px := g.vm
	g.cfgMu.RUnlock()
	return px
}

func (g *gateway) exerciseTarget() string {
	g.cfgMu.RLock()
	t := g.ExerciseTarget
	g.cfgMu.RUnlock()
	return t
}

// rulesAlerts takes alerts from the rule engine (its own bearer token) or from anyone with alerts:send.
// The rule engine's token is checked under the same lockout as every token, and a wrong one counts.
func (g *gateway) rulesAlerts(w http.ResponseWriter, r *http.Request) {
	rec, done := g.counted("alerts", w)
	defer done()
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || secret == "" {
		fail(rec, http.StatusUnauthorized, "auth.required", "send a bearer token")
		return
	}
	rules := false
	var t store.Token
	wait, err := g.Auth.Attempt(r, secret, func() (bool, bool) {
		if rules = g.isRulesToken(secret); rules {
			return true, false
		}
		var ok bool
		t, ok = g.Auth.Store.VerifyToken(secret)
		return ok, !ok && g.Auth.Store.Issued(secret)
	})
	if !admitted(rec, wait, err) {
		return
	}
	if rules {
		g.ingestAlerts(rec, r, g.Exercise != nil)
		return
	}
	serve(rec, r, t, []string{"alerts:send"}, g.alerts)
}

// isRulesToken compares secret with the rule engine's token in constant time, through their hashes so
// that not even the length shows.
func (g *gateway) isRulesToken(secret string) bool {
	h := sha256.Sum256([]byte(secret))
	g.cfgMu.RLock()
	present := g.rulesTokenPresent
	expected := g.rulesHash
	g.cfgMu.RUnlock()
	return present && subtle.ConstantTimeCompare(h[:], expected[:]) == 1
}

// alerts takes alerts from a token with alerts:send. They are the token's own: the router labels them
// with its name (router.SenderLabel) and keeps them apart from the rule engine's; the Watchdog and alerts
// of severity none, which only the rule engine sends, are dropped and counted; and the token posts at
// most alertLimit times a minute, each post at most alertsPerPost alerts (limit.go).
func (g *gateway) alerts(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.alertsLimited(w, t) {
		return
	}
	g.ingest(w, r, t.Name, false)
}

// ingestAlerts takes the rule engine's alerts.
func (g *gateway) ingestAlerts(w http.ResponseWriter, r *http.Request, trustedExerciseRule bool) {
	g.ingest(w, r, "", trustedExerciseRule)
}

// ingest takes the alerts sender posted ("" for the rule engine).
func (g *gateway) ingest(w http.ResponseWriter, r *http.Request, sender string, trustedExerciseRule bool) {
	if g.refuseStandby(w) {
		return
	}
	if g.Alerts == nil {
		fail(w, http.StatusServiceUnavailable, "upstream", "alerts are not taken here")
		return
	}
	var in []router.Postable
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "bad_input", "the body must be a JSON array of alerts")
		return
	}
	if !trustedExerciseRule {
		for _, alert := range in {
			delete(alert.Annotations, exercise.ActiveAtAnnotation)
			delete(alert.Annotations, exercise.JudgedAtAnnotation)
		}
	}
	if sender != "" {
		kept := in[:0]
		for _, alert := range in {
			if !router.Reserved(alert.Labels) {
				kept = append(kept, alert)
			} else if g.Metrics != nil {
				g.Metrics.Inc("beacon_gateway_alerts_dropped_total", "Alerts dropped because only the rule engine sends the Watchdog and alerts of severity none",
					metrics.Labels("token", sender))
			}
		}
		in = g.capPost(sender, kept)
	}
	if err := g.Alerts(sender, in); errors.Is(err, router.ErrNotKept) {
		fail(w, http.StatusServiceUnavailable, "alerts.not_kept", router.ErrNotKept.Error())
		return
	} else if err != nil {
		fail(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (g *gateway) lastWrites() []metrics.Sample {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]metrics.Sample, 0, len(g.lastWrite))
	for who, at := range g.lastWrite {
		out = append(out, metrics.Sample{Labels: metrics.Labels("subject", who), Value: float64(at.Unix())})
	}
	return out
}

type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *status) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// fail answers with an error and its stable code; a 401 also carries docs, as the API's do.
func fail(w http.ResponseWriter, code int, errCode, msg string) {
	body := map[string]string{"error": msg, "code": errCode}
	if code == http.StatusUnauthorized {
		body["docs"] = api.DocsURL
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
