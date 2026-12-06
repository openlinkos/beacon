package api

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// Connection tokens (sshgate's connect_tokens.go): a person makes one for a machine and one of the
// accounts they may use there, and pastes its secret as the password into their own ssh, sftp, scp or any
// other SSH client, for that machine and account alone. Making one takes a recent sign-in, as a credential
// does; the person lists their tokens and revokes them, which closes what they opened. Only people have
// them: agents and tokens sign in to the SSH channel with keys of their own (auth.person_required).

func init() {
	Routes = append(Routes, "GET /api/v1/connection-tokens", "POST /api/v1/connection-tokens", "DELETE /api/v1/connection-tokens/{id}")
}

func (s *Server) registerConnectTokens(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/connection-tokens", s.withPrincipal("", s.listConnectTokens))
	mux.Handle("POST /api/v1/connection-tokens", s.withPrincipal("", s.createConnectToken))
	mux.Handle("DELETE /api/v1/connection-tokens/{id}", s.withPrincipal("", s.revokeConnectToken))
}

// personOnly refuses anyone but a person, with what agents and tokens use instead.
func personOnly(w http.ResponseWriter, p store.Principal) bool {
	if p.Person() {
		return true
	}
	writeError(w, http.StatusForbidden, "auth.person_required", sshgate.ErrPersonOnly.Error())
	return false
}

func (s *Server) listConnectTokens(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !personOnly(w, p) {
		return
	}
	out, err := s.SSH.ConnectTokens(gateActor(bridge.ActorOf(p, viaOf(r))))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (s *Server) createConnectToken(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !personOnly(w, p) {
		return
	}
	var in sshgate.ConnectTokenInput
	if !readJSON(w, r, &in) {
		return
	}
	if !s.Auth.Recent(p, 0) {
		writeError(w, http.StatusForbidden, "auth.recent_sign_in", "a connection token needs a recent sign-in; enter your password again (POST /api/v1/sign-in/confirm)")
		return
	}
	info := store.SessionInfo{Address: s.Auth.ClientAddr(r).String(), UserAgent: r.UserAgent()}
	out, err := s.SSH.CreateConnectToken(r.Context(), gateActor(bridge.ActorOf(p, viaOf(r))), in, s.sshAddr(), info)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) revokeConnectToken(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !personOnly(w, p) {
		return
	}
	out, err := s.SSH.RevokeConnectToken(r.Context(), gateActor(bridge.ActorOf(p, viaOf(r))), r.PathValue("id"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
