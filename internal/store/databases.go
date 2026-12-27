package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
)

// Databases Beacon keeps the logins of: PostgreSQL, MySQL, SQL Server, MongoDB and Redis servers that
// people and agents use through Beacon without ever holding the database's password. A database is reached from Beacon's own host, or
// through a machine on record (Via), as a machine behind a gateway is: Beacon signs in to that machine
// with a certificate that forwards ports and nothing else, and opens its way to the database's address
// from there. Each database has named accounts, the names access rules and clients go by, and Beacon
// keeps a login (the server's user name and password) for each, sealed with the key Telnet devices'
// logins are sealed with (SetMachineLoginKey), bound to the database, its registration and the account.
// A login is written, never answered: what is shown is that one is kept, when and by whom.
//
// A kept login goes only where it was kept for: a change of the database's address, of the machine it
// is reached through, or of how its TLS is checked, forgets every login it keeps, so that nobody who may
// change a database can send its password somewhere else. A database added again under its name is a
// new registration, with no login.
//
// A database is selected by access rules as clusters are (its name, all, the machine groups it sits in,
// its labels), and a rule may name which of its accounts its subjects use (none: every one). The
// session of each connection is recorded as a session of the bastion whose Machine is
// DatabaseTarget(name), and each statement as a command record of kind sql (package sshgate).

var bucketDatabases = []byte("databases")

// How Beacon speaks TLS to a database server.
const (
	DatabaseTLSOff     = "off"     // in the clear
	DatabaseTLSRequire = "require" // encrypted, the server's certificate not checked
	DatabaseTLSVerify  = "verify"  // encrypted, the certificate checked against the CA (none: the system's roots)
)

// MaxDatabaseAccounts is how many accounts a database lists at most.
const MaxDatabaseAccounts = 32

// Database is a database server Beacon keeps logins for. Address is host:port as Beacon (or Via, the
// machine it is reached through) dials it; TLS how it is encrypted, CA the PEM bundle a verified
// certificate chains to and TLSServerName the name it is checked for (none: Address's host). Default is
// the database on the server a connection signs in to when the client names none. Local says beacon on
// the host gave its address, which may then be this host's own; nobody else's may (as for machines).
// AuthSource is, for MongoDB, the database its users are defined in (none: admin).
// Registration changes when the database is added again under its name, so that what was open on the old
// one is closed and the old logins do not open.
type Database struct {
	Name          string            `json:"name"`
	Engine        string            `json:"engine"`
	Address       string            `json:"address"`
	Via           string            `json:"via,omitempty"`
	TLS           string            `json:"tls"`
	CA            string            `json:"ca,omitempty"`
	TLSServerName string            `json:"tls_server_name,omitempty"`
	Default       string            `json:"default_database,omitempty"`
	AuthSource    string            `json:"auth_source,omitempty"`
	Accounts      []DatabaseAccount `json:"accounts"`
	Labels        map[string]string `json:"labels,omitempty"`
	Groups        []string          `json:"groups,omitempty"`
	Critical      bool              `json:"critical,omitempty"`
	Note          string            `json:"note,omitempty"`
	Local         bool              `json:"local,omitempty"`
	Registration  string            `json:"registration"`
	Version       int64             `json:"version"`
	Added         time.Time         `json:"added"`
	AddedBy       string            `json:"added_by,omitempty"`
	Updated       time.Time         `json:"updated,omitzero"`
	UpdatedBy     string            `json:"updated_by,omitempty"`
}

// DatabaseAccount is one of a database's accounts: its name, a note on what it may do, and the login
// Beacon keeps for it, sealed (none: Beacon cannot sign in as it yet), with when and by whom it was set.
// Link is the mark of the vault's link the login came by (internal/vault/links.go), "" for a typed one: it
// stays with the sealed login and goes with it.
type DatabaseAccount struct {
	Name   string    `json:"name"`
	Note   string    `json:"note,omitempty"`
	Sealed []byte    `json:"sealed,omitempty"`
	Set    time.Time `json:"set,omitzero"`
	SetBy  string    `json:"set_by,omitempty"`
	Link   string    `json:"link,omitempty"`
}

// forget takes away the login kept for the account.
func (a *DatabaseAccount) forget() { a.take(DatabaseAccount{}) }

// take gives the account the login kept for from.
func (a *DatabaseAccount) take(from DatabaseAccount) {
	a.Sealed, a.Set, a.SetBy, a.Link = from.Sealed, from.Set, from.SetBy, from.Link
}

// DatabaseLogin is the login Beacon signs in to a database server with: the server's user name and its
// password.
type DatabaseLogin struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// Account returns the database's account called name.
func (d Database) Account(name string) (DatabaseAccount, bool) {
	for _, a := range d.Accounts {
		if a.Name == name {
			return a, true
		}
	}
	return DatabaseAccount{}, false
}

// HasAccount reports whether the database lists account.
func (d Database) HasAccount(name string) bool {
	_, ok := d.Account(name)
	return ok
}

// AccountNames lists the database's account names, in its order.
func (d Database) AccountNames() []string {
	out := make([]string, 0, len(d.Accounts))
	for _, a := range d.Accounts {
		out = append(out, a.Name)
	}
	return out
}

// HasLabel reports whether the database carries the label key with value ("" for any value).
func (d Database) HasLabel(key, value string) bool {
	v, ok := d.Labels[key]
	return ok && (value == "" || v == value)
}

// DatabaseTarget is how the record names a database where it names machines: the audit log's targets,
// the sessions' and command records' machine. A machine's name has no colon, so the two never meet.
func DatabaseTarget(name string) string { return "database:" + name }

// TargetDatabase is the database a record's target or machine names (DatabaseTarget), if it names one.
func TargetDatabase(target string) (string, bool) {
	name, ok := strings.CutPrefix(target, "database:")
	return name, ok && name != ""
}

// Errors of databases.
var (
	ErrBadDatabase = errors.New("invalid database")
	// ErrDatabaseLoginUnavailable means the store has no key to seal logins with.
	ErrDatabaseLoginUnavailable = errors.New("Beacon has no key to seal the database's login with") //nolint:staticcheck // Beacon is a name
	// ErrDatabaseLoginDamaged is a kept login that cannot be opened with this master key.
	ErrDatabaseLoginDamaged = errors.New("the database login Beacon keeps cannot be opened with this master key; set it again")
)

// DatabaseName is what a database may be called: lower case letters, digits and dashes, as machines.
var DatabaseName = subjectRe

// ValidDatabaseAccount reports whether name may be a database account's name: what a client gives as
// its user, lower case letters, digits, dots, dashes and underscores, up to 63.
func ValidDatabaseAccount(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		case (r == '.' || r == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

// DatabaseEngines are the engines of the databases Beacon keeps the logins of.
var DatabaseEngines = []string{DatabasePostgres, DatabaseMySQL, DatabaseSQLServer, DatabaseMongoDB, DatabaseRedis}

// DatabasePort is the port a database engine listens on unless its address says otherwise.
func DatabasePort(engine string) string {
	switch engine {
	case DatabaseMySQL:
		return "3306"
	case DatabaseSQLServer:
		return "1433"
	case DatabaseMongoDB:
		return "27017"
	case DatabaseRedis:
		return "6379"
	}
	return "5432"
}

// DatabaseAddress reads a database's address as given: host or host:port (the engine's port when none),
// IPv6 in brackets. It returns it as host:port.
func DatabaseAddress(engine, addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]"), DatabasePort(engine)
	}
	n, perr := strconv.Atoi(port)
	switch {
	case host == "" || strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || r == '/' || r == '@' || r == '?' || r == '#' }):
		return "", fmt.Errorf("%w: the address %q is host or host:port", ErrBadDatabase, addr)
	case perr != nil || n < 1 || n > 65535:
		return "", fmt.Errorf("%w: the address %q has no port from 1 to 65535", ErrBadDatabase, addr)
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

// normalDatabase tidies a database's lists.
func normalDatabase(d *Database) {
	d.Note = strings.TrimSpace(d.Note)
	d.TLSServerName = strings.TrimSpace(d.TLSServerName)
	d.Default = strings.TrimSpace(d.Default)
	d.AuthSource = strings.TrimSpace(d.AuthSource)
	d.Groups = compactNames(d.Groups)
	if len(d.Labels) == 0 {
		d.Labels = nil
	}
	if strings.TrimSpace(d.CA) == "" {
		d.CA = ""
	}
	if d.TLS == "" {
		d.TLS = DatabaseTLSOff
	}
	if d.Accounts == nil {
		d.Accounts = []DatabaseAccount{}
	}
	for i := range d.Accounts {
		d.Accounts[i].Note = strings.TrimSpace(d.Accounts[i].Note)
		if len(d.Accounts[i].Sealed) == 0 {
			d.Accounts[i].forget()
		}
	}
}

// checkDatabase checks a database against what exists in tx: the machine it is reached through and its
// groups.
func checkDatabase(tx kv.Tx, d Database) error {
	if !DatabaseName.MatchString(d.Name) {
		return fmt.Errorf("%w: database %q: names are lower case letters, digits and dashes, up to 63", ErrBadDatabase, d.Name)
	}
	if !slices.Contains(DatabaseEngines, d.Engine) {
		return fmt.Errorf("%w: the engine is one of %s", ErrBadDatabase, strings.Join(DatabaseEngines, ", "))
	}
	if a, err := DatabaseAddress(d.Engine, d.Address); err != nil {
		return err
	} else if a != d.Address {
		return fmt.Errorf("%w: the address is host:port", ErrBadDatabase)
	}
	switch d.TLS {
	case DatabaseTLSOff, DatabaseTLSRequire:
		if d.CA != "" {
			return fmt.Errorf("%w: a CA bundle is for tls verify", ErrBadDatabase)
		}
	case DatabaseTLSVerify:
	default:
		return fmt.Errorf("%w: tls is off, require or verify", ErrBadDatabase)
	}
	if len(d.CA) > 64<<10 {
		return fmt.Errorf("%w: the CA bundle is at most 64 KiB", ErrBadDatabase)
	}
	if len(d.TLSServerName) > 253 || strings.ContainsFunc(d.TLSServerName, unicode.IsSpace) {
		return fmt.Errorf("%w: the TLS server name is a host name", ErrBadDatabase)
	}
	if utf8.RuneCountInString(d.Default) > 63 || strings.ContainsFunc(d.Default, unicode.IsControl) {
		return fmt.Errorf("%w: the default database is a name of at most 63 characters", ErrBadDatabase)
	}
	if d.Engine == DatabaseRedis && d.Default != "" {
		if n, err := strconv.Atoi(d.Default); err != nil || n < 0 || n > 100000 || strconv.Itoa(n) != d.Default {
			return fmt.Errorf("%w: a Redis database is a number (0, 1, …)", ErrBadDatabase)
		}
	}
	switch {
	case d.AuthSource != "" && d.Engine != DatabaseMongoDB:
		return fmt.Errorf("%w: auth_source is MongoDB's, the database its users are defined in", ErrBadDatabase)
	case d.AuthSource != "" && (len(d.AuthSource) > 63 || strings.ContainsAny(d.AuthSource, "/\\. \"$*<>:|?") || strings.ContainsFunc(d.AuthSource, unicode.IsControl)):
		return fmt.Errorf("%w: auth_source %q is not a MongoDB database's name", ErrBadDatabase, d.AuthSource)
	}
	if d.Via != "" {
		m, err := machineIn(tx, d.Via)
		switch {
		case err != nil:
			return fmt.Errorf("%w: no machine %q to reach it through", ErrBadDatabase, d.Via)
		case m.Telnet():
			return fmt.Errorf("%w: %s is a Telnet device, which forwards nothing; reach the database through a machine Beacon reaches over SSH", ErrBadDatabase, d.Via)
		case m.Gateway != "":
			return fmt.Errorf("%w: %s is behind the gateway %s, and Beacon goes through one machine at most: reach the database through %s", ErrBadDatabase, d.Via, m.Gateway, m.Gateway)
		}
	}
	if len(d.Accounts) == 0 {
		return fmt.Errorf("%w: a database has at least one account, the name clients sign in as", ErrBadDatabase)
	}
	if len(d.Accounts) > MaxDatabaseAccounts {
		return fmt.Errorf("%w: a database lists at most %d accounts", ErrBadDatabase, MaxDatabaseAccounts)
	}
	seen := map[string]bool{}
	for _, a := range d.Accounts {
		if !ValidDatabaseAccount(a.Name) {
			return fmt.Errorf("%w: account %q: names are lower case letters, digits, dots, dashes and underscores, up to 63", ErrBadDatabase, a.Name)
		}
		if seen[a.Name] {
			return fmt.Errorf("%w: account %q is listed twice", ErrBadDatabase, a.Name)
		}
		seen[a.Name] = true
		if utf8.RuneCountInString(a.Note) > 200 || strings.ContainsAny(a.Note, "\r\n") {
			return fmt.Errorf("%w: account %s: its note is one line of at most 200 characters", ErrBadDatabase, a.Name)
		}
	}
	if utf8.RuneCountInString(d.Note) > 500 || strings.ContainsAny(d.Note, "\r\n") {
		return fmt.Errorf("%w: the note is one line of at most 500 characters", ErrBadDatabase)
	}
	if len(d.Labels) > 32 {
		return fmt.Errorf("%w: a database carries at most 32 labels", ErrBadDatabase)
	}
	for k, v := range d.Labels {
		if err := CheckLabel(k, v); err != nil {
			return fmt.Errorf("%w: %w", ErrBadDatabase, err)
		}
	}
	for _, id := range d.Groups {
		if tx.Get(bucketMachineGroups, []byte(id)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrBadDatabase, id)
		}
	}
	return nil
}

func getDatabase(tx kv.Tx, name string) (Database, bool) {
	var d Database
	return d, decodeKey(tx, bucketDatabases, []byte(name), &d)
}

func databases(tx kv.Tx) []Database {
	var out []Database
	tx.Range(bucketDatabases, kv.Range{}, func(_, v []byte) bool {
		var d Database
		if json.Unmarshal(v, &d) == nil {
			out = append(out, d)
		}
		return true
	})
	return out
}

func putDatabase(tx kv.Tx, d Database) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return tx.Put(bucketDatabases, []byte(d.Name), b)
}

// Databases lists the databases by name.
func (s *Store) Databases() []Database {
	out, _ := s.FindDatabases()
	return out
}

// FindDatabases is Databases for whoever has to tell that there are none from that they could not be read.
func (s *Store) FindDatabases() ([]Database, error) {
	var out []Database
	err := s.db.View(func(tx kv.Tx) error {
		out = databases(tx)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Database returns the database called name.
func (s *Store) Database(name string) (Database, bool) {
	d, err := s.FindDatabase(name)
	return d, err == nil
}

// FindDatabase is Database for whoever has to tell a database that is not there (ErrNotFound) from one that could not
// be read.
func (s *Store) FindDatabase(name string) (Database, error) {
	var d Database
	err := s.db.View(func(tx kv.Tx) error { return findKey(tx, bucketDatabases, []byte(name), &d) })
	return d, err
}

// DatabaseCheck decides, in the same transaction, whether a database may change from before (nil: a new
// one) to after (nil: removed); its error is returned and nothing is written.
type DatabaseCheck func(before, after *Database) error

// sameRoute reports whether a kept login may stay with a database that changed from a to b: it is still
// sent to the same address, through the same machine, checked the same way.
func sameRoute(a, b Database) bool {
	return a.Engine == b.Engine && a.Address == b.Address && a.Via == b.Via && a.TLS == b.TLS && a.CA == b.CA && a.TLSServerName == b.TLSServerName
}

// AddDatabase stores a new database, or replaces the one of the same name with replace (a new
// registration: its logins go, and what was open on the old one closes). Its accounts keep no login: a
// login is kept with PutDatabaseLogin. The change and its audit entry are one write.
func (s *Store) AddDatabase(d Database, replace bool, actor, via string, check DatabaseCheck, why ...Cause) (before *Database, after Database, err error) {
	for i := range d.Accounts {
		d.Accounts[i].forget()
	}
	normalDatabase(&d)
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before = nil
		action := "database_add"
		if old, ok := getDatabase(tx, d.Name); ok {
			if !replace {
				return fmt.Errorf("%w: a database is called %q already", ErrExists, d.Name)
			}
			if err := s.unheld(DatabaseTarget(d.Name)); err != nil {
				return err
			}
			before = &old
			action = "database_replace"
		}
		d.Registration, d.Version, d.Added, d.AddedBy, d.Updated, d.UpdatedBy = newRegistration(), 1, now, actor, time.Time{}, ""
		normalDatabase(&d)
		if err := checkDatabase(tx, d); err != nil {
			return err
		}
		if check != nil {
			if err := check(before, &d); err != nil {
				return err
			}
		}
		if err := putDatabase(tx, d); err != nil {
			return err
		}
		after = d
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Context: causeContext(why), Action: action, Object: DatabaseTarget(d.Name),
			Detail: DatabaseSummary(d)})
	})
	return before, after, err
}

// UpdateDatabase changes the database called name with change, when ifVersion is its version (0 skips
// the check). Change cannot alter its name, its registration or the logins its accounts keep (an account
// it keeps by name keeps its login); a change of the route (sameRoute) forgets every login. The change
// and its audit entry are one write.
func (s *Store) UpdateDatabase(name string, ifVersion int64, actor, via string, change func(*Database) error, check DatabaseCheck, why ...Cause) (before Database, after Database, err error) {
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		old, ok := getDatabase(tx, name)
		if !ok {
			return fmt.Errorf("%w: no database %q", ErrNotFound, name)
		}
		if ifVersion != 0 && ifVersion != old.Version {
			return ErrConflict
		}
		if err := s.unheldVersion(DatabaseTarget(name)); err != nil {
			return err
		}
		before = old
		d := old
		d.Labels, d.Groups, d.Accounts = maps.Clone(old.Labels), slices.Clone(old.Groups), slices.Clone(old.Accounts)
		if err := change(&d); err != nil {
			return err
		}
		d.Name, d.Registration, d.Added, d.AddedBy = old.Name, old.Registration, old.Added, old.AddedBy
		d.Version, d.Updated, d.UpdatedBy = old.Version+1, now, actor
		keep := sameRoute(old, d)
		for i, a := range d.Accounts {
			d.Accounts[i].forget()
			if was, ok := old.Account(a.Name); ok && keep {
				d.Accounts[i].take(was)
			}
		}
		normalDatabase(&d)
		if err := checkDatabase(tx, d); err != nil {
			return err
		}
		if check != nil {
			if err := check(&before, &d); err != nil {
				return err
			}
		}
		if err := putDatabase(tx, d); err != nil {
			return err
		}
		after = d
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Context: causeContext(why), Action: "database_update", Object: DatabaseTarget(d.Name),
			Detail: databaseChange(before, d)})
	})
	return before, after, err
}

// DeleteDatabase removes the database called name, and the logins it keeps. Rules that name it keep
// naming it, as they do a machine that is gone.
func (s *Store) DeleteDatabase(name, actor, via string, check DatabaseCheck, why ...Cause) (Database, error) {
	var old Database
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		var ok bool
		if old, ok = getDatabase(tx, name); !ok {
			return fmt.Errorf("%w: no database %q", ErrNotFound, name)
		}
		if check != nil {
			if err := check(&old, nil); err != nil {
				return err
			}
		}
		if err := s.unheld(DatabaseTarget(name)); err != nil {
			return err
		}
		if err := tx.Delete(bucketDatabases, []byte(name)); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Context: causeContext(why), Action: "database_remove", Object: DatabaseTarget(name),
			Detail: DatabaseSummary(old)})
	})
	return old, err
}

// ---- the logins

// databaseLoginContext binds a sealed login to its database, the database's registration and the
// account.
func databaseLoginContext(d Database, account string) string {
	return "beacon/database-login/v1\x00" + d.Name + "\x00" + d.Registration + "\x00" + account
}

// DatabaseLoginChange is what PutDatabaseLogin keeps: the user name and the password (nil keeps the one
// kept). Link is the mark of the vault's link they come by, "" for typed ones.
type DatabaseLoginChange struct {
	User     *string
	Password *string
	By       string
	Link     string
}

// PutDatabaseLogin keeps a login for the database's account, or changes the one kept, writing the audit
// entry record gives (whether one was kept before) in the same transaction. check, when given, is called
// with the database as it is in that transaction and may refuse the change. A user name or a password
// left out keeps what is kept; a new login needs its user name.
func (s *Store) PutDatabaseLogin(name, account string, c DatabaseLoginChange, check func(Database) error, record func(had bool) []AuditEntry) (Database, error) {
	k := s.machineLogins.Load()
	if k == nil {
		return Database{}, ErrDatabaseLoginUnavailable
	}
	var out Database
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		d, ok := getDatabase(tx, name)
		if !ok {
			return fmt.Errorf("%w: no database %q", ErrNotFound, name)
		}
		if check != nil {
			if err := check(d); err != nil {
				return err
			}
		}
		i := slices.IndexFunc(d.Accounts, func(a DatabaseAccount) bool { return a.Name == account })
		if i < 0 {
			return fmt.Errorf("%w: %s has no account %q", ErrBadDatabase, name, account)
		}
		had := len(d.Accounts[i].Sealed) > 0
		var login DatabaseLogin
		if had {
			var err error
			if login, err = openDatabaseLogin(k, d, d.Accounts[i]); err != nil && (c.User == nil || c.Password == nil) {
				return err
			}
		}
		if c.User != nil {
			login.User = *c.User
		}
		if c.Password != nil {
			login.Password = *c.Password
		}
		if login.User == "" {
			return fmt.Errorf("%w: give the database's user name for account %s", ErrBadDatabase, account)
		}
		plain, _ := json.Marshal(login) //nolint:gosec // sealed at once, below: never stored or shown in the clear
		defer clear(plain)
		sealed, err := secrets.SealValue(k.aead, plain, databaseLoginContext(d, account))
		if err != nil {
			return err
		}
		if d.Accounts[i].Sealed = sealed; c.User != nil || c.Password != nil { // else it is as it was
			d.Accounts[i].Set, d.Accounts[i].SetBy, d.Accounts[i].Link = s.now().UTC(), c.By, c.Link
		}
		if err := putDatabase(tx, d); err != nil {
			return err
		}
		out = d
		if record == nil {
			return nil
		}
		return s.appendRecords(raw, record(had))
	})
	return out, err
}

// DeleteDatabaseLogin forgets the login kept for the database's account, with the audit entry record
// gives, and reports whether one was kept.
func (s *Store) DeleteDatabaseLogin(name, account string, check func(Database) error, record func() []AuditEntry) (Database, bool, error) {
	var out Database
	found := false
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		d, ok := getDatabase(tx, name)
		if !ok {
			return fmt.Errorf("%w: no database %q", ErrNotFound, name)
		}
		if check != nil {
			if err := check(d); err != nil {
				return err
			}
		}
		i := slices.IndexFunc(d.Accounts, func(a DatabaseAccount) bool { return a.Name == account })
		if i < 0 {
			return fmt.Errorf("%w: %s has no account %q", ErrBadDatabase, name, account)
		}
		out = d
		if found = len(d.Accounts[i].Sealed) > 0; !found {
			return nil
		}
		d.Accounts[i].forget()
		if err := putDatabase(tx, d); err != nil {
			return err
		}
		out = d
		if record == nil {
			return nil
		}
		return s.appendRecords(raw, record())
	})
	return out, found, err
}

// UnlinkDatabaseLogin takes the mark link off the login kept for the database's account, if it still has it; the
// login stays, as a typed one. It reports whether a login is kept.
func (s *Store) UnlinkDatabaseLogin(name, account, link string) (bool, error) {
	found := false
	err := s.db.Update(func(tx kv.Tx) error {
		d, ok := getDatabase(tx, name)
		i := slices.IndexFunc(d.Accounts, func(a DatabaseAccount) bool { return a.Name == account })
		if found = ok && i >= 0 && len(d.Accounts[i].Sealed) > 0; !found || link == "" || d.Accounts[i].Link != link {
			return nil
		}
		d.Accounts[i].Link = ""
		return putDatabase(tx, d)
	})
	return found, err
}

// OpenDatabaseLogin is the login kept for the database's account, for Beacon to sign in with, and the
// database as it is now; false when the database or the account keeps none. A login that cannot be
// opened is an error (ErrDatabaseLoginDamaged), never a login of none.
func (s *Store) OpenDatabaseLogin(name, account string) (Database, DatabaseLogin, bool, error) {
	d, ok := s.Database(name)
	if !ok {
		return Database{}, DatabaseLogin{}, false, nil
	}
	a, ok := d.Account(account)
	if !ok || len(a.Sealed) == 0 {
		return d, DatabaseLogin{}, false, nil
	}
	k := s.machineLogins.Load()
	if k == nil {
		return d, DatabaseLogin{}, true, ErrDatabaseLoginUnavailable
	}
	l, err := openDatabaseLogin(k, d, a)
	return d, l, true, err
}

func openDatabaseLogin(k *machineLoginKey, d Database, a DatabaseAccount) (DatabaseLogin, error) {
	plain, err := secrets.UnsealValue(k.aead, a.Sealed, databaseLoginContext(d, a.Name))
	if err != nil {
		return DatabaseLogin{}, ErrDatabaseLoginDamaged
	}
	defer clear(plain)
	var l DatabaseLogin
	if json.Unmarshal(plain, &l) != nil {
		return DatabaseLogin{}, ErrDatabaseLoginDamaged
	}
	return l, nil
}

// dropGroupFromDatabases takes a machine group that is going out of every database in it.
func dropGroupFromDatabases(tx kv.Tx, id string) error {
	for _, d := range databases(tx) {
		if !slices.Contains(d.Groups, id) {
			continue
		}
		d.Groups = slices.DeleteFunc(d.Groups, func(g string) bool { return g == id })
		if err := putDatabase(tx, d); err != nil {
			return err
		}
	}
	return nil
}

// DatabaseSummary says a database in a line for the audit log, without any login.
func DatabaseSummary(d Database) string {
	parts := []string{d.Engine + " at " + d.Address}
	if d.Via != "" {
		parts = append(parts, "through "+d.Via)
	}
	parts = append(parts, "TLS "+d.TLS)
	if d.CA != "" {
		parts = append(parts, "own CA")
	}
	if d.TLSServerName != "" {
		parts = append(parts, "TLS name "+d.TLSServerName)
	}
	if d.Default != "" {
		parts = append(parts, "database "+d.Default)
	}
	if d.AuthSource != "" {
		parts = append(parts, "auth source "+d.AuthSource)
	}
	parts = append(parts, "accounts "+strings.Join(d.AccountNames(), ","))
	if len(d.Groups) > 0 {
		parts = append(parts, "groups "+strings.Join(d.Groups, ","))
	}
	if len(d.Labels) > 0 {
		parts = append(parts, "labels "+labelText(d.Labels))
	}
	if d.Critical {
		parts = append(parts, "critical")
	}
	return strings.Join(parts, "; ")
}

// databaseChange says what changed between two records of a database, without any login.
func databaseChange(a, b Database) string {
	var parts []string
	if a.Address != b.Address {
		parts = append(parts, "address "+a.Address+" -> "+b.Address)
	}
	if a.Via != b.Via {
		parts = append(parts, "through "+orNone(a.Via)+" -> "+orNone(b.Via))
	}
	if a.TLS != b.TLS || a.CA != b.CA || a.TLSServerName != b.TLSServerName {
		parts = append(parts, "TLS "+b.TLS)
	}
	if !sameRoute(a, b) && slices.ContainsFunc(a.Accounts, func(x DatabaseAccount) bool { return len(x.Sealed) > 0 }) {
		parts = append(parts, "kept logins forgotten (the route changed)")
	}
	if a.Default != b.Default {
		parts = append(parts, "database "+orNone(b.Default))
	}
	if a.AuthSource != b.AuthSource {
		parts = append(parts, "auth source "+orNone(b.AuthSource))
	}
	if !slices.Equal(a.AccountNames(), b.AccountNames()) {
		parts = append(parts, "accounts "+strings.Join(b.AccountNames(), ","))
	}
	if !slices.Equal(a.Groups, b.Groups) {
		parts = append(parts, "groups "+strings.Join(b.Groups, ","))
	}
	if !maps.Equal(a.Labels, b.Labels) {
		parts = append(parts, "labels "+labelText(b.Labels))
	}
	if a.Critical != b.Critical {
		parts = append(parts, fmt.Sprintf("critical %t", b.Critical))
	}
	if a.Note != b.Note {
		parts = append(parts, "note")
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, "; ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// ---- who reaches a database

// SelectsDatabase reports whether the rule selects database d, as SelectsCluster does a cluster: by
// name, every database, by machine group (and the groups under it) and by label.
func (r AccessRule) SelectsDatabase(d Database, f MachineFacts) bool {
	if r.Databases.All || slices.Contains(r.Databases.Names, d.Name) {
		return true
	}
	for _, g := range r.Databases.Groups {
		for _, x := range f.Descendants[g] {
			if slices.Contains(d.Groups, x) {
				return true
			}
		}
	}
	for _, l := range r.Databases.Labels {
		if d.HasLabel(l.Key, l.Value) {
			return true
		}
	}
	return false
}

// AllowsDatabaseAccount reports whether the rule lets its subjects use d as account ("": any of its
// accounts).
func (r AccessRule) AllowsDatabaseAccount(d Database, account string) bool {
	if account == "" {
		return len(r.DatabaseAccounts) == 0 || slices.ContainsFunc(r.DatabaseAccounts, d.HasAccount)
	}
	return d.HasAccount(account) && (len(r.DatabaseAccounts) == 0 || slices.Contains(r.DatabaseAccounts, account))
}

// allowsDatabase reports whether the layer gives its principal database d as account ("": any).
func (l accessLayer) allowsDatabase(d Database, account string, f MachineFacts, now time.Time) bool {
	if l.every {
		return account == "" || d.HasAccount(account)
	}
	for _, r := range l.rules {
		if r.Live(now) && r.SelectsDatabase(d, f) && r.AllowsDatabaseAccount(d, account) {
			return true
		}
	}
	return false
}

// selectsDatabases reports whether the layer may give its principal any database: an owner's, or a live
// rule that selects databases.
func (l accessLayer) selectsDatabases(now time.Time) bool {
	if l.every {
		return true
	}
	return slices.ContainsFunc(l.rules, func(r AccessRule) bool { return r.Live(now) && !r.Databases.Empty() })
}

// CoversDatabase reports whether every layer of the principal has a live rule that gives it database d
// as some account (an owner's layer gives every database), whatever its scopes: what it may see of the
// database's record. An OAuth sign-in whose consent named machines rather than all of them covers none,
// and so does a principal without layers (a machine's token).
func (p Principal) CoversDatabase(d Database) bool {
	return p.coversDatabaseAs(d, "")
}

func (p Principal) coversDatabaseAs(d Database, account string) bool {
	if len(p.layers) == 0 || p.namedCeiling {
		return false
	}
	for _, l := range p.layers {
		if !l.allowsDatabase(d, account, p.facts, p.at) {
			return false
		}
	}
	return true
}

// UsesDatabase reports whether the principal may use database d as account now, through the SSH channel,
// run_command and the console: it holds machines:ssh and every layer allows the account.
func (p Principal) UsesDatabase(d Database, account string) bool {
	return account != "" && p.Has("machines:ssh") && p.coversDatabaseAs(d, account)
}

// DatabaseAccounts lists the accounts of d the principal may use now, in the database's order.
func (p Principal) DatabaseAccounts(d Database) []string {
	out := []string{}
	for _, a := range d.Accounts {
		if p.UsesDatabase(d, a.Name) {
			out = append(out, a.Name)
		}
	}
	return out
}

// DatabasesCovered are the databases p covers (CoversDatabase) by name, each with when it was added: for
// showing what it may see, which begins there.
func (s *Store) DatabasesCovered(p Principal) map[string]time.Time {
	out := map[string]time.Time{}
	for _, d := range s.Databases() {
		if p.CoversDatabase(d) {
			out[d.Name] = d.Added
		}
	}
	return out
}
