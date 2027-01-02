package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vm"
)

// The alert rules' routes: list them with how each stands, add, read, change and remove one, its history
// and the revert of a change, a test that evaluates one now, and a rule file in Prometheus' format in
// and out. The rules are items of the configuration (configdb's rules.go), so a change of one is a
// version like a monitor's; the evaluator (package rules) says how each stands. MCP reaches them with
// call_api.

var alertRuleRoutes = []string{
	"GET /api/v1/alert-rules", "POST /api/v1/alert-rules", "POST /api/v1/alert-rules/test", "POST /api/v1/alert-rules/import",
	"GET /api/v1/alert-rules/export", "GET /api/v1/alert-rules/{id}", "PUT /api/v1/alert-rules/{id}", "PATCH /api/v1/alert-rules/{id}",
	"DELETE /api/v1/alert-rules/{id}", "GET /api/v1/alert-rules/{id}/history", "POST /api/v1/alert-rules/{id}/history/{version}/revert",
	"POST /api/v1/alert-rules/{id}/test",
}

func init() { Routes = append(Routes, alertRuleRoutes...) }

// ruleWords are the words after /alert-rules/ that are routes, which no rule's id can be.
var ruleWords = []string{"test", "import", "export"}

func (s *Server) registerAlertRules(mux *http.ServeMux) {
	if s.Config == nil {
		return
	}
	mux.Handle("GET /api/v1/alert-rules", s.with(monitorRead, s.listAlertRules))
	mux.Handle("POST /api/v1/alert-rules", s.withConfigActor(s.createAlertRule))
	mux.Handle("POST /api/v1/alert-rules/test", s.withConfigActor(s.testAlertRule))
	mux.Handle("POST /api/v1/alert-rules/import", s.withConfigActor(s.importAlertRules))
	mux.Handle("GET /api/v1/alert-rules/export", s.with(monitorRead, s.exportAlertRules))
	mux.Handle("GET /api/v1/alert-rules/{id}", s.with(monitorRead, s.getAlertRule))
	mux.Handle("PUT /api/v1/alert-rules/{id}", s.withConfigActor(s.putAlertRule))
	mux.Handle("PATCH /api/v1/alert-rules/{id}", s.withConfigActor(s.patchAlertRule))
	mux.Handle("DELETE /api/v1/alert-rules/{id}", s.withConfigActor(s.deleteAlertRule))
	mux.Handle("GET /api/v1/alert-rules/{id}/history", s.with(monitorRead, s.alertRuleHistory))
	mux.Handle("POST /api/v1/alert-rules/{id}/history/{version}/revert", s.withConfigActor(s.revertAlertRule))
	mux.Handle("POST /api/v1/alert-rules/{id}/test", s.withConfigActor(s.testAlertRule))
}

// AlertRule is an alert rule as the API answers it: the rule, whether it is stored (Changed: somebody's
// own rule, or their version of a built-in one) and how it stands.
type AlertRule struct {
	rules.Rule
	Changed bool         `json:"changed"`
	Status  rules.Status `json:"status"`
}

// alertRuleItem is an alert rule in the list: as AlertRule, with the numbers of its alerts and not the alerts.
type alertRuleItem struct {
	rules.Rule
	Changed bool            `json:"changed"`
	Status  alertRuleHealth `json:"status"`
}

type alertRuleHealth struct {
	Health            string     `json:"health"`
	LastEvaluation    *time.Time `json:"last_evaluation,omitempty"`
	EvaluationSeconds float64    `json:"evaluation_seconds,omitempty"`
	Error             string     `json:"error,omitempty"`
	FailingSince      *time.Time `json:"failing_since,omitempty"`
	Pending           int        `json:"pending"`
	Firing            int        `json:"firing"`
}

// alertRuleSaved answers a change of a rule.
type alertRuleSaved struct {
	Rule     *AlertRule         `json:"rule,omitempty"`
	Version  int64              `json:"version"`
	Change   store.ConfigChange `json:"change"`
	Warnings []string           `json:"warnings,omitempty"`
	// Reset says that what was removed was somebody's version of a built-in rule, which is in force
	// again as it ships.
	Reset bool `json:"reset,omitempty"`
}

func (s *Server) ruleStatus(r rules.Rule) rules.Status {
	if s.Rules == nil {
		st := rules.Status{Health: rules.HealthWaiting, Instances: []rules.Instance{}}
		if !r.On() {
			st.Health = rules.HealthOff
		}
		return st
	}
	return s.Rules.Status(r)
}

func (s *Server) alertRuleView(r rules.Rule) AlertRule {
	return AlertRule{Rule: r, Changed: s.Config.AlertRuleChanged(r.ID), Status: s.ruleStatus(r)}
}

// alertRuleError answers the errors of the rules' routes.
func (s *Server) alertRuleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, configdb.ErrRuleBuiltin):
		writeError(w, http.StatusConflict, "alert_rule.builtin", err.Error())
	case errors.Is(err, configdb.ErrNotFound):
		writeError(w, http.StatusNotFound, "alert_rule.not_found", err.Error())
	case errors.Is(err, rules.ErrFile):
		writeError(w, http.StatusUnprocessableEntity, "alert_rule.file", err.Error())
	default:
		s.configError(w, err)
	}
}

func (s *Server) listAlertRules(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	q := r.URL.Query()
	text, severity, health, builtin := strings.ToLower(strings.TrimSpace(q.Get("q"))), q.Get("severity"), q.Get("health"), q.Get("builtin")
	switch {
	case severity != "" && !slices.Contains(rules.Severities, severity):
		writeError(w, http.StatusBadRequest, "bad_input", "severity is critical, warning or info")
		return
	case health != "" && !slices.Contains([]string{rules.HealthOK, rules.HealthError, rules.HealthOutside, rules.HealthOff, rules.HealthWaiting, rules.StateFiring, rules.StatePending}, health):
		writeError(w, http.StatusBadRequest, "bad_input", "health is ok, error, outside, off or waiting, or firing or pending for the rules with such alerts")
		return
	case builtin != "" && builtin != "true" && builtin != "false":
		writeError(w, http.StatusBadRequest, "bad_input", "builtin is true or false")
		return
	}
	all := s.Config.AlertRules()
	out := []alertRuleItem{}
	counts := map[string]int{"rules": len(all), "firing": 0, "pending": 0, "failing": 0, "off": 0}
	for _, rule := range all {
		st := s.ruleStatus(rule)
		counts["firing"] += st.Firing
		counts["pending"] += st.Pending
		switch st.Health {
		case rules.HealthError:
			counts["failing"]++
		case rules.HealthOff:
			counts["off"]++
		}
		switch {
		case severity != "" && rule.Severity != severity,
			builtin != "" && (builtin == "true") != (rule.Builtin != ""),
			health == rules.StateFiring && st.Firing == 0, health == rules.StatePending && st.Pending == 0,
			health != "" && health != rules.StateFiring && health != rules.StatePending && st.Health != health,
			text != "" && !strings.Contains(strings.ToLower(rule.ID+"\n"+rule.Name+"\n"+rule.Expr+"\n"+rule.Summary), text):
			continue
		}
		out = append(out, alertRuleItem{Rule: rule, Changed: s.Config.AlertRuleChanged(rule.ID), Status: alertRuleHealth{Health: st.Health,
			LastEvaluation: st.LastEvaluation, EvaluationSeconds: st.EvaluationSeconds, Error: st.Error, FailingSince: st.FailingSince,
			Pending: st.Pending, Firing: st.Firing}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out, "counts": counts, "total": len(all), "version": s.Config.Version()})
}

func (s *Server) getAlertRule(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	rule, ok := s.Config.AlertRule(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "alert_rule.not_found", "no alert rule "+r.PathValue("id"))
		return
	}
	v := s.alertRuleView(rule)
	writeJSON(w, http.StatusOK, map[string]any{"rule": v, "version": s.Config.Version(), "untrusted": bridge.UntrustedFields(
		"rule.status.instances.labels", "rule.status.instances.annotations", "rule.status.error")})
}

// readAlertRule reads a rule from the body, strictly.
func readAlertRule(w http.ResponseWriter, r *http.Request) (rules.Rule, bool) {
	var rule rules.Rule
	return rule, readBody(w, r, &rule, 256<<10)
}

// expressionProblem has VictoriaMetrics evaluate a rule that is about to be kept. It answers the refusal
// of an expression VictoriaMetrics does not take; when the expression could not be evaluated for another
// reason it is kept all the same, with a warning, since the rule then says so itself.
func (s *Server) expressionProblem(r *http.Request, rule rules.Rule) (warnings []string, refused error) {
	if s.Rules == nil {
		return nil, nil
	}
	_, _, _, err := s.Rules.Try(r.Context(), rule)
	switch {
	case err == nil:
		return nil, nil
	case vm.Refused(err):
		return nil, err
	}
	return []string{"the expression was not evaluated before it was kept: " + store.CleanText(err.Error(), 300, false)}, nil
}

// saveAlertRule checks a rule, has its expression evaluated and keeps it.
func (s *Server) saveAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor, rule rules.Rule, create bool, status int) {
	rule.Normalize()
	if slices.Contains(ruleWords, rule.ID) {
		writeError(w, http.StatusBadRequest, "bad_input", "test, import and export cannot be a rule's id")
		return
	}
	v, ok := ifVersion(w, r)
	if !ok {
		return
	}
	if err := rule.Check(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "config.invalid", "alert rule "+rule.ID+": "+err.Error())
		return
	}
	warnings, refused := s.expressionProblem(r, rule)
	if refused != nil {
		writeError(w, http.StatusUnprocessableEntity, "alert_rule.expression", store.CleanText(refused.Error(), 1000, false))
		return
	}
	ch, err := s.Config.SaveAlertRules(r.Context(), who, []rules.Rule{rule}, r.URL.Query().Get("note"), v, create)
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	out := alertRuleSaved{Version: s.Config.Version(), Change: ch, Warnings: warnings}
	if saved, ok := s.Config.AlertRule(rule.ID); ok {
		view := s.alertRuleView(saved)
		out.Rule = &view
	}
	writeJSON(w, status, out)
}

func (s *Server) createAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	rule, ok := readAlertRule(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(rule.ID) == "" && strings.TrimSpace(rule.Name) != "" {
		rule.ID = rules.NewID(rule.Name, func(id string) bool {
			_, taken := s.Config.AlertRule(id)
			return taken || slices.Contains(ruleWords, id)
		})
	}
	s.saveAlertRule(w, r, who, rule, true, http.StatusCreated)
}

func (s *Server) putAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	rule, ok := readAlertRule(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if rule.ID == "" {
		rule.ID = id
	}
	if rule.ID != id {
		writeError(w, http.StatusBadRequest, "bad_input", "the rule's id is "+rule.ID+", not "+id+" as in the path")
		return
	}
	s.saveAlertRule(w, r, who, rule, false, http.StatusOK)
}

func (s *Server) patchAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	id := r.PathValue("id")
	cur, ok := s.Config.AlertRule(id)
	if !ok {
		writeError(w, http.StatusNotFound, "alert_rule.not_found", "no alert rule "+id)
		return
	}
	var patch map[string]json.RawMessage
	if !readBody(w, r, &patch, 256<<10) {
		return
	}
	if patch == nil {
		writeError(w, http.StatusBadRequest, "bad_input", "a patch is a JSON object of the fields to change (null removes one)")
		return
	}
	raw, _ := json.Marshal(cur)
	var base map[string]json.RawMessage
	_ = json.Unmarshal(raw, &base)
	for k, v := range patch { // a merge patch of the rule's own fields: each is replaced whole, null removes it
		if string(v) == "null" {
			delete(base, k)
			continue
		}
		base[k] = v
	}
	merged, _ := json.Marshal(base)
	var next rules.Rule
	dec := json.NewDecoder(strings.NewReader(string(merged)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&next); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "not an alert rule: "+err.Error())
		return
	}
	if next.ID != id {
		writeError(w, http.StatusBadRequest, "bad_input", "a rule's id cannot change; add a rule for a new id")
		return
	}
	s.saveAlertRule(w, r, who, next, false, http.StatusOK)
}

func (s *Server) deleteAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	v, ok := ifVersion(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	ch, reset, err := s.Config.DeleteAlertRule(r.Context(), who, id, r.URL.Query().Get("note"), v)
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	out := alertRuleSaved{Version: s.Config.Version(), Change: ch, Reset: reset}
	if rule, ok := s.Config.AlertRule(id); ok {
		view := s.alertRuleView(rule)
		out.Rule = &view
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) alertRuleHistory(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	q := r.URL.Query()
	f := configdb.HistoryFilter{Kind: configdb.KindRule, Key: r.PathValue("id")}
	if !timeParams(w, q, &f.From, &f.To) {
		return
	}
	limit, ok := intParam(w, r, "limit", 50, 1, 1000)
	if !ok {
		return
	}
	f.Limit = limit
	list, err := s.Config.History(f)
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": list})
}

func (s *Server) revertAlertRule(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	v, ok := version(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	ch, err := s.Config.Change(v)
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	if !slices.ContainsFunc(ch.Items, func(it store.ConfigItem) bool { return it.Kind == configdb.KindRule && it.Key == id }) {
		writeError(w, http.StatusNotFound, "alert_rule.not_found", "version "+r.PathValue("version")+" did not change alert rule "+id)
		return
	}
	done, err := s.Config.Revert(r.Context(), who, v, r.URL.Query().Get("note"))
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	out := alertRuleSaved{Version: s.Config.Version(), Change: done}
	if rule, ok := s.Config.AlertRule(id); ok {
		view := s.alertRuleView(rule)
		out.Rule = &view
	}
	writeJSON(w, http.StatusOK, out)
}

// testAlertRule evaluates a rule now and answers the series it returns with the alert each would be: the
// rule in the body, or without one the rule of the path as it is kept.
func (s *Server) testAlertRule(w http.ResponseWriter, r *http.Request, _ configdb.Actor) {
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "the body is larger than 256 KiB")
		return
	}
	var rule rules.Rule
	switch {
	case len(strings.TrimSpace(string(body))) > 0:
		dec := json.NewDecoder(strings.NewReader(string(body)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&rule); err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "not an alert rule: "+err.Error())
			return
		}
		if rule.ID == "" {
			rule.ID = id
		}
		if rule.ID == "" {
			rule.ID = "test"
		}
		if strings.TrimSpace(rule.Name) == "" {
			rule.Name = rule.ID
		}
	case id == "":
		writeError(w, http.StatusBadRequest, "bad_input", "give the rule to test in the body")
		return
	default:
		var ok bool
		if rule, ok = s.Config.AlertRule(id); !ok {
			writeError(w, http.StatusNotFound, "alert_rule.not_found", "no alert rule "+id)
			return
		}
	}
	rule.Normalize()
	if err := rule.Check(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "config.invalid", "alert rule "+rule.ID+": "+err.Error())
		return
	}
	if s.Rules == nil {
		writeError(w, http.StatusServiceUnavailable, "metrics.unavailable", vm.ErrNotConfigured.Error())
		return
	}
	at := time.Now().UTC()
	series, noData, more, err := s.Rules.Try(r.Context(), rule)
	switch {
	case vm.Refused(err):
		writeError(w, http.StatusUnprocessableEntity, "alert_rule.expression", store.CleanText(err.Error(), 1000, false))
		return
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "metrics.unavailable", store.CleanText(err.Error(), 300, false))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evaluated_at": at, "series": series, "more": more, "no_data": noData,
		"for": rule.For, "effective": rule.Effective.At(at),
		"untrusted": bridge.UntrustedFields("series.series", "series.labels", "series.summary", "series.description")})
}

type importRulesIn struct {
	File   string `json:"file"`
	DryRun bool   `json:"dry_run,omitempty"`
	Note   string `json:"note,omitempty"`
}

// importAlertRules keeps the alerting rules of a rule file in Prometheus' format, as one change.
func (s *Server) importAlertRules(w http.ResponseWriter, r *http.Request, who configdb.Actor) {
	var in importRulesIn
	if !readBody(w, r, &in, 4<<20) {
		return
	}
	if strings.TrimSpace(in.File) == "" {
		writeError(w, http.StatusBadRequest, "bad_input", "file is the text of a rule file in Prometheus' format")
		return
	}
	v, ok := ifVersion(w, r)
	if !ok {
		return
	}
	list, warnings, err := rules.ParseFile([]byte(in.File))
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	named := map[string]string{} // the built-in rules by name, which an imported rule of the same name doubles
	for _, b := range rules.Builtin() {
		named[b.Name] = b.ID
	}
	for _, rule := range list {
		if slices.Contains(ruleWords, rule.ID) {
			writeError(w, http.StatusUnprocessableEntity, "alert_rule.file", "the alert "+rule.Name+" would get the id "+rule.ID+", which no rule can have; give it another name")
			return
		}
		if id, doubled := named[rule.Name]; doubled && id != rule.ID {
			warnings = append(warnings, rule.Name+": the built-in rule "+id+" has the same name; switch one of the two off")
		}
	}
	out := map[string]any{"rules": list, "warnings": append([]string{}, warnings...), "dry_run": in.DryRun}
	if in.DryRun {
		writeJSON(w, http.StatusOK, out)
		return
	}
	note := in.Note
	if note == "" {
		note = r.URL.Query().Get("note")
	}
	ch, err := s.Config.SaveAlertRules(r.Context(), who, list, note, v, false)
	if err != nil {
		s.alertRuleError(w, err)
		return
	}
	out["change"], out["version"] = ch, s.Config.Version()
	writeJSON(w, http.StatusOK, out)
}

// exportAlertRules answers the rules in force as a rule file in Prometheus' format.
func (s *Server) exportAlertRules(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	all := s.Config.AlertRules()
	file, err := rules.ExportFile(all)
	if err != nil {
		s.Log.Error("the alert rules could not be exported", "err", err)
		writeError(w, http.StatusInternalServerError, "upstream", "the alert rules could not be written as a file")
		return
	}
	on := 0
	for _, r := range all {
		if r.On() {
			on++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"file": string(file), "rules": on, "version": s.Config.Version()})
}
