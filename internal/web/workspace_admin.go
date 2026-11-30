package web

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/sshgate"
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

// actorText says who acted in words: "cli:alice" (someone at the host's command line) reads
// "alice (command line)", and Beacon itself reads Beacon. The console's actorName does the same.
func (s *Server) actorText(raw string) string {
	if name, ok := strings.CutPrefix(raw, "cli:"); ok {
		return s.t("%s (command line)", name)
	}
	if raw == "beacon" {
		return "Beacon"
	}
	return raw
}

func (s *Server) workspaceAudit(w http.ResponseWriter, r *http.Request, v *viewer) {
	entries := s.Store.AuditLog(10000)
	s.Bridge.FilterSessionAudit(v.Principal, entries)
	facets := []facet[store.AuditEntry]{
		{Param: "actor", Title: s.t("Who"), Value: func(e store.AuditEntry) string { return e.Actor }, Label: s.actorText},
		{Param: "action", Title: s.t("Action"), Value: func(e store.AuditEntry) string { return e.Action }, Label: s.auditActionText},
		{Param: "via", Title: s.t("Channel"), Value: func(e store.AuditEntry) string { return e.Via }, Label: s.via},
	}
	match := func(e store.AuditEntry, q string) bool {
		return contains(q, e.Actor, e.Action, s.auditActionText(e.Action), e.Target, e.Detail)
	}
	kept, l := filter(s, "/workspace/audit", r.URL.Query(), entries, facets, match)
	type row struct {
		Time       string `json:"time"`
		Actor      string `json:"actor"`
		Via        string `json:"via"`
		ViaCode    string `json:"viaCode"`
		Action     string `json:"action"`
		ActionCode string `json:"actionCode"`
		Target     string `json:"target"`
		TargetText string `json:"targetText,omitempty"` // the target in words, where its recorded form is an ID
		Detail     string `json:"detail"`
		DetailSub  string `json:"detailSub,omitempty"` // the codes and fingerprints behind the detail
	}
	rows := make([]row, 0, len(kept))
	for _, e := range kept {
		target, detail, sub := s.auditWords(e)
		rows = append(rows, row{
			Time:       s.clock(e.Time),
			Actor:      e.Actor,
			Via:        s.via(e.Via),
			ViaCode:    e.Via,
			Action:     s.auditActionText(e.Action),
			ActionCode: e.Action,
			Target:     e.Target,
			TargetText: target,
			Detail:     detail,
			DetailSub:  sub,
		})
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"entries": rows,
		"list":    l,
	})
}

// auditWords says an audit entry's target and detail in people's words: an invitation by its role
// rather than its link's ID, scopes as what they let their holder do (the codes beside, muted), machine
// access, roles and presets in words, a machine's address or connector with its keys' fingerprints
// beside, a configuration version by number. Target is "" where the recorded target reads as it is.
func (s *Server) auditWords(e store.AuditEntry) (target, detail, sub string) {
	raw := strings.TrimSpace(e.Detail)
	switch e.Action {
	case "create_token":
		if scopes, access, ok := strings.Cut(raw, "; machines "); ok {
			codes := strings.Split(scopes, ",")
			return "", s.scopePurpose(codes) + " · " + s.machineAccessText(access), strings.Join(codes, " · ")
		}
	case "enroll", "enroll_rotate":
		if raw != "" && !strings.ContainsAny(raw, " ;") {
			return "", s.scopePurpose([]string{raw}), raw
		}
	case "user_invite":
		role, note, _ := strings.Cut(raw, " ")
		text := s.t("Role: %s", s.roleName(role))
		if note = strings.TrimSpace(note); note != "" {
			text = s.t("%s · note: %s", text, note)
		}
		return s.t("Invitation (%s)", s.roleName(role)), text, ""
	case "user_invite_withdraw":
		return s.t("Invitation (%s)", s.roleName(raw)), "", ""
	case "user_reset_withdraw":
		return "", s.t("Password reset link"), ""
	case "user_role":
		if before, after, ok := strings.Cut(raw, " -> "); ok {
			return "", s.roleName(before) + " → " + s.roleName(after), ""
		}
	case "agent_create":
		if f := strings.Fields(raw); len(f) >= 3 {
			return "", s.t("For %s", f[0]) + " · " + s.presetName(f[1]) + " · " + s.machineAccessText(strings.Join(f[2:], " ")), ""
		}
	case "token_machines":
		if before, after, ok := strings.Cut(raw, " -> "); ok {
			return "", s.machineAccessText(before) + " → " + s.machineAccessText(after), ""
		}
	case "machine_add":
		f := strings.Fields(raw)
		if len(f) >= 2 && f[0] == "connector" {
			return "", s.t("Connects out to Beacon"), s.keyFingerprints(f[1], f[2:])
		}
		if len(f) >= 1 && !strings.HasPrefix(f[0], "SHA256:") {
			return "", s.t("At %s", f[0]), s.keyFingerprints("", f[1:])
		}
	case "machine_connector":
		if raw != "" {
			return "", s.t("New connector key"), raw
		}
	case "machine_ssh_check":
		if id, status, ok := strings.Cut(raw, " "); ok {
			return "", s.sshCheckOutcome(status), id
		}
	case "silence":
		if span, comment, ok := strings.Cut(raw, ": "); ok {
			if d, err := time.ParseDuration(span); err == nil {
				return "", s.t("For %s: %s", s.dur(d), comment), ""
			}
		}
	case "config_import", "config_put", "config_delete", "config_revert", "import", "put", "delete", "revert":
		if kind, key, ok := strings.Cut(e.Target, " "); ok {
			target = s.configKindText(kind) + " " + key
		}
		if rest, ok := strings.CutPrefix(raw, "version "); ok {
			n, note, _ := strings.Cut(rest, ": ")
			if note = strings.TrimSpace(note); note != "" {
				return target, s.t("Version %s: %s", n, s.auditDetailText(note)), ""
			}
			return target, s.t("Version %s", n), ""
		}
		return target, s.auditDetailText(raw), ""
	}
	return "", s.auditDetailText(raw), ""
}

// machineAccessText says a machine access, as store.MachineAccess writes it, in words.
func (s *Server) machineAccessText(raw string) string {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "every machine":
		return s.t("Machine access: every machine, core ones too")
	case "all":
		return s.t("Machine access: all machines that are not core, including ones added later")
	case "none":
		return s.t("Machine access: none")
	}
	if rest, ok := strings.CutPrefix(raw, "all + "); ok {
		return s.t("Machine access: all machines that are not core, and %s", s.localTimes(rest))
	}
	if rest, ok := strings.CutPrefix(raw, "named "); ok {
		return s.t("Machine access: %s", s.localTimes(rest))
	}
	return s.localTimes(raw)
}

// keyFingerprints names a connector's key and a machine's host keys by their fingerprints.
func (s *Server) keyFingerprints(connector string, hostKeys []string) string {
	var parts []string
	if connector != "" {
		parts = append(parts, s.t("Connector key %s", connector))
	}
	if len(hostKeys) > 0 {
		parts = append(parts, s.t("Host key %s", strings.Join(hostKeys, ", ")))
	}
	return strings.Join(parts, " · ")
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

func (s *Server) workspaceGetSettings(w http.ResponseWriter, _ *http.Request, v *viewer) {
	if v.Principal.Agent != "" {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "delegated agents cannot read system settings")
		return
	}
	if s.Settings == nil {
		workspaceError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable")
		return
	}
	drillUntil := s.Store.Time(ctl.DrillKey)
	drillActive := drillUntil.After(s.now())
	drillEnds := ""
	if drillActive {
		drillEnds = s.clock(drillUntil)
	}
	// The last drill in words: when it started, when it was due to end and when it did.
	run := s.Store.DrillRun()
	drillLast := map[string]string{}
	if !run.Armed.IsZero() {
		drillLast["started"] = s.clock(run.Armed)
	}
	if !run.Until.IsZero() {
		drillLast["until"] = s.clock(run.Until)
	}
	if !run.Ended.IsZero() {
		drillLast["ended"] = s.clock(run.Ended)
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"view":        s.Settings.View(),
		"canWrite":    v.owner() && v.has("config:write"),
		"isOwner":     v.owner(),
		"drillActive": drillActive,
		"drillEnds":   drillEnds,
		"drillRun":    run,
		"drillLast":   drillLast,
		"delivery":    s.Bridge.Delivery(),
	})
}

func (s *Server) workspaceUpdateSettings(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.owner() || !v.has("config:write") {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner permissions required")
		return
	}
	if s.Settings == nil {
		workspaceError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable")
		return
	}
	var in config.SettingsInput
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	who := v.actor()
	_, view, err := s.Settings.Update(r.Context(), who.Name, "console", in)
	switch {
	case err == nil:
		s.Bridge.AnnounceSettingsChange(r.Context(), who, view.Version)
		workspaceJSON(w, http.StatusOK, view)
	case errors.Is(err, config.ErrSettingsConflict):
		workspaceError(w, http.StatusConflict, "settings.conflict", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		workspaceError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		workspaceError(w, http.StatusUnprocessableEntity, "settings.invalid", err.Error())
	}
}

func (s *Server) workspaceRotateRulesToken(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner permissions required")
		return
	}
	if s.Settings == nil {
		workspaceError(w, http.StatusServiceUnavailable, "settings.unavailable", "system settings are unavailable")
		return
	}
	who := v.actor()
	tok, err := s.Settings.RotateRulesToken(r.Context(), who.Name, "console")
	if err != nil {
		workspaceError(w, http.StatusInternalServerError, "settings.unavailable", err.Error())
		return
	}
	s.Bridge.AnnounceRulesTokenRotated(r.Context(), who)
	workspaceJSON(w, http.StatusOK, map[string]string{"rules_token": tok})
}

func (s *Server) workspaceDrill(w http.ResponseWriter, r *http.Request, v *viewer) {
	if !v.owner() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "owner permissions required")
		return
	}
	var in struct {
		Duration string `json:"duration"` // e.g. "5m", "15m" or "off"
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	durStr := strings.TrimSpace(in.Duration)
	now := s.now()
	if durStr == "off" || durStr == "" || durStr == "0" {
		if err := s.Store.SetTime(ctl.DrillKey, time.Time{}); err != nil {
			workspaceError(w, http.StatusInternalServerError, "failed", err.Error())
			return
		}
		_ = s.Store.Audit(store.AuditEntry{Time: now, Actor: v.name(), Via: "console", Action: "drill_stop"})
		workspaceJSON(w, http.StatusOK, map[string]any{"drillActive": false})
		return
	}
	d, err := time.ParseDuration(durStr)
	if err != nil || d <= 0 || d > ctl.MaxDrill {
		workspaceError(w, http.StatusBadRequest, "bad_input", "duration must be between 1s and 2h (or 'off')")
		return
	}
	until := now.Add(d)
	if err := s.Store.SetTime(ctl.DrillKey, until); err != nil {
		workspaceError(w, http.StatusInternalServerError, "failed", err.Error())
		return
	}
	_ = s.Store.Audit(store.AuditEntry{Time: now, Actor: v.name(), Via: "console", Action: "drill_start", Detail: durStr})
	workspaceJSON(w, http.StatusOK, map[string]any{
		"drillActive": true,
		"drillEnds":   s.clock(until),
		"drillRun":    s.Store.DrillRun(),
	})
}

// sshCheckOutcome says in a few words how a machine SSH check ended, as the audit log lists it; the
// machine's page says what to do about each.
func (s *Server) sshCheckOutcome(status string) string {
	switch sshgate.SSHCheckStatus(status) {
	case "started":
		return s.t("Check started")
	case sshgate.SSHCheckReady:
		return s.t("Machine SSH is ready")
	case sshgate.SSHCheckDisconnected:
		return s.t("Connector offline")
	case sshgate.SSHCheckConnectorBusy:
		return s.t("Connector busy with an earlier check")
	case sshgate.SSHCheckForwardFailed:
		return s.t("Connector could not reach the SSH service")
	case sshgate.SSHCheckUnreachable:
		return s.t("Address unreachable")
	case sshgate.SSHCheckHostKeyUnavailable:
		return s.t("No pinned host key")
	case sshgate.SSHCheckHostKeyMismatch:
		return s.t("Different host key")
	case sshgate.SSHCheckHandshakeFailed:
		return s.t("SSH handshake failed")
	case sshgate.SSHCheckAuthenticationIncomplete:
		return s.t("Certificate login did not complete")
	case sshgate.SSHCheckAuthenticationSkipped:
		return s.t("Signed in without the certificate")
	case sshgate.SSHCheckTimedOut:
		return s.t("Timed out")
	case "interrupted":
		return s.t("Interrupted")
	}
	return status
}
