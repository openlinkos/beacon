package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/version"
)

// The caller's own credential: what it may do (whoami), and renewing a token before it expires, so that
// agents' credentials are handled by Beacon and nobody hands out long-lived tokens by hand
// (docs/guide/agent-alerts.md). An OAuth access token is not renewed: the client that holds it refreshes it.

// Token errors the API and MCP turn into answers.
var (
	ErrTokenTooSoon      = store.ErrTooSoon
	ErrTokenNotRenewable = store.ErrNotRenewable
	// ErrOAuthNotRenewable means the caller came with an OAuth access token, which its client refreshes.
	ErrOAuthNotRenewable = errors.New("an OAuth access token is refreshed by the client that holds it; there is nothing to renew")
)

// TokenView is the caller's credential as its holder sees it: never the secret or its hash. Actor is how
// the audit log names the caller; User and Agent say whose it is (an agent's, owned by a person), Preset
// what the agent was given, and Scopes what it may do now (the preset within its owner's role).
// Credential is token, or oauth for an access token a person allowed an OAuth client (Client) to hold.
type TokenView struct {
	Name         string   `json:"name"`
	Actor        string   `json:"actor"`
	User         string   `json:"user,omitempty"`
	Agent        string   `json:"agent,omitempty"`
	Preset       string   `json:"preset,omitempty"`
	Credential   string   `json:"credential"`
	Client       string   `json:"client,omitempty"`
	Scopes       []string `json:"scopes"`
	Subject      string   `json:"subject,omitempty"`
	MachineScope string   `json:"machine_scope"` // all, listed or none; the operation still needs its scope
	MachineAccessView
	SSHKeys []string  `json:"ssh_keys,omitempty"` // fingerprints of the keys it signs in with
	Created time.Time `json:"created,omitzero"`
	Expires time.Time `json:"expires,omitzero"` // none without an end
	// Lifetime is what the token was created with, as `token create -expires` takes it (365d, 12h, never); a
	// renewal makes it expire this long from then.
	Lifetime string    `json:"lifetime"`
	Renewed  time.Time `json:"renewed,omitzero"`
	// Renewable is false for an enrolled machine's token, which enroll -rotate replaces, and for an OAuth
	// access token. RenewableAt is when it may next renew itself (at most once a day).
	Renewable   bool      `json:"renewable"`
	RenewableAt time.Time `json:"renewable_at,omitzero"`
	Via         string    `json:"via"` // how the caller reached Beacon: api or mcp
}

// MachineScope is the machine access in the older words of whoami: all (every machine that is not
// critical, and the critical machines in machines), listed (only those in machines) or none.
func MachineScope(a store.MachineAccess) string {
	switch {
	case a.IsAll():
		return "all"
	case a.None():
		return "none"
	}
	return "listed"
}

// Renewed is the answer to a renewal: the new secret, shown once, and when the old one stops working.
type Renewed struct {
	Token         TokenView `json:"token"`
	Secret        string    `json:"secret"`
	OldValidUntil time.Time `json:"old_secret_valid_until"`
}

// credentialView describes the principal p, which came with the token t (zero for an OAuth access token).
func (b *Bridge) credentialView(p store.Principal, t store.Token, via string) TokenView {
	v := TokenView{Name: p.Token, Actor: p.Name(), User: p.User, Agent: p.Agent, Preset: p.Preset, Credential: "token",
		Scopes: slices.Clone(p.Scopes), Subject: p.Subject, MachineAccessView: AccessView(p.MachineAccess), Expires: p.Expires, Via: via}
	v.MachineScope = MachineScope(p.MachineAccess)
	if p.Token == "" {
		v.Name, v.Credential, v.Client, v.Lifetime = p.Agent, "oauth", p.Client, store.FormatTTL(store.AccessTTL)
		if g, ok := b.d.Store.Grant(p.Grant); ok {
			v.Created = g.Created
		}
	} else {
		v.Created, v.Lifetime, v.Renewed, v.Renewable = t.Created, store.FormatTTL(t.Lifetime), t.Renewed, t.Renewable()
		if v.Renewable {
			v.RenewableAt = t.RenewableAt()
		}
	}
	keys := t.SSHKeys
	if p.Agent != "" {
		if a, ok := b.d.Store.Agent(p.Agent); ok {
			keys = a.SSHKeys
		}
	}
	for _, k := range keys {
		v.SSHKeys = append(v.SSHKeys, k.Fingerprint)
	}
	return v
}

// Whoami describes the caller's credential, so that an agent can learn who it is to Beacon, what it may
// do and when its credential expires.
func (b *Bridge) Whoami(p store.Principal, via string) (TokenView, error) {
	if p.Token == "" && p.Grant != "" {
		return b.credentialView(p, store.Token{}, via), nil
	}
	t, ok := b.token(p.Token)
	if !ok {
		return TokenView{}, store.ErrNotFound
	}
	return b.credentialView(p, t, via), nil
}

// RenewToken gives the caller's token a new secret that expires its lifetime from now; the old secret
// keeps working for store.RenewGrace. At most once every store.RenewEvery; never for an enrolled
// machine's token or an OAuth access token. Echoed to the chat, as every write is, and renewed only with
// its audit entry (ErrUnrecorded otherwise: the token keeps the secret it had).
func (b *Bridge) RenewToken(ctx context.Context, p store.Principal, who Actor) (Renewed, error) {
	if p.Token == "" {
		return Renewed{}, ErrOAuthNotRenewable
	}
	secret, t, err := b.d.Store.RenewTokenRecorded(p.Token, func(t store.Token) []store.AuditEntry {
		return []store.AuditEntry{{Actor: p.Name(), Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "token_renew", Target: t.Name,
			Detail: expiryText(t.Expires) + "; the old secret works until " + t.OldUntil.UTC().Format(time.RFC3339)}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return Renewed{}, unrecorded("token_renew", p.Token)
	case err != nil:
		return Renewed{}, err
	}
	if t.Expires.IsZero() {
		b.echo(ctx, b.t("Token %s renewed, without an end", t.Name))
	} else {
		b.echo(ctx, b.t("Token %s renewed, expires %s", t.Name, t.Expires.In(b.loc()).Format(time.DateOnly)))
	}
	p.Expires = t.Expires
	return Renewed{Token: b.credentialView(p, t, who.Via), Secret: secret, OldValidUntil: t.OldUntil}, nil
}

func (b *Bridge) loc() *time.Location {
	if cfg := b.rt().Config; cfg != nil && cfg.Location != nil {
		return cfg.Location
	}
	return time.UTC
}

var enrollKinds = map[string]string{
	"probe":     "probe:write",
	"host":      "host:write",
	"heartbeat": "heartbeat:write",
	"rules":     "alerts:send",
}

const enrollTTL = 2 * 365 * 24 * time.Hour

// BuiltinNoToken is why Beacon's own probe location gets no token: its probe runs in Beacon.
const BuiltinNoToken = "location " + config.BuiltinLocation + " is Beacon's own: its probe runs in Beacon and needs no token"

// builtinLocation reports whether location is Beacon's own probe location under cfg.
func builtinLocation(cfg *config.Config, location string) bool {
	return cfg != nil && cfg.BuiltinProbe.Enabled && location == config.BuiltinLocation
}

// EnrolledNode is the new gateway token issued for a probe location, host, heartbeat sender or rule engine.
type EnrolledNode struct {
	Secret string      `json:"secret"`
	Token  store.Token `json:"token"`
	// Gateway is the address the machine uses, "" while Beacon's own address is not set; Command starts a
	// probe location's probe with Docker.
	Gateway string `json:"gateway,omitempty"`
	Command string `json:"command,omitempty"`
}

// AddressUnknown stands in ProbeCommand for the machines' address while Beacon's own is not set.
const AddressUnknown = "BEACON_ADDRESS"

// ProbeCommand is the command that starts a location's probe on a machine with Docker, from the image of
// the running version. Its token goes in as a variable, and its queue is kept in a volume.
func ProbeCommand(gateway, token string) string {
	if gateway == "" {
		gateway = AddressUnknown
	}
	return "docker run -d --name beacon-probe --restart unless-stopped --memory 64m \\\n" +
		"  -e BEACON_PROBE_GATEWAY=" + gateway + " \\\n" +
		"  -e BEACON_PROBE_TOKEN=" + token + " \\\n" +
		"  -v beacon-probe:/var/lib/beacon-probe \\\n" +
		"  --entrypoint beacon-probe " + version.Image() + " agent"
}

// EnrollNode issues or rotates a subject-bound gateway token for a probe location, host, heartbeat sender
// or rule engine, for whoever holds machines:write and config:write.
func (b *Bridge) EnrollNode(ctx context.Context, who Actor, kind, subject string, rotate bool) (EnrolledNode, error) {
	if !cliActor(who) {
		p, ok := b.caller(who)
		if !ok || !p.Has("machines:write") || !p.Has("config:write") {
			return EnrolledNode{}, fmt.Errorf("%w: enrolling gateway nodes requires machines:write and config:write%s", ErrForbidden, p.RequestHint())
		}
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	scope, ok := enrollKinds[kind]
	if !ok {
		return EnrolledNode{}, fmt.Errorf("%w: enroll a probe, a host, a heartbeat or rules", ErrBadInput)
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return EnrolledNode{}, fmt.Errorf("%w: subject is required", ErrBadInput)
	}
	if kind == "probe" && b.d.Catalog != nil {
		c := b.d.Catalog()
		l, exists := c.Location(subject)
		switch {
		case !exists:
			return EnrolledNode{}, fmt.Errorf("%w: location %s is not in the catalogue", ErrBadInput, subject)
		case builtinLocation(b.rt().Config, subject):
			return EnrolledNode{}, fmt.Errorf("%w: %s", ErrBadInput, BuiltinNoToken)
		case !c.Expected(l, b.now()) && !l.Standby:
			return EnrolledNode{}, fmt.Errorf("%w: the machine of location %s has expired", ErrBadInput, subject)
		}
	}
	name := kind + "-" + subject
	exists := false
	for _, t := range b.d.Store.Tokens() {
		exists = exists || t.Name == name
	}
	if exists && !rotate {
		return EnrolledNode{}, fmt.Errorf("%w: %s is enrolled already; rotate to replace its token", store.ErrExists, name)
	}
	via := who.Via
	if via == "" {
		via = "api"
	}
	secret, tok, err := b.d.Store.CreateSubjectTokenRecorded(name, subject, []string{scope}, enrollTTL, who.Name, rotate,
		func(old *store.Token, t store.Token) []store.AuditEntry {
			action := "enroll"
			if old != nil {
				action = "enroll_rotate"
			}
			return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: via, Run: who.Run, Reason: who.Reason, Action: action, Target: t.Name, Detail: scope}}
		})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return EnrolledNode{}, unrecorded("enroll", name)
	case err != nil:
		return EnrolledNode{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.echo(ctx, b.t("%s enrolled %s (%s) via %s", who.Name, tok.Name, scope, b.viaName(via)))
	out := EnrolledNode{Secret: secret, Token: tok, Gateway: b.rt().Config.MachineURL()}
	if kind == "probe" {
		out.Command = ProbeCommand(out.Gateway, secret)
	}
	return out, nil
}

// AnnounceSettingsChange echoes a system settings commit to the alert chat.
func (b *Bridge) AnnounceSettingsChange(ctx context.Context, who Actor, version int64) {
	b.echo(ctx, b.t("%s updated system settings to version %d via %s", who.Name, version, b.viaName(who.Via)))
}

// AnnounceRulesTokenRotated echoes a rule engine token rotation to the alert chat.
func (b *Bridge) AnnounceRulesTokenRotated(ctx context.Context, who Actor) {
	b.echo(ctx, b.t("%s rotated the rule engine token via %s", who.Name, b.viaName(who.Via)))
}

// token finds a token by name.
func (b *Bridge) token(name string) (store.Token, bool) {
	for _, t := range b.d.Store.Tokens() {
		if t.Name == name {
			return t, true
		}
	}
	return store.Token{}, false
}
