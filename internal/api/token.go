package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/store"
)

// Tokens. GET /api/v1/tokens lists what the caller may see (an administrator every token; a person
// their agents'; an agent its own; a token of its own itself). A token renews itself before it expires
// (POST /api/v1/tokens/{name}/renew, its own name only). Whoever may give an agent a token changes the
// lifetime of one it has (PATCH). Deleting a token takes the agent itself, its
// owner or an administrator for an agent's token, and machines:write with access to all machines for
// one that reaches machines (bridge.DeleteToken). An owner makes a legacy token an agent's (claim).

func init() {
	Routes = append(Routes, "GET /api/v1/token", "GET /api/v1/tokens", "PATCH /api/v1/tokens/{name}", "DELETE /api/v1/tokens/{name}", "POST /api/v1/tokens/{name}/renew",
		"POST /api/v1/tokens/{name}/claim")
}

func (s *Server) registerToken(mux *http.ServeMux) {
	// GET /api/v1/token is the caller's own credential (whoami), which the released beacon-oncall's
	// drill check reads; it gives way to GET /api/v1/me.
	mux.Handle("GET /api/v1/token", s.withPrincipal("", s.whoami))
	mux.Handle("GET /api/v1/tokens", s.with("", s.listTokens))
	mux.Handle("PATCH /api/v1/tokens/{name}", s.recently("", s.setTokenLifetime))
	mux.Handle("DELETE /api/v1/tokens/{name}", s.with("", s.revokeToken))
	mux.Handle("POST /api/v1/tokens/{name}/renew", s.withPrincipal("", s.renewToken))
	mux.Handle("POST /api/v1/tokens/{name}/claim", s.recently("accounts:write", s.claimToken))
}

// ScopeProblem says why p may not use scope ("a|b"): for an agent, what its preset within its owner's
// role allows, so that it knows whom to ask.
func ScopeProblem(p store.Principal, scope string) string {
	want := strings.ReplaceAll(scope, "|", " or ")
	if p.Person() && (strings.Contains(scope, "machines:ssh") || strings.Contains(scope, "kubernetes:access")) {
		// a person whom no access rule lets in holds neither, whatever the role (store's narrowed scopes)
		return p.User + "'s role and access rules do not give the " + want + " scope; an owner can change them in the console, under People or Access rules" + p.RequestHint()
	}
	if p.Person() {
		return p.User + "'s role does not give the " + want + " scope; an owner can change it on the console's People page" + p.RequestHint()
	}
	if p.Agent == "" {
		return "the token lacks the " + want + " scope"
	}
	allowed := strings.Join(p.Scopes, ", ")
	if allowed == "" {
		allowed = "nothing"
	}
	gives := ""
	if role := store.WeakestPreset(strings.Split(scope, "|")[0]); role != "" {
		gives = "; the role " + role + " gives it"
	}
	return p.Name() + " may not use the " + want + " scope: its role (" + p.Preset + ") within its owner's role allows " + allowed + gives + p.RequestHint()
}

func (s *Server) whoami(w http.ResponseWriter, r *http.Request, p store.Principal) {
	v, err := s.Bridge.Whoami(p, viaOf(r))
	if err != nil {
		s.tokenError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) listTokens(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	list, err := s.Bridge.Tokens(who)
	if err != nil {
		writeError(w, http.StatusForbidden, "auth.scope", "the token list is for people, agents and tokens")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": list})
}

// renewToken gives the caller's own token a new secret, shown once; the old one works ten minutes more.
func (s *Server) renewToken(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if p.Token == "" || p.Token != r.PathValue("name") {
		writeError(w, http.StatusForbidden, "token.not_yours", "a token renews only itself: send this request with the token named in the path")
		return
	}
	who, ok := s.actorFor(w, r, p)
	if !ok {
		return
	}
	out, err := s.Bridge.RenewToken(r.Context(), p, who)
	if err != nil {
		s.tokenError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// setTokenLifetime gives an agent's token another lifetime from now: {expires}, such as 90d, or never.
func (s *Server) setTokenLifetime(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Expires string `json:"expires"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var ttl time.Duration // refused, after who may not is
	if in.Expires != "" {
		d, err := ctl.ParseTTL(in.Expires)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		ttl = d
	}
	v, err := s.Bridge.SetTokenLifetime(r.Context(), who, r.PathValue("name"), ttl)
	if err != nil {
		s.agentError(w, err, "token.not_found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// revokeToken deletes a token (bridge.DeleteToken). A token the caller may not delete gets the same
// answer as one that does not exist (bridge.TokenRefusal).
func (s *Server) revokeToken(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	name := r.PathValue("name")
	err := bridge.TokenRefusal(s.Bridge.DeleteToken(r.Context(), who, name), name)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "token.not_found", err.Error())
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "token.forbidden", err.Error())
	default:
		s.Log.Error("revoke token failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}

// claimToken makes a legacy token an agent's: {owner, agent, role}; preset is the role's earlier name.
func (s *Server) claimToken(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Owner  string  `json:"owner"`
		Agent  string  `json:"agent"`
		Role   *string `json:"role"`
		Preset *string `json:"preset"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	role, err := oneRole(in.Role, in.Preset)
	if err != nil {
		s.agentError(w, err, "token.not_found")
		return
	}
	if role == nil {
		role = new(string)
	}
	v, err := s.Bridge.ClaimToken(r.Context(), who, r.PathValue("name"), in.Owner, in.Agent, *role)
	if err != nil {
		s.agentError(w, err, "token.not_found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// tokenError maps the token operations' errors to HTTP answers.
func (s *Server) tokenError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrTokenTooSoon):
		writeError(w, http.StatusTooManyRequests, "token.too_soon", err.Error())
	case errors.Is(err, bridge.ErrTokenNotRenewable), errors.Is(err, bridge.ErrOAuthNotRenewable):
		writeError(w, http.StatusForbidden, "token.not_renewable", err.Error())
	case errors.Is(err, store.ErrNotFound): // revoked between the check and the call
		writeError(w, http.StatusUnauthorized, "auth.invalid", "the token is unknown or has expired")
	case errors.Is(err, bridge.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("token operation failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}
