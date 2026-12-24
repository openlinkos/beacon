package gateway

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The gateway reads every sample a probe pushes before it passes it on to VictoriaMetrics, so it hands the
// monitors' results to Beacon's evaluation (package monitor) as they arrive, whether or not
// VictoriaMetrics takes them: an alert does not wait for the time-series database, nor is it lost when
// that database is down. A probe's sample belongs to a monitor by its monitor label; its location is
// the probe token's, whatever the sample says. A heartbeat's sample is a push of the push monitor it
// names (a heartbeat token's own, or one the catalogue gives the probe's or the host's machine).
//
// Jobs also push over HTTP, as Uptime Kuma's push monitors do: GET or POST /api/v1/push/{token}, with
// status=up or down, msg and ping (milliseconds), or POST /api/v1/push with the token as a bearer.

// probeMetrics are the samples a probe result is made of.
var probeMetrics = map[string]bool{"probe_success": true, "probe_duration_seconds": true, "probe_failure_info": true,
	"probe_http_status_code": true, "probe_ssl_earliest_cert_expiry": true, "probe_domain_expiry_timestamp_seconds": true,
	"probe_game_players": true, "probe_game_max_players": true, "probe_tailscale_direct": true, targets.SeenMetric: true}

// collector gathers the results in one import.
type collector struct {
	location  string // the probe's location; "" for a host or a heartbeat token
	heartbeat string // a heartbeat token's heartbeat
	now       time.Time
	byKey     map[string]*monitor.Result
	success   map[string]bool
	order     []string
	heard     time.Time // the location's latest sample of those that say it is at work (heardMetrics)
}

// heardMetrics are the samples by which a probe location shows that it is at work: a result, or its own
// state, which is in every push, also when it has nothing to check.
var heardMetrics = map[string]bool{"probe_success": true, "beacon_probe_targets": true}

func newCollector(location, heartbeat string, now time.Time) *collector {
	return &collector{location: location, heartbeat: heartbeat, now: now, byKey: map[string]*monitor.Result{}, success: map[string]bool{}}
}

func (c *collector) observe(s textSample) {
	if s.name == heartbeatMetric {
		hb := c.heartbeat
		if hb == "" {
			hb, _ = s.label("heartbeat")
		}
		if hb == "" || s.value <= 0 {
			return
		}
		at := time.Unix(int64(s.value), 0)
		key := "h\x00" + hb + "\x00" + strconv.FormatInt(at.Unix(), 10)
		if _, ok := c.byKey[key]; !ok {
			c.byKey[key] = &monitor.Result{Monitor: hb, At: at, OK: true}
			c.success[key] = true
			c.order = append(c.order, key)
		}
		return
	}
	if c.location != "" && heardMetrics[s.name] {
		at := c.now
		if t := time.UnixMilli(s.ts); s.ts > 0 && t.Before(at) {
			at = t
		}
		if at.After(c.heard) {
			c.heard = at
		}
	}
	if c.location == "" || !probeMetrics[s.name] {
		return
	}
	id, ok := s.label("monitor")
	if !ok || id == "" {
		return
	}
	inst, _ := s.label("instance")
	at := c.now
	if s.ts > 0 {
		at = time.UnixMilli(s.ts)
	}
	key := id + "\x00" + inst + "\x00" + strconv.FormatInt(at.UnixMilli(), 10)
	r := c.byKey[key]
	if r == nil {
		r = &monitor.Result{Monitor: id, Location: c.location, At: at}
		c.byKey[key] = r
		c.order = append(c.order, key)
	}
	switch s.name {
	case "probe_success":
		r.OK, c.success[key] = s.value == 1, true
	case "probe_duration_seconds":
		r.Latency = time.Duration(s.value * float64(time.Second))
	case "probe_failure_info":
		r.Reason, _ = s.label("reason")
	case targets.SeenMetric:
		r.Seen, _ = s.label(targets.SeenLabel)
	case "probe_http_status_code":
		r.HTTPStatus = int(s.value)
	case "probe_ssl_earliest_cert_expiry":
		r.CertExpiry = time.Unix(int64(s.value), 0)
	case "probe_domain_expiry_timestamp_seconds":
		r.DomainExpiry = time.Unix(int64(s.value), 0)
	case "probe_game_players", "probe_game_max_players":
		if s.value < 0 || s.value > 1e9 {
			return
		}
		if r.Players == nil {
			r.Players = &monitor.Players{}
		}
		if s.name == "probe_game_players" {
			r.Players.Online = int(s.value)
		} else {
			r.Players.Max = int(s.value)
		}
	case "probe_tailscale_direct":
		r.Path = monitor.PathRelayed
		if s.value == 1 {
			r.Path = monitor.PathDirect
		}
	}
}

// results are the complete results gathered: those with their probe_success.
func (c *collector) results() []monitor.Result {
	out := make([]monitor.Result, 0, len(c.order))
	for _, k := range c.order {
		if c.success[k] {
			out = append(out, *c.byKey[k])
		}
	}
	return out
}

// push takes a job's report for its push monitor, the token's subject.
func (g *gateway) push(w http.ResponseWriter, r *http.Request) {
	rec, done := g.counted("push", w)
	defer done()
	secret := r.PathValue("token")
	if secret == "" {
		secret, _ = strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	if secret == "" {
		fail(rec, http.StatusUnauthorized, "auth.required", "push to /api/v1/push/{token}, or send the token as a bearer")
		return
	}
	t, wait, err := g.Auth.CheckToken(r, secret)
	if !admitted(rec, wait, err) {
		return
	}
	if !t.Has("heartbeat:write") || t.Subject == "" {
		fail(rec, http.StatusForbidden, "auth.scope", "a push takes the token of a push monitor (heartbeat:write)")
		return
	}
	if g.refuseStandby(rec) {
		return
	}
	g.pushed(rec, r, t)
}

func (g *gateway) pushed(w http.ResponseWriter, r *http.Request, t store.Token) {
	if g.Results == nil {
		fail(w, http.StatusServiceUnavailable, "upstream", "pushes are not taken here")
		return
	}
	_ = r.ParseForm()
	res := monitor.Result{Monitor: t.Subject, At: g.Now(), OK: true, Message: strings.TrimSpace(r.Form.Get("msg"))}
	switch strings.ToLower(r.Form.Get("status")) {
	case "", "up", "ok", "1":
	case "down", "fail", "failed", "0":
		res.OK, res.Reason = false, "push_down"
	default:
		fail(w, http.StatusBadRequest, "bad_input", "status is up or down")
		return
	}
	if p := r.Form.Get("ping"); p != "" {
		ms, err := strconv.ParseFloat(p, 64)
		if err != nil || ms < 0 || ms > 24*3600*1000 {
			fail(w, http.StatusBadRequest, "bad_input", "ping is milliseconds, a number")
			return
		}
		res.Latency = time.Duration(ms * float64(time.Millisecond))
	}
	g.Results([]monitor.Result{res})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
