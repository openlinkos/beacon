package rules

import (
	"bufio"
	"os"
	"slices"
	"strings"
	"testing"
)

func collectorMetrics(t *testing.T) map[string]bool {
	t.Helper()
	f, err := os.Open("testdata/collector_metrics.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			out[l] = true
		}
	}
	return out
}

// Each built-in rule passes the checks a saved rule passes, and reads only metrics the collector emits,
// each named by its name.
func TestBuiltinMetrics(t *testing.T) {
	emitted := collectorMetrics(t)
	ids := map[string]bool{}
	for _, r := range Builtin() {
		if ids[r.ID] {
			t.Errorf("%s is there twice", r.ID)
		}
		ids[r.ID] = true
		if err := r.Check(); err != nil {
			t.Errorf("%s: %v", r.ID, err)
		}
		if r.Builtin != BuiltinHost || !r.On() || !strings.HasPrefix(r.ID, "host-") || !strings.HasPrefix(r.Name, "Host") {
			t.Errorf("%s: set %q, on %v, name %s", r.ID, r.Builtin, r.On(), r.Name)
		}
		metrics, unnamed, err := Scan(r.Expr)
		if err != nil || unnamed || len(metrics) == 0 {
			t.Errorf("%s: metrics %v, unnamed %v, %v", r.ID, metrics, unnamed, err)
		}
		for _, m := range metrics {
			if !emitted[m] {
				t.Errorf("%s reads %s, which the collector does not emit (testdata/collector_metrics.txt)", r.ID, m)
			}
		}
		if !strings.Contains(r.Summary, "{{ $labels.host }}") {
			t.Errorf("%s: its summary does not name the machine: %s", r.ID, r.Summary)
		}
	}
	if len(ids) < 20 {
		t.Errorf("%d built-in rules", len(ids))
	}
}

// Two thresholds of one alert are two rules of one name, the warning and the critical, so that the
// default inhibit rule (equal alertname and machine) leaves one notification.
func TestBuiltinPairs(t *testing.T) {
	bySeverity := map[string][]string{}
	for _, r := range Builtin() {
		bySeverity[r.Name] = append(bySeverity[r.Name], r.Severity)
	}
	for _, name := range []string{"HostOutOfMemory", "HostOutOfDiskSpace"} {
		got := bySeverity[name]
		slices.Sort(got)
		if !slices.Equal(got, []string{"critical", "warning"}) {
			t.Errorf("%s has the severities %v, want a warning and a critical", name, got)
		}
	}
	for name, sev := range bySeverity {
		if len(sev) > 1 && name != "HostOutOfMemory" && name != "HostOutOfDiskSpace" {
			t.Errorf("%s has %d rules", name, len(sev))
		}
	}
}

func TestInForce(t *testing.T) {
	off := false
	mine := Rule{ID: "host-rebooted", Name: "HostRebooted", Expr: "(time() - node_boot_time_seconds) < 600", Enabled: &off, Builtin: "forged"}
	own := Rule{ID: "my-rule", Name: "Mine", Expr: "up == 0", Builtin: BuiltinHost}
	got := InForce([]Rule{mine, own})
	if len(got) != len(Builtin())+1 || !slices.IsSortedFunc(got, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) }) {
		t.Fatalf("%d rules in force", len(got))
	}
	for _, r := range got {
		switch r.ID {
		case "host-rebooted":
			if r.On() || r.Builtin != BuiltinHost || !strings.Contains(r.Expr, "600") {
				t.Errorf("the changed built-in rule: %+v", r)
			}
		case "my-rule":
			if r.Builtin != "" {
				t.Errorf("a rule of one's own says it is built in: %q", r.Builtin)
			}
		}
	}
}
