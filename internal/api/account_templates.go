package api

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Account templates: a machine account (its name and a note) described once and added to many machines
// at once, chosen by name, group or label, each machine checked and recorded as its own change. Whoever
// reads machines lists them; changing and applying them is changing machines (machines:write).

func init() {
	Routes = append(Routes, "GET /api/v1/account-templates", "POST /api/v1/account-templates", "PATCH /api/v1/account-templates/{name}",
		"DELETE /api/v1/account-templates/{name}", "POST /api/v1/account-templates/{name}/apply")
}

func (s *Server) registerAccountTemplates(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/account-templates", s.with("status:read|machines:ssh", s.listAccountTemplates))
	mux.Handle("POST /api/v1/account-templates", s.with("machines:write", s.saveAccountTemplate))
	mux.Handle("PATCH /api/v1/account-templates/{name}", s.with("machines:write", s.saveAccountTemplate))
	mux.Handle("DELETE /api/v1/account-templates/{name}", s.with("machines:write", s.removeAccountTemplate))
	mux.Handle("POST /api/v1/account-templates/{name}/apply", s.with("machines:write", s.applyAccountTemplate))
}

func (s *Server) listAccountTemplates(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	writeJSON(w, http.StatusOK, map[string]any{"templates": s.SSH.AccountTemplates()})
}

// saveAccountTemplate adds a template (POST, with its name) or changes one's note (PATCH).
func (s *Server) saveAccountTemplate(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in store.AccountTemplate
	if !readJSON(w, r, &in) {
		return
	}
	add := r.PathValue("name") == ""
	if !add {
		in.Name = r.PathValue("name")
	}
	v, err := s.SSH.SaveAccountTemplate(r.Context(), gateActor(who), in, add)
	if err != nil {
		s.gateError(w, err)
		return
	}
	status := http.StatusOK
	if add {
		status = http.StatusCreated
	}
	writeJSON(w, status, v)
}

// removeAccountTemplate removes a template and says which machines keep its account.
func (s *Server) removeAccountTemplate(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	kept, err := s.SSH.RemoveAccountTemplate(r.Context(), gateActor(who), r.PathValue("name"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kept": kept})
}

// applyAccountTemplate adds a template's account to the machines selected and answers what came of each.
func (s *Server) applyAccountTemplate(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in store.MachineSelector
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.ApplyAccountTemplate(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
