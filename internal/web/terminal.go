package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// The opcodes the terminal's tests write.
const (
	wsOpText   = 0x1
	wsOpBinary = 0x2
)

type terminalClientMessage struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type terminalServerMessage struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	Machine   string `json:"machine,omitempty"`
	ExitCode  *int   `json:"exitCode,omitempty"`
	Error     string `json:"error,omitempty"`   // what failed, as the SSH channel says it
	Code      string `json:"code,omitempty"`    // what failed, as a stable code (the API's error codes)
	Message   string `json:"message,omitempty"` // what failed, in the viewer's words and language
}

// terminalFailure says why a browser terminal could not open a session, as a code and in words.
func (s *Server) terminalFailure(err error) (code, message string) {
	switch {
	case errors.Is(err, sshgate.ErrDisconnected):
		return "machine.disconnected", s.t("Machine not connected: start the connector on the machine")
	case errors.Is(err, sshgate.ErrUnreachable):
		return "machine.unreachable", s.t("Beacon could not reach the machine: check its address, firewall and SSH service")
	case errors.Is(err, sshgate.ErrPaused):
		return "ssh.paused", s.t("Access to machines is paused")
	case errors.Is(err, sshgate.ErrNoMachine), errors.Is(err, sshgate.ErrForbidden):
		return "machine.forbidden", s.t("This machine is outside your machine access")
	case errors.Is(err, sshgate.ErrDenied):
		return "access.denied", s.t("The access rules do not give you a shell on this machine as this account")
	case errors.Is(err, sshgate.ErrTerminated):
		return "session.terminated", s.t("A person ended this session")
	case errors.Is(err, sshgate.ErrDisabled):
		return "ssh.disabled", s.t("The SSH channel is off")
	}
	return "failed", s.t("The browser terminal could not open a session on the machine")
}

// workspaceTerminal upgrades a same-origin console request from a signed-in human account with
// machines:ssh into a recorded interactive Web SSH session over RFC 6455 WebSockets.
func (s *Server) workspaceTerminal(w http.ResponseWriter, r *http.Request) {
	headers(w)
	w.Header().Set("Cache-Control", "private, no-store")

	v := s.viewer(r)
	switch {
	case v == nil:
		workspaceError(w, http.StatusUnauthorized, "auth.required", "sign in to Beacon")
		return
	case !v.person():
		workspaceError(w, http.StatusForbidden, "auth.person_required", "interactive browser terminals require a personal Beacon account")
		return
	case !wsOriginOK(r):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "the request must be same-origin")
		return
	case !equal(r.URL.Query().Get("csrf"), v.Session.CSRF):
		workspaceError(w, http.StatusForbidden, "csrf.invalid", "refresh the workspace before opening a terminal")
		return
	case !v.has("machines:ssh"):
		workspaceError(w, http.StatusForbidden, "auth.forbidden", "the account lacks machines:ssh permission")
		return
	case s.SSH == nil:
		workspaceError(w, http.StatusServiceUnavailable, "ssh.disabled", "the SSH channel is not configured")
		return
	}

	machineName := strings.TrimSpace(r.PathValue("name"))
	if machineName == "" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "machine name is required")
		return
	}
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))

	ws, err := wsconn.Upgrade(w, r)
	if err != nil {
		var p *wsconn.Problem
		if errors.As(err, &p) {
			workspaceError(w, p.Status, p.Code, p.Message)
		}
		return
	}
	defer func() { _ = ws.Close(1000, "") }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	events := make(chan sshgate.ShellEvent, 64)
	go readTerminal(ctx, cancel, ws, events)
	go ws.PingLoop(ctx, cancel)

	var sessionID string
	var sessionMu sync.Mutex
	transcript, shellErr := s.SSH.InteractiveShell(ctx, v.gate(), machineName, sshgate.ShellIO{
		Cols:    cols,
		Rows:    rows,
		Account: strings.TrimSpace(r.URL.Query().Get("account")),
		OnStart: func(id string) {
			sessionMu.Lock()
			sessionID = id
			sessionMu.Unlock()
			_ = ws.WriteJSON(terminalServerMessage{
				Type:      "ready",
				SessionID: id,
				Machine:   machineName,
			})
		},
		Output: ws.WriteBinary,
		Events: events,
	})

	sessionMu.Lock()
	sid := sessionID
	sessionMu.Unlock()
	if sid == "" {
		sid = transcript.ID
	}

	if shellErr != nil && ctx.Err() == nil {
		code, message := s.forRequest(r).terminalFailure(shellErr)
		_ = ws.WriteJSON(terminalServerMessage{
			Type:      "error",
			SessionID: sid,
			Machine:   machineName,
			Error:     shellErr.Error(),
			Code:      code,
			Message:   message,
		})
		return
	}
	_ = ws.WriteJSON(terminalServerMessage{
		Type:      "exit",
		SessionID: sid,
		Machine:   machineName,
		ExitCode:  transcript.Exit,
	})
}

func wsOriginOK(r *http.Request) bool { return sameOrigin(r) && wsconn.SameOrigin(r) }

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
			case "input":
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
