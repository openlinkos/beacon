package sshgate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Connection tokens: a person uses their own SSH client through the channel without registering a key
// (store/connect_tokens.go). In the console a person makes one for a machine and one of the accounts the
// access rules let them use; its secret is the password for the SSH user ACCOUNT@MACHINE, which the
// channel takes with password or keyboard-interactive sign-in, for that user name alone. The connection
// is the person's own, as with their key: the access rules are checked at sign-in and again while it is
// open (Recheck), and every session is recorded. A token signs in a few times, the first within
// store.ConnectFirstUse, and what it opened closes when it ends or is revoked.
//
// It signs in more than once, rather than once, because the clients people use open more than one
// connection: sftp beside ssh, a file manager's parallel transfers, a database tool reconnecting its
// tunnel. Its life and its number of sign-ins bound what a copied token can do; the record shows every
// use.

// Bounds of a connection token.
const (
	ConnectMinutes    = 60 // how long a token lasts unless asked otherwise
	ConnectMinMinutes = 5
	ConnectMaxMinutes = 24 * 60
	ConnectUses       = 10 // how many sign-ins it allows unless asked otherwise
	ConnectMaxUses    = 100
)

// Errors of connection tokens.
var (
	// ErrPersonOnly is an agent or a token asking for a connection token: they sign in to the channel
	// with keys of their own.
	ErrPersonOnly = errors.New("connection tokens are for people's own SSH clients; agents and tokens sign in to the SSH channel with their own keys")
	// ErrNoConnectToken is a connection token that is not the caller's, or has ended.
	ErrNoConnectToken = errors.New("no such connection token of yours")
)

// errUnknownToken refuses a sign-in with a connection token. The client is told nothing more than a wrong
// key is: no word of whether the token exists, for which user name, or why.
var errUnknownToken = errors.New("unknown connection token")

// ConnectTokenInput asks for a connection token: the machine, the account (none: the machine's default
// the rules allow), how many minutes it lasts and how many times it signs in.
type ConnectTokenInput struct {
	Machine string `json:"machine"`
	Account string `json:"account,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Uses    int    `json:"uses,omitempty"`
}

// ConnectToken is a connection token as its owner sees it, without its secret: what it signs in to (Kind
// machine: Machine as Account, the SSH user User), when it was made, by when its first sign-in must come,
// when it ends, and its sign-ins allowed and made.
type ConnectToken struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Machine  string    `json:"machine"`
	Account  string    `json:"account"`
	User     string    `json:"user"`
	Created  time.Time `json:"created"`
	FirstUse time.Time `json:"first_use"`
	Expires  time.Time `json:"expires"`
	Uses     int       `json:"uses"`
	Used     int       `json:"used"`
	LastUsed time.Time `json:"last_used,omitzero"`
}

// ConnectTokenIssued is a new connection token with its secret, the password to give the client, which
// Beacon does not keep and shows only now; and, when the channel's public address is set, where it is,
// the known_hosts line of its host key, and the command lines to copy.
type ConnectTokenIssued struct {
	Token              ConnectToken     `json:"token"`
	Password           string           `json:"password"`
	Host               string           `json:"host,omitempty"`
	Port               int              `json:"port,omitempty"`
	KnownHosts         string           `json:"known_hosts,omitempty"`
	HostKeyFingerprint string           `json:"host_key_fingerprint"`
	Commands           *ConnectCommands `json:"commands,omitempty"`
}

// ConnectCommands are the lines to copy for a connection token: ssh, and for a machine with files (not a
// Telnet device) sftp, scp (FILE is the file to send) and a forwarded port (ssh -L, to a PostgreSQL
// server on the machine, say). Each turns off key sign-in, so that the client asks for the token at once.
type ConnectCommands struct {
	SSH     string `json:"ssh"`
	SFTP    string `json:"sftp,omitempty"`
	SCP     string `json:"scp,omitempty"`
	Forward string `json:"forward,omitempty"`
}

func connectView(cs store.ConsoleSession) ConnectToken {
	v := ConnectToken{ID: cs.ID(), User: cs.Name, Created: cs.Created, FirstUse: cs.FirstUse, Expires: cs.Expires, Uses: cs.Uses, Used: cs.Used}
	if cs.Used > 0 {
		v.LastUsed = cs.LastSeen
	}
	if t := cs.Target; t != nil {
		v.Kind, v.Machine, v.Account = t.Kind, t.Machine, t.Account
	}
	return v
}

// person resolves who, afresh, as a person; ErrPersonOnly for anyone else.
func (g *Gate) person(who Actor) (store.Principal, error) {
	if g == nil {
		return store.Principal{}, ErrDisabled
	}
	p, ok := g.principal(who)
	if !ok || !p.Person() {
		return store.Principal{}, ErrPersonOnly
	}
	return p, nil
}

// CreateConnectToken makes who, a person, a connection token for a machine as one of the accounts the
// access rules let them use now. address is where people reach the channel, for the lines to copy; info
// is where the request came from. The token and its audit entry are written together; the chat hears of
// it.
func (g *Gate) CreateConnectToken(ctx context.Context, who Actor, in ConnectTokenInput, address string, info store.SessionInfo) (ConnectTokenIssued, error) {
	p, err := g.person(who)
	if err != nil {
		return ConnectTokenIssued{}, err
	}
	if in.Minutes == 0 {
		in.Minutes = ConnectMinutes
	}
	if in.Uses == 0 {
		in.Uses = ConnectUses
	}
	switch {
	case in.Minutes < ConnectMinMinutes || in.Minutes > ConnectMaxMinutes:
		return ConnectTokenIssued{}, fmt.Errorf("%w: minutes is %d to %d (24 hours)", ErrBadInput, ConnectMinMinutes, ConnectMaxMinutes)
	case in.Uses < 1 || in.Uses > ConnectMaxUses:
		return ConnectTokenIssued{}, fmt.Errorf("%w: uses is 1 to %d sign-ins", ErrBadInput, ConnectMaxUses)
	}
	m, err := g.admitAny(who, in.Machine, in.Account)
	if err != nil {
		return ConnectTokenIssued{}, err
	}
	a, ok := g.d.Store.Account(p.User)
	if !ok || a.Disabled {
		return ConnectTokenIssued{}, fmt.Errorf("%w: the account %s may not sign in", ErrForbidden, p.User)
	}
	target := store.ConnectTarget{Kind: store.ConnectMachine, Machine: m.Name, Account: m.User}
	secret, cs, err := g.d.Store.CreateConnectToken(a, target, time.Duration(in.Minutes)*time.Minute, in.Uses, info,
		func(cs store.ConsoleSession) []store.AuditEntry {
			return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Action: "connection_token_create", Target: m.Name,
				Detail: fmt.Sprintf("%s: connection token %s, until %s, at most %d sign-ins", target.User(), cs.ID(), cs.Expires.Format(time.RFC3339), cs.Uses)}}
		})
	switch {
	case errors.Is(err, store.ErrDisabled):
		return ConnectTokenIssued{}, fmt.Errorf("%w: the account %s may not sign in", ErrForbidden, p.User)
	case err != nil:
		return ConnectTokenIssued{}, err
	}
	g.post(ctx, i18n.T(g.lang(), "%s made a connection token for %s, until %s", who.Name, target.User(), cs.Expires.Format("2006-01-02 15:04 MST")))
	out := ConnectTokenIssued{Token: connectView(cs), Password: secret, HostKeyFingerprint: ssh.FingerprintSHA256(g.d.HostKey.PublicKey())}
	if host, port, err := net.SplitHostPort(address); err == nil && host != "" {
		out.Host = host
		out.Port, _ = strconv.Atoi(port)
		known := net.JoinHostPort(host, port)
		if port == "22" {
			known = host
		} else if !strings.Contains(host, ":") {
			known = "[" + host + "]:" + port
		}
		out.KnownHosts = known + " " + g.HostKey()
		out.Commands = connectCommands(m, target.User()+"@"+host, port)
	}
	return out, nil
}

// connectCommands are the lines to copy for a token's SSH user at dest (USER@HOST) on port.
func connectCommands(m store.Machine, dest, port string) *ConnectCommands {
	const noKey = "-o PubkeyAuthentication=no"
	c := &ConnectCommands{SSH: fmt.Sprintf("ssh -p %s %s %s", port, noKey, dest)}
	if !m.Telnet() {
		c.SFTP = fmt.Sprintf("sftp -P %s %s %s", port, noKey, dest)
		c.SCP = fmt.Sprintf("scp -P %s %s FILE %s:/tmp/", port, noKey, dest)
		c.Forward = fmt.Sprintf("ssh -p %s %s -N -L 5433:127.0.0.1:5432 %s", port, noKey, dest)
	}
	return c
}

// ConnectTokens lists who's connection tokens that have not ended, the newest first.
func (g *Gate) ConnectTokens(who Actor) ([]ConnectToken, error) {
	p, err := g.person(who)
	if err != nil {
		return nil, err
	}
	out := []ConnectToken{}
	for _, cs := range g.d.Store.ConnectTokens(p.User) {
		out = append(out, connectView(cs))
	}
	return out, nil
}

// RevokeConnectToken ends one of who's connection tokens, by its ID: it signs in no more, and what it
// opened closes at once.
func (g *Gate) RevokeConnectToken(ctx context.Context, who Actor, id string) (ConnectToken, error) {
	p, err := g.person(who)
	if err != nil {
		return ConnectToken{}, err
	}
	cs, err := g.d.Store.RevokeConnectToken(p.User, id)
	if err != nil {
		return ConnectToken{}, fmt.Errorf("%w: %s", ErrNoConnectToken, id)
	}
	g.Recheck()
	v := connectView(cs)
	if err := g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "connection_token_revoke", Target: v.Machine,
		Detail: fmt.Sprintf("%s: connection token %s, after %d of %d sign-ins", v.User, v.ID, v.Used, v.Uses)}); err != nil {
		g.d.Log.Warn("revoking a connection token was not audited", "err", err)
	}
	g.post(ctx, i18n.T(g.lang(), "%s revoked a connection token for %s", who.Name, v.User))
	return v, nil
}

// signInWithToken signs in with a connection token's secret as the SSH user of cm, from the address
// whose failures are counted under addr. A wrong token is refused as a wrong key is, counts against the
// address as a failed handshake does, and gives the sign-in log refused, the entry to write should the
// connection sign in no other way. A locked address has its tokens refused unread.
func (g *Gate) signInWithToken(cm ssh.ConnMetadata, addr, secret string) (perms *ssh.Permissions, refused *store.SignIn) {
	refusal := func(username, detail string) *store.SignIn {
		return &store.SignIn{Username: username, Method: store.MethodConnect, Detail: detail}
	}
	if g.blocked(addr) {
		return nil, refusal(cm.User(), "too many failed sign-ins from the address")
	}
	p, cs, why := g.d.Store.UseConnectToken(strings.TrimSpace(secret), cm.User())
	if why != "" {
		g.fail(addr)
		if cs.User != "" { // a token, refused: its owner reads why in their sign-in log
			return nil, refusal(cs.User, cm.User()+": "+why)
		}
		return nil, refusal(cm.User(), why)
	}
	return &ssh.Permissions{Extensions: map[string]string{"principal": p.Key(), "name": p.Name(), "cred": "connect:" + cs.ID(),
		"user": p.User, "method": store.MethodConnect, "connect": cs.ID(), "connect_until": cs.Expires.Format(time.RFC3339Nano),
		"connect_used": strconv.Itoa(cs.Used), "connect_uses": strconv.Itoa(cs.Uses)}}, nil
}

// connectPrompt is what keyboard-interactive sign-in asks; the same for every user name.
const connectPrompt = "Connection token: "

// tokenSignIn sets cfg, one connection's configuration, to take connection tokens by password and by
// keyboard-interactive sign-in; refused gets the last token refused.
func (g *Gate) tokenSignIn(cfg *ssh.ServerConfig, addr string, refused **store.SignIn) {
	check := func(cm ssh.ConnMetadata, secret string) (*ssh.Permissions, error) {
		perms, why := g.signInWithToken(cm, addr, secret)
		if why != nil {
			*refused = why
			return nil, errUnknownToken
		}
		return perms, nil
	}
	cfg.PasswordCallback = func(cm ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		return check(cm, string(password))
	}
	cfg.KeyboardInteractiveCallback = func(cm ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		answers, err := ask("", "", []string{connectPrompt}, []bool{false})
		if err != nil {
			return nil, err
		}
		if len(answers) != 1 {
			return nil, errUnknownToken
		}
		return check(cm, answers[0])
	}
}

// tokenUsed records a sign-in with a connection token, on a connection whose handshake is done: the
// audit log has who used which token for what, from where, and the how-manyth sign-in it was. It
// returns when the token ends, for what it opened to close then.
func (g *Gate) tokenUsed(sc *ssh.ServerConn, who Actor, from string) time.Time {
	x := sc.Permissions.Extensions
	_, machine := splitTarget(sc.User())
	if err := g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "connection_token_use", Target: machine,
		Detail: fmt.Sprintf("%s: connection token %s, sign-in %s of %s, from %s", sc.User(), x["connect"], x["connect_used"], x["connect_uses"], from)}); err != nil {
		g.d.Log.Warn("a sign-in with a connection token was not audited", "err", err)
	}
	until, _ := time.Parse(time.RFC3339Nano, x["connect_until"])
	return until
}
