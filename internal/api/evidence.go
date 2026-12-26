package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// The routes for working an alert: the alerts in a state (and the history of resolved ones), one alert
// with its evidence, timeline, silences and outcomes in one answer, notes on it, and the change events
// around it. MCP's list_alerts and get_alert call the same bridge methods.

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request, p store.Principal) {
	q := r.URL.Query()
	f := bridge.AlertFilter{State: q.Get("state"), Severity: q.Get("severity"), Service: q.Get("service"), Machine: q.Get("machine"), Query: q.Get("q")}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "since is an RFC 3339 time")
			return
		}
		f.Since = t
	}
	limit, ok := intParam(w, r, "limit", 100, 1, 500)
	if !ok {
		return
	}
	f.Limit = limit
	out, err := s.Bridge.ListAlerts(p, f, q.Get("before"))
	if err != nil {
		s.outcomeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAlert(w http.ResponseWriter, r *http.Request, p store.Principal) {
	d, err := s.Bridge.AlertDetail(r.Context(), p, r.PathValue("id"), r.URL.Query().Get("before"), r.URL.Query().Get("cursor"))
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// alertNotifications answers who was told of an alert, and how that went.
func (s *Server) alertNotifications(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	limit, ok := intParam(w, r, "limit", 50, 1, 200)
	if !ok {
		return
	}
	q := r.URL.Query()
	out, err := s.Bridge.NotificationRecords(r.PathValue("id"), q.Get("episode"), q.Get("before"), limit)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// raiseAlert raises an alert in the caller's name, says it anew, or ends it (resolved).
func (s *Server) raiseAlert(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.RaiseInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.Bridge.RaiseAlert(r.Context(), who, in)
	if err != nil {
		s.opError(w, err)
		return
	}
	code := http.StatusCreated
	if in.Resolved {
		code = http.StatusOK
	}
	writeJSON(w, code, out)
}

func (s *Server) silenceAlert(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Duration string `json:"duration"`
		Comment  string `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	d, err := time.ParseDuration(in.Duration)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "duration is like 30m or 4h")
		return
	}
	g, err := s.Bridge.Silence(r.Context(), r.PathValue("id"), d, who, in.Comment)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

// createSilence silences every alert that has all of the labels given, for a while: what is firing and what
// is to come. An agent's or a token's is recorded and shown, and people are still notified.
func (s *Server) createSilence(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Matchers map[string]string `json:"matchers"`
		Duration string            `json:"duration"`
		Comment  string            `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	d, err := time.ParseDuration(in.Duration)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "duration is like 30m or 4h")
		return
	}
	out, err := s.Bridge.SilenceLabels(r.Context(), in.Matchers, d, who, in.Comment)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// bulkAlerts acknowledges or silences several alerts at once, and answers what came of each.
func (s *Server) bulkAlerts(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Action   string   `json:"action"`
		IDs      []string `json:"ids"`
		Note     string   `json:"note"`
		Duration string   `json:"duration"`
		Comment  string   `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var results []bridge.AlertResult
	var err error
	switch in.Action {
	case "ack":
		results, err = s.Bridge.AckAlerts(r.Context(), in.IDs, who, in.Note)
	case "silence":
		var d time.Duration
		if d, err = time.ParseDuration(in.Duration); err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "duration is like 30m or 4h")
			return
		}
		results, err = s.Bridge.SilenceAlerts(r.Context(), in.IDs, d, who, in.Comment)
	default:
		writeError(w, http.StatusBadRequest, "bad_input", "action is ack or silence")
		return
	}
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) addNote(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Text string `json:"text"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	g, err := s.Bridge.AddNote(r.Context(), r.PathValue("id"), who, in.Text)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) checkDrillHook(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.Bridge.CheckDrillHook(r.PathValue("name"), who)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent_hook.not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) reportAgentRun(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var body bridge.AgentRunInput
	if !readJSON(w, r, &body) {
		return
	}
	run, err := s.Bridge.ReportAgentRun(r.Context(), r.PathValue("id"), r.PathValue("delivery"), who, body)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, run)
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, bridge.ErrAgentRunNotFound):
		writeError(w, http.StatusNotFound, "agent_run.not_found", err.Error())
	case errors.Is(err, bridge.ErrAgentRunConflict):
		writeError(w, http.StatusConflict, "agent_run.conflict", err.Error())
	default:
		s.opError(w, err)
	}
}

func (s *Server) listChanges(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	q := r.URL.Query()
	in := bridge.ChangeQuery{Service: q.Get("service"), Machine: q.Get("machine"), Source: q.Get("source"), Since: q.Get("since")}
	if !timeParams(w, q, &in.From, &in.To) {
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, "bad_input", "limit is 1 to 1000")
			return
		}
		in.Limit = n
	}
	cs, err := s.Bridge.ListChanges(in)
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}
