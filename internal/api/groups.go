package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// User groups, teams of people that access rules and vault collections name: anyone with status:read
// lists and reads them; changing them is people management (accounts:write, which an owner has, and an agent
// or a token that was given it). Every change is audited and echoed to the alert chat.

func init() {
	Routes = append(Routes, "GET /api/v1/groups", "POST /api/v1/groups", "GET /api/v1/groups/{name}", "PATCH /api/v1/groups/{name}",
		"DELETE /api/v1/groups/{name}", "POST /api/v1/groups/{name}/members", "DELETE /api/v1/groups/{name}/members/{username}")
}

func (s *Server) registerGroups(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/groups", s.with("status:read", s.listGroups))
	mux.Handle("POST /api/v1/groups", s.with("accounts:write", s.createGroup))
	mux.Handle("GET /api/v1/groups/{name}", s.with("status:read", s.getGroup))
	mux.Handle("PATCH /api/v1/groups/{name}", s.with("accounts:write", s.updateGroup))
	mux.Handle("DELETE /api/v1/groups/{name}", s.with("accounts:write", s.deleteGroup))
	mux.Handle("POST /api/v1/groups/{name}/members", s.with("accounts:write", s.addGroupMembers))
	mux.Handle("DELETE /api/v1/groups/{name}/members/{username}", s.with("accounts:write", s.removeGroupMember))
}

// groupError maps the operations' errors on groups to HTTP answers.
func (s *Server) groupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrNoSuchPerson):
		writeError(w, http.StatusBadRequest, "group.member_unknown", err.Error())
	case errors.Is(err, bridge.ErrNotMember):
		writeError(w, http.StatusNotFound, "group.not_member", err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "group.not_found", "no group with this name")
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "group.exists", "a group with this name exists already")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "group.changed", "the group changed since it was read; read it again")
	case errors.Is(err, bridge.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("group operation failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}

func (s *Server) listGroups(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	writeJSON(w, http.StatusOK, map[string]any{"groups": s.Bridge.UserGroups()})
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	g, err := s.Bridge.UserGroup(r.PathValue("name"))
	if err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Members     []string `json:"members"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	g, err := s.Bridge.CreateUserGroup(r.Context(), who, in.Name, in.Description, in.Members)
	if err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.GroupChange
	if !readJSON(w, r, &in) || !goodVersion(w, in.IfVersion) {
		return
	}
	g, err := s.Bridge.UpdateUserGroup(r.Context(), who, r.PathValue("name"), in)
	if err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	name := r.PathValue("name")
	if err := s.Bridge.DeleteUserGroup(r.Context(), who, name); err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

func (s *Server) addGroupMembers(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Usernames []string `json:"usernames"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	g, err := s.Bridge.AddGroupMembers(r.Context(), who, r.PathValue("name"), in.Usernames)
	if err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) removeGroupMember(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	g, err := s.Bridge.RemoveGroupMember(r.Context(), who, r.PathValue("name"), r.PathValue("username"))
	if err != nil {
		s.groupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}
