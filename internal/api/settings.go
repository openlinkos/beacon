package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

func init() {
	Routes = append(Routes,
		"GET /api/v1/settings",
		"PUT /api/v1/settings",
		"POST /api/v1/settings/rules-token",
		"POST /api/v1/enrolments",
		"POST /api/v1/agent-hooks/{name}/test",
	)
}

func (s *Server) registerSettings(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/settings", s.withPrincipal("config:write|accounts:write", s.getSettings))
	mux.Handle("PUT /api/v1/settings", s.withPrincipal("accounts:write", s.updateSettings))
	mux.Handle("POST /api/v1/settings/rules-token", s.withPrincipal("accounts:write", s.rotateRulesToken))
	mux.Handle("POST /api/v1/enrolments", s.withPrincipal("machines:write", s.enrollNode))
	mux.Handle("POST /api/v1/agent-hooks/{name}/test", s.withPrincipal("accounts:write", s.testAgentHook))
	s.registerSettingsSections(mux)
	s.registerFeishuApp(mux) // feishu_app.go: the Feishu app, created by scanning
}

// mayChange reports whether p may change settings, answering a refusal. Everyone needs accounts:write and
// config:write, which people have as owners. Monitoring's own (the notification rules, the healing rules, the
// built-in probe) take no more, but for who the recipients are, which only who administers changes
// (config.ErrRecipients). The others say how people sign in and get their mail, where the vault's
// secrets may go and how long the record is kept, so whoever changes them could become anyone: they are an
// owner's, and an agent's with the owner preset (store.Principal.Administers), not a custom agent's that was
// given the two scopes. A token of its own has them by its scopes, as before.
func mayChange(w http.ResponseWriter, p store.Principal, monitoring bool) bool {
	switch {
	case !p.Has("accounts:write") || !p.Has("config:write"):
		writeError(w, http.StatusForbidden, "auth.scope", "changing or testing settings requires accounts:write and config:write"+p.RequestHint())
	case !maySettings(p, monitoring):
		writeError(w, http.StatusForbidden, "auth.scope", "the system's settings are changed by an owner, or by an owner's agent with the owner role; with your scopes you may change the sections alerting and probe"+p.RequestHint())
	default:
		return true
	}
	return false
}

// maySettings reports what mayChange does, for who only asks.
func maySettings(p store.Principal, monitoring bool) bool {
	return p.Has("accounts:write") && p.Has("config:write") && (monitoring || !p.ActsForPerson() || p.Administers())
}

// testAgentHook calls a saved hook once with a test payload, for whoever may change the settings it
// lives in.
func (s *Server) testAgentHook(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, true) {
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	out, err := s.Bridge.TestHook(r.Context(), who, r.PathValue("name"))
	if errors.Is(err, bridge.ErrNoHook) {
		writeError(w, http.StatusNotFound, "agent_hook.not_found", err.Error()+"; save the rule before testing it")
		return
	}
	if errors.Is(err, bridge.ErrBadInput) {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, _ store.Principal) {
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	writeJSON(w, http.StatusOK, s.Settings.View())
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !mayChange(w, p, false) {
		return
	}
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	var in config.SettingsInput
	if !readBody(w, r, &in, 256<<10) {
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	in.SavedBy(p, store.Cause{Run: who.Run, Reason: who.Reason})
	warning, had := s.watchAlerts(), s.Settings.Linked()
	_, view, err := s.Settings.Update(r.Context(), who.Name, who.Via, in)
	switch {
	case err == nil:
		s.unlinks(r.Context(), p, who.Via, config.LinkKind, had, nil)
		if s.Bridge != nil {
			s.Bridge.AnnounceSettingsChange(r.Context(), who, view.Version)
		}
		writeJSON(w, http.StatusOK, struct {
			config.SettingsView
			Warning string `json:"warning,omitempty"`
		}{view, warning()})
	case errors.Is(err, config.ErrSettingsConflict):
		writeError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, config.ErrRecipients):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
	}
}

// rotateRulesToken makes a new token for the rule engine and answers it once. Whoever holds it posts alerts
// as Beacon's own rules do, which start the healing rules' jobs with the rights of whoever saved them: an
// agent rotates it when it administers. A token of its own needs accounts:write, as before.
func (s *Server) rotateRulesToken(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if p.ActsForPerson() && !mayChange(w, p, false) {
		return
	}
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	tok, err := s.Settings.RotateRulesToken(r.Context(), who.Name, who.Via, store.Cause{Run: who.Run, Reason: who.Reason})
	switch {
	case err == nil:
		if s.Bridge != nil {
			s.Bridge.AnnounceRulesTokenRotated(r.Context(), who)
		}
		writeJSON(w, http.StatusOK, map[string]string{"rules_token": tok})
	case errors.Is(err, config.ErrSettingsConflict):
		writeError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("rotate rules token failed", "err", err)
		writeError(w, http.StatusInternalServerError, "settings.unavailable", "could not rotate the rule engine token")
	}
}

func (s *Server) enrollNode(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !p.Has("config:write") {
		writeError(w, http.StatusForbidden, "auth.scope", "enrolling gateway nodes requires machines:write and config:write"+p.RequestHint())
		return
	}
	var in struct {
		Kind    string `json:"kind"`
		Subject string `json:"subject"`
		Rotate  bool   `json:"rotate"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	out, err := s.Bridge.EnrollNode(r.Context(), who, in.Kind, in.Subject, in.Rotate)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, out)
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "enroll.exists", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	case errors.Is(err, bridge.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	default:
		s.Log.Error("enroll node failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}
