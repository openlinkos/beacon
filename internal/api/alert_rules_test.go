package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vm"
)

// ruleBench is the API with an evaluator whose metrics a test sets.
type ruleBench struct {
	mu     sync.Mutex
	series map[string][]vm.Sample
	err    error
	posted []router.Postable
	eval   *rules.Evaluator
	cfg    *configdb.Service
}

func (b *ruleBench) set(expr string, err error, samples ...vm.Sample) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.series[expr], b.err = samples, err
}

func setupRules(t *testing.T) (*testutil.Env, client, *ruleBench) {
	t.Helper()
	e := testutil.New(t)
	b := &ruleBench{series: map[string][]vm.Sample{}}
	b.cfg = configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	b.eval = rules.New(rules.Deps{Rules: b.cfg.AlertRules, Store: e.Store,
		Query: func(_ context.Context, expr string, _ time.Time, _ []string) ([]vm.Sample, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if strings.Contains(expr, "((") {
				return nil, &vm.Error{Status: 422, Type: "422", Message: `cannot parse "` + expr + `"`}
			}
			return b.series[expr], b.err
		},
		Post: func(_ string, alerts []router.Postable) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.posted = append(b.posted, alerts...)
			return nil
		}})
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Config: b.cfg, Rules: b.eval}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return e, client{t, srv}, b
}

func at(out map[string]any, path ...string) any {
	var v any = out
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func TestAlertRules(t *testing.T) {
	t.Parallel()
	e, c, b := setupRules(t)
	writer, reader, other := e.Token(t, "writer", "config:write"), e.Token(t, "reader", "status:read"), e.Token(t, "other", "alerts:write")

	// the built-in rules are in force from the start, and nothing is stored
	code, out := c.do("GET", "/api/v1/alert-rules", reader, "")
	list, _ := out["rules"].([]any)
	if code != 200 || len(list) != len(rules.Builtin()) || at(out, "counts", "rules") != float64(len(list)) {
		t.Fatalf("the rules at the start: %d, %d rules, %v", code, len(list), out["counts"])
	}
	first := list[0].(map[string]any)
	if first["builtin"] != "host" || first["changed"] != false || at(first, "status", "health") != "waiting" {
		t.Errorf("a built-in rule: %v", first)
	}
	if code, out = c.do("GET", "/api/v1/alert-rules", other, ""); code != 403 {
		t.Errorf("without the scope: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules", reader, `{"name":"X","expr":"up == 0"}`); code != 403 {
		t.Errorf("a reader added a rule: %d %v", code, out)
	}

	// add one: the id comes from the name
	code, out = c.do("POST", "/api/v1/alert-rules?note=why", writer, `{"name":"Disk Nearly Full","expr":"disk_free < 10","for":"1m","severity":"critical",
		"summary":"Disk of {{ $labels.host }} is at {{ $value }}","machines":["web-1"],"notify_at_once":true,"effective":{"from":"00:00","to":"23:59"}}`)
	if code != 201 || at(out, "rule", "id") != "disk-nearly-full" || at(out, "rule", "interval") != "15s" || at(out, "rule", "changed") != true ||
		at(out, "change", "note") != "why" || out["version"] == float64(0) {
		t.Fatalf("a rule added: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules", writer, `{"id":"disk-nearly-full","name":"Other","expr":"up"}`); code != 409 || out["code"] != "config.conflict" {
		t.Errorf("an id in use: %d %v", code, out)
	}
	// the same name again gets the next id
	if code, out = c.do("POST", "/api/v1/alert-rules", writer, `{"name":"Disk Nearly Full","expr":"disk_free < 5"}`); code != 201 || at(out, "rule", "id") != "disk-nearly-full-2" {
		t.Errorf("the same name again: %d %v", code, at(out, "rule", "id"))
	}

	// what fails is said, all of it
	for body, want := range map[string]string{
		`{"name":"X","expr":"up","interval":"1s"}`:                        "config.invalid",
		`{"name":"X","expr":"up","labels":{"alertname":"Y"}}`:             "config.invalid",
		`{"name":"X","expr":"up","summary":"{{ .ExternalURL }}"}`:         "config.invalid",
		`{"name":"X","expr":"sum((up"}`:                                   "config.invalid", // the brackets, before VictoriaMetrics is asked
		`{"name":"X","expr":"up","for":"soon"}`:                           "bad_input",
		`{"name":"X","expr":"up","unknown":1}`:                            "bad_input",
		`{"id":"test","name":"X","expr":"up"}`:                            "bad_input",
		`{"id":"Bad Id","name":"X","expr":"up"}`:                          "config.invalid",
		`{"name":"X","expr":"up","no_data":{},"machines":["Not A Name"]}`: "config.invalid",
	} {
		if code, out = c.do("POST", "/api/v1/alert-rules", writer, body); code < 400 || out["code"] != want {
			t.Errorf("%s: %d %v, want %s", body, code, out, want)
		}
	}
	// VictoriaMetrics refuses the expression: the rule is not kept
	if code, out = c.do("POST", "/api/v1/alert-rules", writer, `{"name":"Refused","expr":"up + ((1))"}`); code != 422 || out["code"] != "alert_rule.expression" {
		t.Errorf("a refused expression: %d %v", code, out)
	}
	if code, _ = c.do("GET", "/api/v1/alert-rules/refused", reader, ""); code != 404 {
		t.Errorf("the refused rule was kept: %d", code)
	}
	// VictoriaMetrics cannot be reached: the rule is kept, with a warning
	b.set("later > 1", context.DeadlineExceeded)
	code, out = c.do("POST", "/api/v1/alert-rules", writer, `{"name":"Later","expr":"later > 1"}`)
	if w, _ := out["warnings"].([]any); code != 201 || len(w) != 1 || !strings.Contains(w[0].(string), "was not evaluated") {
		t.Errorf("a rule added while the metrics store is away: %d %v", code, out)
	}
	b.set("later > 1", nil)

	// read it, with its alerts
	b.set("disk_free < 10", nil, vm.Sample{Labels: map[string]string{"host": "web-1", "mountpoint": "/"}, Value: 7})
	b.eval.Tick(context.Background())
	code, out = c.do("GET", "/api/v1/alert-rules/disk-nearly-full", reader, "")
	inst, _ := at(out, "rule", "status", "instances").([]any)
	if code != 200 || at(out, "rule", "status", "health") != "ok" || at(out, "rule", "status", "pending") != float64(1) || len(inst) != 1 ||
		at(inst[0].(map[string]any), "annotations", "summary") != "Disk of web-1 is at 7" || at(inst[0].(map[string]any), "labels", "machine") != "web-1" || out["untrusted"] == nil {
		t.Fatalf("the rule with its alert: %d %v", code, out)
	}
	if code, out = c.do("GET", "/api/v1/alert-rules?health=pending", reader, ""); code != 200 || len(out["rules"].([]any)) != 1 || at(out, "counts", "pending") != float64(1) {
		t.Errorf("the rules with pending alerts: %d %v", code, out)
	}
	if code, out = c.do("GET", "/api/v1/alert-rules?builtin=false&q=disk", reader, ""); code != 200 || len(out["rules"].([]any)) != 2 {
		t.Errorf("the rules people added: %d %v", code, out)
	}
	if code, out = c.do("GET", "/api/v1/alert-rules?health=loud", reader, ""); code != 400 {
		t.Errorf("a health there is not: %d %v", code, out)
	}

	// change it: PATCH, PUT, the history and a revert
	code, out = c.do("PATCH", "/api/v1/alert-rules/disk-nearly-full", writer, `{"for":"5m","effective":null}`)
	if code != 200 || at(out, "rule", "for") != "5m" || at(out, "rule", "effective") != nil || at(out, "rule", "severity") != "critical" {
		t.Fatalf("patched: %d %v", code, out)
	}
	patched := at(out, "change", "version").(float64)
	if code, out = c.do("PATCH", "/api/v1/alert-rules/disk-nearly-full", writer, `{"id":"other"}`); code != 400 {
		t.Errorf("an id changed: %d %v", code, out)
	}
	if code, out = c.do("PUT", "/api/v1/alert-rules/disk-nearly-full?if_version=1", writer, `{"name":"DiskNearlyFull","expr":"disk_free < 10"}`); code != 409 || out["code"] != "config.conflict" {
		t.Errorf("a change over a version not seen: %d %v", code, out)
	}
	if code, out = c.do("PUT", "/api/v1/alert-rules/disk-nearly-full", writer, `{"id":"another","name":"X","expr":"up"}`); code != 400 {
		t.Errorf("an id that is not the path's: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/alert-rules/disk-nearly-full/history", reader, "")
	if changes, _ := out["changes"].([]any); code != 200 || len(changes) != 2 {
		t.Fatalf("the history: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/alert-rules/disk-nearly-full/history/"+versionText(patched)+"/revert", writer, "{}")
	if code != 200 || at(out, "rule", "for") != "1m" || at(out, "rule", "effective") == nil || at(out, "change", "action") != "revert" {
		t.Fatalf("reverted: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/later/history/"+versionText(patched)+"/revert", writer, "{}"); code != 404 || out["code"] != "alert_rule.not_found" {
		t.Errorf("a version that did not change the rule: %d %v", code, out)
	}

	// a built-in rule: switched off, it is kept; removed, it is as it ships again; as it ships, it stays
	code, out = c.do("PATCH", "/api/v1/alert-rules/host-rebooted", writer, `{"enabled":false}`)
	if code != 200 || at(out, "rule", "enabled") != false || at(out, "rule", "builtin") != "host" || at(out, "rule", "changed") != true || at(out, "rule", "status", "health") != "off" {
		t.Fatalf("a built-in rule switched off: %d %v", code, out)
	}
	code, out = c.do("DELETE", "/api/v1/alert-rules/host-rebooted", writer, "")
	if code != 200 || out["reset"] != true || at(out, "rule", "enabled") == false || at(out, "rule", "changed") != false {
		t.Fatalf("the changed built-in rule removed: %d %v", code, out)
	}
	if code, out = c.do("DELETE", "/api/v1/alert-rules/host-rebooted", writer, ""); code != 409 || out["code"] != "alert_rule.builtin" {
		t.Errorf("a built-in rule removed: %d %v", code, out)
	}
	if code, out = c.do("DELETE", "/api/v1/alert-rules/nothing", writer, ""); code != 404 || out["code"] != "alert_rule.not_found" {
		t.Errorf("a rule there is not: %d %v", code, out)
	}

	// remove it: its alert resolves at the next evaluation
	b.eval.Tick(context.Background())
	if code, out = c.do("DELETE", "/api/v1/alert-rules/disk-nearly-full", writer, ""); code != 200 || out["rule"] != nil {
		t.Fatalf("removed: %d %v", code, out)
	}
	if code, _ = c.do("GET", "/api/v1/alert-rules/disk-nearly-full", reader, ""); code != 404 {
		t.Errorf("the removed rule is still there: %d", code)
	}
	// the changes are in the audit log
	found := false
	for _, a := range e.Store.AuditLog(500) {
		found = found || strings.Contains(a.Target, "disk-nearly-full") || strings.Contains(a.Detail, "disk-nearly-full")
	}
	if !found {
		t.Errorf("no audit entry names the rule")
	}
}

func versionText(f float64) string {
	b, _ := json.Marshal(int64(f))
	return string(b)
}

func TestAlertRuleTest(t *testing.T) {
	t.Parallel()
	e, c, b := setupRules(t)
	writer, reader := e.Token(t, "writer", "config:write"), e.Token(t, "reader", "status:read")
	b.set("load > 4", nil, vm.Sample{Labels: map[string]string{"__name__": "load", "host": "web-1\x1b[31m"}, Value: 9.5})
	code, out := c.do("POST", "/api/v1/alert-rules/test", writer, `{"name":"Load","expr":"load > 4","for":"2m","summary":"{{ $labels.host }}: {{ $value }}"}`)
	series, _ := out["series"].([]any)
	if code != 200 || len(series) != 1 || out["more"] != false || out["for"] != "2m" || out["effective"] != true || out["untrusted"] == nil {
		t.Fatalf("a rule tried: %d %v", code, out)
	}
	if got := series[0].(map[string]any); got["summary"] != "web-1: 9.5" || got["value"] != "9.5" || at(got, "labels", "alertname") != "Load" ||
		at(got, "labels", "machine") != "web-1" || at(got, "series", "host") != "web-1" {
		t.Errorf("the series: %v", got)
	}
	// nothing was kept, and nothing posted
	if code, _ = c.do("GET", "/api/v1/alert-rules/load", reader, ""); code != 404 {
		t.Errorf("the rule tried was kept: %d", code)
	}
	b.mu.Lock()
	posted := len(b.posted)
	b.mu.Unlock()
	if posted != 0 {
		t.Errorf("a test posted %d alerts", posted)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/test", reader, `{"name":"Load","expr":"load > 4"}`); code != 403 {
		t.Errorf("a reader tried a rule: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/test", writer, `{"name":"Load","expr":"load > ((4"}`); code != 422 {
		t.Errorf("a broken expression: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/test", writer, `{"name":"Load","expr":"load + ((4))"}`); code != 422 || out["code"] != "alert_rule.expression" {
		t.Errorf("a refused expression: %d %v", code, out)
	}
	b.set("away", context.DeadlineExceeded)
	if code, out = c.do("POST", "/api/v1/alert-rules/test", writer, `{"name":"Away","expr":"away"}`); code != 503 || out["code"] != "metrics.unavailable" {
		t.Errorf("the metrics store away: %d %v", code, out)
	}
	b.set("away", nil)
	// a kept rule, as it is and as a draft
	if code, out = c.do("POST", "/api/v1/alert-rules", writer, `{"id":"load","name":"Load","expr":"load > 4"}`); code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/load/test", writer, ""); code != 200 || len(out["series"].([]any)) != 1 {
		t.Errorf("the kept rule tried: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/load/test", writer, `{"name":"Load","expr":"nothing > 4"}`); code != 200 || len(out["series"].([]any)) != 0 {
		t.Errorf("a draft of the kept rule tried: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/missing/test", writer, ""); code != 404 {
		t.Errorf("a rule there is not: %d %v", code, out)
	}
}

func TestAlertRulesFile(t *testing.T) {
	t.Parallel()
	e, c, _ := setupRules(t)
	writer, reader := e.Token(t, "writer", "config:write"), e.Token(t, "reader", "status:read")
	file := "groups:\n  - name: app\n    interval: 1m\n    rules:\n      - alert: AppDown\n        expr: app_up == 0\n        for: 2m\n        labels: {severity: critical, team: web}\n" +
		"        annotations: {summary: 'App down on {{ $labels.host }}', runbook_url: 'https://example.com/r'}\n      - alert: HostRebooted\n        expr: app_boot > 0\n"
	body := func(v map[string]any) string {
		b, _ := json.Marshal(v)
		return string(b)
	}
	code, out := c.do("POST", "/api/v1/alert-rules/import", writer, body(map[string]any{"file": file, "dry_run": true}))
	warnings, _ := out["warnings"].([]any)
	if code != 200 || len(out["rules"].([]any)) != 2 || out["change"] != nil || len(warnings) != 1 || !strings.Contains(warnings[0].(string), "runbook_url") {
		t.Fatalf("a dry run: %d %v", code, out)
	}
	if code, _ = c.do("GET", "/api/v1/alert-rules/app-down", reader, ""); code != 404 {
		t.Errorf("a dry run kept a rule: %d", code)
	}
	code, out = c.do("POST", "/api/v1/alert-rules/import", writer, body(map[string]any{"file": file, "note": "from the old vmalert"}))
	if code != 200 || at(out, "change", "note") != "from the old vmalert" {
		t.Fatalf("imported: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/alert-rules/app-down", reader, "")
	if code != 200 || at(out, "rule", "interval") != "1m" || at(out, "rule", "for") != "2m" || at(out, "rule", "severity") != "critical" || at(out, "rule", "labels", "team") != "web" {
		t.Errorf("the imported rule: %d %v", code, out)
	}
	// the imported HostRebooted has the built-in rule's id, and replaces it as a change of it
	if code, out = c.do("GET", "/api/v1/alert-rules/host-rebooted", reader, ""); code != 200 || at(out, "rule", "expr") != "app_boot > 0" || at(out, "rule", "builtin") != "host" {
		t.Errorf("the built-in rule after the import: %d %v", code, out)
	}

	// a recording rule refuses the whole file, and says which
	recording := "groups:\n  - name: g\n    rules:\n      - alert: Other\n        expr: up == 0\n      - record: job:up:sum\n        expr: sum by (job) (up)\n"
	code, out = c.do("POST", "/api/v1/alert-rules/import", writer, body(map[string]any{"file": recording}))
	if msg, _ := out["error"].(string); code != 422 || out["code"] != "alert_rule.file" || !strings.Contains(msg, "job:up:sum is a recording rule") {
		t.Errorf("a file with a recording rule: %d %v", code, out)
	}
	if code, _ = c.do("GET", "/api/v1/alert-rules/other", reader, ""); code != 404 {
		t.Errorf("a rule of the refused file was kept: %d", code)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/import", writer, `{"file":""}`); code != 400 {
		t.Errorf("no file: %d %v", code, out)
	}
	if code, out = c.do("POST", "/api/v1/alert-rules/import", reader, body(map[string]any{"file": file})); code != 403 {
		t.Errorf("a reader imported: %d %v", code, out)
	}

	// the export reads back
	code, out = c.do("GET", "/api/v1/alert-rules/export", reader, "")
	text, _ := out["file"].(string)
	if code != 200 || !strings.Contains(text, "alert: AppDown") || !strings.Contains(text, "alert: HostOutOfMemory") || out["rules"] != float64(len(rules.Builtin())+1) {
		t.Fatalf("the export: %d %v", code, out["rules"])
	}
	back, _, err := rules.ParseFile([]byte(text))
	if err != nil || len(back) != len(rules.Builtin())+1 {
		t.Errorf("the export does not read back: %d rules, %v", len(back), err)
	}
}
