package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// The bastion's routes: machines and their groups, access rules, sessions (live and
// recorded), command records, file transfers and jobs, and the pause switch.

func init() { Routes = append(Routes, bastionRoutes...) }

var bastionRoutes = []string{
	"GET /api/v1/ssh", "POST /api/v1/ssh/pause", "POST /api/v1/ssh/resume",
	"GET /api/v1/machines", "POST /api/v1/machines", "POST /api/v1/machines/import", "POST /api/v1/machines/bulk", "GET /api/v1/machines/{name}", "PATCH /api/v1/machines/{name}", "DELETE /api/v1/machines/{name}",
	"GET /api/v1/machines/{name}/history", "POST /api/v1/machines/{name}/restore", "PUT /api/v1/machines/{name}/connector",
	"PUT /api/v1/machines/{name}/accounts/{account}/login", "DELETE /api/v1/machines/{name}/accounts/{account}/login",
	"POST /api/v1/machines/{name}/check", "POST /api/v1/machines/{name}/setup", "GET /api/v1/machines/{name}/access",
	"GET /api/v1/machines/{name}/users",
	"PUT /api/v1/machines/{name}/favourite", "DELETE /api/v1/machines/{name}/favourite",
	"POST /api/v1/machines/{name}/run", "POST /api/v1/machines/{name}/search",
	"GET /api/v1/machines/{name}/files/text", "PUT /api/v1/machines/{name}/files/text", "PATCH /api/v1/machines/{name}/files/text",
	"GET /api/v1/machines/{name}/files", "POST /api/v1/machines/{name}/files", "DELETE /api/v1/machines/{name}/files/visits/{visit}",
	"GET /api/v1/machines/{name}/files/content", "PUT /api/v1/machines/{name}/files/content", "GET /api/v1/machines/{name}/files/archive",
	"GET /api/v1/machine-groups", "POST /api/v1/machine-groups", "PATCH /api/v1/machine-groups/{id}", "DELETE /api/v1/machine-groups/{id}",
	"POST /api/v1/machine-groups/{id}/machines",
	"GET /api/v1/access-rules", "POST /api/v1/access-rules", "GET /api/v1/access-rules/{id}", "PATCH /api/v1/access-rules/{id}",
	"DELETE /api/v1/access-rules/{id}", "GET /api/v1/access",
	"GET /api/v1/sessions", "GET /api/v1/sessions/{id}", "GET /api/v1/sessions/{id}/recording", "GET /api/v1/sessions/{id}/commands",
	"GET /api/v1/sessions/{id}/transfers", "POST /api/v1/sessions/{id}/terminate", "GET /api/v1/sessions/{id}/live",
	"GET /api/v1/commands", "GET /api/v1/file-transfers",
	"GET /api/v1/jobs", "POST /api/v1/jobs", "POST /api/v1/jobs/files", "GET /api/v1/jobs/{id}", "POST /api/v1/jobs/{id}/stop",
}

func (s *Server) registerBastion(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/ssh", s.with("status:read|machines:ssh", s.sshState))
	mux.Handle("POST /api/v1/ssh/pause", s.with("machines:write", s.sshPause(true)))
	mux.Handle("POST /api/v1/ssh/resume", s.with("machines:write", s.sshPause(false)))

	mux.Handle("GET /api/v1/machines", s.withPrincipal("status:read|machines:ssh", s.listMachines))
	mux.Handle("POST /api/v1/machines", s.with("machines:write", s.addMachine))
	mux.Handle("POST /api/v1/machines/import", s.with("machines:write", s.importMachines))
	mux.Handle("POST /api/v1/machines/bulk", s.with("machines:write", s.changeMachines))
	mux.Handle("GET /api/v1/machines/{name}", s.withPrincipal("status:read|machines:ssh", s.getMachine))
	mux.Handle("PATCH /api/v1/machines/{name}", s.with("machines:write", s.updateMachine))
	mux.Handle("DELETE /api/v1/machines/{name}", s.with("machines:write", s.removeMachine))
	mux.Handle("GET /api/v1/machines/{name}/history", s.with("status:read|machines:ssh", s.machineHistory))
	mux.Handle("POST /api/v1/machines/{name}/restore", s.with("machines:write", s.restoreMachine))
	mux.Handle("PUT /api/v1/machines/{name}/connector", s.with("machines:write", s.setConnector))
	mux.Handle("PUT /api/v1/machines/{name}/accounts/{account}/login", s.with("machines:write", s.setTelnetLogin))
	mux.Handle("DELETE /api/v1/machines/{name}/accounts/{account}/login", s.with("machines:write", s.clearTelnetLogin))
	mux.Handle("POST /api/v1/machines/{name}/check", s.with("machines:ssh", s.checkMachineSSH))
	mux.Handle("POST /api/v1/machines/{name}/setup", s.with("machines:write", s.setupMachine))
	mux.Handle("GET /api/v1/machines/{name}/access", s.withPrincipal("status:read|machines:ssh", s.machineAccess))
	mux.Handle("GET /api/v1/machines/{name}/users", s.with("machines:ssh", s.machineUsers))
	mux.Handle("PUT /api/v1/machines/{name}/favourite", s.withPrincipal("status:read|machines:ssh", s.favourite(true)))
	mux.Handle("DELETE /api/v1/machines/{name}/favourite", s.withPrincipal("status:read|machines:ssh", s.favourite(false)))
	mux.Handle("POST /api/v1/machines/{name}/run", s.withSecrets("machines:ssh", s.runCommand))
	mux.Handle("POST /api/v1/machines/{name}/search", s.with("machines:ssh", s.searchFiles))
	mux.Handle("GET /api/v1/machines/{name}/files/text", s.with("machines:ssh", s.readFile))
	mux.Handle("PUT /api/v1/machines/{name}/files/text", s.withSecrets("machines:ssh", s.writeFile))
	mux.Handle("PATCH /api/v1/machines/{name}/files/text", s.with("machines:ssh", s.editFile))
	mux.Handle("GET /api/v1/machines/{name}/files", s.with("machines:ssh", s.listFiles))
	mux.Handle("POST /api/v1/machines/{name}/files", s.with("machines:ssh", s.changeFiles))
	mux.Handle("DELETE /api/v1/machines/{name}/files/visits/{visit}", s.with("machines:ssh", s.endFileVisit))
	mux.Handle("GET /api/v1/machines/{name}/files/content", s.with("machines:ssh", s.downloadFile))
	mux.Handle("PUT /api/v1/machines/{name}/files/content", s.with("machines:ssh", s.uploadFile))
	mux.Handle("GET /api/v1/machines/{name}/files/archive", s.with("machines:ssh", s.downloadArchive))

	mux.Handle("GET /api/v1/machine-groups", s.with("status:read|machines:ssh", s.listMachineGroups))
	mux.Handle("POST /api/v1/machine-groups", s.with("machines:write", s.saveMachineGroup))
	mux.Handle("PATCH /api/v1/machine-groups/{id}", s.with("machines:write", s.saveMachineGroup))
	mux.Handle("DELETE /api/v1/machine-groups/{id}", s.with("machines:write", s.deleteMachineGroup))
	mux.Handle("POST /api/v1/machine-groups/{id}/machines", s.with("machines:write", s.groupMachines))

	mux.Handle("GET /api/v1/access-rules", s.with("status:read", s.listAccessRules))
	mux.Handle("POST /api/v1/access-rules", s.with("machines:write", s.saveAccessRule))
	mux.Handle("GET /api/v1/access-rules/{id}", s.with("status:read", s.getAccessRule))
	mux.Handle("PATCH /api/v1/access-rules/{id}", s.with("machines:write", s.saveAccessRule))
	mux.Handle("DELETE /api/v1/access-rules/{id}", s.with("machines:write", s.deleteAccessRule))
	mux.Handle("GET /api/v1/access", s.with("status:read|machines:ssh", s.subjectAccess))

	mux.Handle("GET /api/v1/sessions", s.withPrincipal("status:read|machines:ssh|kubernetes:access", s.listSessions))
	mux.Handle("GET /api/v1/sessions/{id}", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.getSession))
	mux.Handle("GET /api/v1/sessions/{id}/recording", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.getRecording))
	mux.Handle("GET /api/v1/sessions/{id}/commands", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.sessionCommands))
	mux.Handle("GET /api/v1/sessions/{id}/transfers", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.sessionTransfers))
	mux.Handle("POST /api/v1/sessions/{id}/terminate", s.with("machines:write|machines:ssh", s.terminateSession))
	mux.Handle("GET /api/v1/sessions/{id}/live", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.watchSession))
	mux.HandleFunc("GET /api/v1/machines/{name}/terminal", s.machineTerminal)
	s.registerSessionShares(mux) // session_shares.go
	mux.Handle("GET /api/v1/commands", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.commandRecords))
	mux.Handle("GET /api/v1/file-transfers", s.withPrincipal("sessions:read|machines:ssh", s.transferRecords))

	mux.Handle("GET /api/v1/jobs", s.withPrincipal("sessions:read|machines:ssh", s.listJobs))
	mux.Handle("POST /api/v1/jobs", s.withSecrets("machines:ssh", s.startJob))
	mux.Handle("POST /api/v1/jobs/files", s.with("machines:ssh", s.sendFile))
	mux.Handle("GET /api/v1/jobs/{id}", s.withPrincipal("sessions:read|machines:ssh", s.getJob))
	mux.Handle("POST /api/v1/jobs/{id}/stop", s.with("machines:ssh|machines:write", s.stopJob))
	s.registerSchedules(mux)
}

// ---- machines

// lastSession is a machine's latest session the caller may see.
type lastSession struct {
	ID      string    `json:"id"`
	Started time.Time `json:"started"`
	Actor   string    `json:"actor"`
	Kind    string    `json:"kind"`
	Live    bool      `json:"live"`
}

// machineItem is a machine in a list: its view, its latest session and whether the person starred it.
type machineItem struct {
	sshgate.MachineView
	LastSession *lastSession `json:"last_session,omitempty"`
	Favourite   bool         `json:"favourite,omitempty"`
}

// favourite stars a machine for the person asking (on) or takes the star away: a preference of their
// own, which gives no access. Agents and tokens have none.
func (s *Server) favourite(on bool) func(http.ResponseWriter, *http.Request, store.Principal) {
	return func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		if personOnlyError(w, p.PersonOnly()) {
			return
		}
		list, err := s.Auth.Store.SetFavouriteMachine(p.User, r.PathValue("name"), on)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "machine.not_found", "no machine called "+r.PathValue("name"))
		case errors.Is(err, store.ErrTooManyFavourites):
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		case err != nil:
			s.Log.Error("saving a favourite machine failed", "err", err)
			writeError(w, http.StatusServiceUnavailable, "upstream", "the favourite could not be saved")
		default:
			writeJSON(w, http.StatusOK, map[string]any{"favourites": list})
		}
	}
}

// lastSessions is each machine's latest session p may see, among the latest thousand.
func (s *Server) lastSessions(p store.Principal) map[string]*lastSession {
	out := map[string]*lastSession{}
	ss, err := s.SSH.SessionsFor(p, sshgate.SessionFilter{Limit: 1000})
	if err != nil {
		return out
	}
	for _, v := range ss {
		if _, seen := out[v.Machine]; !seen {
			out[v.Machine] = &lastSession{ID: v.ID, Started: v.Started, Actor: v.Agent, Kind: v.Kind, Live: v.Live}
		}
	}
	return out
}

// machineFilter reads ?group=ID (and the groups under it), ?label=KEY or KEY=VALUE, ?state=connected,
// disconnected, core or reachable, ?connectivity=ok, failed or unchecked (its last check) or
// account_failed (the last check as any of its accounts), ?account= (machines the caller may use as this
// account) and ?q= (a part of the name, address or note).
func (s *Server) machineFilter(r *http.Request) (func(sshgate.MachineView) bool, error) {
	q := r.URL.Query()
	var groups []string
	if id := q.Get("group"); id != "" {
		ids, ok := store.GroupDescendants(s.SSH.Store().MachineGroups())[id]
		if !ok {
			return nil, sshgate.ErrNoGroup
		}
		groups = ids
	}
	lk, lv, _ := strings.Cut(q.Get("label"), "=")
	state, text, account := q.Get("state"), strings.ToLower(q.Get("q")), q.Get("account")
	switch state {
	case "", "connected", "disconnected", "core", "reachable", "favourite":
	default:
		return nil, errors.New("state is connected, disconnected, core, reachable or favourite")
	}
	connectivity := q.Get("connectivity")
	if !sshgate.ValidConnectivity(connectivity) {
		return nil, sshgate.ErrConnectivityFilter
	}
	return func(v sshgate.MachineView) bool {
		switch {
		case account != "" && !slices.ContainsFunc(v.Access, func(g store.AccountGrant) bool { return g.Account == account }):
			return false
		case groups != nil && !slices.ContainsFunc(v.Groups, func(g string) bool { return slices.Contains(groups, g) }):
			return false
		case lk != "" && (v.Labels[lk] == "" || lv != "" && v.Labels[lk] != lv):
			return false
		case state == "connected" && (v.Connected == nil || !*v.Connected):
			return false
		case state == "disconnected" && (v.Connected == nil || *v.Connected):
			return false
		case state == "core" && !v.Critical:
			return false
		case state == "reachable" && !v.Reachable:
			return false
		case !v.ConnectivityIs(connectivity):
			return false
		case text != "" && !strings.Contains(v.Name, text) && !strings.Contains(strings.ToLower(v.Address), text) && !strings.Contains(strings.ToLower(v.Note), text):
			return false
		}
		return true
	}, nil
}

// listMachines answers the machines as JSON, or, with ?format=ansible, as an Ansible inventory of those
// the caller may open a session on (sshgate's ansible.go), for its own ansible-playbook through the
// channel. The same filters choose the machines either way.
func (s *Server) listMachines(w http.ResponseWriter, r *http.Request, p store.Principal) {
	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "ansible" {
		writeError(w, http.StatusBadRequest, "bad_input", "format is json or ansible")
		return
	}
	who := gateActor(bridge.ActorOf(p, viaOf(r)))
	l, err := s.SSH.List(who, s.sshAddr())
	if err != nil {
		s.gateError(w, err)
		return
	}
	keep, err := s.machineFilter(r)
	if err != nil {
		if errors.Is(err, sshgate.ErrNoGroup) {
			s.gateError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	last := s.lastSessions(p)
	var starred []string
	if p.Person() {
		starred = s.SSH.Store().FavouriteMachines(p.User)
	}
	items := []machineItem{}
	for _, v := range l.Machines {
		star := slices.Contains(starred, v.Name)
		if keep(v) && (r.URL.Query().Get("state") != "favourite" || star) {
			items = append(items, machineItem{MachineView: v, LastSession: last[v.Name], Favourite: star})
		}
	}
	if format == "ansible" {
		views := make([]sshgate.MachineView, 0, len(items))
		for _, it := range items {
			views = append(views, it.MachineView)
		}
		inv, err := s.SSH.AnsibleInventory(views, r.URL.Query().Get("account"))
		if err != nil {
			s.gateError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, inv) //nolint:gosec // G705: an inventory as YAML, never HTML (nosniff), written by yaml.v3 from names Beacon checked
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"machines": items, "ssh_config": l.SSHConfig, "known_hosts": l.KnownHosts})
}

// changeMachines makes one change to several machines (groups, labels, or their removal), each checked
// and recorded as the change to one machine is, and answers what came of each.
func (s *Server) changeMachines(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.MachinesChange
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.ChangeMachines(r.Context(), gateActor(who), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

// machineDetail is one machine: its view, its latest session, how the caller connects to it with its own
// ssh, and, for whoever may change machines, what the machine needs to trust Beacon.
type machineDetail struct {
	Machine     machineItem             `json:"machine"`
	SSHConfig   string                  `json:"ssh_config,omitempty"`
	KnownHosts  string                  `json:"known_hosts,omitempty"`
	Setup       string                  `json:"setup,omitempty"`
	Connector   *sshgate.ConnectorSetup `json:"connector,omitempty"`
	GroupsPaths map[string]string       `json:"group_paths"`
}

func (s *Server) getMachine(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who := gateActor(bridge.ActorOf(p, viaOf(r)))
	d, err := s.SSH.Detail(who, r.PathValue("name"), s.sshAddr())
	if err != nil {
		s.gateError(w, err)
		return
	}
	out := machineDetail{Machine: machineItem{MachineView: d.Machine, LastSession: s.lastSessions(p)[d.Machine.Name]}, SSHConfig: d.SSHConfig,
		KnownHosts: d.KnownHosts, GroupsPaths: map[string]string{}}
	if p.Has("machines:write") {
		out.Setup, out.Connector = d.Setup, d.Connector
	}
	for _, g := range s.SSH.MachineGroups() {
		if slices.Contains(d.Machine.Groups, g.ID) {
			out.GroupsPaths[g.ID] = g.Path
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// machineAccess lists who reaches a machine: for people and agents, and a token of its own with machines:write.
func (s *Server) machineAccess(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !p.ActsForPerson() && !p.Has("machines:write") {
		writeError(w, http.StatusForbidden, "auth.scope", "who reaches a machine is shown to people, agents and tokens with machines:write")
		return
	}
	who := gateActor(bridge.ActorOf(p, viaOf(r)))
	if _, err := s.SSH.Detail(who, r.PathValue("name"), ""); err != nil {
		s.gateError(w, err)
		return
	}
	out, err := s.SSH.Reachers(r.PathValue("name"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"machine": r.PathValue("name"), "reachers": out})
}

// ---- the file manager

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	out, err := s.SSH.ListFiles(r.Context(), gateActor(who), r.PathValue("name"), q.Get("account"), q.Get("visit"), q.Get("path"))
	if err == nil && q.Get("count") == "true" { // how much it holds, as the console says before removing it
		var n int
		n, out.More, err = s.SSH.CountFiles(r.Context(), gateActor(who), r.PathValue("name"), q.Get("account"), q.Get("visit"), out.Path)
		out.Count = &n
	}
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// downloadArchive streams a machine's directory, with all it holds, as a gzipped tar; an error before
// the first byte is answered as JSON.
func (s *Server) downloadArchive(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
	started := false
	err := s.SSH.DownloadArchive(r.Context(), gateActor(who), r.PathValue("name"), q.Get("account"), q.Get("visit"), q.Get("path"), func(name string) {
		started = true
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
		w.WriteHeader(http.StatusOK)
	}, w)
	if err != nil && !started {
		s.gateError(w, err)
	}
}

func (s *Server) changeFiles(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.FileOp
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.SSH.ChangeFiles(r.Context(), gateActor(who), r.PathValue("name"), in); err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// endFileVisit ends the caller's visit of the file manager on a machine, as the console leaves it.
func (s *Server) endFileVisit(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	s.SSH.EndFileVisit(gateActor(who), r.PathValue("name"), r.PathValue("visit"))
	w.WriteHeader(http.StatusNoContent)
}

// downloadFile streams a machine's file, for up to transferTime; an error before the first byte is answered
// as JSON.
func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
	file := q.Get("path")
	started := false
	err := s.SSH.DownloadFile(r.Context(), gateActor(who), r.PathValue("name"), q.Get("account"), q.Get("visit"), file, func(n int64) {
		started = true
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(path.Base(file), `"`, "")+`"`)
		w.WriteHeader(http.StatusOK)
	}, w)
	if err != nil && !started {
		s.gateError(w, err)
	}
}

// uploadFile writes the request's body, at most 1 GiB, to a machine's file, for up to transferTime.
func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTime))
	n, err := s.SSH.UploadFile(r.Context(), gateActor(who), r.PathValue("name"), q.Get("account"), q.Get("visit"), q.Get("path"), http.MaxBytesReader(w, r.Body, 1<<30))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": q.Get("path"), "bytes": n})
}

// ---- machine groups

func (s *Server) listMachineGroups(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	writeJSON(w, http.StatusOK, map[string]any{"groups": s.SSH.MachineGroups()})
}

func (s *Server) saveMachineGroup(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Name      *string `json:"name"`
		Parent    *string `json:"parent"`
		Note      *string `json:"note"`
		IfVersion *int64  `json:"if_version"`
	}
	if !readJSON(w, r, &in) || !goodVersion(w, in.IfVersion) {
		return
	}
	g := store.MachineGroup{ID: r.PathValue("id")}
	if g.ID != "" {
		old, ok := s.SSH.Store().MachineGroup(g.ID)
		if !ok {
			s.gateError(w, sshgate.ErrNoGroup)
			return
		}
		g = old
	}
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Parent != nil {
		g.Parent = *in.Parent
	}
	if in.Note != nil {
		g.Note = *in.Note
	}
	v, err := s.SSH.SaveMachineGroupAtVersion(r.Context(), gateActor(who), g, in.IfVersion)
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

func (s *Server) deleteMachineGroup(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.DeleteMachineGroup(r.Context(), gateActor(who), r.PathValue("id")); err != nil {
		s.gateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) groupMachines(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.SetGroupMachines(r.Context(), gateActor(who), r.PathValue("id"), in.Add, in.Remove)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ---- access rules

func (s *Server) listAccessRules(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	writeJSON(w, http.StatusOK, map[string]any{"rules": s.SSH.AccessRules()})
}

func (s *Server) getAccessRule(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	v, err := s.SSH.AccessRule(r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// optionalTime reads an RFC 3339 time sent to set (a time) or clear ("") a validity bound.
func optionalTime(v *string, into *time.Time) error {
	if v == nil {
		return nil
	}
	if *v == "" {
		*into = time.Time{}
		return nil
	}
	t, err := time.Parse(time.RFC3339, *v)
	if err != nil {
		return errors.New("times are RFC 3339, or \"\" for none")
	}
	*into = t
	return nil
}

// ruleInput is an access rule as POST sends it whole and PATCH sends what changes. A rule lets its
// subjects use what it selects: Actions, which earlier scripts send, is taken and ignored. Sources,
// Windows and TimeZone were the rules' conditions, which are gone: an empty list or a time zone alone is
// taken and ignored, as earlier scripts send them; a network or a time window is refused rather than
// dropped, so that nobody believes a rule narrower than it is.
type ruleInput struct {
	Name        *string                `json:"name"`
	Description *string                `json:"description"`
	Subjects    *[]store.Subject       `json:"subjects"`
	Machines    *store.MachineSelector `json:"machines"`
	Clusters    *store.MachineSelector `json:"clusters"`
	Databases   *store.MachineSelector `json:"databases"`
	DBAccounts  *[]string              `json:"database_accounts"`
	Accounts    *[]string              `json:"accounts"`
	Actions     []string               `json:"actions"` // ignored
	ValidFrom   *string                `json:"valid_from"`
	ValidUntil  *string                `json:"valid_until"`
	Sources     []string               `json:"sources"`
	Windows     []json.RawMessage      `json:"windows"`
	TimeZone    *string                `json:"time_zone"`
	Enabled     *bool                  `json:"enabled"`
	IfVersion   int64                  `json:"if_version"`
}

func (s *Server) saveAccessRule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in ruleInput
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.Sources) > 0 || len(in.Windows) > 0 {
		writeError(w, http.StatusBadRequest, "bad_input", "access rules no longer take sources or windows: a rule applies from every address at every time; leave them out")
		return
	}
	var rule store.AccessRule
	if id := r.PathValue("id"); id != "" {
		old, err := s.SSH.AccessRule(id)
		if err != nil {
			s.gateError(w, err)
			return
		}
		rule = old.AccessRule
	}
	set := func(p *string, to *string) {
		if p != nil {
			*to = *p
		}
	}
	set(in.Name, &rule.Name)
	set(in.Description, &rule.Description)
	if in.Subjects != nil {
		rule.Subjects = *in.Subjects
	}
	if in.Machines != nil {
		rule.Machines = *in.Machines
	}
	if in.Clusters != nil {
		rule.Clusters = *in.Clusters
	}
	if in.Databases != nil {
		rule.Databases = *in.Databases
	}
	if in.DBAccounts != nil {
		rule.DatabaseAccounts = *in.DBAccounts
	}
	if in.Accounts != nil {
		rule.Accounts = *in.Accounts
	}
	if in.Enabled != nil {
		rule.Disabled = !*in.Enabled
	}
	if err := errors.Join(optionalTime(in.ValidFrom, &rule.ValidFrom), optionalTime(in.ValidUntil, &rule.ValidUntil)); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	v, err := s.SSH.SaveAccessRule(r.Context(), gateActor(who), rule, in.IfVersion)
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

func (s *Server) deleteAccessRule(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.DeleteAccessRule(r.Context(), gateActor(who), r.PathValue("id")); err != nil {
		s.gateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// subjectAccess answers what a subject reaches: ?subject=user:NAME, agent:NAME or token:NAME, or the
// caller itself.
func (s *Server) subjectAccess(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.SSH.Access(gateActor(who), r.URL.Query().Get("subject"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- sessions

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, p store.Principal) {
	q := r.URL.Query()
	asCSV, ok := wantsCSV(w, r)
	if !ok {
		return
	}
	limit, offset := 50, 0
	if asCSV {
		if !exportParams(w, q, &limit, &offset) {
			return
		}
	} else if !pageParams(w, q, &limit, &offset) {
		return
	}
	// a page by its number has the total beside it, for which every session is looked at
	f := sshgate.SessionFilter{Machine: q.Get("machine"), Agent: q.Get("actor"), Person: q.Get("person"), Limit: limit, Offset: offset,
		Count: !asCSV && q.Get("offset") != "", State: q.Get("state"), Kind: q.Get("kind"), Risk: q.Get("risk"), Before: q.Get("before")}
	if f.Agent == "" {
		f.Agent = q.Get("agent")
	}
	if f.State != "" && f.State != "live" && f.State != "ended" {
		writeError(w, http.StatusBadRequest, "bad_input", "state is live or ended")
		return
	}
	if !excludeParam(w, q, &f.Exclude) || !readTimes(w, q, &f.From, &f.To) || !runParams(w, q, &f.Run, &f.Alert) {
		return
	}
	if asCSV {
		if noAfter(w, q) {
			return
		}
		f.Limit = limit + 1 // one more, to tell that the export was cut
	}
	if q.Has("after") {
		if f.Before != "" || f.State != "" { // a session is recorded once, as it starts: one that ended later would be missed
			writeError(w, http.StatusBadRequest, "bad_input", "after goes without before and state")
			return
		}
		st, max := s.Auth.Store, uint64(0)
		if !afterParam(w, q, st.SessionHead, st.SessionBefore, &f.ResumeAfter, &max) {
			return
		}
		f.Resume = true
	}
	page, err := s.SSH.SessionPage(r.Context(), p, f)
	if err != nil {
		s.gateError(w, err)
		return
	}
	ss := page.Sessions
	if asCSV {
		truncated := len(ss) > limit
		ss = ss[:min(len(ss), limit)]
		rows := make([][]string, 0, len(ss))
		for _, v := range ss {
			rows = append(rows, []string{v.ID, csvTime(v.Started), csvTime(v.Ended), v.Agent, v.Principal, v.Via, v.Machine, v.Account,
				v.Kind, v.Command, strconv.FormatBool(v.Live), csvInt(v.Exit), strconv.FormatInt(v.BytesIn, 10),
				strconv.FormatInt(v.BytesOut, 10), strconv.Itoa(v.Commands), v.Risk, v.Stopped, v.StoppedBy, v.StopReason, v.Job, v.Address})
		}
		writeCSV(w, "sessions", []string{"id", "started", "ended", "agent", "principal", "via", "machine", "account", "kind", "command",
			"live", "exit", "bytes_in", "bytes_out", "commands", "risk", "stopped", "stopped_by", "stop_reason", "job", "address"}, rows, -1, truncated)
		return
	}
	next := ""
	if len(ss) == limit && !f.Resume {
		next = ss[len(ss)-1].ID
	}
	writeJSON(w, http.StatusOK, struct {
		sshgate.SessionPage
		Next string `json:"next"`
	}{page, next})
}

// readTimes reads ?from= and ?to=, RFC 3339.
func readTimes(w http.ResponseWriter, q map[string][]string, from, to *time.Time) bool {
	for name, into := range map[string]*time.Time{"from": from, "to": to} {
		if v := firstOf(q[name]); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_input", name+" is an RFC 3339 time")
				return false
			}
			*into = t
		}
	}
	return true
}

func firstOf(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request, p store.Principal) {
	t, err := s.SSH.SessionDetailFor(r.Context(), p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		sshgate.Transcript
		Live bool `json:"live"`
	}{t, s.SSH.Live(t.ID)})
}

func (s *Server) sessionCommands(w http.ResponseWriter, r *http.Request, p store.Principal) {
	out, err := s.SSH.SessionCommands(r.Context(), p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": out})
}

func (s *Server) sessionTransfers(w http.ResponseWriter, r *http.Request, p store.Principal) {
	out, err := s.SSH.SessionTransfers(p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfers": out})
}

func (s *Server) terminateSession(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.SSH.Terminate(r.Context(), gateActor(who), r.PathValue("id"), in.Reason); err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": r.PathValue("id"), "terminated": true})
}

// watchSession follows a live session over a WebSocket: a header message, the output so far, then each
// event as it comes, and end. The client sends nothing; closing the socket stops watching.
func (s *Server) watchSession(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !wsconn.SameOrigin(r) {
		writeError(w, http.StatusForbidden, "auth.forbidden", "the request must be same-origin")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	header, events, err := s.SSH.Watch(ctx, p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	ws, err := wsconn.Upgrade(w, r)
	if err != nil {
		var pr *wsconn.Problem
		if errors.As(err, &pr) {
			writeError(w, pr.Status, pr.Code, pr.Message)
		}
		return
	}
	defer func() { _ = ws.Close(1000, "") }()
	go func() { // the client sends nothing but its close; reading answers pings too
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				cancel()
				return
			}
		}
	}()
	go ws.PingLoop(ctx, cancel)
	if ws.WriteJSON(header) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				_ = ws.WriteJSON(sshgate.LiveEvent{Type: "end"})
				return
			}
			if ws.WriteJSON(ev) != nil {
				return
			}
			if ev.Type == "end" {
				return
			}
		}
	}
}

// ---- command records and file transfers

// recordFilter reads the filters the record lists share, after among them; with asCSV, an export's limit and
// offset. head and before are the log's, for after (afterParam).
func recordFilter(w http.ResponseWriter, r *http.Request, kind, risk string, asCSV bool, head func() (uint64, error), before func(time.Time) (uint64, error)) (store.RecordFilter, bool) {
	q := r.URL.Query()
	f := store.RecordFilter{Person: q.Get("person"), Actor: q.Get("actor"), Machine: q.Get("machine"), Kind: q.Get(kind), Risk: q.Get(risk),
		Search: q.Get("q"), Limit: 50}
	if !runParams(w, q, &f.Run, &f.Alert) {
		return f, false
	}
	if asCSV {
		return f, !noAfter(w, q) && exportParams(w, q, &f.Limit, &f.Offset) && readTimes(w, q, &f.From, &f.To)
	}
	for name, into := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || name == "limit" && (n < 1 || n > 1000) {
				writeError(w, http.StatusBadRequest, "bad_input", "limit is 1 to 1000 and offset 0 or more")
				return f, false
			}
			*into = n
		}
	}
	if q.Has("after") {
		last := uint64(0)
		if f.Resume = true; !afterParam(w, q, head, before, &f.ResumeAfter, &last) {
			return f, false
		}
	}
	return f, readTimes(w, q, &f.From, &f.To)
}

func (s *Server) commandRecords(w http.ResponseWriter, r *http.Request, p store.Principal) {
	asCSV, ok := wantsCSV(w, r)
	if !ok {
		return
	}
	st := s.Auth.Store
	f, ok := recordFilter(w, r, "kind", "risk", asCSV, st.CommandHead, st.CommandBefore)
	if !ok {
		return
	}
	q := r.URL.Query()
	f.Account, f.Session = q.Get("account"), q.Get("session")
	if !excludeParam(w, q, &f.Exclude) {
		return
	}
	switch q.Get("result") {
	case "":
	case "failed":
		f.Failed = true
	default:
		writeError(w, http.StatusBadRequest, "bad_input", "result is failed")
		return
	}
	if asCSV {
		start, limit := f.Offset, f.Limit
		f.MaxSeq = st.LastCommand() // what is recorded while the export reads its pages does not move them
		out, total, err := exportPages(start, limit, func(offset, n int) ([]store.CommandRecord, int, error) {
			f.Offset, f.Limit = offset, n
			return s.SSH.CommandRecords(p, f)
		})
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the command records cannot be read")
			return
		}
		rows := make([][]string, 0, len(out))
		for _, c := range out {
			rows = append(rows, []string{strconv.FormatUint(c.Seq, 10), csvTime(c.Time), c.Actor, c.Person, c.Agent, c.Principal, c.Via, c.Kind,
				c.Machine, c.Account, c.Command, csvInt(c.Exit), strconv.FormatInt(c.Ms, 10), c.Risk, c.Rule, c.Session,
				strconv.FormatFloat(c.Offset, 'f', -1, 64), c.Database, c.DatabaseUser, csvBool(c.Prepared), csvInt64(c.Rows), c.Error, c.Within})
		}
		writeCSV(w, "commands", []string{"seq", "time", "actor", "person", "agent", "principal", "via", "kind", "machine", "account",
			"command", "exit", "duration_ms", "risk", "rule", "session", "offset", "database", "database_user", "prepared", "rows", "error", "within"}, rows, total,
			start+len(out) < total)
		return
	}
	out, err := s.SSH.Commands(p, f)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the command records cannot be read")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) transferRecords(w http.ResponseWriter, r *http.Request, p store.Principal) {
	asCSV, ok := wantsCSV(w, r)
	if !ok {
		return
	}
	st := s.Auth.Store
	f, ok := recordFilter(w, r, "operation", "result", asCSV, st.TransferHead, st.TransferBefore)
	if !ok {
		return
	}
	if asCSV {
		start, limit := f.Offset, f.Limit
		if f.To.IsZero() {
			f.To = time.Now()
		}
		out, total, err := exportPages(start, limit, func(offset, n int) ([]store.TransferRecord, int, error) {
			f.Offset, f.Limit = offset, n
			return s.SSH.TransferRecords(p, f)
		})
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the file transfers cannot be read")
			return
		}
		rows := make([][]string, 0, len(out))
		for _, x := range out {
			size, modified := "", ""
			if x.NewSize != nil {
				size = strconv.FormatInt(*x.NewSize, 10)
			}
			if !x.Modified.IsZero() {
				modified = csvTime(x.Modified)
			}
			rows = append(rows, []string{strconv.FormatUint(x.Seq, 10), csvTime(x.Time), x.Actor, x.Person, x.Agent, x.Principal, x.Via,
				x.Machine, x.Account, x.Operation, x.Path, x.To, strconv.FormatInt(x.Size, 10), x.Result, x.Error, x.Protocol, x.Session, x.Mode,
				x.Owner, size, modified})
		}
		writeCSV(w, "file-transfers", []string{"seq", "time", "actor", "person", "agent", "principal", "via", "machine", "account",
			"operation", "path", "to", "size", "result", "error", "protocol", "session", "mode",
			"owner", "new_size", "modified"}, rows, total, start+len(out) < total)
		return
	}
	out, err := s.SSH.Transfers(p, f)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the file transfers cannot be read")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- jobs

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request, p store.Principal) {
	q := r.URL.Query()
	f := sshgate.JobFilter{State: q.Get("state"), Actor: q.Get("actor"), Person: q.Get("person"), Machine: q.Get("machine"), Schedule: q.Get("schedule"),
		Rule: q.Get("rule"), Alert: q.Get("alert"),
		Search: strings.TrimSpace(q.Get("q")), Failed: q.Get("result") == "failed", Count: q.Get("offset") != ""}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, http.StatusBadRequest, "bad_input", "limit is 1 to 500")
			return
		}
		f.Limit = n
	}
	if q.Get("result") != "" && !f.Failed {
		writeError(w, http.StatusBadRequest, "bad_input", "result is failed")
		return
	}
	limit := 0 // of a page: read above
	q.Del("limit")
	if !pageParams(w, q, &limit, &f.Offset) || !readTimes(w, q, &f.From, &f.To) {
		return
	}
	out, err := s.SSH.JobPage(p, f)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// sendFile sends the body, a file, to the same path on several machines: ?path= (a directory when it
// ends in /), ?name= (the file's name), ?machines= and ?groups= (comma-separated), ?account=.
func (s *Server) sendFile(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, sshgate.MaxSendFile))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "file.too_large", fmt.Sprintf("a file sent to many machines is at most %d MiB", sshgate.MaxSendFile>>20))
		return
	}
	list := func(v string) []string {
		var out []string
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	j, err := s.SSH.SendFile(r.Context(), gateActor(who), sshgate.SendFileInput{Name: q.Get("name"), Path: q.Get("path"),
		Machines: list(q.Get("machines")), Groups: list(q.Get("groups")), Account: q.Get("account")}, content)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}

func (s *Server) startJob(w http.ResponseWriter, r *http.Request, who bridge.Actor, secrets sshgate.SecretSource) {
	var in sshgate.JobInput
	if !readBody(w, r, &in, 2<<20) {
		return
	}
	in.Vault = secrets
	j, err := s.SSH.StartJob(r.Context(), gateActor(who), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request, p store.Principal) {
	j, err := s.SSH.Job(p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) stopJob(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	j, err := s.SSH.StopJob(r.Context(), gateActor(who), r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}
