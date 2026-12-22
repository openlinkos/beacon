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
}

// testAgentHook calls a saved hook once with a test payload, for whoever may change the settings it
// lives in.
func (s *Server) testAgentHook(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if p.Agent != "" || !p.Has("config:write") {
		writeError(w, http.StatusForbidden, "auth.scope", "testing a healing rule requires an owner or standalone credential with accounts:write and config:write")
		return
	}
	out, err := s.Bridge.TestHook(r.Context(), bridge.ActorOf(p, viaOf(r)), r.PathValue("name"))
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

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	if p.Agent != "" {
		writeError(w, http.StatusForbidden, "auth.scope", "delegated agents cannot read system settings")
		return
	}
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	writeJSON(w, http.StatusOK, s.Settings.View())
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if p.Agent != "" || !p.Has("config:write") {
		writeError(w, http.StatusForbidden, "auth.scope", "updating system settings requires an owner or standalone credential with accounts:write and config:write")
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
	in.By = settingsBy(p)
	who := bridge.ActorOf(p, viaOf(r))
	warning := s.watchAlerts()
	_, view, err := s.Settings.Update(r.Context(), who.Name, "api", in)
	switch {
	case err == nil:
		if s.Bridge != nil {
			s.Bridge.AnnounceSettingsChange(r.Context(), who, view.Version)
		}
		writeJSON(w, http.StatusOK, struct {
			config.SettingsView
			Warning string `json:"warning,omitempty"`
		}{view, warning()})
	case errors.Is(err, config.ErrSettingsConflict):
		writeError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		writeError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
	}
}

func (s *Server) rotateRulesToken(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if p.Agent != "" {
		writeError(w, http.StatusForbidden, "auth.scope", "delegated agents cannot rotate the rule engine token")
		return
	}
	if s.Settings == nil {
		writeError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable on this instance")
		return
	}
	who := bridge.ActorOf(p, viaOf(r))
	tok, err := s.Settings.RotateRulesToken(r.Context(), who.Name, who.Via)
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
	if p.Agent != "" || !p.Has("config:write") {
		writeError(w, http.StatusForbidden, "auth.scope", "enrolling gateway nodes requires a person or standalone credential with machines:write and config:write")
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
	out, err := s.Bridge.EnrollNode(r.Context(), bridge.ActorOf(p, viaOf(r)), in.Kind, in.Subject, in.Rotate)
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
