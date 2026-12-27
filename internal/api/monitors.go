package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/store"
)

// The monitors' routes: list them with their states, add, read, change, pause, resume, clone and remove
// one, read its latest checks, figures and events, probe it now, and keep tags. MCP's monitor tools call
// the same methods (package monitors).

var monitorRoutes = []string{
	"GET /api/v1/monitors", "POST /api/v1/monitors", "GET /api/v1/monitors/events", "POST /api/v1/monitors/bulk",
	"GET /api/v1/monitors/{id}", "PUT /api/v1/monitors/{id}", "PATCH /api/v1/monitors/{id}", "DELETE /api/v1/monitors/{id}",
	"GET /api/v1/monitors/{id}/heartbeats", "GET /api/v1/monitors/{id}/stats", "DELETE /api/v1/monitors/{id}/stats", "GET /api/v1/monitors/{id}/events",
	"GET /api/v1/monitors/{id}/screenshots/{location}/{kind}",
	"POST /api/v1/monitors/{id}/pause", "POST /api/v1/monitors/{id}/resume", "POST /api/v1/monitors/{id}/clone",
	"POST /api/v1/monitors/{id}/push-token",
	"GET /api/v1/tags", "PUT /api/v1/tags/{name}", "DELETE /api/v1/tags/{name}",
}

func init() { Routes = append(Routes, monitorRoutes...) }

// monitorRead is who may read monitors; changes take config:write.
const monitorRead = "status:read|config:write"

func (s *Server) registerMonitors(mux *http.ServeMux) {
	if s.Monitors == nil {
		return
	}
	mux.Handle("GET /api/v1/monitors", s.with(monitorRead, s.listMonitors))
	mux.Handle("POST /api/v1/monitors", s.withMonitorActor(s.createMonitor))
	mux.Handle("GET /api/v1/monitors/events", s.with(monitorRead, s.recentMonitorEvents))
	mux.Handle("POST /api/v1/monitors/bulk", s.withMonitorActor(s.bulkMonitors))
	mux.Handle("GET /api/v1/monitors/{id}", s.with(monitorRead, s.getMonitor))
	mux.Handle("PUT /api/v1/monitors/{id}", s.withMonitorActor(s.putMonitor))
	mux.Handle("PATCH /api/v1/monitors/{id}", s.withMonitorActor(s.patchMonitor))
	mux.Handle("DELETE /api/v1/monitors/{id}", s.withMonitorActor(s.deleteMonitor))
	mux.Handle("GET /api/v1/monitors/{id}/heartbeats", s.with(monitorRead, s.monitorHeartbeats))
	mux.Handle("GET /api/v1/monitors/{id}/stats", s.with(monitorRead, s.monitorStats))
	mux.Handle("DELETE /api/v1/monitors/{id}/stats", s.withMonitorActor(s.clearMonitorStats))
	mux.Handle("GET /api/v1/monitors/{id}/events", s.with(monitorRead, s.monitorEvents))
	mux.Handle("GET /api/v1/monitors/{id}/screenshots/{location}/{kind}", s.with(monitorRead, s.monitorScreenshot))
	mux.Handle("POST /api/v1/monitors/{id}/pause", s.withMonitorActor(s.pauseMonitor(true)))
	mux.Handle("POST /api/v1/monitors/{id}/resume", s.withMonitorActor(s.pauseMonitor(false)))
	mux.Handle("POST /api/v1/monitors/{id}/clone", s.withMonitorActor(s.cloneMonitor))
	mux.Handle("POST /api/v1/monitors/{id}/push-token", s.withMonitorActor(s.rotatePushToken))
	mux.Handle("GET /api/v1/tags", s.with(monitorRead, s.listTags))
	mux.Handle("PUT /api/v1/tags/{name}", s.withMonitorActor(s.putTag))
	mux.Handle("DELETE /api/v1/tags/{name}", s.withMonitorActor(s.deleteTag))
}

// monitorActor is who changes monitors, as the configuration holds them to their principal and as the
// bridge records them.
type monitorActor struct {
	config configdb.Actor
	bridge bridge.Actor
}

func (s *Server) withMonitorActor(h func(w http.ResponseWriter, r *http.Request, who monitorActor)) http.Handler {
	return s.withPrincipal("config:write", func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		b, ok := s.actorFor(w, r, p)
		if !ok {
			return
		}
		h(w, r, monitorActor{config: configdb.Actor{Name: b.Name, Via: b.Via, Run: b.Run, Reason: b.Reason, Principal: &p}, bridge: b})
	})
}

// monitorError answers the monitors' errors.
func (s *Server) monitorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, monitors.ErrNotFound):
		writeError(w, http.StatusNotFound, "monitor.not_found", err.Error())
	case errors.Is(err, monitors.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "monitor.unavailable", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "config.conflict", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.configError(w, err)
	}
}

func intParam(w http.ResponseWriter, r *http.Request, name string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		writeError(w, http.StatusBadRequest, "bad_input", name+" is "+strconv.Itoa(lo)+" to "+strconv.Itoa(hi))
		return 0, false
	}
	return n, true
}

func (s *Server) listMonitors(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	q := r.URL.Query()
	beats, ok := intParam(w, r, "beats", 0, 0, 100)
	if !ok {
		return
	}
	if st := q.Get("status"); st != "" {
		for _, x := range strings.Split(st, ",") {
			if !isStatus(x) {
				writeError(w, http.StatusBadRequest, "bad_input", "status is one or more of up, down, pending, degraded, maintenance, paused, unknown")
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, s.Monitors.List(monitors.Filter{Status: q.Get("status"), Tag: q.Get("tag"), Type: q.Get("type"),
		Parent: q.Get("group"), Query: q.Get("q"), Beats: beats}))
}

func isStatus(s string) bool {
	for _, x := range monitor.Statuses {
		if x == s {
			return true
		}
	}
	return false
}

// readMonitor reads a monitor from the body: strictly, as the configuration files are read.
func readMonitor(w http.ResponseWriter, r *http.Request) (monitor.Monitor, bool) {
	var m monitor.Monitor
	return m, readBody(w, r, &m, 256<<10)
}

func (s *Server) createMonitor(w http.ResponseWriter, r *http.Request, who monitorActor) {
	m, ok := readMonitor(w, r)
	if !ok {
		return
	}
	out, err := s.Monitors.Create(r.Context(), who.config, who.bridge, m, r.URL.Query().Get("note"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) getMonitor(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	beats, ok := intParam(w, r, "beats", 50, 0, 100)
	if !ok {
		return
	}
	d, err := s.Monitors.Get(r.PathValue("id"), beats)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) putMonitor(w http.ResponseWriter, r *http.Request, who monitorActor) {
	m, ok := readMonitor(w, r)
	if !ok {
		return
	}
	v, ok := ifVersion(w, r)
	if !ok {
		return
	}
	out, err := s.Monitors.Replace(r.Context(), who.config, r.PathValue("id"), m, r.URL.Query().Get("note"), v)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) patchMonitor(w http.ResponseWriter, r *http.Request, who monitorActor) {
	var patch json.RawMessage
	if !readBody(w, r, &patch, 256<<10) {
		return
	}
	v, ok := ifVersion(w, r)
	if !ok {
		return
	}
	out, err := s.Monitors.Patch(r.Context(), who.config, r.PathValue("id"), patch, r.URL.Query().Get("note"), v)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteMonitor(w http.ResponseWriter, r *http.Request, who monitorActor) {
	ch, err := s.Monitors.Delete(r.Context(), who.config, []string{r.PathValue("id")}, r.URL.Query().Get("note"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) bulkMonitors(w http.ResponseWriter, r *http.Request, who monitorActor) {
	var in struct {
		Action string   `json:"action"`
		IDs    []string `json:"ids"`
		Note   string   `json:"note"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var ch store.ConfigChange
	var err error
	switch in.Action {
	case "pause", "resume":
		ch, err = s.Monitors.SetPaused(r.Context(), who.config, in.IDs, in.Action == "pause", in.Note)
	case "delete":
		ch, err = s.Monitors.Delete(r.Context(), who.config, in.IDs, in.Note)
	default:
		writeError(w, http.StatusBadRequest, "bad_input", "action is pause, resume or delete")
		return
	}
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) pauseMonitor(paused bool) func(http.ResponseWriter, *http.Request, monitorActor) {
	return func(w http.ResponseWriter, r *http.Request, who monitorActor) {
		id := r.PathValue("id")
		if _, err := s.Monitors.SetPaused(r.Context(), who.config, []string{id}, paused, r.URL.Query().Get("note")); err != nil {
			s.monitorError(w, err)
			return
		}
		d, err := s.Monitors.Get(id, 0)
		if err != nil {
			s.monitorError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, d)
	}
}

func (s *Server) cloneMonitor(w http.ResponseWriter, r *http.Request, who monitorActor) {
	var in struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	out, err := s.Monitors.Clone(r.Context(), who.config, who.bridge, r.PathValue("id"), in.ID, in.Name)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) rotatePushToken(w http.ResponseWriter, r *http.Request, who monitorActor) {
	tok, err := s.Monitors.RotatePushToken(r.Context(), who.bridge, r.PathValue("id"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	out := map[string]any{"push_token": tok, "push_path": monitors.PushPath + tok.Secret}
	if u := s.Monitors.PushURL(tok.Secret); u != "" {
		out["push_url"] = u
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) monitorHeartbeats(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	limit, ok := intParam(w, r, "limit", 100, 1, 100)
	if !ok {
		return
	}
	beats, err := s.Monitors.Heartbeats(r.PathValue("id"), r.URL.Query().Get("location"), limit)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"heartbeats": beats})
}

func (s *Server) monitorEvents(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	limit, ok := intParam(w, r, "limit", 50, 1, 100)
	if !ok {
		return
	}
	evs, err := s.Monitors.Events(r.PathValue("id"), limit)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": evs})
}

// monitorScreenshot answers a screenshot's JPEG: what a location's browser saw of a monitor's page at its
// latest failed check, or its latest passed one. The page's own content, so it is served as an image
// alone: never sniffed, nothing in it run.
func (s *Server) monitorScreenshot(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	shot, err := s.Monitors.Screenshot(r.PathValue("id"), r.PathValue("location"), r.PathValue("kind"))
	switch {
	case errors.Is(err, monitors.ErrBadKind):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	case errors.Is(err, monitors.ErrNoScreenshot):
		writeError(w, http.StatusNotFound, "screenshot.not_found", err.Error())
		return
	case err != nil:
		s.monitorError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(shot.Data)))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Last-Modified", shot.At.UTC().Format(http.TimeFormat))
	h.Set("Content-Disposition", `inline; filename="`+shot.Monitor+"-"+shot.Location+"-"+shot.Kind+`.jpg"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(shot.Data)
}

func (s *Server) recentMonitorEvents(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	limit, ok := intParam(w, r, "limit", 50, 1, 500)
	if !ok {
		return
	}
	from := time.Now().Add(-7 * 24 * time.Hour)
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "from is an RFC 3339 time")
			return
		}
		from = t
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": s.Monitors.RecentEvents(from, limit)})
}

func (s *Server) monitorStats(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	st, rt, err := s.Monitors.Stats(r.Context(), r.PathValue("id"), r.URL.Query().Get("range"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": st, "response_time": rt})
}

func (s *Server) clearMonitorStats(w http.ResponseWriter, r *http.Request, who monitorActor) {
	id := r.PathValue("id")
	if err := s.Monitors.ClearStats(r.Context(), who.bridge, id); err != nil {
		s.monitorError(w, err)
		return
	}
	d, err := s.Monitors.Get(id, 0)
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) listTags(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	writeJSON(w, http.StatusOK, map[string]any{"tags": s.Monitors.Tags()})
}

func (s *Server) putTag(w http.ResponseWriter, r *http.Request, who monitorActor) {
	var in monitor.TagDef
	if !readJSON(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	if in.Name == "" {
		in.Name = name
	}
	ch, err := s.Config.SaveTag(r.Context(), who.config, name, in, r.URL.Query().Get("note"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) deleteTag(w http.ResponseWriter, r *http.Request, who monitorActor) {
	ch, err := s.Config.DeleteTag(r.Context(), who.config, r.PathValue("name"), r.URL.Query().Get("note"))
	if err != nil {
		s.monitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}
