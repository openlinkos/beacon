package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// Self-healing (bridge/healing.go): the rules with their latest runs, which are changed as the settings'
// agents list, and a saved job run by hand from an alert.

func init() {
	Routes = append(Routes, "GET /api/v1/healing-rules", "POST /api/v1/alerts/{id}/jobs")
}

func (s *Server) registerHealing(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/healing-rules", s.withPrincipal("config:write|accounts:write", s.listHealingRules))
	mux.Handle("POST /api/v1/alerts/{id}/jobs", s.withPrincipal("machines:ssh", s.runAlertJob))
}

func (s *Server) listHealingRules(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	writeJSON(w, http.StatusOK, map[string]any{"rules": s.Bridge.HealingRules(p.Lang), "services": s.ruleServices()})
}

// ruleService is a service a rule can take the alerts of: a monitor, whose alerts have its ID for theirs, by
// its name, or one that only alerts name.
type ruleService struct {
	Service string `json:"service"`
	Name    string `json:"name,omitempty"`
}

func (s *Server) ruleServices() []ruleService {
	out := []ruleService{}
	known := map[string]bool{}
	if s.Monitors != nil {
		for _, m := range s.Monitors.Config.Monitors() {
			known[m.ID] = true
			out = append(out, ruleService{Service: m.ID, Name: m.Name})
		}
	}
	slices.SortStableFunc(out, func(a, b ruleService) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	for _, name := range s.Bridge.AlertServices() {
		if !known[name] {
			out = append(out, ruleService{Service: name})
		}
	}
	return out
}

// runAlertJob starts a saved job for an alert, which its commands get on their standard input: so whoever
// runs one may read alerts.
func (s *Server) runAlertJob(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !p.Has("status:read") {
		writeError(w, http.StatusForbidden, "auth.scope", "running a job for an alert needs machines:ssh and status:read")
		return
	}
	var in struct {
		Job             string   `json:"job"`
		Machines        []string `json:"machines"`
		ExpectedEpisode *string  `json:"expected_episode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	who, err := s.actor(r, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	if strings.TrimSpace(in.Job) == "" {
		writeError(w, http.StatusBadRequest, "bad_input", "job is the ID or the name of a saved job")
		return
	}
	j, err := s.Bridge.RunAlertJob(r.Context(), who, r.PathValue("id"), bridge.AlertJobInput{Job: in.Job, Machines: in.Machines, Episode: in.ExpectedEpisode})
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, j)
	case errors.Is(err, bridge.ErrEpisodeChanged):
		writeError(w, http.StatusConflict, "incident.changed", "the alert incident changed. Read its current evidence before retrying")
	case errors.Is(err, bridge.ErrNoJobs):
		writeError(w, http.StatusServiceUnavailable, "ssh.disabled", err.Error())
	case errors.Is(err, bridge.ErrNotFound), errors.Is(err, bridge.ErrBadInput):
		s.opError(w, err)
	default:
		s.gateError(w, err)
	}
}

// savedBy says in upd who saves the settings, for the healing rules, which are whoever's saved them: p's key
// when it is a person or an agent, or no one; the credential p came with, since an OAuth sign-in may allow less
// than the agent has; whether p is an agent, and may run jobs, as a rule that runs one does with its rights;
// whether p may change who the recipients are, which only who administers does; and the run and the reason
// who came with, for the record.
func savedBy(p store.Principal, who bridge.Actor, upd *config.SettingsInput) {
	upd.Cause = store.Cause{Run: who.Run, Reason: who.Reason}
	upd.ByAgent, upd.NoJobs, upd.SamePeople = p.Agent != "", !p.Has("machines:ssh"), !p.Administers()
	if p.ActsForPerson() {
		upd.By, upd.ByCred = p.Key(), p.Cred()
	}
}
