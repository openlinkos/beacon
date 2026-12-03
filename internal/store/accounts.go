package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/openlinkos/beacon/internal/kv"
)

// People's accounts: a username and a password, a role that says what they may do, and the agents they
// own (principals.go). Beacon signs people in itself and nothing else does: no external sign-in of any
// kind. The first account, an owner, is made with a one-time setup link while there is none; the rest
// are invited by an owner with one-time links; a forgotten password is reset with a one-time link an
// owner makes. Only an argon2id hash of a password is kept, and only the SHA-256 of a link's code.

var (
	bucketAccounts = []byte("accounts")
	bucketLinks    = []byte("account_links")
)

// Roles are what a person may be, weakest first. Each gives the scopes of the one before and more.
var Roles = []string{"viewer", "oncall", "operator", "owner"}

// roleAdds is what each role adds to the one before it.
var roleAdds = map[string][]string{
	"viewer":   {"status:read", "sessions:read"},
	"oncall":   {"alerts:write", "machines:ssh", "kubernetes:access"},
	"operator": {"maintenance:write", "incidents:write", "machines:write"},
	"owner":    {"config:write", "accounts:write", "secrets:use", "alerts:report"},
}

// RoleScopes are the scopes a role gives; none for an unknown role.
func RoleScopes(role string) []string {
	var out []string
	for _, r := range Roles {
		out = append(out, roleAdds[r]...)
		if r == role {
			return out
		}
	}
	return nil
}

// ValidRole reports whether role is one of Roles.
func ValidRole(role string) bool { return slices.Contains(Roles, role) }

// Account is a person. Username is how they sign in and how the audit log names them; it never changes.
// PasswordHash is the argon2id hash of their password in the PHC string form. FeishuOpenID is a contact
// field for the cards, never used to sign in. CriticalMachines are the critical machines a person who is
// not an owner reaches (an owner reaches all of them), each until CriticalUntil says, if it does: only
// an owner or the command line names them (SetCriticalMachines).
type Account struct {
	Username        string    `json:"username"`
	DisplayName     string    `json:"display_name"`
	Role            string    `json:"role"`
	PasswordHash    string    `json:"password_hash"`
	FeishuOpenID    string    `json:"feishu_open_id,omitempty"`
	Created         time.Time `json:"created"`
	CreatedBy       string    `json:"created_by,omitempty"`
	LastSignIn      time.Time `json:"last_sign_in,omitzero"`
	PasswordChanged time.Time `json:"password_changed,omitzero"`
	Disabled        bool      `json:"disabled,omitempty"`
	SSHKeys         []SSHKey  `json:"ssh_keys,omitempty"`
	// TwoFactor is the account's authenticator app for signing in, if any (twofactor.go).
	TwoFactor *TwoFactor `json:"two_factor,omitempty"`
	// WebAuthn are the person's passkeys and security keys, and WebAuthnUser the random user handle
	// (base64url) their authenticators hold for this account (webauthn.go).
	WebAuthn     []WebAuthnCredential `json:"webauthn,omitempty"`
	WebAuthnUser string               `json:"webauthn_user,omitempty"`
	Language     string               `json:"language,omitempty"` // the console's language for them (en, zh); none: Beacon's
	// Email is the person's address for Beacon's own email (package mail), if they gave one, and
	// EmailVerified when they confirmed it, with the link sent there or by joining with an invitation
	// sent there: security notices go only to a confirmed address. SetEmail changes them (email.go).
	Email         string    `json:"email,omitempty"`
	EmailVerified time.Time `json:"email_verified,omitzero"`
	// EmailCodes is when the person turned email codes on as a second step of signing in, sent to their
	// confirmed address (emailcodes.go); zero while they are off.
	EmailCodes time.Time `json:"email_codes,omitzero"`
	// PasswordUnmet names the owner's password rules (passwords.Rules.Fingerprint) that the person's
	// password did not meet when they last signed in with it, for the note on My account while those
	// rules stand; empty when it met them, or has not been judged. Nothing else is kept of it.
	PasswordUnmet string `json:"password_unmet,omitempty"`
	// Terminal is how the console's terminal looks for them; nil: as Beacon has it.
	Terminal *TerminalPrefs `json:"terminal,omitempty"`

	CriticalMachines []string             `json:"critical_machines,omitempty"`
	CriticalUntil    map[string]time.Time `json:"critical_until,omitempty"`
}

// TerminalPrefs is how a person's terminal in the console looks, in every tab and every browser:
// FontSize in pixels (0: the console's 13), FontFamily one of TerminalFonts ("": the console's own
// monospace) and Theme one of TerminalThemes ("": the console's light or dark theme).
type TerminalPrefs struct {
	FontSize   int    `json:"font_size,omitempty"`
	FontFamily string `json:"font_family,omitempty"`
	Theme      string `json:"theme,omitempty"`
}

// The choices of TerminalPrefs. The console maps each font to a CSS font stack that ends in the system's
// monospace, for a computer without it.
var (
	TerminalFonts  = []string{"jetbrains-mono", "fira-code", "source-code-pro", "cascadia-mono", "menlo", "consolas", "dejavu-sans-mono"}
	TerminalThemes = []string{"dark", "light", "solarized-dark", "solarized-light", "high-contrast"}
)

// Terminal font sizes, in pixels.
const (
	TerminalFontMin = 10
	TerminalFontMax = 24
)

// ErrBadTerminalPrefs is a font size, font or theme the console does not offer.
var ErrBadTerminalPrefs = errors.New("terminal preferences: font_size is 0 or 10 to 24, font_family empty or one of " +
	strings.Join(TerminalFonts, ", ") + ", theme empty or one of " + strings.Join(TerminalThemes, ", "))

// Check reports whether p holds only what the console offers (ErrBadTerminalPrefs).
func (p TerminalPrefs) Check() error {
	if p.FontSize != 0 && (p.FontSize < TerminalFontMin || p.FontSize > TerminalFontMax) ||
		p.FontFamily != "" && !slices.Contains(TerminalFonts, p.FontFamily) ||
		p.Theme != "" && !slices.Contains(TerminalThemes, p.Theme) {
		return ErrBadTerminalPrefs
	}
	return nil
}

// CriticalAccess is the critical machines named on the account, as a MachineAccess of their own.
func (a Account) CriticalAccess() MachineAccess {
	return MachineAccess{Access: AccessNamed, Machines: a.CriticalMachines, MachineUntil: a.CriticalUntil}.normal()
}

// MachineAccess is the person's own machine access: every machine for an owner, every machine that is not
// critical and the critical machines named on the account for anyone else.
func (a Account) MachineAccess() MachineAccess { return accountAccess(a) }

// SetCriticalMachines names the critical machines a person who is not an owner reaches (named: none of
// them), each until the access says. It returns the account before and after.
func (s *Store) SetCriticalMachines(username string, named MachineAccess) (before, after Account, err error) {
	return s.SetCriticalMachinesRecorded(username, named, nil)
}

// Account errors.
var (
	// ErrBadCredentials is the one answer to a wrong username or password, so that a sign-in does not
	// tell which accounts exist.
	ErrBadCredentials = errors.New("wrong username or password")
	// ErrDisabled means the account is disabled.
	ErrDisabled = errors.New("the account is disabled")
	// ErrBadLink means a setup, invitation or reset link is unknown, used or expired.
	ErrBadLink = errors.New("the link is unknown, used already or expired")
	// ErrLinkExpired names the one case ErrBadLink can prove: the link's time is up. It wraps ErrBadLink,
	// so an expired link still counts as a bad one wherever that matters.
	ErrLinkExpired = fmt.Errorf("the link has expired: %w", ErrBadLink)
	// ErrLinkWithdrawn means whoever made the link may no longer make it: disabled, demoted, their token
	// revoked, or the account it resets now has a role beyond theirs. It wraps ErrBadLink.
	ErrLinkWithdrawn = fmt.Errorf("the link no longer works, as whoever made it may no longer make it: %w", ErrBadLink)
	// ErrExists means the name is taken.
	ErrExists = errors.New("the name is taken")
	// ErrHasAccounts means Beacon has accounts already, so there is nothing to set up.
	ErrHasAccounts = errors.New("there are accounts already; an owner invites people from the console or with beacon user invite")
	// ErrLastOwner means the change would leave Beacon without an enabled owner.
	ErrLastOwner = errors.New("that would leave Beacon without an owner; make someone else owner first")

	// What is wrong with a username, a display name or a password.
	ErrBadUsername      = errors.New("use 2 to 32 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit")
	ErrReservedUsername = errors.New("the username is reserved; choose another")
	ErrBadDisplayName   = errors.New("the display name is at most 64 characters, without control characters")
	ErrPasswordShort    = errors.New("the password is shorter than 10 characters")
	ErrPasswordLong     = errors.New("the password is longer than 1024 bytes")
	ErrPasswordUsername = errors.New("the password is the username")
	ErrPasswordCommon   = errors.New("the password is one of the commonest; choose another")
)

var usernameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

// reserved are names that would be mistaken for Beacon's own actors in the audit log.
var reserved = []string{"beacon", "unknown", "rules", "root"}

// ValidUsername checks a username: 2 to 32 lower-case letters, digits, dots, dashes and underscores,
// starting with a letter or a digit.
func ValidUsername(name string) error {
	if !usernameRe.MatchString(name) {
		return fmt.Errorf("username %q: %w", name, ErrBadUsername)
	}
	if slices.Contains(reserved, name) {
		return fmt.Errorf("username %q: %w", name, ErrReservedUsername)
	}
	return nil
}

// cleanDisplayName trims a display name and checks it: 1 to 64 characters without control characters.
func cleanDisplayName(name, username string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return username, nil
	}
	if utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) || !utf8.ValidString(name) {
		return "", ErrBadDisplayName
	}
	return name, nil
}

// ---- passwords

// MinPassword is the shortest password Beacon takes.
const MinPassword = 10

// maxPassword bounds what is hashed.
const maxPassword = 1024

// common are the commonest passwords of 10 characters or more, refused whatever the case.
var common = []string{
	"1234567890", "12345678910", "123456789a", "0123456789", "0987654321", "1111111111", "1q2w3e4r5t", "1qaz2wsx3edc",
	"password1", "password12", "password123", "password1234", "passw0rd123", "p@ssw0rd123", "qwertyuiop", "qwerty1234",
	"qwerty12345", "qwerty123456", "asdfghjkl1", "zxcvbnm123", "iloveyou12", "letmein123", "welcome123", "welcome1234",
	"administrator", "admin12345", "admin123456", "changeme123", "abcdefghij", "abc1234567", "a123456789", "aa12345678",
	"superman123", "football123", "baseball123", "princess123", "sunshine123", "monkey12345", "dragon12345", "master12345",
	"beacon12345", "beacon123456", "beaconbeacon",
}

// CheckPassword says what is wrong with a password for username, or nil: at least MinPassword
// characters, not the username, not one of the commonest passwords. No other rules.
func CheckPassword(username, password string) error {
	switch {
	case utf8.RuneCountInString(password) < MinPassword:
		return ErrPasswordShort
	case len(password) > maxPassword:
		return ErrPasswordLong
	case strings.EqualFold(password, username) || strings.EqualFold(strings.TrimSpace(password), username):
		return ErrPasswordUsername
	case slices.Contains(common, strings.ToLower(password)):
		return ErrPasswordCommon
	}
	return nil
}

// PasswordCheck checks a new sign-in password for username beyond CheckPassword: an owner's rules
// (the settings' security.password), which SetPasswordCheck installs. It also says what is wrong with a
// password shorter than MinPassword, by the rules' own least length.
type PasswordCheck func(username, password string) error

// SetPasswordCheck installs the check every new password goes through besides CheckPassword: when one
// joins, changes their password, or chooses one with a reset link (CheckNewPassword). nil removes it.
func (s *Store) SetPasswordCheck(f PasswordCheck) {
	if f == nil {
		s.passwordCheck.Store(nil)
		return
	}
	s.passwordCheck.Store(&f)
}

// CheckNewPassword says what is wrong with a new password for username, or nil: CheckPassword, then
// the check SetPasswordCheck installed, which also says a short password's least length.
func (s *Store) CheckNewPassword(username, password string) error {
	err := CheckPassword(username, password)
	f := s.passwordCheck.Load()
	if f == nil || err != nil && !errors.Is(err, ErrPasswordShort) {
		return err
	}
	if rerr := (*f)(username, password); rerr != nil {
		return rerr
	}
	return err
}

// NotePasswordRules keeps what was found of the person's password at sign-in: the fingerprint of the
// rules it did not meet, or "" when it met them (Account.PasswordUnmet).
func (s *Store) NotePasswordRules(username, unmet string) error {
	return s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok || a.PasswordUnmet == unmet {
			return nil
		}
		a.PasswordUnmet = unmet
		return putAccount(tx, a)
	})
}

// Argon2Params are the argon2id parameters of a password hash.
type Argon2Params struct {
	Time    uint32 // passes
	Memory  uint32 // KiB
	Threads uint8
}

// PasswordParams are the parameters new password hashes are made with: RFC 9106's second recommended
// option (64 MiB, 3 passes, 4 lanes). A hash made with others is made again at the next sign-in. Tests
// lower them.
var PasswordParams = Argon2Params{Time: 3, Memory: 64 * 1024, Threads: 4}

const (
	saltLen = 16
	keyLen  = 32
)

// hashing bounds how many passwords are hashed at once, and so the memory it takes.
var hashing = make(chan struct{}, 2)

func argon(password string, salt []byte, p Argon2Params) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, keyLen)
}

// HashPassword hashes a password with PasswordParams, in the PHC string form.
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	p := PasswordParams
	key := argon(password, salt, p)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, p.Memory, p.Time, p.Threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// parseHash reads a PHC string made by HashPassword.
func parseHash(h string) (Argon2Params, []byte, []byte, error) {
	var p Argon2Params
	parts := strings.Split(h, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return p, nil, nil, errors.New("not an argon2id hash")
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads); err != nil || p.Memory == 0 || p.Time == 0 || p.Threads == 0 ||
		p.Memory > 1<<20 || p.Time > 64 || p.Threads > 64 {
		return p, nil, nil, errors.New("bad argon2id parameters")
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(key) == 0 {
		return p, nil, nil, errors.New("bad argon2id hash")
	}
	return p, salt, key, nil
}

// VerifyPassword reports whether password matches the hash, in constant time, and whether the hash was
// made with other parameters than PasswordParams (then it should be made again).
func VerifyPassword(hash, password string) (ok, stale bool) {
	p, salt, key, err := parseHash(hash)
	if err != nil || len(password) > maxPassword {
		return false, false
	}
	if len(key) != keyLen {
		return false, false
	}
	got := argon(password, salt, p)
	if subtle.ConstantTimeCompare(got, key) != 1 {
		return false, false
	}
	return true, p != PasswordParams
}

// dummyHash is checked against when a username is unknown, so that a sign-in takes as long either way.
var dummyHash = sync.OnceValue(func() string {
	h, _ := HashPassword("not anyone's password, ever")
	return h
})

// ---- accounts

// HasAccounts reports whether Beacon has any account yet.
func (s *Store) HasAccounts() bool {
	n := 0
	_ = s.db.View(func(tx kv.Tx) error {
		n = tx.Count(bucketAccounts)
		return nil
	})
	return n > 0
}

// Account returns the account called username.
func (s *Store) Account(username string) (Account, bool) {
	var a Account
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		a, ok = getAccount(tx, username)
		return nil
	})
	return a, ok
}

// Accounts lists the accounts by username.
func (s *Store) Accounts() []Account {
	var out []Account
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketAccounts, kv.Range{}, func(_, v []byte) bool {
			var a Account
			if json.Unmarshal(v, &a) == nil {
				out = append(out, a)
			}
			return true
		})
		for i := range out {
			fillCritical(tx, &out[i])
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return out
}

// putAccount stores the account without the critical machines named on it, which its own rule holds
// (access_rules.go): updateAccount changes that.
func putAccount(tx kv.Tx, a Account) error {
	a.CriticalMachines, a.CriticalUntil = nil, nil
	v, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return tx.Put(bucketAccounts, []byte(a.Username), v)
}

func getAccount(tx kv.Tx, username string) (Account, bool) {
	var a Account
	v := tx.Get(bucketAccounts, []byte(username))
	if v == nil || json.Unmarshal(v, &a) != nil {
		return a, false
	}
	fillCritical(tx, &a)
	return a, true
}

// fillCritical reads the critical machines named on a person from their own rule.
func fillCritical(tx kv.Tx, a *Account) {
	if a.Username == "" {
		return
	}
	named := directAccess(tx, "user:"+a.Username)
	a.CriticalMachines, a.CriticalUntil = named.Machines, named.MachineUntil
}

// owners counts the enabled owners in tx, leaving out one username.
func owners(tx kv.Tx, except string) int {
	n := 0
	tx.Range(bucketAccounts, kv.Range{}, func(k, v []byte) bool {
		var a Account
		if string(k) != except && json.Unmarshal(v, &a) == nil && a.Role == "owner" && !a.Disabled {
			n++
		}
		return true
	})
	return n
}

// UpdateAccount changes the account called username with change, which cannot alter its username,
// password (SetPassword does), second factors (twofactor.go, webauthn.go) or email address (SetEmail).
// A change that would leave no enabled owner is refused. A role lowered or an account disabled limits
// its sessions and its agents at once: they are read afresh on every request.
func (s *Store) UpdateAccount(username string, change func(*Account) error) (Account, error) {
	return s.updateAccount(username, change, nil)
}

func (s *Store) updateAccount(username string, change func(*Account) error, record Record[Account]) (Account, error) {
	var out Account
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		hash, created, tf, keys, handle := a.PasswordHash, a.Created, a.TwoFactor, a.WebAuthn, a.WebAuthnUser
		email, verified, codes, unmet := a.Email, a.EmailVerified, a.EmailCodes, a.PasswordUnmet
		if err := change(&a); err != nil {
			return err
		}
		a.Email, a.EmailVerified, a.EmailCodes, a.PasswordUnmet = email, verified, codes, unmet
		if !ValidRole(a.Role) {
			return fmt.Errorf("unknown role %q; roles are %s", a.Role, strings.Join(Roles, ", "))
		}
		dn, err := cleanDisplayName(a.DisplayName, username)
		if err != nil {
			return err
		}
		a.Username, a.PasswordHash, a.Created, a.DisplayName, a.TwoFactor = username, hash, created, dn, tf
		a.WebAuthn, a.WebAuthnUser = keys, handle
		prev, _ := getAccount(tx, username)
		if (a.Role != "owner" || a.Disabled) && owners(tx, username) == 0 && prev.Role == "owner" && !prev.Disabled {
			return ErrLastOwner
		}
		// Disabled or demoted: the invitations and reset links they made go, whatever is left of their
		// authority. A link made with the authority someone had no longer works once they lose it.
		if a.Disabled && !prev.Disabled || slices.Index(Roles, a.Role) < slices.Index(Roles, prev.Role) {
			if err := deleteLinks(tx, func(l AccountLink) bool { return l.Maker == "user:"+username }); err != nil {
				return err
			}
		}
		out = a
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if !sameAccess(prev.CriticalAccess(), a.CriticalAccess()) {
			if err := putDirectAccess(tx, "user:"+username, a.CriticalAccess(), s.now().UTC()); err != nil {
				return err
			}
		}
		if record != nil {
			return s.appendRecords(raw, record(prev, a))
		}
		return nil
	})
	if err != nil {
		return Account{}, err
	}
	if out.Disabled {
		s.DeleteAccountSessions(username, "")
	}
	return out, nil
}

// SignIn checks a username and a password and records the sign-in. A wrong username or password is
// ErrBadCredentials either way, and takes as long; a disabled account is ErrDisabled, once the password
// is right. A hash made with older parameters is made again.
func (s *Store) SignIn(username, password string) (Account, error) {
	a, ok := s.Account(username)
	if !ok {
		VerifyPassword(dummyHash(), password)
		return Account{}, ErrBadCredentials
	}
	good, stale := VerifyPassword(a.PasswordHash, password)
	if !good {
		return Account{}, ErrBadCredentials
	}
	if a.Disabled {
		return Account{}, ErrDisabled
	}
	var newHash string
	if stale {
		newHash, _ = HashPassword(password)
	}
	now := s.now().UTC()
	err := s.db.Update(func(tx kv.Tx) error {
		cur, ok := getAccount(tx, username)
		if !ok {
			return ErrBadCredentials
		}
		if cur.PasswordHash != a.PasswordHash { // changed meanwhile: judge by the new one next time
			return ErrBadCredentials
		}
		cur.LastSignIn = now
		if newHash != "" {
			cur.PasswordHash = newHash
		}
		a = cur
		return putAccount(tx, cur)
	})
	return a, err
}

// SetPassword gives the account a new password (checked with CheckNewPassword) and ends its console
// sessions but the one called keep (the session that changed it; "" ends them all). It also ends the
// OAuth sign-ins of the person's agents, forgets the remembered devices and deletes the reset links for
// the account (newPasswordEnds). Their agents' tokens keep working.
func (s *Store) SetPassword(username, password, keep string) error {
	if err := s.CheckNewPassword(username, password); err != nil {
		return err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		a.PasswordHash, a.PasswordChanged, a.PasswordUnmet = hash, s.now().UTC(), ""
		if err := newPasswordEnds(tx, username, s.now()); err != nil {
			return err
		}
		return putAccount(tx, a)
	})
	if err != nil {
		return err
	}
	s.DeleteAccountSessions(username, keep)
	return nil
}

// newPasswordEnds ends what a new password for username ends besides the console sessions: the OAuth
// sign-ins of the person's agents (with their access tokens and the SSH keys added through them), the
// remembered devices (remembered.go), and the reset links for the account. The agents' own tokens stay:
// a person revokes those on purpose. The OAuth tokens that end are retired at now (deleteGrants).
func newPasswordEnds(tx kv.Tx, username string, now time.Time) error {
	if _, err := forgetRemembered(tx, username); err != nil {
		return err
	}
	agents := map[string]bool{}
	tx.Range(bucketAgents, kv.Range{}, func(_, v []byte) bool {
		var a Agent
		if json.Unmarshal(v, &a) == nil && a.Owner == username {
			agents[a.Name] = true
		}
		return true
	})
	if err := deleteGrants(tx, now, func(g Grant) bool { return agents[g.Agent] }); err != nil {
		return err
	}
	return deleteLinks(tx, func(l AccountLink) bool { return l.Kind == LinkReset && l.User == username })
}

// ChangePassword is SetPassword for a person who knows the current password.
func (s *Store) ChangePassword(username, current, password, keep string) error {
	a, ok := s.Account(username)
	if !ok {
		return ErrNotFound
	}
	if good, _ := VerifyPassword(a.PasswordHash, current); !good {
		return ErrBadCredentials
	}
	return s.SetPassword(username, password, keep)
}

// ---- setup, invitation and reset links

// Link kinds and how long each lasts.
const (
	LinkSetup  = "setup"
	LinkInvite = "invite"
	LinkReset  = "reset"
	LinkVerify = "verify" // confirms User's email address, the link's Email (email.go)

	SetupTTL  = 30 * time.Minute
	InviteTTL = 24 * time.Hour
	ResetTTL  = 30 * time.Minute
	VerifyTTL = 24 * time.Hour

	// expiredLinkKeep is how long an expired link stays. Opening it then still says it expired.
	// Forgetting it at once made a newer link (beacon setup, another invitation) turn the old page
	// into "used already", which it was not. A week covers a person coming back to the old tab.
	expiredLinkKeep = 7 * 24 * time.Hour
)

// AccountLink is a one-time link: to set up the first account (setup), to join with a role (invite), or
// to choose a new password (reset, for User). Only the SHA-256 of its code is kept; using it deletes it.
// Maker is the principal that made an invitation or a reset link (LinkMaker.Key): the link works only
// while that principal could still make it.
type AccountLink struct {
	Hash      string    `json:"hash"`
	Kind      string    `json:"kind"`
	Role      string    `json:"role,omitempty"`
	Note      string    `json:"note,omitempty"`
	User      string    `json:"user,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	Maker     string    `json:"maker,omitempty"`
	Expires   time.Time `json:"expires"`
	// Email is where an invitation was sent, or the address a verify link confirms. Joining with an
	// invitation sent by email gives the new account that address, confirmed: only its mailbox had the
	// link.
	Email string `json:"email,omitempty"`
}

// ID names a pending link without its code: the start of its hash, for withdrawing it.
func (l AccountLink) ID() string { return l.Hash[:16] }

// LinkCLI is the maker of a link made on the command line on the host, which may make any link.
const LinkCLI = "cli"

// LinkMaker is who makes an invitation or a reset link: Name as the audit log and the console name them,
// and Key the principal (Principal.Key: user:NAME or token:NAME), or LinkCLI.
type LinkMaker struct {
	Name, Key string
}

// linkMakerMay reports whether whoever made l could make it now, read afresh in tx: ErrLinkWithdrawn
// when not. The command line always could. A person must be enabled, and a token of its own must exist
// and not have expired; either must hold accounts:write and every scope of the role the link gives, or
// of the role the account it resets has now, and reach what that role reaches (RoleWithin). A link that
// names no maker was made before Beacon recorded makers, and is refused: who made it cannot be checked.
func linkMakerMay(tx kv.Tx, l AccountLink, now time.Time) error {
	if l.Kind == LinkSetup || l.Kind == LinkVerify || l.Maker == LinkCLI {
		return nil
	}
	var scopes []string
	var access MachineAccess
	owner := false
	kind, name, _ := strings.Cut(l.Maker, ":")
	switch kind {
	case "user":
		a, ok := getAccount(tx, name)
		if !ok || a.Disabled {
			return ErrLinkWithdrawn
		}
		scopes, access, owner = RoleScopes(a.Role), accountAccess(a), a.Role == "owner"
	case "token":
		var t Token
		if name == "" || !decodeKey(tx, bucketTokens, []byte(name), &t) || t.Agent != "" || !now.Before(t.Expires) {
			return ErrLinkWithdrawn
		}
		machines, facts := machineFacts(tx)
		scopes, access = t.Scopes, layerFor(tx, "token:"+name, now).coarse(machines, facts, now, origin{})
	default:
		return ErrLinkWithdrawn
	}
	role := l.Role
	var named MachineAccess
	if l.Kind == LinkReset {
		a, ok := getAccount(tx, l.User)
		if !ok {
			return ErrBadLink
		}
		role, named = a.Role, a.CriticalAccess().Live(now)
	}
	if !slices.Contains(scopes, "accounts:write") {
		return ErrLinkWithdrawn
	}
	for _, sc := range RoleScopes(role) {
		if !slices.Contains(scopes, sc) {
			return ErrLinkWithdrawn
		}
	}
	if RoleWithin(role, named, owner, access) != nil {
		return ErrLinkWithdrawn
	}
	return nil
}

// Why RoleWithin refuses.
var (
	// ErrOwnerRole means the role is owner, which reaches every machine, critical ones included.
	ErrOwnerRole = errors.New("the owner role reaches every machine, critical ones included; only an owner, or beacon on the host, gives it or acts on an owner")
	// ErrRoleMachines means the role reaches every machine that is not critical.
	ErrRoleMachines = errors.New("the role reaches every machine that is not critical, so giving it, or acting on someone who has it, needs access to all machines")
	// ErrNamedCritical means the person reaches critical machines named on their account.
	ErrNamedCritical = errors.New("the person reaches critical machines named on their account; only an owner, or beacon on the host, acts on them")
)

// RoleWithin reports whether a caller may give someone role, or act on a person with role and the
// critical machines named (live) on their account, as far as machines go (the scopes are checked
// besides): the owner role, which reaches every machine, critical ones included, only an owner; a role
// that reaches machines (machines:ssh) only a caller with access to all machines; a person with critical
// machines named only an owner, who alone names them. owner says whether the caller is an owner, a
// person; access is the caller's machine access. The command line is not asked.
func RoleWithin(role string, named MachineAccess, owner bool, access MachineAccess) error {
	switch {
	case owner:
		return nil
	case role == "owner":
		return ErrOwnerRole
	case slices.Contains(RoleScopes(role), "machines:ssh") && !access.IsAll():
		return ErrRoleMachines
	case len(named.Machines) > 0:
		return ErrNamedCritical
	}
	return nil
}

// deleteLinks deletes the links that match.
func deleteLinks(tx kv.Tx, match func(AccountLink) bool) error {
	var keys [][]byte
	tx.Range(bucketLinks, kv.Range{}, func(k, v []byte) bool {
		var l AccountLink
		if json.Unmarshal(v, &l) == nil && match(l) {
			keys = append(keys, append([]byte(nil), k...))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucketLinks, k); err != nil {
			return err
		}
	}
	return nil
}

func hashLink(code string) string {
	sum := sha256.Sum256([]byte("link:" + code))
	return hex.EncodeToString(sum[:])
}

// createLink stores a link and returns its code, which is not stored. A link expired longer than
// expiredLinkKeep is forgotten on the way, and so is a row that no longer reads. One that has only just
// expired stays, so opening it still says it expired after a newer link was made.
func (s *Store) createLink(l AccountLink, ttl time.Duration, check func(tx kv.Tx) error, record func(AccountLink) []AuditEntry) (string, AccountLink, error) {
	code, err := randomID(32)
	if err != nil {
		return "", AccountLink{}, err
	}
	now := s.now().UTC()
	l.Hash, l.Created, l.Expires = hashLink(code), now, now.Add(ttl)
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if check != nil {
			if err := check(tx); err != nil {
				return err
			}
		}
		var old [][]byte
		tx.Range(bucketLinks, kv.Range{}, func(k, v []byte) bool {
			var x AccountLink
			if json.Unmarshal(v, &x) != nil || now.After(x.Expires.Add(expiredLinkKeep)) {
				old = append(old, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range old {
			_ = tx.Delete(bucketLinks, k)
		}
		v, _ := json.Marshal(l)
		if err := tx.Put(bucketLinks, []byte(l.Hash), v); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(l))
		}
		return nil
	})
	if err != nil {
		return "", AccountLink{}, err
	}
	return code, l, nil
}

// CreateSetupLink makes the link that creates the first account, an owner; ErrHasAccounts once one
// exists.
func (s *Store) CreateSetupLink() (string, AccountLink, error) {
	return s.createLink(AccountLink{Kind: LinkSetup, Role: "owner", CreatedBy: "beacon"}, SetupTTL, func(tx kv.Tx) error {
		if tx.Count(bucketAccounts) > 0 {
			return ErrHasAccounts
		}
		return nil
	}, nil)
}

// CreateInvitation makes a link with which someone joins with role.
func (s *Store) CreateInvitation(role, note string, by LinkMaker) (string, AccountLink, error) {
	return s.CreateInvitationRecorded(role, note, by, nil)
}

// invitation is the link CreateInvitation stores, checked.
func invitation(role, note string, by LinkMaker) (AccountLink, error) {
	if by.Key == "" {
		return AccountLink{}, errors.New("a link names who made it")
	}
	if !ValidRole(role) {
		return AccountLink{}, fmt.Errorf("unknown role %q; roles are %s", role, strings.Join(Roles, ", "))
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 200 || strings.ContainsFunc(note, unicode.IsControl) {
		return AccountLink{}, errors.New("the note is at most 200 characters on one line")
	}
	return AccountLink{Kind: LinkInvite, Role: role, Note: note, CreatedBy: by.Name, Maker: by.Key}, nil
}

// CreateResetLink makes a link with which username chooses a new password.
func (s *Store) CreateResetLink(username string, by LinkMaker) (string, AccountLink, error) {
	return s.CreateResetLinkRecorded(username, by, nil)
}

// resetCheck refuses a reset link for an account that does not exist.
func resetCheck(username string) func(tx kv.Tx) error {
	return func(tx kv.Tx) error {
		if _, ok := getAccount(tx, username); !ok {
			return ErrNotFound
		}
		return nil
	}
}

// Link returns the link whose code this is, if it is of kind ("" for any), has not been used or expired,
// and whoever made it could make it now (ErrLinkWithdrawn otherwise).
func (s *Store) Link(kind, code string) (AccountLink, error) {
	var l AccountLink
	found := false
	now := s.now()
	var maker error
	_ = s.db.View(func(tx kv.Tx) error {
		if l, found = getLink(tx, code); found {
			maker = linkMakerMay(tx, l, now)
		}
		return nil
	})
	if !found || (kind != "" && l.Kind != kind) {
		return AccountLink{}, ErrBadLink
	}
	if !now.Before(l.Expires) {
		return AccountLink{}, ErrLinkExpired
	}
	if maker != nil {
		return AccountLink{}, maker
	}
	return l, nil
}

func getLink(tx kv.Tx, code string) (AccountLink, bool) {
	var l AccountLink
	if code == "" {
		return l, false
	}
	v := tx.Get(bucketLinks, []byte(hashLink(code)))
	return l, v != nil && json.Unmarshal(v, &l) == nil
}

// Invitations lists the invitations that still work: not used, not expired, and made by someone who
// could make them now. The newest come first.
func (s *Store) Invitations() []AccountLink { return s.pendingLinks(LinkInvite) }

// ResetLinks lists the password reset links that still work, as Invitations does.
func (s *Store) ResetLinks() []AccountLink { return s.pendingLinks(LinkReset) }

func (s *Store) pendingLinks(kind string) []AccountLink {
	var out []AccountLink
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		var links []AccountLink
		tx.Range(bucketLinks, kv.Range{}, func(_, v []byte) bool {
			var l AccountLink
			if json.Unmarshal(v, &l) == nil && l.Kind == kind && now.Before(l.Expires) {
				links = append(links, l)
			}
			return true
		})
		// The makers are read after the walk: a PostgreSQL transaction runs no other statement while a
		// Range has its rows open.
		for _, l := range links {
			if linkMakerMay(tx, l, now) == nil {
				out = append(out, l)
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// WithdrawInvitation deletes the pending invitation with this ID (AccountLink.ID).
func (s *Store) WithdrawInvitation(id string) (AccountLink, error) {
	return s.withdrawLink(id, LinkInvite)
}

// WithdrawLink deletes the pending invitation or password reset link with this ID (AccountLink.ID).
func (s *Store) WithdrawLink(id string) (AccountLink, error) {
	return s.withdrawLink(id, LinkInvite, LinkReset)
}

func (s *Store) withdrawLink(id string, kinds ...string) (AccountLink, error) {
	var gone AccountLink
	err := s.db.Update(func(tx kv.Tx) error {
		if len(id) != 16 {
			return ErrNotFound
		}
		var key []byte
		tx.Range(bucketLinks, kv.Range{}, func(k, v []byte) bool {
			var l AccountLink
			if json.Unmarshal(v, &l) == nil && slices.Contains(kinds, l.Kind) && strings.HasPrefix(l.Hash, id) {
				key, gone = append([]byte(nil), k...), l
			}
			return true
		})
		if key == nil {
			return ErrNotFound
		}
		return tx.Delete(bucketLinks, key)
	})
	return gone, err
}

// Join creates an account with a setup or invitation link, which it uses up: the first owner with the
// setup link (only while there is no account), or someone with the role an invitation names.
func (s *Store) Join(code, username, displayName, password string) (Account, error) {
	return s.join(code, username, displayName, password, nil)
}

func (s *Store) join(code, username, displayName, password string, record func(Account) []AuditEntry) (Account, error) {
	if err := ValidUsername(username); err != nil {
		return Account{}, err
	}
	dn, err := cleanDisplayName(displayName, username)
	if err != nil {
		return Account{}, err
	}
	// The link first: the password's check may ask outside Beacon, and only for someone with a link.
	if _, err := s.Link("", code); err != nil {
		return Account{}, err
	}
	if err := s.CheckNewPassword(username, password); err != nil {
		return Account{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Account{}, err
	}
	now := s.now().UTC()
	var a Account
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		l, ok := getLink(tx, code)
		if !ok || (l.Kind != LinkSetup && l.Kind != LinkInvite) {
			return ErrBadLink
		}
		if !now.Before(l.Expires) {
			return ErrLinkExpired
		}
		if err := linkMakerMay(tx, l, now); err != nil {
			return err
		}
		if l.Kind == LinkSetup {
			if tx.Count(bucketAccounts) > 0 {
				return ErrHasAccounts
			}
		}
		if _, taken := getAccount(tx, username); taken {
			return fmt.Errorf("%w: someone has the username %q; choose another", ErrExists, username)
		}
		by := l.CreatedBy
		if l.Kind == LinkSetup {
			by = "setup"
		}
		a = Account{Username: username, DisplayName: dn, Role: l.Role, PasswordHash: hash, Created: now, CreatedBy: by, LastSignIn: now}
		if l.Kind == LinkInvite && l.Email != "" {
			a.Email, a.EmailVerified = l.Email, now
		}
		if err := putAccount(tx, a); err != nil {
			return err
		}
		if err := tx.Delete(bucketLinks, []byte(l.Hash)); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(a))
		}
		return nil
	})
	if err != nil {
		return Account{}, err
	}
	return a, nil
}

// Reset gives an account a new password with a reset link (ResetAccount), and returns the account.
func (s *Store) Reset(code, password string) (Account, error) {
	a, _, _, err := s.ResetAccount(code, password)
	return a, err
}

// ResetAccount gives an account a new password with a reset link, which it uses up, while whoever made
// the link could still make it. It ends what SetPassword ends (the console sessions, the OAuth sign-ins
// of the person's agents, the remembered devices, the reset links for the account), withdraws the
// invitations and reset links the person made, and removes the person's own SSH keys, passkeys and
// security keys, which it returns: a reset is for an account someone else may have held, and a key
// registered meanwhile would outlast the new password. Their agents' tokens keep working.
func (s *Store) ResetAccount(code, password string) (Account, []SSHKey, []WebAuthnCredential, error) {
	l, err := s.Link(LinkReset, code)
	if err != nil {
		return Account{}, nil, nil, err
	}
	if err := s.CheckNewPassword(l.User, password); err != nil {
		return Account{}, nil, nil, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Account{}, nil, nil, err
	}
	now := s.now().UTC()
	var a Account
	var keys []SSHKey
	var passkeys []WebAuthnCredential
	err = s.db.Update(func(tx kv.Tx) error {
		cur, ok := getLink(tx, code)
		if !ok || cur.Kind != LinkReset {
			return ErrBadLink
		}
		if !now.Before(cur.Expires) {
			return ErrLinkExpired
		}
		if err := linkMakerMay(tx, cur, now); err != nil {
			return err
		}
		acc, ok := getAccount(tx, cur.User)
		if !ok {
			return ErrBadLink
		}
		keys, passkeys = acc.SSHKeys, acc.WebAuthn
		acc.PasswordHash, acc.PasswordChanged, acc.PasswordUnmet, acc.SSHKeys, acc.WebAuthn = hash, now, "", nil, nil
		a = acc
		if err := putAccount(tx, acc); err != nil {
			return err
		}
		if err := tx.Delete(bucketLinks, []byte(cur.Hash)); err != nil {
			return err
		}
		if err := newPasswordEnds(tx, acc.Username, now); err != nil {
			return err
		}
		return deleteLinks(tx, func(l AccountLink) bool { return l.Maker == "user:"+acc.Username })
	})
	if err != nil {
		return Account{}, nil, nil, err
	}
	s.DeleteAccountSessions(a.Username, "")
	return a, keys, passkeys, nil
}

// DeleteAccount removes a person: their account with its SSH keys and second factors, their agents with
// every credential those have (DeleteAgent), their console sessions and remembered devices, the links
// they made and the reset links for them. It returns the account and the names of the agents that went. Beacon keeps an enabled
// owner (ErrLastOwner). What they did stays on record. record gives the audit entries written with the
// account's removal.
func (s *Store) DeleteAccount(username string, record func(Account, []string) []AuditEntry) (Account, []string, error) {
	a, ok := s.Account(username)
	if !ok {
		return Account{}, nil, ErrNotFound
	}
	err := s.db.View(func(tx kv.Tx) error {
		if a.Role == "owner" && !a.Disabled && owners(tx, username) == 0 {
			return ErrLastOwner
		}
		return nil
	})
	if err != nil {
		return Account{}, nil, err
	}
	var agents []string
	for _, ag := range s.Agents(username) {
		if err := s.DeleteAgent(ag.Name); err != nil && !errors.Is(err, ErrNotFound) {
			return Account{}, agents, err
		}
		agents = append(agents, ag.Name)
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		cur, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if cur.Role == "owner" && !cur.Disabled && owners(tx, username) == 0 {
			return ErrLastOwner
		}
		if err := deleteLinks(tx, func(l AccountLink) bool {
			return l.Maker == "user:"+username || (l.Kind == LinkReset || l.Kind == LinkVerify) && l.User == username
		}); err != nil {
			return err
		}
		if err := tx.Delete(bucketAccounts, []byte(username)); err != nil {
			return err
		}
		if _, err := forgetRemembered(tx, username); err != nil {
			return err
		}
		if err := dropSubject(tx, "user:"+username); err != nil { // their rule, and their place in others
			return err
		}
		a = cur
		if record != nil {
			return s.appendRecords(raw, record(cur, agents))
		}
		return nil
	})
	if err != nil {
		return Account{}, agents, err
	}
	s.DeleteAccountSessions(username, "")
	return a, agents, nil
}
