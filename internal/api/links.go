package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// One-time links, over REST and without a credential: the link that sets Beacon up with its first owner
// (beacon setup), an invitation to join with a role, a password reset, and the link sent to a person's
// email address to confirm it. GET /api/v1/links/{code} says what the link is for, so that its page can
// ask for the right things; POST uses it: a new account, a new password, or a confirmed address (which
// signs nobody in). Guessing codes counts against the address like guessing tokens. Using a link signs the
// person in, unless their account has two-factor sign-in or the owner requires it: a link alone never
// passes the second factor, so they sign in with the new password then.

func init() {
	PublicRoutes = append(PublicRoutes, "GET /api/v1/links/{code}", "POST /api/v1/links/{code}")
}

func (s *Server) registerLinks(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/links/{code}", s.getLink)
	mux.HandleFunc("POST /api/v1/links/{code}", s.useLink)
}

// LinkInfo is a one-time link as its page shows it, never with its code.
type LinkInfo struct {
	Kind      string    `json:"kind"`                 // setup, invite, reset or verify
	Role      string    `json:"role,omitempty"`       // an invitation's role (setup: owner)
	Note      string    `json:"note,omitempty"`       // an invitation's note from whoever made it
	InvitedBy string    `json:"invited_by,omitempty"` // who made an invitation
	User      string    `json:"user,omitempty"`       // the account a reset or a confirmation is for
	Email     string    `json:"email,omitempty"`      // where an invitation was sent; the address a verify link confirms
	Expires   time.Time `json:"expires"`
	// Tokens, for a reset, are the tokens of the person's agents that a new password leaves working
	// unless the reset revokes them too.
	Tokens []string `json:"tokens,omitempty"`
	// Choose, for a setup link, are those of language and timezone that whoever uses it chooses for the
	// install, as nobody has given them.
	Choose []string `json:"choose,omitempty"`
}

// linkBlocked answers 429 when the address has failed too often.
func (s *Server) linkBlocked(w http.ResponseWriter, r *http.Request) bool {
	if d, blocked := s.Auth.BlockedFor(r); blocked {
		w.Header().Set("Retry-After", RetryAfter(d))
		writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed attempts from this address; try again in "+WaitWords(d))
		return true
	}
	return false
}

// linkError answers a link that does not work, or a choice the link's form does not take. An unknown
// code counts as a failure from the address.
func (s *Server) linkError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrLinkExpired):
		writeError(w, http.StatusGone, "link.expired", "this link has expired; ask for a new one")
	case errors.Is(err, store.ErrLinkWithdrawn):
		writeError(w, http.StatusGone, "link.withdrawn", "this link no longer works: whoever made it may no longer make such a link")
	case errors.Is(err, store.ErrBadLink):
		s.Auth.Fail(r)
		writeError(w, http.StatusNotFound, "link.not_found", "this link does not work: it was used already, or it is wrong")
	case errors.Is(err, store.ErrHasAccounts):
		writeError(w, http.StatusConflict, "setup.done", "Beacon is set up already: sign in, or ask an owner for an invitation")
	case errors.Is(err, store.ErrReservedUsername):
		writeError(w, http.StatusBadRequest, "user.reserved", err.Error())
	case errors.Is(err, store.ErrBadUsername):
		writeError(w, http.StatusBadRequest, "user.bad_username", err.Error())
	case errors.Is(err, store.ErrBadDisplayName):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "user.exists", err.Error())
	case errors.Is(err, store.ErrPasswordShort), errors.Is(err, store.ErrPasswordLong), errors.Is(err, store.ErrPasswordUsername), errors.Is(err, store.ErrPasswordCommon):
		writeError(w, http.StatusBadRequest, "password.weak", err.Error())
	case errors.Is(err, bridge.ErrUnrecorded), errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("one-time link failed", "err", err)
		writeError(w, http.StatusInternalServerError, "link.failed", "that did not work; try again")
	}
}

// link is the working link the request names, or the answer that it does not work.
func (s *Server) link(w http.ResponseWriter, r *http.Request) (store.AccountLink, bool) {
	if s.linkBlocked(w, r) {
		return store.AccountLink{}, false
	}
	l, err := s.Auth.Store.Link("", r.PathValue("code"))
	if err == nil && l.Kind == store.LinkSetup && s.Auth.Store.HasAccounts() {
		err = store.ErrHasAccounts
	}
	if err != nil {
		s.linkError(w, r, err)
		return store.AccountLink{}, false
	}
	return l, true
}

func (s *Server) getLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.link(w, r)
	if !ok {
		return
	}
	out := LinkInfo{Kind: l.Kind, Role: l.Role, Expires: l.Expires}
	switch l.Kind {
	case store.LinkSetup:
		if s.Settings != nil {
			var err error
			if out.Choose, err = s.Settings.FirstOwnerChooses(); err != nil {
				s.linkError(w, r, err)
				return
			}
		}
	case store.LinkInvite:
		out.Note, out.InvitedBy, out.Email = l.Note, l.CreatedBy, l.Email
	case store.LinkVerify:
		out.User, out.Email = l.User, l.Email
	case store.LinkReset:
		out.User = l.User
		for _, t := range s.Bridge.PersonTokens(l.User) {
			out.Tokens = append(out.Tokens, t.Name)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// useLink takes {username, display_name, password} for a setup link or an invitation, {password,
// revoke_tokens} for a reset. It answers the finished sign-in, as POST /sign-in does, or {status:
// sign_in} when the person signs in with the second factor next. A setup link also takes the {language,
// timezone} the first owner chose, which become the install's own where its first start took Beacon's
// defaults for them (config.Manager.FirstOwner).
func (s *Server) useLink(w http.ResponseWriter, r *http.Request) {
	if !fromSameSite(w, r) {
		return
	}
	var in struct {
		Username     string `json:"username"`
		DisplayName  string `json:"display_name"`
		Password     string `json:"password"`
		RevokeTokens bool   `json:"revoke_tokens"`
		Language     string `json:"language"`
		Timezone     string `json:"timezone"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	l, ok := s.link(w, r)
	if !ok {
		return
	}
	code := r.PathValue("code")
	if l.Kind == store.LinkVerify { // confirms an address; signs nobody in
		a, err := s.Bridge.VerifyEmail(r.Context(), code)
		if err != nil {
			s.linkError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "confirmed", "username": a.Username, "email": a.Email})
		return
	}
	r = s.withClient(r)
	var (
		a   store.Account
		err error
	)
	if l.Kind == store.LinkReset {
		a, err = s.Bridge.Reset(r.Context(), code, in.Password, in.RevokeTokens)
	} else {
		a, err = s.Bridge.Join(r.Context(), code, strings.ToLower(strings.TrimSpace(in.Username)), in.DisplayName, in.Password)
	}
	if err != nil {
		s.linkError(w, r, err)
		return
	}
	if l.Kind == store.LinkSetup && s.Settings != nil {
		if v, err := s.Settings.FirstOwner(r.Context(), a.Username, in.Language, in.Timezone); err != nil {
			s.Log.Warn("the first owner's language and time zone were not kept", "err", err)
		} else if v > 0 && s.Bridge != nil {
			s.Bridge.AnnounceSettingsChange(r.Context(), bridge.Actor{Name: a.Username, Via: "console"}, v)
		}
	}
	if a.HasSecondFactor() || s.Auth.policy().RequireTwoFactor {
		writeJSON(w, http.StatusOK, map[string]string{"status": "sign_in", "username": a.Username})
		return
	}
	s.finish(w, r, Step{Status: StepSignedIn, Account: a, Method: store.MethodPassword, Kind: store.SignInConsole}, "")
}
