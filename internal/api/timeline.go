package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Reconstructing what happened: the timeline of any window, a command's output, a file's diff, and the
// incident bundle that exports them (bundle.go). Each reads what its reader may see, as the records' own
// routes show it.

func init() { Routes = append(Routes, timelineRoutes...) }

var timelineRoutes = []string{
	"GET /api/v1/timeline", "POST /api/v1/timeline/export", "GET /api/v1/commands/{seq}/output", "GET /api/v1/file-transfers/{id}/diff",
}

// timelineScopes are the scopes any of which reads a timeline: what each reader sees of it follows
// from which they hold.
const timelineScopes = "status:read|sessions:read|machines:ssh|kubernetes:access"

func (s *Server) registerTimeline(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/timeline", s.withPrincipal(timelineScopes, s.timeline))
	mux.Handle("POST /api/v1/timeline/export", s.withPrincipal(timelineScopes, s.exportTimeline))
	mux.Handle("GET /api/v1/commands/{seq}/output", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.commandOutput))
	mux.Handle("GET /api/v1/file-transfers/{id}/diff", s.withPrincipal("sessions:read|machines:ssh", s.transferDiff))
}

// TimelineInput is a timeline's query as the API and MCP take it: times in RFC 3339, machines and kinds
// as lists.
type TimelineInput struct {
	From     string   `json:"from,omitempty" jsonschema:"RFC 3339; an hour before to by default"`
	To       string   `json:"to,omitempty" jsonschema:"now by default; the window is at most 7 days"`
	Machines []string `json:"machines,omitempty"`
	Cluster  string   `json:"cluster,omitempty"`
	Database string   `json:"database,omitempty"`
	Actor    string   `json:"actor,omitempty" jsonschema:"a person (with their agents), person / agent, an agent or a token"`
	Run      string   `json:"run,omitempty" jsonschema:"ALERT/DELIVERY or an id: all an agent run did, over its alert's window"`
	Alert    string   `json:"alert,omitempty" jsonschema:"an alert group's id: its window, machines and services"`
	Before   string   `json:"before,omitempty" jsonschema:"with alert: how long before it started the window opens, 30m by default"`
	Kinds    []string `json:"kinds,omitempty" jsonschema:"alert, monitor, change, session, command, file, sql, kube, secret, sign_in, config, note"`
	Cursor   string   `json:"cursor,omitempty" jsonschema:"next of the page before"`
	After    string   `json:"after,omitempty" jsonschema:"instead of a window"`
	Limit    int      `json:"limit,omitempty" jsonschema:"default 100, at most 1000"`
}

// Query is the bridge's query for in.
func (in TimelineInput) Query() (bridge.TimelineQuery, error) {
	q := bridge.TimelineQuery{Machines: in.Machines, Cluster: in.Cluster, Database: in.Database, Actor: in.Actor, Run: in.Run, Alert: in.Alert, Before: in.Before,
		Kinds: in.Kinds, Cursor: in.Cursor, After: in.After, Limit: in.Limit}
	for name, v := range map[string]struct {
		s    string
		into *time.Time
	}{"from": {in.From, &q.From}, "to": {in.To, &q.To}} {
		if v.s == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, v.s)
		if err != nil {
			return q, errors.New(name + " is an RFC 3339 time, such as 2026-11-03T02:00:00Z")
		}
		*v.into = t
	}
	return q, nil
}

// list reads a list parameter given several times, or once with commas.
func list(q url.Values, name string) []string {
	var out []string
	for _, v := range q[name] {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func timelineInput(q url.Values) (TimelineInput, error) {
	in := TimelineInput{From: q.Get("from"), To: q.Get("to"), Machines: list(q, "machine"), Cluster: q.Get("cluster"), Database: q.Get("database"), Actor: q.Get("actor"),
		Run: q.Get("run"), Alert: q.Get("alert"), Before: q.Get("before"), Kinds: list(q, "kinds"), Cursor: q.Get("cursor"), After: q.Get("after")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > bridge.MaxTimelineLimit {
			return in, errors.New("limit is 1 to 1000")
		}
		in.Limit = n
	}
	return in, nil
}

// timelineError answers what reading a timeline refused.
func (s *Server) timelineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	default:
		s.opError(w, err)
	}
}

// timeline reads a page of the timeline: from and to (RFC 3339; the last hour by default, at most 7
// days), machine (several), cluster, database, actor, run, alert (with before), kinds, cursor and limit; or,
// with after instead of a window, what was recorded since.
func (s *Server) timeline(w http.ResponseWriter, r *http.Request, p store.Principal) {
	in, err := timelineInput(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	q, err := in.Query()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	page, err := s.Bridge.TimelineRecords(r.Context(), p, q)
	if err != nil {
		s.timelineError(w, err)
		return
	}
	for i, e := range page.Events {
		page.Events[i].TargetName = cmp.Or(callAsked(p.Lang, e.Type, e.Text), e.TargetName)
	}
	writeJSON(w, http.StatusOK, page)
}

// commandOutput reads a page of one command record's output: stream (stdout or stderr, of a command),
// offset and limit in characters.
func (s *Server) commandOutput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil || seq == 0 {
		writeError(w, http.StatusNotFound, "command.not_found", "no command record with this sequence number")
		return
	}
	q := r.URL.Query()
	offset, limit := 0, 0
	for name, into := range map[string]*int{"offset": &offset, "limit": &limit} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				writeError(w, http.StatusBadRequest, "bad_input", "offset and limit are whole numbers of characters")
				return
			}
			*into = n
		}
	}
	out, err := s.SSH.CommandOutputFor(r.Context(), p, seq, q.Get("stream"), offset, limit)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// transferDiff reads what a file transfer kept of the file it wrote: its hashes and its diff.
func (s *Server) transferDiff(w http.ResponseWriter, r *http.Request, p store.Principal) {
	seq, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || seq == 0 {
		writeError(w, http.StatusNotFound, "transfer.not_found", "no file transfer with this id")
		return
	}
	out, err := s.SSH.TransferDiffFor(r.Context(), p, seq)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// readTimelineBody reads an export's query: JSON, or nothing for the defaults.
func readTimelineBody(w http.ResponseWriter, r *http.Request) (TimelineInput, bool) {
	var in TimelineInput
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "the body cannot be read")
		return in, false
	}
	if strings.TrimSpace(string(body)) == "" {
		return in, true
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_input", "send JSON (Content-Type: application/json)")
		return in, false
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "the body is not valid JSON for this request: "+err.Error())
		return in, false
	}
	return in, true
}

// sessionsOf are the sessions a page's events name, in order, once each.
func sessionsOf(evs []bridge.Event) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range evs {
		if e.Session != "" && !seen[e.Session] {
			seen[e.Session] = true
			out = append(out, e.Session)
		}
	}
	return out
}
