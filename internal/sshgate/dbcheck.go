package sshgate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openlinkos/beacon/internal/sqlwire"
	"github.com/openlinkos/beacon/internal/store"
)

// Checking a database's login, as Check SSH checks a machine and Check a cluster: Beacon reaches the
// server the way a statement would (from its host, or through the machine the database is reached
// through, with the database's TLS settings), signs in as one account with the login it keeps, and says
// goodbye at once, running nothing. The answer says what it found; nothing of the login is in it, nor in
// the audit entries that record the check. It is how a person learns that a password just kept is wrong
// before anyone needs it.

const dbCheckTimeout = 10 * time.Second

// DatabaseCheckStatus is what checking a database's login found.
type DatabaseCheckStatus string

// What checking a database's login finds.
const (
	DatabaseCheckReady         DatabaseCheckStatus = "ready"          // signed in with the login kept
	DatabaseCheckNoLogin       DatabaseCheckStatus = "no_login"       // Beacon keeps no login for the account (or cannot open it)
	DatabaseCheckUnreachable   DatabaseCheckStatus = "unreachable"    // the server, or the machine on the way, could not be reached, or did not answer in time
	DatabaseCheckTLSFailed     DatabaseCheckStatus = "tls_failed"     // TLS as the database's settings ask for it failed
	DatabaseCheckLoginRefused  DatabaseCheckStatus = "login_refused"  // the server refused the login
	DatabaseCheckProtocolError DatabaseCheckStatus = "protocol_error" // something answered, but not as the engine speaks
	dbCheckInterrupted         DatabaseCheckStatus = "interrupted"    // audit only
)

// ErrDatabaseCheckUnavailable means Beacon could not record the check in the audit log, so it did not
// make it, or could not record what it found.
var ErrDatabaseCheckUnavailable = errors.New("could not audit the database check")

// DatabaseCheck is what checking an account of a database found: Status, the server's version when Beacon
// signed in, and Problem, in Beacon's words with the server's own message where it gave one, when it did
// not. Via and TLS are the route the check took.
type DatabaseCheck struct {
	ID        string              `json:"check_id"`
	Database  string              `json:"database"`
	Account   string              `json:"account"`
	Engine    string              `json:"engine"`
	Via       string              `json:"via,omitempty"`
	TLS       string              `json:"tls"`
	Status    DatabaseCheckStatus `json:"status"`
	Version   string              `json:"server_version,omitempty"`
	Problem   string              `json:"problem,omitempty"`
	Ms        int64               `json:"duration_ms"`
	CheckedAt time.Time           `json:"checked_at"`
}

// mayCheckDatabase reads database name afresh and says whether who may check its account: beacon on the
// host, whoever may use the database as the account, or whoever may manage databases (and so keeps their
// logins). It returns the database.
func (g *Gate) mayCheckDatabase(who Actor, name, account string) (store.Database, error) {
	d, ok := g.d.Store.Database(name)
	if cli(who) {
		if !ok {
			return store.Database{}, fmt.Errorf("%w called %q", ErrNoDatabase, name)
		}
	} else {
		p, known := g.livePrincipal(who)
		if !ok || !known || !p.CoversDatabase(d) && !dbManager(p) && !p.Owner() {
			return store.Database{}, fmt.Errorf("%w called %q%s", ErrNoDatabase, name, p.RequestHint())
		}
		if d.HasAccount(account) && !p.UsesDatabase(d, account) && !dbManager(p) && !p.Owner() {
			return store.Database{}, fmt.Errorf("%w: no access rule lets %s use database %s as %s, and checking it otherwise needs machines:write with access to all machines%s",
				ErrDenied, who.Name, d.Name, account, p.RequestHint())
		}
	}
	if !d.HasAccount(account) {
		return store.Database{}, fmt.Errorf("%w: database %s has no account %q", ErrBadInput, d.Name, account)
	}
	return d, nil
}

// sameRoute reports whether b is a as it was: the same registration, reached the same way.
func sameRoute(a, b store.Database) bool {
	return a.Registration == b.Registration && a.Address == b.Address && a.Via == b.Via && a.TLS == b.TLS && a.CA == b.CA &&
		a.TLSServerName == b.TLSServerName
}

// CheckDatabase signs in to database name as account with the login Beacon keeps, for who, and says what
// it found. The check is audited (database_check) before Beacon reaches the server and with what it
// found. The pause switch stops it, as it stops a statement.
func (g *Gate) CheckDatabase(ctx context.Context, who Actor, name, account string) (DatabaseCheck, error) {
	if g == nil {
		return DatabaseCheck{}, ErrDisabled
	}
	d, err := g.mayCheckDatabase(who, name, account)
	if err != nil {
		return DatabaseCheck{}, err
	}
	if err := g.KubeReady(); err != nil { // this instance holds the channel, and it is not paused
		return DatabaseCheck{}, err
	}
	res := DatabaseCheck{ID: newID(g.now()), Database: d.Name, Account: account, Engine: d.Engine, Via: d.Via, TLS: d.TLS}
	if res.TLS == "" {
		res.TLS = store.DatabaseTLSOff
	}
	audit := store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "database_check", Target: store.DatabaseTarget(d.Name),
		Detail: res.ID + " account " + account + ": started"}
	if err := g.d.Store.Audit(audit); err != nil {
		return DatabaseCheck{}, ErrDatabaseCheckUnavailable
	}

	start := g.now()
	cctx, cancel := context.WithTimeout(ctx, dbCheckTimeout)
	defer cancel()
	untrack := g.TrackKube(cancel, who, func() bool {
		cur, err := g.mayCheckDatabase(who, name, account)
		return err == nil && sameRoute(d, cur)
	})
	res.Status, res.Version, res.Problem, err = g.checkDatabase(cctx, d, account, who, res.ID)
	untrack()
	// Read afresh: a pause, a change of the database or of who may use it while the check ran ends it.
	stopped := cctx.Err() != nil && !errors.Is(cctx.Err(), context.DeadlineExceeded)
	if err == nil {
		err = g.KubeReady()
	}
	if err == nil {
		var cur store.Database
		if cur, err = g.mayCheckDatabase(who, name, account); err == nil && !sameRoute(d, cur) {
			err = fmt.Errorf("%w: database %s was changed while it was checked", ErrDatabaseChanged, d.Name)
		}
	}
	status := res.Status
	if err != nil || stopped {
		status = dbCheckInterrupted
	}
	res.Ms, res.CheckedAt = g.since(start), g.now().UTC()
	audit.Detail = res.ID + " account " + account + ": " + string(status)
	if auditErr := g.d.Store.Audit(audit); auditErr != nil {
		return DatabaseCheck{}, ErrDatabaseCheckUnavailable
	}
	switch {
	case err != nil:
		return DatabaseCheck{}, err
	case stopped:
		return DatabaseCheck{}, fmt.Errorf("%w: the check of %s was cancelled", ErrDatabaseUnreachable, d.Name)
	}
	return res, nil
}

// checkDatabase signs in to d as account with the login kept, and signs out: the status, the server's
// version and the problem. An error is the database added again since d was read.
func (g *Gate) checkDatabase(ctx context.Context, d store.Database, account string, who Actor, id string) (DatabaseCheckStatus, string, string, error) {
	cur, kept, err := g.dbLogin(d, account)
	switch {
	case errors.Is(err, ErrNoDatabaseLogin):
		return DatabaseCheckNoLogin, "", err.Error(), nil
	case err != nil:
		return "", "", "", err
	case !sameRoute(d, cur):
		return "", "", "", fmt.Errorf("%w: database %s was changed while it was checked", ErrDatabaseChanged, d.Name)
	}
	login := sqlwire.Login{User: kept.User, Password: kept.Password}
	kept.Password = ""
	c, err := sqlwire.Connect(ctx, g.dbServer(cur, who, id), login, cur.Default, map[string]string{"application_name": "beacon"})
	login.Password = ""
	if err != nil {
		return dbCheckStatus(err), "", short(err.Error(), 500), nil
	}
	version := c.ServerVersion()
	_ = c.Close()
	return DatabaseCheckReady, version, "", nil
}

// dbCheckStatus is what an error from signing in to a database server says of it.
func dbCheckStatus(err error) DatabaseCheckStatus {
	switch {
	case errors.Is(err, sqlwire.ErrSignIn):
		return DatabaseCheckLoginRefused
	case errors.Is(err, sqlwire.ErrTLS):
		return DatabaseCheckTLSFailed
	case errors.Is(err, sqlwire.ErrProtocol):
		return DatabaseCheckProtocolError
	}
	return DatabaseCheckUnreachable // the server or the machine on the way not reached, refused, or too slow
}
