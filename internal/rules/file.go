package rules

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// A rule file in the format of Prometheus, which vmalert reads too:
//
//	groups:
//	  - name: host
//	    interval: 30s
//	    rules:
//	      - alert: HostOutOfMemory
//	        expr: node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes < 0.10
//	        for: 2m
//	        keep_firing_for: 5m
//	        labels: {severity: warning}
//	        annotations: {summary: …, description: …}
//
// Beacon evaluates alerting rules only. A file with a recording rule is refused, naming it: the alerts
// that read its series would never fire, which nobody would notice.

type fileGroup struct {
	Name     string     `yaml:"name"`
	Interval string     `yaml:"interval,omitempty"`
	Rules    []fileRule `yaml:"rules"`
}

type fileRule struct {
	Alert         string            `yaml:"alert,omitempty"`
	Record        string            `yaml:"record,omitempty"`
	Expr          string            `yaml:"expr"`
	For           string            `yaml:"for,omitempty"`
	KeepFiringFor string            `yaml:"keep_firing_for,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty"`
	Annotations   map[string]string `yaml:"annotations,omitempty"`
}

var (
	groupFields = []string{"name", "interval", "rules"}
	ruleFields  = []string{"alert", "record", "expr", "for", "keep_firing_for", "labels", "annotations"}
)

// ErrFile is what is wrong with a rule file.
var ErrFile = errors.New("the rule file cannot be imported")

// maxFileRules is the most rules one file may hold.
const maxFileRules = 1000

// ParseFile reads a rule file in Prometheus' format into rules, normalised and checked, with an id made
// from each alert's name. What the file says that a rule here does not keep (a group's other settings,
// annotations besides summary and description, a severity that is none of critical, warning and info)
// is listed in warnings; nothing is left out without a word. A recording rule, a rule without a name or
// an expression, and a rule that does not pass Check are errors, all of them told at once.
func ParseFile(data []byte) (out []Rule, warnings []string, err error) {
	var doc struct {
		Groups []yaml.Node `yaml:"groups"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("%w: it is not YAML: %v", ErrFile, err) //nolint:errorlint // the decoder's error is detail
	}
	if len(doc.Groups) == 0 {
		return nil, nil, fmt.Errorf("%w: it has no groups; a rule file is groups, each with a name and rules", ErrFile)
	}
	var errs []error
	used := map[string]bool{}
	names := map[string]int{}
	type parsed struct {
		group string
		every Duration
		rule  fileRule
	}
	var all []parsed
	for i := range doc.Groups {
		var g fileGroup
		if err := doc.Groups[i].Decode(&g); err != nil {
			errs = append(errs, fmt.Errorf("group %d: %v", i+1, err)) //nolint:errorlint // the decoder's error is detail
			continue
		}
		where := g.Name
		if where == "" {
			where = fmt.Sprintf("group %d", i+1)
		}
		for _, k := range extraKeys(&doc.Groups[i], groupFields) {
			warnings = append(warnings, fmt.Sprintf("%s: %s is not kept", where, k))
		}
		var every Duration
		if g.Interval != "" {
			d, err := ParseDuration(g.Interval)
			switch {
			case err != nil:
				errs = append(errs, fmt.Errorf("%s: interval: %w", where, err))
			case d.D() < MinInterval:
				warnings = append(warnings, fmt.Sprintf("%s: the interval %s became 5s, the shortest", where, d))
				d = Duration(MinInterval)
			case d.D() > MaxInterval:
				warnings = append(warnings, fmt.Sprintf("%s: the interval %s became 1h, the longest", where, d))
				d = Duration(MaxInterval)
			}
			every = d
		}
		var nodes []yaml.Node
		if rn := child(&doc.Groups[i], "rules"); rn != nil {
			_ = rn.Decode(&nodes)
		}
		for j, r := range g.Rules {
			at := fmt.Sprintf("%s, rule %d", where, j+1)
			switch {
			case r.Record != "":
				errs = append(errs, fmt.Errorf("%s: %s is a recording rule, and Beacon evaluates alerting rules only; "+
					"take it out, and write its expression into the alerts that read it", at, r.Record))
				continue
			case r.Alert == "":
				errs = append(errs, fmt.Errorf("%s: it has no alert name", at))
				continue
			}
			if j < len(nodes) {
				for _, k := range extraKeys(&nodes[j], ruleFields) {
					warnings = append(warnings, fmt.Sprintf("%s (%s): %s is not kept", at, r.Alert, k))
				}
			}
			names[r.Alert]++
			all = append(all, parsed{group: where, every: every, rule: r})
		}
	}
	if len(all) > maxFileRules {
		return nil, nil, fmt.Errorf("%w: it has %d rules, and at most %d are imported at once", ErrFile, len(all), maxFileRules)
	}
	for _, p := range all {
		fr := p.rule
		r := Rule{Name: fr.Alert, Expr: fr.Expr, Interval: p.every, Labels: map[string]string{}}
		at := p.group + ": " + fr.Alert
		var derr error
		if r.For, derr = ParseDuration(fr.For); derr != nil {
			errs = append(errs, fmt.Errorf("%s: for: %w", at, derr))
		}
		if r.KeepFiringFor, derr = ParseDuration(fr.KeepFiringFor); derr != nil {
			errs = append(errs, fmt.Errorf("%s: keep_firing_for: %w", at, derr))
		}
		for k, v := range fr.Labels {
			if strings.ToLower(k) != "severity" {
				r.Labels[k] = v
				continue
			}
			switch sev := strings.ToLower(strings.TrimSpace(v)); {
			case slices.Contains(Severities, sev):
				r.Severity = sev
			default:
				r.Severity = SeverityWarning
				warnings = append(warnings, fmt.Sprintf("%s: the severity %q became warning; a severity is critical, warning or info", at, v))
			}
		}
		for _, k := range slices.Sorted(maps.Keys(fr.Annotations)) {
			v := fr.Annotations[k]
			switch {
			case k == "summary":
				r.Summary = v
			case k == "description", k == "message" && fr.Annotations["description"] == "":
				r.Description = v
			default:
				warnings = append(warnings, fmt.Sprintf("%s: the annotation %s is not kept; a rule has a summary and a description", at, k))
			}
		}
		r.ID = fileID(fr.Alert, r.Severity, names[fr.Alert] > 1, used)
		r.Normalize()
		if err := r.Check(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", at, err))
			continue
		}
		out = append(out, r)
	}
	if len(errs) > 0 {
		return nil, warnings, fmt.Errorf("%w: %w", ErrFile, errors.Join(errs...))
	}
	if len(out) == 0 {
		return nil, warnings, fmt.Errorf("%w: it has no rules", ErrFile)
	}
	return out, warnings, nil
}

// child is the value of key in a YAML mapping.
func child(n *yaml.Node, key string) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// extraKeys are the keys of a YAML mapping that are none of known.
func extraKeys(n *yaml.Node, known []string) []string {
	var out []string
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i].Value; !slices.Contains(known, k) {
			out = append(out, k)
		}
	}
	return out
}

// NewID makes the id of a new rule from its name, as an imported rule gets one: lower case, a dash for
// what is no letter or digit, and a number after it when taken says the id is in use.
func NewID(name string, taken func(id string) bool) string {
	used := map[string]bool{}
	for {
		id := fileID(name, "", false, used)
		if taken == nil || !taken(id) {
			return id
		}
	}
}

// fileID makes a rule's id from its alert's name: lower case, what is no letter or digit a dash. A name
// the file has several rules of takes the severity too, and a number when that is taken as well.
func fileID(name, severity string, repeated bool, used map[string]bool) string {
	var b strings.Builder
	dash := true // no dash first
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r >= 'A' && r <= 'Z':
			// a dash where a word begins: HostOutOfMemory is host-out-of-memory
			if !dash && i > 0 && (i+1 < len(name) && name[i+1] >= 'a' && name[i+1] <= 'z' || name[i-1] >= 'a' && name[i-1] <= 'z') {
				b.WriteByte('-')
			}
			b.WriteRune(r + 'a' - 'A')
			dash = false
		default:
			if !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" {
		id = "rule"
	}
	if len(id) > 80 {
		id = strings.TrimRight(id[:80], "-")
	}
	if repeated {
		if severity == "" {
			severity = SeverityWarning
		}
		id += "-" + severity
	}
	base := id
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	used[id] = true
	return id
}

// ExportFile writes rules as a rule file in Prometheus' format, one group for each evaluation interval.
// Rules that are switched off are left out. What a rule has that the format has not (the machines and
// groups it is narrowed to, its effective time, its no-data alert, notifying at once) is named in a
// comment at the top, since the file then says more than the rule does here.
func ExportFile(rs []Rule) ([]byte, error) {
	byEvery := map[Duration][]fileRule{}
	var notes []string
	for _, r := range rs {
		if !r.On() {
			notes = append(notes, fmt.Sprintf("%s (%s) is switched off and left out", r.ID, r.Name))
			continue
		}
		fr := fileRule{Alert: r.Name, Expr: r.Expr, Labels: map[string]string{"severity": r.Severity}, Annotations: map[string]string{}}
		if r.For > 0 {
			fr.For = r.For.String()
		}
		if r.KeepFiringFor > 0 {
			fr.KeepFiringFor = r.KeepFiringFor.String()
		}
		maps.Copy(fr.Labels, r.Labels)
		fr.Labels["severity"] = r.Severity
		if r.Summary != "" {
			fr.Annotations["summary"] = r.Summary
		}
		if r.Description != "" {
			fr.Annotations["description"] = r.Description
		}
		var lost []string
		if len(r.Machines)+len(r.Groups) > 0 {
			lost = append(lost, "the machines it is narrowed to")
		}
		if r.Effective != nil {
			lost = append(lost, "its effective time")
		}
		if r.NoData != nil {
			lost = append(lost, "its no-data alert")
		}
		if r.NotifyAtOnce {
			lost = append(lost, "notifying at once")
		}
		if len(lost) > 0 {
			notes = append(notes, fmt.Sprintf("%s (%s) is without %s", r.ID, r.Name, strings.Join(lost, ", ")))
		}
		every := Duration(r.Every())
		byEvery[every] = append(byEvery[every], fr)
	}
	var doc struct {
		Groups []fileGroup `yaml:"groups"`
	}
	doc.Groups = []fileGroup{}
	for _, every := range slices.Sorted(maps.Keys(byEvery)) {
		doc.Groups = append(doc.Groups, fileGroup{Name: "beacon-" + every.String(), Interval: every.String(), Rules: byEvery[every]})
	}
	var buf bytes.Buffer
	buf.WriteString("# Alert rules exported from Beacon, in the rule file format of Prometheus.\n")
	for _, n := range notes {
		buf.WriteString("# " + strings.ReplaceAll(n, "\n", " ") + "\n")
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
