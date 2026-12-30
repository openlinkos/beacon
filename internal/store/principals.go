package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kv"
)

// Who acts in Beacon. A person signs in with an account (accounts.go); an agent is owned by a person and
// acts with one of its credentials: static tokens (lbt_…) and OAuth grants (oauth.go), and its SSH keys
// on the SSH channel. A token of its own, not an agent's, is a machine's (a probe, a host, a heartbeat,
// the rule engine, a change sender, a metrics reader) or, from before accounts, a legacy token, which
// keeps working and can be claimed as an agent of a person.
//
// What a principal may do is resolved afresh on every request (Principal): an agent may do what its
// preset allows and its owner's role allows, the intersection, so that demoting or disabling a person
// limits their agents at once.

var bucketAgents = []byte("agents")

// PeopleScopes are the scopes of people and agents: the REST API, MCP and the SSH channel. The others
// in Scopes are machines', on the metrics gateway.
var PeopleScopes = []string{"status:read", "alerts:write", "incidents:write", "maintenance:write",
	"machines:ssh", "machines:write", "sessions:read", "config:write", "accounts:write", "secrets:use", "alerts:report", "kubernetes:access",
	AuditScope, RaiseScope}

// Agent presets: the agent's role, what it may do as a role says it for a person. An agent never does more
// than its owner's role allows. PresetOwner is an owner's: an agent with it whose person is an owner
// administers (Principal.Administers). PresetCustom keeps a list of scopes of its own (a claimed legacy
// token's, or one chosen for it), and never administers, whatever its scopes.
const (
	PresetOwner  = "owner"
	PresetCustom = "custom"
)

// Presets are the agents' presets, weakest first.
var Presets = []string{"readonly", PresetAuditor, "oncall", "operator", PresetOwner}

// PresetAuditor is RoleAuditor for an agent: it supervises the others. Its person is an owner or an auditor.
const PresetAuditor = "auditor"

var presetRoles = map[string]string{"readonly": "viewer", PresetAuditor: RoleAuditor, "oncall": "oncall", "operator": "operator", PresetOwner: "owner"}

// PresetScopes are the scopes a preset gives; none for custom or an unknown one. An agent with the owner
// preset reads the records of what its rules name, as it reaches no more than that: AuditScope is chosen for
// an agent (PresetAuditor, or a custom one's), never brought by a role it was given for something else.
func PresetScopes(preset string) []string {
	scopes := RoleScopes(presetRoles[preset])
	if preset == PresetOwner {
		scopes = slices.DeleteFunc(scopes, func(s string) bool { return s == AuditScope })
	}
	return scopes
}

// ValidPreset reports whether preset is one of Presets.
func ValidPreset(preset string) bool { return slices.Contains(Presets, preset) }

// PresetFor is the preset a person's agents get unless another is chosen: their role's own, and an
// operator's for an owner, whose agents administer only when someone chose that for them (PresetOwner).
func PresetFor(role string) string {
	switch role {
	case "viewer":
		return "readonly"
	case RoleAuditor:
		return PresetAuditor
	case "oncall":
		return "oncall"
	case "":
		return ""
	}
	return "operator"
}

// PresetAtMost reports whether preset gives nothing beyond the preset most.
func PresetAtMost(preset, most string) bool {
	return ValidPreset(preset) && ValidPreset(most) && within(PresetScopes(preset), PresetScopes(most))
}

// PresetWithin reports whether preset gives nothing beyond role: an owner's agents may have any.
func PresetWithin(preset, role string) bool {
	return ValidPreset(preset) && RoleWithin(presetRoles[preset], role)
}

// WeakestPreset is the least of the presets that gives scope; "" when none does.
func WeakestPreset(scope string) string {
	for _, p := range Presets {
		if slices.Contains(AgentScopes(p, nil), scope) {
			return p
		}
	}
	return ""
}

// ClosestPreset is the preset with exactly these scopes, or PresetCustom: claiming a token never widens
// what it may do. It is never PresetOwner, which gives more than its scopes (Principal.Administers).
func ClosestPreset(scopes []string) string {
	want := slices.Clone(scopes)
	slices.Sort(want)
	want = slices.Compact(want)
	for _, p := range Presets {
		if p == PresetOwner {
			continue
		}
		got := PresetScopes(p)
		slices.Sort(got)
		if slices.Equal(got, want) {
			return p
		}
	}
	return PresetCustom
}

// Agent is a program that acts for a person: Owner. Its preset (or Scopes, for PresetCustom) says what
// it may do, never more than its owner's role; MachineAccess the machines it reaches on the SSH channel
// (machine_access.go), never more than its owner does, and SSHKeys the keys it signs in there with.
// Client is the OAuth client it was made for, or first signed in with, when a person allowed one to use
// Beacon. Ends is when the agent ends: from then on none of its credentials work, whatever their own end;
// zero means it has none.
type Agent struct {
	Name string `json:"name"`
	// DisplayName is what people read for Name, which alone identifies the agent; empty: Name (agent_display.go).
	DisplayName string `json:"display_name,omitempty"`

	Owner  string   `json:"owner"`
	Preset string   `json:"preset"`
	Scopes []string `json:"scopes,omitempty"`
	MachineAccess
	SSHKeys   []SSHKey  `json:"ssh_keys,omitempty"`
	Client    string    `json:"client,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	// Disabled refuses every credential the agent has, on every door, until someone enables it again. What it
	// was given stays as it is: its tokens, sign-ins, keys, rules and grants.
	Disabled bool `json:"disabled,omitempty"`
	// Directory shows the agent the names of what its person has and it was not given (directory.go).
	Directory bool      `json:"directory,omitempty"`
	Ends      time.Time `json:"until,omitzero"`
	Version   int64     `json:"version"` // moves with the display name, the preset, the scopes, the machines, the end, Disabled and Directory (versions.go)
}

// Ended reports whether the agent's end has come.
func (a Agent) Ended(now time.Time) bool { return !a.Ends.IsZero() && !now.Before(a.Ends) }

// earlier is the first of two ends, of which zero is none.
func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

// EndOf is when a credential of the agent that expires at t stops working: with the agent, at the latest. The zero
// time is no end, in both.
func (a Agent) EndOf(t time.Time) time.Time { return earlier(t, a.Ends) }

// Wanted are the scopes its preset asks for, before its owner's role limits them.
func (a Agent) Wanted() []string {
	if a.Preset == PresetCustom {
		return a.Scopes
	}
	return PresetScopes(a.Preset)
}

// AgentScopes are the scopes an agent with preset asks for, before its owner's role limits them:
// VaultScope, which every preset but PresetAuditor gives, among them. For PresetCustom they are custom.
func AgentScopes(preset string, custom []string) []string {
	if preset == PresetCustom {
		return custom
	}
	return withVault(preset, PresetScopes(preset))
}

var agentNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,39}$`)

// ValidAgentName checks an agent's name: 2 to 40 lower-case letters, digits, dots, dashes and
// underscores, starting with a letter or a digit.
func ValidAgentName(name string) error {
	if !agentNameRe.MatchString(name) {
		return fmt.Errorf("agent name %q: use 2 to 40 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit", name)
	}
	return nil
}

// AgentName makes an agent's name from a free text such as an OAuth client's name ("Claude Code" gives
// claude-code); "agent" when nothing is left.
func AgentName(text string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(text) {
		if b.Len() >= 32 {
			break
		}
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	name := strings.Trim(b.String(), "-")
	if len(name) < 2 {
		return "agent"
	}
	return name
}

// checkAgent checks an agent before it is stored: its name, its owner, its preset or scopes, its
// machines.
func checkAgent(tx kv.Tx, a Agent) error {
	if err := ValidAgentName(a.Name); err != nil {
		return err
	}
	if _, ok := getAccount(tx, a.Owner); !ok {
		return fmt.Errorf("%w: no account %q", ErrNotFound, a.Owner)
	}
	switch {
	case a.Preset == PresetCustom:
		if len(a.Scopes) == 0 {
			return errors.New("a custom agent needs at least one scope")
		}
		for _, sc := range a.Scopes {
			if !slices.Contains(PeopleScopes, sc) {
				return fmt.Errorf("an agent's scope is one of %s, not %q", strings.Join(PeopleScopes, ", "), sc)
			}
		}
	case ValidPreset(a.Preset):
		if len(a.Scopes) > 0 {
			return errors.New("only a custom agent lists scopes")
		}
	default:
		return fmt.Errorf("unknown role %q; roles are %s, or custom", a.Preset, strings.Join(Presets, ", "))
	}
	if err := checkCalled(tx, a); err != nil {
		return err
	}
	return a.check()
}

func getAgent(tx kv.Tx, name string) (Agent, bool) {
	var a Agent
	v := tx.Get(bucketAgents, []byte(name))
	if v == nil || json.Unmarshal(v, &a) != nil {
		return a, false
	}
	a.MachineAccess = directAccess(tx, "agent:"+a.Name) // its own rule holds it (access_rules.go)
	return a, true
}

// putAgent stores the agent without its machine access, which its own rule holds: putDirectAccess
// changes that.
func putAgent(tx kv.Tx, a Agent) error {
	a.MachineAccess = MachineAccess{}
	v, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return tx.Put(bucketAgents, []byte(a.Name), v)
}

// CreateAgent stores a new agent.
func (s *Store) CreateAgent(a Agent) (Agent, error) {
	return s.createAgent(a, nil, nil, nil)
}

// createAgent stores a new agent with keys for the SSH channel, each under AddAgentSSHKey's rule, and
// writes what record gives in the same transaction, in which check says whether it may be made.
func (s *Store) createAgent(a Agent, keys []SSHKey, check func() error, record func(Agent) []AuditEntry) (Agent, error) {
	a.Created, a.Version = s.now().UTC(), 1
	var err error
	if a.DisplayName, err = cleanAgentDisplayName(a.DisplayName, a.Name); err != nil {
		return Agent{}, err
	}
	a.MachineAccess = a.normal()
	a.Scopes, a.Ends = compactNames(a.Scopes), a.Ends.UTC()
	if a.Ended(a.Created) {
		return Agent{}, errors.New("an agent ends in the future, or not at all")
	}
	a.SSHKeys = nil
	for _, k := range keys {
		if !slices.ContainsFunc(a.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == k.Fingerprint }) {
			a.SSHKeys = append(a.SSHKeys, k)
		}
	}
	if len(a.SSHKeys) > MaxSSHKeys {
		return Agent{}, fmt.Errorf("an agent holds at most %d keys; remove one first", MaxSSHKeys)
	}
	may := func(tx kv.Tx) error {
		if err := checkAgent(tx, a); err != nil {
			return err
		}
		if _, taken := getAgent(tx, a.Name); taken {
			return fmt.Errorf("%w: an agent is called %q already", ErrExists, a.Name)
		}
		return nil
	}
	if err := s.db.View(may); err != nil { // before anything is taken out under the name: it may be another's
		return Agent{}, err
	}
	f, err := s.forgetNames(true, Name{NameAgent, a.Name})
	if err != nil {
		return Agent{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if check != nil {
			if err := check(); err != nil {
				return err
			}
		}
		if err := may(tx); err != nil {
			return err
		}
		left, err := f.in(tx, raw) // where an agent before it had the name
		if err != nil {
			return err
		}
		for _, k := range a.SSHKeys {
			if err := checkSSHKeyOwner(tx, k.Fingerprint, "agent "+a.Name); err != nil {
				return err
			}
		}
		if err := putAgent(tx, a); err != nil {
			return err
		}
		if err := putDirectAccess(tx, "agent:"+a.Name, a.MachineAccess, a.Created); err != nil {
			return err
		}
		if err := s.appendRecords(raw, leftBehind(a.Name, left)); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(a))
		}
		return nil
	})
	f.done(err == nil)
	if err != nil {
		return Agent{}, err
	}
	return a, nil
}

func compactNames(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// Agent returns the agent called name.
func (s *Store) Agent(name string) (Agent, bool) {
	var a Agent
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		a, ok = getAgent(tx, name)
		return nil
	})
	return a, ok
}

// Agents lists the agents by name; owner "" lists everyone's.
func (s *Store) Agents(owner string) []Agent {
	var out []Agent
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketAgents, kv.Range{}, func(_, v []byte) bool {
			var a Agent
			if json.Unmarshal(v, &a) == nil && (owner == "" || a.Owner == owner) {
				out = append(out, a)
			}
			return true
		})
		for i := range out {
			out[i].MachineAccess = directAccess(tx, "agent:"+out[i].Name)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// agentsOf names owner's agents, in order.
func agentsOf(tx kv.Tx, owner string) []string {
	var out []string
	tx.Range(bucketAgents, kv.Range{}, func(_, v []byte) bool {
		var a Agent
		if json.Unmarshal(v, &a) == nil && a.Owner == owner {
			out = append(out, a.Name)
		}
		return true
	})
	slices.Sort(out)
	return out
}

// UpdateAgent changes the agent called name with change, which cannot alter its name, owner, keys or
// creation.
func (s *Store) UpdateAgent(name string, change func(*Agent) error) (Agent, error) {
	return s.updateAgent(name, false, change, nil)
}

// updateAgent is UpdateAgent. With tokens, the live tokens that end with the agent go on ending with it when
// its end moves (moveTokens).
func (s *Store) updateAgent(name string, tokens bool, change func(*Agent) error, record Record[Agent]) (Agent, error) {
	if tokens {
		s.tokenMu.Lock()
		defer s.tokenMu.Unlock()
	}
	var out Agent
	var moving []Token
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		moving = nil
		a, ok := getAgent(tx, name)
		if !ok {
			return ErrNotFound
		}
		before := a
		before.MachineAccess, before.Scopes = a.clone(), slices.Clone(a.Scopes)
		owner, keys, created, by, version := a.Owner, a.SSHKeys, a.Created, a.CreatedBy, a.Version
		if err := change(&a); err != nil {
			return err
		}
		a.Name, a.Owner, a.SSHKeys, a.Created, a.CreatedBy, a.Version = name, owner, keys, created, by, version
		a.MachineAccess, a.Scopes, a.Ends = a.normal(), compactNames(a.Scopes), a.Ends.UTC()
		if a.Preset != PresetCustom {
			a.Scopes = nil
		}
		var err error
		if a.DisplayName, err = cleanAgentDisplayName(a.DisplayName, name); err != nil {
			return err
		}
		if err := checkAgent(tx, a); err != nil {
			return err
		}
		moved, ends := !sameAccess(before.MachineAccess, a.MachineAccess), !a.Ends.Equal(before.Ends)
		if ends && a.Ended(s.now()) {
			return errors.New("an agent ends in the future, or not at all")
		}
		if moved || ends || a.DisplayName != before.DisplayName || a.Preset != before.Preset || !slices.Equal(a.Scopes, before.Scopes) || a.Disabled != before.Disabled || a.Directory != before.Directory {
			a.Version++
		}
		if ends && tokens {
			if moving, err = moveTokens(tx, name, before.Ends, a.Ends, s.now().UTC()); err != nil {
				return err
			}
		}
		out = a
		if err := putAgent(tx, a); err != nil {
			return err
		}
		if moved {
			if err := putDirectAccess(tx, "agent:"+name, a.MachineAccess, s.now().UTC()); err != nil {
				return err
			}
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	if err == nil && len(moving) > 0 {
		s.mu.Lock()
		for _, t := range moving {
			s.tokens[t.Hash] = t
		}
		s.mu.Unlock()
	}
	return out, err
}

// moveTokens gives the live tokens of agent that end at from, the agent's end until now, its new end, and
// returns them: a token given for as long as the agent lasts lasts as long as it does. One that ended stays
// so, one issued through an OAuth sign-in ends with that at the latest, and only one given without an end (NoEnd)
// is left without one, or lasts longer than MaxTokenTTL.
func moveTokens(tx kv.Tx, agent string, from, to, now time.Time) ([]Token, error) {
	if from.IsZero() {
		return nil, nil
	}
	var out []Token
	tx.Range(bucketTokens, kv.Range{}, func(_, v []byte) bool {
		var t Token
		if json.Unmarshal(v, &t) == nil && t.Agent == agent && t.Expires.Equal(from) && !t.Expired(now) && (t.Lifetime == NoEnd || !to.IsZero()) {
			out = append(out, t)
		}
		return true
	})
	for i := range out {
		t := &out[i]
		t.Expires = to
		if t.Lifetime != NoEnd {
			t.Expires = earlier(to, now.Add(MaxTokenTTL))
		}
		if err := t.withinSignIn(tx, now); err != nil {
			return nil, err
		}
		b, _ := json.Marshal(t)
		if err := tx.Put(bucketTokens, []byte(t.Name), b); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DeleteAgent forgets an agent with every credential it has: its tokens,
// its OAuth grants and their access tokens. What it did stays on record.
func (s *Store) DeleteAgent(name string) error {
	_, err := s.RemoveAgent(name)
	return err
}

// RemoveAgent is DeleteAgent, saying what went with the agent from elsewhere, in words (names.go), for its
// caller to record (Forgot).
func (s *Store) RemoveAgent(name string) ([]string, error) {
	if _, ok := s.Agent(name); !ok {
		return nil, ErrNotFound
	}
	f, err := s.forgetNames(false, Name{NameAgent, name})
	if err != nil {
		return nil, err
	}
	var words []string
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketAgents, []byte(name)) == nil {
			return ErrNotFound
		}
		if err := s.unheld(AgentHold(name)); err != nil {
			return err
		}
		var err error
		if words, err = f.in(tx, raw); err != nil {
			return err
		}
		return tx.Delete(bucketAgents, []byte(name))
	})
	f.done(err == nil)
	return words, err
}

// CreateAgentToken gives the agent a new static token for ttl (NoEnd: without an end) and returns its secret, which is not
// stored and cannot be shown again. The token is called after the agent (name, name-2, …); what it may
// do is the agent's, and it never outlasts it.
func (s *Store) CreateAgentToken(agent string, ttl time.Duration, by string) (string, Token, error) {
	return s.createAgentToken(agent, ttl, by, "", nil, nil)
}

func (s *Store) createAgentToken(agent string, ttl time.Duration, by, cred string, check func(Agent) error, record func(Token) []AuditEntry) (string, Token, error) {
	if _, ok := s.Agent(agent); !ok {
		return "", Token{}, fmt.Errorf("%w: no agent %q", ErrNotFound, agent)
	}
	if err := checkTTL(ttl); err != nil {
		return "", Token{}, err
	}
	secret, err := newSecret(TokenPrefix)
	if err != nil {
		return "", Token{}, err
	}
	now := s.now().UTC()
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	var t Token
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAgent(tx, agent)
		if !ok { // deleted meanwhile
			return fmt.Errorf("%w: no agent %q", ErrNotFound, agent)
		}
		if check != nil {
			if err := check(a); err != nil {
				return err
			}
		}
		name := agent
		for i := 2; tx.Get(bucketTokens, []byte(name)) != nil; i++ {
			name = fmt.Sprintf("%s-%d", agent, i)
		}
		t = Token{Name: name, Hash: hashToken(secret), Agent: agent, Created: now, CreatedBy: by, Lifetime: ttl, Via: grantOf(tx, cred)}
		t.Expires = earlier(t.lasts(now), a.Ends)
		if a.Ended(now) {
			return fmt.Errorf("agent %s has ended; give it a later end first", agent)
		}
		if err := t.withinSignIn(tx, now); err != nil {
			return err
		}
		b, _ := json.Marshal(t)
		if err := tx.Put(bucketTokens, []byte(name), b); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(t))
		}
		return nil
	})
	if err != nil {
		return "", Token{}, err
	}
	s.mu.Lock()
	s.tokens[t.Hash] = t
	s.mu.Unlock()
	return secret, t, nil
}

// AgentTokens lists the agent's tokens by name.
func (s *Store) AgentTokens(agent string) []Token {
	var out []Token
	for _, t := range s.Tokens() {
		if t.Agent == agent {
			out = append(out, t)
		}
	}
	return out
}

// dropKeys removes from every agent the keys it added with the credential cred (SSHKey.Via), which is
// going away.
func dropKeys(tx kv.Tx, cred string) error {
	if cred == "" {
		return nil
	}
	var changed []Agent
	tx.Range(bucketAgents, kv.Range{}, func(_, v []byte) bool {
		var a Agent
		if json.Unmarshal(v, &a) == nil && slices.ContainsFunc(a.SSHKeys, func(k SSHKey) bool { return k.Via == cred }) {
			a.SSHKeys = slices.DeleteFunc(a.SSHKeys, func(k SSHKey) bool { return k.Via == cred })
			changed = append(changed, a)
		}
		return true
	})
	for _, a := range changed {
		if err := putAgent(tx, a); err != nil {
			return err
		}
	}
	return nil
}

// keyVia is the credential the agent named by key (agent:NAME) added its key fp with; none for a key a
// person added, or another principal.
func (s *Store) keyVia(key, fp string) string {
	name, ok := strings.CutPrefix(key, "agent:")
	if !ok {
		return ""
	}
	a, ok := s.Agent(name)
	if !ok {
		return ""
	}
	for _, k := range a.SSHKeys {
		if k.Fingerprint == fp {
			return k.Via
		}
	}
	return ""
}

// keyLive reports whether an agent's key still works: the credential it was added with, if any, has
// not been revoked or expired. That may be another agent's sign-in, for a key given through it.
func (s *Store) keyLive(k SSHKey, p Principal) bool {
	if id, ok := strings.CutPrefix(k.Via, "grant:"); ok {
		g, found := s.Grant(id)
		return found && !g.Expired(s.now())
	}
	return k.Via == "" || s.CredentialLive(k.Via, p)
}

// MaxSSHKeys bounds the keys one agent holds.
const MaxSSHKeys = 20

// AddAgentSSHKey gives an agent a key for the SSH channel. A key belongs to one principal and is never a
// machine's connector key; adding a key the agent holds already is no change.
func (s *Store) AddAgentSSHKey(agent string, k SSHKey) (Agent, error) {
	return s.addAgentSSHKey(agent, k, nil, nil)
}

func (s *Store) addAgentSSHKey(agent string, k SSHKey, check func(Agent) error, record Record[Agent]) (Agent, error) {
	var out Agent
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if err := checkSSHKeyOwner(tx, k.Fingerprint, "agent "+agent); err != nil {
			return err
		}
		a, ok := getAgent(tx, agent)
		if !ok {
			return ErrNotFound
		}
		if check != nil {
			if err := check(a); err != nil {
				return err
			}
		}
		before := a
		if !slices.ContainsFunc(a.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == k.Fingerprint }) {
			if len(a.SSHKeys) >= MaxSSHKeys {
				return fmt.Errorf("an agent holds at most %d keys; remove one first", MaxSSHKeys)
			}
			a.SSHKeys = append(slices.Clip(a.SSHKeys), k)
		}
		out = a
		if err := putAgent(tx, a); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(before, a))
		}
		return nil
	})
	return out, err
}

// RemoveAgentSSHKey takes a key, by its fingerprint, from an agent.
func (s *Store) RemoveAgentSSHKey(agent, fingerprint string) (Agent, error) {
	var out Agent
	err := s.db.Update(func(tx kv.Tx) error {
		a, ok := getAgent(tx, agent)
		if !ok {
			return ErrNotFound
		}
		n := len(a.SSHKeys)
		a.SSHKeys = slices.DeleteFunc(a.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == fingerprint })
		if len(a.SSHKeys) == n {
			return fmt.Errorf("%w: the agent has no key %s", ErrNotFound, fingerprint)
		}
		out = a
		return putAgent(tx, a)
	})
	return out, err
}

// ErrClaimWidens means a claim names a preset that asks for more than the token may do now.
var ErrClaimWidens = errors.New("a claim never widens what a token may do")

// Legacy reports whether a token is a legacy one: not an agent's, and with only people's scopes, so
// that it can be claimed as an agent. A machine's token is never legacy.
func Legacy(t Token) bool {
	return t.Agent == "" && len(t.Scopes) > 0 && !slices.ContainsFunc(t.Scopes, func(sc string) bool { return !slices.Contains(PeopleScopes, sc) })
}

// ClaimToken makes a legacy token an agent's: agentName (made for owner with preset if it does not
// exist; preset "" takes the token's closest, custom when none matches exactly). The token keeps its
// secret, expiry and lifetime; its machines and SSH keys move to the agent, and what it may do is the
// agent's from then on. Claiming into an existing agent of the owner keeps that agent's preset and
// machines and adds the token's keys; check then says, in the transaction, whether that agent may be given
// the token.
func (s *Store) ClaimToken(name, owner, agentName, preset, by string, check func(existing Agent) error) (Agent, Token, error) {
	if agentName == "" {
		agentName = name
	}
	if err := ValidAgentName(agentName); err != nil {
		return Agent{}, Token{}, err
	}
	var names []Name
	if _, exists := s.Agent(agentName); !exists {
		names = []Name{{NameAgent, agentName}}
	}
	f, err := s.forgetNames(true, names...)
	if err != nil {
		return Agent{}, Token{}, err
	}
	var t Token
	var a Agent
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		v := tx.Get(bucketTokens, []byte(name))
		if v == nil {
			return fmt.Errorf("%w: no token %q", ErrNotFound, name)
		}
		if err := json.Unmarshal(v, &t); err != nil {
			return err
		}
		t.MachineAccess = directAccess(tx, "token:"+name)
		if !Legacy(t) {
			return fmt.Errorf("token %s is not a legacy token: it is an agent's already, or a machine's", name)
		}
		if preset == "" {
			preset = ClosestPreset(t.Scopes)
		}
		// A preset named on the claim may narrow the token, never widen it: every scope it asks for must
		// be one the token holds now. Custom keeps the token's own scopes. No token administers, so an
		// owner's preset would widen it whatever its scopes.
		if preset == PresetOwner {
			return fmt.Errorf("%w: the role %s gives more than token %s may do now; leave the role out to keep what it may do, and change the agent afterwards", ErrClaimWidens, preset, name)
		}
		if preset != PresetCustom {
			if extra := slices.DeleteFunc(PresetScopes(preset), func(sc string) bool { return slices.Contains(t.Scopes, sc) }); len(extra) > 0 {
				return fmt.Errorf("%w: the role %s gives more than token %s may do now (%s); leave the role out to keep what it may do", ErrClaimWidens, preset, name, strings.Join(extra, ", "))
			}
		}
		existing, ok := getAgent(tx, agentName)
		switch {
		case ok && existing.Owner != owner:
			return fmt.Errorf("%w: agent %s is %s's", ErrExists, agentName, existing.Owner)
		case ok:
			// into an existing agent only when that gives the token nothing it could not do already
			wider := existing.Preset == PresetOwner || slices.ContainsFunc(existing.Wanted(), func(sc string) bool { return !slices.Contains(t.Scopes, sc) })
			if !existing.Live(s.now()).Within(t.Live(s.now())) {
				wider = true
			}
			if wider {
				return fmt.Errorf("agent %s may do more than token %s may now; claim the token as an agent of its own", agentName, name)
			}
			if check != nil {
				if err := check(existing); err != nil {
					return err
				}
			}
			a = existing
		default:
			a = Agent{Name: agentName, Owner: owner, Preset: preset, MachineAccess: t.normal(), Created: s.now().UTC(), CreatedBy: by, Version: 1}
			if preset == PresetCustom {
				a.Scopes = compactNames(t.Scopes)
			}
			if err := checkAgent(tx, a); err != nil {
				return err
			}
			if len(names) == 0 { // the agent of that name went meanwhile
				return ErrConflict
			}
			left, err := f.in(tx, raw)
			if err != nil {
				return err
			}
			if err := s.appendRecords(raw, leftBehind(agentName, left)); err != nil {
				return err
			}
		}
		for _, k := range t.SSHKeys {
			if !slices.ContainsFunc(a.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == k.Fingerprint }) {
				a.SSHKeys = append(a.SSHKeys, k)
			}
		}
		if err := putAgent(tx, a); err != nil {
			return err
		}
		if err := putDirectAccess(tx, "agent:"+a.Name, a.MachineAccess, s.now().UTC()); err != nil {
			return err
		}
		if _, err := dropSubject(tx, "token:"+t.Name); err != nil { // it reaches what its agent does now
			return err
		}
		t.Agent, t.Scopes, t.MachineAccess, t.SSHKeys = agentName, nil, MachineAccess{}, nil
		b, _ := json.Marshal(t)
		return tx.Put(bucketTokens, []byte(t.Name), b)
	})
	f.done(err == nil)
	if err != nil {
		return Agent{}, Token{}, err
	}
	s.mu.Lock()
	s.tokens[t.Hash] = t
	s.mu.Unlock()
	return a, t, nil
}

// ---- principals

// Principal is who acts and what it may do now: a person (User), an agent (Agent, owned by User), or a
// token of its own (Token alone: a machine's, or a legacy token). Token or Grant is the credential the
// request came with, if any (both, for a token issued through an OAuth sign-in of the agent's own, which is
// held to that sign-in as well); Expires when that credential expires (for an agent signed in by its SSH
// key, when its last credential does). Scopes and MachineAccess are what it may do now: the machine
// access every layer allows (an agent within its owner, a grant within its agent), without named
// machines whose access has ended.
type Principal struct {
	User   string   `json:"user,omitempty"`
	Agent  string   `json:"agent,omitempty"`
	Preset string   `json:"preset,omitempty"`
	Token  string   `json:"token,omitempty"`
	Grant  string   `json:"grant,omitempty"`
	Client string   `json:"client,omitempty"` // the OAuth client's name, for a grant
	Scopes []string `json:"scopes"`
	MachineAccess
	Subject string    `json:"subject,omitempty"`
	Expires time.Time `json:"expires,omitzero"` // none for a person, and for a credential without an end
	// Lang is the language of who reads the answer, where the request says it; empty: Beacon's own.
	Lang i18n.Lang `json:"-"`

	proof  credentialProof
	owner  bool          // the role is an owner's: a person's own, or an agent's and its person's (Owner, Administers)
	layers []accessLayer // what each layer's rules allow: its own, its owner's (access_rules.go)
	facts  MachineFacts
	at     time.Time // when it was resolved
	made   time.Time // when the person's account or the agent was made (Did)
	ends   time.Time // when the agent ends, whatever its credential's own end; zero: it does not
	// namedCeiling says a ceiling (an OAuth sign-in's consent) named machines rather than all of them: it
	// reaches no database (databases.go). clustersAllowed says that every ceiling covers the clusters too.
	namedCeiling, clustersAllowed bool
}

// Name is how every record names the principal, and what filters and checks compare: the person, "person /
// agent" for an agent, or the token's name. Where people read it, an agent goes by its display name (Store.Called).
func (p Principal) Name() string {
	switch {
	case p.Agent != "":
		return p.User + " / " + p.Agent
	case p.User != "":
		return p.User
	}
	return p.Token
}

// Did reports whether the principal is who key names in a record of time at: a name may be given again, and
// what someone of that name did before the account or the agent was made is not theirs.
func (p Principal) Did(key string, at time.Time) bool { return key == p.Key() && !at.Before(p.made) }

// RanBy reports whether actor, as Name gives it (and so the audit log), is who: the whole name, or the
// person or the agent of "person / agent".
func RanBy(actor, who string) bool {
	if actor == who {
		return true
	}
	person, agent, ok := strings.Cut(actor, " / ")
	return ok && (person == who || agent == who)
}

// Key names the principal for a later look-up (Store.Principal): user:NAME, agent:NAME or token:NAME.
func (p Principal) Key() string {
	switch {
	case p.Agent != "":
		return "agent:" + p.Agent
	case p.User != "":
		return "user:" + p.User
	}
	return "token:" + p.Token
}

// Cred names the credential the principal came with, for CredentialLive: token:NAME or grant:ID; none for
// a person.
func (p Principal) Cred() string {
	switch {
	case p.Token != "":
		return "token:" + p.Token
	case p.Grant != "":
		return "grant:" + p.Grant
	}
	return ""
}

// CredentialLive reports whether the credential named by cred (Principal.Cred, key:FINGERPRINT for an
// SSH key, connect:ID for a connection token) still works for p: the token exists and has not expired,
// the grant has not been revoked or expired, the key is still p's, the connection token has not ended.
func (s *Store) CredentialLive(cred string, p Principal) bool {
	kind, name, _ := strings.Cut(cred, ":")
	now := s.now()
	switch kind {
	case "token":
		for _, t := range s.Tokens() {
			if t.Name == name {
				return !t.Expired(now) && t.Agent == p.Agent
			}
		}
	case "grant":
		g, ok := s.Grant(name)
		return ok && !g.Expired(now) && g.Agent == p.Agent
	case "kube": // a person's credential for kubectl, by its ID (kube_record.go)
		return p.Person() && s.kubeCredentialLive(p.User, name)
	case "connect": // a person's connection token for their own SSH client, by its ID (connect_tokens.go)
		return p.Person() && s.connectTokenLive(p.User, name)
	case "key":
		if p.Person() {
			a, ok := s.Account(p.User)
			return ok && !a.Disabled && hasSSHKey(a.SSHKeys, name)
		}
		if p.Agent == "" {
			return s.KeyHolder(name) == "token "+p.Token
		}
		a, ok := s.Agent(p.Agent)
		if !ok {
			return false
		}
		for _, k := range a.SSHKeys {
			if k.Fingerprint == name {
				return k.Via != cred && s.keyLive(k, p)
			}
		}
	}
	return false
}

// Has reports whether the principal may use scope now.
func (p Principal) Has(scope string) bool { return slices.Contains(p.Scopes, scope) }

// Reaches reports whether the principal may reach machine through the SSH channel: it holds
// machines:ssh and its machine access covers the machine.
func (p Principal) Reaches(machine string) bool {
	return p.Has("machines:ssh") && p.Covers(machine)
}

// Covers reports whether the principal's machine access covers machine (machines:ssh aside).
func (p Principal) Covers(machine string) bool {
	return p.MachineAccess.Covers(machine)
}

// NoMachines reports whether the principal's machine access covers no machine at all.
func (p Principal) NoMachines() bool { return p.None() }

// MachinesLimited reports whether some enrolled or future machine is outside the principal's access:
// anything short of all machines.
func (p Principal) MachinesLimited() bool { return !p.IsAll() }

// Owner reports whether the principal is a person whose role is owner: who reaches every machine, cluster
// and database without a rule, and sees every record. It says nothing of an agent, which reaches what its
// own rules name. For what an owner may do, rather than what an owner sees and reaches, ask Administers.
func (p Principal) Owner() bool { return p.owner && p.Person() }

// Person reports whether the principal is a person signed in to the console, themself and not their agent:
// only for what stays a person's (PersonOnly) and for what a person has as such, an account of their own.
// To tell people and their agents from tokens of their own, ask ActsForPerson.
func (p Principal) Person() bool { return p.User != "" && p.Agent == "" }

// resolved finishes a principal: its machine access is what every layer allows now, and a principal
// that reaches no machine holds no machines:ssh either.
func resolved(p Principal, now time.Time, layers ...MachineAccess) Principal {
	live := make([]MachineAccess, len(layers))
	for i, l := range layers {
		live[i] = l.Live(now)
	}
	p.MachineAccess = IntersectAccess(live...)
	if p.NoMachines() {
		p.Scopes = slices.DeleteFunc(p.Scopes, func(s string) bool { return s == "machines:ssh" })
	}
	return p
}

func intersect(a, b []string) []string {
	out := []string{}
	for _, x := range a {
		if slices.Contains(b, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// resolveRules finishes a principal from its layers of access rules (access_rules.go), within ceilings
// (an OAuth sign-in's consent): its machine access is what every layer and ceiling allows now.
//
// A principal whose rules give it databases and no machine keeps machines:ssh: it signs in to the SSH
// channel to reach them, and the databases' own checks (UsesDatabase) say which.
func resolveRules(tx kv.Tx, p Principal, now time.Time, layers []accessLayer, ceilings ...MachineAccess) Principal {
	machines, facts := machineFacts(tx)
	coarse := make([]MachineAccess, 0, len(layers)+len(ceilings))
	for _, l := range layers {
		coarse = append(coarse, l.coarse(machines, facts, now))
	}
	ssh := p.Has("machines:ssh")
	p = resolved(p, now, append(coarse, ceilings...)...)
	p.layers, p.facts, p.at = layers, facts, now
	p.namedCeiling = slices.ContainsFunc(ceilings, func(c MachineAccess) bool { return !c.IsAll() })
	p.clustersAllowed = len(ceilings) > 0 && !slices.ContainsFunc(ceilings, func(c MachineAccess) bool { return !c.IsEverything() })
	if ssh && !p.Has("machines:ssh") && !p.namedCeiling && len(layers) > 0 &&
		!slices.ContainsFunc(layers, func(l accessLayer) bool { return !l.selectsDatabases(now) }) {
		p.Scopes = append(p.Scopes, "machines:ssh")
	}
	return p
}

// personLayer is a person's layer: every machine for an owner, their rules for anyone else.
func personLayer(tx kv.Tx, a Account, now time.Time) accessLayer {
	if a.Role == "owner" {
		return accessLayer{every: true}
	}
	return layerFor(tx, "user:"+a.Username, now)
}

// agentPrincipal resolves an agent: it and its owner must exist and be enabled, and it must not have ended;
// it may do what its preset and its owner's role both allow, on the machines both its rules and its owner's
// allow, and within extra ceilings (a grant's) as well. Whatever an agent comes with, and whatever it left to
// run for it (saved jobs, healing rules), is resolved here, so that an agent that is disabled or has ended is
// refused everywhere at once.
func agentPrincipal(tx kv.Tx, name string, now time.Time, extra ...MachineAccess) (Principal, bool) {
	a, ok := getAgent(tx, name)
	if !ok || a.Disabled || a.Ended(now) {
		return Principal{}, false
	}
	return agentWould(tx, a, now, extra...)
}

// agentWould is agentPrincipal for an agent that is disabled or has ended too: what it may do once it is
// enabled or has a later end, only to show it.
func agentWould(tx kv.Tx, a Agent, now time.Time, extra ...MachineAccess) (Principal, bool) {
	owner, ok := getAccount(tx, a.Owner)
	if !ok || owner.Disabled {
		return Principal{}, false
	}
	p := Principal{User: a.Owner, Agent: a.Name, Preset: a.Preset, made: a.Created, ends: a.Ends, Expires: a.Ends, Scopes: intersect(withVault(a.Preset, a.Wanted()), withVault("", RoleScopes(owner.Role))),
		owner: a.Preset == PresetOwner && owner.Role == "owner"}
	return resolveRules(tx, p, now, []accessLayer{layerFor(tx, "agent:"+a.Name, now), personLayer(tx, owner, now)}, extra...), true
}

// VaultScope is an agent's use of the vault. Every agent's preset gives it, whatever its owner's role:
// it reaches only the items someone granted that agent, and the vault caps each grant by the owner's
// own permission on the item. A custom agent has it when chosen, and an auditor never: it reads what was
// done with secrets, not the secrets.
const VaultScope = "secrets:use"

// withVault adds VaultScope to scopes, unless preset is custom or an auditor's.
func withVault(preset string, scopes []string) []string {
	if preset == PresetCustom || preset == PresetAuditor || slices.Contains(scopes, VaultScope) {
		return scopes
	}
	return append(slices.Clone(scopes), VaultScope)
}

// grantPrincipal resolves an agent reached through one of its OAuth grants: the agent as it is now. A grant
// from when the consent named a preset and machines stays within them (Grant): with no machine in common
// with its agent it reaches none, and holds no machines:ssh.
func grantPrincipal(tx kv.Tx, g Grant, now time.Time) (Principal, bool) {
	p, ok := agentPrincipal(tx, g.Agent, now, g.MachineAccess)
	if !ok {
		return Principal{}, false
	}
	if g.Preset != "" {
		p.Scopes = intersect(p.Scopes, withVault(g.Preset, PresetScopes(g.Preset)))
		p.owner = p.owner && g.Preset == PresetOwner
	}
	p.Grant, p.Client, p.Expires = g.ID, g.ClientName, earlier(g.Expires, p.ends)
	return p, true
}

// PrincipalWith resolves a principal by its key (Principal.Key) and the credential it came with
// (Principal.Cred): an agent reached through an OAuth grant may do what that grant allows, which can be
// less than the agent may, and so may one reached with a key or a token it got through the grant.
func (s *Store) PrincipalWith(key, cred string) (Principal, bool) {
	if fp, isKey := strings.CutPrefix(cred, "key:"); isKey {
		via := s.keyVia(key, fp)
		if id, isGrant := strings.CutPrefix(via, "grant:"); isGrant {
			if g, ok := s.Grant(id); ok && "agent:"+g.Agent != key { // given through another agent's sign-in, which says nothing of this one
				return s.Principal(key)
			}
		}
		return s.PrincipalWith(key, via)
	}
	if name, isToken := strings.CutPrefix(cred, "token:"); isToken {
		if t, ok := s.mintedToken(name); ok && "agent:"+t.Agent == key {
			return s.TokenPrincipal(t)
		}
		return s.Principal(key)
	}
	id, isGrant := strings.CutPrefix(cred, "grant:")
	if !isGrant {
		return s.Principal(key)
	}
	var p Principal
	ok := false
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		gs := grants(tx, func(g Grant) bool { return g.ID == id })
		if len(gs) == 0 || gs[0].Expired(now) || "agent:"+gs[0].Agent != key {
			return nil
		}
		p, ok = grantPrincipal(tx, gs[0], now)
		return nil
	})
	return p, ok
}

// AccountPrincipal resolves a person: an enabled account, which may do what its role allows.
func (s *Store) AccountPrincipal(username string) (Principal, bool) {
	var p Principal
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		a, found := getAccount(tx, username)
		if found && !a.Disabled {
			p, ok = personPrincipal(tx, a, s.now()), true
		}
		return nil
	})
	return p, ok
}

// personPrincipal is a person, who may do what their role allows on the machines their rules reach.
func personPrincipal(tx kv.Tx, a Account, now time.Time) Principal {
	p := resolveRules(tx, Principal{User: a.Username, made: a.Created, Scopes: RoleScopes(a.Role)}, now, []accessLayer{personLayer(tx, a, now)})
	p.owner = a.Role == "owner"
	return p
}

// TokenPrincipal resolves a token that has been verified: an agent's, or one of its own.
func (s *Store) TokenPrincipal(t Token) (Principal, bool) {
	var p Principal
	ok := false
	now := s.now()
	if t.Agent == "" {
		p = Principal{Token: t.Name, Scopes: slices.Clone(t.Scopes), Subject: t.Subject, Expires: t.Expires}
		if !slices.ContainsFunc(t.Scopes, func(sc string) bool { return slices.Contains(PeopleScopes, sc) }) {
			// a machine's or a service's token, on the gateway's hot path: it never reaches a machine
			return resolved(p, now, NamedAccess()), true
		}
		_ = s.db.View(func(tx kv.Tx) error {
			p = resolveRules(tx, p, now, []accessLayer{layerFor(tx, "token:"+t.Name, now)})
			return nil
		})
		return p, true
	}
	_ = s.db.View(func(tx kv.Tx) error {
		p, ok = agentTokenPrincipal(tx, t, now)
		return nil
	})
	p.Token, p.Expires = t.Name, earlier(t.Expires, p.ends)
	return p, ok
}

// AgentPrincipal resolves an agent by name, for its SSH keys and for later checks: it must have a
// credential that has not expired, and Expires is when the last one does, none when one of them does not.
func (s *Store) AgentPrincipal(name string) (Principal, bool) {
	var p Principal
	ok := false
	now := s.now()
	var last time.Time
	signsIn, endless := false, false
	works := func(until time.Time) { // a credential that has not expired, zero: without an end
		signsIn, endless = true, endless || until.IsZero()
		if until.After(last) {
			last = until
		}
	}
	_ = s.db.View(func(tx kv.Tx) error {
		if p, ok = agentPrincipal(tx, name, now); !ok {
			return nil
		}
		for _, g := range grants(tx, func(g Grant) bool { return g.Agent == name && !g.Expired(now) }) {
			works(g.Expires)
		}
		return nil
	})
	if !ok {
		return Principal{}, false
	}
	for _, t := range s.AgentTokens(name) {
		if !t.Expired(now) {
			works(t.Expires)
		}
	}
	if !signsIn {
		return Principal{}, false
	}
	if endless {
		last = time.Time{}
	}
	p.Expires = earlier(last, p.ends)
	return p, true
}

// AgentPrincipalAnyway resolves an agent by name as it would be with a live credential, whether or not it
// has one, or is disabled: only for showing what it reaches.
func (s *Store) AgentPrincipalAnyway(name string) (Principal, bool) {
	var p Principal
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if a, found := getAgent(tx, name); found {
			p, ok = agentWould(tx, a, s.now())
		}
		return nil
	})
	return p, ok
}

// Principal resolves a key made by Principal.Key, afresh.
func (s *Store) Principal(key string) (Principal, bool) {
	kind, name, ok := strings.Cut(key, ":")
	if !ok || name == "" {
		return Principal{}, false
	}
	switch kind {
	case "user":
		return s.AccountPrincipal(name)
	case "agent":
		return s.AgentPrincipal(name)
	case "token":
		for _, t := range s.Tokens() {
			if t.Name == name && t.Agent == "" && !t.Expired(s.now()) {
				return s.TokenPrincipal(t)
			}
		}
	}
	return Principal{}, false
}

// Authenticate resolves a bearer secret: a static token (lbt_…) or an OAuth access token (lba_…).
func (s *Store) Authenticate(secret string) (Principal, bool) {
	switch {
	case strings.HasPrefix(secret, TokenPrefix):
		t, ok := s.VerifyToken(secret)
		if !ok {
			return Principal{}, false
		}
		p, live := s.TokenPrincipal(t)
		if live {
			p.proof = credentialProof{kind: proofToken, hash: hashToken(secret)}
		}
		return p, live
	case strings.HasPrefix(secret, AccessPrefix):
		return s.verifyAccess(secret)
	}
	return Principal{}, false
}

// PrincipalBySSHKey resolves a personal key, a live agent's key or an unexpired token's own key.
func (s *Store) PrincipalBySSHKey(fingerprint string) (Principal, bool) {
	if t, ok := s.TokenBySSHKey(fingerprint); ok && t.Agent == "" {
		return s.TokenPrincipal(t)
	}
	for _, a := range s.Agents("") {
		for _, k := range a.SSHKeys {
			if k.Fingerprint != fingerprint {
				continue
			}
			p, ok := s.AgentPrincipal(a.Name)
			if !ok || !s.keyLive(k, p) {
				return Principal{}, false
			}
			return s.PrincipalWith(p.Key(), "key:"+fingerprint) // no more than the grant it was added through
		}
	}
	var p Principal
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		if a, ok := accountBySSHKey(tx, fingerprint); ok && !a.Disabled {
			p, found = personPrincipal(tx, a, s.now()), true
		}
		return nil
	})
	return p, found
}

// AddTokenSSHKey gives a token of its own (not an agent's: AddAgentSSHKey) a key for the SSH channel,
// under the same rule: a key belongs to one principal and is never a machine's connector key.
func (s *Store) AddTokenSSHKey(name string, k SSHKey) (Token, error) {
	return s.updateToken(name, addTokenKey(name, k))
}

// addTokenKey is the change AddTokenSSHKey makes.
func addTokenKey(name string, k SSHKey) func(kv.Tx, *Token) error {
	return func(tx kv.Tx, t *Token) error {
		if err := checkSSHKeyOwner(tx, k.Fingerprint, "token "+name); err != nil {
			return err
		}
		if t.Agent != "" {
			return fmt.Errorf("token %s is agent %s's: its keys are the agent's", name, t.Agent)
		}
		if !slices.ContainsFunc(t.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == k.Fingerprint }) {
			if len(t.SSHKeys) >= MaxSSHKeys {
				return fmt.Errorf("a token holds at most %d keys; remove one first", MaxSSHKeys)
			}
			t.SSHKeys = append(t.SSHKeys, k)
		}
		return nil
	}
}

// RemoveTokenSSHKey takes a key, by its fingerprint, from a token of its own.
func (s *Store) RemoveTokenSSHKey(name, fingerprint string) (Token, error) {
	return s.UpdateToken(name, func(t *Token) error {
		n := len(t.SSHKeys)
		t.SSHKeys = slices.DeleteFunc(t.SSHKeys, func(x SSHKey) bool { return x.Fingerprint == fingerprint })
		if len(t.SSHKeys) == n {
			return fmt.Errorf("%w: the token has no key %s", ErrNotFound, fingerprint)
		}
		return nil
	})
}
