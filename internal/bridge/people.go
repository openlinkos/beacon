package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
)

// People and their agents: the operations the console, the REST API, MCP and the command line offer on
// accounts, invitations, agents, their tokens, OAuth grants and SSH keys. Each is checked here (who may
// act on whose), audited and echoed to the chat; secrets and the codes of links never reach the chat or
// the audit log.
//
// Whoever holds accounts:write manages everyone: an owner, an agent whose preset and person's role give it,
// a token of its own. A person manages their own agents besides, and an agent its own SSH keys and token.
// Nobody gives more than they hold: no role, scope or machine beyond the caller's own (withinRole,
// withinCaller, mayEquip), whether a person or an agent. The command line on the host may do everything.

// ErrForbidden means the caller may not act on this.
var ErrForbidden = errors.New("not allowed")

// errPersonOnly refuses an agent or a token what a person does for themself (store.ErrPersonOnly).
var errPersonOnly = fmt.Errorf("%w: %w", ErrForbidden, store.ErrPersonOnly)

// UserView is an account as the API shows it: never its password's hash.
type UserView struct {
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Role         string    `json:"role"`
	FeishuOpenID string    `json:"feishu_open_id,omitempty"`
	Created      time.Time `json:"created"`
	CreatedBy    string    `json:"created_by,omitempty"`
	LastSignIn   time.Time `json:"last_sign_in,omitzero"`
	Disabled     bool      `json:"disabled"`
	TwoFactor    bool      `json:"two_factor"` // signs in with a code from an authenticator app too
	// Email is the person's address for Beacon's own email, and EmailVerified whether they confirmed
	// it: security notices go only to a confirmed address.
	Email         string   `json:"email,omitempty"`
	EmailVerified bool     `json:"email_verified"`
	Agents        []string `json:"agents,omitempty"`
	Version       int64    `json:"version"`
	// The person's own machine access: every machine for an owner; all machines, as their access rules
	// give them, for anyone else.
	MachineAccessView
}

// LinkView is a one-time link: an invitation, the setup link or a password reset. URL, with the code, is
// shown only when the link is made.
type LinkView struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Role      string    `json:"role,omitempty"`
	Note      string    `json:"note,omitempty"`
	User      string    `json:"user,omitempty"`
	URL       string    `json:"url,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	Expires   time.Time `json:"expires"`
	// Email is where the link was sent by email; it is then shown to nobody else (URL is empty).
	Email string `json:"email,omitempty"`
}

// SSHKeyView is a key for the SSH channel.
type SSHKeyView struct {
	Key         string    `json:"key"`
	Fingerprint string    `json:"fingerprint"`
	Comment     string    `json:"comment,omitempty"`
	Added       time.Time `json:"added,omitzero"`
	Via         string    `json:"via,omitempty"` // the agent's own credential that added it (token:NAME, grant:ID); the key goes with it
}

// AgentTokenView is one of an agent's static tokens. Without an end it has no Expires and the lifetime never.
type AgentTokenView struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires,omitzero"`
	Lifetime string    `json:"lifetime"`
	Renewed  time.Time `json:"renewed,omitzero"`
}

// GrantView is one of an agent's OAuth grants. Preset and the machine access are the agent's own, which its
// sign-ins follow; Limited says that they are less, from when the consent named them (store.Grant). One without an
// end has no Expires.
type GrantView struct {
	ID      string `json:"id"`
	Client  string `json:"client"`
	Scope   string `json:"scope"`
	Role    string `json:"role"` // the same as Preset, its earlier name
	Preset  string `json:"preset"`
	Limited bool   `json:"limited,omitempty"`
	MachineAccessView
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used,omitzero"`
	Expires  time.Time `json:"expires,omitzero"`
}

// AgentView is an agent as its owner sees it: what its preset asks for (Wanted) and what it may do now
// (Scopes: exactly what its tokens resolve to, within its owner's role, with the vault's scope that every
// preset gives, and machines:ssh only while it reaches a machine or a database), its machine access (as
// it was given; never more than its owner reaches), keys and credentials.
type AgentView struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"` // what people read for its name, where it has one
	Owner       string   `json:"owner"`
	Actor       string   `json:"actor"` // as records name it
	Role        string   `json:"role"`  // the same as Preset, its earlier name
	Preset      string   `json:"preset"`
	Wanted      []string `json:"wanted"`
	Scopes      []string `json:"scopes"`
	MachineAccessView
	SSHKeys []SSHKeyView     `json:"ssh_keys,omitempty"`
	Tokens  []AgentTokenView `json:"tokens,omitempty"`
	Grants  []GrantView      `json:"grants,omitempty"`
	Client  string           `json:"client,omitempty"`
	// Disabled is an agent whose every credential is refused until it is enabled; Scopes says what it may do then.
	Disabled bool `json:"disabled,omitempty"`
	// Directory says that the agent is shown the names of what its owner has and it was not given (store.Agent).
	Directory bool `json:"directory"`
	// Callback is where Beacon sends it what people and agents do (activity.go); nil: nowhere.
	Callback  *CallbackView `json:"callback,omitempty"`
	Created   time.Time     `json:"created"`
	CreatedBy string        `json:"created_by,omitempty"`
	Ends      time.Time     `json:"until,omitzero"` // when the agent ends, with every credential it has
	Version   int64         `json:"version"`
}

// Snippet is a ready-made way to connect an agent: a command or a configuration block.
type Snippet struct {
	Key   string `json:"key"`   // claude-code, codex, cursor, mcp, curl, ssh
	Title string `json:"title"` // what it is for, in English
	Text  string `json:"text"`
}

// AgentCreated is an agent just made, or given a new token, and what connects it: with the token's secret,
// shown once, or by signing in as the agent in the browser when there is none.
type AgentCreated struct {
	Agent  AgentView       `json:"agent"`
	Token  *AgentTokenView `json:"token,omitempty"`
	Secret string          `json:"secret,omitempty"`
	Connection
}

// Connection is what connects a client to Beacon as an agent. Address is where MCP clients find Beacon, and
// Private says that only a client on the same computer or network does (config.PrivateURL), so not one that
// somebody else hosts.
type Connection struct {
	Address  string    `json:"address"`
	Private  bool      `json:"private_address,omitempty"`
	Snippets []Snippet `json:"snippets,omitempty"`
}

// AgentInput makes an agent. DisplayName is what people read for its name, empty for the name itself. Owner
// defaults to the person making it; Preset to the strongest their role allows; TTL is its first token's lifetime
// (zero: no token, as for an OAuth client; store.NoEnd: without an end). Machines is its machine access, none unless given; Forever names the
// machines whose end, if they had one, goes. Until is when the agent ends (zero: it does not).
type AgentInput struct {
	Name        string
	DisplayName string
	Owner       string
	Preset      string
	Scopes      []string // PresetCustom only; see checkCustom
	Machines    store.MachineAccess
	Forever     []string
	SSHKeys     []string // authorized_keys lines
	TTL         time.Duration
	Until       time.Time
}

// UserChange changes an account; nil fields stay.
type UserChange struct {
	Role         *string `json:"role,omitempty"`
	Disabled     *bool   `json:"disabled,omitempty"`
	DisplayName  *string `json:"display_name,omitempty"`
	FeishuOpenID *string `json:"feishu_open_id,omitempty"`
	// Email gives the person an email address ("" removes it), unconfirmed until they open the link
	// sent there (SetEmail).
	Email *string `json:"email,omitempty"`
	// IfVersion is the version the account was read at (store.CheckVersion).
	IfVersion *int64 `json:"if_version,omitempty"`
}

// roleName is how the chat names a role.
func (b *Bridge) roleName(role string) string { return roleWord(b.rt().Lang, role) }

// presetName is how the chat names an agent's preset.
func (b *Bridge) presetName(preset string) string { return roleWord(b.rt().Lang, preset) }

// Recheck closes what is open on the SSH channel for whoever may no longer reach it (Deps.Recheck).
func (b *Bridge) Recheck() {
	if b.d.Recheck != nil {
		b.d.Recheck()
	}
}

// caller resolves who acts, afresh.
func (b *Bridge) caller(who Actor) (store.Principal, bool) {
	if who.Key == "" {
		return store.Principal{}, false
	}
	return b.d.Store.PrincipalWith(who.Key, who.Cred)
}

// admin reports whether who may manage identities: the local command line, or whoever holds accounts:write
// now: an owner, an agent whose preset and person's role give it, a token of its own. What they give, and
// whom they act on, is held to what they hold besides (withinRole, withinCaller, mayEquip, mayTakeOver).
func (b *Bridge) admin(who Actor) bool {
	if cliActor(who) {
		return true
	}
	p, ok := b.caller(who)
	return ok && p.Has("accounts:write")
}

// needsAdmin is nil for an admin; what names the operation in the refusal.
func (b *Bridge) needsAdmin(who Actor, what string) error {
	if b.admin(who) {
		return nil
	}
	return b.notAdmin(who, what)
}

// notAdmin refuses who, who is no admin, and says how to ask to be one.
func (b *Bridge) notAdmin(who Actor, what string) error {
	return fmt.Errorf("%w: %s needs accounts:write, which an owner has, and an agent or a token that was given it%s", ErrForbidden, what, b.requestHint(who))
}

// requestHint ends a refusal of who for lack of a role or access: how to ask for it (store.Principal.RequestHint).
func (b *Bridge) requestHint(who Actor) string {
	p, _ := b.caller(who) // nobody asks for nothing
	return p.RequestHint()
}

// mayTakeOver reports whether who may get hold of someone else's way in: a password reset link, second
// factors taken off, the address their links go to, a credential of another agent. Whoever has it does all
// that person or agent may do, in the vault too, which no scope measures. So an agent does it only when it
// administers (store.Principal.Administers), as a person does only as an owner. It is asked besides admin
// and the ceilings.
func (b *Bridge) mayTakeOver(who Actor, what string) error {
	if p, ok := b.caller(who); cliActor(who) || ok && (p.Agent == "" || p.Administers()) {
		return nil
	}
	return fmt.Errorf("%w: %s needs an agent with the owner role, whose own person is an owner%s", ErrForbidden, what, b.requestHint(who))
}

// mayTakeOverPerson is mayTakeOver for the way in of one person, a: who has it uses what the access rules give
// that person, by name, through their groups and as one of everyone, so whoever gets hold of it must be able
// to give all of that (withinRole).
func (b *Bridge) mayTakeOverPerson(who Actor, a store.Account, what string) error {
	if err := b.mayTakeOver(who, what); err != nil {
		return err
	}
	subjects := []string{store.Subject{Kind: store.SubjectPerson, Name: a.Username}.Key()}
	for _, g := range b.d.Store.UserGroupsOf(a.Username) {
		subjects = append(subjects, store.Subject{Kind: store.SubjectGroup, Name: g}.Key())
	}
	return b.withinRole(who, a.Role, subjects...)
}

// mayManage reports whether who may manage the agents of owner: an admin, or owner themself. One's own
// agents are a person's to manage: an agent without accounts:write manages neither itself nor its siblings.
func (b *Bridge) mayManage(who Actor, owner string) bool {
	if b.admin(who) {
		return true
	}
	p, ok := b.caller(who)
	return ok && p.Person() && p.User == owner
}

// manageableAgent is the agent called name, for who may manage it. Permission comes before existence:
// a caller who is not an admin gets ErrForbidden alike for another person's agent and for a name that
// no agent has, so that the answer tells them nothing about what exists. An admin learns that an agent
// does not exist (store.ErrNotFound).
func (b *Bridge) manageableAgent(who Actor, name string) (store.Agent, error) {
	if !b.admin(who) {
		p, ok := b.caller(who)
		if !ok || !p.Person() {
			return store.Agent{}, b.notAdmin(who, "managing agents")
		}
		a, found := b.d.Store.Agent(name)
		if !found || a.Owner != p.User {
			return store.Agent{}, fmt.Errorf("%w: you manage only your own agents, and %q is not one of them", ErrForbidden, name)
		}
		return a, nil
	}
	a, ok := b.d.Store.Agent(name)
	if !ok {
		return store.Agent{}, fmt.Errorf("%w: no agent %q", store.ErrNotFound, name)
	}
	return a, nil
}

// linkMaker is who makes an invitation or a reset link, as the link records it: the command line, or
// the principal the caller is. The link works only while that principal could still make it.
func linkMaker(who Actor) store.LinkMaker {
	if cliActor(who) {
		return store.LinkMaker{Name: who.Name, Key: store.LinkCLI}
	}
	return store.LinkMaker{Name: who.Name, Key: who.Key, Cred: who.Cred}
}

// withinRole reports whether who may act on an account with role, or give someone that role: the
// command line may; anyone else, read afresh, must be able to give the role (store.Reach.GivesRole): hold
// every scope it gives, and reach what it brings with it. So an agent or a token with accounts:write but less
// than an owner's scopes cannot invite an owner, reset an owner's password or change an owner; only an owner,
// or an agent that administers and reaches all that an owner does, gives or acts on the owner role; and a role
// that uses machines is given or acted on only by a caller with every machine as every account, and with what
// the access rules give everyone, and each of subjects besides (mayTakeOverPerson). It changes nothing.
func (b *Bridge) withinRole(who Actor, role string, subjects ...string) error {
	if cliActor(who) {
		return nil
	}
	caller, ok := b.caller(who)
	if !ok {
		return ErrForbidden
	}
	switch err := b.d.Store.Reach(caller).GivesRole(role, append(subjects, store.SubjectEveryone)...); {
	case errors.Is(err, store.ErrNotHeld):
		_, scope, _ := strings.Cut(err.Error(), ": ")
		return fmt.Errorf("%w: the %s role gives %s, which you do not hold", ErrForbidden, role, scope)
	case errors.Is(err, store.ErrRoleReach):
		return fmt.Errorf("%w: the %s role: %w", ErrForbidden, role, err)
	case err != nil:
		return fmt.Errorf("%w: %v", ErrForbidden, err) //nolint:errorlint // one wrapped error is enough
	}
	return nil
}

// ErrRecentSignIn refuses a person whose session is older than the recent sign-in window. What they give an
// agent here outlasts the session and may do what only their password opens: an agent with the owner role
// exports every collection with its token alone.
var ErrRecentSignIn = errors.New("this needs a recent sign-in; enter your password again (POST /api/v1/sign-in/confirm)")

// recently is nil for a caller who may give an agent a token, an SSH key, the owner preset or a scope it did
// not have: a person who signed in recently (Actor.Recent), or anyone who is no person, whose credential is
// the proof: an agent, a token of its own, beacon on the host.
func (b *Bridge) recently(who Actor) error {
	if p, ok := b.caller(who); ok && p.Person() && !who.Recent {
		return ErrRecentSignIn
	}
	return nil
}

// mayEquip reports whether who may give agent a a new credential (a token) or an SSH key: its owner, a
// person; beacon on the host; or a caller, read afresh, that holds every scope the agent's preset asks
// for and reaches what the agent's rules reach, clusters and databases too. The owner preset asks for a
// caller that administers, and so does an agent for another's credential (mayTakeOver). So a new
// credential never carries more than whoever made it holds, now or after the owner's role changes; and as
// nobody holds another person's own vault, whatever they administer, nobody but its person gives one to an
// agent that opens it (mayOpen). It changes nothing.
func (b *Bridge) mayEquip(who Actor, a store.Agent) error {
	if cliActor(who) {
		return nil
	}
	p, ok := b.caller(who)
	if !ok {
		return ErrForbidden
	}
	if p.Person() && p.User == a.Owner {
		return nil
	}
	if err := b.mayOpen(who, a); err != nil {
		return err
	}
	wanted := a.Wanted()
	if p.Agent != "" {
		if p.Agent != a.Name {
			if err := b.mayTakeOver(who, "giving another agent a credential"); err != nil {
				return err
			}
		}
		wanted = store.AgentScopes(a.Preset, a.Scopes)
	}
	for _, sc := range wanted {
		if err := b.givesScope(p, sc); err != nil {
			return fmt.Errorf("%w: agent %s may use %s, which you do not hold; its owner, an owner, or beacon on the host gives it a credential", ErrForbidden, a.Name, sc)
		}
	}
	if err := b.withinEnd(p, a.Ends); err != nil {
		return err
	}
	if a.Preset == store.PresetOwner && !p.Administers() {
		return fmt.Errorf("%w: agent %s administers Beacon, which you do not; its owner, an owner, or beacon on the host gives it a credential", ErrForbidden, a.Name)
	}
	if !a.Live(b.now()).Within(p.MachineAccess) {
		return fmt.Errorf("%w: agent %s reaches machines you do not (%s); its owner, an owner, or beacon on the host gives it a credential", ErrForbidden, a.Name, a.Live(b.now()).Summary())
	}
	if p.Agent != "" {
		if err := b.givesRules(p, store.Subject{Kind: store.SubjectAgent, Name: a.Name}); err != nil {
			return fmt.Errorf("%w; the owner of agent %s, an owner, or beacon on the host gives it a credential", err, a.Name)
		}
	}
	return nil
}

// withinEnd reports whether p may let an agent last until end (zero: without one): an agent that ends lets none
// last longer than itself, or it would outlast its own end by another name.
func (b *Bridge) withinEnd(p store.Principal, end time.Time) error {
	if p.Agent == "" {
		return nil
	}
	if a, ok := b.d.Store.Agent(p.Agent); ok && !a.Ends.IsZero() && (end.IsZero() || end.After(a.Ends)) {
		return fmt.Errorf("%w: you end at %s, and no agent you make or equip lasts longer", ErrForbidden, a.Ends.Format(time.RFC3339))
	}
	return nil
}

// withinEndOf reports whether who may give a credential the lifetime ttl, as far as who ends: an agent that ends
// gives none without an end (store.NoEnd), itself included. A lifetime with an end is cut to the agent's that gets
// it, which is no later than the end of an agent that gives it (withinEnd).
func (b *Bridge) withinEndOf(who Actor, ttl time.Duration) error {
	p, ok := b.caller(who)
	if !ok || p.Agent == "" || ttl != store.NoEnd {
		return nil
	}
	if a, ok := b.d.Store.Agent(p.Agent); ok && !a.Ends.IsZero() {
		return fmt.Errorf("%w: you end at %s, and no credential you give lasts longer", ErrForbidden, a.Ends.Format(time.RFC3339))
	}
	return nil
}

// mayOpen reports whether who may have a credential of agent a as far as the vault goes: while the agent
// holds a grant on its person's own vault, or on an item in it, or is shown the names in it (the directory), that
// is that person, the agent itself, and beacon on the host, which holds the vault's key anyway. It changes nothing.
func (b *Bridge) mayOpen(who Actor, a store.Agent) error {
	if cliActor(who) {
		return nil
	}
	if p, ok := b.caller(who); ok && (p.Person() && p.User == a.Owner || p.Agent == a.Name) {
		return nil
	}
	if a.Directory {
		return fmt.Errorf("%w: agent %s is shown the names in the personal vault of %s, which nobody else sees; only %s gives it a credential", ErrForbidden, a.Name, a.Owner, a.Owner)
	}
	holds := b.personal.Load()
	if holds == nil {
		return nil
	}
	switch personal, err := (*holds)(a); {
	case err != nil:
		return fmt.Errorf("%w: the vault cannot say now whether agent %s opens the personal vault of %s; until it can, only %s gives it a credential", ErrForbidden, a.Name, a.Owner, a.Owner)
	case personal:
		return fmt.Errorf("%w: agent %s opens the personal vault of %s, which nobody else may open; only %s gives it a credential", ErrForbidden, a.Name, a.Owner, a.Owner)
	}
	return nil
}

// mayShow reports whether who may show agent a the directory (store.Directory, vault.Directory): the names of what
// its owner has, those in their own vault among them. Nobody else holds these, whatever they administer, so it is
// that person, beacon on the host, or another agent of theirs that is shown it and manages agents. So no agent
// shows it to itself, by way of another agent either. It changes nothing.
func (b *Bridge) mayShow(who Actor, a store.Agent) error {
	if cliActor(who) {
		return nil
	}
	p, ok := b.caller(who)
	if ok && p.User == a.Owner {
		if p.Person() {
			return nil
		}
		if own, found := b.d.Store.Agent(p.Agent); found && own.Directory {
			return nil
		}
	}
	hint := ""
	if p.Agent != "" && p.User == a.Owner { // which asks to be shown it itself
		hint = p.RequestHint()
	}
	return fmt.Errorf("%w: this shows the names in the personal vault of %s, who alone decides it, on the agent's page%s", ErrForbidden, a.Owner, hint)
}

// givesRules reports whether p may give what every access rule gives that names subject and is switched on,
// those that begin later too: what joining a group, or a credential of an agent, brings with it.
func (b *Bridge) givesRules(p store.Principal, subject store.Subject) error {
	reach := b.d.Store.Reach(p)
	for _, r := range b.d.Store.AccessRules() {
		if r.Disabled || !r.ValidUntil.IsZero() && !b.now().Before(r.ValidUntil) || !r.Matches(subject.Key()) {
			continue
		}
		if err := reach.Gives(r); err != nil {
			return fmt.Errorf("%w: %v", ErrForbidden, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	return nil
}

// checkCustom reports whether scopes may be an agent's custom scopes, set by who may manage it: at least
// one, each a scope of people (store.PeopleScopes), each within the agent's owner's role, and, except for
// the command line, each a scope the caller itself holds, but store.VaultScope, which any person may choose
// for an agent they manage (freeVault). It changes nothing.
func (b *Bridge) checkCustom(who Actor, owner store.Account, scopes []string) error {
	if !b.mayManage(who, owner.Username) {
		return b.notAdmin(who, "setting the scopes of someone's agent")
	}
	if len(scopes) == 0 {
		return fmt.Errorf("%w: a custom agent needs at least one scope", ErrBadInput)
	}
	caller, _ := b.caller(who)
	allowed := append(store.RoleScopes(owner.Role), store.VaultScope)
	for _, sc := range scopes {
		if !slices.Contains(store.PeopleScopes, sc) {
			return fmt.Errorf("%w: an agent's scope is one of the people's scopes, not %q", ErrBadInput, sc)
		}
		if !slices.Contains(allowed, sc) {
			return fmt.Errorf("%w: %s gives more than %s's role (%s) allows", ErrBadInput, sc, owner.Username, owner.Role)
		}
		if !cliActor(who) && !freeVault(caller, store.PresetCustom, sc) {
			if err := b.givesScope(caller, sc); err != nil {
				return err
			}
		}
	}
	return nil
}

// consoleURL is the address of the console's page for a one-time code.
func (b *Bridge) consoleURL(page, code string) string {
	return b.apiURL("/workspace" + page + "?code=" + url.QueryEscape(code))
}

func linkView(l store.AccountLink, u string) LinkView {
	return LinkView{ID: l.ID(), Kind: l.Kind, Role: l.Role, Note: l.Note, User: l.User, URL: u, Created: l.Created, CreatedBy: l.CreatedBy, Expires: l.Expires,
		Email: l.Email}
}

// userView is an account as people see it, with the machines its access rules give it now (none while it is
// disabled), not the most its role would let them give.
func (b *Bridge) userView(a store.Account) UserView {
	access := store.NamedAccess()
	if p, ok := b.d.Store.AccountPrincipal(a.Username); ok {
		access = p.MachineAccess
	}
	v := UserView{Username: a.Username, DisplayName: a.DisplayName, Role: a.Role, FeishuOpenID: a.FeishuOpenID, Created: a.Created,
		CreatedBy: a.CreatedBy, LastSignIn: a.LastSignIn, Disabled: a.Disabled, TwoFactor: a.HasSecondFactor(), MachineAccessView: AccessView(access.Live(b.now())),
		Email: a.Email, EmailVerified: mail.Confirmed(a), Version: a.Version}
	for _, ag := range b.d.Store.Agents(a.Username) {
		v.Agents = append(v.Agents, ag.Name)
	}
	return v
}

// UserViewOf is an account as the API shows it.
func (b *Bridge) UserViewOf(a store.Account) UserView { return b.userView(a) }

// ---- accounts

// Users lists the accounts and the pending invitations; for an admin only.
func (b *Bridge) Users(who Actor) ([]UserView, []LinkView, error) {
	if err := b.needsAdmin(who, "listing people"); err != nil {
		return nil, nil, err
	}
	users := []UserView{}
	for _, a := range b.d.Store.Accounts() {
		users = append(users, b.userView(a))
	}
	invs := []LinkView{}
	for _, l := range b.d.Store.Invitations() {
		invs = append(invs, linkView(l, ""))
	}
	return users, invs, nil
}

// User returns one account; for an admin, or the person themself.
func (b *Bridge) User(who Actor, username string) (UserView, error) {
	if !b.mayManage(who, username) {
		return UserView{}, ErrForbidden
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return UserView{}, fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	return b.userView(a), nil
}

// Invite makes an invitation to join with role, valid for a day; the link is shown only now. The caller
// must hold every scope of the role and reach what it reaches (withinRole), and the invitation works
// only while it still does. It is made with its audit entry, or not at all (ErrUnrecorded). InviteWith
// may also send it by email (email.go).
func (b *Bridge) Invite(ctx context.Context, who Actor, role, note string) (LinkView, error) {
	return b.InviteWith(ctx, who, InviteInput{Role: role, Note: note})
}

// WithdrawLink deletes a pending invitation or password reset link, by its ID (LinkView.ID), for an
// admin. Withdrawing only takes access away, so any admin may.
func (b *Bridge) WithdrawLink(ctx context.Context, who Actor, id string) (LinkView, error) {
	if err := b.needsAdmin(who, "withdrawing a link"); err != nil {
		return LinkView{}, err
	}
	l, err := b.d.Store.WithdrawLink(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return LinkView{}, fmt.Errorf("%w: no pending link %q", store.ErrNotFound, id)
		}
		return LinkView{}, err
	}
	if l.Kind == store.LinkReset {
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_reset_withdraw", Target: l.User, Detail: id})
		b.echo(ctx, b.t("%s withdrew a password reset link for %s via %s", who.Name, l.User, b.viaName(who.Via)))
		return linkView(l, ""), nil
	}
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_invite_withdraw", Target: id, Detail: l.Role})
	b.echo(ctx, b.t("%s withdrew an invitation via %s", who.Name, b.viaName(who.Via)))
	return linkView(l, ""), nil
}

// ResetLinks lists the password reset links that still work, the newest first; for an admin only. Their
// codes are never shown again.
func (b *Bridge) ResetLinks(who Actor) ([]LinkView, error) {
	if err := b.needsAdmin(who, "listing reset links"); err != nil {
		return nil, err
	}
	out := []LinkView{}
	for _, l := range b.d.Store.ResetLinks() {
		out = append(out, linkView(l, ""))
	}
	return out, nil
}

// UpdateUser changes someone's role, display name or contact, or disables or enables them. A lowered role
// or a disabled account limits their sessions and agents at once, and withdraws the links they made;
// Beacon always keeps an enabled owner. The caller must hold every scope of the account's role, and of
// the role it is given, and reach what those reach (withinRole). A raised role or an enabled account is
// written with its audit entry, or not at all (ErrUnrecorded); an account that changed meanwhile is
// refused, to be looked at again.
func (b *Bridge) UpdateUser(ctx context.Context, who Actor, username string, ch UserChange) (UserView, error) {
	if err := b.needsAdmin(who, "changing people"); err != nil {
		return UserView{}, err
	}
	before, ok := b.d.Store.Account(username)
	if !ok {
		return UserView{}, fmt.Errorf("%w: no account %q", store.ErrNotFound, username)
	}
	if err := store.CheckVersion(ch.IfVersion, before.Version); err != nil {
		return UserView{}, err
	}
	if ch.Email != nil {
		if _, err := store.CleanEmail(*ch.Email); err != nil {
			return UserView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	recorded := map[string]bool{} // the entries written with the change
	a, err := b.d.Store.UpdateAccountRecorded(username, func(a *store.Account) error {
		if err := store.CheckVersion(ch.IfVersion, a.Version); err != nil {
			return err
		}
		if a.Role != before.Role || a.Disabled != before.Disabled {
			return fmt.Errorf("%w: %s changed meanwhile; look again and retry", ErrBadInput, username)
		}
		if err := b.withinRole(who, a.Role); err != nil {
			return err
		}
		if ch.Role != nil {
			if store.ValidRole(*ch.Role) {
				if err := b.withinRole(who, *ch.Role); err != nil {
					return err
				}
			}
			a.Role = *ch.Role
		}
		if ch.Disabled != nil {
			a.Disabled = *ch.Disabled
		}
		if ch.DisplayName != nil {
			a.DisplayName = *ch.DisplayName
		}
		if ch.FeishuOpenID != nil {
			id := strings.TrimSpace(*ch.FeishuOpenID)
			if len(id) > 64 || strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r > '~' }) {
				return errors.New("a Feishu open_id is up to 64 printable characters")
			}
			a.FeishuOpenID = id
		}
		return nil
	}, func(prev, after store.Account) []store.AuditEntry {
		var out []store.AuditEntry
		if store.RoleRaised(prev.Role, after.Role) {
			out = append(out, store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_role", Target: username, Detail: prev.Role + " -> " + after.Role})
			recorded["user_role"] = true
		}
		if prev.Disabled && !after.Disabled {
			out = append(out, store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_enable", Target: username})
			recorded["user_enable"] = true
		}
		return out
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return UserView{}, unrecorded("user_change", username)
	case errors.Is(err, store.ErrLastOwner), errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrConflict), errors.Is(err, ErrBadInput), errors.Is(err, ErrForbidden):
		return UserView{}, err
	case err != nil:
		return UserView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.Recheck() // a lowered role or a disabled account limits the agents at once
	via := b.viaName(who.Via)
	if a.Role != before.Role {
		if !recorded["user_role"] {
			_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_role", Target: username, Detail: before.Role + " -> " + a.Role})
		}
		b.echo(ctx, b.t("%s changed the role of %s to %s via %s", who.Name, username, b.roleName(a.Role), via))
	}
	if a.Disabled != before.Disabled {
		action, text := "user_enable", b.t("%s enabled %s via %s", who.Name, username, via)
		if a.Disabled {
			action, text = "user_disable", b.t("%s disabled %s via %s", who.Name, username, via)
		}
		if !recorded[action] {
			_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: action, Target: username})
		}
		b.echo(ctx, text)
	}
	if a.DisplayName != before.DisplayName || a.FeishuOpenID != before.FeishuOpenID {
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_update", Target: username})
	}
	if ch.Email != nil {
		var ifVersion *int64
		if ch.IfVersion != nil { // the address is a write of its own, held to what the one above left
			ifVersion = &a.Version
		}
		return b.setEmail(ctx, who, username, *ch.Email, ifVersion)
	}
	return b.userView(a), nil
}

// ResetLink makes a one-time link, valid 30 minutes, with which username chooses a new password. The
// caller must hold every scope of the account's role and reach what the person reaches, an agent must
// administer (mayTakeOverPerson), and the link works only while they still do. It is made with its
// audit entry, or not at all (ErrUnrecorded).
func (b *Bridge) ResetLink(ctx context.Context, who Actor, username string) (LinkView, error) {
	if err := b.needsAdmin(who, "resetting a password"); err != nil {
		return LinkView{}, err
	}
	a, ok := b.d.Store.Account(username)
	if !ok {
		return LinkView{}, store.ErrNotFound
	}
	if err := b.mayTakeOverPerson(who, a, "resetting a password"); err != nil {
		return LinkView{}, err
	}
	code, l, err := b.d.Store.CreateResetLinkRecorded(username, linkMaker(who), func(store.AccountLink) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_reset_link", Target: username}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return LinkView{}, unrecorded("user_reset_link", username)
	case err != nil:
		return LinkView{}, err
	}
	b.echo(ctx, b.t("%s made a password reset link for %s via %s", who.Name, username, b.viaName(who.Via)))
	return linkView(l, b.consoleURL("/reset", code)), nil
}

// SetupLink makes the one-time link that creates the first account, an owner, valid 30 minutes; only
// while Beacon has no account (store.ErrHasAccounts). via is start (written to the log) or cli.
func (b *Bridge) SetupLink(via string) (LinkView, error) {
	code, l, err := b.d.Store.CreateSetupLink()
	if err != nil {
		return LinkView{}, err
	}
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: "beacon", Via: via, Action: "setup_link", Detail: "expires " + l.Expires.Format(time.RFC3339)})
	return linkView(l, b.consoleURL("/setup", code)), nil
}

// joinAction is the audit action of joining as a: setup for the first owner, user_join for the others.
func joinAction(a store.Account) string {
	if a.CreatedBy == "setup" {
		return "setup"
	}
	return "user_join"
}

// Join creates an account with a setup link or an invitation. The account is made with its audit entry,
// or not at all (ErrUnrecorded), and the link then still works.
func (b *Bridge) Join(ctx context.Context, code, username, displayName, password string) (store.Account, error) {
	a, err := b.d.Store.JoinRecorded(code, username, displayName, password, func(a store.Account) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: a.Username, Via: "console", Action: joinAction(a), Target: a.Username, Detail: a.Role}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return store.Account{}, unrecorded("user_join", username)
	case err != nil:
		return store.Account{}, err
	}
	if joinAction(a) == "setup" {
		b.echo(ctx, b.t("%s set Beacon up and is its first owner", a.Username))
	} else {
		b.echo(ctx, b.t("%s joined Beacon as %s, invited by %s", a.Username, b.roleName(a.Role), a.CreatedBy))
	}
	return a, nil
}

// Reset gives an account a new password with a reset link (store.ResetAccount): its console sessions and
// the OAuth sign-ins of its agents end, its own SSH keys are removed, and what those had open on machines
// is closed. With revokeTokens the tokens of its agents are revoked too; otherwise they keep working.
func (b *Bridge) Reset(ctx context.Context, code, password string, revokeTokens bool) (store.Account, error) {
	a, keys, passkeys, err := b.d.Store.ResetAccount(code, password)
	if err != nil {
		return store.Account{}, err
	}
	var revoked []string
	if revokeTokens {
		for _, t := range b.PersonTokens(a.Username) {
			if b.d.Store.RevokeToken(t.Name) == nil {
				revoked = append(revoked, t.Name)
			}
		}
	}
	b.Recheck()
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: a.Username, Via: "console", Action: "user_reset", Target: a.Username})
	b.echo(ctx, b.t("%s chose a new password with a reset link", a.Username))
	b.notify(ctx, a.Username, mail.Notice{Kind: mail.NoticePassword, ResetLink: true})
	for _, name := range revoked {
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: a.Username, Via: "console", Action: "revoke_token", Target: name, Detail: "with a password reset"})
	}
	if len(revoked) > 0 {
		b.echo(ctx, b.t("%s revoked the tokens of their agents with the reset: %s", a.Username, strings.Join(revoked, ", ")))
	}
	var removed []string
	for _, k := range keys {
		removed = append(removed, k.Fingerprint)
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: a.Username, Via: "console", Action: "ssh_key_remove", Target: a.Username, Detail: k.Fingerprint + " with a password reset"})
	}
	if len(removed) > 0 {
		b.echo(ctx, b.t("The reset removed the SSH keys of %s: %s", a.Username, strings.Join(removed, ", ")))
	}
	var names []string
	for _, k := range passkeys {
		names = append(names, k.Name)
		_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: a.Username, Via: "console", Action: "webauthn_remove", Target: a.Username, Detail: k.Name + " with a password reset"})
	}
	if len(names) > 0 {
		b.echo(ctx, b.t("The reset removed the passkeys and security keys of %s: %s", a.Username, strings.Join(names, ", ")))
	}
	return a, nil
}

// PersonTokens lists the static tokens of a person's agents that have not expired: what a new password
// leaves working.
func (b *Bridge) PersonTokens(username string) []store.Token {
	var out []store.Token
	now := b.now()
	for _, ag := range b.d.Store.Agents(username) {
		for _, t := range b.d.Store.AgentTokens(ag.Name) {
			if !t.Expired(now) {
				out = append(out, t)
			}
		}
	}
	return out
}

// ChangePassword changes the caller's own password; the console session keep stays signed in. The
// person's confirmed address is told.
func (b *Bridge) ChangePassword(ctx context.Context, who Actor, current, password, keep string) error {
	p, ok := b.caller(who)
	if !ok || !p.Person() {
		return errPersonOnly
	}
	if err := b.d.Store.ChangePassword(p.User, current, password, keep); err != nil {
		return err
	}
	b.Recheck() // the OAuth sign-ins of their agents ended, and so does what those had open on machines
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_password", Target: p.User})
	b.notify(ctx, p.User, mail.Notice{Kind: mail.NoticePassword})
	return nil
}

// UpdateProfile updates the signed-in person's own display name.
func (b *Bridge) UpdateProfile(_ context.Context, who Actor, displayName string) (UserView, error) {
	p, ok := b.caller(who)
	if !ok || !p.Person() {
		return UserView{}, errPersonOnly
	}
	displayName = strings.TrimSpace(displayName)
	a, err := b.d.Store.UpdateAccountRecorded(p.User, func(a *store.Account) error {
		a.DisplayName = displayName
		return nil
	}, func(_, after store.Account) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "user_profile", Target: p.User, Detail: after.DisplayName}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return UserView{}, unrecorded("user_profile", p.User)
	case err != nil:
		return UserView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	return b.userView(a), nil
}

// ---- agents

func (b *Bridge) agentView(a store.Agent) AgentView {
	v := AgentView{Name: a.Name, DisplayName: a.DisplayName, Owner: a.Owner, Actor: a.Owner + " / " + a.Name, Role: a.Preset, Preset: a.Preset, Wanted: a.Wanted(), Scopes: []string{},
		MachineAccessView: AccessView(a.MachineAccess), Client: a.Client, Disabled: a.Disabled, Directory: a.Directory, Callback: b.callbackOf(a.Name), Created: a.Created, CreatedBy: a.CreatedBy, Ends: a.Ends, Version: a.Version}
	if p, ok := b.d.Store.AgentPrincipalAnyway(a.Name); ok {
		v.Scopes = append(v.Scopes, p.Scopes...)
	}
	for _, k := range a.SSHKeys {
		v.SSHKeys = append(v.SSHKeys, SSHKeyView(k))
	}
	for _, t := range b.d.Store.AgentTokens(a.Name) {
		v.Tokens = append(v.Tokens, AgentTokenView{Name: t.Name, Created: t.Created, Expires: a.EndOf(t.Expires), Lifetime: store.FormatTTL(t.Lifetime), Renewed: t.Renewed})
	}
	for _, g := range b.d.Store.Grants(a.Name) {
		gv := GrantView{ID: g.ID, Client: g.ClientName, Scope: g.Scope, Preset: a.Preset, MachineAccessView: v.MachineAccessView,
			Created: g.Created, LastUsed: g.LastUsed, Expires: a.EndOf(g.Expires)}
		if g.Preset != "" {
			gv.Preset, gv.Limited = g.Preset, true
		}
		if !g.IsAll() || a.IsEverything() && !g.IsEverything() { // from before all covered the clusters
			gv.MachineAccessView, gv.Limited = AccessView(g.MachineAccess), true
		}
		gv.Role = gv.Preset
		v.Grants = append(v.Grants, gv)
	}
	return v
}

// Agents lists the agents who may see: an admin everyone's (or owner's), a person their own.
func (b *Bridge) Agents(who Actor, owner string) ([]AgentView, error) {
	if !b.admin(who) {
		p, ok := b.caller(who)
		if !ok || !p.Person() || (owner != "" && owner != p.User) {
			return nil, b.notAdmin(who, "listing someone's agents")
		}
		owner = p.User
	}
	out := []AgentView{}
	for _, a := range b.d.Store.Agents(owner) {
		out = append(out, b.agentView(a))
	}
	return out, nil
}

// AgentNames are the display names of the agents that p, a person, reads of, by the name records have, for the
// console to show in its place: everybody's for whoever manages agents or reads every record; for anyone else their
// own agents', and those of the agents that raised or handled an alert, whose names whoever reads alerts sees.
func (b *Bridge) AgentNames(p store.Principal) map[string]string {
	all := p.Has("accounts:write") || p.ReadsEveryRecord()
	out, others := map[string]string{}, map[string]string{}
	for _, a := range b.d.Store.Agents("") {
		switch actor := a.Owner + " / " + a.Name; {
		case a.DisplayName == "":
		case all || a.Owner == p.User:
			out[actor] = a.DisplayName
		default:
			others[actor] = a.DisplayName
		}
	}
	if len(others) == 0 || !p.Has("status:read") {
		return out
	}
	see := func(actor string) {
		if name, ok := others[actor]; ok {
			out[actor] = name
		}
	}
	for _, g := range b.d.Store.Groups() {
		see(raisedBy(&g))
		for _, a := range g.PriorAcks {
			see(a.By)
		}
		if g.Ack != nil {
			see(g.Ack.By)
		}
		if g.Silence != nil {
			see(g.Silence.By)
		}
		for _, n := range g.Notes {
			see(n.By)
		}
		for _, c := range g.Agents {
			see(c.By)
		}
	}
	return out
}

// Agent returns one agent, for its owner or an admin.
func (b *Bridge) Agent(who Actor, name string) (AgentView, error) {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return AgentView{}, err
	}
	return b.agentView(a), nil
}

// CreateAgent makes an agent for a person (in.Owner; by default the caller, or the person a calling agent
// acts for), with a first token when in.TTL is set, and returns the token's secret, shown once, with the
// snippets that connect it. Its end, in.Until, is no later than a calling agent's own (withinEnd). A person makes agents for themself; an admin for anyone. The preset may not exceed
// the owner's role. The preset's scopes, or custom ones (checkCustom), and the machine access must be within
// what the caller may give (withinCaller). With the owner preset, a token or a key, a person must have signed
// in recently (recently). The command line is exempt.
func (b *Bridge) CreateAgent(ctx context.Context, who Actor, in AgentInput) (AgentCreated, error) {
	if in.Owner == "" {
		if p, ok := b.caller(who); ok {
			in.Owner = p.User
		}
	}
	if !b.mayManage(who, in.Owner) {
		return AgentCreated{}, b.notAdmin(who, "making an agent for someone else")
	}
	owner, ok := b.d.Store.Account(in.Owner)
	if !ok {
		return AgentCreated{}, fmt.Errorf("%w: no account %q", store.ErrNotFound, in.Owner)
	}
	if in.Preset == "" {
		in.Preset = store.PresetFor(owner.Role)
	}
	if in.Preset == store.PresetCustom {
		if err := b.checkCustom(who, owner, in.Scopes); err != nil {
			return AgentCreated{}, err
		}
	} else if !store.PresetWithin(in.Preset, owner.Role) {
		return AgentCreated{}, fmt.Errorf("%w: the role %s gives more than %s's role (%s) allows; choose %s or less", ErrBadInput, in.Preset, owner.Username, owner.Role, store.PresetFor(owner.Role))
	}
	if in.Preset == store.PresetOwner || in.TTL != 0 || len(in.SSHKeys) > 0 {
		if err := b.recently(who); err != nil {
			return AgentCreated{}, err
		}
	}
	if err := b.withinEndOf(who, in.TTL); err != nil { // before the agent is made
		return AgentCreated{}, err
	}
	in.Machines = b.agentAccess(in.Machines, store.MachineAccess{}, in.Forever)
	var keys []store.SSHKey
	for _, line := range in.SSHKeys {
		k, err := store.ParseSSHKey(line)
		if err != nil {
			return AgentCreated{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
		}
		if b.d.Store.KeyHolder(k.Fingerprint) != "" {
			return AgentCreated{}, fmt.Errorf("%w: the key %s is already registered; use a key of the agent's own", ErrBadInput, k.Fingerprint)
		}
		if _, ok := b.d.Store.MachineByConnectorKey(k.Fingerprint); ok {
			return AgentCreated{}, fmt.Errorf("%w: the key %s is already registered; use a key of the agent's own", ErrBadInput, k.Fingerprint)
		}
		k.Added, k.Via = b.now().UTC(), b.d.Store.GrantOf(who.Cred)
		keys = append(keys, k)
	}
	// what who may give, the agent, its keys and its record are one write: a key taken meanwhile, or a
	// record that cannot be written, leaves no agent half made
	a, err := b.d.Store.CreateAgentRecorded(store.Agent{Name: in.Name, DisplayName: in.DisplayName, Owner: in.Owner, Preset: in.Preset, Scopes: in.Scopes, MachineAccess: in.Machines, Ends: in.Until, CreatedBy: who.Name}, keys,
		func() error {
			if p, ok := b.caller(who); ok {
				if err := b.withinEnd(p, in.Until); err != nil {
					return err
				}
			}
			return b.withinCaller(who, in.Preset, in.Scopes, in.Machines)
		},
		func(a store.Agent) []store.AuditEntry {
			return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "agent_create", Target: a.Name, Detail: a.Owner + " " + a.Preset + " " + a.String() + endText(a.Ends) + calledText("", a.DisplayName)}}
		})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return AgentCreated{}, unrecorded("agent_create", in.Name)
	case errors.Is(err, store.ErrExists), errors.Is(err, store.ErrDisplayNameTaken), errors.Is(err, ErrForbidden), errors.Is(err, ErrBadInput):
		return AgentCreated{}, err
	case err != nil:
		return AgentCreated{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.echo(ctx, b.t("%s made agent %s for %s (%s) via %s", who.Name, a.Name, a.Owner, b.presetName(a.Preset), b.viaName(who.Via)))
	if in.TTL != 0 {
		return b.issueAgentToken(ctx, who, a, in.TTL, func(a store.Agent) error { return b.mayOpen(who, a) })
	}
	return AgentCreated{Agent: b.agentView(a), Connection: b.Connection(a.Name, "")}, nil
}

// Connection is what connects a client as the agent called name: with the token secret, or by signing in as it
// without one.
func (b *Bridge) Connection(name, secret string) Connection {
	return Connection{Address: b.address() + "/mcp", Private: config.PrivateURL(b.rt().Config.PublicURL), Snippets: b.Snippets(secret, name)}
}

// AgentUpdate changes an agent. A nil field stays as it is. DisplayName is what people read for its name, empty
// for the name itself. Scopes is nil to keep them; a non-nil list sets the custom scopes (and is refused when it is
// empty). Scopes are applied only when the result is custom; a preset clears them. Machines is the new machine access; a machine it keeps keeps its end,
// and Forever names the machines whose end, if they had one, goes. Until is when the agent ends, the zero
// time when it no longer does. Disabled stops the agent, or lets it go on. Directory shows it the names of what
// its owner has and it was not given, or no longer.
type AgentUpdate struct {
	DisplayName *string
	Disabled    *bool
	Directory   *bool
	Preset      *string
	Machines    *store.MachineAccess
	Forever     []string
	Scopes      []string
	Until       *time.Time
	// IfVersion is the version the agent was read at (store.CheckVersion).
	IfVersion *int64
}

// UpdateAgent sets what an agent may do and the machines it reaches, for its owner or an admin. The
// preset may not exceed the owner's role. Custom scopes follow checkCustom: never beyond the owner's role
// or the caller's own scopes. A change that would give the agent a scope it did not want, the owner preset,
// or a machine it did not reach, must stay within what the caller holds; the owner preset and a custom scope
// it did not have also take a person's recent sign-in (recently), as a later end does, since it lets the
// agent's credentials work for longer: that is giving the agent what it has again, held to the caller as such,
// and an agent gives none a later end than its own (withinEnd). A person who moves the end takes the tokens
// that end with the agent along (store.UpdateAgentTokensRecorded). Every change holds from the agent's next
// request, whatever it signed in with. Narrowing keeps working. A refusal changes nothing and is not audited.
// The command line is exempt.
//
// Disabling narrows: at once every credential of the agent is refused, what it has open ends and what it
// saved no longer runs. Enabling gives back all of it, tokens and SSH keys included, so it is giving the agent
// a credential: a person's recent sign-in (recently) and what a new token for the agent as it will be asks for
// (mayEquip), which a later end asks for too, besides what a change that widens does. Showing the agent the
// directory is its owner's to do (mayShow), and whoever manages the agent stops it.
func (b *Bridge) UpdateAgent(ctx context.Context, who Actor, name string, up AgentUpdate) (AgentView, error) {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return AgentView{}, err
	}
	if err := store.CheckVersion(up.IfVersion, a.Version); err != nil {
		return AgentView{}, err
	}
	owner, ok := b.d.Store.Account(a.Owner)
	if !ok {
		return AgentView{}, ErrForbidden
	}
	disabled := a.Disabled
	if up.Disabled != nil {
		disabled = *up.Disabled
	}
	directory := a.Directory
	if up.Directory != nil {
		directory = *up.Directory
	}
	display := a.DisplayName
	if up.DisplayName != nil {
		display = *up.DisplayName
	}
	preset := a.Preset
	if up.Preset != nil && *up.Preset != "" {
		preset = *up.Preset
	}
	machines := a.Live(b.now()) // a named machine whose access has ended is not kept, nor counted as new
	if up.Machines != nil {
		machines = b.agentAccess(*up.Machines, a.Live(b.now()), up.Forever)
	}
	scopes := a.Scopes
	if preset == store.PresetCustom {
		// A list was sent, or the agent is moving onto custom: both are setting scopes, checked before
		// anything is written. An agent that is already custom and sends no list keeps its scopes.
		if up.Scopes != nil || a.Preset != store.PresetCustom {
			scopes = up.Scopes
			if err := b.checkCustom(who, owner, scopes); err != nil {
				return AgentView{}, err
			}
		}
	} else if !store.PresetWithin(preset, owner.Role) {
		return AgentView{}, beyondOwner(preset, owner)
	}
	until := a.Ends
	if up.Until != nil {
		until = up.Until.UTC()
	}
	later := !a.Ends.IsZero() && (until.IsZero() || until.After(a.Ends))
	enabling := a.Disabled && !disabled
	revives := enabling || later // what the agent signed in with before works again, or for longer
	if preset != a.Preset && preset == store.PresetOwner || preset == store.PresetCustom && gainsScope(a, scopes) || revives {
		if err := b.recently(who); err != nil {
			return AgentView{}, err
		}
	}
	// Only a change that gives the agent something new is held to the caller. Narrowing, or leaving it
	// as it is, stays allowed: the caller is not granting a scope or a machine.
	gives := revives || b.grantWidens(who, a, preset, scopes, machines)
	shows := directory && !a.Directory
	widens := gives || shows
	// A change that widens is written with its audit entry, or not at all, and held to the caller in the same
	// write; one that narrows is recorded afterwards, and goes ahead whatever the audit log says. The agent
	// read above must be the one changed: one that changed meanwhile is refused, to be looked at again.
	was, shown, called, before := a.Disabled, a.Directory, a.DisplayName, agentChangeText(a)
	entries := func(x store.Agent) (out []store.AuditEntry) {
		e := store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Target: name}
		if after := agentChangeText(x); after != before || x.DisplayName != called {
			e.Action, e.Detail = "agent_update", before+" -> "+after+calledText(called, x.DisplayName)
			out = append(out, e)
		}
		if x.Disabled != was {
			e.Action, e.Detail = "agent_enable", ""
			if x.Disabled {
				e.Action = "agent_disable"
			}
			out = append(out, e)
		}
		return out
	}
	update := b.d.Store.UpdateAgentRecorded
	if caller, _ := b.caller(who); cliActor(who) || caller.Person() {
		update = b.d.Store.UpdateAgentTokensRecorded
	}
	a, err = update(name, func(x *store.Agent) error {
		if err := store.CheckVersion(up.IfVersion, x.Version); err != nil {
			return err
		}
		if x.Disabled != was || x.DisplayName != called || agentChangeText(*x) != before {
			return fmt.Errorf("agent %s changed meanwhile; look again and retry", name)
		}
		if gives {
			if err := b.withinCaller(who, preset, scopes, machines); err != nil {
				return err
			}
		}
		if shows {
			if err := b.mayShow(who, *x); err != nil {
				return err
			}
		}
		x.DisplayName, x.Preset, x.MachineAccess, x.Ends, x.Disabled, x.Directory = display, preset, machines, until, disabled, directory
		if preset == store.PresetCustom {
			x.Scopes = scopes
		} else {
			x.Scopes = nil
		}
		if revives {
			return b.mayEquip(who, *x)
		}
		return nil
	}, func(_, x store.Agent) []store.AuditEntry {
		if !widens {
			return nil
		}
		return entries(x)
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return AgentView{}, unrecorded("agent_update", name)
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrDisplayNameTaken), errors.Is(err, ErrForbidden), errors.Is(err, ErrBadInput):
		return AgentView{}, err
	case err != nil:
		return AgentView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	changed := entries(a)
	if len(changed) == 0 {
		return b.agentView(a), nil
	}
	b.Recheck()
	for _, e := range changed {
		if !widens {
			_ = b.d.Store.Audit(e)
		}
		switch e.Action {
		case "agent_disable":
			b.echo(ctx, b.t("%s disabled agent %s via %s", who.Name, name, b.viaName(who.Via)))
		case "agent_enable":
			b.echo(ctx, b.t("%s enabled agent %s via %s", who.Name, name, b.viaName(who.Via)))
		default:
			switch a.DisplayName {
			case called:
			case "":
				b.echo(ctx, b.t("%s removed the display name of agent %s via %s", who.Name, name, b.viaName(who.Via)))
			default:
				b.echo(ctx, b.t("%s set the display name of agent %s to “%s” via %s", who.Name, name, a.DisplayName, b.viaName(who.Via)))
			}
			if a.Directory != shown {
				b.echo(ctx, b.t("%s set the visibility of agent %s to “%s” via %s", who.Name, name, b.visibility(a.Directory), b.viaName(who.Via)))
			}
			rest := a
			if rest.Directory = shown; agentChangeText(rest) != before {
				b.echo(ctx, b.t("%s changed agent %s to %s, %s, via %s", who.Name, name, b.presetName(a.Preset), b.accessWords(a.MachineAccess), b.viaName(who.Via)))
			}
		}
	}
	return b.agentView(a), nil
}

// gainsScope reports whether the custom scopes give agent a one it did not ask for before.
func gainsScope(a store.Agent, scopes []string) bool {
	had := a.Wanted()
	return slices.ContainsFunc(scopes, func(sc string) bool { return !slices.Contains(had, sc) })
}

// agentChangeText is an agent's preset, its custom scopes, its machines, its end and whether it is shown the
// directory, for the audit log.
func agentChangeText(a store.Agent) string {
	text := a.Preset
	if a.Preset == store.PresetCustom && len(a.Scopes) > 0 {
		text += " " + strings.Join(a.Scopes, ",")
	}
	text += " " + a.String() + endText(a.Ends)
	if a.Directory {
		text += ", with the directory"
	}
	return text
}

// calledText ends the audit entry of an agent whose display name is now called and was before: nothing when it
// stays. It stands last and quoted, since it is the only part of the detail that somebody chose the words of.
func calledText(before, called string) string {
	switch called {
	case before:
		return ""
	case "":
		return "; no display name"
	}
	return "; display name " + strconv.Quote(called)
}

// visibility is what an agent is shown the names of, with the directory or without, as the console says it.
func (b *Bridge) visibility(directory bool) string {
	if directory {
		return b.t("Names of everything its owner sees")
	}
	return b.t("Only what it was given")
}

// endText is an agent's end in an audit entry's detail; nothing without one.
func endText(until time.Time) string {
	if until.IsZero() {
		return ""
	}
	return " until " + until.UTC().Format(time.RFC3339)
}

// expiryText is when a token expires, in an audit entry's detail.
func expiryText(t time.Time) string {
	if t.IsZero() {
		return "without an end"
	}
	return "expires " + t.UTC().Format(time.DateOnly)
}

// NewAgentToken gives an agent another static token, for its owner, or an admin who holds what the
// agent may use (mayEquip), each signed in recently (recently). One given through an OAuth sign-in ends with that sign-in, at the latest.
// With the lifetime store.NoEnd it has no end of its own, which an agent that ends gives none (withinEndOf).
func (b *Bridge) NewAgentToken(ctx context.Context, who Actor, name string, ttl time.Duration) (AgentCreated, error) {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return AgentCreated{}, err
	}
	if err := b.recently(who); err != nil {
		return AgentCreated{}, err
	}
	return b.issueAgentToken(ctx, who, a, ttl, func(a store.Agent) error {
		if err := b.withinEndOf(who, ttl); err != nil {
			return err
		}
		return b.mayEquip(who, a)
	})
}

// SetTokenLifetime gives the agent's token called name another lifetime from now, store.NoEnd among them, for whoever
// may give that agent a token (NewAgentToken), and returns the token as a list shows it. Its secret stays. Whoever
// manages agents and not this one gets the answer of a token that is not there (store.ErrNotFound). Written with its
// audit entry, or not at all, and echoed to the chat.
func (b *Bridge) SetTokenLifetime(ctx context.Context, who Actor, name string, ttl time.Duration) (TokenListView, error) {
	if p, ok := b.caller(who); !b.admin(who) && (!ok || !p.Person()) { // before any token is looked up
		return TokenListView{}, b.notAdmin(who, "managing agents")
	}
	t, ok := b.token(name)
	if ok && t.Agent == "" && b.admin(who) {
		return TokenListView{}, fmt.Errorf("%w: token %s is no agent's; make another on the host", ErrBadInput, name)
	}
	var a store.Agent
	err := store.ErrNotFound
	if ok && t.Agent != "" {
		a, err = b.manageableAgent(who, t.Agent)
	}
	if err != nil {
		return TokenListView{}, fmt.Errorf("%w: no token %q whose lifetime you may change", store.ErrNotFound, name)
	}
	if err := b.recently(who); err != nil {
		return TokenListView{}, err
	}
	t, err = b.d.Store.SetTokenLifetimeRecorded(name, ttl, who.Cred, func(x store.Agent) error {
		if x.Name != a.Name {
			return fmt.Errorf("%w: token %s changed meanwhile; look again and retry", ErrBadInput, name)
		}
		if err := b.withinEndOf(who, ttl); err != nil {
			return err
		}
		return b.mayEquip(who, x)
	}, func(before, after store.Token) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "token_lifetime", Target: name,
			Detail: expiryText(before.Expires) + " -> " + expiryText(after.Expires)}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return TokenListView{}, unrecorded("token_lifetime", name)
	case errors.Is(err, store.ErrBeyondSignIn):
		return TokenListView{}, fmt.Errorf("%w: %w", ErrForbidden, err)
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrBadInput), errors.Is(err, store.ErrNotFound):
		return TokenListView{}, err
	case err != nil:
		return TokenListView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.Recheck() // it may end sooner than before
	if t.Expires.IsZero() {
		b.echo(ctx, b.t("%s changed token %s of agent %s to have no end, via %s", who.Name, name, a.Name, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s changed token %s of agent %s to expire %s, via %s", who.Name, name, a.Name, t.Expires.In(b.loc()).Format(time.DateOnly), b.viaName(who.Via)))
	}
	return b.tokenListView(who, t, a), nil
}

func (b *Bridge) issueAgentToken(ctx context.Context, who Actor, a store.Agent, ttl time.Duration, may func(store.Agent) error) (AgentCreated, error) {
	// whether who may, the token and its record are one write: it is not issued without its record
	secret, t, err := b.d.Store.CreateAgentTokenRecorded(a.Name, ttl, who.Name, who.Cred, may, func(t store.Token) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "agent_token", Target: t.Name,
			Detail: a.Name + " " + expiryText(t.Expires)}}
	})
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return AgentCreated{}, unrecorded("agent_token", a.Name)
	case errors.Is(err, ErrForbidden):
		return AgentCreated{}, err
	case err != nil:
		return AgentCreated{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	if t.Expires.IsZero() {
		b.echo(ctx, b.t("%s gave agent %s a token, no end, via %s", who.Name, a.Name, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s gave agent %s a token, expires %s, via %s", who.Name, a.Name, t.Expires.In(b.loc()).Format(time.DateOnly), b.viaName(who.Via)))
	}
	tv := AgentTokenView{Name: t.Name, Created: t.Created, Expires: t.Expires, Lifetime: store.FormatTTL(t.Lifetime)}
	a, _ = b.d.Store.Agent(a.Name)
	return AgentCreated{Agent: b.agentView(a), Token: &tv, Secret: secret, Connection: b.Connection(a.Name, secret)}, nil
}

// DeleteAgent forgets an agent with all its credentials, for its owner or an admin.
func (b *Bridge) DeleteAgent(ctx context.Context, who Actor, name string) error {
	a, err := b.manageableAgent(who, name)
	if err != nil {
		return err
	}
	words, err := b.d.Store.RemoveAgent(name)
	if err != nil {
		return err
	}
	b.Recheck()
	removed := store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "agent_delete", Target: name, Detail: a.Owner}
	for _, e := range append([]store.AuditEntry{removed}, store.Forgot(removed, name, words)...) {
		_ = b.d.Store.Audit(e)
	}
	b.echo(ctx, b.t("%s deleted agent %s of %s via %s", who.Name, name, a.Owner, b.viaName(who.Via)))
	return nil
}

// RevokeGrant revokes an OAuth grant, for its agent's owner or an admin.
func (b *Bridge) RevokeGrant(ctx context.Context, who Actor, id string) error {
	g, ok := b.d.Store.Grant(id)
	if !ok {
		return fmt.Errorf("%w: no grant %q", store.ErrNotFound, id)
	}
	a, ok := b.d.Store.Agent(g.Agent)
	if !ok {
		return ErrForbidden
	}
	if !b.mayManage(who, a.Owner) {
		return b.notAdmin(who, "ending the sign-in of someone's agent")
	}
	if err := b.d.Store.RevokeGrant(id); err != nil {
		return err
	}
	b.Recheck()
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "oauth_revoke", Target: a.Name, Detail: g.ClientName})
	b.echo(ctx, b.t("%s revoked %s's sign-in to Beacon as agent %s via %s", who.Name, clean(g.ClientName, maxShort, false), a.Name, b.viaName(who.Via)))
	return nil
}

// ClaimToken makes a legacy token an agent's of owner (an admin only): see store.ClaimToken. Claiming it
// into an agent there is gives that agent another credential, which an agent may do only as mayEquip says,
// and anyone only as mayOpen and recently do.
func (b *Bridge) ClaimToken(ctx context.Context, who Actor, token, owner, agent, preset string) (AgentView, error) {
	if err := b.needsAdmin(who, "claiming tokens"); err != nil {
		return AgentView{}, err
	}
	if preset != "" && preset != store.PresetCustom && !store.ValidPreset(preset) {
		return AgentView{}, fmt.Errorf("%w: unknown role %q", ErrBadInput, preset)
	}
	a, _, err := b.d.Store.ClaimToken(token, owner, agent, preset, who.Name, func(a store.Agent) error {
		if p, ok := b.caller(who); ok && p.Agent != "" {
			return b.mayEquip(who, a)
		}
		if err := b.recently(who); err != nil {
			return err
		}
		return b.mayOpen(who, a)
	})
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrExists), errors.Is(err, ErrForbidden), errors.Is(err, ErrRecentSignIn):
		return AgentView{}, err
	case errors.Is(err, store.ErrClaimWidens):
		return AgentView{}, fmt.Errorf("%w: %w", ErrBadInput, err)
	case err != nil:
		return AgentView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	b.Recheck()
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "token_claim", Target: token, Detail: owner + " / " + a.Name + " " + a.Preset})
	b.echo(ctx, b.t("%s claimed token %s as agent %s of %s via %s", who.Name, token, a.Name, owner, b.viaName(who.Via)))
	return b.agentView(a), nil
}

// LegacyTokens lists the tokens from before accounts that nobody has claimed (store.Legacy).
func (b *Bridge) LegacyTokens() []store.Token {
	var out []store.Token
	for _, t := range b.d.Store.Tokens() {
		if store.Legacy(t) {
			out = append(out, t)
		}
	}
	return out
}

// OAuthAgent makes the agent a person allows an OAuth client to act as, with the preset and machine access
// chosen, and records that they allowed it until then (zero: without an end). The preset may not exceed the person's role, and the
// machine access is held to the person as any other (withinCaller); the owner preset takes a recent sign-in
// (recently). A name that an agent has is refused (store.ErrExists): a client acts as an agent there is only
// when the person chose that agent (SignInAgent). Audited and echoed to the chat.
func (b *Bridge) OAuthAgent(ctx context.Context, who Actor, clientID, clientName, name, preset string, machines store.MachineAccess, until time.Time) (store.Agent, error) {
	p, ok := b.caller(who)
	if !ok || !p.Person() {
		return store.Agent{}, errPersonOnly
	}
	owner, ok := b.d.Store.Account(p.User)
	if !ok {
		return store.Agent{}, ErrForbidden
	}
	if !store.PresetWithin(preset, owner.Role) {
		return store.Agent{}, fmt.Errorf("%w: the role %s gives more than your role (%s) allows", ErrBadInput, preset, owner.Role)
	}
	if preset == store.PresetOwner {
		if err := b.recently(who); err != nil {
			return store.Agent{}, err
		}
	}
	machines = b.agentAccess(machines, store.MachineAccess{}, nil)
	// Allowing is recorded before any code is issued, and the agent is made in the same write as the record:
	// without it, there is neither the agent nor a sign-in.
	a, err := b.d.Store.CreateAgentRecorded(store.Agent{Name: name, Owner: p.User, Preset: preset, MachineAccess: machines, Client: clientID, CreatedBy: who.Name}, nil,
		func() error { return b.withinCaller(who, preset, nil, machines) },
		func(a store.Agent) []store.AuditEntry {
			return []store.AuditEntry{b.allowed(who, clientName, a, until)}
		})
	if err := allowProblem(err, name); err != nil {
		return store.Agent{}, err
	}
	b.echoAllowed(ctx, who, clientName, a, until)
	return a, nil
}

// AgentShown says which state of an agent somebody is shown: another once its role, its scopes, its machines or its
// end changed, it was disabled or enabled, or it was made again under its name.
func AgentShown(a store.Agent) string {
	return strconv.FormatInt(a.Created.UnixNano(), 36) + "-" + strconv.FormatInt(a.Version, 10)
}

// ErrAgentChanged is an agent that is not as the person was shown it.
var ErrAgentChanged = errors.New("the agent changed since it was shown")

// SignInAgent lets an OAuth client act as an agent the person has, until then (zero: without an end), and records it. The agent stays
// as it is, and the client may do what the agent may, no more and, once the agent is changed, no less. The person
// allows what they were shown (AgentShown): an agent that changed since is refused (ErrAgentChanged), in the
// transaction that records the leave. Another person's agent, and one that is not there, get the same answer (store.ErrNotFound); one that has ended is
// refused (ErrBadInput), as a disabled one is (store.ErrAgentDisabled). An agent with the owner preset takes a recent sign-in (recently), like giving it one.
// An agent no client signed in as before is remembered as this client's. Audited and echoed to the chat.
func (b *Bridge) SignInAgent(ctx context.Context, who Actor, clientID, clientName, name, shown string, until time.Time) (store.Agent, error) {
	p, ok := b.caller(who)
	if !ok || !p.Person() {
		return store.Agent{}, errPersonOnly
	}
	a, err := b.d.Store.UpdateAgentRecorded(name, func(a *store.Agent) error {
		switch {
		case a.Owner != p.User:
			return store.ErrNotFound
		case a.Ended(b.now()):
			return fmt.Errorf("%w: agent %s has ended; give it a later end first", ErrBadInput, name)
		case a.Disabled: // its sign-in would be refused from the start
			return store.ErrAgentDisabled
		case AgentShown(*a) != shown:
			return ErrAgentChanged
		}
		if a.Preset == store.PresetOwner {
			if err := b.recently(who); err != nil {
				return err
			}
		}
		if a.Client == "" {
			a.Client = clientID
		}
		return nil
	}, func(_, a store.Agent) []store.AuditEntry {
		return []store.AuditEntry{b.allowed(who, clientName, a, until)}
	})
	if errors.Is(err, store.ErrNotFound) {
		return store.Agent{}, fmt.Errorf("%w: you have no agent called %q", store.ErrNotFound, name)
	}
	if err := allowProblem(err, name); err != nil {
		return store.Agent{}, err
	}
	b.echoAllowed(ctx, who, clientName, a, until)
	return a, nil
}

// allowed is the audit entry of a person who lets a client act as agent a.
func (b *Bridge) allowed(who Actor, clientName string, a store.Agent, until time.Time) store.AuditEntry {
	detail := clientName + " " + a.Preset + " " + a.String() + " until " + until.UTC().Format(time.DateOnly)
	if until.IsZero() {
		detail = clientName + " " + a.Preset + " " + a.String() + " without an end"
	}
	return store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "oauth_allow", Target: a.Name, Detail: detail}
}

func (b *Bridge) echoAllowed(ctx context.Context, who Actor, clientName string, a store.Agent, until time.Time) {
	if until.IsZero() {
		b.echo(ctx, b.t("%s allowed %s to use Beacon as agent %s (%s), no end", who.Name, clean(clientName, maxShort, false), a.Name, b.presetName(a.Preset)))
		return
	}
	b.echo(ctx, b.t("%s allowed %s to use Beacon as agent %s (%s) until %s", who.Name, clean(clientName, maxShort, false), a.Name, b.presetName(a.Preset), until.In(b.loc()).Format(time.DateOnly)))
}

// allowProblem is why a client was not allowed to act as the agent called name, from the store's err.
func allowProblem(err error, name string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrUnrecorded):
		return unrecorded("oauth_allow", name)
	case errors.Is(err, store.ErrExists), errors.Is(err, ErrForbidden), errors.Is(err, ErrBadInput), errors.Is(err, ErrRecentSignIn), errors.Is(err, store.ErrAgentDisabled), errors.Is(err, ErrAgentChanged):
		return err
	}
	return fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
}

// OAuthReplayed records that an authorization code or a refresh token was sent again after it was used,
// so that someone else may hold it: the grant it gave was revoked. what is code or refresh_token. Audited
// and echoed to the chat.
func (b *Bridge) OAuthReplayed(ctx context.Context, agent, client, what string) {
	b.Recheck()
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: "beacon", Via: "oauth", Action: "oauth_replay", Target: agent, Detail: client + " " + what})
	text := b.t("Sign-in of agent %s (%s) revoked: a used authorization code was sent again", agent, clean(client, maxShort, false))
	if what == "refresh_token" {
		text = b.t("Sign-in of agent %s (%s) revoked: a used refresh token was sent again", agent, clean(client, maxShort, false))
	}
	b.echo(ctx, text)
}

// ---- SSH keys

// keyOwner finds whose keys an operation is on: agent (named; the caller's own when ""), checked against
// who. It returns the agent, or the caller's own token for a token of its own.
type sshKeyOwner struct {
	agent   store.Agent
	token   string
	account *store.Account
}

func (b *Bridge) keyOwner(who Actor, agent string) (sshKeyOwner, error) {
	if agent == "" {
		p, ok := b.caller(who)
		switch {
		case !ok:
			return sshKeyOwner{}, ErrForbidden
		case p.Agent != "":
			agent = p.Agent
		case p.Person():
			a, found := b.d.Store.Account(p.User)
			if !found || a.Disabled {
				return sshKeyOwner{}, ErrForbidden
			}
			return sshKeyOwner{account: &a}, nil
		default:
			return sshKeyOwner{token: p.Token}, nil
		}
		a, ok := b.d.Store.Agent(agent)
		if !ok {
			return sshKeyOwner{}, store.ErrNotFound
		}
		return sshKeyOwner{agent: a}, nil
	}
	if p, ok := b.caller(who); ok && p.Agent != "" && p.Agent == agent { // an agent's own keys
		a, found := b.d.Store.Agent(agent)
		if !found {
			return sshKeyOwner{}, ErrForbidden
		}
		return sshKeyOwner{agent: a}, nil
	}
	a, err := b.manageableAgent(who, agent)
	if err != nil {
		return sshKeyOwner{}, err
	}
	return sshKeyOwner{agent: a}, nil
}

// SSHKeys lists an agent's keys or those of the caller when agent is empty.
func (b *Bridge) SSHKeys(who Actor, agent string) ([]SSHKeyView, error) {
	owner, err := b.keyOwner(who, agent)
	if err != nil {
		return nil, err
	}
	keys := owner.agent.SSHKeys
	switch {
	case owner.account != nil:
		keys = owner.account.SSHKeys
	case owner.token != "":
		t, _ := b.token(owner.token)
		keys = t.SSHKeys
	}
	out := []SSHKeyView{}
	for _, k := range keys {
		out = append(out, SSHKeyView(k))
	}
	return out, nil
}

// AddSSHKey gives an agent or the caller a public key for the SSH channel. A key for an agent, other than
// by the agent itself, is added by its owner, or an admin who holds what the agent may use (mayEquip), each
// signed in recently (recently); one's own key takes no more than the session.
func (b *Bridge) AddSSHKey(ctx context.Context, who Actor, agent, line, comment string) (SSHKeyView, error) {
	owner, err := b.keyOwner(who, agent)
	if err != nil {
		return SSHKeyView{}, err
	}
	k, err := store.ParseSSHKey(line)
	if err != nil {
		return SSHKeyView{}, fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	if c := store.CleanComment(comment); c != "" {
		k.Comment = c
	} else if fields := strings.Fields(line); len(fields) > 2 {
		k.Comment = store.CleanComment(strings.Join(fields[2:], " "))
	}
	if owner.account == nil && owner.token == "" {
		if err := b.recently(who); err != nil {
			return SSHKeyView{}, err
		}
	}
	k.Added = b.now().UTC()
	if p, ok := b.caller(who); ok && p.Agent != "" && p.Agent == owner.agent.Name && who.Cred != "" {
		k.Via = who.Cred // an agent's own key lives as long as the credential it added it with
	} else {
		k.Via = b.d.Store.GrantOf(who.Cred) // and one it gives another, as long as the sign-in it came with
	}
	// whether who may, the key and its record are one write: it is not added without its record
	may := func(a store.Agent) error {
		if p, ok := b.caller(who); ok && p.Agent == a.Name {
			return nil
		}
		return b.mayEquip(who, a)
	}
	var holder string
	entry := func(holder string) []store.AuditEntry {
		return []store.AuditEntry{{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "ssh_key_add", Target: holder, Detail: k.Fingerprint + " " + k.Comment}}
	}
	switch {
	case owner.account != nil:
		holder = owner.account.Username
		err = b.d.Store.AddAccountSSHKeyRecorded(holder, k, func(_, _ store.Account) []store.AuditEntry { return entry(holder) })
		if errors.Is(err, store.ErrDisabled) {
			err = ErrForbidden
		}
	case owner.token != "":
		holder = owner.token
		_, err = b.d.Store.AddTokenSSHKeyRecorded(holder, k, func(_, _ store.Token) []store.AuditEntry { return entry(holder) })
	default:
		holder = owner.agent.Owner + " / " + owner.agent.Name
		_, err = b.d.Store.AddAgentSSHKeyRecorded(owner.agent.Name, k, may, func(_, _ store.Agent) []store.AuditEntry { return entry(holder) })
	}
	switch {
	case errors.Is(err, store.ErrUnrecorded):
		return SSHKeyView{}, unrecorded("ssh_key_add", holder)
	case err != nil:
		return SSHKeyView{}, err
	}
	b.echo(ctx, b.t("%s added SSH key %s to %s via %s", who.Name, k.Fingerprint, holder, b.viaName(who.Via)))
	return SSHKeyView(k), nil
}

// RemoveSSHKey takes a key, by its fingerprint, from an agent or from the caller.
func (b *Bridge) RemoveSSHKey(ctx context.Context, who Actor, agent, fp string) error {
	owner, err := b.keyOwner(who, agent)
	if err != nil {
		return err
	}
	var holder string
	switch {
	case owner.account != nil:
		holder = owner.account.Username
		err = b.d.Store.RemoveAccountSSHKey(holder, fp)
	case owner.token != "":
		holder = owner.token
		_, err = b.d.Store.RemoveTokenSSHKey(holder, fp)
	default:
		holder = owner.agent.Owner + " / " + owner.agent.Name
		_, err = b.d.Store.RemoveAgentSSHKey(owner.agent.Name, fp)
	}
	if err != nil {
		return err
	}
	b.Recheck()
	_ = b.d.Store.Audit(store.AuditEntry{Time: b.now(), Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "ssh_key_remove", Target: holder, Detail: fp})
	b.echo(ctx, b.t("%s removed SSH key %s from %s via %s", who.Name, fp, holder, b.viaName(who.Via)))
	return nil
}

// ---- snippets

// address is where people and agents find Beacon; an example while its public address is not set.
func (b *Bridge) address() string {
	if base := strings.TrimSuffix(b.rt().Config.PublicURL, "/"); base != "" {
		return base
	}
	return "https://beacon.example.com"
}

// Snippets are the ready-made ways to connect an agent, one for each kind of client: with the token secret, or
// without one, where the client signs in as the agent in the browser. The console and the command line show the
// same. Cursor has none without a token: its sign-in returns to an address of its own (cursor://), which
// Beacon registers for no client (oauth.CheckRedirect). The SSH configuration is there when the agent has a key
// and the channel is on.
func (b *Bridge) Snippets(secret, agent string) []Snippet {
	base := b.address()
	mcp := base + "/mcp"
	if secret == "" {
		return []Snippet{
			{Key: "claude-code", Title: "Claude Code", Text: "claude mcp add --transport http --scope user beacon " + mcp + "\nclaude mcp login beacon"},
			{Key: "codex", Title: "Codex", Text: "codex mcp add beacon --url " + mcp + "\ncodex mcp login beacon"},
			{Key: "mcp", Title: "Another MCP client", Text: mcp},
		}
	}
	bearer := "Authorization: Bearer " + secret
	out := []Snippet{
		{Key: "claude-code", Title: "Claude Code", Text: fmt.Sprintf("claude mcp add --transport http --scope user beacon %s --header %q", mcp, bearer)},
		{Key: "codex", Title: "Codex", Text: fmt.Sprintf("export BEACON_TOKEN=%s\ncodex mcp add beacon --url %s --bearer-token-env-var BEACON_TOKEN", secret, mcp)},
		{Key: "cursor", Title: "Cursor (~/.cursor/mcp.json)", Text: fmt.Sprintf(`{
  "mcpServers": {
    "beacon": {
      "url": %q,
      "headers": { "Authorization": %q }
    }
  }
}`, mcp, "Bearer "+secret)},
		{Key: "mcp", Title: "Another MCP client (address and header)", Text: mcp + "\n" + bearer},
		{Key: "curl", Title: "curl", Text: fmt.Sprintf(`curl -H "%s" %s/api/v1/me`, bearer, base)},
	}
	if s := b.SSHConfig(agent); s != "" {
		out = append(out, Snippet{Key: "ssh", Title: "~/.ssh/config", Text: s})
	}
	return out
}

// SSHConfig is the ssh configuration for an agent that has a key: a block for each machine it reaches and
// the known_hosts line; empty without a key or without the channel.
func (b *Bridge) SSHConfig(agent string) string {
	a, ok := b.d.Store.Agent(agent)
	if !ok || len(a.SSHKeys) == 0 || b.d.SSHConfig == nil {
		return ""
	}
	return b.d.SSHConfig("agent:"+agent, "")
}
