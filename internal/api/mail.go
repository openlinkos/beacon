package api

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// Beacon's own email (package mail), over REST: the test email whoever may change the settings sends from
// System settings › Email to their own address, or to their person's, and the links that confirm people's
// addresses, sent again on request. The address itself is changed with PATCH /api/v1/me (the person, with a
// recent sign-in) or PATCH /api/v1/users/{name} (an owner); invitations and reset links are sent with POST
// /api/v1/invitations and POST /api/v1/users/{name}/reset. The security notices are sent where what they tell
// of happens.

func init() {
	Routes = append(Routes, "POST /api/v1/settings/email/test", "POST /api/v1/me/email/verify", "POST /api/v1/users/{name}/email/verify")
}

func (s *Server) registerMail(mux *http.ServeMux) {
	mux.Handle("POST /api/v1/settings/email/test", s.withPrincipal("config:write", s.testEmail))
	mux.Handle("POST /api/v1/me/email/verify", s.withPrincipal("", s.sendOwnVerification))
	mux.Handle("POST /api/v1/users/{name}/email/verify", s.with("accounts:write", s.sendVerification))
}

// withClient keeps where the request came from in its context, for the security notices it causes.
func (s *Server) withClient(r *http.Request) *http.Request {
	return r.WithContext(mail.WithClient(r.Context(), mail.Client{Address: s.clientAddress(r), UserAgent: r.UserAgent()}))
}

// mailStatus adds how the mailer stands to the email section.
func (s *Server) mailStatus(out *SectionView) {
	if out.Section == "email" {
		st := s.Mail.Status()
		out.Mail = &st
	}
}

// mailError answers the mailer's refusals; false when err is none of them.
func mailError(w http.ResponseWriter, err error) bool {
	var me *mail.Error
	switch {
	case errors.Is(err, mail.ErrOff):
		writeError(w, http.StatusConflict, "mail.off", "no mail server is set: an owner sets one in System settings › Email")
	case errors.Is(err, mail.ErrNoAddress):
		writeError(w, http.StatusConflict, "mail.no_address", err.Error())
	case errors.Is(err, mail.ErrQueueFull):
		writeError(w, http.StatusServiceUnavailable, "mail.queue_full", err.Error())
	case errors.Is(err, store.ErrVerifyTooSoon):
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "mail.too_soon", err.Error())
	case errors.Is(err, store.ErrNoEmail):
		writeError(w, http.StatusConflict, "email.nothing_to_confirm", err.Error())
	case errors.As(err, &me):
		writeError(w, http.StatusBadGateway, "mail.failed", "the mail server did not take the message: "+me.Reason)
	default:
		return false
	}
	return true
}

// testEmail sends a test message at once, from the saved settings, to the caller's own address, or to the
// address of the person an agent acts for, and answers what came of it: {ok, to}, or mail.failed with the
// step that failed. A token of its own has no address. It is audited (mail_test).
func (s *Server) testEmail(w http.ResponseWriter, r *http.Request, p store.Principal) {
	acc, ok := s.Auth.Store.Account(p.User)
	if !p.ActsForPerson() || !ok {
		writeError(w, http.StatusForbidden, "auth.scope", "a test email goes to the address of the person who sends it, or whose agent does: a token of its own has none")
		return
	}
	if !s.Mail.Enabled() {
		mailError(w, mail.ErrOff)
		return
	}
	if acc.Email == "" {
		whose := "you have no email address: add yours on My account first"
		if !p.Person() {
			whose = acc.Username + " has no email address: they add it on My account first"
		}
		writeError(w, http.StatusConflict, "mail.no_address", whose)
		return
	}
	err := s.Mail.SendTest(r.Context(), acc.Email, p.Name(), s.callerLanguage(r, acc))
	detail := "sent to " + acc.Email
	if err != nil {
		var me *mail.Error
		if errors.As(err, &me) {
			detail = "not sent: " + me.Reason
		} else {
			detail = "not sent"
		}
	}
	_ = s.Auth.Store.Audit(store.AuditEntry{Time: s.Auth.now(), Actor: p.Name(), Via: viaOf(r), Action: "mail_test", Target: acc.Username, Detail: detail})
	if err != nil {
		if !mailError(w, err) {
			s.Log.Error("the test email failed", "err", err)
			writeError(w, http.StatusBadGateway, "mail.failed", "the test email was not sent")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "to": acc.Email})
}

// sendOwnVerification sends the link that confirms the caller's own address again: {email, expires}.
func (s *Server) sendOwnVerification(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if personOnlyError(w, p.PersonOnly()) {
		return
	}
	s.verification(w, r, bridge.ActorOf(p, viaOf(r)), p.User)
}

// sendVerification sends the link that confirms someone's address again, for an owner.
func (s *Server) sendVerification(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	s.verification(w, r, who, r.PathValue("name"))
}

func (s *Server) verification(w http.ResponseWriter, r *http.Request, who bridge.Actor, username string) {
	expires, err := s.Bridge.SendVerification(r.Context(), who, username)
	if err != nil {
		if !mailError(w, err) {
			s.peopleError(w, err, "user.not_found")
		}
		return
	}
	a, _ := s.Auth.Store.Account(username)
	writeJSON(w, http.StatusOK, map[string]any{"email": a.Email, "expires": expires})
}

// versions are the numbers in a user agent, which change with every update of the browser.
var versions = regexp.MustCompile(`[0-9][0-9._]*`)

// newBrowser reports whether a sign-in to username from the request's browser is the first from a
// browser of its kind: no earlier successful sign-in to the console, or for an MCP client's consent,
// came from a user agent that is the same without its version numbers. The sign-in log is read back as
// far as it is kept, at most 1000 sign-ins. The very first sign-in of an account is not new: there is
// nothing to compare it with. It is asked only of a person a notice may go to.
func (s *Server) newBrowser(r *http.Request, username string) bool {
	if !s.Mail.Enabled() {
		return false
	}
	a, ok := s.Auth.Store.Account(username)
	if !ok || !mail.Confirmed(a) {
		return false
	}
	list, _, err := s.Auth.Store.SignIns(store.SignInFilter{Username: username, From: a.Created, Result: store.SignInSuccess, Limit: 1000})
	if err != nil {
		return false
	}
	kind := versions.ReplaceAllString(r.UserAgent(), "")
	earlier := false
	for _, x := range list {
		if x.Kind == store.SignInSSH {
			continue
		}
		earlier = true
		if versions.ReplaceAllString(x.UserAgent, "") == kind {
			return false
		}
	}
	return earlier
}

// signInNotice tells a person of a sign-in from a browser of a new kind, or one that remembered the
// browser for the second step.
func (s *Server) signInNotice(r *http.Request, step Step, newBrowser bool) {
	if !newBrowser && !step.Remembered {
		return
	}
	s.Mail.Notify(r.Context(), step.Account.Username, mail.Notice{Kind: mail.NoticeSignIn, At: s.Auth.now(), Address: s.clientAddress(r),
		UserAgent: r.UserAgent(), NewBrowser: newBrowser, Remembered: step.Remembered})
}
