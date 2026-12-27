package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
)

// An agent's activity callback: where Beacon sends it what people and agents do. The bridge decides who may
// set it (activity.go there).

func init() {
	Routes = append(Routes, "PUT /api/v1/agents/{name}/callback", "DELETE /api/v1/agents/{name}/callback", "POST /api/v1/agents/{name}/callback/test")
}

func (s *Server) registerCallbacks(mux *http.ServeMux) {
	mux.Handle("PUT /api/v1/agents/{name}/callback", s.recently("", s.setCallback))
	mux.Handle("DELETE /api/v1/agents/{name}/callback", s.with("", s.removeCallback))
	mux.Handle("POST /api/v1/agents/{name}/callback/test", s.recently("", s.testCallback))
}

func (s *Server) callbackError(w http.ResponseWriter, err error) {
	if errors.Is(err, bridge.ErrNoCallback) {
		writeError(w, http.StatusNotFound, "agent.no_callback", "the agent has no activity callback")
		return
	}
	s.agentError(w, err, "agent.not_found")
}

func (s *Server) setCallback(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.CallbackInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.Bridge.SetCallback(r.Context(), who, r.PathValue("name"), in)
	if err != nil {
		s.callbackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeCallback(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.Bridge.RemoveCallback(r.Context(), who, r.PathValue("name")); err != nil {
		s.callbackError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testCallback(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.Bridge.TestCallback(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.callbackError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
