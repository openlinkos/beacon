package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// The browser terminal: GET /api/v1/machines/{name}/terminal upgrades a person's console session to a
// WebSocket that carries a recorded interactive shell on the machine, as the person's own SSH would.
// Only a person signed in to the console opens one, from Beacon's own pages, with the session's CSRF
// secret in the query (a browser cannot set headers on a WebSocket) and machines:ssh; the access rules
// then decide, as for SSH. Agents and scripts use SSH itself or run_command.

func init() {
	Routes = append(Routes, "GET /api/v1/machines/{name}/terminal")
}

// terminalClientMessage is what the browser sends besides typed bytes (binary messages).
type terminalClientMessage struct {
	Type string `json:"type"` // input, paste (pasted text, taken as input) or resize
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// terminalServerMessage is what the terminal tells the browser besides the shell's output (binary).
type terminalServerMessage struct {
	Type      string `json:"type"` // ready, participants, error or exit
	SessionID string `json:"sessionId,omitempty"`
	// Participants are who is in the session through a share now (participants); none when nobody is.
	Participants []sshgate.Participant `json:"participants,omitempty"`
	Machine      string                `json:"machine,omitempty"`
	User         string                `json:"user,omitempty"`     // ready: the account signed in as
	Protocol     string                `json:"protocol,omitempty"` // ready: ssh, or telnet on a Telnet device
	ExitCode     *int                  `json:"exitCode,omitempty"`
	Error        string                `json:"error,omitempty"`   // what failed, as the SSH channel says it
	Code         string                `json:"code,omitempty"`    // what failed, as a stable code
	Message      string                `json:"message,omitempty"` // what failed, in the person's language
}

// terminalFailure says why a browser terminal could not open a session, as a code and in words.
func terminalFailure(l i18n.Lang, err error) (code, message string) {
	switch {
	case errors.Is(err, sshgate.ErrDisconnected):
		return "machine.disconnected", i18n.T(l, "Machine not connected: start the connector on the machine")
	case errors.Is(err, sshgate.ErrTelnet):
		return "machine.telnet", i18n.T(l, "This is a Telnet device: only its shell and commands work there")
	case errors.Is(err, sshgate.ErrTelnetSignIn):
		return "machine.telnet_sign_in", i18n.T(l, "Beacon could not sign in to the Telnet device: check the login it keeps for this account and its prompts")
	case errors.Is(err, sshgate.ErrTelnetUnreachable):
		return "machine.unreachable", i18n.T(l, "Beacon could not reach the Telnet device: check its address, the firewall and its Telnet service")
	case errors.Is(err, sshgate.ErrUnreachable):
		return "machine.unreachable", i18n.T(l, "Beacon could not reach the machine: check its address, firewall and SSH service")
	case errors.Is(err, sshgate.ErrAuthRefused):
		return "machine.auth_refused", i18n.T(l, "The machine refused Beacon's certificate for this account: check that the account exists on the machine and that its sshd trusts Beacon's certificate authority")
	case errors.Is(err, sshgate.ErrPaused):
		return "ssh.paused", i18n.T(l, "Access to machines is paused")
	case errors.Is(err, sshgate.ErrNoMachine), errors.Is(err, sshgate.ErrForbidden):
		return "machine.forbidden", i18n.T(l, "This machine is outside your machine access")
	case errors.Is(err, sshgate.ErrDenied):
		return "access.denied", i18n.T(l, "The access rules do not give you a shell on this machine as this account")
	case errors.Is(err, sshgate.ErrTerminated):
		return "session.terminated", i18n.T(l, "A person ended this session")
	case errors.Is(err, sshgate.ErrDisabled):
		return "ssh.disabled", i18n.T(l, "The SSH channel is off")
	}
	return "failed", i18n.T(l, "The browser terminal could not open a session on the machine")
}

// terminatedMessage says who ended a session and why, as its record has them, for the person whose
// terminal it was: as the session's page and the chat say it.
func terminatedMessage(l i18n.Lang, r store.SessionRecord) string {
	if r.StoppedBy == "" {
		return i18n.T(l, "A person ended this session")
	}
	return i18n.T(l, "%s ended this session: %s", r.StoppedBy, r.StopReason)
}

func (s *Server) machineTerminal(w http.ResponseWriter, r *http.Request) {
	c, ok := s.ConsoleSessionOf(r)
	switch {
	case !ok:
		writeError(w, http.StatusUnauthorized, "auth.required", "sign in to Beacon")
		return
	case !sameOrigin(r) || !wsconn.SameOrigin(r):
		writeError(w, http.StatusForbidden, "auth.cross_origin", "the browser terminal opens only from Beacon's own pages")
		return
	case !equalSecret(r.URL.Query().Get("csrf"), c.Session.CSRF):
		writeError(w, http.StatusForbidden, "auth.csrf", "the csrf parameter is missing or does not match the session; reload the console")
		return
	case !c.Principal.Has("machines:ssh"):
		writeError(w, http.StatusForbidden, "auth.scope", ScopeProblem(c.Principal, "machines:ssh"))
		return
	case s.SSH == nil:
		writeError(w, http.StatusServiceUnavailable, "ssh.disabled", "the SSH channel is not configured")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))

	ws, err := wsconn.Upgrade(w, r)
	if err != nil {
		var p *wsconn.Problem
		if errors.As(err, &p) {
			writeError(w, p.Status, p.Code, p.Message)
		}
		return
	}
	defer func() { _ = ws.Close(1000, "") }()
	s.Auth.Store.TouchConsoleSession(c.Session)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	events := make(chan sshgate.ShellEvent, 64)
	go readTerminal(ctx, cancel, ws, events)
	go ws.PingLoop(ctx, cancel)

	var (
		mu        sync.Mutex
		sessionID string
	)
	who := bridge.ActorOf(c.Principal, "console")
	who.Address = s.clientAddress(r)
	transcript, shellErr := s.SSH.InteractiveShell(ctx, gateActor(who), name, sshgate.ShellIO{
		Cols: cols, Rows: rows, Account: strings.TrimSpace(r.URL.Query().Get("account")),
		Started: func(st sshgate.ShellStart) {
			mu.Lock()
			sessionID = st.ID
			mu.Unlock()
			_ = ws.WriteJSON(terminalServerMessage{Type: "ready", SessionID: st.ID, Machine: name, User: st.Account, Protocol: st.Protocol})
		},
		Output: ws.WriteBinary,
		Events: events,
		Participants: func(ps []sshgate.Participant) {
			mu.Lock()
			id := sessionID
			mu.Unlock()
			_ = ws.WriteJSON(terminalServerMessage{Type: "participants", SessionID: id, Machine: name, Participants: ps})
		},
	})
	mu.Lock()
	sid := sessionID
	mu.Unlock()
	if sid == "" {
		sid = transcript.ID
	}
	if shellErr != nil && ctx.Err() == nil {
		lang := i18n.EN
		if s.Console != nil {
			lang = s.Console.Language(r)
		}
		code, message := terminalFailure(lang, shellErr)
		if errors.Is(shellErr, sshgate.ErrTerminated) {
			message = terminatedMessage(lang, transcript.SessionRecord)
		}
		_ = ws.WriteJSON(terminalServerMessage{Type: "error", SessionID: sid, Machine: name, Error: shellErr.Error(), Code: code, Message: message})
		return
	}
	_ = ws.WriteJSON(terminalServerMessage{Type: "exit", SessionID: sid, Machine: name, ExitCode: transcript.Exit})
}

// readTerminal reads the browser's messages into shell events: binary messages and input messages are
// typed, resize messages resize.
func readTerminal(ctx context.Context, cancel context.CancelFunc, ws *wsconn.Conn, out chan<- sshgate.ShellEvent) {
	defer close(out)
	for ctx.Err() == nil {
		isBinary, msg, err := ws.ReadMessage()
		if err != nil {
			cancel()
			return
		}
		var ev sshgate.ShellEvent
		if isBinary {
			ev.Input = msg
		} else {
			var cm terminalClientMessage
			if json.Unmarshal(msg, &cm) != nil {
				continue
			}
			switch cm.Type {
			case "input", "paste":
				ev.Input = []byte(cm.Data)
			case "resize":
				ev = sshgate.ShellEvent{Resize: true, Cols: cm.Cols, Rows: cm.Rows}
			}
		}
		if !ev.Resize && len(ev.Input) == 0 {
			continue
		}
		select {
		case out <- ev:
		case <-ctx.Done():
			return
		}
	}
}
