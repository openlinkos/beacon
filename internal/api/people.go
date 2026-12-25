package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// People, invitations and the caller's SSH keys. Managing people needs accounts:write, which an owner has,
// and an agent or a token that was given it (the bridge checks that the caller covers the role of whoever it
// acts on, and that an agent administers where it gets hold of someone's way in): listing them, inviting,
// changing roles, disabling, making and withdrawing password reset links, resetting two-factor sign-in,
// ending their sessions, removing them. A person reads their own account; any credential with machines:ssh
// manages its own SSH keys (an agent's are its agent's, shown to its owner).

func init() {
	Routes = append(Routes,
		"GET /api/v1/users", "GET /api/v1/users/{name}", "PATCH /api/v1/users/{name}", "DELETE /api/v1/users/{name}",
		"POST /api/v1/users/{name}/reset", "DELETE /api/v1/users/{name}/reset", "DELETE /api/v1/users/{name}/two-factor",
		"GET /api/v1/users/{name}/sessions", "DELETE /api/v1/users/{name}/sessions",
		"GET /api/v1/invitations", "POST /api/v1/invitations", "DELETE /api/v1/invitations/{id}",
		"GET /api/v1/ssh-keys", "POST /api/v1/ssh-keys", "DELETE /api/v1/ssh-keys")
}

func (s *Server) registerPeople(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/users", s.with("accounts:write", s.listUsers))
	mux.Handle("GET /api/v1/users/{name}", s.with("", s.getUser))
	mux.Handle("PATCH /api/v1/users/{name}", s.with("accounts:write", s.updateUser))
	mux.Handle("DELETE /api/v1/users/{name}", s.with("accounts:write", s.deleteUser))
	mux.Handle("POST /api/v1/users/{name}/reset", s.with("accounts:write", s.resetUser))
	mux.Handle("DELETE /api/v1/users/{name}/reset", s.with("accounts:write", s.withdrawReset))
	mux.Handle("DELETE /api/v1/users/{name}/two-factor", s.with("accounts:write", s.resetTwoFactor))
	mux.Handle("GET /api/v1/users/{name}/sessions", s.with("accounts:write", s.userSessions))
	mux.Handle("DELETE /api/v1/users/{name}/sessions", s.with("accounts:write", s.endUserSessions))
	mux.Handle("GET /api/v1/invitations", s.with("accounts:write", s.listInvitations))
	mux.Handle("POST /api/v1/invitations", s.with("accounts:write", s.inviteUser))
	mux.Handle("DELETE /api/v1/invitations/{id}", s.with("accounts:write", s.withdrawInvitation))
	mux.Handle("GET /api/v1/ssh-keys", s.with("machines:ssh", s.listKeys))
	mux.Handle("POST /api/v1/ssh-keys", s.with("machines:ssh", s.addKey))
	mux.Handle("DELETE /api/v1/ssh-keys", s.with("machines:ssh", s.removeKey))
}

// peopleError maps the operations' errors on people and keys to HTTP answers; notFound is the code for
// a person or a key that does not exist.
func (s *Server) peopleError(w http.ResponseWriter, err error, notFound string) {
	if mailError(w, err) || personOnlyError(w, err) || recentError(w, err) {
		return
	}
	switch {
	case errors.Is(err, bridge.ErrForbidden):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, store.ErrLastOwner):
		writeError(w, http.StatusConflict, "user.last_owner", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "key.exists", err.Error())
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "user.changed", "the account changed since it was read; read it again")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, notFound, err.Error())
	case errors.Is(err, store.ErrTwoFactorOff):
		writeError(w, http.StatusConflict, "two_factor.off", err.Error())
	case errors.Is(err, store.ErrEmailCodesNeedAddress):
		writeError(w, http.StatusConflict, "two_factor.email_on", err.Error())
	case errors.Is(err, bridge.ErrBadInput), errors.Is(err, store.ErrBadDisplayName):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded), errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("people operation failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}

// listUsers answers {users, invitations, reset_links}: everyone, the pending invitations and the pending
// password reset links (never their codes).
func (s *Server) listUsers(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	users, invs, err := s.Bridge.Users(who)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	resets, err := s.Bridge.ResetLinks(who)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "invitations": invs, "reset_links": resets})
}

// getUser is one person, for an administrator or the person themself, with how many items their own vault
// holds: what removing them deletes.
func (s *Server) getUser(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	u, err := s.Bridge.User(who, r.PathValue("name"))
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	out := struct {
		bridge.UserView
		VaultItems *int `json:"vault_items,omitempty"`
	}{UserView: u}
	if s.Vault != nil {
		if n, err := s.Vault.PersonalItems(u.Username); err == nil {
			out.VaultItems = &n
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.UserChange
	if !readJSON(w, r, &in) || !goodVersion(w, in.IfVersion) {
		return
	}
	u, err := s.Bridge.UpdateUser(r.Context(), who, r.PathValue("name"), in)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// deleteUser removes a person with their agents and their personal vault; answers the agents that went with
// them.
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	name := r.PathValue("name")
	agents, err := s.Bridge.DeleteUser(r.Context(), who, name)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	if agents == nil {
		agents = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": name, "agents": agents})
}

// resetUser makes a password reset link; with {send: true} it goes to the person's confirmed address
// instead of the answer.
func (s *Server) resetUser(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Send bool `json:"send"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	l, err := s.Bridge.ResetLinkWith(r.Context(), who, r.PathValue("name"), in.Send)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (s *Server) withdrawReset(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	n, err := s.Bridge.WithdrawResetLinks(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.peopleError(w, err, "link.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"withdrawn": n})
}

func (s *Server) resetTwoFactor(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.Bridge.ResetTwoFactor(r.Context(), who, r.PathValue("name")); err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) userSessions(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	list, err := s.Bridge.UserSessions(who, r.PathValue("name"))
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

func (s *Server) endUserSessions(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	n, err := s.Bridge.EndUserSessions(r.Context(), who, r.PathValue("name"))
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"ended": n})
}

func (s *Server) listInvitations(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	_, invs, err := s.Bridge.Users(who)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": invs})
}

// inviteUser makes an invitation: {role, note, email}. The answer's url carries the code, shown this
// once; with email the link is sent to that address instead, and shown to nobody else.
func (s *Server) inviteUser(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in bridge.InviteInput
	if !readJSON(w, r, &in) {
		return
	}
	l, err := s.Bridge.InviteWith(r.Context(), who, in)
	if err != nil {
		s.peopleError(w, err, "user.not_found")
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

// withdrawInvitation withdraws a pending invitation, or a pending password reset link, by its ID.
func (s *Server) withdrawInvitation(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	l, err := s.Bridge.WithdrawLink(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.peopleError(w, err, "link.not_found")
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) listKeys(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	keys, err := s.Bridge.SSHKeys(who, "")
	if err != nil {
		s.peopleError(w, err, "key.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *Server) addKey(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Key     string `json:"key"`
		Comment string `json:"comment"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	k, err := s.Bridge.AddSSHKey(r.Context(), who, "", in.Key, in.Comment)
	if err != nil {
		s.peopleError(w, err, "key.not_found")
		return
	}
	writeJSON(w, http.StatusCreated, k)
}

func (s *Server) removeKey(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	fp := r.URL.Query().Get("fingerprint")
	if fp == "" {
		writeError(w, http.StatusBadRequest, "bad_input", "give the key's fingerprint: ?fingerprint=SHA256:…")
		return
	}
	if err := s.Bridge.RemoveSSHKey(r.Context(), who, "", fp); err != nil {
		s.peopleError(w, err, "key.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "fingerprint": fp})
}
