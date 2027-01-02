package rules

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": 0, "0": 0, "0s": 0, "30s": 30 * time.Second, "5m": 5 * time.Minute, "1h30m": 90 * time.Minute, "1d": 24 * time.Hour,
		"2w": 14 * 24 * time.Hour, "1y": 365 * 24 * time.Hour, "500ms": 500 * time.Millisecond, "1m30s500ms": 90*time.Second + 500*time.Millisecond,
	} {
		d, err := ParseDuration(in)
		if err != nil || d.D() != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %v", in, d.D(), err, want)
		}
	}
	for _, in := range []string{"5", "m", "5x", "1.5h", "-5m", "5m ", "5 m", "99999999999999999999s", "300000y"} {
		if strings.TrimSpace(in) != in {
			continue // trimmed before it is read
		}
		if d, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) = %v, want an error", in, d)
		}
	}
	for d, want := range map[time.Duration]string{0: "0s", 90 * time.Second: "1m30s", 36 * time.Hour: "1d12h", 15 * time.Second: "15s", 1500 * time.Millisecond: "1s500ms"} {
		if got := Duration(d).String(); got != want {
			t.Errorf("%v is written %q, want %q", d, got, want)
		}
		back, err := ParseDuration(Duration(d).String())
		if err != nil || back.D() != d {
			t.Errorf("%v does not read back: %v, %v", d, back, err)
		}
	}
	var r Rule
	if err := json.Unmarshal([]byte(`{"id":"a","for":"5m","interval":"30s"}`), &r); err != nil || r.For.D() != 5*time.Minute || r.Interval.D() != 30*time.Second {
		t.Fatalf("a rule's durations from JSON: %+v, %v", r, err)
	}
	if err := json.Unmarshal([]byte(`{"for":300}`), &r); err == nil {
		t.Error("a number was taken for a duration")
	}
	b, _ := json.Marshal(Rule{ID: "a", For: Duration(5 * time.Minute)})
	if !strings.Contains(string(b), `"for":"5m"`) || strings.Contains(string(b), "keep_firing_for") {
		t.Errorf("a rule as JSON: %s", b)
	}
}

func TestNormalize(t *testing.T) {
	r := Rule{ID: " cpu ", Name: " HostHighCpu ", Expr: " up == 0 ", Machines: []string{"b", "a", "b", " "}, NoData: &NoData{},
		Effective: &Effective{Days: []int{6, 0, 6}}}
	r.Normalize()
	if r.ID != "cpu" || r.Name != "HostHighCpu" || r.Expr != "up == 0" || !r.On() || r.Interval.D() != 15*time.Second || r.Severity != "warning" ||
		r.Summary != "HostHighCpu" || !slices.Equal(r.Machines, []string{"a", "b"}) || r.NoData.Severity != "warning" || r.NoData.After.D() != 5*time.Minute ||
		!slices.Equal(r.Effective.Days, []int{0, 6}) || r.Effective.TimeZone != "UTC" {
		t.Fatalf("normalised: %+v %+v %+v", r, r.NoData, r.Effective)
	}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	all := Rule{ID: "a", Name: "A", Expr: "up", Effective: &Effective{Days: []int{0, 1, 2, 3, 4, 5, 6}}}
	all.Normalize()
	if all.Effective != nil {
		t.Errorf("every day, all day is no effective time: %+v", all.Effective)
	}
}

func TestCheck(t *testing.T) {
	ok := func() Rule {
		return Rule{ID: "cpu", Name: "HostHighCpu", Expr: "node_load1 > 4"}
	}
	for name, c := range map[string]struct {
		change func(*Rule)
		want   string
	}{
		"id":                  {func(r *Rule) { r.ID = "Has Space" }, "id"},
		"no name":             {func(r *Rule) { r.Name = "" }, "name"},
		"name of two lines":   {func(r *Rule) { r.Name = "a\nb" }, "name"},
		"no expression":       {func(r *Rule) { r.Expr = "" }, "expr"},
		"open bracket":        {func(r *Rule) { r.Expr = "sum(rate(x[5m])" }, "does not close"},
		"open string":         {func(r *Rule) { r.Expr = `x{a="b} > 1` }, "does not close"},
		"interval too short":  {func(r *Rule) { r.Interval = Duration(time.Second) }, "interval"},
		"interval too long":   {func(r *Rule) { r.Interval = Duration(2 * time.Hour) }, "interval"},
		"for too long":        {func(r *Rule) { r.For = Duration(31 * 24 * time.Hour) }, "for"},
		"severity":            {func(r *Rule) { r.Severity = "page" }, "severity"},
		"severity none":       {func(r *Rule) { r.Severity = "none" }, "severity"},
		"own label":           {func(r *Rule) { r.Labels = map[string]string{"alertname": "x"} }, "Beacon sets it itself"},
		"own label, case":     {func(r *Rule) { r.Labels = map[string]string{"Severity": "x"} }, "Beacon sets it itself"},
		"the rule label":      {func(r *Rule) { r.Labels = map[string]string{"rule": "other"} }, "Beacon sets it itself"},
		"the sender label":    {func(r *Rule) { r.Labels = map[string]string{"sender": "ci"} }, "Beacon sets it itself"},
		"label name":          {func(r *Rule) { r.Labels = map[string]string{"a-b": "x"} }, "label"},
		"reserved label name": {func(r *Rule) { r.Labels = map[string]string{"__name__": "x"} }, "label"},
		"label template":      {func(r *Rule) { r.Labels = map[string]string{"a": "{{ .ExternalURL }}"} }, "not known here"},
		"summary template":    {func(r *Rule) { r.Summary = "{{ range . }}" }, "summary"},
		"machine":             {func(r *Rule) { r.Machines = []string{"Web 1"} }, "machine"},
		"days":                {func(r *Rule) { r.Effective = &Effective{Days: []int{7}} }, "days"},
		"from alone":          {func(r *Rule) { r.Effective = &Effective{From: "09:00"} }, "both from and to"},
		"clock":               {func(r *Rule) { r.Effective = &Effective{From: "9:00", To: "25:00"} }, "HH:MM"},
		"same clock":          {func(r *Rule) { r.Effective = &Effective{From: "09:00", To: "09:00"} }, "same time"},
		"time zone":           {func(r *Rule) { r.Effective = &Effective{Days: []int{1}, TimeZone: "Mars/Olympus"} }, "IANA"},
		"no-data severity":    {func(r *Rule) { r.NoData = &NoData{Severity: "none"} }, "no_data.severity"},
		"no-data too soon":    {func(r *Rule) { r.NoData = &NoData{After: Duration(time.Second)} }, "no_data.after"},
		"no-data, no metric":  {func(r *Rule) { r.Expr, r.NoData = "vector(1) > 0", &NoData{} }, "must name every metric"},
		"no-data, by regex":   {func(r *Rule) { r.Expr, r.NoData = `{__name__=~"node_.*"} > 0`, &NoData{} }, "must name every metric"},
	} {
		r := ok()
		c.change(&r)
		r.Normalize()
		err := r.Check()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error that says %q", name, err, c.want)
		}
	}
	r := ok()
	r.Normalize()
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	// everything wrong is told at once
	bad := Rule{ID: "X", Name: "", Expr: "(", Severity: "loud"}
	bad.Normalize()
	if err := bad.Check(); err == nil || strings.Count(err.Error(), "\n") < 3 {
		t.Errorf("want every problem on a line of its own: %v", err)
	}
}

func TestScan(t *testing.T) {
	for expr, want := range map[string][]string{
		`node_load1 > 4`: {"node_load1"},
		`sum without (mode) (avg without (cpu) (rate(node_cpu_seconds_total{mode!~"idle|iowait"}[2m]))) * 100 > 90`: {"node_cpu_seconds_total"},
		`node_load1 / count without (cpu, mode) (node_cpu_seconds_total{mode="idle"}) > 2`:                          {"node_load1", "node_cpu_seconds_total"},
		`(a / b < 0.10) and on (host, device, mountpoint) c == 0`:                                                   {"a", "b", "c"},
		`predict_linear(avail{fstype!~"^(fuse.*|tmpfs)"}[3h], 86400) <= 0 and avail > 0`:                            {"avail"},
		`(time() - node_boot_time_seconds) < 180`:                                                                   {"node_boot_time_seconds"},
		`x offset 5m > bool 1 or y unless z`:                                                                        {"x", "y", "z"},
		`max_over_time(rate(http_requests_total[5m])[1h:30s]) > 1e3`:                                                {"http_requests_total"},
		`{__name__="up", job="x"} == 0`:                                                                             {"up"},
		`sum(rate(a[5m])) by (host) / ignoring(mode) group_left(version) b`:                                         {"a", "b"},
		`job:request_errors:rate5m > 0.1`:                                                                           {"job:request_errors:rate5m"},
		"x > 1 # a comment with (brackets\n and y < 2":                                                              {"x", "y"},
		`label_replace(up{a="}{)("}, "b", "$1", "a", "(.*)") == 1`:                                                  {"up"},
		`vector(1)`: nil,
	} {
		got, unnamed, err := Scan(expr)
		if err != nil || unnamed || !slices.Equal(got, want) {
			t.Errorf("Scan(%s) = %v, unnamed %v, %v; want %v", expr, got, unnamed, err, want)
		}
	}
	for _, expr := range []string{`{job="x"} == 0`, `{__name__=~"node_.*"}`} {
		if _, unnamed, err := Scan(expr); err != nil || !unnamed {
			t.Errorf("Scan(%s): unnamed %v, %v; its selector names no metric by name", expr, unnamed, err)
		}
	}
	for _, expr := range []string{"sum(", "x[5m", "x{a=\"b\"", "x)", `x{a="b}`, "a ] b"} {
		if _, _, err := Scan(expr); err == nil {
			t.Errorf("Scan(%s): no error", expr)
		}
	}
}

func TestExpand(t *testing.T) {
	labels := map[string]string{"host": "web-1", "mountpoint": "/data", "n": "1536"}
	for tmpl, want := range map[string]string{
		"plain":              "plain",
		"{{ $labels.host }}": "web-1",
		"{{$labels.host}}:{{ .Labels.mountpoint }}": "web-1:/data",
		"{{ $labels.missing }}|":                    "|",
		"{{ $value }}":                              "0.12345",
		"{{ .Value }}":                              "0.12345",
		`{{ printf "%.2f" $value }}`:                "0.12",
		`{{ $value | printf "%.1f%%" }}`:            "0.1%",
		"{{ $value | humanizePercentage }}":         "12.35%",
		"{{ humanizePercentage $value }}":           "12.35%",
		"{{ $labels.n | humanize1024 }}":            "1.5ki",
		"{{ $labels.n | humanize }}":                "1.536k",
		"{{ $labels.n | humanizeDuration }}":        "25m 36s",
		"{{ $labels.host | toUpper }}":              "WEB-1",
		`{{ $labels.host | printf "%q" }}`:          `"web-1"`,
		"{{ $labels.host | humanize }}":             "web-1",
		"a {{- $labels.host -}} b":                  "aweb-1b",
		`{{ $labels.host }} is at {{ $value | humanizePercentage }} of "{{ $labels.mountpoint }}"`: `web-1 is at 12.35% of "/data"`,
	} {
		if err := CheckTemplate(tmpl); err != nil {
			t.Errorf("CheckTemplate(%s): %v", tmpl, err)
		}
		if got := Expand(tmpl, labels, 0.12345); got != want {
			t.Errorf("Expand(%s) = %q, want %q", tmpl, got, want)
		}
	}
}

// A template reads the labels and the value of its series, and nothing else: what text/template and
// Prometheus' functions would reach is refused when the rule is saved.
func TestTemplateReachesNothingElse(t *testing.T) {
	for _, tmpl := range []string{
		"{{ . }}", "{{ $labels }}", "{{ .ExternalURL }}", "{{ $externalLabels.cluster }}", "{{ .Labels }}",
		`{{ query "up" }}`, `{{ range query "up" }}{{ .Value }}{{ end }}`, "{{ if $value }}x{{ end }}", "{{ end }}",
		`{{ template "x" }}`, `{{ define "x" }}{{ end }}`, `{{ with $labels }}{{ end }}`, "{{ $x := $value }}",
		`{{ env "HOME" }}`, `{{ call .F }}`, `{{ index $labels "host" }}`, `{{ printf "%s %s" $value }}`, `{{ printf "%999999999d" $value }}`,
		`{{ printf "%[2]d" $value }}`, `{{ printf "%*d" $value }}`, `{{ printf $labels.host $value }}`, "{{ $value | safeHtml }}",
		"{{ $value | humanize 3 }}", "{{ $labels.host.x }}", "{{ $labels. }}", "{{ $value", "{{ }}", `{{ "a" }}`, "{{ args 1 }}",
		`{{ $value | printf "%d" | printf "%s" | reReplaceAll "a" "b" }}`, "{{ pathPrefix }}", `{{ strvalue }}`, "{{ $labels.host | first }}",
	} {
		if err := CheckTemplate(tmpl); err == nil {
			t.Errorf("CheckTemplate(%s): no error", tmpl)
		}
		// and were one kept all the same, it is left as text
		if got := Expand(tmpl, map[string]string{"host": "h"}, 1); got != tmpl {
			t.Errorf("Expand(%s) = %q: a template that is refused is not run", tmpl, got)
		}
	}
}
