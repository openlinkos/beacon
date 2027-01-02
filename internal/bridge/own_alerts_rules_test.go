package bridge

import (
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
)

// ruleAlert is the alert a rule raises for one series, as the rule engine makes it.
func ruleAlert(r rules.Rule, series map[string]string, value float64) *store.Group {
	labels := map[string]string{"alertname": r.Name, "severity": r.Severity, rules.RuleLabel: r.ID, "machine": series["host"]}
	for k, v := range series {
		labels[k] = v
	}
	summary, description := rules.Words(r.Summary, r.Description, series, value)
	return &store.Group{Status: "firing", Labels: labels,
		Annotations: map[string]string{"summary": summary, "description": description, "expr": r.Expr, "value": rules.FormatValue(value), "for": r.For.String()}}
}

var ruleSeries = map[string]string{"host": "web-1", "job": "host", "mountpoint": "/data", "device": "sda1", "groupname": "nginx", "name": "nginx.service"}

func han(s string) bool { return strings.ContainsFunc(s, func(r rune) bool { return r >= 0x2e80 }) }

// Every built-in rule's alert is said in Chinese to a Chinese reader, with the series' labels and the value
// in it, and as the rule wrote it to an English one.
func TestBuiltinRuleAlertsInChinese(t *testing.T) {
	e := newEnv(t)
	all := rules.Builtin()
	if len(all) < 20 {
		t.Fatalf("%d built-in rules", len(all))
	}
	for _, r := range all {
		g := ruleAlert(r, ruleSeries, 0.0734)
		if title, todo := e.b.titleIn(i18n.EN, g), e.b.descriptionIn(i18n.EN, g); title != g.Annotations["summary"] || todo != g.Annotations["description"] {
			t.Errorf("%s in English: %q, %q", r.ID, title, todo)
		}
		title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g)
		if !han(title) || !han(todo) || strings.Contains(title+todo, "{{") || strings.Contains(title+todo, "%!") {
			t.Errorf("%s is not said in Chinese: %q, %q", r.ID, title, todo)
		}
		if !strings.Contains(title, "web-1") {
			t.Errorf("%s: its title does not name the machine: %q", r.ID, title)
		}
		for _, label := range []string{"mountpoint", "device", "groupname", "name"} {
			for text, said := range map[string]string{r.Summary: title, r.Description: todo} {
				if strings.Contains(text, "$labels."+label+" ") && !strings.Contains(said, ruleSeries[label]) {
					t.Errorf("%s: %q does not say its %s", r.ID, said, label)
				}
			}
		}
		if e.b.recorded(g) != g.Annotations["summary"] {
			t.Errorf("%s is kept as %q", r.ID, e.b.recorded(g))
		}
	}
	cpu, ok := rules.BuiltinRule("host-high-cpu-usage")
	if !ok {
		t.Fatal("no host-high-cpu-usage")
	}
	g := ruleAlert(cpu, ruleSeries, 93.21)
	if title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g); title != "web-1 CPU \u4f7f\u7528\u7387\u8fc7\u9ad8" || !strings.Contains(todo, "93.2%") {
		t.Errorf("high CPU usage in Chinese: %q, %q", title, todo)
	}
}

// A rule someone changed keeps their own words, each of the two by itself; so does a rule of their own, and
// a no-data alert.
func TestChangedRuleKeepsItsWords(t *testing.T) {
	e := newEnv(t)
	r, ok := rules.BuiltinRule("host-out-of-memory")
	if !ok {
		t.Fatal("no host-out-of-memory")
	}
	changed := r
	changed.Summary = "Memory low on {{ $labels.host }}, call the database team"
	g := ruleAlert(changed, ruleSeries, 0.07)
	if title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g); title != "Memory low on web-1, call the database team" || todo != g.Annotations["description"] {
		t.Errorf("a changed summary: %q, %q", title, todo)
	}
	changed = r
	changed.Description = "See the wiki."
	g = ruleAlert(changed, ruleSeries, 0.07)
	if title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g); !han(title) || todo != "See the wiki." {
		t.Errorf("a changed description: %q, %q", title, todo)
	}
	own := r
	own.ID = "mine"
	g = ruleAlert(own, ruleSeries, 0.07)
	if title := e.b.titleIn(i18n.ZH, g); title != g.Annotations["summary"] {
		t.Errorf("a rule of their own with the same words: %q", title)
	}
	g = ruleAlert(r, ruleSeries, 0.07)
	g.Labels["sender"] = "ci" // somebody's token sent it with a built-in rule's labels
	if title := e.b.titleIn(i18n.ZH, g); title != g.Annotations["summary"] {
		t.Errorf("an alert somebody sent: %q", title)
	}
}

// A rule's no-data alert is said in Chinese, whosever the rule is, with the rule's name as it is; in English
// it is what the engine wrote. A text the engine did not write stays.
func TestNoDataAlertsInChinese(t *testing.T) {
	e := newEnv(t)
	noData := func(machine string) *store.Group {
		labels := map[string]string{"alertname": "QueueDepth", "severity": "warning", rules.RuleLabel: "mine", rules.NoDataLabel: "true"}
		summary, from := "QueueDepth: no data", ""
		if machine != "" {
			labels["machine"], labels["host"] = machine, machine
			summary, from = "QueueDepth: no data from "+machine, " from "+machine
		}
		return &store.Group{Status: "firing", Labels: labels, Annotations: map[string]string{"summary": summary, "expr": "queue_depth > 5", "for": "5m0s",
			"description": "No series of queue_depth, queue_age" + from + " for 5m0s: the rule cannot tell whether its expression is met."}}
	}
	for _, machine := range []string{"", "web-1"} {
		g := noData(machine)
		if title, todo := e.b.titleIn(i18n.EN, g), e.b.descriptionIn(i18n.EN, g); title != g.Annotations["summary"] || todo != g.Annotations["description"] {
			t.Errorf("no data from %q in English: %q, %q", machine, title, todo)
		}
		title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g)
		for _, word := range []string{"QueueDepth", machine} {
			if !strings.Contains(title, word) {
				t.Errorf("no data from %q: the title %q does not say %q", machine, title, word)
			}
		}
		for _, word := range []string{"queue_depth, queue_age", "5m0s", machine} {
			if !strings.Contains(todo, word) {
				t.Errorf("no data from %q: %q does not say %q", machine, todo, word)
			}
		}
		if !han(title) || !han(todo) || placeholderRe.MatchString(title+todo) || strings.Contains(title+todo, "no data") {
			t.Errorf("no data from %q is not said in Chinese: %q, %q", machine, title, todo)
		}
		if e.b.recorded(g) != g.Annotations["summary"] {
			t.Errorf("kept as %q", e.b.recorded(g))
		}
	}
	g := noData("web-1")
	g.Annotations["summary"] = "QueueDepth has no data"
	if title := e.b.titleIn(i18n.ZH, g); title != "QueueDepth has no data" {
		t.Errorf("a text of another's: %q", title)
	}
	g = noData("web-1")
	g.Annotations["description"] = "Something else."
	if title, todo := e.b.titleIn(i18n.ZH, g), e.b.descriptionIn(i18n.ZH, g); !han(title) || todo != "Something else." {
		t.Errorf("a description of another's: %q, %q", title, todo)
	}
}
