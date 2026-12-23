package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
)

// The public status pages for agents: a page's state as its public JSON has it, and the maintenance
// windows the pages announce. The page definitions are configuration (/api/v1/config/status_pages).

func init() {
	Routes = append(Routes, "GET /api/v1/status/{name}",
		"GET /api/v1/maintenance", "POST /api/v1/maintenance", "PUT /api/v1/maintenance/{id}", "DELETE /api/v1/maintenance/{id}")
}

func (s *Server) registerStatus(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/status/{name}", s.with("status:read", s.statusPage))
	mux.Handle("GET /api/v1/maintenance", s.with("status:read", s.listMaintenance))
	mux.Handle("POST /api/v1/maintenance", s.with("maintenance:write", s.scheduleMaintenance))
	mux.Handle("PUT /api/v1/maintenance/{id}", s.with("maintenance:write", s.updateMaintenance))
	mux.Handle("DELETE /api/v1/maintenance/{id}", s.with("maintenance:write", s.endMaintenance))
}

func (s *Server) statusPage(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	if s.Status == nil {
		writeError(w, http.StatusNotFound, "status.not_found", "no status pages are served")
		return
	}
	p, err := s.Status.Page(r.Context(), r.PathValue("name"), r.URL.Query().Get("lang"))
	if errors.Is(err, status.ErrNotFound) {
		writeError(w, http.StatusNotFound, "status.not_found", "no status page with this name; get_config with kind status_pages lists them")
		return
	}
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// maintenanceView is maintenance with whether it is active now and its current or next occurrence.
type maintenanceView struct {
	store.Maintenance
	Active    bool       `json:"active"`
	NextStart *time.Time `json:"next_start,omitempty"`
	NextEnd   *time.Time `json:"next_end,omitempty"`
}

func (s *Server) listMaintenance(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	now := time.Now()
	out := []maintenanceView{}
	for _, m := range s.Bridge.MaintenanceWindows() {
		v := maintenanceView{Maintenance: m, Active: m.ActiveAt(now)}
		if start, end, ok := m.Occurrence(now); ok {
			v.NextStart, v.NextEnd = &start, &end
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"maintenance": out, "strategies": store.MaintenanceStrategies})
}

func (s *Server) scheduleMaintenance(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.MaintenanceInput
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.Bridge.ScheduleMaintenance(r.Context(), who, in)
	if err != nil {
		s.maintenanceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) updateMaintenance(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		bridge.MaintenanceInput
		IfVersion int64 `json:"if_version"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	m, err := s.Bridge.UpdateMaintenance(r.Context(), r.PathValue("id"), who, in.MaintenanceInput, in.IfVersion)
	if err != nil {
		s.maintenanceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) endMaintenance(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	m, err := s.Bridge.EndMaintenance(r.Context(), r.PathValue("id"), who)
	if err != nil {
		s.maintenanceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) maintenanceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrNoMaintenance):
		writeError(w, http.StatusNotFound, "maintenance.not_found", "no maintenance window with this id")
	case errors.Is(err, bridge.ErrMaintenanceEnded):
		writeError(w, http.StatusConflict, "maintenance.ended", err.Error())
	case errors.Is(err, bridge.ErrMaintenanceChanged):
		writeError(w, http.StatusConflict, "maintenance.changed", err.Error())
	case errors.Is(err, bridge.ErrPersonsMaintenance):
		writeError(w, http.StatusForbidden, "maintenance.by_person", err.Error())
	default:
		s.opError(w, err)
	}
}
