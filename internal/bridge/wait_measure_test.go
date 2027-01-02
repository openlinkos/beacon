package bridge

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// timeToAgent runs a router and a bridge on the real clock, as a running Beacon has them, with a healing rule
// that calls a local address, posts one alert of Beacon's own with the group wait given (nil: the router's)
// and answers how long it took until the call arrived, and what it carried.
func timeToAgent(t *testing.T, groupWait time.Duration, wait *time.Duration, limit time.Duration) (time.Duration, map[string]any) {
	t.Helper()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	hs := newHookServer(t, 202)
	cfg := &config.Config{Language: "en", Location: loc, AckTTL: config.Duration(4 * time.Hour), PublicURL: "https://status.example.com",
		Feishu:     config.Feishu{ChatID: "oc_1", MonthlyBudget: 1000, OnCall: []config.OnCaller{{OpenID: "ou_a", Name: "Alice"}}},
		OnCallByID: map[string]config.OnCaller{"ou_a": {OpenID: "ou_a", Name: "Alice"}},
		Escalation: map[string]config.Policy{"critical": {Channel: "app"}, "warning": {Channel: "app"}, "info": {Channel: "webhook"}},
		Agents:     []config.Agent{webhookAgent(hs.srv.URL+"/hook", false)}}
	st, _ := quick.Store(t)
	fs := &fakeFeishu{}
	cat := &catalog.Catalog{}
	b := New(Deps{Config: cfg, Store: st, AM: &fakeAM{}, Feishu: fs, Pushover: &fakePush{}, Bot: &fakeBot{}, VM: fakeVM{}, Catalog: func() *catalog.Catalog { return cat }})
	fs.count = b.CountFeishuCall
	r := router.New(router.Config{GroupBy: []string{"alertname", "service"}, GroupWait: groupWait, GroupInterval: 2 * time.Minute, ResolveTimeout: 5 * time.Minute}, st, b, nil, nil)
	b.d.AM = r
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	t.Cleanup(func() { stop(); <-done; b.waitWakes(); b.WaitCalls() })

	time.Sleep(1200 * time.Millisecond) // somewhere inside the router's five seconds, as an alert comes
	start := time.Now()
	err := r.Ingest("", []router.Postable{{
		Labels:      map[string]string{"alertname": "CPUHigh", "service": "git-example-com", "severity": "critical", "machine": "web-1", "rule": "ar-cpu"},
		Annotations: map[string]string{"summary": "CPU above 90% on web-1", "expr": "cpu_usage_percent > 90", "for": "15s", "value": "97.5"},
		StartsAt:    start, EndsAt: start.Add(time.Hour), GroupWait: wait}})
	if err != nil {
		t.Fatal(err)
	}
	for end := start.Add(limit); time.Now().Before(end); time.Sleep(time.Millisecond) {
		hs.mu.Lock()
		n := len(hs.bodies)
		hs.mu.Unlock()
		if n > 0 {
			took := time.Since(start)
			var body map[string]any
			hs.mu.Lock()
			_ = json.Unmarshal(hs.bodies[0], &body)
			hs.mu.Unlock()
			return took, body
		}
	}
	t.Fatalf("no call within %s", limit)
	return 0, nil
}

// An alert of Beacon's own that waits for no others of its group reaches the agent at once: not after the
// group wait, nor with the router's next round. Measured on the real clock.
func TestAlertWithoutWaitReachesTheAgentAtOnce(t *testing.T) {
	wait := time.Duration(0)
	took, body := timeToAgent(t, 30*time.Second, &wait, 10*time.Second)
	t.Logf("group wait 0: the call arrived after %s", took.Round(time.Millisecond))
	if took > 2*time.Second {
		t.Errorf("the call took %s", took)
	}
	alert, _ := body["alert"].(map[string]any)
	rule, _ := alert["rule"].(map[string]any)
	machines, _ := alert["machines"].([]any)
	if rule["id"] != "ar-cpu" || rule["expr"] != "cpu_usage_percent > 90" || rule["for"] != "15s" || alert["value"] != "97.5" || len(machines) != 1 || machines[0] != "web-1" {
		t.Errorf("what the call says of the rule: %v, value %v, machines %v", rule, alert["value"], machines)
	}
	var fields []string
	if u, ok := body["untrusted"].(map[string]any); ok {
		for _, f := range u["fields"].([]any) {
			fields = append(fields, f.(string))
		}
	}
	for _, f := range []string{"alert.rule.id", "alert.rule.expr", "alert.rule.for", "alert.value", "alert.machines"} {
		if !slices.Contains(fields, f) {
			t.Errorf("%s is not listed as untrusted: %v", f, fields)
		}
	}
}

// With the group wait of a new installation the same call arrives after it and the router's round. It takes
// half a minute, so it runs only when asked: BEACON_MEASURE_WAIT=1.
func TestAlertWithTheGroupWaitReachesTheAgent(t *testing.T) {
	if os.Getenv("BEACON_MEASURE_WAIT") == "" {
		t.Skip("set BEACON_MEASURE_WAIT=1 to measure the default group wait on the real clock")
	}
	took, _ := timeToAgent(t, 30*time.Second, nil, 50*time.Second)
	t.Logf("group wait 30s: the call arrived after %s", took.Round(time.Millisecond))
	if took < 30*time.Second {
		t.Errorf("the call came before the group wait: %s", took)
	}
}
