package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

type wsMonitorServiceRow struct {
	Service      string         `json:"service"`
	State        string         `json:"state"`
	Tone         string         `json:"tone"`
	Since        string         `json:"since,omitempty"`
	Reason       string         `json:"reason,omitempty"`
	Checked      string         `json:"checked,omitempty"`
	Target       string         `json:"target"`
	More         string         `json:"more,omitempty"`
	Scope        string         `json:"scope"`
	Module       string         `json:"module"`
	Severity     string         `json:"severity"`
	SeverityRaw  string         `json:"severityRaw"`
	SeverityTone string         `json:"severityTone"`
	Machine      string         `json:"machine,omitempty"`
	Alert        string         `json:"alert,omitempty"`
	AlertID      string         `json:"alertId,omitempty"`
	Pages        []pageRef      `json:"pages,omitempty"`
	Editable     bool           `json:"editable"`
	EditInput    *wsMonitorEdit `json:"editInput,omitempty"`
	Sets         []string       `json:"sets,omitempty"` // the target sets that define a monitor not edited here
}

type wsMonitorEdit struct {
	Service  string `json:"service"`
	URL      string `json:"url"`
	Scope    string `json:"scope"`
	Module   string `json:"module"`
	Severity string `json:"severity"`
	Machine  string `json:"machine"`
}

type wsLocationRow struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Region       string `json:"region"`
	RegionRaw    string `json:"regionRaw"`
	Network      string `json:"network,omitempty"`
	Standby      bool   `json:"standby"`
	Expected     bool   `json:"expected"`
	Reporting    bool   `json:"reporting"`
	LastReport   string `json:"lastReport,omitempty"`
	Enrolled     bool   `json:"enrolled"`
	TokenExpires string `json:"tokenExpires,omitempty"`
	Raw          any    `json:"raw"`
}

type wsModuleRow struct {
	Name    string `json:"name"`
	Prober  string `json:"prober"`
	Timeout string `json:"timeout,omitempty"`
	Method  string `json:"method,omitempty"`
	Raw     any    `json:"raw"`
}

type wsHeartbeatRow struct {
	Name         string `json:"name"`
	Machine      string `json:"machine,omitempty"`
	MaxAge       string `json:"maxAge"`
	MaxAgeRaw    string `json:"maxAgeRaw"`
	Last         string `json:"last,omitempty"`
	State        string `json:"state"`
	Tone         string `json:"tone"`
	Severity     string `json:"severity"`
	SeverityRaw  string `json:"severityRaw"`
	SeverityTone string `json:"severityTone"`
	Description  string `json:"description,omitempty"`
	Enrolled     bool   `json:"enrolled"`
	TokenExpires string `json:"tokenExpires,omitempty"`
}

type wsResourceRow struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	KindLabel string `json:"kindLabel"`
	Expires   string `json:"expires"`
	Left      string `json:"left,omitempty"`
	Tone      string `json:"tone,omitempty"`
	Note      string `json:"note,omitempty"`
}

func (s *Server) workspaceMonitoring(w http.ResponseWriter, r *http.Request, v *viewer) {
	var version int64
	var view configdb.View
	if s.Config != nil {
		version = s.Config.Version()
		view, _ = s.Config.Get("", "")
	}
	sc := s.serviceConfig()
	now := s.now()
	pe := s.Bridge.Probes(r.Context(), sc.names, bridge.Window{From: now.Add(-monitorWindow), To: now}, maxMonitorResults)
	probeErr := ""
	if len(sc.names) > 0 {
		probeErr = pe.Error
	}
	current := sc.checksByService(pe, now)
	firing := s.firingByService()

	var services []wsMonitorServiceRow
	for _, svc := range sc.names {
		ts := sc.targets[svc]
		if len(ts) == 0 {
			continue
		}
		checks := current[svc]
		ps := checks.sampleState()
		state, tn := s.monitorState(checks, ps, pe)
		pages := slices.Clone(sc.pages[svc])
		for i := range pages {
			pages[i].Href = strings.Replace(pages[i].Href, "/console/status-pages/", "/workspace/status-pages/", 1)
		}
		row := wsMonitorServiceRow{
			Service:      svc,
			State:        state,
			Tone:         tn,
			Target:       ts[0].Target,
			Scope:        ts[0].ProbedBy,
			Module:       ts[0].Module,
			Severity:     s.severity(ts[0].Severity),
			SeverityRaw:  ts[0].Severity,
			SeverityTone: tone(ts[0].Severity),
			Pages:        pages,
		}
		if len(ts) > 1 {
			row.More = s.t("and %d more", len(ts)-1)
		}
		if ps != nil {
			if ps.since != nil {
				row.Since = s.t("since %s", s.short(*ps.since))
			}
			row.Reason = s.probeReasonText(ps.reason)
			if !ps.last.IsZero() {
				row.Checked = s.ago(ps.last)
			}
		}
		if g, ok := firing[svc]; ok {
			row.Alert, row.AlertID = g.Title, g.ID
		}
		if sc.state != nil {
			if in, ok := simpleMonitor(sc.state, svc); ok {
				row.Editable = true
				machVal := monitorMachineValue(in.Machine)
				if in.Machine != nil {
					row.Machine = in.Machine.Name
				}
				row.EditInput = &wsMonitorEdit{
					Service:  in.Service,
					URL:      in.URL,
					Scope:    in.Scope,
					Module:   in.Module,
					Severity: in.Severity,
					Machine:  machVal,
				}
			} else {
				row.Sets = serviceTargetSets(sc.state, svc)
			}
		}
		services = append(services, row)
	}
	slices.SortStableFunc(services, func(a, b wsMonitorServiceRow) int { return toneRank(b.Tone) - toneRank(a.Tone) })
	if services == nil {
		services = []wsMonitorServiceRow{}
	}

	// Token enrolment lookup for probe-<id> and heartbeat-<name>
	tokensByName := map[string]store.Token{}
	for _, tok := range s.Store.Tokens() {
		tokensByName[tok.Name] = tok
	}

	// Heartbeats with clean localized duration instead of Go's 24h0m0s
	var heartbeats []wsHeartbeatRow
	heartbeatErr := ""
	if s.Config != nil {
		hbs := s.Config.Catalog().Heartbeats
		names := make([]string, 0, len(hbs))
		for _, h := range hbs {
			names = append(names, h.Name)
		}
		last, problem := s.Bridge.LastSuccess(r.Context(), names)
		if len(names) > 0 {
			heartbeatErr = problem // said once for the list, not on every row
		}
		for _, h := range hbs {
			tok, enrolled := tokensByName["heartbeat-"+h.Name]
			row := wsHeartbeatRow{
				Name:         h.Name,
				Machine:      h.Machine,
				MaxAge:       s.dur(h.MaxAge.D()),
				MaxAgeRaw:    h.MaxAge.String(),
				Severity:     s.severity(h.Severity),
				SeverityRaw:  h.Severity,
				SeverityTone: tone(h.Severity),
				Description:  h.Description,
				Enrolled:     enrolled,
			}
			if enrolled {
				row.TokenExpires = s.day(tok.Expires)
			}
			t, ok := last[h.Name]
			switch {
			case problem != "":
				row.State = s.t("Unknown")
			case !ok:
				row.State, row.Tone = s.t("No success in 31 days"), "warning"
			case now.Sub(t) > h.MaxAge.D():
				row.State, row.Tone, row.Last = s.t("Late"), tone(h.Severity), s.ago(t)
			default:
				row.State, row.Tone, row.Last = s.t("OK"), "success", s.ago(t)
			}
			heartbeats = append(heartbeats, row)
		}
		slices.SortStableFunc(heartbeats, func(a, b wsHeartbeatRow) int { return toneRank(b.Tone) - toneRank(a.Tone) })
	}
	if heartbeats == nil {
		heartbeats = []wsHeartbeatRow{}
	}

	// Expiring resources
	var resources []wsResourceRow
	for _, x := range s.resourceStates(now) {
		row := wsResourceRow{Name: x.Name, Kind: x.Kind, KindLabel: s.resourceKindText(x.Kind),
			Expires: x.Expires, Left: x.Left, Tone: x.Tone, Note: x.Note}
		// the same thresholds as ResourceExpiring: a warning 30 days before, critical 7 days before
		if at, err := time.Parse(time.DateOnly, x.Expires); err == nil && row.Tone == "" {
			switch left := at.Sub(now); {
			case left < 7*24*time.Hour:
				row.Tone = "danger"
			case left < expiringWithin:
				row.Tone = "warning"
			}
		}
		resources = append(resources, row)
	}
	if resources == nil {
		resources = []wsResourceRow{}
	}

	// Probe locations
	var locations []wsLocationRow
	var seen map[string]time.Time
	if s.Reporting != nil {
		seen = s.Reporting()
	}
	if s.Config != nil {
		cat := s.Config.Catalog()
		for _, l := range view.Locations {
			tok, enrolled := tokensByName["probe-"+l.ID]
			row := wsLocationRow{
				ID:        l.ID,
				Name:      l.Name,
				Region:    s.regionText(l.Region),
				RegionRaw: l.Region,
				Network:   l.Network,
				Standby:   l.Standby,
				Expected:  cat.Expected(l, now),
				Enrolled:  enrolled,
				Raw:       l,
			}
			if enrolled {
				row.TokenExpires = s.day(tok.Expires)
			}
			if seen != nil {
				if at, ok := seen[l.ID]; ok {
					row.Reporting = now.Sub(at) < reportingWindow
					row.LastReport = s.ago(at)
				}
			}
			locations = append(locations, row)
		}
	}
	if locations == nil {
		locations = []wsLocationRow{}
	}

	// Probe modules
	var modules []wsModuleRow
	var parsedMods *probe.Modules
	if sc.state != nil && len(sc.state.Modules) > 0 {
		parsedMods, _ = probe.ParseModules(sc.state.Modules)
	}
	for _, name := range sortedNames(view.Modules) {
		row := wsModuleRow{Name: name, Raw: view.Modules[name]}
		if parsedMods != nil {
			if pm, ok := parsedMods.Modules[name]; ok {
				row.Prober = pm.Prober
				if pm.Timeout > 0 {
					row.Timeout = time.Duration(pm.Timeout).String()
				}
				row.Method = pm.HTTP.Method
			}
		} else if m, ok := view.Modules[name].(map[string]any); ok {
			row.Prober, _ = m["prober"].(string)
		}
		modules = append(modules, row)
	}
	if modules == nil {
		modules = []wsModuleRow{}
	}

	targetMap := make(map[string]any, len(view.Targets))
	for _, ts := range view.Targets {
		targetMap[ts.Name] = ts.Groups
	}

	draft := s.monitorDraft()
	machines := s.monitorMachineOptions(v, nil)
	workspaceJSON(w, http.StatusOK, map[string]any{
		"version":        version,
		"canWrite":       s.Config != nil && v.has("config:write"),
		"canEnroll":      v.Principal.Agent == "" && v.has("machines:write") && v.has("config:write"),
		"probeError":     probeErr,
		"heartbeatError": heartbeatErr,
		"services":       services,
		"heartbeats":     heartbeats,
		"resources":      resources,
		"locations":      locations,
		"modules":        modules,
		"targets":        targetMap,
		"scopes":         draft.scopes,
		"httpModules":    draft.modules,
		"machines":       machines,
	})
}

func (s *Server) workspaceMonitorDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	svc := r.PathValue("service")
	sc := s.serviceConfig()
	ts, ok := sc.targets[svc]
	if !ok {
		workspaceError(w, http.StatusNotFound, "not_found", "service monitor not found")
		return
	}
	now := s.now()
	pe := s.Bridge.Probes(r.Context(), []string{svc}, bridge.Window{From: now.Add(-monitorWindow), To: now}, maxMonitorResults)
	checks := currentChecks(ts, sc.activeScopes(now), pe.Results)
	pe.Results = checks.results
	state, tn := s.monitorState(checks, checks.sampleState(), pe)
	probes := s.probes(pe, now.Add(-monitorWindow), s.labels())
	for i := range probes {
		probes[i].Reason = s.probeReasonText(probes[i].Reason)
	}
	if checks.expected > 0 && !pe.Truncated && pe.Error == "" {
		missing := make([]monitorCheck, 0, len(checks.unreported))
		for check := range checks.unreported {
			missing = append(missing, check)
		}
		slices.SortFunc(missing, func(a, b monitorCheck) int {
			return cmp.Or(cmp.Compare(a.location, b.location), cmp.Compare(a.target, b.target), cmp.Compare(a.module, b.module))
		})
		for _, check := range missing {
			probes = append(probes, probeRow{
				Location: check.location,
				Instance: check.target,
				Module:   check.module,
				State:    s.t("Waiting for results"),
				Tone:     "info",
			})
		}
	}
	var alerts []serviceAlert
	for _, g := range s.Bridge.Groups(false) {
		if g.Service != svc {
			continue
		}
		a := serviceAlert{
			Title:        g.Title,
			Href:         "/workspace/alerts/" + url.PathEscape(g.ID),
			Severity:     s.severity(g.Severity),
			SeverityTone: tone(g.Severity),
			Since:        s.short(g.StartsAt),
			Status:       s.t("Firing"),
			StatusTone:   "danger",
		}
		if g.Status == "resolved" {
			a.Status, a.StatusTone = s.t("Resolved"), "success"
		}
		alerts = append(alerts, a)
		if len(alerts) == 20 {
			break
		}
	}
	var edit *wsMonitorEdit
	var sets []string
	if sc.state != nil && v.has("config:write") {
		sets = serviceTargetSets(sc.state, svc)
		if in, ok := simpleMonitor(sc.state, svc); ok {
			sets = nil
			edit = &wsMonitorEdit{
				Service:  in.Service,
				URL:      in.URL,
				Scope:    in.Scope,
				Module:   in.Module,
				Severity: in.Severity,
				Machine:  monitorMachineValue(in.Machine),
			}
		}
	}
	pages := slices.Clone(sc.pages[svc])
	for i := range pages {
		pages[i].Href = strings.Replace(pages[i].Href, "/console/status-pages/", "/workspace/status-pages/", 1)
	}
	version := int64(0)
	if sc.state != nil {
		version = sc.state.Version
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"service":    svc,
		"version":    version,
		"state":      state,
		"tone":       tn,
		"fresh":      checks.fresh,
		"expected":   checks.expected,
		"probeError": pe.Error,
		"probes":     probes,
		"targets":    s.workspaceTargetGroups(sc.state, v, svc),
		"pages":      pages,
		"alerts":     alerts,
		"editable":   edit != nil,
		"editInput":  edit,
		"sets":       sets,
		"machines":   s.monitorMachineOptions(v, nil),
	})
}

func (s *Server) workspaceSaveMonitor(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	var in struct {
		Version  int64   `json:"version"`
		Service  string  `json:"service"`
		URL      string  `json:"url"`
		Scope    string  `json:"scope"`
		Module   string  `json:"module"`
		Severity string  `json:"severity"`
		Machine  *string `json:"machine"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	draft := s.monitorDraft()
	editSvc := r.PathValue("service")
	edit := editSvc != ""
	var previous string
	var machBinding *targets.MachineBinding
	if edit {
		cur, ok := simpleMonitor(draft.state, editSvc)
		if !ok {
			workspaceError(w, http.StatusNotFound, "not_found", "routine HTTP monitor not found")
			return
		}
		previous = cur.set()
		in.Service = cur.Service
		machBinding = cur.Machine
		if in.Scope == "" {
			in.Scope = cur.Scope
		}
	}
	in.Service = strings.TrimSpace(in.Service)
	in.URL = strings.TrimSpace(in.URL)
	in.Scope = strings.TrimSpace(in.Scope)
	in.Module = strings.TrimSpace(in.Module)
	in.Severity = strings.TrimSpace(in.Severity)
	if in.Severity == "" {
		in.Severity = "warning"
	}

	switch {
	case draft.state == nil || len(draft.scopes) == 0 || len(draft.modules) == 0:
		workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Set up a probe location and an HTTP check profile first."))
		return
	case in.Version < 1 || in.Version != draft.state.Version:
		workspaceError(w, http.StatusConflict, "config.conflict", s.t("The configuration changed. Review the current options and save again."))
		return
	case !monitorName.MatchString(in.Service):
		workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Enter a service name of up to 64 characters, beginning with a lower-case letter or digit."))
		return
	case !configdb.RoutineMonitorURL(in.URL):
		workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Enter an HTTP or HTTPS URL without a query, fragment or credentials."))
		return
	case !slices.Contains(draft.modules, in.Module) || !slices.ContainsFunc(draft.scopes, func(o option) bool { return o.Value == in.Scope }):
		workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Choose one of the available check profiles and probe locations."))
		return
	case in.Severity != "warning" && in.Severity != "critical" && in.Severity != "info":
		workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Choose a severity."))
		return
	}

	if in.Machine != nil {
		choice := strings.TrimSpace(*in.Machine)
		if choice != monitorMachineValue(machBinding) {
			if !v.person() || !v.has("machines:write") {
				workspaceError(w, http.StatusForbidden, "auth.forbidden", s.t("You do not have permission to change the designated machine."))
				return
			}
			binding, ok := s.monitorMachineSelection(v, choice)
			if !ok {
				workspaceError(w, http.StatusBadRequest, "bad_input", s.t("Choose an enrolled machine from the current list."))
				return
			}
			machBinding = binding
		}
	}

	group := targets.Group{
		Targets: []string{in.URL},
		Machine: machBinding,
		Labels: map[string]string{
			"service":    in.Service,
			"module":     in.Module,
			"severity":   in.Severity,
			"visibility": "internal",
		},
	}
	note := "Add HTTP monitor " + in.Service
	if edit {
		note = "Edit HTTP monitor " + in.Service
	}
	ch, err := s.Config.SetConsoleTargetIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, previous, in.Scope, group, note, in.Version)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceDeleteMonitor(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	draft := s.monitorDraft()
	svc := r.PathValue("service")
	in, ok := simpleMonitor(draft.state, svc)
	if !ok {
		workspaceError(w, http.StatusNotFound, "not_found", "routine HTTP monitor not found")
		return
	}
	version, _ := strconv.ParseInt(r.URL.Query().Get("if_version"), 10, 64)
	if version < 1 {
		version = draft.state.Version
	}
	ch, err := s.Config.DeleteConsoleTargetIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, in.set(), "Remove HTTP monitor "+svc, version)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceSetTargetMachine(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	groupIdx, err := strconv.Atoi(r.PathValue("group"))
	if err != nil || groupIdx < 0 {
		workspaceError(w, http.StatusBadRequest, "bad_input", "invalid group index")
		return
	}
	var in configdb.TargetMachineChange
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	ch, err := s.Config.ChangeTargetMachine(r.Context(), v.Principal, "console", r.PathValue("set"), groupIdx, in)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspacePutConfig(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	kind, ok := configdb.Kind(r.PathValue("kind"))
	if !ok {
		workspaceError(w, http.StatusBadRequest, "bad_input", "unknown configuration kind")
		return
	}
	var in struct {
		Value     json.RawMessage `json:"value"`
		Note      string          `json:"note"`
		IfVersion int64           `json:"if_version"`
	}
	if !readWorkspaceJSON(w, r, &in) || len(in.Value) == 0 {
		if len(in.Value) == 0 {
			workspaceError(w, http.StatusBadRequest, "bad_input", "value is required")
		}
		return
	}
	ch, err := s.Config.PutIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, kind, r.PathValue("key"), in.Value, in.Note, in.IfVersion)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceDeleteConfig(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	kind, ok := configdb.Kind(r.PathValue("kind"))
	if !ok {
		workspaceError(w, http.StatusBadRequest, "bad_input", "unknown configuration kind")
		return
	}
	ifVer, _ := strconv.ParseInt(r.URL.Query().Get("if_version"), 10, 64)
	note := r.URL.Query().Get("note")
	ch, err := s.Config.DeleteIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, kind, r.PathValue("key"), note, ifVer)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceConfigResult(w http.ResponseWriter, ch store.ConfigChange, err error) {
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, ch)
	case errors.Is(err, configdb.ErrTargetMachineScope):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	case errors.Is(err, configdb.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "config.not_found", err.Error())
	case errors.Is(err, configdb.ErrConflict), errors.Is(err, configdb.ErrConsoleTargetExists), errors.Is(err, configdb.ErrConsoleServiceExists):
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

// ---- Status Pages & Planned Maintenance

func (s *Server) workspaceStatusPages(w http.ResponseWriter, r *http.Request, v *viewer) {
	var version int64
	if s.Config != nil {
		version = s.Config.Version()
	}
	type pageItem struct {
		Name        string             `json:"name"`
		Title       string             `json:"title"`
		PublicPath  string             `json:"publicPath"`
		URL         string             `json:"url"`
		State       string             `json:"state"`
		Tone        string             `json:"tone"`
		Components  int                `json:"components"`
		Incidents   int                `json:"incidents"`
		Maintenance int                `json:"maintenance"`
		Languages   []string           `json:"languages"`
		Definition  catalog.StatusPage `json:"definition"`
	}
	pages := []pageItem{}
	if s.Status != nil {
		for _, def := range s.Status.Pages() {
			it := pageItem{
				Name:       def.Name,
				Title:      s.pageTitle(def),
				PublicPath: "/status/" + url.PathEscape(def.Name),
				URL:        s.Status.URL(def, ""),
				Components: len(def.Components),
				Languages:  def.Langs(),
				Definition: def,
			}
			if pg, err := s.Status.Page(r.Context(), def.Name, string(s.Lang)); err == nil {
				it.State, it.Tone = s.pageState(pg.Status)
				for _, in := range pg.Incidents {
					if in.Status == "active" {
						it.Incidents++
					}
				}
				for _, mw := range pg.Maintenance {
					if mw.Status != "completed" {
						it.Maintenance++
					}
				}
			} else {
				it.State = s.t("No data")
			}
			pages = append(pages, it)
		}
	}

	now := s.now()
	ws := s.Bridge.MaintenanceWindows()
	slices.SortStableFunc(ws, func(a, b store.Maintenance) int { return a.StartsAt.Compare(b.StartsAt) })
	type maintRow struct {
		ID          string   `json:"id"`
		Title       string   `json:"title"`
		Description string   `json:"description,omitempty"`
		Services    []string `json:"services"`
		Starts      string   `json:"starts"`
		Ends        string   `json:"ends"`
		StartsISO   string   `json:"startsIso"`
		EndsISO     string   `json:"endsIso"`
		Status      string   `json:"status"`
		Tone        string   `json:"tone"`
		By          string   `json:"by"`
		CanEnd      bool     `json:"canEnd"`
	}
	var current, past []maintRow
	for _, m := range ws {
		state, tn, over := s.windowState(m, now)
		it := maintRow{
			ID:          m.ID,
			Title:       m.Title,
			Description: m.Description,
			Services:    m.Services,
			Starts:      s.short(m.StartsAt),
			Ends:        s.short(m.End()),
			StartsISO:   iso(m.StartsAt),
			EndsISO:     iso(m.End()),
			Status:      state,
			Tone:        tn,
			By:          m.CreatedBy,
			CanEnd:      !over && v.has("maintenance:write"),
		}
		if over {
			past = append(past, it)
		} else {
			current = append(current, it)
		}
	}
	slices.Reverse(past)
	if len(past) > maxPastWindows {
		past = past[:maxPastWindows]
	}
	maint := append(current, past...)
	if maint == nil {
		maint = []maintRow{}
	}

	sc := s.serviceConfig()
	availSvcs := slices.Clone(sc.names)
	if availSvcs == nil {
		availSvcs = []string{}
	}

	workspaceJSON(w, http.StatusOK, map[string]any{
		"version":           version,
		"canWrite":          s.Config != nil && v.has("config:write"),
		"canMaintain":       v.has("maintenance:write"),
		"pages":             pages,
		"maintenance":       maint,
		"availableServices": availSvcs,
	})
}

func (s *Server) workspaceStatusPageDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Status == nil {
		workspaceError(w, http.StatusNotFound, "not_found", "status pages are unavailable")
		return
	}
	def, ok := s.Status.Def(r.PathValue("name"))
	if !ok || r.PathValue("name") == "" {
		workspaceError(w, http.StatusNotFound, "not_found", "status page not found")
		return
	}
	pg, err := s.Status.Page(r.Context(), def.Name, string(s.Lang))
	if err != nil {
		workspaceError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	state, tn := s.pageState(pg.Status)
	type compItem struct {
		Name         string   `json:"name"`
		Title        string   `json:"title"`
		Group        string   `json:"group,omitempty"`
		State        string   `json:"state"`
		Tone         string   `json:"tone"`
		Availability string   `json:"availability,omitempty"`
		Services     []string `json:"services"`
	}
	comps := make([]compItem, 0, len(pg.Components))
	for _, c := range pg.Components {
		cs, ct := s.pageState(c.Status)
		av := ""
		if c.Availability != nil {
			av = fmt.Sprintf("%.2f%%", *c.Availability)
		}
		comps = append(comps, compItem{
			Name:         c.Name,
			Title:        c.Title,
			Group:        c.Group,
			State:        cs,
			Tone:         ct,
			Availability: av,
			Services:     c.Services(),
		})
	}
	version := int64(0)
	if s.Config != nil {
		version = s.Config.Version()
	}
	sc := s.serviceConfig()
	workspaceJSON(w, http.StatusOK, map[string]any{
		"name":              def.Name,
		"title":             s.pageTitle(def),
		"version":           version,
		"canWrite":          s.Config != nil && v.has("config:write"),
		"state":             state,
		"tone":              tn,
		"summary":           pg.Summary,
		"publicPath":        "/status/" + url.PathEscape(def.Name),
		"jsonPath":          "/status/" + url.PathEscape(def.Name) + ".json",
		"feedPath":          "/status/" + url.PathEscape(def.Name) + "/feed.atom",
		"badgePath":         "/status/" + url.PathEscape(def.Name) + "/badge.svg",
		"definition":        def,
		"components":        comps,
		"incidents":         pg.Incidents,
		"maintenance":       pg.Maintenance,
		"availableServices": sc.names,
	})
}

func (s *Server) workspaceSaveStatusPage(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	var in struct {
		Name      string          `json:"name"`
		Value     json.RawMessage `json:"value"`
		Note      string          `json:"note"`
		IfVersion int64           `json:"if_version"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		name = strings.TrimSpace(in.Name)
	}
	if name == "" || len(in.Value) == 0 {
		workspaceError(w, http.StatusBadRequest, "bad_input", "name and value are required")
		return
	}
	ch, err := s.Config.PutIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, configdb.KindStatus, name, in.Value, in.Note, in.IfVersion)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceDeleteStatusPage(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.Config == nil {
		workspaceError(w, http.StatusServiceUnavailable, "config.unavailable", "configuration is unavailable")
		return
	}
	ifVer, _ := strconv.ParseInt(r.URL.Query().Get("if_version"), 10, 64)
	ch, err := s.Config.DeleteIf(r.Context(), configdb.Actor{Name: v.name(), Via: "console", Principal: &v.Principal}, configdb.KindStatus, r.PathValue("name"), "Delete status page "+r.PathValue("name"), ifVer)
	s.workspaceConfigResult(w, ch, err)
}

func (s *Server) workspaceCreateMaintenance(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in bridge.MaintenanceInput
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	m, err := s.Bridge.ScheduleMaintenance(r.Context(), v.actor(), in)
	if err != nil {
		s.workspaceOperationError(w, err)
		return
	}
	workspaceJSON(w, http.StatusCreated, m)
}

func (s *Server) workspaceEndMaintenance(w http.ResponseWriter, r *http.Request, v *viewer) {
	m, err := s.Bridge.EndMaintenance(r.Context(), r.PathValue("id"), v.actor())
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusOK, m)
	case errors.Is(err, bridge.ErrNoMaintenance):
		workspaceError(w, http.StatusNotFound, "maintenance.not_found", err.Error())
	case errors.Is(err, bridge.ErrMaintenanceEnded):
		workspaceError(w, http.StatusConflict, "maintenance.ended", err.Error())
	default:
		s.workspaceOperationError(w, err)
	}
}

// wsTargetGroup is one target group of an HTTP monitor: what is checked, from which probe locations,
// and the machine responders are pointed to.
type wsTargetGroup struct {
	Set              string   `json:"set"`
	Group            int      `json:"group"`
	Scope            string   `json:"scope"`
	Module           string   `json:"module"`
	Targets          []string `json:"targets"`
	Machine          string   `json:"machine,omitempty"`
	MachineHref      string   `json:"machineHref,omitempty"`
	CanEditMachine   bool     `json:"canEditMachine"`
	MachineSelection string   `json:"machineSelection"`
}

func (s *Server) workspaceTargetGroups(st *configdb.State, v *viewer, svc string) []wsTargetGroup {
	if st == nil {
		return nil
	}
	scopes := map[string]string{}
	for _, o := range s.monitorDraft().scopes {
		scopes[o.Value] = o.Label
	}
	views := s.monitorTargetGroups(st, v, svc)
	out := make([]wsTargetGroup, 0, len(views))
	for _, file := range st.Targets.Files() {
		set := strings.TrimSuffix(file, ".yaml")
		for i, group := range st.Targets.Groups(file) {
			if group.Labels["service"] != svc || len(views) == 0 {
				continue
			}
			view := views[0]
			views = views[1:]
			row := wsTargetGroup{Set: set, Group: i, Scope: cmp.Or(scopes[view.Scope], view.Scope), Module: view.Module,
				Targets: view.Targets, Machine: view.Machine, CanEditMachine: view.Edit != "", MachineSelection: monitorMachineValue(group.Machine)}
			if group.Machine != nil && v.Principal.Reaches(group.Machine.Name) {
				row.MachineHref = "/workspace/machines/" + url.PathEscape(group.Machine.Name)
			}
			out = append(out, row)
		}
	}
	return out
}

// resourceKindText is an expiring resource's kind in people's words.
func (s *Server) resourceKindText(kind string) string {
	switch kind {
	case "vps":
		return s.t("Server")
	case "domain":
		return s.t("Domain")
	case "cert":
		return s.t("Certificate")
	case "token":
		return s.t("Token")
	case "service":
		return s.t("Service")
	}
	return kind
}

// serviceTargetSets names the target sets with a group that checks svc, in file order: where a monitor
// that the console does not edit is managed (Settings › Probing).
func serviceTargetSets(st *configdb.State, svc string) []string {
	if st == nil {
		return nil
	}
	var sets []string
	for _, file := range st.Targets.Files() {
		for _, group := range st.Targets.Groups(file) {
			if group.Labels["service"] == svc {
				sets = append(sets, strings.TrimSuffix(file, ".yaml"))
				break
			}
		}
	}
	return sets
}
