package store

import (
	"bytes"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
)

// The logins Beacon keeps for Telnet devices. A Telnet device knows nothing of Beacon's certificates:
// it asks for its own user name and password at its prompts. So that people and agents reach it without
// holding that login, as they reach any machine without its keys, Beacon keeps it for one of the
// device's accounts (the names the access rules go by) and signs in with it for whoever connects
// (sshgate's telnet_login.go). The user name and password are sealed together with a key derived from
// the master key (SetMachineLoginKey), bound to the device, its registration and the account: a device
// registered again or reached through another machine, or an account it no longer has, keeps no login, as
// Telnet shows it to whatever it goes through. They are written, never shown: what
// is shown is that a login is kept, and the prompts Beacon waits for.
//
// A login may come from an item of the vault (internal/vault/links.go): Link, the mark of that link, is kept
// beside the sealed login and goes with it, and whoever types a user name or a password takes it away.

var bucketMachineLogins = []byte("machine-logins")

// MachineLogin is what Beacon keeps for a Telnet device's account, its secret sealed. The prompts are
// regular expressions Beacon matches against the device's current line; none is the default.
type MachineLogin struct {
	Machine        string    `json:"machine"`
	Account        string    `json:"account"`
	Registration   string    `json:"registration"`
	Sealed         []byte    `json:"sealed"`
	LoginPrompt    string    `json:"login_prompt,omitempty"`
	PasswordPrompt string    `json:"password_prompt,omitempty"`
	ShellPrompt    string    `json:"shell_prompt,omitempty"`
	Set            time.Time `json:"set"`
	SetBy          string    `json:"set_by,omitempty"`
	Link           string    `json:"link,omitempty"`
}

// DeviceLogin is a Telnet device's user name and password, as Beacon types them at its prompts. Either
// may be empty: a device may ask for a password alone.
type DeviceLogin struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Errors of the logins Beacon keeps.
var (
	// ErrMachineLogin is a login Beacon may not keep as given; the message says why.
	ErrMachineLogin = errors.New("invalid device login")
	// ErrMachineLoginUnavailable means the store has no key to seal logins with.
	ErrMachineLoginUnavailable = errors.New("Beacon has no key to seal the device's login with") //nolint:staticcheck // Beacon is a name
	// ErrMachineLoginDamaged is a kept login that cannot be opened with this master key.
	ErrMachineLoginDamaged = errors.New("the device's login Beacon keeps cannot be opened with this master key; set it again")
)

// machineLoginKey seals the logins (SetMachineLoginKey).
type machineLoginKey struct{ aead cipher.AEAD }

// SetMachineLoginKey sets the cipher that seals the logins Beacon keeps for Telnet devices: an AES-GCM
// key derived from the master key, so that the database alone does not give them away.
func (s *Store) SetMachineLoginKey(a cipher.AEAD) { s.machineLogins.Store(&machineLoginKey{aead: a}) }

func machineLoginKeyOf(machine, account string) []byte {
	return []byte(machine + "\x00" + account)
}

// loginContext binds a sealed login to its device, the device's registration and the account.
func loginContext(l MachineLogin) string {
	return "beacon/machine-login/v1\x00" + l.Machine + "\x00" + l.Registration + "\x00" + l.Account
}

// current reports whether l is still the login of m's account: m is the registration it was kept for,
// a Telnet device, and has the account.
func (l MachineLogin) current(m Machine) bool {
	return m.Telnet() && l.Registration == m.Registration() && m.HasAccount(l.Account)
}

// MachineLoginChange is what PutMachineLogin keeps: the login (nil keeps the user name or password
// kept already) and the prompts (nil keeps them; "" is the default). Link is the mark of the vault's link the
// user name and the password come by, "" for typed ones. If, when given, is asked in the transaction with the
// machine and the login kept for the account (nil: none), and may refuse the change.
type MachineLoginChange struct {
	Username       *string
	Password       *string
	LoginPrompt    *string
	PasswordPrompt *string
	ShellPrompt    *string
	By             string
	Link           string
	If             func(m Machine, now *MachineLogin) error
}

// PutMachineLogin keeps a login for the Telnet device machine's account, or changes the one kept,
// writing what record gives (from the login kept before, nil when none, and the new one) in the same
// transaction. check, when given, is called with the machine as it is in that transaction and may
// refuse the change. A user name or password left out keeps what is kept; a login with neither is
// refused.
func (s *Store) PutMachineLogin(machine, account string, c MachineLoginChange, check func(Machine) error,
	record func(before *MachineLogin, after MachineLogin) []AuditEntry) (MachineLogin, error) {
	k := s.machineLogins.Load()
	if k == nil {
		return MachineLogin{}, ErrMachineLoginUnavailable
	}
	var out MachineLogin
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		m, err := machineIn(tx, machine)
		if err != nil {
			return err
		}
		if check != nil {
			if err := check(m); err != nil {
				return err
			}
		}
		switch {
		case !m.Telnet():
			return fmt.Errorf("%w: %s is reached over SSH, with Beacon's certificates; Beacon keeps a login for a Telnet device alone", ErrMachineLogin, machine)
		case !m.HasAccount(account):
			return fmt.Errorf("%w: %s has no account %q", ErrMachineLogin, machine, account)
		}
		before, had := machineLoginIn(tx, m, account)
		if c.If != nil {
			now := &before
			if !had {
				now = nil
			}
			if err := c.If(m, now); err != nil {
				return err
			}
		}
		next := MachineLogin{Machine: machine, Account: account, Registration: m.Registration(), Set: s.now().UTC(), SetBy: c.By, Link: c.Link}
		var secret DeviceLogin
		if had {
			next.LoginPrompt, next.PasswordPrompt, next.ShellPrompt = before.LoginPrompt, before.PasswordPrompt, before.ShellPrompt
			if c.Username == nil && c.Password == nil { // the prompts alone: the login is who gave it's still
				next.Set, next.SetBy, next.Link = before.Set, before.SetBy, before.Link
			}
			if secret, err = openLogin(k, before); err != nil && (c.Username == nil || c.Password == nil) {
				return err
			}
		}
		if c.Username != nil {
			secret.Username = *c.Username
		}
		if c.Password != nil {
			secret.Password = *c.Password
		}
		if !had && (c.Username == nil && c.Password == nil) || secret.Username == "" && secret.Password == "" {
			return fmt.Errorf("%w: give the device's user name, its password, or both", ErrMachineLogin)
		}
		for _, p := range []struct {
			to   *string
			from *string
		}{{&next.LoginPrompt, c.LoginPrompt}, {&next.PasswordPrompt, c.PasswordPrompt}, {&next.ShellPrompt, c.ShellPrompt}} {
			if p.from != nil {
				*p.to = *p.from
			}
		}
		plain, _ := json.Marshal(secret) //nolint:gosec // sealed at once, below: never stored or shown in the clear
		defer clear(plain)
		if next.Sealed, err = secrets.SealValue(k.aead, plain, loginContext(next)); err != nil {
			return err
		}
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketMachineLogins, machineLoginKeyOf(machine, account), b); err != nil {
			return err
		}
		out = next
		if record == nil {
			return nil
		}
		var was *MachineLogin
		if had {
			was = &before
		}
		return s.appendRecords(raw, record(was, next))
	})
	return out, err
}

// DeleteMachineLogin forgets the login kept for machine's account, and reports whether one was kept.
func (s *Store) DeleteMachineLogin(machine, account string) (bool, error) {
	found := false
	err := s.db.Update(func(tx kv.Tx) error {
		key := machineLoginKeyOf(machine, account)
		found = tx.Get(bucketMachineLogins, key) != nil
		return tx.Delete(bucketMachineLogins, key)
	})
	return found, err
}

// UnlinkMachineLogin takes the mark link off the login kept for machine's account, if it still has it; the login
// stays, as a typed one. It reports whether a login is kept.
func (s *Store) UnlinkMachineLogin(machine, account, link string) (bool, error) {
	found := false
	err := s.db.Update(func(tx kv.Tx) error {
		m, err := machineIn(tx, machine)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		l, ok := machineLoginIn(tx, m, account)
		if found = ok; !ok || link == "" || l.Link != link {
			return nil
		}
		l.Link = ""
		b, err := json.Marshal(l)
		if err != nil {
			return err
		}
		return tx.Put(bucketMachineLogins, machineLoginKeyOf(machine, account), b)
	})
	return found, err
}

// MachineLogin is the login kept for machine's account, its secret still sealed; false when none is
// kept for the machine as it is registered now.
func (s *Store) MachineLogin(machine, account string) (MachineLogin, bool) {
	l, err := s.FindMachineLogin(machine, account)
	return l, err == nil
}

// FindMachineLogin is MachineLogin for whoever has to tell that no login is kept (ErrNotFound) from one that could not
// be read.
func (s *Store) FindMachineLogin(machine, account string) (MachineLogin, error) {
	var l MachineLogin
	err := s.db.View(func(tx kv.Tx) error {
		m, err := machineIn(tx, machine)
		if err != nil {
			return err
		}
		if err := findKey(tx, bucketMachineLogins, machineLoginKeyOf(m.Name, account), &l); err != nil {
			return err
		}
		if !l.current(m) {
			return ErrNotFound
		}
		return nil
	})
	return l, err
}

// MachineLogins are the logins kept for machine's accounts, their secrets sealed, by account.
func (s *Store) MachineLogins(machine string) map[string]MachineLogin {
	out, _ := s.FindMachineLogins(machine)
	return out
}

// FindMachineLogins is MachineLogins for whoever has to tell that none are kept from that they could not be read.
func (s *Store) FindMachineLogins(machine string) (map[string]MachineLogin, error) {
	out := map[string]MachineLogin{}
	err := s.db.View(func(tx kv.Tx) error {
		m, err := machineIn(tx, machine)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if err == nil { // no machine, no logins
			tx.Range(bucketMachineLogins, kv.Range{Prefix: append([]byte(machine), 0)}, func(_, v []byte) bool {
				var l MachineLogin
				if json.Unmarshal(v, &l) == nil && l.Machine == machine && l.current(m) {
					out[l.Account] = l
				}
				return true
			})
		}
		return nil
	})
	return out, err
}

// OpenMachineLogin is the login kept for machine's account, with its user name and password, for
// Beacon to sign in with; false when none is kept. A login that cannot be opened is an error
// (ErrMachineLoginDamaged), never a login of none.
func (s *Store) OpenMachineLogin(machine, account string) (MachineLogin, DeviceLogin, bool, error) {
	l, ok := s.MachineLogin(machine, account)
	if !ok {
		return MachineLogin{}, DeviceLogin{}, false, nil
	}
	k := s.machineLogins.Load()
	if k == nil {
		return l, DeviceLogin{}, true, ErrMachineLoginUnavailable
	}
	d, err := openLogin(k, l)
	return l, d, true, err
}

func openLogin(k *machineLoginKey, l MachineLogin) (DeviceLogin, error) {
	plain, err := secrets.UnsealValue(k.aead, l.Sealed, loginContext(l))
	if err != nil {
		return DeviceLogin{}, ErrMachineLoginDamaged
	}
	defer clear(plain)
	var d DeviceLogin
	if json.Unmarshal(plain, &d) != nil {
		return DeviceLogin{}, ErrMachineLoginDamaged
	}
	return d, nil
}

// machineLoginIn is the login kept for m's account in tx, when it is current (MachineLogin.current).
func machineLoginIn(tx kv.Tx, m Machine, account string) (MachineLogin, bool) {
	v := tx.Get(bucketMachineLogins, machineLoginKeyOf(m.Name, account))
	if v == nil {
		return MachineLogin{}, false
	}
	var l MachineLogin
	if json.Unmarshal(v, &l) != nil || !l.current(m) {
		return MachineLogin{}, false
	}
	return l, true
}

// dropMachineLogins forgets, in tx, the logins kept for the machine called name that keep (given the
// account) says go, and says how many: all of them when keep is nil. A machine removed, registered again or
// reached through another gateway keeps none, and one that loses an account loses its login, so that neither
// comes back with the name.
func dropMachineLogins(tx kv.Tx, name string, keep func(account string) bool) (int, error) {
	var gone [][]byte
	tx.Range(bucketMachineLogins, kv.Range{Prefix: append([]byte(name), 0)}, func(k, v []byte) bool {
		var l MachineLogin
		if json.Unmarshal(v, &l) != nil || l.Machine != name || keep == nil || !keep(l.Account) {
			gone = append(gone, bytes.Clone(k))
		}
		return true
	})
	for _, k := range gone {
		if err := tx.Delete(bucketMachineLogins, k); err != nil {
			return 0, err
		}
	}
	return len(gone), nil
}

// sameMachine reports whether b, registered in a's place, is the machine a was: it has one of its host keys,
// which Beacon checks each time it goes through it. Where it is reached does not matter.
func sameMachine(a, b Machine) bool {
	theirs := a.hostKeyIDs()
	return slices.ContainsFunc(b.hostKeyIDs(), func(id string) bool { return slices.Contains(theirs, id) })
}

// dropLoginsThrough forgets, in tx, the logins Beacon types through the machine called m.Name, now that m,
// another machine, has the name: those of the Telnet devices whose gateway it is and of the databases reached
// through it (at an address that may be the machine's own). again says the name was registered before.
func (s *Store) dropLoginsThrough(tx kv.Tx, raw *sql.Tx, m Machine, again bool, via string) error {
	detail := "kept logins forgotten (" + m.Name + " was registered again with another host key)"
	if !again {
		detail = "kept logins forgotten (" + m.Name + " was removed and registered again)"
	}
	for _, name := range gatewayUsers(tx, m.Name) {
		n, err := dropMachineLogins(tx, name, nil)
		if err == nil && n > 0 {
			err = s.appendRecords(raw, []AuditEntry{{Actor: m.AddedBy, Via: via, Action: "machine_login_clear", Target: name, Detail: detail}})
		}
		if err != nil {
			return err
		}
	}
	for _, d := range databases(tx) {
		if d.Via != m.Name || !slices.ContainsFunc(d.Accounts, func(a DatabaseAccount) bool { return len(a.Sealed) > 0 }) {
			continue
		}
		for i := range d.Accounts {
			d.Accounts[i].forget()
		}
		if err := putDatabase(tx, d); err != nil {
			return err
		}
		if err := s.appendRecords(raw, []AuditEntry{{Actor: m.AddedBy, Via: via, Action: "database_login_clear", Target: DatabaseTarget(d.Name), Detail: detail}}); err != nil {
			return err
		}
	}
	return nil
}

// keptAccounts is dropMachineLogins' keep for a machine that has the accounts m has now.
func keptAccounts(m Machine) func(string) bool {
	names := m.AccountNames()
	return func(a string) bool { return m.Telnet() && slices.Contains(names, a) }
}
