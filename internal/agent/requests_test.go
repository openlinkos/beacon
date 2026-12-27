package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// lockedBuffer takes log lines from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// quick shortens the poller's waits for a test and restores them after.
func quick(t *testing.T) {
	t.Helper()
	retry, missing, backoff := pollRetry, pollMissing, pollBackoff
	pollRetry, pollMissing, pollBackoff = 10*time.Millisecond, 60*time.Millisecond, []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}
	t.Cleanup(func() { pollRetry, pollMissing, pollBackoff = retry, missing, backoff })
}

// start runs the agent (its cycle once an hour) until the test ends, with its log in a buffer.
func start(t *testing.T, a *Agent) (*lockedBuffer, func()) {
	t.Helper()
	logs := &lockedBuffer{}
	a.cfg.Log = slog.New(slog.NewTextHandler(logs, nil))
	a.cfg.Interval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return logs, stop
}

func (g *gateway) polled() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.polls
}

func (g *gateway) answer(id string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.answers[id]
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServesRequestsAndPostsResults(t *testing.T) {
	quick(t)
	a, gw, target := newAgent(t)
	gw.requests = make(chan string, 1)
	logs, stop := start(t, a)
	const id = "0123456789abcdef"
	gw.requests <- `[{"id":"` + id + `","groups":[{"targets":["` + target + `/broken"],"labels":{"module":"http_2xx","service":"web","severity":"critical"}}]}]`
	waitFor(t, "the answer", func() bool { return gw.answer(id) != "" })
	var ans targets.Answer
	if err := json.Unmarshal([]byte(gw.answer(id)), &ans); err != nil || len(ans.Results) != 1 {
		t.Fatalf("answer %s: %v", gw.answer(id), err)
	}
	r := ans.Results[0]
	if r.Target != target+"/broken" || r.Module != "http_2xx" || r.Success || r.Reason != "http_status" || r.HTTPStatus != 502 || r.Attempts != 1 || r.DurationSeconds < 0 {
		t.Fatalf("result %+v", r)
	}
	// the samples are pushed as the cycle's, with the same names and labels, besides the cycle's own push
	var pushes []string
	waitFor(t, "two pushes", func() bool { pushes = append(pushes, gw.take()...); return len(pushes) >= 2 })
	var onDemand string
	for _, p := range pushes {
		if !strings.Contains(p, "beacon_probe_targets") { // the cycle's push has the agent's own series
			onDemand = p
		}
	}
	for _, want := range []string{
		`probe_success{instance="` + target + `/broken",job="probe",module="http_2xx",service="web",severity="critical"} 0 `,
		`probe_failure_info{instance="` + target + `/broken",job="probe",module="http_2xx",service="web",severity="critical",reason="http_status"} 1 `,
		`probe_http_status_code{instance="` + target + `/broken",job="probe",module="http_2xx",service="web",severity="critical"} 502 `,
		`beacon_probe_attempts{instance="` + target + `/broken",job="probe",module="http_2xx",service="web",severity="critical"} 1 `,
	} {
		if !strings.Contains(onDemand, want) {
			t.Errorf("missing %q in\n%s", want, onDemand)
		}
	}
	if strings.Contains(onDemand, target+"/ok") || strings.Contains(onDemand, "node_load1") {
		t.Errorf("only the requested target, no host metrics:\n%s", onDemand)
	}
	stop()
	if !strings.Contains(logs.String(), "probed on request") || strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("log:\n%s", logs.String())
	}
}

// A monitor added since the last cycle has a module the agent has not read: a check of it on request reads
// the modules first, and does not say that its settings are wrong.
func TestARequestForANewMonitorReadsItsModule(t *testing.T) {
	quick(t)
	a, gw, target := newAgent(t)
	gw.requests = make(chan string, 1)
	logs, stop := start(t, a)
	waitFor(t, "the first cycle", func() bool { return a.ready() && gw.polled() > 0 })
	gw.mu.Lock()
	gw.modules = "modules:\n  monitor-shop:\n    prober: http\n    timeout: 5s\n    http: {preferred_ip_protocol: ip4}\n"
	gw.mu.Unlock()
	const id = "0123456789abcdef"
	gw.requests <- `[{"id":"` + id + `","groups":[{"targets":["` + target + `/ok"],"labels":{"module":"monitor-shop","service":"shop","severity":"critical"}}]}]`
	waitFor(t, "the answer", func() bool { return gw.answer(id) != "" })
	var ans targets.Answer
	if err := json.Unmarshal([]byte(gw.answer(id)), &ans); err != nil || len(ans.Results) != 1 || !ans.Results[0].Success {
		t.Errorf("answer %s: %v", gw.answer(id), err)
	}
	stop()
	if strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("log:\n%s", logs.String())
	}
}

// What a failed check saw goes with its answer, and with its samples only to a gateway that asks for it:
// an older one would store what a server said.
func TestWhatACheckSawGoesToWhoAsks(t *testing.T) {
	a, gw, _ := newAgent(t)
	gw.modules = "modules:\n  json:\n    prober: http\n    timeout: 5s\n    http: {preferred_ip_protocol: ip4, json_query: {path: status, value: ok}}\n"
	body := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"status":"say \"no\""}`) }))
	t.Cleanup(body.Close)
	gw.targets = `[{"targets":["` + body.URL + `"],"labels":{"module":"json","service":"web"}}]`
	push := func() string {
		if err := a.step(context.Background(), true, false); err != nil {
			t.Fatal(err)
		}
		return strings.Join(gw.take(), "")
	}
	if got := push(); !strings.Contains(got, `reason="json_query"`) || strings.Contains(got, targets.SeenMetric) {
		t.Errorf("to a gateway that does not ask:\n%s", got)
	}
	gw.settings = `{"location":"edge-1","seen":true}`
	next := a.cfg.Now().Add(time.Minute)
	a.cfg.Now = func() time.Time { return next }
	if got := push(); !strings.Contains(got, targets.SeenMetric+`{instance="`+body.URL+`",job="probe",module="json",service="web",seen="say \"no\""} 1 `) {
		t.Errorf("to one that asks:\n%s", got)
	}
	if r := toResult(job{target: "x"}, probe.Result{Reason: "json_query", Seen: "no"}, 1); r.Seen != "no" {
		t.Errorf("the answer to a request: %+v", r)
	}
}

func requestBody(id, target string) string {
	return fmt.Sprintf(`[{"id":%q,"groups":[{"targets":[%q],"labels":{"module":"http_2xx","service":"web"}}]}]`, id, target)
}

func TestRedeliveredRequestDoesNotStartAnotherProbe(t *testing.T) {
	quick(t)
	a, gw, target := newAgent(t)
	gw.requests = make(chan string, 3)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(slow.Close)
	_, stop := start(t, a)

	const id, other = "0123456789abcdef", "fedcba9876543210"
	gw.requests <- requestBody(id, slow.URL)
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("first on-demand probe did not start")
	}
	gw.requests <- requestBody(id, slow.URL)
	gw.requests <- requestBody(other, target+"/ok")
	waitFor(t, "another request while the first is still running", func() bool { return gw.answer(other) != "" })
	close(release)
	waitFor(t, "the first answer", func() bool { return gw.answer(id) != "" })
	stop()
	if n := calls.Load(); n != 1 {
		t.Fatalf("one on-demand request ran %d HTTP probes", n)
	}
}

func TestRequestCanBeRetriedAfterAnswerFails(t *testing.T) {
	quick(t)
	a, gw, target := newAgent(t)
	gw.requests = make(chan string, 2)
	gw.answerStatus = http.StatusServiceUnavailable
	logs, _ := start(t, a)
	const id = "0123456789abcdef"
	payload := requestBody(id, target+"/ok")
	gw.requests <- payload
	waitFor(t, "the attempt with a failed answer", func() bool {
		return strings.Contains(logs.String(), "cannot post the results of a request") &&
			strings.Contains(logs.String(), "probed on request")
	})
	gw.mu.Lock()
	gw.answerStatus = 0
	gw.mu.Unlock()
	// A poll that began before the previous run ended may still carry its pending request.
	gw.requests <- payload
	gw.requests <- payload
	waitFor(t, "the answer on redelivery", func() bool { return gw.answer(id) != "" })
}

// Against a gateway without the route (404) the agent says so once and asks again after pollMissing.
func TestOldGatewayIsAskedAgainLater(t *testing.T) {
	quick(t)
	a, gw, _ := newAgent(t)
	began := time.Now()
	logs, stop := start(t, a)
	waitFor(t, "a third poll", func() bool { return gw.polled() >= 3 })
	stop()
	if n, elapsed := gw.polled(), time.Since(began); n > 1+int(elapsed/pollMissing) {
		t.Errorf("polls in %v with a pause of %v: %d", elapsed, pollMissing, n)
	}
	if n := strings.Count(logs.String(), "no probing on demand"); n != 1 {
		t.Errorf("said %d times:\n%s", n, logs.String())
	}
}

// Other errors back off.
func TestPollBacksOffOnErrors(t *testing.T) {
	quick(t)
	a, gw, _ := newAgent(t)
	gw.requestsStatus = 500
	logs, stop := start(t, a)
	began := time.Now()
	waitFor(t, "a second poll", func() bool { return gw.polled() >= 2 }) // a slow runner may take longer than 200ms
	time.Sleep(time.Until(began.Add(200 * time.Millisecond)))
	stop()
	// With 20ms then 40ms of backoff, at most about one poll in each 20ms; without it, one in each 10ms.
	elapsed := time.Since(began)
	if n := gw.polled(); n < 2 || n > 3+int(elapsed/(20*time.Millisecond)) {
		t.Errorf("polls in %v with 20ms then 40ms backoff: %d", elapsed, n)
	}
	if n := strings.Count(logs.String(), "cannot poll the gateway"); n != 1 {
		t.Errorf("warned %d times:\n%s", n, logs.String())
	}
}

// TestDrillOnRequestReportsItsReceipt: checking the drill on request is the rehearsal's too, so the
// receipt is reported, before the samples, as the cycle does.
func TestDrillOnRequestReportsItsReceipt(t *testing.T) {
	quick(t)
	drill := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(exercise.SampleHeader) == "" {
			w.WriteHeader(http.StatusServiceUnavailable) // no challenge: no receipt
			return
		}
		w.Header().Set(exercise.ReceiptHeader, "receipt-on-request")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(drill.Close)
	gw := &gateway{
		targets:  `[]`,
		settings: `{"location":"edge-a-cn1","exercise":{"target":"` + drill.URL + `/drill","module":"http_2xx","challenge":"tok"}}`,
		requests: make(chan string, 1),
	}
	srv := gw.server(t, drill.URL)
	a := New(Config{Gateway: srv.URL + "/", Token: "lbt_test", StateDir: t.TempDir()})
	_, stop := start(t, a)
	defer stop()
	waitFor(t, "the settings", func() bool { a.mu.RLock(); defer a.mu.RUnlock(); return a.settings.Exercise != nil })
	const id = "0123456789abcdee"
	gw.requests <- `[{"id":"` + id + `","groups":[{"targets":["` + drill.URL + `/drill"],"labels":{"module":"http_2xx","service":"drill","severity":"critical"}}]}]`
	waitFor(t, "the answer", func() bool { return gw.answer(id) != "" })
	waitFor(t, "the receipt and the push", func() bool {
		gw.mu.Lock()
		defer gw.mu.Unlock()
		return slices.Contains(gw.order, "observation") && slices.Contains(gw.order, "push-drill")
	})
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if slices.Index(gw.order, "observation") > slices.Index(gw.order, "push-drill") {
		t.Fatalf("the receipt went after the samples: %v", gw.order)
	}
}
