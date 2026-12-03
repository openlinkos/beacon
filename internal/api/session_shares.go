package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// Sharing a live session (sshgate's share.go): whoever may end a session with a terminal, if a person,
// shares it with another person or as a link any signed-in person may use, to watch or to watch and type,
// sees who is in it, removes them and ends shares. People join from the console over a WebSocket, as the
// browser terminal opens one; agents and tokens never join. A share widens nobody's access: the joiner's
// own access decides whether they may see the session and whether they may type in it.

func init() {
	Routes = append(Routes, "POST /api/v1/sessions/{id}/shares", "GET /api/v1/sessions/{id}/shares", "DELETE /api/v1/sessions/{id}/shares/{share}",
		"DELETE /api/v1/sessions/{id}/participants/{name}", "GET /api/v1/sessions/{id}/shares/{share}/join", "GET /api/v1/shared-sessions")
}

func (s *Server) registerSessionShares(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/sessions/{id}/shares", s.with("machines:write|machines:ssh", s.shareSession))
	mux.Handle("GET /api/v1/sessions/{id}/shares", s.with("machines:write|machines:ssh", s.sessionShares))
	mux.Handle("DELETE /api/v1/sessions/{id}/shares/{share}", s.with("machines:write|machines:ssh", s.endSessionShare))
	mux.Handle("DELETE /api/v1/sessions/{id}/participants/{name}", s.with("machines:write|machines:ssh", s.removeParticipant))
	mux.Handle("GET /api/v1/shared-sessions", s.withPrincipal("sessions:read|machines:ssh", s.sharedSessions))
	mux.HandleFunc("GET /api/v1/sessions/{id}/shares/{share}/join", s.joinSession)
}

// joinPath is the console's page that joins a session through a share: for a link, with its code.
func joinPath(sh sshgate.SessionShare) string {
	p := "/workspace/sessions/" + url.PathEscape(sh.Session) + "/join/" + url.PathEscape(sh.ID)
	if sh.Code != "" {
		p += "?code=" + url.QueryEscape(sh.Code)
	}
	return p
}

// sharedSession is a share as the API gives it: with the console's page that joins through it.
type sharedSession struct {
	sshgate.SessionShare
	URL string `json:"url"`
}

func (s *Server) shareSession(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.ShareInput
	if !readJSON(w, r, &in) {
		return
	}
	sh, err := s.SSH.Share(r.Context(), gateActor(who), r.PathValue("id"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sharedSession{sh, joinPath(sh)})
}

func (s *Server) sessionShares(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.SSH.Shares(gateActor(who), r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) endSessionShare(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.EndShare(r.Context(), gateActor(who), r.PathValue("id"), r.PathValue("share")); err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": r.PathValue("id"), "share": r.PathValue("share"), "ended": true})
}

func (s *Server) removeParticipant(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.RemoveParticipant(r.Context(), gateActor(who), r.PathValue("id"), r.PathValue("name")); err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": r.PathValue("id"), "removed": r.PathValue("name")})
}

// sharedSessions lists the live sessions shared with the person calling.
func (s *Server) sharedSessions(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !p.Person() {
		writeError(w, http.StatusForbidden, "auth.person_required", "sessions are shared with people; an agent or a token has none")
		return
	}
	if s.SSH == nil {
		writeError(w, http.StatusServiceUnavailable, "ssh.disabled", "the SSH channel is not configured")
		return
	}
	shares := s.SSH.SharedWith(gateActor(bridge.ActorOf(p, viaOf(r))))
	out := make([]sharedSession, 0, len(shares))
	for _, sh := range shares {
		out = append(out, sharedSession{sh, joinPath(sh)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": out})
}

// joinMessage is what the join WebSocket says besides the session's events: the header as the session
// is, and why joining failed.
type joinMessage struct {
	Type  string `json:"type"` // error
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// joinSession puts a person signed in to the console in a live session through a share, over a
// WebSocket from Beacon's own pages with the session's CSRF secret, as the browser terminal opens one.
// Once it is open, the server sends the header (the session, its size, who is in it, and the person's own
// place and what they may do), then the session's events as a watcher gets them, or an error with a
// stable code; the browser sends what is typed as the terminal does, which reaches the machine only when
// the share and the person's own access let them type.
func (s *Server) joinSession(w http.ResponseWriter, r *http.Request) {
	c, ok := s.ConsoleSessionOf(r)
	switch {
	case !ok:
		writeError(w, http.StatusUnauthorized, "auth.required", "sign in to Beacon")
		return
	case !sameOrigin(r) || !wsconn.SameOrigin(r):
		writeError(w, http.StatusForbidden, "auth.cross_origin", "a shared session opens only from Beacon's own pages")
		return
	case !equalSecret(r.URL.Query().Get("csrf"), c.Session.CSRF):
		writeError(w, http.StatusForbidden, "auth.csrf", "the csrf parameter is missing or does not match the session; reload the console")
		return
	case !c.Principal.Has("sessions:read") && !c.Principal.Has("machines:ssh"):
		writeError(w, http.StatusForbidden, "auth.scope", ScopeProblem(c.Principal, "sessions:read|machines:ssh"))
		return
	case s.SSH == nil:
		writeError(w, http.StatusServiceUnavailable, "ssh.disabled", "the SSH channel is not configured")
		return
	}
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
	typed := make(chan sshgate.ShellEvent, 64)
	who := gateActor(bridge.ActorOf(c.Principal.From(s.Auth.ClientAddr(r)), "console"))
	start, events, err := s.SSH.Join(ctx, who, r.PathValue("id"), r.PathValue("share"), r.URL.Query().Get("code"), typed)
	if err != nil {
		_, code, known := gateProblem(err)
		if !known {
			code = "upstream"
		}
		_ = ws.WriteJSON(joinMessage{Type: "error", Code: code, Error: err.Error()})
		return
	}
	go readTerminal(ctx, cancel, ws, typed)
	go ws.PingLoop(ctx, cancel)
	if ws.WriteJSON(start) != nil {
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
			if ws.WriteJSON(ev) != nil || ev.Type == "end" {
				return
			}
		}
	}
}
