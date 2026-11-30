package web

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/store"
)

func (s *Server) workspaceConfigResult(w http.ResponseWriter, ch store.ConfigChange, err error) {
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, ch)
	case errors.Is(err, configdb.ErrMachineScope):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	case errors.Is(err, configdb.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "config.not_found", err.Error())
	case errors.Is(err, configdb.ErrConflict):
		workspaceError(w, http.StatusConflict, "config.conflict", err.Error())
	case errors.Is(err, configdb.ErrInvalid):
		workspaceError(w, http.StatusUnprocessableEntity, "config.invalid", err.Error())
	case errors.Is(err, configdb.ErrBadInput):
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	default:
		s.log().Error("workspace configuration mutation failed", "err", err)
		workspaceError(w, http.StatusInternalServerError, "failed", err.Error())
	}
}

// monitorIDs are the ids of the monitors Beacon holds.
func (s *Server) monitorIDs() []string {
	if s.Config == nil {
		return nil
	}
	var out []string
	for _, m := range s.Config.Monitors() {
		out = append(out, m.ID)
	}
	return out
}

var (
	utcStamp    = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`)
	utcMinute   = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}Z`)
	startedFrom = regexp.MustCompile(`^Beacon (\S+) started(?:, after (\S+?))?\.$`)
)

// localTimes writes the times recorded in UTC within text in the console's time zone and format, the
// way the audit log's Time column shows them.
func (s *Server) localTimes(text string) string {
	text = utcStamp.ReplaceAllStringFunc(text, func(m string) string {
		t, err := time.Parse(time.RFC3339Nano, m)
		if err != nil {
			return m
		}
		return s.clock(t)
	})
	return utcMinute.ReplaceAllStringFunc(text, func(m string) string {
		t, err := time.Parse("2006-01-02 15:04Z", m)
		if err != nil {
			return m
		}
		return t.In(s.loc()).Format("2006-01-02 15:04")
	})
}

// changeSummaryText says what a change event was. Beacon's own (it started on another version, a drill
// began or ended) are said in the viewer's words; a sender's summary is shown as it was sent.
func (s *Server) changeSummaryText(c store.Change) string {
	if c.Source != bridge.OwnSource {
		return c.Summary
	}
	switch c.Kind {
	case "deploy":
		if m := startedFrom.FindStringSubmatch(c.Summary); m != nil {
			if m[2] != "" {
				return s.t("Beacon %s started, after %s", m[1], m[2])
			}
			return s.t("Beacon %s started", m[1])
		}
	case "drill":
		if stamp := utcStamp.FindString(c.Summary); stamp != "" {
			if t, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				return s.t("Drill: the drill service fails on purpose until %s, then recovers by itself", s.clock(t))
			}
		}
		return s.t("Drill ended: the drill service answers again")
	}
	return c.Summary
}

func (s *Server) workspaceChanges(w http.ResponseWriter, r *http.Request, _ *viewer) {
	all := s.Store.Changes(store.ChangeFilter{Limit: maxScan})
	facets := []facet[store.Change]{
		{Param: "source", Title: s.t("Source"), Value: func(c store.Change) string { return c.Source }},
		{Param: "kind", Title: s.t("Type"), Value: func(c store.Change) string { return c.Kind }, Label: s.changeKindText},
		{Param: "service", Title: s.t("Service"), Value: func(c store.Change) string { return c.Service }},
		{Param: "machine", Title: s.t("Machine"), Value: func(c store.Change) string { return c.Machine }},
	}
	match := func(c store.Change, q string) bool {
		return contains(q, c.Summary, c.Source, c.Kind, s.changeKindText(c.Kind), c.Service, c.Machine, c.Revision, c.Object)
	}
	kept, l := filter(s, "/workspace/changes", r.URL.Query(), all, facets, match)
	rows := make([]changeItem, 0, len(kept))
	for _, c := range kept {
		source := c.Source
		if source == bridge.OwnSource {
			source = "Beacon"
		}
		rows = append(rows, changeItem{
			Time:     s.clock(c.Time),
			Source:   source,
			Kind:     s.changeKindText(c.Kind),
			Service:  c.Service,
			Machine:  c.Machine,
			Summary:  s.changeSummaryText(c),
			Href:     external(c.URL),
			PostedBy: c.PostedBy,
		})
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"changes": rows,
		"list":    l,
	})
}

type wsConfigVersionRow struct {
	Version int64  `json:"version"`
	Time    string `json:"time"`
	Who     string `json:"who"`
	Via     string `json:"via"`
	Action  string `json:"action"`
	Reverts int64  `json:"reverts,omitempty"`
	Note    string `json:"note,omitempty"`
	Summary string `json:"summary"`
}

func (s *Server) toWSConfigVersionRow(ch store.ConfigChange) wsConfigVersionRow {
	var parts []string
	for _, it := range ch.Items {
		parts = append(parts, s.configOpText(it.Op)+" "+s.configKindText(it.Kind)+" "+it.Key)
	}
	act := s.configOpText(ch.Action)
	if ch.Reverts > 0 {
		act = s.t("Revert #%d", ch.Reverts)
	}
	return wsConfigVersionRow{
		Version: ch.Version,
		Time:    s.clock(ch.Time),
		Who:     ch.Actor,
		Via:     s.via(ch.Via),
		Action:  act,
		Reverts: ch.Reverts,
		Note:    s.auditDetailText(ch.Note),
		Summary: shorten(strings.Join(parts, ", "), 200),
	}
}

func (s *Server) workspaceConfigHistory(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceJSON(w, http.StatusOK, map[string]any{"versions": []wsConfigVersionRow{}, "canRevert": false})
		return
	}
	f := configHistoryFilter(50)
	if b, err := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64); err == nil && b > 1 {
		f.Before = b
	}
	hist, _ := s.Config.History(f)
	rows := make([]wsConfigVersionRow, 0, len(hist))
	for _, ch := range hist {
		rows = append(rows, s.toWSConfigVersionRow(ch))
	}
	nextBefore := int64(0)
	if len(hist) == 50 && hist[len(hist)-1].Version > 1 {
		nextBefore = hist[len(hist)-1].Version
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"versions":   rows,
		"nextBefore": nextBefore,
		"canRevert":  v.has("config:write"),
	})
}

func (s *Server) workspaceConfigVersion(w http.ResponseWriter, r *http.Request, v *viewer) {
	n, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || n < 1 || s.Config == nil {
		workspaceError(w, http.StatusNotFound, "config.not_found", "version not found")
		return
	}
	ch, err := s.Config.Change(n)
	if err != nil {
		workspaceError(w, http.StatusNotFound, "config.not_found", "version not found")
		return
	}
	type diffItem struct {
		Kind      string     `json:"kind"`
		KindLabel string     `json:"kindLabel"`
		Key       string     `json:"key"`
		Op        string     `json:"op"`
		OpLabel   string     `json:"opLabel"`
		Lines     []diffLine `json:"lines"`
	}
	items := make([]diffItem, 0, len(ch.Items))
	for _, it := range ch.Items {
		items = append(items, diffItem{
			Kind:      it.Kind,
			KindLabel: s.configKindText(it.Kind),
			Key:       it.Key,
			Op:        it.Op,
			OpLabel:   s.configOpText(it.Op),
			Lines:     diff(pretty(it.Before), pretty(it.After)),
		})
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"change":    s.toWSConfigVersionRow(ch),
		"items":     items,
		"canRevert": v.has("config:write"),
	})
}

func (s *Server) workspaceRevertConfig(w http.ResponseWriter, r *http.Request, v *viewer) {
	n, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || n < 1 || s.Config == nil {
		workspaceError(w, http.StatusBadRequest, "bad_input", "invalid version")
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !readWorkspaceJSON(w, r, &in) {
		return
	}
	ch, err := s.Config.Revert(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, n, in.Note)
	s.workspaceConfigResult(w, ch, err)
}

// ---- System Settings & Built-in Alert Drill
