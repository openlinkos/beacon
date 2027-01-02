package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The SSH channel's routes: machines, the tools that work on them, sessions, the pause switch.

func gateActor(who bridge.Actor) sshgate.Actor {
	return sshgate.Actor{Name: who.Name, Via: who.Via, Key: who.Key, Cred: who.Cred, Run: who.Run, Reason: who.Reason, Address: who.Address, As: who.As}
}

// gateError maps the channel's errors to HTTP answers.
func (s *Server) gateError(w http.ResponseWriter, err error) {
	if status, code, ok := gateProblem(err); ok {
		writeError(w, status, code, err.Error())
		return
	}
	s.Log.Error("ssh channel operation failed", "err", err)
	writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
}

// keptLoginError is gateError for a login that may come from a vault item: what the vault refuses is answered as
// its own routes answer it.
func (s *Server) keptLoginError(w http.ResponseWriter, from vault.FromItem, err error) {
	if _, _, known := gateProblem(err); !known && from.Item != "" {
		vaultError(w, err)
		return
	}
	s.gateError(w, err)
}

// gateProblem is the HTTP status and the stable code of one of the channel's errors; false for one it
// does not know.
func gateProblem(err error) (int, string, bool) {
	if r, ok := errors.AsType[*sshgate.SecretRefusal](err); ok {
		return r.Status, r.Code, true
	}
	for _, e := range []struct {
		err    error
		status int
		code   string
	}{
		{store.ErrPersonOnly, http.StatusForbidden, "auth.person_required"},
		{sshgate.ErrDisabled, http.StatusServiceUnavailable, "ssh.disabled"},
		{sshgate.ErrPaused, http.StatusConflict, "ssh.paused"},
		{sshgate.ErrStandby, http.StatusServiceUnavailable, "ssh.standby"},
		{sshgate.ErrEvidenceUnavailable, http.StatusServiceUnavailable, "ssh.evidence_unavailable"},
		{sshgate.ErrRecordingFailed, http.StatusServiceUnavailable, "ssh.evidence_unavailable"},
		{sshgate.ErrSSHCheckUnavailable, http.StatusServiceUnavailable, "ssh.check_unavailable"},
		{sshgate.ErrSearchUnavailable, http.StatusServiceUnavailable, "ssh.search_unavailable"},
		{sshgate.ErrRecordingLimit, http.StatusRequestEntityTooLarge, "ssh.recording_limit"},
		{sshgate.ErrNoPublicAddress, http.StatusConflict, "ssh.no_public_address"},
		{sshgate.ErrNoPublicURL, http.StatusConflict, "collector.no_address"},
		{sshgate.ErrNoDatabase, http.StatusNotFound, "database.not_found"},
		{sshgate.ErrDatabaseExists, http.StatusConflict, "database.exists"},
		{sshgate.ErrDatabaseChanged, http.StatusConflict, "database.changed"},
		{sshgate.ErrNoDatabaseLogin, http.StatusConflict, "database.no_login"},
		{sshgate.ErrDatabaseSignIn, http.StatusServiceUnavailable, "database.sign_in"},
		{sshgate.ErrDatabaseUnreachable, http.StatusServiceUnavailable, "database.unreachable"},
		{sshgate.ErrDatabaseCheckUnavailable, http.StatusServiceUnavailable, "database.check_unavailable"},
		{sshgate.ErrNoMachine, http.StatusNotFound, "machine.not_found"},
		{sshgate.ErrMachineVersion, http.StatusNotFound, "machine.version_not_found"},
		{sshgate.ErrMachineChanged, http.StatusConflict, "machine.changed"},
		{sshgate.ErrForbidden, http.StatusForbidden, "machine.forbidden"},
		{sshgate.ErrUnreachable, http.StatusServiceUnavailable, "machine.unreachable"},
		{sshgate.ErrAuthRefused, http.StatusServiceUnavailable, "machine.auth_refused"},
		{sshgate.ErrSetupFailed, http.StatusServiceUnavailable, "machine.setup_failed"},
		{sshgate.ErrExists, http.StatusConflict, "machine.exists"},
		{sshgate.ErrAlias, http.StatusConflict, "machine.alias"},
		{sshgate.ErrGatewayInUse, http.StatusConflict, "machine.gateway_in_use"},
		{sshgate.ErrTelnet, http.StatusConflict, "machine.telnet"},
		{sshgate.ErrTelnetSignIn, http.StatusServiceUnavailable, "machine.telnet_sign_in"},
		{sshgate.ErrNoSecrets, http.StatusConflict, "secret.unsupported"},
		{sshgate.ErrNoVault, http.StatusServiceUnavailable, "vault.unavailable"},
		{sshgate.ErrResumeForbidden, http.StatusForbidden, "ssh.resume_forbidden"},
		{sshgate.ErrNoFile, http.StatusNotFound, "file.not_found"},
		{sshgate.ErrNotRegular, http.StatusBadRequest, "file.not_regular"},
		{sshgate.ErrBinary, http.StatusUnsupportedMediaType, "file.binary"},
		{sshgate.ErrTooLarge, http.StatusRequestEntityTooLarge, "file.too_large"},
		{sshgate.ErrChanged, http.StatusConflict, "file.changed"},
		{sshgate.ErrNoMatch, http.StatusUnprocessableEntity, "edit.no_match"},
		{sshgate.ErrAmbiguous, http.StatusUnprocessableEntity, "edit.ambiguous"},
		{sshgate.ErrNoSession, http.StatusNotFound, "session.not_found"},
		{sshgate.ErrNoCommand, http.StatusNotFound, "command.not_found"},
		{sshgate.ErrNoTransfer, http.StatusNotFound, "transfer.not_found"},
		{sshgate.ErrRecordingUnavailable, http.StatusNotFound, "session.recording_unavailable"},
		{sshgate.ErrBadInput, http.StatusBadRequest, "bad_input"},
		{sshgate.ErrDenied, http.StatusForbidden, "access.denied"},
		{sshgate.ErrNoRule, http.StatusNotFound, "rule.not_found"},
		{sshgate.ErrRuleChanged, http.StatusConflict, "rule.changed"},
		{sshgate.ErrDirectRule, http.StatusConflict, "rule.direct"},
		{sshgate.ErrNoGroup, http.StatusNotFound, "group.not_found"},
		{sshgate.ErrGroupChanged, http.StatusConflict, "group.changed"},
		{sshgate.ErrNoSubject, http.StatusNotFound, "subject.not_found"},
		{sshgate.ErrNotLive, http.StatusConflict, "session.not_live"},
		{sshgate.ErrTerminateForbidden, http.StatusForbidden, "session.terminate_forbidden"},
		{sshgate.ErrTerminated, http.StatusConflict, "session.terminated"},
		{sshgate.ErrShareForbidden, http.StatusForbidden, "session.share_forbidden"},
		{sshgate.ErrNotShareable, http.StatusConflict, "session.not_shareable"},
		{sshgate.ErrNoShare, http.StatusNotFound, "session.share_not_found"},
		{sshgate.ErrJoinForbidden, http.StatusForbidden, "session.join_forbidden"},
		{sshgate.ErrNoParticipant, http.StatusNotFound, "session.participant_not_found"},
		{sshgate.ErrNoJob, http.StatusNotFound, "job.not_found"},
		{sshgate.ErrJobGoesOn, http.StatusConflict, "job.running"},
		{sshgate.ErrNoSchedule, http.StatusNotFound, "schedule.not_found"},
		{sshgate.ErrDisconnected, http.StatusServiceUnavailable, "machine.disconnected"},
		{sshgate.ErrNoConnectToken, http.StatusNotFound, "connection_token.not_found"},
		{store.ErrUnrecorded, http.StatusServiceUnavailable, "audit.not_recorded"},
	} {
		if errors.Is(err, e.err) {
			return e.status, e.code, true
		}
	}
	return 0, "", false
}

// readBody is readJSON with a larger limit, for file contents.
func readBody(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return readJSON(w, r, v)
}

func (s *Server) sshAddr() string {
	if s.SSH != nil {
		if addr := s.SSH.PublicAddress(); addr != "" {
			return addr
		}
	}
	return s.SSHAddress
}

func (s *Server) sshState(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	out := map[string]any{"enabled": s.SSH != nil}
	if s.SSH != nil {
		out["paused"] = s.SSH.Paused()
		if t := s.SSH.PausedSince(); !t.IsZero() {
			out["paused_since"] = t
		}
		out["address"] = s.sshAddr()
		out["host_key"] = s.SSH.HostKey()
		out["trusted_user_ca_key"] = s.SSH.CAPublicKey()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sshPause(paused bool) handler {
	return func(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
		if err := s.SSH.SetPaused(r.Context(), gateActor(who), paused); err != nil {
			s.gateError(w, err)
			return
		}
		s.sshState(w, r, who)
	}
}

// checkMachineSSH checks a machine's SSH as an account (?account=; none: the default the caller may
// use), or as each of its accounts the caller may use (?all=true).
func (s *Server) checkMachineSSH(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	var out sshgate.SSHCheck
	var err error
	switch all := q.Get("all"); {
	case all == "true" && q.Get("account") != "":
		writeError(w, http.StatusBadRequest, "bad_input", "give account, or all, not both")
		return
	case all == "true":
		out, err = s.SSH.CheckSSHAccounts(r.Context(), gateActor(who), r.PathValue("name"))
	case all != "" && all != "false":
		writeError(w, http.StatusBadRequest, "bad_input", "all is true or false")
		return
	default:
		out, err = s.SSH.CheckSSH(r.Context(), gateActor(who), r.PathValue("name"), "", q.Get("account"))
	}
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// machineUsers reads the users on a machine (account discovery) through a recorded session of its own.
func (s *Server) machineUsers(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.SSH.MachineUsers(r.Context(), gateActor(who), r.PathValue("name"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// setupMachine sets a machine up with a login on it given once (POST, never logged).
func (s *Server) setupMachine(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.SetupInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.SetupMachine(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addMachine(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.MachineInput
	if !readJSON(w, r, &in) {
		return
	}
	a, err := s.SSH.Add(r.Context(), gateActor(who), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// importMachines reads a CSV file of machines (the body, as it is) and previews it, or with
// ?commit=true adds the rows without problems. A JSON body ({"rows": [...]}) gives the rows a preview
// returned instead, as the console sends them back in parts to import.
func (s *Server) importMachines(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2*sshgate.MaxImportBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "file.too_large", fmt.Sprintf("a file of machines is at most %d KiB", sshgate.MaxImportBytes>>10))
		return
	}
	commit := r.URL.Query().Get("commit") == "true"
	var res sshgate.ImportResult
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var in struct {
			Rows []sshgate.ImportRow `json:"rows"`
			CSV  string              `json:"csv"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "the body is {\"csv\": \"...\"} or {\"rows\": [...]}: "+err.Error())
			return
		}
		if in.CSV != "" {
			res, err = s.SSH.ImportMachines(r.Context(), gateActor(who), []byte(in.CSV), commit)
		} else {
			res, err = s.SSH.ImportRows(r.Context(), gateActor(who), in.Rows, commit)
		}
	} else {
		res, err = s.SSH.ImportMachines(r.Context(), gateActor(who), body, commit)
	}
	if errors.Is(err, sshgate.ErrImportFile) {
		writeError(w, http.StatusBadRequest, "import.bad_file", err.Error())
		return
	}
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) updateMachine(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.MachineUpdate
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.Update(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) machineHistory(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	q := r.URL.Query()
	before, limit := int64(0), 0
	if q.Has("before") {
		var err error
		before, err = strconv.ParseInt(q.Get("before"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "before must be an integer version")
			return
		}
	}
	if q.Has("limit") {
		var err error
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "limit must be an integer")
			return
		}
	}
	out, err := s.SSH.MachineHistory(r.PathValue("name"), before, limit)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) restoreMachine(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.MachineRestore
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.RestoreMachine(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) removeMachine(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.Remove(r.Context(), gateActor(who), r.PathValue("name")); err != nil {
		s.gateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setConnector sets or changes the key a machine behind NAT connects out to the channel with.
func (s *Server) setConnector(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Key string `json:"key"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.SetConnector(r.Context(), gateActor(who), r.PathValue("name"), in.Key)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// setTelnetLogin keeps the login Beacon signs in to a Telnet device's account with, or changes it. The
// answer is the machine, which says that a login is kept and never what it is.
func (s *Server) setTelnetLogin(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.TelnetLoginInput
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.SetTelnetLogin(r.Context(), gateActor(who), r.PathValue("name"), r.PathValue("account"), in)
	if err != nil {
		s.keptLoginError(w, in.FromItem, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// clearTelnetLogin forgets the login Beacon keeps for a Telnet device's account.
func (s *Server) clearTelnetLogin(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	v, err := s.SSH.ClearTelnetLogin(r.Context(), gateActor(who), r.PathValue("name"), r.PathValue("account"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) runCommand(w http.ResponseWriter, r *http.Request, who bridge.Actor, secrets sshgate.SecretSource) {
	var in sshgate.RunInput
	if !readBody(w, r, &in, 2<<20) {
		return
	}
	in.Vault = secrets
	out, err := s.SSH.Run(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) searchFiles(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.SearchInput
	if !readJSON(w, r, &in) {
		return
	}
	out, err := s.SSH.SearchFiles(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) readFile(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	q := r.URL.Query()
	num := func(k string) (int, bool) {
		v := q.Get(k)
		if v == "" {
			return 0, true
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "bad_input", k+" is a whole number")
			return 0, false
		}
		return n, true
	}
	offset, ok1 := num("offset")
	if !ok1 {
		return
	}
	limit, ok2 := num("limit")
	if !ok2 {
		return
	}
	v, err := s.SSH.ReadFile(r.Context(), gateActor(who), r.PathValue("name"), q.Get("path"), offset, limit)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) writeFile(w http.ResponseWriter, r *http.Request, who bridge.Actor, secrets sshgate.SecretSource) {
	var in sshgate.WriteInput
	if !readBody(w, r, &in, 2<<20) {
		return
	}
	in.Vault = secrets
	out, err := s.SSH.WriteFileWith(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editFile(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.EditInput
	if !readBody(w, r, &in, 2<<20) {
		return
	}
	out, err := s.SSH.EditFile(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getRecording(w http.ResponseWriter, r *http.Request, p store.Principal) {
	rc, err := s.SSH.RecordingFor(p, r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	defer func() { _ = rc.Close() }()
	w.Header().Set("Content-Type", "application/x-asciicast")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="`+r.PathValue("id")+`.cast"`)
	_, _ = io.Copy(w, rc)
}
