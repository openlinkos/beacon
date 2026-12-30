package sshgate

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The bastion's administration: machine groups, access rules, who reaches what, and the
// records of commands and file transfers. Machine groups are changed as machines are (mayChange). Rules
// give access, so they are changed by a person or an agent with machines:write and access to all machines
// (or beacon on the host), and nobody gives in one what they may not use themselves (mayGive). Every
// change is audited and echoed to the chat, and what is open on the channel is checked again at once
// (Recheck).

// ErrNoRule is a rule that does not exist.
var ErrNoRule = errors.New("no such rule")

// ErrNoGroup is a machine group that does not exist.
var ErrNoGroup = errors.New("no such machine group")

// ErrGroupChanged refuses a save of a machine group made from an earlier version of it.
var ErrGroupChanged = errors.New("the group changed since it was read; read it again")

// mayRule reports whether who may change access rules.
func (g *Gate) mayRule(who Actor) error {
	if cli(who) {
		return nil
	}
	p, ok := g.principal(who)
	switch {
	case !ok || !p.Has("machines:write"):
		return fmt.Errorf("%w: changing rules requires the machines:write scope%s", ErrForbidden, p.RequestHint())
	case who.Cred != "" && !g.d.Store.CredentialLive(who.Cred, p):
		return fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	case !p.ActsForPerson():
		return fmt.Errorf("%w: a token of its own does not change access rules; a person, their agent or beacon on the host does", ErrForbidden)
	case !p.IsAll():
		return fmt.Errorf("%w: changing rules requires access to all machines%s", ErrForbidden, p.RequestHint())
	}
	return nil
}

// mayGive holds what a change of a rule newly gives, whoever its subjects are, to what who may use
// themselves (store.Reach). A change that gives nothing new, one that narrows a rule among them, is not
// held to it.
func (g *Gate) mayGive(who Actor, before *store.AccessRule, after store.AccessRule) error {
	if cli(who) {
		return nil
	}
	given := []store.AccessRule{after}
	if before != nil {
		given = after.Beyond(*before)
	}
	if len(given) == 0 {
		return nil
	}
	p, ok := g.principal(who)
	if !ok {
		return fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	}
	reach := g.d.Store.Reach(p)
	for _, r := range given {
		if err := reach.Gives(r); err != nil {
			return fmt.Errorf("%w: %w", ErrForbidden, err)
		}
	}
	return nil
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
		errors.Is(err, store.ErrExists), errors.Is(err, store.ErrMachineGroups):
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

// SaveAccessRule adds a rule (no ID) or replaces one at version ifVersion (0: whatever it is), giving no
// more than who may use.
func (g *Gate) SaveAccessRule(ctx context.Context, who Actor, r store.AccessRule, ifVersion int64) (AccessRuleView, error) {
	if g == nil {
		return AccessRuleView{}, ErrDisabled
	}
	check := func(before, after *store.AccessRule) error {
		if err := g.mayRule(who); err != nil {
			return err
		}
		return g.mayGive(who, before, *after)
	}
	before, after, err := g.d.Store.SaveAccessRule(r, ifVersion, who.Name, who.Via, check, store.Cause{Run: who.Run, Reason: who.Reason})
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

// MayGive reports whether who may add the rule r: change rules at all, and give what it gives. It changes nothing.
func (g *Gate) MayGive(who Actor, r store.AccessRule) error {
	if g == nil {
		return ErrDisabled
	}
	if err := g.mayRule(who); err != nil {
		return err
	}
	return g.mayGive(who, nil, r)
}

// DeleteAccessRule removes a rule.
func (g *Gate) DeleteAccessRule(ctx context.Context, who Actor, id string) error {
	if g == nil {
		return ErrDisabled
	}
	check := func(_, _ *store.AccessRule) error { return g.mayRule(who) }
	old, err := g.d.Store.DeleteAccessRule(id, who.Name, who.Via, check, store.Cause{Run: who.Run, Reason: who.Reason})
	if err != nil {
		return storeError(err, ErrNoRule)
	}
	g.Recheck()
	g.post(ctx, i18n.T(g.lang(), "%s removed access rule %s", who.Name, old.Name))
	return nil
}

// ---- who reaches what

// Reach is what a subject may do on one machine: the accounts it may use it as, and the rules that give
// them (the subject's own layer: an agent's rules, not its owner's).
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
	All      bool    `json:"all,omitempty"`   // every machine, machines added later included
	Machines []Reach `json:"machines"`
}

// ErrNoSubject is a subject that does not resolve.
var ErrNoSubject = errors.New("no such subject")

// Access is what the subject key (user:NAME, agent:NAME, token:NAME; none: who itself) reaches now. Only
// who itself, a person or an agent with machines:write, or beacon on the host may ask about another.
func (g *Gate) Access(who Actor, key string) (SubjectAccess, error) {
	if g == nil {
		return SubjectAccess{}, ErrDisabled
	}
	if key == "" {
		key = who.Key
	}
	if key != who.Key && !cli(who) {
		p, ok := g.principal(who)
		if !ok || !p.ActsForPerson() || !p.Has("machines:write") {
			return SubjectAccess{}, fmt.Errorf("%w: asking what others reach requires the machines:write scope, and not a token of its own%s", ErrForbidden, p.RequestHint())
		}
	}
	p, ok := g.d.Store.Principal(key)
	if !ok && strings.HasPrefix(key, "agent:") { // an agent without a live credential reaches what it would with one
		p, ok = g.d.Store.AgentPrincipalAnyway(strings.TrimPrefix(key, "agent:"))
	}
	if !ok {
		return SubjectAccess{}, fmt.Errorf("%w %q: give user:NAME, agent:NAME or token:NAME", ErrNoSubject, key)
	}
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
		if p, ok := g.d.Store.AgentPrincipalAnyway(a.Name); ok && !a.Disabled {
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
	return g.SaveMachineGroupAtVersion(ctx, who, gr, nil)
}

// SaveMachineGroupAtVersion is SaveMachineGroup for whoever read the group at ifVersion
// (store.CheckVersion).
func (g *Gate) SaveMachineGroupAtVersion(ctx context.Context, who Actor, gr store.MachineGroup, ifVersion *int64) (MachineGroupView, error) {
	if g == nil {
		return MachineGroupView{}, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return MachineGroupView{}, err
	}
	adding := gr.ID == ""
	saved, err := g.d.Store.SaveMachineGroupAtVersion(gr, ifVersion, who.Name, who.Via, func(gr store.MachineGroup) error {
		return g.mayMove(who, func(r store.Reach) error { return r.MovesGroup(gr) })
	}, store.Cause{Run: who.Run, Reason: who.Reason})
	if errors.Is(err, store.ErrConflict) {
		return MachineGroupView{}, ErrGroupChanged
	}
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
	if _, err := g.d.Store.DeleteMachineGroup(id, who.Name, who.Via, store.Cause{Run: who.Run, Reason: who.Reason}); err != nil {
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

// ---- records of commands and transfers, as a principal may see them

// CommandRecords lists the command records p may see, newest first by the time they started, and how many
// match. Each says what is there of its session: whether it is open, has ended or is gone, and whether it
// has a recording to play.
func (g *Gate) CommandRecords(p store.Principal, f store.RecordFilter) ([]store.CommandRecord, int, error) {
	scope, ok := g.d.Store.RecordScope(p)
	if !ok {
		return []store.CommandRecord{}, 0, nil
	}
	out, total, err := g.d.Store.CommandRecordsOn(f, scope)
	g.ofSessions(out)
	g.nameItems(p, out)
	return out, total, err
}

// RunningCommands lists the commands that run now in the open sessions, as CommandRecords lists those with
// a record: the ones p may see and f selects, newest first.
func (g *Gate) RunningCommands(p store.Principal, f store.RecordFilter) []store.CommandRecord {
	out := []store.CommandRecord{}
	scope, ok := g.d.Store.RecordScope(p)
	if !ok {
		return out
	}
	for _, c := range g.runningCommands() {
		if scope.Holds(c.Machine, c.Time) && f.Running(c) {
			c.Seq, c.Running, c.SessionState, c.RecordingAvailable = 0, true, store.SessionLive, new(false)
			out = append(out, c)
		}
	}
	g.nameItems(p, out)
	slices.SortStableFunc(out, func(a, b store.CommandRecord) int { return b.Time.Compare(a.Time) })
	return out
}

// CommandList is a page of the command records, how many match in all, and, on the first page, the
// commands that run now (not nil there, however few).
type CommandList struct {
	Commands []store.CommandRecord `json:"commands"`
	Total    int                   `json:"total"`
	Running  []store.CommandRecord `json:"running,omitzero"`
	// Resume and More answer a filter that resumes (store.RecordFilter.Resume): the sequence number to
	// resume after next time, and whether there is more to read now.
	Resume *uint64 `json:"resume,omitempty"`
	More   bool    `json:"more,omitempty"`
}

// Commands lists the command records p may see and f selects, with those that run now on the first page:
// what the API and MCP answer.
func (g *Gate) Commands(p store.Principal, f store.RecordFilter) (CommandList, error) {
	if g == nil {
		return CommandList{}, ErrDisabled
	}
	if f.Resume {
		return g.commandsAfter(p, f)
	}
	var running []store.CommandRecord
	if f.Offset == 0 { // read first: one that ends meanwhile is in both, and left out below, rather than in neither
		running = g.RunningCommands(p, f)
	}
	out, total, err := g.CommandRecords(p, f)
	if err != nil {
		return CommandList{}, err
	}
	running = slices.DeleteFunc(running, func(c store.CommandRecord) bool {
		return slices.ContainsFunc(out, func(r store.CommandRecord) bool {
			return r.Session == c.Session && math.Abs(r.Offset-c.Offset) < 0.002
		})
	})
	return CommandList{Commands: out, Total: total, Running: running}, nil
}

// commandsAfter lists the command records written after f.ResumeAfter, in that order. Those that run now
// are not among them: each has its record when it ends.
func (g *Gate) commandsAfter(p store.Principal, f store.RecordFilter) (CommandList, error) {
	head, err := g.d.Store.CommandHead() // first: what is written meanwhile is for the next time
	if err != nil {
		return CommandList{}, err
	}
	out := CommandList{Resume: &head}
	out.Commands, out.Total, out.More, err = recordedAfter(f, &head, func(f store.RecordFilter) ([]store.CommandRecord, int, error) { return g.CommandRecords(p, f) },
		func(c store.CommandRecord) uint64 { return c.Seq })
	return out, err
}

// errBeyond is the answer for a place after everything recorded: a database put back from a backup.
var errBeyond = fmt.Errorf("%w: after is beyond what is recorded; begin again with a time", ErrBadInput)

// recordedAfter reads the records written after f.ResumeAfter in a log whose last one is resume, in that
// order, how many there are and whether there are more than it gives: resume is then the last it gives.
func recordedAfter[T any](f store.RecordFilter, resume *uint64, read func(store.RecordFilter) ([]T, int, error), seq func(T) uint64) (out []T, total int, more bool, err error) {
	switch {
	case f.ResumeAfter > *resume:
		return nil, 0, false, errBeyond
	case f.ResumeAfter == *resume: // MaxSeq 0 would bound nothing
		return []T{}, 0, false, nil
	}
	f.MaxSeq, f.Offset = *resume, 0
	if out, total, err = read(f); err != nil {
		return nil, 0, false, err
	}
	if more = total > len(out) && len(out) > 0; more {
		*resume = seq(out[len(out)-1])
	}
	return out, total, more, nil
}

// ofSessions says of each record what is there of its session, from one read of the sessions they name.
func (g *Gate) ofSessions(cs []store.CommandRecord) {
	ids := make([]string, len(cs))
	for i, c := range cs {
		ids[i] = c.Session
	}
	of := g.d.Store.SessionsOf(ids)
	for i := range cs {
		r, there := of[cs[i].Session]
		cs[i].SessionState = g.sessionState(r, there)
		cs[i].RecordingAvailable = new(there && replays(r))
	}
}

// sessionState is live, ended or gone, for session r, if it is there.
func (g *Gate) sessionState(r store.SessionRecord, there bool) string {
	switch {
	case !there:
		return store.SessionGone
	case g.Live(r.ID):
		return store.SessionLive
	}
	return store.SessionEnded
}

// CommandsApart are the kinds of command record a list of what people and agents ran leaves out unless
// it is asked for them: a job's commands, which are in the run history, and Beacon's own.
var CommandsApart = []string{"job", store.KindBeacon}

// CommandTallies counts the command records p may see from start to end, the kinds in exclude left out, by
// slots of width, who ran them and on what machine.
func (g *Gate) CommandTallies(ctx context.Context, p store.Principal, exclude []string, start, end time.Time, width time.Duration) ([]events.Tally, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	scope, ok := g.d.Store.RecordScope(p)
	if !ok {
		return nil, nil
	}
	return g.d.Store.CommandTallies(ctx, scope, exclude, start, end, width)
}

// TransferRecords lists the file transfers p may see, newest first, and how many match, each with what is
// there of its session.
func (g *Gate) TransferRecords(p store.Principal, f store.RecordFilter) ([]store.TransferRecord, int, error) {
	scope, ok := g.d.Store.RecordScope(p)
	if !ok {
		return []store.TransferRecord{}, 0, nil
	}
	out, total, err := g.d.Store.TransferRecordsOn(f, scope)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, len(out))
	for i, t := range out {
		ids[i] = t.Session
	}
	of := g.d.Store.SessionsOf(ids)
	for i := range out {
		r, there := of[out[i].Session]
		out[i].SessionState = g.sessionState(r, there)
	}
	return out, total, nil
}

// TransferList is a page of the file transfers, and how many match in all. Resume and More answer a filter
// that resumes, as CommandList's do.
type TransferList struct {
	Transfers []store.TransferRecord `json:"transfers"`
	Total     int                    `json:"total"`
	Resume    *uint64                `json:"resume,omitempty"`
	More      bool                   `json:"more,omitempty"`
}

// Transfers lists the file transfers p may see and f selects, newest first, or, when f resumes, those
// written after f.ResumeAfter in that order.
func (g *Gate) Transfers(p store.Principal, f store.RecordFilter) (out TransferList, err error) {
	if g == nil {
		return TransferList{}, ErrDisabled
	}
	if !f.Resume {
		out.Transfers, out.Total, err = g.TransferRecords(p, f)
		return out, err
	}
	head, err := g.d.Store.TransferHead() // first: what is written meanwhile is for the next time
	if err != nil {
		return TransferList{}, err
	}
	out.Resume = &head
	out.Transfers, out.Total, out.More, err = recordedAfter(f, &head, func(f store.RecordFilter) ([]store.TransferRecord, int, error) { return g.TransferRecords(p, f) },
		func(t store.TransferRecord) uint64 { return t.Seq })
	return out, err
}

// TransferTallies counts the file transfers p may see from start to end, by slots of width, who made them
// and on what machine.
func (g *Gate) TransferTallies(ctx context.Context, p store.Principal, start, end time.Time, width time.Duration) ([]events.Tally, error) {
	if g == nil {
		return nil, ErrDisabled
	}
	scope, ok := g.d.Store.RecordScope(p)
	if !ok {
		return nil, nil
	}
	return g.d.Store.TransferTallies(ctx, scope, start, end, width)
}

// JobsStartedFor gives each the runs of jobs p may see that were created from from until to, as Jobs
// lists them, the newest first and without what their machines printed, until it returns false: for
// counting them, without a list.
func (g *Gate) JobsStartedFor(p store.Principal, from, to time.Time, each func(store.Job) bool) error {
	if g == nil {
		return ErrDisabled
	}
	access := g.d.Store.SessionAccess(p)
	g.d.Store.JobsBack(from, to, func(j store.Job) bool {
		if rj := g.jobs.get(j.ID); rj != nil {
			j = g.jobView(rj)
		}
		return !g.seesJob(p, access, j) || each(j)
	})
	return nil
}

// seesJob is what mayJob answers, for many jobs: it reads no more sessions than it takes.
func (g *Gate) seesJob(p store.Principal, access store.SessionAccess, j store.Job) bool {
	if p.Did(j.Principal, j.Created) {
		return true
	}
	return access.Details() && slices.ContainsFunc(j.Results, func(r store.JobResult) bool {
		if access.Every() || !p.Covers(r.Machine) {
			return access.Every()
		}
		return access.Visible(g.jobSession(j, r))
	})
}

// jobSession is the session of a job on one of its machines, or, when it is not kept any more or never
// began, one as old as the job: it says of no enrolment that it is the machine's current one.
func (g *Gate) jobSession(j store.Job, r store.JobResult) store.SessionRecord {
	if rec, ok := g.d.Store.Session(r.Session); ok {
		return rec
	}
	return store.SessionRecord{Machine: r.Machine, Started: j.Created}
}

// MayReadJobs says of each entry of the operation log about a job (job_*) whether p may read its detail,
// which tells what was run: as they read the job (Job) or the saved job (Schedule). What a saved job
// removed since ran, whoever oversees them reads; what a job no longer kept ran, whoever reads the
// sessions of every machine. An auditor (store.AuditScope) reads them all.
func (g *Gate) MayReadJobs(p store.Principal, entries []store.AuditEntry) []bool {
	out := make([]bool, len(entries))
	if g == nil {
		return out
	}
	access, known := g.d.Store.SessionAccess(p), map[string]bool{}
	for i, e := range entries {
		may, ok := known[e.Target]
		if !ok {
			if p.Has(store.AuditScope) {
				may = true
			} else if id, saved := strings.CutPrefix(e.Target, "schedule:"); saved {
				s, kept := g.d.Store.JobSchedule(id)
				may = overseesAll(p) || kept && g.maySee(Actor{Key: p.Key()}, p, s)
			} else if j, kept := g.d.Store.Job(e.Target); kept {
				may = g.seesJob(p, access, j)
			} else {
				may = access.Details() && !p.MachinesLimited()
			}
			known[e.Target] = may
		}
		out[i] = may
	}
	return out
}

// JobFailed reports whether a machine failed, timed out or was refused in a job's run.
func JobFailed(j store.Job) bool {
	return slices.ContainsFunc(j.Results, func(r store.JobResult) bool {
		return r.State == "failed" || r.State == "timed_out" || r.State == "refused"
	})
}

// maxSessionCommands is how many command records a session's list of commands reads, the newest.
const maxSessionCommands = 1000

// SessionCommands lists a session's commands as p may see them: a shell's from its transcript, with
// where each starts in the recording and how it ended; a command's own; a forward's SQL statements. Each
// names its command record (Record), whose output GET /api/v1/commands/{seq}/output reads, when it has
// one.
func (g *Gate) SessionCommands(ctx context.Context, p store.Principal, id string) ([]Command, error) {
	r, err := g.sessionRecordFor(p, id)
	if err != nil {
		return nil, err
	}
	t := g.transcript(ctx, r, "")
	recs, _, _ := g.d.Store.CommandRecordsOn(store.RecordFilter{Session: id, Limit: maxSessionCommands}, nil)
	slices.Reverse(recs) // oldest first, as the commands are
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
	case (r.Kind == "exec" || r.Kind == KindKubeExec && (!terminal(r) || len(recs) == 0)) && r.Command != "":
		c := Command{Command: r.Command, Exit: r.Exit, Started: r.Started, Risk: r.Risk}
		if !r.Ended.IsZero() {
			c.Ms = r.Ended.Sub(r.Started).Milliseconds()
		}
		out = append(out, c)
	}
	// A terminal still open, or one whose transcript has no lines: the lines entered so far, as recorded. A
	// forward, and an open connection to a database: the statements sent through it.
	if len(out) == 0 {
		for _, c := range recs {
			if r.Kind == "forward" && c.Kind != store.KindSQL {
				continue
			}
			cmd := Command{Command: c.Command, Within: c.Within, Exit: c.Exit, Started: c.Time, Ms: c.Ms, Offset: c.Offset, Risk: c.Risk, Record: c.Seq}
			if c.Principal != r.Principal { // typed by someone who joined it through a share
				cmd.By = c.Actor
			}
			if c.Kind == store.KindSQL {
				cmd.Kind, cmd.Database, cmd.DatabaseUser, cmd.Prepared = c.Kind, c.Database, c.DatabaseUser, c.Prepared
			}
			out = append(out, cmd)
		}
		// those of the same moment stay in the order they came
		slices.SortStableFunc(out, func(a, b Command) int { return a.Started.Compare(b.Started) })
		return out, nil
	}
	nameRecords(out, recs)
	return out, nil
}

// nameRecords gives each of a transcript's commands the record written of it: the one that starts where
// it does, with its text or with another (records kept a command's text on one line once), and then, for
// commands without a place in the recording, the first left with its text.
func nameRecords(cs []Command, recs []store.CommandRecord) {
	at := func(c Command, r store.CommandRecord) bool { return math.Abs(c.Offset-r.Offset) < 0.002 }
	text := func(c Command, r store.CommandRecord) bool { return commandText(c.Command) == r.Command }
	used := make([]bool, len(recs))
	for _, same := range []func(Command, store.CommandRecord) bool{
		func(c Command, r store.CommandRecord) bool { return at(c, r) && text(c, r) }, at, text,
	} {
		for i := range cs {
			for j := 0; j < len(recs) && cs[i].Record == 0; j++ {
				if !used[j] && same(cs[i], recs[j]) {
					cs[i].Record, used[j] = recs[j].Seq, true
				}
			}
		}
	}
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
