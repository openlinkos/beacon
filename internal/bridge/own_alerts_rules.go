package bridge

import (
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/rules"
)

// The alerts of the built-in alert rules (rules.Builtin), in words. A rule's summary and description are
// data, in English, which the rule engine fills in and sends as annotations; the catalogue has each
// built-in template in Chinese with the same actions. An alert names its rule (the label rule) and carries
// its series' labels and its value, so the same template is filled again here, in the reader's language.
//
// A rule someone changed keeps their own words: what the built-in template gives with the alert's labels
// and value is compared with what the alert says, and only a text that is the built-in's is said again.
// The summary and the description are each told by themselves.

// builtinWords says an alert of a built-in rule in l: its title, and its description or "" where the
// alert's is not the built-in rule's own; false when the title is not.
func builtinWords(l i18n.Lang, labels, annotations map[string]string) (title, description string, ok bool) {
	if labels[rules.NoDataLabel] != "" || annotations["value"] == "" {
		return "", "", false
	}
	r, builtin := rules.BuiltinRule(labels[rules.RuleLabel])
	if !builtin || r.Name != labels["alertname"] {
		return "", "", false
	}
	value, err := strconv.ParseFloat(annotations["value"], 64)
	if err != nil {
		return "", "", false
	}
	was, wasDescription := rules.Words(r.Summary, r.Description, labels, value)
	said, saidDescription := rules.Words(i18n.Text(l, r.Summary), i18n.Text(l, r.Description), labels, value)
	if annotations["summary"] != was {
		return "", "", false
	}
	if annotations["description"] == wasDescription {
		description = saidDescription
	}
	return said, description, true
}

// noDataWords says a rule's no-data alert in l, of any rule: the engine writes "NAME: no data from MACHINE"
// and which metrics have no series for how long. The rule's name stays as it is. False for a text the
// engine did not write so.
func noDataWords(l i18n.Lang, labels, annotations map[string]string) (title, description string, ok bool) {
	rule, machine := labels["alertname"], labels["machine"]
	if labels[rules.NoDataLabel] == "" || labels[rules.RuleLabel] == "" || rule == "" {
		return "", "", false
	}
	values := map[string]string{"rule": rule, "machine": machine, "duration": annotations["for"]}
	title, was := msg("{rule}: no data"), rule+": no data"
	if machine != "" {
		title, was = msg("{rule}: no data from {machine}"), rule+": no data from "+machine
	}
	if annotations["summary"] != was {
		return "", "", false
	}
	// "No series of METRICS[ from MACHINE] for DURATION: the rule cannot …"
	text, from := msg("No series of {metrics} for {duration}: the rule cannot tell whether its expression is met."), ""
	if machine != "" {
		text, from = msg("No series of {metrics} from {machine} for {duration}: the rule cannot tell whether its expression is met."), " from "+machine
	}
	d := annotations["description"]
	metrics, found := strings.CutPrefix(d, "No series of ")
	metrics, cut := strings.CutSuffix(metrics, from+" for "+annotations["for"]+": the rule cannot tell whether its expression is met.")
	if !found || !cut || annotations["for"] == "" {
		return say(l, title, values), "", true
	}
	values["metrics"] = metrics
	return say(l, title, values), say(l, text, values), true
}
