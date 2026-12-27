package sshgate

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

const sshCheckTimeout = 8 * time.Second

// SSHCheckStatus describes which part of the machine handshake Beacon observed.
type SSHCheckStatus string

const (
	SSHCheckReady                    SSHCheckStatus = "ready"
	SSHCheckDisconnected             SSHCheckStatus = "connector_disconnected"
	SSHCheckConnectorBusy            SSHCheckStatus = "connector_busy"
	SSHCheckForwardFailed            SSHCheckStatus = "connector_forward_failed"
	SSHCheckUnreachable              SSHCheckStatus = "unreachable"
	SSHCheckHostKeyUnavailable       SSHCheckStatus = "host_key_unavailable"
	SSHCheckHostKeyMismatch          SSHCheckStatus = "host_key_mismatch"
	SSHCheckHandshakeFailed          SSHCheckStatus = "handshake_failed"
	SSHCheckAuthenticationIncomplete SSHCheckStatus = "authentication_incomplete"
	SSHCheckAuthenticationSkipped    SSHCheckStatus = "authentication_skipped"
	SSHCheckTimedOut                 SSHCheckStatus = "timed_out"
	sshCheckInterrupted              SSHCheckStatus = "interrupted" // audit only
)

// ErrSSHCheckUnavailable means Beacon could not prepare the certificate or persist its audit.
var ErrSSHCheckUnavailable = errors.New("could not prepare or audit the machine SSH check")

var errCheckHostKey = errors.New("the machine presented a different host key")

// SSHCheck reports a point-in-time attempt by Beacon. Ready means the pinned key matched and
// the machine accepted Beacon's certificate for Account; on a Telnet device, that it answered
// (telnet.go). The check never asks the machine to open a session. Route is direct, connector or
// gateway; Gateway names the machine's gateway on the last. Accounts, when every account was checked,
// holds each one's check, this one's first.
type SSHCheck struct {
	ID        string         `json:"check_id"`
	Machine   string         `json:"machine"`
	Account   string         `json:"account"`
	Route     string         `json:"route"`
	Gateway   string         `json:"gateway,omitempty"`
	Status    SSHCheckStatus `json:"status"`
	CheckedAt time.Time      `json:"checked_at"`
	Accounts  []SSHCheck     `json:"accounts,omitempty"`
}

// CheckSSH checks a single enrolled machine as account (none: the default the caller may use) through
// the ordinary SSH authorization and pause policy. A nonempty registration binds the console form to the
// page that offered the check.
func (g *Gate) CheckSSH(ctx context.Context, who Actor, machine, registration, account string) (SSHCheck, error) {
	result, err := g.checkSSH(ctx, who, machine, registration, account)
	if err != nil {
		return SSHCheck{}, err
	}
	g.echo.queue(who.Name, machine, g.checkWords(result))
	return result, nil
}

// CheckSSHAccounts checks machine as each of its accounts who may use, one after another (a connector
// takes one check at a time), and answers the first, the default the caller may use, with every
// account's check in Accounts. A Telnet device, which Beacon does not sign in to for a check, is checked
// once. The chat hears of them once.
func (g *Gate) CheckSSHAccounts(ctx context.Context, who Actor, machine string) (SSHCheck, error) {
	m, err := g.admitAny(who, machine, "")
	if err != nil {
		return SSHCheck{}, err
	}
	accounts := []string{m.User}
	for _, a := range m.AccountNames() {
		if _, err := g.admitAny(who, machine, a); err == nil && a != m.User && !m.Telnet() {
			accounts = append(accounts, a)
		}
	}
	checks := make([]SSHCheck, 0, len(accounts))
	ready := 0
	for _, a := range accounts {
		c, err := g.checkSSH(ctx, who, machine, "", a)
		if err != nil {
			return SSHCheck{}, err
		}
		if c.Status == SSHCheckReady {
			ready++
		}
		checks = append(checks, c)
	}
	out := checks[0]
	out.Accounts = checks
	text := g.checkWords(out)
	switch {
	case len(accounts) > 1 && ready == len(accounts):
		text = i18n.T(g.lang(), "verified the machine's host key and SSH certificate login as each of its %d accounts", len(accounts))
	case len(accounts) > 1:
		text = i18n.T(g.lang(), "could not verify machine SSH as %d of its %d accounts", len(accounts)-ready, len(accounts))
	}
	g.echo.queue(who.Name, machine, text)
	return out, nil
}

// checkWords is what the chat hears of a check.
func (g *Gate) checkWords(c SSHCheck) string {
	telnet := false
	if m, ok := g.d.Store.Machine(c.Machine); ok {
		telnet = m.Telnet()
	}
	switch {
	case telnet && c.Status == SSHCheckReady:
		return i18n.T(g.lang(), "reached the Telnet device, which answered")
	case telnet:
		return i18n.T(g.lang(), "could not reach the Telnet device")
	case c.Status == SSHCheckReady:
		return i18n.T(g.lang(), "verified the machine's host key and SSH certificate login")
	}
	return i18n.T(g.lang(), "could not verify machine SSH")
}

// checkSSH is CheckSSH without telling the chat: the check, audited before and after, and kept as the
// account's connectivity.
func (g *Gate) checkSSH(ctx context.Context, who Actor, machine, registration, account string) (SSHCheck, error) {
	m, err := g.admitAny(who, machine, account)
	if err != nil {
		return SSHCheck{}, err
	}
	if registration != "" && registration != m.Registration() {
		return SSHCheck{}, ErrMachineChanged
	}
	if err := g.requireLeader(); err != nil {
		return SSHCheck{}, err
	}
	result := SSHCheck{ID: newID(g.now()), Machine: m.Name, Account: m.User, Route: m.Route(), Gateway: m.Gateway}
	audit := store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_ssh_check", Target: m.Name, Detail: result.ID + " started as " + m.User}
	if err := g.d.Store.Audit(audit); err != nil {
		return SSHCheck{}, ErrSSHCheckUnavailable
	}

	ctx, cancel := context.WithTimeout(ctx, sshCheckTimeout)
	defer cancel()
	untrack := g.track(cancel, who, m.Name, &m)
	defer untrack()
	// Re-read after tracking so that a pause or revocation concurrent with admission cannot
	// let the check start on the stale grant.
	if err = g.stillCheck(who, m); err == nil {
		result.Status = SSHCheckTimedOut
		if ctx.Err() == nil {
			result.Status, err = g.checkMachine(ctx, m, who, result.ID)
		}
	}
	if currentErr := g.stillCheck(who, m); currentErr != nil {
		err = currentErr
	}
	if err != nil || (ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		result.Status = sshCheckInterrupted
	}
	result.CheckedAt = g.now().UTC()
	audit.Detail = result.ID + " " + string(result.Status) + " as " + m.User
	if auditErr := g.d.Store.Audit(audit); auditErr != nil {
		return SSHCheck{}, ErrSSHCheckUnavailable
	}
	if err != nil {
		return SSHCheck{}, err
	}
	if result.Status == sshCheckInterrupted {
		return SSHCheck{}, ErrSSHCheckUnavailable
	}
	g.keepConnectivity(m, result.Status)
	return result, nil
}

// stillCheck reports why who may no longer work on m as it was when the work began (its User the
// account signed in as); nil while it may. The pause switch, the credential, the access rules and the
// machine's identity are read afresh, and this instance must still hold the channel.
func (g *Gate) stillCheck(who Actor, m store.Machine) error {
	if cur, ok := g.d.Store.Machine(m.Name); ok && !cur.HasAccount(m.User) {
		return ErrMachineChanged // the account it signed in as is no longer the machine's
	}
	current, err := g.admitAny(who, m.Name, m.User)
	if err != nil {
		return err
	}
	if !sameMachine(m, current) {
		return ErrMachineChanged
	}
	return g.requireLeader()
}

func (g *Gate) checkMachine(ctx context.Context, m store.Machine, who Actor, id string) (SSHCheckStatus, error) {
	if m.Telnet() {
		return g.checkTelnet(ctx, m, who, id)
	}
	var relay *connector
	if m.Connector() {
		relay = g.connectors.get(m.Name)
		if relay == nil {
			return SSHCheckDisconnected, nil
		}
	}
	key, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	if key == nil {
		return SSHCheckHostKeyUnavailable, nil
	}
	signer, err := g.cert(m, who, id)
	if err != nil {
		return "", ErrSSHCheckUnavailable
	}
	switch {
	case relay != nil:
		return relay.checkSSH(ctx, m, key, signer), nil
	case m.Gateway != "": // the gateway's hop first, each failure there named for it
		conn, err := g.throughGateway(ctx, m, who, id)
		if err != nil {
			return gatewayCheck(ctx, err), nil
		}
		return checkHandshake(ctx, m, conn, key, signer, false), nil
	}
	conn, err := g.d.Dial(ctx, "tcp", m.Address)
	if err != nil {
		return checkTimeout(ctx, err, SSHCheckUnreachable), nil
	}
	return checkHandshake(ctx, m, conn, key, signer, false), nil
}

// gatewayCheck is the outcome of a check that stopped on the way through the gateway.
func gatewayCheck(ctx context.Context, err error) SSHCheckStatus {
	var hop *hopError
	if !errors.As(err, &hop) {
		return checkTimeout(ctx, err, SSHCheckGatewayUnreachable)
	}
	if hop.status == SSHCheckGatewayUnreachable || hop.status == SSHCheckGatewayRefused {
		return checkTimeout(ctx, err, hop.status)
	}
	return hop.status
}

// The SSH mux waits for a channel-open reply and does not accept a context. Allow just one
// outstanding check per connector so a slow peer cannot accumulate requests, and leave the
// shared connection alone when the check's caller times out.
func (c *connector) checkSSH(ctx context.Context, m store.Machine, key ssh.PublicKey, signer ssh.Signer) SSHCheckStatus {
	if !c.checking.CompareAndSwap(false, true) {
		return SSHCheckConnectorBusy
	}
	done := make(chan SSHCheckStatus, 1)
	go func() {
		status := SSHCheckTimedOut
		if ctx.Err() == nil {
			status = SSHCheckForwardFailed
			if conn, err := c.open(); err == nil {
				status = checkHandshake(ctx, m, conn, key, signer, true)
			}
		}
		c.checking.Store(false)
		done <- status
	}()
	select {
	case <-ctx.Done():
		return SSHCheckTimedOut
	case status := <-done:
		return status
	}
}

func checkHandshake(ctx context.Context, m store.Machine, conn net.Conn, key ssh.PublicKey, signer ssh.Signer, shared bool) SSHCheckStatus {
	defer func() { _ = conn.Close() }()
	if ctx.Err() != nil {
		return SSHCheckTimedOut
	}
	// Closing a channel on the shared connector can itself wait for the transport. The outer
	// connector check remains bounded even in that case. Close a direct socket on cancellation.
	if !shared {
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	verifyKey := ssh.FixedHostKey(key)
	auth, asked := certAuth(signer)
	cfg := machineClientConfig(m, key, auth)
	cfg.HostKeyCallback = func(host string, addr net.Addr, presented ssh.PublicKey) error {
		if err := verifyKey(host, addr, presented); err != nil {
			return errCheckHostKey
		}
		return nil
	}
	client, _, _, err := ssh.NewClientConn(conn, m.Address, cfg)
	if err == nil {
		_ = client.Close()
		if *asked {
			return SSHCheckReady
		}
		return SSHCheckAuthenticationSkipped
	}
	if errors.Is(err, errCheckHostKey) {
		return SSHCheckHostKeyMismatch
	}
	if *asked {
		return checkTimeout(ctx, err, SSHCheckAuthenticationIncomplete)
	}
	return checkTimeout(ctx, err, SSHCheckHandshakeFailed)
}

func checkTimeout(ctx context.Context, err error, fallback SSHCheckStatus) SSHCheckStatus {
	var netErr net.Error
	if ctx.Err() != nil || errors.As(err, &netErr) && netErr.Timeout() {
		return SSHCheckTimedOut
	}
	return fallback
}

// Connectivity is a check of a machine's SSH, by Beacon on its schedule, by someone's Check SSH, or by
// anyone's or anything's getting in through Beacon, as JumpServer's connectivity column has it: its status, as Check SSH answers it (ready, or where it
// stopped), when, and as which account. A Telnet device's is whether it answered. A machine's is its
// default account's last check, or its latest of any account until the default is checked.
type Connectivity struct {
	Status    SSHCheckStatus `json:"status"`
	CheckedAt time.Time      `json:"checked_at"`
	Account   string         `json:"account,omitempty"`
}

// ConnectivityFilters are the filters of connectivity: ok (its last check found it ready), failed (it
// did not), unchecked, and account_failed (the last check of any of its accounts did not, the default's
// or another's); none is any.
var ConnectivityFilters = []string{"ok", "failed", "unchecked", "account_failed"}

// ErrConnectivityFilter is the answer to a filter of connectivity that is none of them.
var ErrConnectivityFilter = errors.New("connectivity is ok, failed, unchecked or account_failed")

// ValidConnectivity reports whether want is a filter of connectivity (ConnectivityFilters), or none.
func ValidConnectivity(want string) bool {
	return want == "" || slices.Contains(ConnectivityFilters, want)
}

// ConnectivityIs reports whether v's last check is as want (ValidConnectivity) says.
func (v MachineView) ConnectivityIs(want string) bool {
	failed := func(c *Connectivity) bool { return c != nil && c.Status != SSHCheckReady }
	switch want {
	case "ok":
		return v.Connectivity != nil && v.Connectivity.Status == SSHCheckReady
	case "failed":
		return failed(v.Connectivity)
	case "unchecked":
		return v.Connectivity == nil
	case "account_failed":
		return failed(v.Connectivity) || slices.ContainsFunc(v.Accounts, func(a AccountView) bool { return failed(a.Connectivity) })
	}
	return true
}

// withConnectivity gives v its checks as the store keeps them (c; checked false when never checked): the
// machine's (Connectivity), each account's last, and with history each account's runs of the same
// outcome, oldest first.
func withConnectivity(v *MachineView, c store.MachineConnectivity, checked, history bool) {
	if !checked {
		return
	}
	var latest *Connectivity
	for i, a := range v.Accounts {
		run, ok := c.Last(a.Name)
		if !ok {
			continue
		}
		a.Connectivity = &Connectivity{Status: SSHCheckStatus(run.Status), CheckedAt: run.To, Account: a.Name}
		if history {
			a.History = c.Accounts[a.Name]
		}
		if latest == nil || run.To.After(latest.CheckedAt) {
			latest = a.Connectivity
		}
		if a.Name == v.User {
			v.Connectivity = a.Connectivity
		}
		v.Accounts[i] = a
	}
	switch {
	case v.Connectivity == nil && latest != nil:
		v.Connectivity = latest
	case v.Connectivity == nil && c.Status != "": // kept before checks were kept by account
		v.Connectivity = &Connectivity{Status: SSHCheckStatus(c.Status), CheckedAt: c.CheckedAt}
	}
}

// keepConnectivity keeps status as the last check of m as its account (m.User), and logs a change of it.
func (g *Gate) keepConnectivity(m store.Machine, status SSHCheckStatus) {
	was, checked, err := g.d.Store.SetMachineConnectivity(m.Name, m.Registration(), m.User, string(status), g.now().UTC())
	switch {
	case err != nil:
		g.d.Log.Warn("a machine's connectivity was not kept", "machine", m.Name, "account", m.User, "err", err)
	case checked && was.Status != string(status):
		g.d.Log.Info("a machine's connectivity changed", "machine", m.Name, "account", m.User, "was", was.Status, "now", string(status))
	}
}

// answered keeps a Telnet device's first bytes in a session as a check of it that passed, as checkTelnet
// has it; they say the same of the device whichever of its accounts the session is for.
func (g *Gate) answered(m store.Machine) {
	if cur, ok := g.d.Store.Machine(m.Name); ok {
		m.User = cur.User
	}
	g.keepConnectivity(m, SSHCheckReady)
}

// How Beacon checks every machine on its own: every ssh.connectivity_check (connectivityDefault unless
// set; never when off), give or take a fifth of it up to a minute, the first connectivityFirst after it
// takes the channel, connectivityAtOnce machines at a time; as each machine's default account, or as each
// of its accounts when ssh.connectivity_accounts says all.
const (
	connectivityDefault = 5 * time.Minute
	connectivityFirst   = time.Minute
	connectivityAtOnce  = 8
)

// scheduled is who the checks on Beacon's schedule are by: their certificates' key IDs name it, for the
// machines' sshd logs.
var scheduled = Actor{Name: "beacon", Via: "schedule"}

// watchConnectivity checks every machine on Beacon's schedule until ctx ends (Tidy).
func (g *Gate) watchConnectivity(ctx context.Context) {
	wait := connectivityFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		every := g.connectivityEvery()
		if every < 0 { // off: look at the setting again in a minute
			wait = time.Minute
			continue
		}
		g.CheckConnectivity(ctx)
		wait = every + rand.N(min(every/5, time.Minute)) //nolint:gosec // G404: a jitter of timing, nothing secret
	}
}

// CheckConnectivity checks every machine as Check SSH does, connectivityAtOnce machines at a time, and
// keeps each outcome as its account's connectivity. Like Check SSH it opens no session: it shows that the
// machine answers with its pinned host key and accepts Beacon's certificate for its default account, or
// for each of its accounts in turn when ssh.connectivity_accounts says all (each a sign-in in its sshd
// log; a Telnet device, which a check does not sign in to, is checked once). Nothing is checked while the
// channel is paused or on a standby, and what was kept stays.
func (g *Gate) CheckConnectivity(ctx context.Context) {
	if g == nil {
		return
	}
	all := g.connectivityAll()
	var wg sync.WaitGroup
	slots := make(chan struct{}, connectivityAtOnce)
	for _, m := range g.d.Store.Machines() {
		select {
		case <-ctx.Done():
		case slots <- struct{}{}:
		}
		if ctx.Err() != nil || g.Paused() || g.requireLeader() != nil {
			break
		}
		accounts := []string{m.User}
		if all && !m.Telnet() {
			accounts = m.AccountNames()
		}
		wg.Go(func() {
			defer func() { <-slots }()
			for _, a := range accounts { // one after another: a connector takes one check at a time
				m.User = a
				cctx, cancel := context.WithTimeout(ctx, sshCheckTimeout)
				status, err := g.checkMachine(cctx, m, scheduled, newID(g.now()))
				cancel()
				if err != nil || ctx.Err() != nil || g.Paused() {
					return
				}
				g.keepConnectivity(m, status)
			}
		})
	}
	wg.Wait()
}
