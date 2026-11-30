package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/store"
)

// Agents. Any credential may call; the bridge decides who may manage whose agent. Custom scopes need
// accounts:write from a person or a legacy token, never from an agent, and stay within the owner's role
// and within what the caller itself may do.

func init() {
	Routes = append(Routes, "GET /api/v1/agents", "POST /api/v1/agents", "GET /api/v1/agents/{name}", "PATCH /api/v1/agents/{name}", "DELETE /api/v1/agents/{name}",
		"POST /api/v1/agents/{name}/tokens", "DELETE /api/v1/agents/{name}/grants/{id}")
}

func (s *Server) registerAgents(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/agents", s.with("", s.listAgents))
	mux.Handle("POST /api/v1/agents", s.with("", s.createAgent))
	mux.Handle("GET /api/v1/agents/{name}", s.with("", s.getAgent))
	mux.Handle("PATCH /api/v1/agents/{name}", s.with("", s.updateAgent))
	mux.Handle("DELETE /api/v1/agents/{name}", s.with("", s.deleteAgent))
	mux.Handle("POST /api/v1/agents/{name}/tokens", s.with("", s.newAgentToken))
	mux.Handle("DELETE /api/v1/agents/{name}/grants/{id}", s.with("", s.revokeAgentGrant))
}

type agentBody struct {
	Name          string    `json:"name"`
	Owner         string    `json:"owner"`
	Preset        *string   `json:"preset"`
	Scopes        []string  `json:"scopes"`
	MachineAccess *string   `json:"machine_access"`
	Machines      *[]string `json:"machines"`
	Expires       string    `json:"expires"`
}

// agentError maps an agent operation's error. notFound is the code for an agent that does not exist;
// empty means a missing name on create is bad input (a 404 on POST is not a refusal).
func (s *Server) agentError(w http.ResponseWriter, err error, notFound string) {
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "agent.exists", err.Error())
	case errors.Is(err, store.ErrNotFound):
		if notFound == "" {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		writeError(w, http.StatusNotFound, notFound, err.Error())
	case errors.Is(err, bridge.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("agent operation failed", "err", err)
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
	}
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	agents, err := s.Bridge.Agents(who, strings.TrimSpace(r.URL.Query().Get("owner")))
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	v, err := s.Bridge.Agent(who, r.PathValue("name"))
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) createAgent(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in agentBody
	if !readJSON(w, r, &in) {
		return
	}
	var ttl time.Duration
	if in.Expires != "" {
		d, err := ctl.ParseTTL(in.Expires)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		ttl = d
	}
	preset := ""
	if in.Preset != nil {
		preset = *in.Preset
	}
	agent := bridge.AgentInput{Name: strings.TrimSpace(in.Name), Owner: in.Owner, Preset: preset, TTL: ttl}
	machines, err := bridge.MachineChoice(in.MachineAccess, in.Machines)
	if err != nil {
		s.agentError(w, err, "")
		return
	}
	if machines != nil {
		agent.Machines = *machines
	}
	if preset == store.PresetCustom {
		agent.Scopes = in.Scopes
		if agent.Scopes == nil {
			agent.Scopes = []string{}
		}
	}
	out, err := s.Bridge.CreateAgent(r.Context(), who, agent)
	if err != nil {
		s.agentError(w, err, "")
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in agentBody
	if !readJSON(w, r, &in) {
		return
	}
	machines, err := bridge.MachineChoice(in.MachineAccess, in.Machines)
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	v, err := s.Bridge.UpdateAgent(r.Context(), who, r.PathValue("name"), bridge.AgentUpdate{Preset: in.Preset, Scopes: in.Scopes, Machines: machines})
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	name := r.PathValue("name")
	if err := s.Bridge.DeleteAgent(r.Context(), who, name); err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// newAgentToken gives an agent another token: {expires} (such as 90d; 30 days by default). The secret is
// in the answer, shown this once, with snippets that use it.
func (s *Server) newAgentToken(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Expires string `json:"expires"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	ttl := 30 * 24 * time.Hour
	if in.Expires != "" {
		d, err := ctl.ParseTTL(in.Expires)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		ttl = d
	}
	out, err := s.Bridge.NewAgentToken(r.Context(), who, r.PathValue("name"), ttl)
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// revokeAgentGrant ends one of an agent's OAuth sign-ins (an MCP client a person allowed).
func (s *Server) revokeAgentGrant(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	id := r.PathValue("id")
	if g, ok := s.Auth.Store.Grant(id); !ok || g.Agent != r.PathValue("name") {
		writeError(w, http.StatusNotFound, "grant.not_found", "no such sign-in of this agent")
		return
	}
	if err := s.Bridge.RevokeGrant(r.Context(), who, id); err != nil {
		s.agentError(w, err, "grant.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}
