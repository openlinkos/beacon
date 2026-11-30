package agent

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A group with its own interval is probed between cycles when it is due, the others with the cycle;
// a failed target comes back after its retry interval.
func TestStepProbesDueGroups(t *testing.T) {
	a, gw, target := newAgent(t)
	gw.targets = `[{"targets":["` + target + `/ok"],"labels":{"module":"http_2xx","service":"fast"},"interval_seconds":20},` +
		`{"targets":["` + target + `/broken"],"labels":{"module":"http_2xx","service":"retry"},"interval_seconds":300,"retry_interval_seconds":30},` +
		`{"targets":["` + target + `/ok"],"labels":{"module":"other","service":"slow"}}]`
	gw.modules = "modules:\n  http_2xx: {prober: http, timeout: 5s, http: {preferred_ip_protocol: ip4}}\n  other: {prober: http, timeout: 5s, http: {preferred_ip_protocol: ip4}}\n"
	if err := a.step(context.Background(), true, false); err != nil {
		t.Fatal(err)
	}
	first := strings.Join(gw.take(), "")
	for _, svc := range []string{"fast", "retry", "slow"} {
		if !strings.Contains(first, `service="`+svc+`"`) {
			t.Fatalf("the first cycle probes %s:\n%s", svc, first)
		}
	}
	base := a.cfg.Now()
	clock := func(d time.Duration) { a.cfg.Now = func() time.Time { return base.Add(d) } }
	clock(25 * time.Second)
	_ = a.step(context.Background(), false, false)
	got := strings.Join(gw.take(), "")
	if !strings.Contains(got, `service="fast"`) || strings.Contains(got, `service="retry"`) || strings.Contains(got, `service="slow"`) {
		t.Fatalf("after 25s only the 20s group:\n%s", got)
	}
	clock(35 * time.Second)
	_ = a.step(context.Background(), false, false)
	got = strings.Join(gw.take(), "")
	if !strings.Contains(got, `service="retry"`) || strings.Contains(got, `service="slow"`) {
		t.Fatalf("after 35s the failed target is retried:\n%s", got)
	}
	if strings.Contains(got, "beacon_probe_build_info") {
		t.Fatal("the agent's own metrics only with the cycle")
	}
	// a module this probe cannot read is skipped, the others are kept
	gw.modules = "modules:\n  http_2xx: {prober: http, timeout: 5s}\n  other: {prober: carrier-pigeon}\n"
	a.refresh(context.Background())
	if a.module("http_2xx") == nil || a.module("other") != nil {
		t.Fatal("lenient modules")
	}
}
