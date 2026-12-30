package api

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/store"
)

// Agents. Any credential may call; the bridge decides who may manage whose agent: a person their own, and
// whoever holds accounts:write (an agent too) anyone's. What it gives one stays within the owner's role and
// within what the caller itself may do.

func init() {
	Routes = append(Routes, "GET /api/v1/agents", "POST /api/v1/agents", "GET /api/v1/agents/{name}", "PATCH /api/v1/agents/{name}", "DELETE /api/v1/agents/{name}",
		"POST /api/v1/agents/{name}/tokens", "DELETE /api/v1/agents/{name}/grants/{id}",
		"GET /api/v1/agents/{name}/ssh-keys", "POST /api/v1/agents/{name}/ssh-keys", "DELETE /api/v1/agents/{name}/ssh-keys")
}

func (s *Server) registerAgents(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/agents", s.with("", s.listAgents))
	mux.Handle("POST /api/v1/agents", s.recently("", s.createAgent))
	mux.Handle("GET /api/v1/agents/{name}", s.with("", s.getAgent))
	mux.Handle("PATCH /api/v1/agents/{name}", s.recently("", s.updateAgent))
	mux.Handle("DELETE /api/v1/agents/{name}", s.with("", s.deleteAgent))
	mux.Handle("POST /api/v1/agents/{name}/tokens", s.recently("", s.newAgentToken))
	mux.Handle("DELETE /api/v1/agents/{name}/grants/{id}", s.with("", s.revokeAgentGrant))
	mux.Handle("GET /api/v1/agents/{name}/ssh-keys", s.with("", s.agentKeys))
	mux.Handle("POST /api/v1/agents/{name}/ssh-keys", s.recently("", s.addAgentKey))
	mux.Handle("DELETE /api/v1/agents/{name}/ssh-keys", s.with("", s.removeAgentKey))
}

type agentBody struct {
	Name          string    `json:"name"`
	DisplayName   *string   `json:"display_name"` // what people read for the name; "" for none
	Owner         string    `json:"owner"`
	Role          *string   `json:"role"`
	Preset        *string   `json:"preset"` // the role's earlier name
	Scopes        []string  `json:"scopes"`
	MachineAccess *string   `json:"machine_access"`
	Machines      *[]string `json:"machines"`
	Expires       string    `json:"expires"`    // ctl.ParseTTL
	Disabled      *bool     `json:"disabled"`   // of a change
	Directory     *bool     `json:"directory"`  // of a change
	Until         *string   `json:"until"`      // when the agent ends, RFC 3339; "" for no end
	SSHKeys       []string  `json:"ssh_keys"`   // of a new agent: authorized_keys lines
	IfVersion     *int64    `json:"if_version"` // of a change: the version the agent was read at
}

// oneRole is what a body says under role or preset, two names of one field; nil when it has neither.
func oneRole(role, preset *string) (*string, error) {
	if role != nil && preset != nil && *role != *preset {
		return nil, fmt.Errorf("%w: role and preset are two names of the same thing; send one", bridge.ErrBadInput)
	}
	return cmp.Or(role, preset), nil
}

// ends reads until: nil when it was not sent, the zero time for no end.
func (in agentBody) ends() (*time.Time, error) {
	if in.Until == nil {
		return nil, nil
	}
	if *in.Until == "" {
		return &time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, *in.Until)
	if err != nil {
		return nil, fmt.Errorf("%w: until is a time such as 2027-01-31T00:00:00Z, or empty for no end", bridge.ErrBadInput)
	}
	return &t, nil
}

// agentError maps an agent operation's error. notFound is the code for an agent that does not exist;
// empty means a missing name on create is bad input (a 404 on POST is not a refusal).
func (s *Server) agentError(w http.ResponseWriter, err error, notFound string) {
	if personOnlyError(w, err) || recentError(w, err) {
		return
	}
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "agent.exists", err.Error())
	case errors.Is(err, store.ErrDisplayNameTaken):
		writeError(w, http.StatusConflict, "agent.display_name_taken", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "agent.changed", "the agent changed since it was read; read it again")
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
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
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
	writeJSON(w, http.StatusOK, struct {
		bridge.AgentView
		Connection bridge.Connection `json:"connection"` // for a client that signs in as it
	}{v, s.Bridge.Connection(v.Name, "")})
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
	if in.Disabled != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "disabled is for an agent that exists; PATCH /api/v1/agents/{name} sets it")
		return
	}
	if in.Directory != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "directory is for an agent that exists; PATCH /api/v1/agents/{name} sets it")
		return
	}
	role, err := oneRole(in.Role, in.Preset)
	if err != nil {
		s.agentError(w, err, "")
		return
	}
	preset := ""
	if role != nil {
		preset = *role
	}
	agent := bridge.AgentInput{Name: strings.TrimSpace(in.Name), Owner: in.Owner, Preset: preset, TTL: ttl, SSHKeys: in.SSHKeys}
	if in.DisplayName != nil {
		agent.DisplayName = *in.DisplayName
	}
	until, err := in.ends()
	if err != nil {
		s.agentError(w, err, "")
		return
	}
	if until != nil {
		agent.Until = *until
	}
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
	if !readJSON(w, r, &in) || !goodVersion(w, in.IfVersion) {
		return
	}
	machines, err := bridge.MachineChoice(in.MachineAccess, in.Machines)
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	until, err := in.ends()
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	role, err := oneRole(in.Role, in.Preset)
	if err != nil {
		s.agentError(w, err, "agent.not_found")
		return
	}
	v, err := s.Bridge.UpdateAgent(r.Context(), who, r.PathValue("name"), bridge.AgentUpdate{DisplayName: in.DisplayName, Disabled: in.Disabled, Directory: in.Directory, Preset: role, Scopes: in.Scopes, Machines: machines, Until: until, IfVersion: in.IfVersion})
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

// newAgentToken gives an agent another token: {expires} (such as 90d, or never; 30 days by default). The secret is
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

// agentKeys lists an agent's SSH keys, for its owner or an administrator: the keys with which the agent's
// own ssh, scp and rsync reach the machines it may reach (an MCP client signed in through the browser
// cannot register one itself).
func (s *Server) agentKeys(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	keys, err := s.Bridge.SSHKeys(who, r.PathValue("name"))
	if err != nil {
		s.peopleError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// addAgentKey registers a public key for an agent: {key, comment}.
func (s *Server) addAgentKey(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Key     string `json:"key"`
		Comment string `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	k, err := s.Bridge.AddSSHKey(r.Context(), who, r.PathValue("name"), in.Key, in.Comment)
	if err != nil {
		s.peopleError(w, err, "agent.not_found")
		return
	}
	writeJSON(w, http.StatusCreated, k)
}

// removeAgentKey removes one of an agent's keys, ?fingerprint=SHA256:…; what it had open closes.
func (s *Server) removeAgentKey(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	fp := r.URL.Query().Get("fingerprint")
	if fp == "" {
		writeError(w, http.StatusBadRequest, "bad_input", "give the key's fingerprint: ?fingerprint=SHA256:…")
		return
	}
	if err := s.Bridge.RemoveSSHKey(r.Context(), who, r.PathValue("name"), fp); err != nil {
		s.peopleError(w, err, "key.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "fingerprint": fp})
}
