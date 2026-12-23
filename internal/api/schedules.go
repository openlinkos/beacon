package api

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Saved jobs (sshgate/schedules.go): a person's command on machines, run by hand or on a schedule, each run
// a job. Agents use run_command, so MCP has no tools for them.

func init() {
	Routes = append(Routes, "GET /api/v1/job-schedules", "POST /api/v1/job-schedules", "GET /api/v1/job-schedules/{id}",
		"PATCH /api/v1/job-schedules/{id}", "DELETE /api/v1/job-schedules/{id}", "POST /api/v1/job-schedules/{id}/run")
}

func (s *Server) registerSchedules(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/job-schedules", s.with("sessions:read|machines:ssh", s.listSchedules))
	mux.Handle("POST /api/v1/job-schedules", s.with("machines:ssh", s.saveSchedule))
	mux.Handle("GET /api/v1/job-schedules/{id}", s.with("sessions:read|machines:ssh", s.getSchedule))
	mux.Handle("PATCH /api/v1/job-schedules/{id}", s.with("machines:ssh|machines:write", s.saveSchedule))
	mux.Handle("DELETE /api/v1/job-schedules/{id}", s.with("machines:ssh|machines:write", s.deleteSchedule))
	mux.Handle("POST /api/v1/job-schedules/{id}/run", s.with("machines:ssh", s.runSchedule))
}

func (s *Server) listSchedules(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	out, err := s.SSH.Schedules(gateActor(who))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": out})
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	v, err := s.SSH.Schedule(gateActor(who), r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// scheduleInput is a saved job as POST sends it whole and PATCH sends what changes.
type scheduleInput struct {
	Name      *string   `json:"name"`
	Command   *string   `json:"command"`
	Machines  *[]string `json:"machines"`
	Groups    *[]string `json:"groups"`
	Account   *string   `json:"account"`
	Cwd       *string   `json:"cwd"`
	Timeout   *int      `json:"timeout"`
	Cron      *string   `json:"cron"`
	Every     *int      `json:"every"`
	TimeZone  *string   `json:"time_zone"`
	Enabled   *bool     `json:"enabled"`
	IfVersion int64     `json:"if_version"`
}

func (s *Server) saveSchedule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in scheduleInput
	if !readJSON(w, r, &in) {
		return
	}
	j := store.JobSchedule{Enabled: true}
	if id := r.PathValue("id"); id != "" {
		old, err := s.SSH.Schedule(gateActor(who), id)
		if err != nil {
			s.gateError(w, err)
			return
		}
		j = old.JobSchedule
	}
	str := func(p *string, to *string) {
		if p != nil {
			*to = *p
		}
	}
	num := func(p *int, to *int) {
		if p != nil {
			*to = *p
		}
	}
	str(in.Name, &j.Name)
	str(in.Command, &j.Command)
	str(in.Account, &j.Account)
	str(in.Cwd, &j.Cwd)
	str(in.Cron, &j.Cron)
	str(in.TimeZone, &j.TimeZone)
	num(in.Timeout, &j.Timeout)
	num(in.Every, &j.Every)
	if in.Machines != nil {
		j.Machines = *in.Machines
	}
	if in.Groups != nil {
		j.Groups = *in.Groups
	}
	if in.Enabled != nil {
		j.Enabled = *in.Enabled
	}
	v, err := s.SSH.SaveSchedule(r.Context(), gateActor(who), j, in.IfVersion)
	if err != nil {
		s.gateError(w, err)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, v)
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.DeleteSchedule(r.Context(), gateActor(who), r.PathValue("id")); err != nil {
		s.gateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runSchedule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	j, err := s.SSH.RunScheduleNow(r.Context(), gateActor(who), r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}
