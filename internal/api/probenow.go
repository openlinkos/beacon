package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
)

// The route for probing on demand: every location that probes a target probes it again at once, and the
// answer holds each location's result. The MCP tool probe_now calls the same bridge method.

func (s *Server) probeNow(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		AlertID         string  `json:"alert_id"`
		ExpectedEpisode *string `json:"expected_episode"`
		Target          string  `json:"target"`
		Module          string  `json:"module"`
		Service         string  `json:"service"`
		Wait            int     `json:"wait"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if s.Config != nil && in.Service != "" {
		if m, ok := s.Config.Monitor(in.Service); ok && (!m.Probes() || m.Paused) {
			writeError(w, http.StatusConflict, "monitor.not_probed", "only a probed monitor that is not paused can be probed now")
			return
		}
	}
	out, err := s.Bridge.ProbeNow(r.Context(), who, bridge.ProbeNowInput{AlertID: in.AlertID, Episode: in.ExpectedEpisode,
		Target: in.Target, Module: in.Module, Service: in.Service, Wait: in.Wait})
	s.probeAnswer(w, out, err)
}

// probeAnswer answers a probe on demand.
func (s *Server) probeAnswer(w http.ResponseWriter, out bridge.ProbeNow, err error) {
	switch {
	case errors.Is(err, bridge.ErrEpisodeChanged):
		writeError(w, http.StatusConflict, "incident.changed", "the alert incident changed. Read its current evidence before retrying")
	case errors.Is(err, bridge.ErrProbeBusy):
		writeError(w, http.StatusTooManyRequests, "probe.busy", err.Error())
	case errors.Is(err, bridge.ErrProbeNotFound):
		writeError(w, http.StatusNotFound, "probe.not_found", err.Error())
	case errors.Is(err, bridge.ErrProbeUnavailable):
		writeError(w, http.StatusServiceUnavailable, "probe.unavailable", err.Error())
	case errors.Is(err, bridge.ErrProbeNotRecorded):
		writeError(w, http.StatusServiceUnavailable, "probe.not_recorded", err.Error())
	case err != nil:
		s.opError(w, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}
