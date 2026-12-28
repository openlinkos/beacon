package sshgate

// Databases Beacon keeps the logins of (store/databases.go). People and agents use a PostgreSQL, MySQL,
// SQL Server, MongoDB or Redis database through Beacon without ever holding its password: Beacon keeps the login sealed, signs in to
// the server with it for whoever comes, and records each connection as a session and each statement as
// a command record of kind sql (a statement, or MongoDB's and Redis's commands), with its row count,
// documents or reply, or its error, and how long it took. Because Beacon makes
// the connection to the server itself, it reads every statement even when the server requires TLS: the
// TLS is Beacon's.
//
// There are three ways in, each recorded the same way:
//
//   - the caller's own client (psql, mysql, sqlcmd, mongosh, redis-cli, a driver) through the SSH
//     channel: ssh -L to the database's name on the caller's own connection (signed in as themselves,
//     as for the menu). Beacon answers the client's sign-in itself, without a password, since the SSH
//     identity is the authentication; the client's user names the account (dbproxy.go; dbsqlserver.go,
//     dbmongo.go and dbredis.go for the engines without a handshake of the same shape);
//   - run_command with a database (MCP) and POST /api/v1/databases/{name}/run (REST, the console's SQL
//     page): one statement, run on a connection of its own, its result returned as columns and rows
//     (dbrun.go);
//
// A database is reached from Beacon's host, or through a machine on record, as a machine behind a
// gateway is (gateway.go): Beacon signs in to that machine with a certificate for its default account
// that forwards ports and nothing else, and asks it for a channel to the database's address.
//
// Nothing here filters or approves a statement: a read-only account is a different login, which an
// administrator keeps. The brakes are those of every session: the pause switch, ending a session, and
// who access rules let use which databases, as which accounts.

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// KindDatabase is the kind of a session on a database Beacon keeps the login of: one connection.
const KindDatabase = "database"

// Errors of databases, wrapped with details.
var (
	ErrNoDatabase          = errors.New("no such database")
	ErrDatabaseExists      = errors.New("a database with this name exists")
	ErrDatabaseChanged     = errors.New("the database changed since it was read")
	ErrDatabaseUnreachable = errors.New("the database cannot be reached")
	// ErrDatabaseSignIn is a server that refused the login Beacon keeps for the account.
	ErrDatabaseSignIn = errors.New("Beacon could not sign in to the database") //nolint:staticcheck // Beacon is a name
	// ErrNoDatabaseLogin is an account Beacon keeps no login for yet: who may change the database sets one.
	ErrNoDatabaseLogin = errors.New("Beacon keeps no login for the database's account") //nolint:staticcheck // Beacon is a name
)

// DatabaseView is a database as the API, MCP and the console show it: never a login, only whether each
// account keeps one. Use says whether the caller may use it now, as one of the accounts whose Use is
// set; Forward is the ssh command that forwards a local port to it for the caller's own client.
type DatabaseView struct {
	Name          string                `json:"name"`
	Engine        string                `json:"engine"`
	Address       string                `json:"address"`
	Via           string                `json:"via,omitempty"`
	Destination   string                `json:"destination"` // where its accounts' logins are sent, for who links one to a vault item
	TLS           string                `json:"tls"`
	CA            string                `json:"ca,omitempty"`
	TLSServerName string                `json:"tls_server_name,omitempty"`
	Default       string                `json:"default_database,omitempty"`
	AuthSource    string                `json:"auth_source,omitempty"`
	Accounts      []DatabaseAccountView `json:"accounts"`
	Labels        map[string]string     `json:"labels,omitempty"`
	Groups        []string              `json:"groups,omitempty"`
	Critical      bool                  `json:"critical,omitempty"`
	Note          string                `json:"note,omitempty"`
	Use           bool                  `json:"use"`
	Forward       string                `json:"forward,omitempty"`
	Version       int64                 `json:"version"`
	Added         time.Time             `json:"added"`
	AddedBy       string                `json:"added_by,omitempty"`
	Updated       time.Time             `json:"updated,omitzero"`
	UpdatedBy     string                `json:"updated_by,omitempty"`
}

// DatabaseAccountView is one account of a database: whether Beacon keeps a login for it (never the
// login), when and by whom it was set, and whether the caller may use it. Link says that the login comes from
// a vault item, and whether it has the item's value.
type DatabaseAccountView struct {
	Name     string          `json:"name"`
	Note     string          `json:"note,omitempty"`
	LoginSet bool            `json:"login_set"`
	SetAt    time.Time       `json:"login_set_at,omitzero"`
	SetBy    string          `json:"login_set_by,omitempty"`
	Link     *vault.LinkView `json:"link,omitempty"`
	Use      bool            `json:"use"`
}

// localPort is the local port the ssh command a view gives forwards for an engine.
func localPort(engine string) string {
	switch engine {
	case store.DatabaseMySQL:
		return "13306"
	case store.DatabaseSQLServer:
		return "11433"
	case store.DatabaseMongoDB:
		return "17017"
	case store.DatabaseRedis:
		return "16379"
	}
	return "15432"
}

// ownName is the name who signs in to the channel as itself (the menu's target): a person's user name,
// an agent's or a token's name.
func ownName(who Actor) string {
	_, name, _ := strings.Cut(who.Key, ":")
	return name
}

// forwardCommand is the ssh command that forwards a local port to database d on who's own connection.
func (g *Gate) forwardCommand(who Actor, d store.Database) string {
	host, port, err := net.SplitHostPort(g.PublicAddress())
	name := ownName(who)
	if err != nil || host == "" || name == "" {
		return ""
	}
	lp := localPort(d.Engine)
	return fmt.Sprintf("ssh -N -o HostKeyAlias=beacon -L %s:%s:%s -p %s %s@%s", lp, d.Name, store.DatabasePort(d.Engine), port, name, host)
}

func (g *Gate) databaseView(who Actor, p store.Principal, known bool, d store.Database, links linkViews) DatabaseView {
	v := DatabaseView{Name: d.Name, Engine: d.Engine, Address: d.Address, Via: d.Via, Destination: loginGoes(d.Address, d.Via), TLS: d.TLS, CA: d.CA, TLSServerName: d.TLSServerName,
		Default: d.Default, AuthSource: d.AuthSource, Accounts: []DatabaseAccountView{}, Labels: d.Labels, Groups: d.Groups, Critical: d.Critical, Note: d.Note,
		Version: d.Version, Added: d.Added, AddedBy: d.AddedBy, Updated: d.Updated, UpdatedBy: d.UpdatedBy}
	for _, a := range d.Accounts {
		use := known && p.UsesDatabase(d, a.Name)
		v.Use = v.Use || use
		of := DatabaseAccountView{Name: a.Name, Note: a.Note, LoginSet: len(a.Sealed) > 0, SetAt: a.Set, SetBy: a.SetBy, Use: use, Link: links(placeID(d.Name, a.Name), a.Link)}
		if !cli(who) && !vault.ShowsWho(p, a.Link, of.Link) {
			of.SetAt, of.SetBy = time.Time{}, ""
		}
		v.Accounts = append(v.Accounts, of)
	}
	if v.Use {
		v.Forward = g.forwardCommand(who, d)
	}
	return v
}

// dbManager reports whether p may manage databases, for what it is shown: machines:write with access to
// all machines, as for machines and clusters.
func dbManager(p store.Principal) bool { return p.Has("machines:write") && p.IsAll() }

// Databases lists the databases who may see: every one for whoever may manage them (or an owner), else
// those its access rules give it.
func (g *Gate) Databases(who Actor) ([]DatabaseView, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	p, ok := g.livePrincipal(who)
	out := []DatabaseView{}
	links := g.linksFor(who, PlaceDatabase)
	for _, d := range g.d.Store.Databases() {
		if cli(who) || ok && (p.CoversDatabase(d) || dbManager(p) || p.Owner()) {
			out = append(out, g.databaseView(who, p, ok, d, links))
		}
	}
	return out, nil
}

// Database returns database name as who may see it; ErrNoDatabase when it does not exist or who may not
// see it.
func (g *Gate) Database(who Actor, name string) (DatabaseView, error) {
	if g == nil {
		return DatabaseView{}, ErrDisabled
	}
	d, ok := g.d.Store.Database(name)
	p, known := g.livePrincipal(who)
	sees := cli(who) || known && (p.CoversDatabase(d) || dbManager(p) || p.Owner())
	if !ok || !sees {
		return DatabaseView{}, fmt.Errorf("%w called %q%s", ErrNoDatabase, name, p.RequestHint())
	}
	return g.databaseView(who, p, known, d, g.linksFor(who, PlaceDatabase)), nil
}

// livePrincipal resolves who afresh, with a credential that still works.
func (g *Gate) livePrincipal(who Actor) (store.Principal, bool) {
	p, ok := g.principal(who)
	if !ok || who.Cred != "" && !g.d.Store.CredentialLive(who.Cred, p) {
		return store.Principal{}, false
	}
	return p, true
}

// mayManageDatabase reports whether who may add, change or remove a database, critical before or after
// the change (or reached through a critical machine), as machines and clusters are changed: beacon on the
// host; or a principal with machines:write and access to all machines, who administers for a critical one.
func (g *Gate) mayManageDatabase(who Actor, critical bool) error {
	if cli(who) {
		return nil
	}
	p, ok := g.livePrincipal(who)
	switch {
	case !ok || !p.Has("machines:write"):
		return fmt.Errorf("%w: changing databases requires the machines:write scope%s", ErrForbidden, p.RequestHint())
	case !p.IsAll():
		return fmt.Errorf("%w: changing databases requires access to all machines, as changing machines does%s", ErrForbidden, p.RequestHint())
	case critical && !p.Administers():
		return fmt.Errorf("%w: only an owner, their agent with the owner role, or beacon on the host, marks a database critical, changes a critical one or reaches one through a critical machine%s", ErrForbidden, p.RequestHint())
	}
	return nil
}

// criticalVia reports whether d is reached through a critical machine.
func (g *Gate) criticalVia(d *store.Database) bool {
	if d == nil || d.Via == "" {
		return false
	}
	m, ok := g.d.Store.Machine(d.Via)
	return ok && m.Critical
}

// DatabaseInput adds a database: its engine and address, the machine it is reached through (none:
// Beacon's host), how TLS to it is checked, its default database (for Redis, a number), MongoDB's auth
// source (the database its users are defined in; none: admin), its accounts (each a name and a note:
// logins are kept apart, with SetDatabaseLogin), labels, machine groups, the critical mark and a note.
// Replace adds it again in place of one of the same name: a new registration, without its logins.
type DatabaseInput struct {
	Name          string                 `json:"name"`
	Engine        string                 `json:"engine"`
	Address       string                 `json:"address"`
	Via           string                 `json:"via,omitempty"`
	TLS           string                 `json:"tls,omitempty"`
	CA            string                 `json:"ca,omitempty"`
	TLSServerName string                 `json:"tls_server_name,omitempty"`
	Default       string                 `json:"default_database,omitempty"`
	AuthSource    string                 `json:"auth_source,omitempty"`
	Accounts      []store.MachineAccount `json:"accounts"`
	Labels        map[string]string      `json:"labels,omitempty"`
	Groups        []string               `json:"groups,omitempty"`
	Critical      bool                   `json:"critical,omitempty"`
	Note          string                 `json:"note,omitempty"`
	Replace       bool                   `json:"replace,omitempty"`
}

// DatabaseUpdate changes a database: what is given changes, the rest stays. A change of the address,
// the machine it is reached through or its TLS forgets every login it keeps (store.UpdateDatabase).
type DatabaseUpdate struct {
	Address       *string                 `json:"address,omitempty"`
	Via           *string                 `json:"via,omitempty"`
	TLS           *string                 `json:"tls,omitempty"`
	CA            *string                 `json:"ca,omitempty"`
	TLSServerName *string                 `json:"tls_server_name,omitempty"`
	Default       *string                 `json:"default_database,omitempty"`
	AuthSource    *string                 `json:"auth_source,omitempty"`
	Accounts      *[]store.MachineAccount `json:"accounts,omitempty"`
	Labels        *map[string]string      `json:"labels,omitempty"`
	Groups        *[]string               `json:"groups,omitempty"`
	Critical      *bool                   `json:"critical,omitempty"`
	Note          *string                 `json:"note,omitempty"`
	IfVersion     int64                   `json:"if_version,omitempty"`
}

func dbAccounts(in []store.MachineAccount) []store.DatabaseAccount {
	out := make([]store.DatabaseAccount, 0, len(in))
	for _, a := range in {
		out = append(out, store.DatabaseAccount{Name: strings.TrimSpace(a.Name), Note: a.Note})
	}
	return out
}

// checkDatabaseTLS checks the TLS settings given: a CA bundle holds PEM certificates.
func checkDatabaseTLS(ca string) error {
	if strings.TrimSpace(ca) == "" {
		return nil
	}
	if !x509.NewCertPool().AppendCertsFromPEM([]byte(ca)) {
		return fmt.Errorf("%w: the CA bundle holds no PEM certificate", ErrBadInput)
	}
	return nil
}

// localDatabase refuses a database reached from Beacon's own host at this host's own address or link,
// unless beacon on the host gave it (local).
func (g *Gate) localDatabase(d store.Database, local bool) error {
	if d.Via != "" || local || g.d.LocalMachines {
		return nil
	}
	if host, _, err := net.SplitHostPort(d.Address); err == nil && LocalHost(host) {
		return fmt.Errorf("%w: %s is this host's own address or link; only beacon on the host adds a database there, or reach it through the machine it runs on", ErrForbidden, d.Address)
	}
	return nil
}

// dbStoreError gives the store's errors the channel's.
func dbStoreError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNoDatabase, err)
	case errors.Is(err, store.ErrExists):
		return fmt.Errorf("%w: %w", ErrDatabaseExists, err)
	case errors.Is(err, store.ErrConflict):
		return ErrDatabaseChanged
	case errors.Is(err, store.ErrBadDatabase):
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return err
}

// AddDatabase adds a database for who.
func (g *Gate) AddDatabase(ctx context.Context, who Actor, in DatabaseInput) (DatabaseView, error) {
	if g == nil {
		return DatabaseView{}, ErrDisabled
	}
	addr, err := store.DatabaseAddress(in.Engine, in.Address)
	if err != nil {
		return DatabaseView{}, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	if err := checkDatabaseTLS(in.CA); err != nil {
		return DatabaseView{}, err
	}
	d := store.Database{Name: strings.TrimSpace(in.Name), Engine: in.Engine, Address: addr, Via: strings.TrimSpace(in.Via), TLS: in.TLS,
		CA: strings.TrimSpace(in.CA), TLSServerName: in.TLSServerName, Default: in.Default, AuthSource: in.AuthSource, Accounts: dbAccounts(in.Accounts),
		Labels: in.Labels, Groups: in.Groups, Critical: in.Critical, Note: in.Note, Local: cli(who)}
	if err := g.localDatabase(d, cli(who)); err != nil {
		return DatabaseView{}, err
	}
	defer g.endLinks(ctx, who)()
	_, after, err := g.d.Store.AddDatabase(d, in.Replace, who.Name, who.Via, func(before, after *store.Database) error {
		return g.mayManageDatabase(who, after.Critical || before != nil && before.Critical || g.criticalVia(after))
	}, store.Cause{Run: who.Run, Reason: who.Reason})
	if err != nil {
		return DatabaseView{}, dbStoreError(err)
	}
	g.Recheck() // what was open on a database replaced closes
	g.post(ctx, i18n.T(g.lang(), "%s added database %s (%s at %s)", who.Name, after.Name, after.Engine, after.Address))
	p, ok := g.livePrincipal(who)
	return g.databaseView(who, p, ok, after, g.linksFor(who, PlaceDatabase)), nil
}

// UpdateDatabase changes database name for who.
func (g *Gate) UpdateDatabase(ctx context.Context, who Actor, name string, in DatabaseUpdate) (DatabaseView, error) {
	if g == nil {
		return DatabaseView{}, ErrDisabled
	}
	if in.CA != nil {
		if err := checkDatabaseTLS(*in.CA); err != nil {
			return DatabaseView{}, err
		}
	}
	defer g.endLinks(ctx, who)()
	before, after, err := g.d.Store.UpdateDatabase(name, in.IfVersion, who.Name, who.Via, func(d *store.Database) error {
		was := *d
		if in.Address != nil {
			addr, err := store.DatabaseAddress(d.Engine, *in.Address)
			if err != nil {
				return err
			}
			d.Address = addr
		}
		if in.Via != nil {
			d.Via = strings.TrimSpace(*in.Via)
		}
		if d.Address != was.Address || d.Via != was.Via { // a new place: who gave it says whether it may be this host's own
			d.Local = cli(who)
			if err := g.localDatabase(*d, cli(who)); err != nil {
				return err
			}
		}
		if in.TLS != nil {
			d.TLS = *in.TLS
			if d.TLS != store.DatabaseTLSVerify && in.CA == nil {
				d.CA = ""
			}
		}
		if in.CA != nil {
			d.CA = strings.TrimSpace(*in.CA)
		}
		if in.TLSServerName != nil {
			d.TLSServerName = *in.TLSServerName
		}
		if in.Default != nil {
			d.Default = *in.Default
		}
		if in.AuthSource != nil {
			d.AuthSource = *in.AuthSource
		}
		if in.Accounts != nil {
			d.Accounts = dbAccounts(*in.Accounts)
		}
		if in.Labels != nil {
			d.Labels = *in.Labels
		}
		if in.Groups != nil {
			d.Groups = *in.Groups
		}
		if in.Critical != nil {
			d.Critical = *in.Critical
		}
		if in.Note != nil {
			d.Note = *in.Note
		}
		return nil
	}, func(before, after *store.Database) error {
		if err := g.mayManageDatabase(who, before.Critical || after.Critical || g.criticalVia(after) && after.Via != before.Via); err != nil {
			return err
		}
		return g.mayMove(who, func(r store.Reach) error { return r.MovesDatabase(*before, *after) })
	}, store.Cause{Run: who.Run, Reason: who.Reason})
	if err != nil {
		return DatabaseView{}, dbStoreError(err)
	}
	g.Recheck() // those who reached it through its groups, labels or accounts may not now; a new route closes what was open
	var what []string
	if before.Address != after.Address || before.Via != after.Via || before.TLS != after.TLS || before.CA != after.CA || before.TLSServerName != after.TLSServerName {
		what = append(what, "route")
	}
	if !slices.Equal(before.AccountNames(), after.AccountNames()) {
		what = append(what, "accounts")
	}
	if len(what) > 0 {
		g.post(ctx, i18n.T(g.lang(), "%s changed database %s: %s", who.Name, name, strings.Join(what, ", ")))
	}
	p, ok := g.livePrincipal(who)
	return g.databaseView(who, p, ok, after, g.linksFor(who, PlaceDatabase)), nil
}

// RemoveDatabase removes database name for who: its logins go, and what is open on it closes.
func (g *Gate) RemoveDatabase(ctx context.Context, who Actor, name string) error {
	if g == nil {
		return ErrDisabled
	}
	defer g.endLinks(ctx, who)()
	_, err := g.d.Store.DeleteDatabase(name, who.Name, who.Via, func(before, _ *store.Database) error {
		return g.mayManageDatabase(who, before.Critical)
	}, store.Cause{Run: who.Run, Reason: who.Reason})
	if err != nil {
		return dbStoreError(err)
	}
	g.Recheck()
	g.post(ctx, i18n.T(g.lang(), "%s removed database %s", who.Name, name))
	return nil
}

// DatabaseLoginInput is the login Beacon keeps for a database's account: the server's user name and its
// password, either left out to keep the one kept; or in their place the vault item they come from.
type DatabaseLoginInput struct {
	User     *string `json:"user,omitempty"`
	Password *string `json:"password,omitempty"`
	vault.FromItem
	// IfVersion is the version the database was read at, if it matters: it says how the server is checked too.
	IfVersion int64 `json:"if_version,omitempty"`
}

// mayKeepDatabaseLogin reports whether who may give Beacon a database's login: a person or an agent who may
// change the database, or beacon on the host, as for a Telnet device's login. Nobody reads it back.
func (g *Gate) mayKeepDatabaseLogin(who Actor, d store.Database) error {
	if !g.givesLogins(who) {
		return fmt.Errorf("%w: a token of its own does not give Beacon a database's login", ErrForbidden)
	}
	return g.mayManageDatabase(who, d.Critical || g.criticalVia(&d))
}

// checkDatabaseLogin reads a user name and a password as given, or nil: each at most 1024 bytes of valid
// UTF-8, without a NUL, which neither protocol carries.
func checkDatabaseLogin(user, password *string) error {
	for _, f := range []struct {
		name string
		v    *string
	}{{"user", user}, {"password", password}} {
		if v := f.v; v != nil && (len(*v) > 1024 || !utf8.ValidString(*v) || strings.ContainsRune(*v, 0) || f.name == "user" && strings.ContainsFunc(*v, unicode.IsControl)) {
			return fmt.Errorf("%w: %s is at most 1024 bytes of text, without control characters in a user name", ErrBadInput, f.name)
		}
	}
	return nil
}

// SetDatabaseLogin keeps the login Beacon signs in to database name's account with, or changes the one
// kept, or has it come from a vault item. The audit log and the chat say that it was set, and by whom: never
// the login.
func (g *Gate) SetDatabaseLogin(ctx context.Context, who Actor, name, account string, in DatabaseLoginInput) (DatabaseView, error) {
	if g == nil {
		return DatabaseView{}, ErrDisabled
	}
	var d store.Database
	var err error
	if in.Set() {
		d, err = g.linkDatabaseLogin(ctx, who, name, account, in)
	} else {
		after := g.endLinks(ctx, who)
		d, err = g.keepDatabaseLogin(ctx, who, name, account, store.DatabaseLoginChange{User: in.User, Password: in.Password, By: who.Name}, in.IfVersion, nil)
		after()
		if err == nil && !store.Rehearsing(ctx) { // the vault tells the chat of a link
			g.post(ctx, i18n.T(g.lang(), "%s set the login Beacon keeps for account %s of database %s", who.Name, account, name))
		}
	}
	if err != nil {
		return DatabaseView{}, err
	}
	g.Recheck()
	p, ok := g.livePrincipal(who)
	return g.databaseView(who, p, ok, d, g.linksFor(who, PlaceDatabase)), nil
}

// loginOf is database name, when who may give Beacon its account's login and it is at version (0: any).
func (g *Gate) loginOf(who Actor, name, account string, version int64) (store.Database, error) {
	d, ok := g.d.Store.Database(name)
	if !ok {
		return d, fmt.Errorf("%w called %q", ErrNoDatabase, name)
	}
	if err := g.mayKeepDatabaseLogin(who, d); err != nil {
		return d, err
	}
	if !d.HasAccount(account) {
		return d, fmt.Errorf("%w: %s has no account %q", ErrBadInput, name, account)
	}
	return d, atVersion(d, version)
}

// atVersion refuses a change for who read d at another version than it has.
func atVersion(d store.Database, version int64) error {
	if version != 0 && version != d.Version {
		return ErrDatabaseChanged
	}
	return nil
}

// linkDatabaseLogin has the login of database name's account come from the vault item in names.
func (g *Gate) linkDatabaseLogin(ctx context.Context, who Actor, name, account string, in DatabaseLoginInput) (store.Database, error) {
	if err := checkFrom(who, in.FromItem, in.User, in.Password); err != nil {
		return store.Database{}, err
	}
	d, err := g.loginOf(who, name, account, in.IfVersion) // before the vault is asked for anything
	if err != nil {
		return d, err
	}
	at := func(d store.Database) vault.At { a, _ := d.Account(account); return databaseAt(d, a) }
	err = g.linkFrom(ctx, who, PlaceDatabase, name, account, in.FromItem, func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
		var err error
		d, err = g.keepDatabaseLogin(ctx, who, name, account, databaseChange(v), in.IfVersion, func(now store.Database) error { return v.Fits(at(now)) })
		return at(d), err
	})
	return d, err
}

// keepDatabaseLogin stores c as the login of database name's account, for who, while it is at version (0: any), with
// its audit entry. fits, when given, is asked in the transaction and may refuse it.
func (g *Gate) keepDatabaseLogin(ctx context.Context, who Actor, name, account string, c store.DatabaseLoginChange, version int64, fits func(store.Database) error) (store.Database, error) {
	if err := checkDatabaseLogin(c.User, c.Password); err != nil {
		return store.Database{}, err
	}
	if store.Rehearsing(ctx) {
		return g.loginOf(who, name, account, version)
	}
	d, err := g.d.Store.PutDatabaseLogin(name, account, c,
		func(d store.Database) error {
			if err := g.mayKeepDatabaseLogin(who, d); err != nil {
				return err
			}
			if err := atVersion(d, version); err != nil || fits == nil {
				return err
			}
			return fits(d)
		},
		func(had bool) []store.AuditEntry {
			what := "kept a login"
			if c.Link != "" {
				what = loginLinked
			} else if had {
				var parts []string
				if c.User != nil {
					parts = append(parts, "user name changed")
				}
				if c.Password != nil {
					parts = append(parts, "password changed")
				}
				what = strings.Join(parts, "; ")
				if what == "" {
					what = "kept as it was"
				}
			}
			return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "database_login_set", Target: store.DatabaseTarget(name),
				Detail: "account " + account + ": " + what}}
		})
	if err != nil {
		return store.Database{}, dbStoreError(err)
	}
	return d, nil
}

// ClearDatabaseLogin forgets the login Beacon keeps for database name's account.
func (g *Gate) ClearDatabaseLogin(ctx context.Context, who Actor, name, account string) (DatabaseView, error) {
	if g == nil {
		return DatabaseView{}, ErrDisabled
	}
	defer g.endLinks(ctx, who)()
	d, found, err := g.d.Store.DeleteDatabaseLogin(name, account, func(d store.Database) error { return g.mayKeepDatabaseLogin(who, d) },
		func() []store.AuditEntry {
			return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "database_login_clear", Target: store.DatabaseTarget(name),
				Detail: "account " + account}}
		})
	if err != nil {
		return DatabaseView{}, dbStoreError(err)
	}
	if found {
		g.post(ctx, i18n.T(g.lang(), "%s cleared the login Beacon kept for account %s of database %s", who.Name, account, name))
	}
	p, ok := g.livePrincipal(who)
	return g.databaseView(who, p, ok, d, g.linksFor(who, PlaceDatabase)), nil
}

// ---- reaching a database

// dbServer is how Beacon reaches d, for conn on behalf of who: directly, or through the machine d is
// reached through.
func (g *Gate) dbServer(d store.Database, who Actor, conn string) sqlwire.Server {
	return sqlwire.Server{Engine: d.Engine, Address: d.Address, TLS: d.TLS, CA: d.CA, ServerName: d.TLSServerName, AuthSource: d.AuthSource,
		Dial: func(ctx context.Context) (net.Conn, error) { return g.dialDatabase(ctx, d, who, conn) }}
}

// dialDatabase opens a connection to d's address: from Beacon's host (never this host's own address
// unless beacon on the host gave it), or through the machine it is reached through, as a gateway.
func (g *Gate) dialDatabase(ctx context.Context, d store.Database, who Actor, conn string) (net.Conn, error) {
	if d.Via == "" {
		if err := g.localDatabase(d, d.Local); err != nil {
			return nil, err
		}
		nc, err := g.d.Dial(ctx, "tcp", d.Address)
		if err != nil {
			return nil, fmt.Errorf("%w: %s at %s: %v", ErrDatabaseUnreachable, d.Name, d.Address, err) //nolint:errorlint // one wrapped error is enough
		}
		if !d.Local && !g.d.LocalMachines && ReachedLocal(nc) {
			_ = nc.Close()
			return nil, fmt.Errorf("%w: %s leads to this host's own address; only beacon on the host adds a database there", ErrForbidden, d.Address)
		}
		return nc, nil
	}
	m, ok := g.d.Store.Machine(d.Via)
	if !ok {
		return nil, fmt.Errorf("%w: %s is reached through %s, which is no longer a machine on record", ErrDatabaseUnreachable, d.Name, d.Via)
	}
	target := store.Machine{Name: store.DatabaseTarget(d.Name), Address: d.Address}
	gc, err := g.gatewayClient(ctx, m, target, who, conn, true)
	if err != nil {
		return nil, fmt.Errorf("%w: through %s: %w", ErrDatabaseUnreachable, d.Via, err)
	}
	nc, err := forwardThrough(ctx, gc, m, d.Address)
	if err != nil {
		_ = gc.Close()
		return nil, fmt.Errorf("%w: through %s: %w", ErrDatabaseUnreachable, d.Via, err)
	}
	return &viaConn{Conn: nc, gateway: gc}, nil
}

// dbAccount is the account of d who uses as asked: the one named, or, when none is named or the name is
// not one of d's accounts, the only one who may use. It says which accounts there are when it cannot
// tell.
func (g *Gate) dbAccount(who Actor, d store.Database, asked string) (string, error) {
	p, ok := g.livePrincipal(who)
	if !ok {
		return "", fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	}
	usable := p.DatabaseAccounts(d)
	switch {
	case d.HasAccount(asked) && slices.Contains(usable, asked):
		return asked, nil
	case d.HasAccount(asked):
		return "", fmt.Errorf("%w: no access rule lets %s use database %s as %s%s", ErrDenied, who.Name, d.Name, asked, p.RequestHint())
	case len(usable) == 1:
		return usable[0], nil
	case len(usable) == 0:
		return "", fmt.Errorf("%w: no access rule lets %s use database %s%s", ErrDenied, who.Name, d.Name, p.RequestHint())
	}
	return "", fmt.Errorf("%w: name the account to use database %s as: %s", ErrBadInput, d.Name, strings.Join(usable, ", "))
}

// dbLogin opens the login kept for d's account.
func (g *Gate) dbLogin(d store.Database, account string) (store.Database, store.DatabaseLogin, error) {
	cur, l, ok, err := g.d.Store.OpenDatabaseLogin(d.Name, account)
	switch {
	case err != nil:
		g.d.Log.Error("a database login could not be opened", "database", d.Name, "account", account, "err", err)
		return cur, store.DatabaseLogin{}, fmt.Errorf("%w: the login kept for %s of database %s cannot be opened; set it again", ErrNoDatabaseLogin, account, d.Name)
	case !ok:
		return cur, store.DatabaseLogin{}, fmt.Errorf("%w: %s of database %s; set it on the database's page", ErrNoDatabaseLogin, account, d.Name)
	case cur.Registration != d.Registration:
		return cur, store.DatabaseLogin{}, fmt.Errorf("%w: database %s was added again meanwhile", ErrDatabaseChanged, d.Name)
	}
	return cur, l, nil
}

// signInError says why Beacon could not reach or sign in to a database, as the channel's errors.
func signInError(d store.Database, err error) error {
	switch {
	case errors.Is(err, ErrDatabaseUnreachable), errors.Is(err, ErrForbidden):
		return err
	case errors.Is(err, sqlwire.ErrSignIn):
		return fmt.Errorf("%w %s with the login it keeps: %w", ErrDatabaseSignIn, d.Name, err)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: %s did not answer in time", ErrDatabaseUnreachable, d.Name)
	}
	return fmt.Errorf("%w: %s: %w", ErrDatabaseUnreachable, d.Name, err)
}
