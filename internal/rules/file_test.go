package rules

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const ruleFile = `
groups:
  - name: host
    interval: 30s
    limit: 10
    rules:
      - alert: HostOutOfMemory
        expr: node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < .10
        for: 2m
        labels:
          severity: warning
          team: ops
        annotations:
          summary: Host out of memory (instance {{ $labels.instance }})
          description: "Node memory is filling up (< 10% left)\n  VALUE = {{ $value }}"
          runbook_url: https://example.com/runbook
      - alert: HostOutOfMemory
        expr: node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < .05
        for: 2m
        keep_firing_for: 5m
        labels: {severity: critical}
  - name: other
    rules:
      - alert: Instance Down!
        expr: up == 0
        labels: {severity: page}
        annotations: {message: "{{ $labels.job }} is down"}
`

func TestParseFile(t *testing.T) {
	rs, warnings, err := ParseFile([]byte(ruleFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 {
		t.Fatalf("%d rules", len(rs))
	}
	ids := []string{rs[0].ID, rs[1].ID, rs[2].ID}
	if !slices.Equal(ids, []string{"host-out-of-memory-warning", "host-out-of-memory-critical", "instance-down"}) {
		t.Errorf("ids %v", ids)
	}
	a := rs[0]
	if a.Name != "HostOutOfMemory" || a.For.D() != 2*time.Minute || a.Interval.D() != 30*time.Second || a.Severity != "warning" ||
		a.Labels["team"] != "ops" || len(a.Labels) != 1 || !strings.HasPrefix(a.Summary, "Host out of memory") || !strings.Contains(a.Description, "VALUE = {{ $value }}") {
		t.Errorf("the first rule: %+v", a)
	}
	if rs[1].KeepFiringFor.D() != 5*time.Minute || rs[1].Severity != "critical" || rs[1].Summary != "HostOutOfMemory" {
		t.Errorf("the second rule: %+v", rs[1])
	}
	if rs[2].Interval.D() != DefaultInterval || rs[2].Severity != "warning" || rs[2].Description != "{{ $labels.job }} is down" {
		t.Errorf("the third rule: %+v", rs[2])
	}
	// what the file says and a rule here does not keep is said, not dropped in silence
	for _, want := range []string{"host: limit is not kept", "runbook_url is not kept", `the severity "page" became warning`} {
		if !slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, want) }) {
			t.Errorf("no warning that says %q in %q", want, warnings)
		}
	}
}

func TestParseFileRefuses(t *testing.T) {
	for name, c := range map[string]struct{ file, want string }{
		"a recording rule": {`
groups:
  - name: g
    rules:
      - record: job:up:sum
        expr: sum by (job) (up)
      - alert: Down
        expr: job:up:sum == 0
`, "job:up:sum is a recording rule, and Beacon evaluates alerting rules only"},
		"no groups":     {"rules: []\n", "no groups"},
		"not YAML":      {"groups: [\n", "not YAML"},
		"no name":       {"groups: [{name: g, rules: [{expr: up}]}]\n", "no alert name"},
		"no expression": {"groups: [{name: g, rules: [{alert: A}]}]\n", "expr"},
		"a bad for":     {"groups: [{name: g, rules: [{alert: A, expr: up, for: soon}]}]\n", "for:"},
		"a template of Prometheus' that reads more than the series": {
			"groups: [{name: g, rules: [{alert: A, expr: up, annotations: {summary: '{{ $externalLabels.cluster }}'}}]}]\n", "not known here"},
		"a label Beacon sets": {"groups: [{name: g, rules: [{alert: A, expr: up, labels: {alertname: B}}]}]\n", "Beacon sets it itself"},
		"no rules":            {"groups: [{name: g, rules: []}]\n", "no rules"},
	} {
		rs, _, err := ParseFile([]byte(c.file))
		if !errors.Is(err, ErrFile) || !strings.Contains(err.Error(), c.want) || rs != nil {
			t.Errorf("%s: %v (%d rules), want an error that says %q", name, err, len(rs), c.want)
		}
	}
	// one recording rule refuses the whole file: nothing of it is imported
	if rs, _, err := ParseFile([]byte("groups: [{name: g, rules: [{alert: A, expr: up}, {record: 'a:b', expr: up}]}]\n")); err == nil || rs != nil {
		t.Errorf("a file with a recording rule gave %d rules, %v", len(rs), err)
	}
}

// What is exported reads back as the same rules, but for what the format has no place for.
func TestExportFileReadsBack(t *testing.T) {
	var in []Rule
	for _, r := range Builtin() {
		r.Builtin = ""
		in = append(in, r)
	}
	off := false
	in = append(in,
		Rule{ID: "narrow", Name: "Narrow", Expr: "up == 0", Machines: []string{"web-1"}, NotifyAtOnce: true, Interval: Duration(5 * time.Second),
			Effective: &Effective{From: "09:00", To: "18:00"}, NoData: &NoData{}, Labels: map[string]string{"team": "ops"}, KeepFiringFor: Duration(time.Minute)},
		Rule{ID: "off", Name: "Off", Expr: "up == 0", Enabled: &off})
	for i := range in {
		in[i].Normalize()
	}
	data, err := ExportFile(in)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{"# narrow (Narrow) is without the machines it is narrowed to, its effective time, its no-data alert, notifying at once",
		"# off (Off) is switched off and left out", "name: beacon-5s", "interval: 15s", "keep_firing_for: 1m"} {
		if !strings.Contains(text, want) {
			t.Errorf("the export does not say %q", want)
		}
	}
	back, warnings, err := ParseFile(data)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("the export does not read back: %v, warnings %v", err, warnings)
	}
	if len(back) != len(in)-1 {
		t.Fatalf("%d rules back of %d exported", len(back), len(in)-1)
	}
	type key struct{ name, severity string }
	want := map[key]Rule{}
	for _, r := range in {
		if r.On() {
			want[key{r.Name, r.Severity}] = r
		}
	}
	for _, r := range back {
		w, ok := want[key{r.Name, r.Severity}]
		if !ok {
			t.Errorf("%s (%s) came back and was never exported", r.Name, r.Severity)
			continue
		}
		if r.Expr != w.Expr || r.For != w.For || r.KeepFiringFor != w.KeepFiringFor || r.Interval != w.Interval || r.Summary != w.Summary ||
			r.Description != w.Description || r.Labels["team"] != w.Labels["team"] {
			t.Errorf("%s came back as %+v, exported as %+v", r.Name, r, w)
		}
	}
}
