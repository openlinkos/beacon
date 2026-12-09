package monitor

import (
	"strings"
	"testing"
)

// TestTailscaleMonitor: a tailscale monitor names a node and the locations whose hosts are in the
// tailnet, and compiles to a module of the seventh protocol with nothing but the prober.
func TestTailscaleMonitor(t *testing.T) {
	m := Monitor{ID: "nas", Type: TypeTailscale, Target: "NAS.tail1234.ts.net.", Locations: []string{"edge-a"}, IPVersion: "ip4",
		Interval: 60, Timeout: 20, Severity: "critical", HTTP: &HTTP{Keyword: "x"}}
	m.Normalize()
	if err := m.Check(Known{}); err != nil {
		t.Fatal(err)
	}
	if m.Target != "nas.tail1234.ts.net" || m.IPVersion != "" || m.HTTP != nil {
		t.Errorf("normalised: %+v", m)
	}
	mod, err := m.Module()
	if err != nil || mod.Prober != "tailscale" || mod.Protocol() != 7 {
		t.Fatalf("module: %+v %v", mod, err)
	}
	for want, bad := range map[string]Monitor{
		"locations: name the probe locations, or the regions": {ID: "a", Type: TypeTailscale, Target: "nas"},
		"target: the node's Tailscale address":                {ID: "a", Type: TypeTailscale, Target: "-nas", Regions: []string{"overseas"}},
	} {
		bad.Interval, bad.Timeout, bad.Severity = 60, 20, "critical"
		bad.Normalize()
		if err := bad.Check(Known{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	by := Monitor{ID: "b", Type: TypeTailscale, Target: "100.101.102.103", Regions: []string{"overseas"}, Interval: 60, Timeout: 20, Severity: "critical"}
	by.Normalize()
	if err := by.Check(Known{}); err != nil {
		t.Errorf("by address, from a region: %v", err)
	}
}
