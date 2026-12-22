package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/kv"
)

// People's email addresses: each person may give one, on My account, or an owner gives it on People.
// A new address is unconfirmed until the person opens the link sent there (a verify link, of the
// one-time links in accounts.go); joining with an invitation sent by email confirms the address it went
// to. Beacon's security notices go only to a confirmed address, so that an address someone mistyped, or
// one that is not theirs, receives nothing that could be taken for a real notice.

var (
	// ErrBadEmail means an address is not one plain email address.
	ErrBadEmail = errors.New("an email address is one address such as alice@example.com, at most 254 characters, without a name")
	// ErrNoEmail means the account has no address to confirm, or it is confirmed already.
	ErrNoEmail = errors.New("the account has no unconfirmed email address")
	// ErrVerifyTooSoon means a link to confirm the address was made less than a minute ago.
	ErrVerifyTooSoon = errors.New("a link to confirm this address was sent less than a minute ago; wait for it")
)

// verifyEvery is how often a link to confirm an address may be made for one account.
const verifyEvery = time.Minute

// CleanEmail trims an address and checks it: one address with an @, without a display name, at most
// 254 characters. "" is no address.
func CleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	a, err := mail.ParseAddress(s)
	if err != nil || len(s) > 254 || a.Name != "" || a.Address != s || strings.ContainsFunc(s, unicode.IsControl) ||
		strings.ContainsAny(s, "<>\" ,;") || !strings.Contains(s, "@") {
		return "", ErrBadEmail
	}
	return s, nil
}

// SetEmail gives the account called username an email address ("" removes it), unconfirmed, and
// withdraws the links that would confirm the one before. The same address again changes nothing. While
// email codes are on, the address may change but not go (ErrEmailCodesNeedAddress): the codes go to the
// new one once it is confirmed. It returns the account before and after; record gives the audit entries
// written with a change.
func (s *Store) SetEmail(username, email string, record Record[Account]) (before, after Account, err error) {
	return s.SetEmailAtVersion(username, email, nil, record)
}

// SetEmailAtVersion is SetEmail for whoever read the account at ifVersion (CheckVersion).
func (s *Store) SetEmailAtVersion(username, email string, ifVersion *int64, record Record[Account]) (before, after Account, err error) {
	email, err = CleanEmail(email)
	if err != nil {
		return Account{}, Account{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if err := CheckVersion(ifVersion, a.Version); err != nil {
			return err
		}
		before, after = a, a
		if a.Email == email {
			return nil
		}
		if email == "" && a.EmailCodesOn() {
			return ErrEmailCodesNeedAddress
		}
		a.Email, a.EmailVerified = email, time.Time{}
		a.Version++
		if err := deleteLinks(tx, func(l AccountLink) bool { return l.Kind == LinkVerify && l.User == username }); err != nil {
			return err
		}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		after = a
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return before, after, err
}

// CreateVerifyLink makes the link that confirms the account's address, valid VerifyTTL, in place of any
// made before: ErrNoEmail when it has none to confirm, ErrVerifyTooSoon within a minute of the last.
func (s *Store) CreateVerifyLink(username string) (string, AccountLink, error) {
	a, ok := s.Account(username)
	if !ok {
		return "", AccountLink{}, ErrNotFound
	}
	if a.Email == "" || !a.EmailVerified.IsZero() {
		return "", AccountLink{}, ErrNoEmail
	}
	now := s.now()
	return s.createLink(AccountLink{Kind: LinkVerify, User: username, CreatedBy: username, Email: a.Email}, VerifyTTL, func(tx kv.Tx) error {
		cur, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if cur.Email != a.Email || !cur.EmailVerified.IsZero() {
			return ErrNoEmail
		}
		recent := false
		tx.Range(bucketLinks, kv.Range{}, func(_, v []byte) bool {
			var l AccountLink
			if json.Unmarshal(v, &l) == nil && l.Kind == LinkVerify && l.User == username && now.Sub(l.Created) < verifyEvery {
				recent = true
			}
			return true
		})
		if recent {
			return ErrVerifyTooSoon
		}
		return deleteLinks(tx, func(l AccountLink) bool { return l.Kind == LinkVerify && l.User == username })
	}, nil)
}

// VerifyEmail confirms an address with the link sent there, which it uses up, and returns the account:
// the link works only for the address it was sent to, while the account still has it. record gives the
// audit entries written with it.
func (s *Store) VerifyEmail(code string, record func(Account) []AuditEntry) (Account, error) {
	now := s.now().UTC()
	var out Account
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		l, ok := getLink(tx, code)
		if !ok || l.Kind != LinkVerify {
			return ErrBadLink
		}
		if !now.Before(l.Expires) {
			return ErrLinkExpired
		}
		a, ok := getAccount(tx, l.User)
		if !ok || a.Disabled || a.Email == "" || a.Email != l.Email {
			return ErrBadLink
		}
		a.EmailVerified = now
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if err := tx.Delete(bucketLinks, []byte(l.Hash)); err != nil {
			return err
		}
		out = a
		if record != nil {
			return s.appendRecords(raw, record(a))
		}
		return nil
	})
	return out, err
}

// WithdrawVerifyLinks deletes the links that would confirm the account's address.
func (s *Store) WithdrawVerifyLinks(username string) error {
	return s.db.Update(func(tx kv.Tx) error {
		return deleteLinks(tx, func(l AccountLink) bool { return l.Kind == LinkVerify && l.User == username })
	})
}
