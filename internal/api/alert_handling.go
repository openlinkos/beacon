package api

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/store"
)

// How alerts are handled once they fire: silences by matchers with their preview, the inhibit rules and the
// notification rules. The rules live in the settings (routing.inhibit, notification_rules and
// notification_default), so that each change is a version of the settings with its entry in the audit log,
// and the routes here change one rule at a time.

func init() {
	Routes = append(Routes,
		"POST /api/v1/silences/preview",
		"GET /api/v1/inhibit-rules", "POST /api/v1/inhibit-rules",
		"GET /api/v1/inhibit-rules/{id}", "PUT /api/v1/inhibit-rules/{id}", "DELETE /api/v1/inhibit-rules/{id}",
		"GET /api/v1/notification-rules", "POST /api/v1/notification-rules",
		"GET /api/v1/notification-rules/{id}", "PUT /api/v1/notification-rules/{id}", "DELETE /api/v1/notification-rules/{id}",
	)
}

func (s *Server) registerAlertHandling(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/silences/preview", s.with("alerts:write", s.previewSilence)) // as the silence it comes before
	mux.Handle("GET /api/v1/inhibit-rules", s.withPrincipal("status:read", s.listInhibitRules))
	mux.Handle("POST /api/v1/inhibit-rules", s.withPrincipal("accounts:write", s.saveInhibitRule))
	mux.Handle("GET /api/v1/inhibit-rules/{id}", s.withPrincipal("status:read", s.getInhibitRule))
	mux.Handle("PUT /api/v1/inhibit-rules/{id}", s.withPrincipal("accounts:write", s.saveInhibitRule))
	mux.Handle("DELETE /api/v1/inhibit-rules/{id}", s.withPrincipal("accounts:write", s.deleteInhibitRule))
	mux.Handle("GET /api/v1/notification-rules", s.withPrincipal("status:read", s.listNotificationRules))
	mux.Handle("POST /api/v1/notification-rules", s.withPrincipal("accounts:write", s.saveNotificationRule))
	mux.Handle("GET /api/v1/notification-rules/{id}", s.withPrincipal("status:read", s.getNotificationRule))
	mux.Handle("PUT /api/v1/notification-rules/{id}", s.withPrincipal("accounts:write", s.saveNotificationRule))
	mux.Handle("DELETE /api/v1/notification-rules/{id}", s.withPrincipal("accounts:write", s.deleteNotificationRule))
}

// ---- Silences

// silenceBody is what POST /silences and POST /silences/preview take. Matchers are a list, each a text as
// Alertmanager writes it (service="shop", env=~"prod|stage") or its API's object (name, value, isRegex,
// isEqual); or, as before there were operators, an object of labels and the values they must equal.
type silenceBody struct {
	Matchers   json.RawMessage `json:"matchers"`
	Duration   string          `json:"duration"`
	StartsAt   *time.Time      `json:"starts_at"`
	EndsAt     *time.Time      `json:"ends_at"`
	UntilEnded bool            `json:"until_ended"`
	Comment    string          `json:"comment"`
}

func readMatchers(raw json.RawMessage) (matcher.Set, error) {
	var labels map[string]string
	if json.Unmarshal(raw, &labels) == nil && labels != nil {
		for k, v := range labels {
			if v == "" {
				return nil, fmt.Errorf("the label %s needs a value; for a label an alert must not have, write the matcher %s=\"\" in a list", k, k)
			}
		}
		return matcher.FromLabels(labels)
	}
	var set matcher.Set
	if err := json.Unmarshal(raw, &set); err != nil || set == nil {
		hint := `matchers is a list such as ["alertname=\"ServiceDown\"", "service=~\"shop-.*\""], or an object of labels and their values`
		if err != nil && !strings.HasPrefix(err.Error(), "json:") {
			hint += ": " + err.Error()
		}
		return nil, errors.New(hint)
	}
	return set, nil
}

// createSilence silences every alert that matches all of the matchers given: what is firing and what is to
// come, from starts_at (now by default) for duration, until ends_at, or until somebody ends it. A standalone
// token's is recorded and shown, and people are still notified.
func (s *Server) createSilence(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var body silenceBody
	if !readJSON(w, r, &body) {
		return
	}
	ms, err := readMatchers(body.Matchers)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	in := bridge.SilenceInput{Matchers: ms, UntilEnded: body.UntilEnded, Comment: body.Comment}
	if body.Duration != "" {
		if in.Duration, err = time.ParseDuration(body.Duration); err != nil || in.Duration <= 0 {
			writeError(w, http.StatusBadRequest, "bad_input", "duration is like 30m or 4h")
			return
		}
	}
	if body.StartsAt != nil {
		in.StartsAt = *body.StartsAt
	}
	if body.EndsAt != nil {
		in.EndsAt = *body.EndsAt
	}
	out, err := s.Bridge.SilenceMatchers(r.Context(), in, who)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// previewSilence answers the firing alerts that a silence with these matchers would cover. Nothing is made.
func (s *Server) previewSilence(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	var body struct {
		Matchers json.RawMessage `json:"matchers"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ms, err := readMatchers(body.Matchers)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	out, err := s.Bridge.PreviewSilence(ms)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- The settings the rules live in

// ruleSettings reads the settings as they are, to change one rule in; ok is false when it answered.
func (s *Server) ruleSettings(w http.ResponseWriter) (config.Config, int64, bool) {
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return config.Config{}, 0, false
	}
	view := s.Settings.View()
	b, err := json.Marshal(view.Settings) // a copy of its own, as a section's patch makes one
	var cfg config.Config
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings.unavailable", "the settings cannot be read")
		return config.Config{}, 0, false
	}
	return cfg, view.Version, true
}

// saveRules saves settings in which one rule changed, as p, with note for the audit log. It answers a
// refusal, or returns the version saved.
func (s *Server) saveRules(w http.ResponseWriter, r *http.Request, p store.Principal, cfg config.Config, ifVersion int64, note string) (int64, bool) {
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return 0, false
	}
	upd := config.SettingsInput{IfVersion: ifVersion, Settings: &cfg, Note: note}
	upd.SavedBy(p, store.Cause{Run: who.Run, Reason: who.Reason})
	_, view, err := s.Settings.Update(r.Context(), who.Name, who.Via, upd)
	switch {
	case err == nil:
		if s.Bridge != nil && !store.Rehearsing(r.Context()) {
			s.Bridge.AnnounceSettingsChange(r.Context(), who, view.Version)
		}
		return view.Version, true
	case errors.Is(err, config.ErrSettingsConflict):
		writeError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, config.ErrRecipients):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
	}
	return 0, false
}

// ---- Inhibit rules

// InhibitRuleView is an inhibit rule as Alertmanager has it: while an alert that matches all of Source
// fires, the alerts that match all of Target and have the same values of the Equal labels are inhibited:
// kept and shown, and nobody is told of them.
type InhibitRuleView struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Source []string `json:"source"`
	Target []string `json:"target"`
	Equal  []string `json:"equal"`
}

func inhibitView(in config.Inhibit) InhibitRuleView {
	src, dst, _ := in.Sets()
	return InhibitRuleView{ID: in.Key(), Name: in.Name, Source: src.Strings(), Target: dst.Strings(), Equal: append([]string{}, in.Equal...)}
}

func inhibitViews(c config.Config) []InhibitRuleView {
	out := make([]InhibitRuleView, 0, len(c.Routing.Inhibit))
	for _, in := range c.Routing.Inhibit {
		out = append(out, inhibitView(in))
	}
	return out
}

func (s *Server) listInhibitRules(w http.ResponseWriter, _ *http.Request, _ store.Principal) {
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "rules": inhibitViews(cfg)})
}

func (s *Server) getInhibitRule(w http.ResponseWriter, r *http.Request, _ store.Principal) {
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	i := slices.IndexFunc(cfg.Routing.Inhibit, func(in config.Inhibit) bool { return in.Key() == r.PathValue("id") })
	if i < 0 {
		writeError(w, http.StatusNotFound, "inhibit_rule.not_found", "no inhibit rule with this id; GET /api/v1/inhibit-rules lists them")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "rule": inhibitView(cfg.Routing.Inhibit[i])})
}

// saveInhibitRule adds an inhibit rule (POST) or replaces the one of the path's id (PUT).
func (s *Server) saveInhibitRule(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	var in struct {
		Name      string   `json:"name"`
		Source    []string `json:"source"`
		Target    []string `json:"target"`
		Equal     []string `json:"equal"`
		IfVersion int64    `json:"if_version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	rule := config.Inhibit{Name: strings.TrimSpace(in.Name), SourceMatchers: in.Source, TargetMatchers: in.Target, Equal: in.Equal}
	id, note, code := r.PathValue("id"), "", http.StatusOK
	if id == "" {
		for rule.ID == "" || slices.ContainsFunc(cfg.Routing.Inhibit, func(o config.Inhibit) bool { return o.Key() == rule.ID }) {
			rule.ID = "ir-" + newRuleSuffix()
		}
		cfg.Routing.Inhibit = append(cfg.Routing.Inhibit, rule)
		note, code = "inhibit rule "+rule.ID+" added", http.StatusCreated
	} else {
		i := slices.IndexFunc(cfg.Routing.Inhibit, func(o config.Inhibit) bool { return o.Key() == id })
		if i < 0 {
			writeError(w, http.StatusNotFound, "inhibit_rule.not_found", "no inhibit rule with this id; GET /api/v1/inhibit-rules lists them")
			return
		}
		rule.ID = id
		cfg.Routing.Inhibit[i] = rule
		note = "inhibit rule " + id + " changed"
	}
	saved, ok := s.saveRules(w, r, p, cfg, cmp.Or(in.IfVersion, version), note)
	if !ok {
		return
	}
	writeJSON(w, code, map[string]any{"version": saved, "rule": inhibitView(rule)})
}

func (s *Server) deleteInhibitRule(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	i := slices.IndexFunc(cfg.Routing.Inhibit, func(o config.Inhibit) bool { return o.Key() == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "inhibit_rule.not_found", "no inhibit rule with this id; GET /api/v1/inhibit-rules lists them")
		return
	}
	cfg.Routing.Inhibit = slices.Delete(cfg.Routing.Inhibit, i, i+1)
	if !settingsVersion(w, r, &version) {
		return
	}
	if _, ok := s.saveRules(w, r, p, cfg, version, "inhibit rule "+id+" removed"); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// settingsVersion reads the query's if_version into version, when there is one; ok is false when it answered.
func settingsVersion(w http.ResponseWriter, r *http.Request, version *int64) bool {
	v, ok := ifVersion(w, r)
	if ok && v > 0 {
		*version = v
	}
	return ok
}

func newRuleSuffix() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- Notification rules

// NotificationRuleView is a notification rule: the alerts it applies to and who is told of them, how often.
// The default rule, which decides for the alerts no other rule applies to, has the id default: its recipients
// are all of them, and it shows how an alert goes out by severity (escalation) and how long an
// acknowledgement holds (ack_ttl), which are the same under every rule and are changed in the alerting
// settings.
type NotificationRuleView struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Default          bool               `json:"default"`
	Disabled         bool               `json:"disabled"`
	Severities       []string           `json:"severities"`
	Labels           []string           `json:"labels"`
	Times            []config.TimeRange `json:"times"`
	Timezone         string             `json:"timezone"`
	Recipients       []string           `json:"recipients"`
	RepeatInterval   config.Duration    `json:"repeat_interval"`
	MaxNotifications int                `json:"max_notifications"`
	// of the default rule alone
	Escalation map[string]config.Policy `json:"escalation,omitempty"`
	AckTTL     *config.Duration         `json:"ack_ttl,omitempty"`
}

func notificationView(r config.NotificationRule) NotificationRuleView {
	v := NotificationRuleView{ID: r.ID, Name: r.Name, Disabled: r.Disabled, Severities: append([]string{}, r.Severities...), Labels: append([]string{}, r.Labels...),
		Times: append([]config.TimeRange{}, r.Times...), Timezone: r.Timezone, Recipients: append([]string{}, r.Recipients...),
		RepeatInterval: r.RepeatInterval, MaxNotifications: r.MaxNotifications}
	for i := range v.Times {
		v.Times[i].Days = append([]string{}, v.Times[i].Days...)
	}
	return v
}

func defaultNotificationView(c config.Config) NotificationRuleView {
	ttl := c.AckTTL
	return NotificationRuleView{ID: config.DefaultRuleID, Default: true, Severities: []string{}, Labels: []string{}, Times: []config.TimeRange{}, Recipients: recipientNames(c),
		RepeatInterval: c.DefaultNotification.RepeatInterval, MaxNotifications: c.DefaultNotification.MaxNotifications, Escalation: c.Escalation, AckTTL: &ttl}
}

func recipientNames(c config.Config) []string {
	out := make([]string, 0, len(c.Feishu.OnCall))
	for _, p := range c.Feishu.OnCall {
		out = append(out, p.Name)
	}
	return out
}

func (s *Server) listNotificationRules(w http.ResponseWriter, _ *http.Request, _ store.Principal) {
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	rules := make([]NotificationRuleView, 0, len(cfg.NotificationRules))
	for _, r := range cfg.NotificationRules {
		rules = append(rules, notificationView(r))
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "rules": rules, "default": defaultNotificationView(cfg), "recipients": recipientNames(cfg)})
}

func (s *Server) getNotificationRule(w http.ResponseWriter, r *http.Request, _ store.Principal) {
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if id == config.DefaultRuleID {
		writeJSON(w, http.StatusOK, map[string]any{"version": version, "rule": defaultNotificationView(cfg)})
		return
	}
	i := slices.IndexFunc(cfg.NotificationRules, func(o config.NotificationRule) bool { return o.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "notification_rule.not_found", "no notification rule with this id; GET /api/v1/notification-rules lists them")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "rule": notificationView(cfg.NotificationRules[i]), "position": i})
}

// saveNotificationRule adds a rule (POST) or replaces the one of the path's id (PUT); position is where it
// stands among the rules, the first being asked first (0; by default the end for a new rule, and where it
// stood for one that is changed). Of the default rule only the repeats are changed here.
func (s *Server) saveNotificationRule(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	var in struct {
		Name             string             `json:"name"`
		Disabled         bool               `json:"disabled"`
		Severities       []string           `json:"severities"`
		Labels           []string           `json:"labels"`
		Times            []config.TimeRange `json:"times"`
		Timezone         string             `json:"timezone"`
		Recipients       []string           `json:"recipients"`
		RepeatInterval   config.Duration    `json:"repeat_interval"`
		MaxNotifications int                `json:"max_notifications"`
		Position         *int               `json:"position"`
		IfVersion        int64              `json:"if_version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if id == config.DefaultRuleID {
		if in.Name != "" || in.Disabled || len(in.Severities)+len(in.Labels)+len(in.Times)+len(in.Recipients) > 0 || in.Timezone != "" || in.Position != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "the default rule takes repeat_interval and max_notifications; its recipients, escalation and ack_ttl are in the alerting settings (PATCH /api/v1/settings/alerting)")
			return
		}
		cfg.DefaultNotification = config.Repeat{RepeatInterval: in.RepeatInterval, MaxNotifications: in.MaxNotifications}
		saved, ok := s.saveRules(w, r, p, cfg, cmp.Or(in.IfVersion, version), "the default notification rule's repeats changed")
		if ok {
			cfg.DefaultNotification = config.Repeat{RepeatInterval: in.RepeatInterval, MaxNotifications: in.MaxNotifications}
			writeJSON(w, http.StatusOK, map[string]any{"version": saved, "rule": defaultNotificationView(cfg)})
		}
		return
	}
	rule := config.NotificationRule{Name: strings.TrimSpace(in.Name), Disabled: in.Disabled, Severities: in.Severities, Labels: in.Labels, Times: in.Times, Timezone: in.Timezone,
		Recipients: in.Recipients, Repeat: config.Repeat{RepeatInterval: in.RepeatInterval, MaxNotifications: in.MaxNotifications}}
	rules, at, note, code := cfg.NotificationRules, len(cfg.NotificationRules), "", http.StatusOK
	if id == "" {
		for rule.ID == "" || slices.ContainsFunc(rules, func(o config.NotificationRule) bool { return o.ID == rule.ID }) {
			rule.ID = "nr-" + newRuleSuffix()
		}
		note, code = "notification rule "+rule.Name+" added", http.StatusCreated
	} else {
		i := slices.IndexFunc(rules, func(o config.NotificationRule) bool { return o.ID == id })
		if i < 0 {
			writeError(w, http.StatusNotFound, "notification_rule.not_found", "no notification rule with this id; GET /api/v1/notification-rules lists them")
			return
		}
		rule.ID, at = id, i
		rules = slices.Delete(slices.Clone(rules), i, i+1)
		note = "notification rule " + rule.Name + " changed"
	}
	if in.Position != nil {
		at = *in.Position
	}
	if at < 0 || at > len(rules) {
		writeError(w, http.StatusBadRequest, "bad_input", fmt.Sprintf("position is between 0, the rule asked first, and %d", len(rules)))
		return
	}
	cfg.NotificationRules = slices.Insert(slices.Clone(rules), at, rule)
	saved, ok := s.saveRules(w, r, p, cfg, cmp.Or(in.IfVersion, version), note)
	if !ok {
		return
	}
	writeJSON(w, code, map[string]any{"version": saved, "rule": notificationView(rule), "position": at})
}

func (s *Server) deleteNotificationRule(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	cfg, version, ok := s.ruleSettings(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if id == config.DefaultRuleID {
		writeError(w, http.StatusBadRequest, "bad_input", "the default rule decides for the alerts no other rule applies to, and stays")
		return
	}
	i := slices.IndexFunc(cfg.NotificationRules, func(o config.NotificationRule) bool { return o.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "notification_rule.not_found", "no notification rule with this id; GET /api/v1/notification-rules lists them")
		return
	}
	name := cfg.NotificationRules[i].Name
	cfg.NotificationRules = slices.Delete(cfg.NotificationRules, i, i+1)
	if !settingsVersion(w, r, &version) {
		return
	}
	if _, ok := s.saveRules(w, r, p, cfg, version, "notification rule "+name+" removed"); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}
