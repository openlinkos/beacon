package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

type wsChannelState struct {
	Enabled     bool   `json:"enabled"`
	Paused      bool   `json:"paused"`
	PausedSince string `json:"pausedSince,omitempty"`
	Address     string `json:"address,omitempty"`
	HostKey     string `json:"hostKey,omitempty"`
	CAKey       string `json:"caKey,omitempty"`
	CanManage   bool   `json:"canManage"`
	CanResume   bool   `json:"canResume"`
}

type wsMachineItem struct {
	Name           string         `json:"name"`
	Address        string         `json:"address"`
	DisplayAddress string         `json:"displayAddress"`
	Connector      bool           `json:"connector"`
	Connected      bool           `json:"connected"`
	ConnectorTone  string         `json:"connectorTone,omitempty"`
	User           string         `json:"user"`
	Critical       bool           `json:"critical"`
	Note           string         `json:"note,omitempty"`
	HostKey        string         `json:"hostKey,omitempty"`
	Added          string         `json:"added"`
	AddedBy        string         `json:"addedBy,omitempty"`
	Version        int64          `json:"version"`
	Registration   string         `json:"registration"`
	Reachable      bool           `json:"reachable"`
	State          string         `json:"state"`
	StateTone      string         `json:"stateTone,omitempty"`
	CanTerminal    bool           `json:"canTerminal"`
	TerminalReason string         `json:"terminalReason,omitempty"`
	Sessions24h    int            `json:"sessions24h"`
	Last           *wsLastSession `json:"last,omitempty"`
}

// wsMachine is a machine as the console shows it: its address alone (a connector's is that it connects
// out), its connection state apart from it, and whether the viewer may open a browser terminal to it,
// with the reason when not.
func (s *Server) wsMachine(m sshgate.MachineView, v *viewer) wsMachineItem {
	_, connTone := s.connector(m)
	conn := !m.Connector || (m.Connected != nil && *m.Connected)
	address := m.Address
	state, tone := s.t("Direct connection"), ""
	if m.Connector {
		address = s.t("Connects out")
		state, tone = s.t("Not connected"), "warning"
		if conn {
			state, tone = s.t("Connected since %s", s.short(m.ConnectedSince)), "success"
		}
	}
	reason := s.terminalReason(m, v)
	return wsMachineItem{
		Name:           m.Name,
		Address:        m.Address,
		DisplayAddress: address,
		Connector:      m.Connector,
		Connected:      conn,
		ConnectorTone:  connTone,
		User:           m.User,
		Critical:       m.Critical,
		Note:           m.Note,
		HostKey:        m.HostKey,
		Added:          s.clock(m.Added),
		AddedBy:        m.AddedBy,
		Version:        m.Version,
		Registration:   m.Registration,
		Reachable:      m.Reachable,
		State:          state,
		StateTone:      tone,
		CanTerminal:    reason == "",
		TerminalReason: reason,
	}
}

// terminalReason says why the viewer cannot open a browser terminal to m now ("" when they can).
func (s *Server) terminalReason(m sshgate.MachineView, v *viewer) string {
	switch {
	case s.SSH == nil:
		return s.t("The SSH channel is off")
	case !v.person():
		return s.t("Only a person signed in with their own account opens a browser terminal")
	case !v.has("machines:ssh"):
		return s.t("Your role does not sign in to machines")
	case !m.Reachable && m.Critical:
		return s.t("A core machine: only people and agents who name it can reach it")
	case !m.Reachable:
		return s.t("This machine is outside your machine access")
	case disconnected(m):
		return s.t("Machine not connected: start the connector on the machine")
	}
	return ""
}

// wsLastSession is a machine's latest session in words: when, who and what, and its ID when the
// viewer may open it.
type wsLastSession struct {
	ID      string `json:"id,omitempty"`
	Ago     string `json:"ago"`
	Who     string `json:"who"`
	WhoKind string `json:"whoKind,omitempty"`
	What    string `json:"what"`
}

// wsSessionRow is a session as the console lists it, in people's words: who (a person, an agent or a
// token), how they came (the browser terminal, their own ssh, MCP or the API) and what they did.
type wsSessionRow struct {
	ID       string `json:"id"`
	Href     string `json:"href,omitempty"`
	Who      string `json:"who"`
	WhoKind  string `json:"whoKind,omitempty"`
	Via      string `json:"via"`
	Machine  string `json:"machine"`
	What     string `json:"what"`
	Command  string `json:"command,omitempty"`
	Started  string `json:"started"`
	Ago      string `json:"ago"`
	Duration string `json:"duration,omitempty"`
	Exit     string `json:"exit,omitempty"`
	Failed   bool   `json:"failed"`
	Open     bool   `json:"open"`
}

// sessionWhoKind is the kind of principal that held a session: person, agent or token ("" when
// unknown).
func sessionWhoKind(principal string) string {
	kind, _, _ := strings.Cut(principal, ":")
	switch kind {
	case "user":
		return "person"
	case "agent", "token":
		return kind
	}
	return ""
}

// sessionViaText says how a session came to the machine: the console's browser terminal, or the
// person's or agent's own ssh, MCP or the API.
func (s *Server) sessionViaText(via string) string {
	if via == "console" {
		return s.t("Browser terminal")
	}
	return s.via(via)
}

func (s *Server) wsSessionRow(rec store.SessionRecord, details bool) wsSessionRow {
	row := wsSessionRow{
		ID: rec.ID, Who: rec.Agent, WhoKind: sessionWhoKind(rec.Principal), Via: s.sessionViaText(rec.Via),
		Machine: rec.Machine, What: s.kind(rec.Kind), Started: s.clock(rec.Started), Ago: s.ago(rec.Started),
		Exit: s.exit(rec.Exit), Failed: rec.Exit != nil && *rec.Exit != 0, Open: rec.Ended.IsZero(),
	}
	if details {
		row.Href = "/workspace/sessions/" + url.PathEscape(rec.ID)
		row.Command = shorten(rec.Command, 160)
	}
	if !rec.Ended.IsZero() {
		row.Duration = s.dur(rec.Ended.Sub(rec.Started))
	}
	return row
}

func (s *Server) wsChannel(v *viewer) wsChannelState {
	st := wsChannelState{
		Enabled:   s.SSH != nil,
		CanManage: v.has("machines:write"),
		CanResume: v.person() && v.has("machines:write"),
	}
	if s.SSH != nil {
		st.Paused = s.SSH.Paused()
		if !s.SSH.PausedSince().IsZero() {
			st.PausedSince = s.t("since %s (%s)", s.clock(s.SSH.PausedSince()), s.dur(s.now().Sub(s.SSH.PausedSince())))
		}
		st.Address = s.SSH.PublicAddress()
		st.HostKey = s.SSH.HostKey()
		st.CAKey = s.SSH.CAPublicKey()
	}
	return st
}

func (s *Server) workspaceMachines(w http.ResponseWriter, r *http.Request, v *viewer) {
	ch := s.wsChannel(v)
	ms := s.machineList(v)
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if search != "" {
		needle := strings.ToLower(search)
		ms = slices.DeleteFunc(ms, func(m sshgate.MachineView) bool { return !contains(needle, m.Name, m.Address, m.Note) })
	}

	since := s.now().Add(-24 * time.Hour)
	counts, last := map[string]int{}, map[string]store.SessionRecord{}
	listed := map[string]bool{}
	for _, m := range ms {
		listed[m.Name] = true
	}
	walked := 0
	permit := s.Store.SessionAccess(v.Principal)
	s.Store.EachSession(func(rec store.SessionRecord) bool {
		walked++
		if listed[rec.Machine] && permit.Visible(rec) {
			if !rec.Started.Before(since) {
				counts[rec.Machine]++
			}
			if _, ok := last[rec.Machine]; !ok {
				last[rec.Machine] = rec
			}
		}
		return walked < maxScan && (len(last) < len(listed) || !rec.Started.Before(since))
	})

	rows := make([]wsMachineItem, 0, len(ms))
	for _, m := range ms {
		item := s.wsMachine(m, v)
		item.Sessions24h = counts[m.Name]
		if rec, ok := last[m.Name]; ok {
			item.Last = &wsLastSession{Ago: s.ago(rec.Started), Who: rec.Agent, WhoKind: sessionWhoKind(rec.Principal), What: s.kind(rec.Kind)}
			if permit.Details() {
				item.Last.ID = rec.ID
			}
		}
		rows = append(rows, item)
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"channel":  ch,
		"machines": rows,
	})
}

func (s *Server) workspaceAddMachine(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	var in sshgate.MachineInput
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	added, err := s.SSH.Add(r.Context(), v.gate(), in)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	setup := ""
	connectorScript := ""
	hostKeyPending := false
	if added.Connector != nil {
		connectorScript = added.Connector.Script
		hostKeyPending = added.Connector.HostKeyPending
	} else {
		setup = dialSetup(added.TrustedUserCAKey, added.Machine.User)
	}
	workspaceJSON(w, http.StatusCreated, map[string]any{
		"machine":          added.Machine,
		"trustedUserCaKey": added.TrustedUserCAKey,
		"setupScript":      setup,
		"connectorScript":  connectorScript,
		"hostKeyPending":   hostKeyPending,
	})
}

func (s *Server) workspaceMachineDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	name := r.PathValue("name")
	var found *sshgate.MachineView
	for _, x := range s.machineList(v) {
		if x.Name == name {
			found = &x
			break
		}
	}
	if found == nil {
		workspaceError(w, http.StatusNotFound, "machine.not_found", "machine not found")
		return
	}
	m := *found

	cliCmd, cliCfg := "", ""
	if v.person() && m.Reachable && len(v.Account.SSHKeys) > 0 {
		cliCfg = s.Bridge.PersonalSSHConfig(v.actor(), m.Name)
		if cliCfg != "" {
			cliCmd = "ssh -F " + sshgate.PersonalConfigPath + " beacon-" + m.Name
		}
	}
	setupScript := ""
	if s.SSH != nil && !m.Connector {
		setupScript = dialSetup(s.SSH.CAPublicKey(), m.User)
	}

	permit := s.Store.SessionAccess(v.Principal)
	details := permit.Details()
	recs := s.Store.Sessions(50, func(rec store.SessionRecord) bool {
		return rec.Machine == name && permit.Visible(rec)
	})
	sessions := make([]wsSessionRow, 0, len(recs))
	var commands []commandItem
	for i, rec := range recs {
		sessions = append(sessions, s.wsSessionRow(rec, details))
		if !details || i >= 20 {
			continue
		}
		switch rec.Kind {
		case "exec", "file":
			commands = append(commands, commandItem{
				At:      s.clock(rec.Started),
				Agent:   rec.Agent,
				Command: rec.Command,
				Exit:    s.exit(rec.Exit),
				Failed:  rec.Exit != nil && *rec.Exit != 0,
				Href:    "/workspace/sessions/" + rec.ID,
			})
		case "shell":
			if s.SSH != nil {
				if tr, err := s.SSH.SessionFor(v.Principal, rec.ID); err == nil {
					for j := len(tr.Commands) - 1; j >= 0; j-- {
						c := tr.Commands[j]
						commands = append(commands, commandItem{
							At:      s.clock(c.Started),
							Agent:   rec.Agent,
							Command: c.Command,
							Exit:    s.exit(c.Exit),
							Took:    s.took(c.Ms),
							Failed:  c.Exit != nil && *c.Exit != 0,
							Href:    "/workspace/sessions/" + rec.ID,
						})
					}
				}
			}
		}
	}
	if commands == nil {
		commands = []commandItem{}
	}

	var history store.MachineHistory
	if s.SSH != nil {
		history, _ = s.SSH.MachineHistory(name, 0, 30)
	}
	// Each version of the machine's settings in words: what changed, who changed it and when.
	type revisionRow struct {
		Version  int64  `json:"version"`
		Time     string `json:"time"`
		Who      string `json:"who"`
		Via      string `json:"via,omitempty"`
		Change   string `json:"change"`
		User     string `json:"user"`
		Critical bool   `json:"critical"`
		Note     string `json:"note,omitempty"`
	}
	revisions := make([]revisionRow, 0, len(history.Revisions))
	for _, rev := range history.Revisions {
		revisions = append(revisions, revisionRow{
			Version: rev.Version, Time: s.clock(rev.At), Who: rev.Actor, Via: s.via(rev.Via),
			Change: s.machineRevisionName(rev.Action, rev.Restored),
			User:   rev.Metadata.User, Critical: rev.Metadata.Critical, Note: rev.Metadata.Note,
		})
	}

	workspaceJSON(w, http.StatusOK, map[string]any{
		"machine":        s.wsMachine(m, v),
		"canWrite":       v.has("machines:write"),
		"canCheck":       s.SSH != nil && !s.SSH.Paused() && v.person() && v.has("machines:ssh") && m.Reachable,
		"hasPersonalKey": v.person() && len(v.Account.SSHKeys) > 0,
		"cliCommand":     cliCmd,
		"cliConfig":      cliCfg,
		"setupScript":    setupScript,
		"sessionDetails": details,
		"sessions":       sessions,
		"commands":       commands,
		"history":        revisions,
	})
}

func (s *Server) workspaceUpdateMachine(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	var in sshgate.MachineUpdate
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	mv, err := s.SSH.Update(r.Context(), v.gate(), r.PathValue("name"), in)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, mv)
}

func (s *Server) workspaceReplaceMachineKey(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	name := r.PathValue("name")
	var cur *sshgate.MachineView
	for _, m := range s.machineList(v) {
		if m.Name == name {
			cur = &m
			break
		}
	}
	if cur == nil {
		workspaceError(w, http.StatusNotFound, "machine.not_found", "machine not found")
		return
	}
	if cur.Connector {
		workspaceError(w, http.StatusBadRequest, "bad_input", "connector machines pin their host key when connecting")
		return
	}
	added, err := s.SSH.Add(r.Context(), v.gate(), sshgate.MachineInput{
		Name:     cur.Name,
		Address:  cur.Address,
		User:     cur.User,
		Critical: cur.Critical,
		Note:     cur.Note,
		Replace:  true,
	})
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"machine":        added.Machine,
		"oldFingerprint": cur.HostKey,
		"newFingerprint": added.Machine.HostKey,
	})
}

func (s *Server) workspaceSetMachineConnector(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	mv, err := s.SSH.SetConnector(r.Context(), v.gate(), r.PathValue("name"), in.Key)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, mv)
}

func (s *Server) workspaceCheckMachineSSH(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	if !v.person() {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "person sign-in required")
		return
	}
	var in struct {
		Registration string `json:"registration"`
	}
	if r.ContentLength != 0 && !readWorkspaceJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.CheckSSH(r.Context(), v.gate(), r.PathValue("name"), in.Registration)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	res := s.machineCheckResult(out)
	workspaceJSON(w, http.StatusOK, map[string]any{
		"status": out.Status,
		"ready":  res.Ready,
		"title":  res.Title,
		"detail": res.Detail,
		"at":     res.At,
	})
}

func (s *Server) workspaceRestoreMachine(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	var in sshgate.MachineRestore
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	mv, err := s.SSH.RestoreMachine(r.Context(), v.gate(), r.PathValue("name"), in)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	workspaceJSON(w, http.StatusOK, mv)
}

func (s *Server) workspaceRemoveMachine(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	if err := s.SSH.Remove(r.Context(), v.gate(), r.PathValue("name")); err != nil {
		s.workspaceGateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workspaceSSHPause(paused bool) func(*Server, http.ResponseWriter, *http.Request, *viewer) {
	return func(s *Server, w http.ResponseWriter, r *http.Request, v *viewer) {
		if s.SSH == nil {
			workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
			return
		}
		if err := s.SSH.SetPaused(r.Context(), v.gate(), paused); err != nil {
			s.workspaceGateError(w, err)
			return
		}
		workspaceJSON(w, http.StatusOK, s.wsChannel(v))
	}
}

func (s *Server) workspaceSessions(w http.ResponseWriter, r *http.Request, v *viewer) {
	permit := s.Store.SessionAccess(v.Principal)
	recs := s.Store.Sessions(maxScan, permit.Visible)
	details := permit.Details()
	exits := map[string]string{"ok": s.t("Succeeded"), "failed": s.t("Failed"), "open": s.t("No end recorded"), "none": s.t("No exit status")}
	facets := []facet[store.SessionRecord]{
		{Param: "agent", Title: s.t("Who"), Value: func(r store.SessionRecord) string { return r.Agent }},
		{Param: "machine", Title: s.t("Machine"), Value: func(r store.SessionRecord) string { return r.Machine }},
		{Param: "kind", Title: s.t("Kind"), Value: func(r store.SessionRecord) string { return r.Kind }, Label: s.kind},
		{Param: "via", Title: s.t("Via"), Value: func(r store.SessionRecord) string { return r.Via }, Label: s.sessionViaText},
		{Param: "exit", Title: s.t("Result"), Value: s.exitClass, Order: []string{"ok", "failed", "open", "none"}, Label: func(val string) string { return exits[val] }},
		{Param: "day", Title: s.t("Day"), Value: func(r store.SessionRecord) string { return s.day(r.Started) }, Order: days(recs, s.day)},
	}
	match := func(rec store.SessionRecord, q string) bool {
		return contains(q, rec.ID, rec.Agent, rec.Machine) || (details && contains(q, rec.Command))
	}
	kept, l := filter(s, "/workspace/sessions", r.URL.Query(), recs, facets, match)
	rows := make([]wsSessionRow, 0, len(kept))
	for _, rec := range kept {
		rows = append(rows, s.wsSessionRow(rec, details))
	}
	workspaceJSON(w, http.StatusOK, map[string]any{
		"sessions": rows,
		"details":  details,
		"list":     l,
	})
}

func (s *Server) workspaceSessionDetail(w http.ResponseWriter, r *http.Request, v *viewer) {
	if s.SSH == nil {
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "SSH channel is disabled")
		return
	}
	id := r.PathValue("id")
	tr, err := s.SSH.SessionDetailFor(r.Context(), v.Principal, id)
	if err != nil {
		s.workspaceGateError(w, err)
		return
	}
	a := access{OK: true, Viewer: v, Principal: v.Principal, SessionDetail: true}
	p := s.sessionPage(r, tr, a)
	workspaceJSON(w, http.StatusOK, map[string]any{
		"id":                p.ID,
		"heading":           s.t("%s's session on %s", p.Agent, p.Machine),
		"agent":             p.Agent,
		"whoKind":           sessionWhoKind(tr.Principal),
		"via":               s.sessionViaText(tr.Via),
		"recordingNote":     p.RecordingNote,
		"recordingReadNote": p.RecordingReadNote,
		"transcriptNote":    p.TranscriptNote,
		"machine":           p.Machine,
		"kind":              p.Kind,
		"command":           p.Command,
		"started":           p.Started,
		"ended":             p.Ended,
		"duration":          p.Duration,
		"exit":              p.Exit,
		"failed":            p.Failed,
		"open":              p.Open,
		"commands":          p.Commands,
		"outputs":           p.Outputs,
		"recordingUrl":      p.Recording,
		"recordingState":    p.RecordingState,
		"transcriptState":   p.TranscriptState,
		"canShare":          v.owner() && v.person() && s.Pages != nil && s.Pages.Signer != nil,
	})
}

// ---- Unified SSH Keys Hub

func (s *Server) workspaceSSHKeys(w http.ResponseWriter, _ *http.Request, v *viewer) {
	type keyRow struct {
		Holder      string `json:"holder"`
		Agent       string `json:"agent,omitempty"`
		Owner       string `json:"owner,omitempty"`
		Kind        string `json:"kind"` // personal, agent, token
		Fingerprint string `json:"fingerprint"`
		Comment     string `json:"comment,omitempty"`
		Key         string `json:"key"`
		Added       string `json:"added,omitempty"`
		CanRemove   bool   `json:"canRemove"`
	}
	var personal []keyRow
	if keys, err := s.Bridge.SSHKeys(v.actor(), ""); err == nil {
		kind := "personal"
		if !v.person() {
			kind = "token"
		}
		for _, k := range keys {
			added := ""
			if !k.Added.IsZero() {
				added = s.clock(k.Added)
			}
			personal = append(personal, keyRow{
				Holder:      v.name(),
				Kind:        kind,
				Fingerprint: k.Fingerprint,
				Comment:     k.Comment,
				Key:         k.Key,
				Added:       added,
				CanRemove:   true,
			})
		}
	}
	if personal == nil {
		personal = []keyRow{}
	}

	var agentKeys []keyRow
	var agentChoices []string
	if agents, err := s.Bridge.Agents(v.actor(), ""); err == nil {
		for _, ag := range agents {
			agentChoices = append(agentChoices, ag.Name)
			for _, k := range ag.SSHKeys {
				added := ""
				if !k.Added.IsZero() {
					added = s.clock(k.Added)
				}
				agentKeys = append(agentKeys, keyRow{
					Holder:      ag.Owner + " / " + ag.Name,
					Agent:       ag.Name,
					Owner:       ag.Owner,
					Kind:        "agent",
					Fingerprint: k.Fingerprint,
					Comment:     k.Comment,
					Key:         k.Key,
					Added:       added,
					CanRemove:   true,
				})
			}
		}
	}
	if agentKeys == nil {
		agentKeys = []keyRow{}
	}
	if agentChoices == nil {
		agentChoices = []string{}
	}

	hostKey, hostFP, caKey, caFP, address := "", "", "", "", ""
	if s.Settings != nil {
		sv := s.Settings.View()
		hostKey = sv.SSH.HostPublicKey
		hostFP = sv.SSH.HostFingerprint
		caKey = sv.SSH.CAPublicKey
		caFP = sv.SSH.CAFingerprint
		address = sv.Settings.SSH.PublicAddress
	} else if s.SSH != nil {
		hostKey = s.SSH.HostKey()
		caKey = s.SSH.CAPublicKey()
		address = s.SSH.PublicAddress()
	}

	jumpSnippet := ""
	if v.person() && len(personal) > 0 {
		for _, m := range s.machineList(v) {
			if m.Reachable {
				if cfg := s.Bridge.PersonalSSHConfig(v.actor(), m.Name); cfg != "" {
					jumpSnippet = cfg
					break
				}
			}
		}
	}

	workspaceJSON(w, http.StatusOK, map[string]any{
		"canAddPersonal": s.SSH != nil && v.has("machines:ssh"),
		"personalKeys":   personal,
		"agentKeys":      agentKeys,
		"agentChoices":   agentChoices,
		"sshAddress":     address,
		"hostPublicKey":  hostKey,
		"hostKeyFP":      hostFP,
		"caPublicKey":    caKey,
		"caKeyFP":        caFP,
		"jumpConfig":     jumpSnippet,
		"jumpConfigPath": sshgate.PersonalConfigPath,
	})
}

func (s *Server) workspaceAddSSHKey(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Agent   string `json:"agent"`
		Key     string `json:"key"`
		Comment string `json:"comment"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	if in.Agent == "" && !v.has("machines:ssh") {
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "machines:ssh permission required")
		return
	}
	k, err := s.Bridge.AddSSHKey(r.Context(), v.actor(), strings.TrimSpace(in.Agent), in.Key, in.Comment)
	switch {
	case err == nil:
		workspaceJSON(w, http.StatusCreated, k)
	case errors.Is(err, store.ErrExists):
		workspaceError(w, http.StatusConflict, "key.exists", s.t("That SSH key is already registered."))
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceRemoveSSHKey(w http.ResponseWriter, r *http.Request, v *viewer) {
	fp := strings.TrimSpace(r.URL.Query().Get("fingerprint"))
	agent := strings.TrimSpace(r.URL.Query().Get("agent"))
	if fp == "" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "fingerprint is required")
		return
	}
	err := s.Bridge.RemoveSSHKey(r.Context(), v.actor(), agent, fp)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrNotFound):
		workspaceError(w, http.StatusNotFound, "key.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", err.Error())
	default:
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
}

func (s *Server) workspaceGateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sshgate.ErrDisabled):
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", err.Error())
	case errors.Is(err, sshgate.ErrPaused):
		workspaceError(w, http.StatusConflict, "ssh.paused", err.Error())
	case errors.Is(err, sshgate.ErrNoMachine):
		workspaceError(w, http.StatusNotFound, "machine.not_found", err.Error())
	case errors.Is(err, sshgate.ErrNoSession):
		workspaceError(w, http.StatusNotFound, "session.not_found", err.Error())
	case errors.Is(err, sshgate.ErrMachineChanged):
		workspaceError(w, http.StatusConflict, "machine.changed", err.Error())
	case errors.Is(err, sshgate.ErrMachineVersion):
		workspaceError(w, http.StatusNotFound, "machine.version_not_found", err.Error())
	case errors.Is(err, sshgate.ErrExists):
		workspaceError(w, http.StatusConflict, "machine.exists", err.Error())
	case errors.Is(err, sshgate.ErrAlias):
		workspaceError(w, http.StatusConflict, "machine.alias", err.Error())
	case errors.Is(err, sshgate.ErrForbidden), errors.Is(err, sshgate.ErrResumeByPerson):
		workspaceError(w, http.StatusForbidden, "machine.forbidden", err.Error())
	case errors.Is(err, sshgate.ErrUnreachable):
		workspaceError(w, http.StatusBadGateway, "machine.unreachable", err.Error())
	case errors.Is(err, sshgate.ErrBadInput):
		workspaceError(w, http.StatusBadRequest, "bad_input", err.Error())
	default:
		s.log().Error("workspace ssh operation failed", "err", err)
		workspaceError(w, http.StatusInternalServerError, "failed", err.Error())
	}
}
