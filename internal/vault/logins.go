package vault

import (
	"cmp"
	"context"
	"crypto/subtle"
	"net/url"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What a browser extension offers after a sign-in form is submitted, as Bitwarden's notification bar
// does: to save a new login, or to update the password of one that changed. Each is the person's click;
// these narrow operations are all a browser extension's credential may write. An agent may call them too,
// each as the change of an item it is.

// LoginInput is a login saved from a web page's sign-in form: the page's address (its origin is kept),
// the username and the password, and a name (none: the page's host).
type LoginInput struct {
	Name     string `json:"name,omitempty"`
	URI      string `json:"uri"`
	Username string `json:"username,omitempty"`
	Password string `json:"password"`
}

// pageOrigin is an http or https page's origin, the address a saved login matches it by.
func pageOrigin(raw string) (origin, host string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil || len(raw) > MaxPageURI {
		return "", "", false
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), strings.ToLower(u.Hostname()), true
}

// SaveLogin adds a login from a sign-in form to the person's own vault: only a login, never in a
// collection, with the page's origin as its address. Recorded as any new item is.
func (s *Service) SaveLogin(ctx context.Context, p store.Principal, via string, in LoginInput) (Item, error) {
	origin, host, ok := pageOrigin(in.URI)
	if !ok {
		return Item{}, inputErr("uri is the http or https address of the page the login is for")
	}
	if in.Password == "" {
		return Item{}, inputErr("a login saved from a page has its password")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = strings.TrimPrefix(host, "www.")
	}
	login := &Login{Username: ptr(strings.TrimSpace(in.Username)), Password: &in.Password, URIs: []URI{{URI: origin}}}
	return s.CreateItem(ctx, p, via, ItemInput{Type: TypeLogin, Name: &name, Content: Content{Login: login}})
}

// SetPassword changes a login's password, the old one going to its history: a browser extension's
// update after a changed password. It needs edit on the login, out of the trash; a browser extension
// never changes a login that asks for the password every time (reprompt), which is the console's to do.
// at is the revision of the login it is for, 0 for whichever it has.
func (s *Service) SetPassword(ctx context.Context, p store.Principal, via, id, password string, at int64) (Item, error) {
	if password == "" {
		return Item{}, inputErr("give the new password")
	}
	var revision int64
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		if it.Type != TypeLogin {
			return inputErr("only a login's password changes here")
		}
		revision = it.Version
		return nil
	})
	if err != nil {
		return Item{}, err
	}
	return s.UpdateItem(ctx, p, via, id, ItemInput{Revision: cmp.Or(at, revision), Content: Content{Login: &Login{Password: &password}}})
}

// SetTOTP keeps a TOTP secret (base32, or an otpauth:// URI) in a login: a browser extension's offer
// after it read the secret from a QR code on the page. As SetPassword, it needs edit on the login, out of
// the trash, and a browser extension never changes a reprompt login. at is as SetPassword takes it.
func (s *Service) SetTOTP(ctx context.Context, p store.Principal, via, id, totp string, at int64) (Item, error) {
	if strings.TrimSpace(totp) == "" {
		return Item{}, inputErr("give the TOTP secret or its otpauth:// URI")
	}
	var revision int64
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		if it.Type != TypeLogin {
			return inputErr("only a login keeps a TOTP secret")
		}
		revision = it.Version
		return nil
	})
	if err != nil {
		return Item{}, err
	}
	return s.UpdateItem(ctx, p, via, id, ItemInput{Revision: cmp.Or(at, revision), Content: Content{Login: &Login{TOTP: &totp}}})
}

// ComparePassword says whether password differs from a login's own, without either leaving Beacon: a
// browser extension asks before it offers to update a login. It asks what a reveal asks (view, from an
// extension a recent sign-in, and never a reprompt item without the person's password, which the extension does not give)
// and counts towards the reveals' limit. Nothing leaves, so nothing is recorded.
func (s *Service) ComparePassword(p store.Principal, id, password string) (changed bool, err error) {
	if err := s.limits.take("reveal:"+p.Key(), 60, 10*time.Minute); err != nil {
		return false, err
	}
	if err := s.gate(p, id, ""); err != nil {
		return false, err
	}
	var row itemRow
	err = s.read(p, func(st *state, w who) error {
		it := st.item(id)
		switch {
		case it == nil || !st.visible(w, it):
			return w.notFound()
		case it.Type != TypeLogin:
			return inputErr("only a login's password is compared")
		case !st.itemAccess(w, it).canSecrets():
			return st.unreadable(w, it)
		case st.borrowed(w, it) || !it.Deleted.IsZero():
			return ErrDenied
		}
		row = *it
		return nil
	})
	if err != nil {
		return false, err
	}
	c, err := s.unseal(&row)
	if err != nil {
		return false, err
	}
	current := ""
	if c.Login != nil {
		current = str(c.Login.Password)
	}
	return subtle.ConstantTimeCompare([]byte(current), []byte(password)) != 1, nil
}
