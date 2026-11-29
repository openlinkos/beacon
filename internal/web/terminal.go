package web

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // RFC 6455 WebSocket handshake requires SHA-1
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
)

const (
	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsMaxFrameBytes = 64 << 10
	wsPingEvery     = 25 * time.Second
	wsReadTimeout   = 75 * time.Second
	wsWriteTimeout  = 15 * time.Second
)

const (
	wsOpContinuation = 0x0
	wsOpText         = 0x1
	wsOpBinary       = 0x2
	wsOpClose        = 0x8
	wsOpPing         = 0x9
	wsOpPong         = 0xA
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

	ws, err := upgradeWebSocket(w, r)
	if err != nil {
		return
	}
	defer func() { _ = ws.close(1000, "") }()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	events := make(chan sshgate.ShellEvent, 64)
	go ws.readLoop(ctx, cancel, events)
	go ws.pingLoop(ctx, cancel)

	var sessionID string
	var sessionMu sync.Mutex
	transcript, shellErr := s.SSH.InteractiveShell(ctx, v.gate(), machineName, sshgate.ShellIO{
		Cols: cols,
		Rows: rows,
		OnStart: func(id string) {
			sessionMu.Lock()
			sessionID = id
			sessionMu.Unlock()
			_ = ws.writeJSON(terminalServerMessage{
				Type:      "ready",
				SessionID: id,
				Machine:   machineName,
			})
		},
		Output: func(data []byte) error {
			return ws.writeFrame(wsOpBinary, data)
		},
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
		_ = ws.writeJSON(terminalServerMessage{
			Type:      "error",
			SessionID: sid,
			Machine:   machineName,
			Error:     shellErr.Error(),
			Code:      code,
			Message:   message,
		})
		return
	}
	_ = ws.writeJSON(terminalServerMessage{
		Type:      "exit",
		SessionID: sid,
		Machine:   machineName,
		ExitCode:  transcript.Exit,
	})
}

func wsOriginOK(r *http.Request) bool {
	if !sameOrigin(r) {
		return false
	}
	orig := strings.TrimSpace(r.Header.Get("Origin"))
	if orig == "" {
		return true
	}
	u, err := url.Parse(orig)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

type wsConn struct {
	conn      net.Conn
	br        *bufio.Reader
	writeMu   sync.Mutex
	closeOnce sync.Once
}

func upgradeWebSocket(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if !headerTokenContains(r.Header.Get("Connection"), "upgrade") ||
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "expected RFC 6455 WebSocket upgrade")
		return nil, errors.New("not a websocket upgrade")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	decodedKey, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(decodedKey) != 16 {
		workspaceError(w, http.StatusBadRequest, "bad_input", "invalid Sec-WebSocket-Key")
		return nil, errors.New("invalid websocket key")
	}
	rc := http.NewResponseController(w)
	conn, brw, err := rc.Hijack()
	if err != nil {
		workspaceError(w, http.StatusInternalServerError, "internal", "connection hijack unsupported")
		return nil, err
	}
	// Clear http.Server's request/response deadlines so interactive shells are not cut off at 2 minutes.
	_ = conn.SetDeadline(time.Time{})

	sum := sha1.Sum([]byte(key + wsGUID)) //nolint:gosec // required by RFC 6455 §4.2.2
	accept := base64.StdEncoding.EncodeToString(sum[:])
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := conn.Write([]byte(resp)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &wsConn{conn: conn, br: brw.Reader}, nil
}

func headerTokenContains(val, want string) bool {
	for _, part := range strings.Split(val, ",") {
		if strings.EqualFold(strings.TrimSpace(part), want) {
			return true
		}
	}
	return false
}

func (ws *wsConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ws.writeFrame(wsOpText, b)
}

func (ws *wsConn) writeFrame(opcode byte, payload []byte) error {
	ws.writeMu.Lock()
	defer ws.writeMu.Unlock()
	_ = ws.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	var hdr [10]byte
	hdr[0] = 0x80 | (opcode & 0x0F)
	n := len(payload)
	hdrLen := 2
	switch {
	case n < 126:
		hdr[1] = byte(n)
	case n <= 65535:
		hdr[1] = 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hdrLen = 4
	default:
		hdr[1] = 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hdrLen = 10
	}
	if _, err := ws.conn.Write(hdr[:hdrLen]); err != nil {
		return err
	}
	if n > 0 {
		if _, err := ws.conn.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

func (ws *wsConn) close(code uint16, reason string) error {
	var err error
	ws.closeOnce.Do(func() {
		payload := make([]byte, 2+len(reason))
		binary.BigEndian.PutUint16(payload[:2], code)
		copy(payload[2:], reason)
		_ = ws.writeFrame(wsOpClose, payload)
		err = ws.conn.Close()
	})
	return err
}

func (ws *wsConn) pingLoop(ctx context.Context, cancel context.CancelFunc) {
	t := time.NewTicker(wsPingEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := ws.writeFrame(wsOpPing, nil); err != nil {
				cancel()
				return
			}
		}
	}
}

func (ws *wsConn) readLoop(ctx context.Context, cancel context.CancelFunc, out chan<- sshgate.ShellEvent) {
	defer close(out)
	var msgBuf []byte
	var msgOp byte
	for {
		if ctx.Err() != nil {
			return
		}
		_ = ws.conn.SetReadDeadline(time.Now().Add(wsReadTimeout))
		fin, op, payload, err := ws.readFrame()
		if err != nil {
			cancel()
			return
		}
		switch op {
		case wsOpPing:
			_ = ws.writeFrame(wsOpPong, payload)
			continue
		case wsOpPong:
			continue
		case wsOpClose:
			cancel()
			return
		case wsOpText, wsOpBinary:
			msgOp = op
			msgBuf = append(msgBuf[:0], payload...)
		case wsOpContinuation:
			if len(msgBuf)+len(payload) > wsMaxFrameBytes {
				_ = ws.close(1009, "message too large")
				cancel()
				return
			}
			msgBuf = append(msgBuf, payload...)
		default:
			cancel()
			return
		}
		if !fin {
			continue
		}
		if msgOp == wsOpBinary {
			if len(msgBuf) > 0 {
				cp := append([]byte(nil), msgBuf...)
				select {
				case out <- sshgate.ShellEvent{Input: cp}:
				case <-ctx.Done():
					return
				}
			}
			continue
		}
		var cm terminalClientMessage
		if err := json.Unmarshal(msgBuf, &cm); err != nil {
			continue
		}
		switch cm.Type {
		case "input":
			if cm.Data != "" {
				select {
				case out <- sshgate.ShellEvent{Input: []byte(cm.Data)}:
				case <-ctx.Done():
					return
				}
			}
		case "resize":
			select {
			case out <- sshgate.ShellEvent{Resize: true, Cols: cm.Cols, Rows: cm.Rows}:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (ws *wsConn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var b [2]byte
	if _, err = io.ReadFull(ws.br, b[:]); err != nil {
		return false, 0, nil, err
	}
	fin = (b[0] & 0x80) != 0
	opcode = b[0] & 0x0F
	masked := (b[1] & 0x80) != 0
	if !masked {
		// RFC 6455 §5.1 requires all client-to-server frames to be masked.
		return false, 0, nil, errors.New("unmasked client frame")
	}
	length := uint64(b[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(ws.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(ws.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	if length > wsMaxFrameBytes {
		_ = ws.close(1009, "frame too large")
		return false, 0, nil, errors.New("frame exceeds limit")
	}
	var mask [4]byte
	if _, err = io.ReadFull(ws.br, mask[:]); err != nil {
		return false, 0, nil, err
	}
	payload = make([]byte, length)
	if length > 0 {
		if _, err = io.ReadFull(ws.br, payload); err != nil {
			return false, 0, nil, err
		}
		for i := range payload {
			payload[i] ^= mask[i&3]
		}
	}
	return fin, opcode, payload, nil
}
