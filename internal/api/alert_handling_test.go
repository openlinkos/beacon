package api

import (
	"strings"
	"testing"
)

// TestInhibitRules: whoever changes the alerting settings adds, changes and removes inhibit rules one at a
// time; each change is a version of the settings with its entry in the audit log.
func TestInhibitRules(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	const path = "/api/v1/inhibit-rules"
	code, out := c.do("GET", path, env.without, "")
	if code != 200 {
		t.Fatalf("list: %d %v", code, out)
	}
	shipped := len(out["rules"].([]any))
	for _, r := range out["rules"].([]any) {
		if r := r.(map[string]any); r["id"] == "" || len(r["source"].([]any)) == 0 || len(r["target"].([]any)) == 0 {
			t.Errorf("a rule as it is listed: %v", r)
		}
	}
	const body = `{"name": "Down over slow", "source": ["alertname=\"ServiceDown\""], "target": ["alertname=~\"Slow.*\"", "severity!=\"critical\""], "equal": ["service"]}`
	if code, out := c.do("POST", path, env.without, body); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without accounts:write: %d %v", code, out)
	}
	for what, bad := range map[string]string{
		"no source":     `{"target": ["severity=\"warning\""]}`,
		"a bad matcher": `{"source": ["severity"], "target": ["severity=\"warning\""]}`,
		"a bad regexp":  `{"source": ["severity=~\"(\""], "target": ["severity=\"warning\""]}`,
		"a bad label":   `{"source": ["severity=\"critical\""], "target": ["severity=\"warning\""], "equal": ["a b"]}`,
	} {
		if code, out := c.do("POST", path, env.owner, bad); code != 422 || out["code"] != "settings.invalid" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	code, out = c.do("POST", path, env.owner, body)
	if code != 201 {
		t.Fatalf("add: %d %v", code, out)
	}
	rule := out["rule"].(map[string]any)
	id, _ := rule["id"].(string)
	if !strings.HasPrefix(id, "ir-") || rule["name"] != "Down over slow" || rule["target"].([]any)[1] != `severity!="critical"` {
		t.Fatalf("the rule added: %v", rule)
	}
	if a := e.Store.AuditLog(1)[0]; a.Action != "settings.update" || !strings.Contains(a.Detail, "inhibit rule "+id+" added") || a.Actor != "alice / root" {
		t.Errorf("the audit entry: %+v", a)
	}
	if code, out := c.do("GET", path, env.without, ""); code != 200 || len(out["rules"].([]any)) != shipped+1 {
		t.Errorf("listed after: %d %v", code, out)
	}
	// a change on a version that is not the latest is refused
	if code, out := c.do("PUT", path+"/"+id, env.owner, `{"source": ["severity=\"critical\""], "target": ["severity=\"info\""], "if_version": 1}`); code != 409 || out["code"] != "settings.conflict" {
		t.Errorf("an old version: %d %v", code, out)
	}
	if code, out := c.do("PUT", path+"/"+id, env.owner, `{"name": "Critical over info", "source": ["severity=\"critical\""], "target": ["severity=\"info\""]}`); code != 200 || out["rule"].(map[string]any)["id"] != id {
		t.Errorf("change: %d %v", code, out)
	}
	if code, out := c.do("GET", path+"/"+id, env.without, ""); code != 200 || out["rule"].(map[string]any)["name"] != "Critical over info" || len(out["rule"].(map[string]any)["equal"].([]any)) != 0 {
		t.Errorf("read: %d %v", code, out)
	}
	if code, out := c.do("DELETE", path+"/"+id, env.without, ""); code != 403 {
		t.Errorf("removing without accounts:write: %d %v", code, out)
	}
	if code, out := c.do("DELETE", path+"/"+id, env.owner, ""); code != 204 {
		t.Errorf("remove: %d %v", code, out)
	}
	for _, m := range []string{"GET", "DELETE"} {
		if code, out := c.do(m, path+"/"+id, env.owner, ""); code != 404 || out["code"] != "inhibit_rule.not_found" {
			t.Errorf("%s of one removed: %d %v", m, code, out)
		}
	}
	if code, out := c.do("GET", path, env.without, ""); code != 200 || len(out["rules"].([]any)) != shipped {
		t.Errorf("listed at the end: %d %v", code, out)
	}
}

// TestNotificationRules: rules are added at a place, changed, moved and removed; the default rule stays and
// takes repeats alone; a rule names only recipients there are.
func TestNotificationRules(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	e, c := env.e, env.c
	const path = "/api/v1/notification-rules"
	code, out := c.do("GET", path, env.without, "")
	def, _ := out["default"].(map[string]any)
	if code != 200 || len(out["rules"].([]any)) != 0 || def["id"] != "default" || def["default"] != true || def["escalation"] == nil || def["ack_ttl"] == nil || def["repeat_interval"] != "0s" {
		t.Fatalf("a new installation: %d %v", code, out)
	}
	const night = `{"name": "Night", "severities": ["critical"], "labels": ["service=~\"shop-.*\""], "times": [{"days": ["sat", "sun"], "from": "22:00", "to": "06:00"}],
		"timezone": "Europe/Berlin", "repeat_interval": "30m", "max_notifications": 3}`
	if code, out := c.do("POST", path, env.without, night); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("without accounts:write: %d %v", code, out)
	}
	for what, bad := range map[string]string{
		"no name":              `{"severities": ["critical"]}`,
		"a severity":           `{"name": "x", "severities": ["fatal"]}`,
		"a matcher":            `{"name": "x", "labels": ["service"]}`,
		"a time":               `{"name": "x", "times": [{"from": "25:00", "to": "06:00"}]}`,
		"a day":                `{"name": "x", "times": [{"days": ["someday"], "from": "01:00", "to": "06:00"}]}`,
		"a time zone":          `{"name": "x", "timezone": "Mars/Olympus"}`,
		"a recipient unknown":  `{"name": "x", "recipients": ["Mallory"]}`,
		"a repeat too short":   `{"name": "x", "repeat_interval": "5s"}`,
		"too many":             `{"name": "x", "repeat_interval": "5m", "max_notifications": 5000}`,
		"a limit with no time": `{"name": "x", "max_notifications": -1}`,
	} {
		if code, out := c.do("POST", path, env.owner, bad); code != 422 || out["code"] != "settings.invalid" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	code, out = c.do("POST", path, env.owner, night)
	if code != 201 || out["position"] != float64(0) {
		t.Fatalf("add: %d %v", code, out)
	}
	rule := out["rule"].(map[string]any)
	id, _ := rule["id"].(string)
	if !strings.HasPrefix(id, "nr-") || rule["repeat_interval"] != "30m" || rule["max_notifications"] != float64(3) || rule["timezone"] != "Europe/Berlin" {
		t.Fatalf("the rule added: %v", rule)
	}
	if a := e.Store.AuditLog(1)[0]; a.Action != "settings.update" || !strings.Contains(a.Detail, "notification rule Night added") {
		t.Errorf("the audit entry: %+v", a)
	}
	if code, out := c.do("POST", path, env.owner, `{"name": "Night"}`); code != 422 || out["code"] != "settings.invalid" {
		t.Errorf("the same name twice: %d %v", code, out)
	}
	// one put before it is asked first
	code, out = c.do("POST", path, env.owner, `{"name": "Info", "severities": ["info"], "position": 0}`)
	if code != 201 || out["position"] != float64(0) {
		t.Fatalf("add first: %d %v", code, out)
	}
	info, _ := out["rule"].(map[string]any)["id"].(string)
	names := func() string {
		_, out := c.do("GET", path, env.without, "")
		var got []string
		for _, r := range out["rules"].([]any) {
			got = append(got, r.(map[string]any)["name"].(string))
		}
		return strings.Join(got, ",")
	}
	if got := names(); got != "Info,Night" {
		t.Errorf("the order: %s", got)
	}
	if code, out := c.do("POST", path, env.owner, `{"name": "Far", "position": 7}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a place beyond the end: %d %v", code, out)
	}
	// changed where it stands, and moved
	if code, out := c.do("PUT", path+"/"+info, env.owner, `{"name": "Information", "severities": ["info"], "disabled": true}`); code != 200 || out["position"] != float64(0) || out["rule"].(map[string]any)["disabled"] != true {
		t.Errorf("change: %d %v", code, out)
	}
	if code, out := c.do("PUT", path+"/"+info, env.owner, `{"name": "Information", "severities": ["info"], "position": 1}`); code != 200 || out["position"] != float64(1) {
		t.Errorf("move: %d %v", code, out)
	}
	if got := names(); got != "Night,Information" {
		t.Errorf("the order after the move: %s", got)
	}
	if code, out := c.do("GET", path+"/"+info, env.without, ""); code != 200 || out["position"] != float64(1) || out["rule"].(map[string]any)["disabled"] != false {
		t.Errorf("read: %d %v", code, out)
	}
	// the default rule: its repeats, and nothing else
	if code, out := c.do("PUT", path+"/default", env.owner, `{"repeat_interval": "1h", "max_notifications": 5}`); code != 200 || out["rule"].(map[string]any)["repeat_interval"] != "1h" {
		t.Errorf("the default rule's repeats: %d %v", code, out)
	}
	if code, out := c.do("PUT", path+"/default", env.owner, `{"name": "Mine", "repeat_interval": "1h"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("the default rule renamed: %d %v", code, out)
	}
	if code, out := c.do("DELETE", path+"/default", env.owner, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("the default rule removed: %d %v", code, out)
	}
	if code, out := c.do("GET", path+"/default", env.without, ""); code != 200 || out["rule"].(map[string]any)["max_notifications"] != float64(5) {
		t.Errorf("the default rule read: %d %v", code, out)
	}
	// the alerting settings have them, and a change of another of its keys keeps them
	code, out = c.do("GET", "/api/v1/settings/alerting", env.owner, "")
	if code != 200 || len(out["settings"].(map[string]any)["notification_rules"].([]any)) != 2 {
		t.Fatalf("the alerting settings: %d %v", code, out["settings"])
	}
	if code, out := c.do("PATCH", "/api/v1/settings/alerting", env.owner, `{"settings": {"ack_ttl": "2h"}}`); code != 200 {
		t.Fatalf("another key: %d %v", code, out)
	}
	if got := names(); got != "Night,Information" {
		t.Errorf("after a change of another key: %s", got)
	}
	if code, out := c.do("DELETE", path+"/"+id, env.owner, ""); code != 204 {
		t.Errorf("remove: %d %v", code, out)
	}
	if code, out := c.do("GET", path+"/"+id, env.owner, ""); code != 404 || out["code"] != "notification_rule.not_found" {
		t.Errorf("one removed: %d %v", code, out)
	}
	if got := names(); got != "Information" {
		t.Errorf("at the end: %s", got)
	}
}

// TestSilencePreview: the firing alerts a set of matchers covers, for whoever may silence them.
func TestSilencePreview(t *testing.T) {
	t.Parallel()
	env := newMonitoringEnv(t)
	c := env.c
	const path = "/api/v1/silences/preview"
	if code, out := c.do("POST", path, env.agent(t, "reader", "status:read"), `{"matchers": ["alertname=~\".+\""]}`); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("a reader: %d %v", code, out)
	}
	for what, bad := range map[string]string{
		"nothing":     `{}`,
		"every alert": `{"matchers": ["alertname=~\".*\""]}`,
		"a matcher":   `{"matchers": ["alertname"]}`,
	} {
		if code, out := c.do("POST", path, env.without, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	code, out := c.do("POST", path, env.without, `{"matchers": ["alertname=~\".+\"", "severity!=\"info\""]}`)
	if code != 200 || out["total"] != float64(1) || len(out["alerts"].([]any)) != 1 || out["matchers"].([]any)[1] != `severity!="info"` {
		t.Fatalf("the firing alert: %d %v", code, out)
	}
	if code, out := c.do("POST", path, env.without, `{"matchers": {"alertname": "NoSuchAlert"}}`); code != 200 || out["total"] != float64(0) {
		t.Errorf("none: %d %v", code, out)
	}
	if len(env.e.AM.Created)+len(env.e.AM.Recorded) != 0 {
		t.Error("a preview made a silence")
	}
	for _, a := range env.e.Store.AuditLog(100) {
		if a.Action == "silence" {
			t.Errorf("a preview is in the audit log: %+v", a)
		}
	}
}
