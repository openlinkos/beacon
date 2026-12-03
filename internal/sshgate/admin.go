package sshgate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The bastion's administration: machine groups, access rules, command rules, who reaches what, and the
// records of commands and file transfers. Machine groups are changed as machines are (mayChange). Rules
// give or limit access, so they are changed by a person (or beacon on the host) with machines:write and
// access to all machines; a rule that names a critical machine, by an owner. Every change is audited
// and echoed to the chat, and what is open on the channel is checked again at once (Recheck).

// ErrNoRule is a rule that does not exist.
var ErrNoRule = errors.New("no such rule")

// ErrNoGroup is a machine group that does not exist.
var ErrNoGroup = errors.New("no such machine group")

// mayRule reports whether who may change access or command rules; critical names a critical machine the
// rule names (before or after the change).
func (g *Gate) mayRule(who Actor, critical []string) error {
	if cli(who) {
		return nil
	}
	p, ok := g.principal(who)
	switch {
	case !ok || !p.Has("machines:write"):
		return fmt.Errorf("%w: changing rules requires the machines:write scope", ErrForbidden)
	case who.Cred != "" && !g.d.Store.CredentialLive(who.Cred, p):
		return fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	case !p.Person():
		return fmt.Errorf("%w: only a person, or beacon on the host, changes access and command rules", ErrForbidden)
	case !p.IsAll():
		return fmt.Errorf("%w: changing rules requires access to all machines", ErrForbidden)
	case len(critical) > 0 && !p.Owner():
		return fmt.Errorf("%w: %s is a critical machine; only an owner, or beacon on the host, names one in a rule", ErrForbidden, strings.Join(critical, ", "))
	}
	return nil
}

// criticalNamed lists the critical machines a rule names.
func (g *Gate) criticalNamed(r *store.AccessRule) []string {
	if r == nil {
		return nil
	}
	crit := g.d.Store.CriticalMachines()
	var out []string
	for _, m := range r.Machines.Names {
		if crit[m] {
			out = append(out, m)
		}
	}
	return out
}

// storeError maps the store's errors of rules and groups to the channel's.
func storeError(err error, notFound error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %v", notFound, err) //nolint:errorlint // one wrapped error is enough
	case errors.Is(err, store.ErrConflict):
		return ErrRuleChanged
	case errors.Is(err, store.ErrDirectRule):
		return fmt.Errorf("%w: %v", ErrDirectRule, err) //nolint:errorlint // one wrapped error is enough
	case errors.Is(err, store.ErrGroupNotEmpty), errors.Is(err, store.ErrGroupCycle), errors.Is(err, store.ErrBadRule), errors.Is(err, store.ErrBadGroup),
		errors.Is(err, store.ErrBadCommandRule), errors.Is(err, store.ErrExists), errors.Is(err, store.ErrMachineGroups):
		return fmt.Errorf("%w: %v", ErrBadInput, err) //nolint:errorlint // one wrapped error is enough
	}
	return err
}

// Errors of rules.
var (
	ErrRuleChanged = errors.New("the rule changed since it was read; reload it and try again")
	ErrDirectRule  = errors.New("this rule is a subject's own machine access")
)

// ---- access rules

// AccessRuleView is a rule as the API shows it: State is active, scheduled (before valid_from),
// expired (after valid_until) or disabled; Enabled the switch.
type AccessRuleView struct {
	store.AccessRule
	Enabled bool   `json:"enabled"`
	State   string `json:"state"`
	Direct  bool   `json:"direct"`
}

func (g *Gate) ruleView(r store.AccessRule) AccessRuleView {
	v := AccessRuleView{AccessRule: r, Enabled: !r.Disabled, Direct: r.Direct()}
	now := g.now()
	switch {
	case r.Disabled:
		v.State = "disabled"
	case !r.ValidFrom.IsZero() && now.Before(r.ValidFrom):
		v.State = "scheduled"
	case !r.ValidUntil.IsZero() && !now.Before(r.ValidUntil):
		v.State = "expired"
	default:
		v.State = "active"
	}
	if v.Subjects == nil {
		v.Subjects = []store.Subject{}
	}
	return v
}

// AccessRules lists the access rules.
func (g *Gate) AccessRules() []AccessRuleView {
	out := []AccessRuleView{}
	for _, r := range g.d.Store.AccessRules() {
		out = append(out, g.ruleView(r))
	}
	return out
}

// AccessRule returns one access rule.
func (g *Gate) AccessRule(id string) (AccessRuleView, error) {
	r, ok := g.d.Store.AccessRule(id)
	if !ok {
		return AccessRuleView{}, fmt.Errorf("%w %q", ErrNoRule, id)
	}
	return g.ruleView(r), nil
}

// SaveAccessRule adds a rule (no ID) or replaces one at version ifVersion (0: whatever it is).
func (g *Gate) SaveAccessRule(ctx context.Context, who Actor, r store.AccessRule, ifVersion int64) (AccessRuleView, error) {
	if g == nil {
		return AccessRuleView{}, ErrDisabled
	}
	check := func(before, after *store.AccessRule) error {
		return g.mayRule(who, append(g.criticalNamed(before), g.criticalNamed(after)...))
	}
	before, after, err := g.d.Store.SaveAccessRule(r, ifVersion, who.Name, who.Via, check)
	if err != nil {
		return AccessRuleView{}, storeError(err, ErrNoRule)
	}
	g.Recheck()
	if before == nil {
		g.post(ctx, i18n.T(g.lang(), "%s added access rule %s", who.Name, after.Name))
	} else {
		g.post(ctx, i18n.T(g.lang(), "%s changed access rule %s", who.Name, after.Name))
	}
	return g.ruleView(after), nil
}

// DeleteAccessRule removes a rule.
func (g *Gate) DeleteAccessRule(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	check := func(before, _ *store.AccessRule) error { return g.mayRule(who, g.criticalNamed(before)) }
	old, err := g.d.Store.DeleteAccessRule(id, who.Name, who.Via, check)
	if err != nil {
		return storeError(err, ErrNoRule)
	}
	g.Recheck()
	g.post(ctx, i18n.T(g.lang(), "%s removed access rule %s", who.Name, old.Name))
	return nil
}

// ---- who reaches what

// Reach is what a subject may do on one machine: each account and its actions, and the rules that give
// it (the subject's own layer: an agent's rules, not its owner's).
type Reach struct {
	Machine  string               `json:"machine"`
	Critical bool                 `json:"critical,omitempty"`
	Access   []store.AccountGrant `json:"access"`
	Rules    []string             `json:"rules"`
}

// SubjectAccess is what a subject reaches now.
type SubjectAccess struct {
	Subject  string  `json:"subject"`
	Name     string  `json:"name"`
	Every    bool    `json:"every,omitempty"` // an owner: every machine, as every account
	All      bool    `json:"all,omitempty"`   // every machine that is not critical, machines added later included
	Machines []Reach `json:"machines"`
}

// ErrNoSubject is a subject that does not resolve.
var ErrNoSubject = errors.New("no such subject")

// Access is what the subject key (user:NAME, agent:NAME, token:NAME; none: who itself) reaches now. Only
// who itself, a person with machines:write or beacon on the host may ask about another.
func (g *Gate) Access(who Actor, key string) (SubjectAccess, error) {
	if g == nil {
		return SubjectAccess{}, ErrDisabled
	}
	if key == "" {
		key = who.Key
	}
	if key != who.Key && !cli(who) {
		p, ok := g.principal(who)
		if !ok || !p.Person() || !p.Has("machines:write") {
			return SubjectAccess{}, fmt.Errorf("%w: only a person with machines:write asks what others reach", ErrForbidden)
		}
	}
	p, ok := g.d.Store.Principal(key)
	if !ok && strings.HasPrefix(key, "agent:") { // an agent without a live credential reaches what it would with one
		p, ok = g.d.Store.AgentPrincipalAnyway(strings.TrimPrefix(key, "agent:"))
	}
	if !ok {
		return SubjectAccess{}, fmt.Errorf("%w %q: give user:NAME, agent:NAME or token:NAME", ErrNoSubject, key)
	}
	p = p.AnyAddress() // what its rules give from wherever they allow, the rules saying where
	out := SubjectAccess{Subject: key, Name: p.Name(), Every: p.IsEvery(), All: p.IsAll() && !p.IsEvery(), Machines: []Reach{}}
	for _, m := range g.d.Store.Machines() {
		grants := p.Grants(m)
		if len(grants) == 0 {
			continue
		}
		r := Reach{Machine: m.Name, Critical: m.Critical, Access: grants, Rules: []string{}}
		for _, rule := range p.RulesFor(m) {
			r.Rules = append(r.Rules, rule.ID)
		}
		out.Machines = append(out.Machines, r)
	}
	slices.SortFunc(out.Machines, func(a, b Reach) int { return strings.Compare(a.Machine, b.Machine) })
	return out, nil
}

// Reacher is a subject that reaches a machine: who, what as, and through which rules.
type Reacher struct {
	Subject string               `json:"subject"` // user:NAME, agent:NAME or token:NAME
	Name    string               `json:"name"`
	Kind    string               `json:"kind"` // person, agent or token
	Owner   bool                 `json:"owner,omitempty"`
	Access  []store.AccountGrant `json:"access"`
	Rules   []string             `json:"rules"`
}

// Reachers lists who reaches the machine now: every person, agent and token of its own that may do
// something there, and how.
func (g *Gate) Reachers(name string) ([]Reacher, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	m, ok := g.d.Store.Machine(name)
	if !ok {
		return nil, fmt.Errorf("%w called %q", ErrNoMachine, name)
	}
	out := []Reacher{}
	add := func(kind string, p store.Principal) {
		p = p.AnyAddress() // from wherever its rules allow; the rules say where
		grants := p.Grants(m)
		if len(grants) == 0 {
			return
		}
		r := Reacher{Subject: p.Key(), Name: p.Name(), Kind: kind, Owner: p.Owner(), Access: grants, Rules: []string{}}
		for _, rule := range p.RulesFor(m) {
			r.Rules = append(r.Rules, rule.ID)
		}
		out = append(out, r)
	}
	for _, a := range g.d.Store.Accounts() {
		if p, ok := g.d.Store.AccountPrincipal(a.Username); ok {
			add("person", p)
		}
	}
	for _, a := range g.d.Store.Agents("") {
		if p, ok := g.d.Store.AgentPrincipalAnyway(a.Name); ok {
			add("agent", p)
		}
	}
	for _, t := range g.d.Store.Tokens() {
		if t.Agent == "" && g.now().Before(t.Expires) {
			if p, ok := g.d.Store.TokenPrincipal(t); ok {
				add("token", p)
			}
		}
	}
	return out, nil
}

// ---- machine groups

// MachineGroupView is a machine group as the API shows it: its path from the top and how many machines
// sit in it directly.
type MachineGroupView struct {
	store.MachineGroup
	Path     string `json:"path"`
	Machines int    `json:"machines"`
}

// MachineGroups lists the machine groups, by path.
func (g *Gate) MachineGroups() []MachineGroupView {
	groups := g.d.Store.MachineGroups()
	paths := store.GroupPaths(groups)
	count := map[string]int{}
	for _, m := range g.d.Store.Machines() {
		for _, id := range m.Groups {
			count[id]++
		}
	}
	out := make([]MachineGroupView, 0, len(groups))
	for _, gr := range groups {
		out = append(out, MachineGroupView{MachineGroup: gr, Path: paths[gr.ID], Machines: count[gr.ID]})
	}
	return out
}

func (g *Gate) groupView(id string) (MachineGroupView, error) {
	for _, v := range g.MachineGroups() {
		if v.ID == id {
			return v, nil
		}
	}
	return MachineGroupView{}, fmt.Errorf("%w %q", ErrNoGroup, id)
}

// SaveMachineGroup adds a group (no ID) or renames, moves or notes one.
func (g *Gate) SaveMachineGroup(ctx context.Context, who Actor, gr store.MachineGroup) (MachineGroupView, error) {
	if g == nil {
		return MachineGroupView{}, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return MachineGroupView{}, err
	}
	adding := gr.ID == ""
	saved, err := g.d.Store.SaveMachineGroup(gr, who.Name, who.Via)
	if err != nil {
		return MachineGroupView{}, storeError(err, ErrNoGroup)
	}
	g.Recheck() // a group moved under another changes what rules on that one select
	if adding {
		g.post(ctx, i18n.T(g.lang(), "%s added machine group %s", who.Name, saved.Name))
	}
	return g.groupView(saved.ID)
}

// DeleteMachineGroup removes a group with no groups under it; its machines leave it.
func (g *Gate) DeleteMachineGroup(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return err
	}
	gr, ok := g.d.Store.MachineGroup(id)
	if !ok {
		return fmt.Errorf("%w %q", ErrNoGroup, id)
	}
	if _, err := g.d.Store.DeleteMachineGroup(id, who.Name, who.Via); err != nil {
		return storeError(err, ErrNoGroup)
	}
	g.Recheck()
	g.post(ctx, i18n.T(g.lang(), "%s removed machine group %s", who.Name, gr.Name))
	return nil
}

// SetGroupMachines puts machines in a group (add) and takes others out of it (remove), each a change
// of that machine's settings, in its history.
func (g *Gate) SetGroupMachines(ctx context.Context, who Actor, id string, add, remove []string) (MachineGroupView, error) {
	if g == nil {
		return MachineGroupView{}, ErrDisabled
	}
	if _, ok := g.d.Store.MachineGroup(id); !ok {
		return MachineGroupView{}, fmt.Errorf("%w %q", ErrNoGroup, id)
	}
	change := func(name string, in bool) error {
		m, ok := g.d.Store.Machine(name)
		if !ok {
			return fmt.Errorf("%w called %q", ErrNoMachine, name)
		}
		groups := slices.DeleteFunc(slices.Clone(m.Groups), func(x string) bool { return x == id })
		if in {
			groups = append(groups, id)
		}
		if slices.Equal(compact(groups), compact(m.Groups)) {
			return nil
		}
		_, err := g.applyMachineMetadata(ctx, who, name, MachineUpdate{Groups: &groups}, 0)
		return err
	}
	for _, name := range add {
		if err := change(name, true); err != nil {
			return MachineGroupView{}, err
		}
	}
	for _, name := range remove {
		if err := change(name, false); err != nil {
			return MachineGroupView{}, err
		}
	}
	return g.groupView(id)
}

func compact(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return slices.Compact(out)
}

// ---- command rules

// CommandRules lists the command rules in the order they are applied.
func (g *Gate) CommandRules() []store.CommandRule {
	out := g.d.Store.CommandRules()
	if out == nil {
		out = []store.CommandRule{}
	}
	return out
}

// CommandRule returns one command rule.
func (g *Gate) CommandRule(id string) (store.CommandRule, error) {
	r, ok := g.d.Store.CommandRule(id)
	if !ok {
		return store.CommandRule{}, fmt.Errorf("%w %q", ErrNoRule, id)
	}
	return r, nil
}

// SaveCommandRule adds a command rule (no ID) or replaces one at version ifVersion (0: whatever it is).
func (g *Gate) SaveCommandRule(ctx context.Context, who Actor, r store.CommandRule, ifVersion int64) (store.CommandRule, error) {
	if g == nil {
		return store.CommandRule{}, ErrDisabled
	}
	if err := g.mayRule(who, nil); err != nil {
		return store.CommandRule{}, err
	}
	adding := r.ID == ""
	saved, err := g.d.Store.SaveCommandRule(r, ifVersion, who.Name, who.Via)
	if err != nil {
		return store.CommandRule{}, storeError(err, ErrNoRule)
	}
	if adding {
		g.post(ctx, i18n.T(g.lang(), "%s added command rule %s (%s)", who.Name, saved.Name, saved.Action))
	} else {
		g.post(ctx, i18n.T(g.lang(), "%s changed command rule %s (%s)", who.Name, saved.Name, saved.Action))
	}
	return saved, nil
}

// DeleteCommandRule removes a command rule.
func (g *Gate) DeleteCommandRule(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	if err := g.mayRule(who, nil); err != nil {
		return err
	}
	old, err := g.d.Store.DeleteCommandRule(id, who.Name, who.Via)
	if err != nil {
		return storeError(err, ErrNoRule)
	}
	g.post(ctx, i18n.T(g.lang(), "%s removed command rule %s", who.Name, old.Name))
	return nil
}

// CommandCheck is which command rule would decide a command: the rule, or none (allowed).
type CommandCheck struct {
	Action string             `json:"action"` // block, alert or allow
	Rule   *store.CommandRule `json:"rule,omitempty"`
}

// CheckCommand says what the command rules would do with a command by subject key on machine.
func (g *Gate) CheckCommand(key, machine, command string) (CommandCheck, error) {
	m, ok := g.d.Store.Machine(machine)
	if !ok {
		return CommandCheck{}, fmt.Errorf("%w called %q", ErrNoMachine, machine)
	}
	r, found := g.d.Store.CommandVerdict(key, m, command)
	if !found {
		return CommandCheck{Action: store.CommandAllow}, nil
	}
	return CommandCheck{Action: r.Action, Rule: &r}, nil
}

// ---- records of commands and transfers, as a principal may see them

// recordFilter narrows f to what p may see: an owner everything; anyone else the records of the machines
// enrolled now that it covers, and of the clusters it covers (store.ClusterTarget). The list is never
// nil for anyone but an owner, so that covering nothing sees nothing.
func (g *Gate) recordFilter(p store.Principal, f store.RecordFilter) (store.RecordFilter, []string, bool) {
	access := g.d.Store.SessionAccess(p)
	if !access.Details() {
		return f, nil, false
	}
	if p.IsEvery() {
		return f, nil, true
	}
	machines := []string{}
	for _, m := range g.d.Store.Machines() {
		if p.Covers(m.Name) {
			machines = append(machines, m.Name)
		}
	}
	return f, append(machines, access.ClusterTargets()...), true
}

// CommandRecords lists the command records p may see, newest first, and how many match.
func (g *Gate) CommandRecords(p store.Principal, f store.RecordFilter) ([]store.CommandRecord, int, error) {
	f, machines, ok := g.recordFilter(p, f)
	if !ok {
		return []store.CommandRecord{}, 0, nil
	}
	return g.d.Store.CommandRecordsOn(f, machines)
}

// TransferRecords lists the file transfers p may see, newest first, and how many match.
func (g *Gate) TransferRecords(p store.Principal, f store.RecordFilter) ([]store.TransferRecord, int, error) {
	f, machines, ok := g.recordFilter(p, f)
	if !ok {
		return []store.TransferRecord{}, 0, nil
	}
	return g.d.Store.TransferRecordsOn(f, machines)
}

// maxSessionCommands is how many command records a session's list of commands reads, the newest.
const maxSessionCommands = 1000

// SessionCommands lists a session's commands as p may see them: a shell's from its transcript, with
// where each starts in the recording and how it ended; a command's own; a forward's SQL statements.
func (g *Gate) SessionCommands(ctx context.Context, p store.Principal, id string) ([]Command, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return nil, err
	}
	t := g.transcript(ctx, r, "")
	out := []Command{}
	switch {
	case len(t.Commands) > 0:
		for _, c := range t.Commands {
			if c.Offset == 0 && !c.Started.IsZero() {
				c.Offset = c.Started.Sub(r.Started).Seconds()
			}
			c.Output = ""
			out = append(out, c)
		}
	case (r.Kind == "exec" || r.Kind == KindKubeExec) && r.Command != "":
		c := Command{Command: r.Command, Exit: r.Exit, Started: r.Started, Risk: r.Risk}
		if !r.Ended.IsZero() {
			c.Ms = r.Ended.Sub(r.Started).Milliseconds()
		}
		out = append(out, c)
	}
	// A shell without the integration: the lines typed, as recorded. A forward: the statements sent through
	// it to a database.
	if len(out) == 0 && (r.Kind == "shell" || r.Kind == "forward") {
		f := store.RecordFilter{Machine: r.Machine, From: r.Started, Limit: maxSessionCommands, To: endOr(r.Ended)}
		if r.Kind == "forward" {
			f.Kind = store.KindSQL
		}
		recs, _, _ := g.d.Store.CommandRecordsOn(f, nil)
		for _, c := range recs {
			if c.Session == id {
				cmd := Command{Command: c.Command, Exit: c.Exit, Started: c.Time, Offset: c.Offset, Risk: c.Risk}
				if c.Principal != r.Principal { // typed by someone who joined it through a share
					cmd.By = c.Actor
				}
				if c.Kind == store.KindSQL {
					cmd.Kind, cmd.Database, cmd.DatabaseUser, cmd.Prepared = c.Kind, c.Database, c.DatabaseUser, c.Prepared
				}
				out = append(out, cmd)
			}
		}
		slices.Reverse(out) // oldest first, so that those of the same moment stay in the order they came
		slices.SortStableFunc(out, func(a, b Command) int { return a.Started.Compare(b.Started) })
	}
	return out, nil
}

// SessionTransfers lists a session's file transfers as p may see them.
func (g *Gate) SessionTransfers(p store.Principal, id string) ([]store.TransferRecord, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return nil, err
	}
	recs, _, err := g.d.Store.TransferRecordsOn(store.RecordFilter{Machine: r.Machine, From: r.Started, To: endOr(r.Ended), Limit: 1000}, nil)
	if err != nil {
		return nil, err
	}
	out := []store.TransferRecord{}
	for _, t := range recs {
		if t.Session == id {
			out = append(out, t)
		}
	}
	return out, nil
}

// endOr is t, or a time far ahead for a session still open.
func endOr(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().Add(24 * time.Hour)
	}
	return t.Add(time.Minute)
}
