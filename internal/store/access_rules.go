package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Access rules say who reaches which machines through the SSH channel, as which accounts, to do what.
// A rule names subjects (people, groups of people, everyone, agents, tokens of their own), selects
// machines (all, by name, by group, by label), the accounts on them (all, or named) and the actions
// allowed (shell, exec, upload, download, forward, copy, paste), and may be limited in time or switched
// off, and to some source addresses and times of the week (access_conditions.go).
//
// What a subject reaches is the union of the live rules it matches. An owner reaches every machine as
// every account. An agent reaches only what its own rules and its owner both allow, read afresh on every
// request; an OAuth sign-in no more than its consent named (oauth.go). A critical machine is selected
// only by name: all, groups and labels never select one.
//
// A rule with an Origin is a subject's own machine access: what `beacon agent machines`, a token's
// machines and a person's critical machines set (machine_access.go keeps their rules for giving it).
// There is one such rule per subject, and it is changed through that subject, never as a rule.

var bucketAccessRules = []byte("access_rules")

// Subject kinds.
const (
	SubjectPerson   = "person"
	SubjectGroup    = "group"
	SubjectEveryone = "everyone" // every person, never an agent or a token
	SubjectAgent    = "agent"
	SubjectToken    = "token"
)

// Actions a rule allows.
const (
	ActionShell    = "shell"    // an interactive shell (a terminal: ssh, the console's terminal, the menu)
	ActionExec     = "exec"     // a command: ssh host command, run_command, jobs, search_files
	ActionUpload   = "upload"   // writing files: sftp and scp to the machine, write_file, edit_file
	ActionDownload = "download" // reading files: sftp and scp from the machine, read_file, edit_file, search_files
	ActionForward  = "forward"  // ssh -L
	// ActionCopy and ActionPaste are copying from and pasting into the console's terminal: the browser
	// terminal enforces them; an SSH client of one's own is not Beacon's to limit.
	ActionCopy  = "copy"
	ActionPaste = "paste"
)

// Actions are every action on machines, in the order people read them.
var Actions = []string{ActionShell, ActionExec, ActionUpload, ActionDownload, ActionForward, ActionCopy, ActionPaste}

// ActionKube uses a Kubernetes cluster through Beacon's proxy (clusters.go): any request kubectl sends,
// exec, attach and port-forward included. It applies to the clusters a rule selects, never to machines.
const ActionKube = "kube"

// RuleActions are the actions a rule may allow: those on machines, then the one on clusters.
var RuleActions = append(slices.Clone(Actions), ActionKube)

var metaClipboardActions = []byte("access_rules_clipboard_v1")

// addClipboardActions gives every rule that allows a shell the copy and paste actions, once: the
// console's terminal let everyone copy and paste before the actions were there to limit it.
func (s *Store) addClipboardActions() error {
	return s.db.Update(func(tx kv.Tx) error {
		if tx.Get(bucketMeta, metaClipboardActions) != nil {
			return nil
		}
		for _, r := range accessRules(tx) {
			if !r.Allows(ActionShell) || r.Allows(ActionCopy) && r.Allows(ActionPaste) {
				continue
			}
			r.Actions = append(r.Actions, ActionCopy, ActionPaste)
			normalRule(&r)
			if err := putAccessRule(tx, r); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaClipboardActions, []byte(s.now().UTC().Format(time.RFC3339Nano)))
	})
}

// Subject is who a rule applies to: a person, a group of people, everyone, an agent or a token.
type Subject struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

// Key names the subject as principals are named (Principal.Key): user:NAME, group:NAME, everyone,
// agent:NAME, token:NAME.
func (s Subject) Key() string {
	switch s.Kind {
	case SubjectEveryone:
		return SubjectEveryone
	case SubjectPerson:
		return "user:" + s.Name
	}
	return s.Kind + ":" + s.Name
}

// SubjectOf reads a subject from its key (Subject.Key) or from kind:name.
func SubjectOf(key string) (Subject, bool) {
	if key == SubjectEveryone {
		return Subject{Kind: SubjectEveryone}, true
	}
	kind, name, ok := strings.Cut(key, ":")
	if !ok || name == "" {
		return Subject{}, false
	}
	switch kind {
	case "user", SubjectPerson:
		return Subject{Kind: SubjectPerson, Name: name}, true
	case SubjectGroup, SubjectAgent, SubjectToken:
		return Subject{Kind: kind, Name: name}, true
	}
	return Subject{}, false
}

// LabelSelector selects the machines carrying a label: Key with Value, or with any value when Value is
// empty.
type LabelSelector struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

// MachineSelector selects machines: all of them, those named, those in the groups (or under them) and
// those carrying any of the labels. Only Names selects a critical machine.
type MachineSelector struct {
	All    bool            `json:"all,omitempty"`
	Names  []string        `json:"names,omitempty"`
	Groups []string        `json:"groups,omitempty"`
	Labels []LabelSelector `json:"labels,omitempty"`
}

// Empty reports whether the selector selects nothing.
func (s MachineSelector) Empty() bool {
	return !s.All && len(s.Names) == 0 && len(s.Groups) == 0 && len(s.Labels) == 0
}

// AccessRule is one rule. Accounts empty is every account of the machines selected. MachineUntil is when
// access to a named machine ends, earlier than the rule; ValidFrom and ValidUntil bound the whole rule.
// Clusters selects Kubernetes clusters as Machines selects machines (by name, all, machine group or
// label; a critical cluster only by name), which the action ActionKube lets the subjects use.
type AccessRule struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	Subjects     []Subject            `json:"subjects"`
	Machines     MachineSelector      `json:"machines"`
	Clusters     MachineSelector      `json:"clusters,omitzero"`
	Accounts     []string             `json:"accounts,omitempty"`
	Actions      []string             `json:"actions"`
	ValidFrom    time.Time            `json:"valid_from,omitzero"`
	ValidUntil   time.Time            `json:"valid_until,omitzero"`
	Disabled     bool                 `json:"disabled,omitempty"`
	MachineUntil map[string]time.Time `json:"machine_until,omitempty"`
	// Sources, Windows and TimeZone are the rule's conditions (access_conditions.go): none, from anywhere
	// at any time.
	Sources   []string     `json:"sources,omitempty"`
	Windows   []TimeWindow `json:"windows,omitempty"`
	TimeZone  string       `json:"time_zone,omitempty"`
	Origin    string       `json:"origin,omitempty"`
	Version   int64        `json:"version"`
	Created   time.Time    `json:"created"`
	CreatedBy string       `json:"created_by,omitempty"`
	Updated   time.Time    `json:"updated,omitzero"`
	UpdatedBy string       `json:"updated_by,omitempty"`
}

// Live reports whether the rule applies at now: switched on and within its validity.
func (r AccessRule) Live(now time.Time) bool {
	return !r.Disabled && (r.ValidFrom.IsZero() || !now.Before(r.ValidFrom)) && (r.ValidUntil.IsZero() || now.Before(r.ValidUntil))
}

// end is when the rule's access to the named machine ends: the earlier of the rule's own end and the
// machine's; zero when neither ends.
func (r AccessRule) end(machine string) time.Time {
	u := r.ValidUntil
	if mu, ok := r.MachineUntil[machine]; ok && !mu.IsZero() && (u.IsZero() || mu.Before(u)) {
		u = mu
	}
	return u
}

// Matches reports whether the rule applies to subject key, a principal's own key or one of its groups.
func (r AccessRule) Matches(keys ...string) bool {
	for _, s := range r.Subjects {
		if slices.Contains(keys, s.Key()) {
			return true
		}
	}
	return false
}

// MachineFacts is what selecting a machine needs: each group with the groups under it.
type MachineFacts struct {
	Descendants map[string][]string
}

// Selects reports whether the rule selects m at now. A critical machine is selected only by name.
func (r AccessRule) Selects(m Machine, f MachineFacts, now time.Time) bool {
	if slices.Contains(r.Machines.Names, m.Name) {
		u := r.MachineUntil[m.Name]
		return u.IsZero() || now.Before(u)
	}
	if m.Critical {
		return false
	}
	if r.Machines.All {
		return true
	}
	for _, g := range r.Machines.Groups {
		for _, d := range f.Descendants[g] {
			if slices.Contains(m.Groups, d) {
				return true
			}
		}
	}
	for _, l := range r.Machines.Labels {
		if m.HasLabel(l.Key, l.Value) {
			return true
		}
	}
	return false
}

// AllowsAccount reports whether the rule lets its subjects sign in to m as account.
func (r AccessRule) AllowsAccount(m Machine, account string) bool {
	return m.HasAccount(account) && (len(r.Accounts) == 0 || slices.Contains(r.Accounts, account))
}

// Allows reports whether the rule allows action.
func (r AccessRule) Allows(action string) bool { return slices.Contains(r.Actions, action) }

// Direct reports whether the rule is a subject's own machine access.
func (r AccessRule) Direct() bool { return r.Origin != "" }

// ---- reading and writing rules

func accessRules(tx kv.Tx) []AccessRule {
	var out []AccessRule
	tx.Range(bucketAccessRules, kv.Range{}, func(_, v []byte) bool {
		var r AccessRule
		if json.Unmarshal(v, &r) == nil {
			out = append(out, r)
		}
		return true
	})
	return out
}

func putAccessRule(tx kv.Tx, r AccessRule) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.Put(bucketAccessRules, []byte(r.ID), b)
}

// AccessRules lists the rules: people's first by name, then the subjects' own.
func (s *Store) AccessRules() []AccessRule {
	var out []AccessRule
	_ = s.db.View(func(tx kv.Tx) error {
		out = accessRules(tx)
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Direct() != out[j].Direct() {
			return !out[i].Direct()
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// AccessRule returns the rule with id.
func (s *Store) AccessRule(id string) (AccessRule, bool) {
	var r AccessRule
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketAccessRules, []byte(id)); v != nil {
			ok = json.Unmarshal(v, &r) == nil
		}
		return nil
	})
	return r, ok
}

// Errors of access rules.
var (
	ErrBadRule    = errors.New("invalid rule")
	ErrDirectRule = errors.New("this rule is a subject's own machine access; change it through that subject")
)

func newRuleID(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// normalRule sorts and compacts a rule's lists.
func normalRule(r *AccessRule) {
	r.Name, r.Description = strings.TrimSpace(r.Name), strings.TrimSpace(r.Description)
	r.Machines.Names = compactNames(r.Machines.Names)
	r.Machines.Groups = compactNames(r.Machines.Groups)
	r.Clusters.Names = compactNames(r.Clusters.Names)
	r.Clusters.Groups = compactNames(r.Clusters.Groups)
	slices.SortFunc(r.Clusters.Labels, func(a, b LabelSelector) int {
		return strings.Compare(a.Key+"="+a.Value, b.Key+"="+b.Value)
	})
	r.Clusters.Labels = slices.Compact(r.Clusters.Labels)
	if len(r.Clusters.Labels) == 0 {
		r.Clusters.Labels = nil
	}
	r.Accounts = compactNames(r.Accounts)
	r.Accounts = slices.DeleteFunc(r.Accounts, func(a string) bool { return a == "*" })
	if len(r.Accounts) == 0 {
		r.Accounts = nil
	}
	var actions []string
	for _, a := range RuleActions { // in their own order
		if slices.Contains(r.Actions, a) {
			actions = append(actions, a)
		}
	}
	r.Actions = actions
	slices.SortFunc(r.Subjects, func(a, b Subject) int { return strings.Compare(a.Key(), b.Key()) })
	r.Subjects = slices.CompactFunc(r.Subjects, func(a, b Subject) bool { return a.Key() == b.Key() })
	slices.SortFunc(r.Machines.Labels, func(a, b LabelSelector) int {
		return strings.Compare(a.Key+"="+a.Value, b.Key+"="+b.Value)
	})
	r.Machines.Labels = slices.Compact(r.Machines.Labels)
	for m, u := range r.MachineUntil {
		if !slices.Contains(r.Machines.Names, m) || u.IsZero() {
			delete(r.MachineUntil, m)
		} else {
			r.MachineUntil[m] = u.UTC()
		}
	}
	if len(r.MachineUntil) == 0 {
		r.MachineUntil = nil
	}
	if !r.ValidFrom.IsZero() {
		r.ValidFrom = r.ValidFrom.UTC()
	}
	if !r.ValidUntil.IsZero() {
		r.ValidUntil = r.ValidUntil.UTC()
	}
	normalConditions(r)
}

// checkRule checks a rule against what exists in tx: its subjects, machines, groups and accounts.
func checkRule(tx kv.Tx, r AccessRule) error {
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 || strings.ContainsAny(r.Name, "\r\n") {
		return fmt.Errorf("%w: a rule's name is 1 to 100 characters on one line", ErrBadRule)
	}
	if utf8.RuneCountInString(r.Description) > 1000 {
		return fmt.Errorf("%w: a rule's description is at most 1000 characters", ErrBadRule)
	}
	if len(r.Subjects) == 0 {
		return fmt.Errorf("%w: a rule names at least one subject (a person, a group, everyone, an agent or a token)", ErrBadRule)
	}
	for _, sub := range r.Subjects {
		if err := checkSubject(tx, sub); err != nil {
			return err
		}
	}
	if r.Machines.Empty() && r.Clusters.Empty() {
		return fmt.Errorf("%w: a rule selects machines: all, by name, by group or by label", ErrBadRule)
	}
	if err := checkSelector(tx, "machine", r.Machines); err != nil {
		return err
	}
	if err := checkSelector(tx, "cluster", r.Clusters); err != nil {
		return err
	}
	for _, a := range r.Accounts {
		if !ValidMachineUser(a) {
			return fmt.Errorf("%w: %q is not an account name", ErrBadRule, a)
		}
	}
	if len(r.Actions) == 0 {
		return fmt.Errorf("%w: a rule allows at least one action: %s", ErrBadRule, strings.Join(Actions, ", "))
	}
	onMachines := slices.ContainsFunc(r.Actions, func(a string) bool { return slices.Contains(Actions, a) })
	switch {
	case !r.Machines.Empty() && !onMachines:
		return fmt.Errorf("%w: a rule that selects machines allows at least one of %s", ErrBadRule, strings.Join(Actions, ", "))
	case r.Machines.Empty() && onMachines:
		return fmt.Errorf("%w: %s are actions on machines, and the rule selects none", ErrBadRule, strings.Join(Actions, ", "))
	case !r.Clusters.Empty() && !r.Allows(ActionKube):
		return fmt.Errorf("%w: a rule that selects clusters allows the action %s", ErrBadRule, ActionKube)
	case r.Clusters.Empty() && r.Allows(ActionKube):
		return fmt.Errorf("%w: the action %s uses clusters, and the rule selects none", ErrBadRule, ActionKube)
	}
	if !r.ValidFrom.IsZero() && !r.ValidUntil.IsZero() && !r.ValidFrom.Before(r.ValidUntil) {
		return fmt.Errorf("%w: valid_from is before valid_until", ErrBadRule)
	}
	return checkConditions(r)
}

// checkSelector checks a rule's selector of machines or of clusters (what): its names, its groups (which
// must exist in tx) and its label keys.
func checkSelector(tx kv.Tx, what string, sel MachineSelector) error {
	for _, m := range sel.Names {
		if !MachineName.MatchString(m) {
			return fmt.Errorf("%w: %s %q: names are lower case letters, digits and dashes", ErrBadRule, what, m)
		}
	}
	for _, g := range sel.Groups {
		if tx.Get(bucketMachineGroups, []byte(g)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrBadRule, g)
		}
	}
	for _, l := range sel.Labels {
		if !labelKeyRe.MatchString(l.Key) {
			return fmt.Errorf("%w: label key %q: lower case letters, digits, dots, dashes, underscores and slashes", ErrBadRule, l.Key)
		}
	}
	return nil
}

// checkSubject checks that a rule's subject exists: a person, an agent, a token with people's scopes;
// a group (groupExists); or everyone.
func checkSubject(tx kv.Tx, sub Subject) error {
	switch sub.Kind {
	case SubjectEveryone:
		if sub.Name != "" {
			return fmt.Errorf("%w: everyone takes no name", ErrBadRule)
		}
		return nil
	case SubjectPerson:
		if _, ok := getAccount(tx, sub.Name); !ok {
			return fmt.Errorf("%w: no person %q", ErrBadRule, sub.Name)
		}
	case SubjectAgent:
		if tx.Get(bucketAgents, []byte(sub.Name)) == nil {
			return fmt.Errorf("%w: no agent %q", ErrBadRule, sub.Name)
		}
	case SubjectToken:
		var t Token
		if !decodeKey(tx, bucketTokens, []byte(sub.Name), &t) || t.Agent != "" ||
			!slices.ContainsFunc(t.Scopes, func(sc string) bool { return slices.Contains(PeopleScopes, sc) }) {
			return fmt.Errorf("%w: no token of its own %q with people's scopes (an agent's tokens reach what the agent does)", ErrBadRule, sub.Name)
		}
	case SubjectGroup:
		if !groupExists(tx, sub.Name) {
			return fmt.Errorf("%w: no group %q", ErrBadRule, sub.Name)
		}
	default:
		return fmt.Errorf("%w: a subject is a person, a group, everyone, an agent or a token, not %q", ErrBadRule, sub.Kind)
	}
	return nil
}

// RuleCheck decides, in the same transaction, whether a rule may change from before (nil: a new rule)
// to after (nil: removed); its error is returned and nothing is written.
type RuleCheck func(before, after *AccessRule) error

// SaveAccessRule adds a rule (no ID: one is made) or replaces one, when ifVersion is its current
// version (0 skips the check). A subject's own rule is not changed here (ErrDirectRule). The change and
// its audit entry are one write.
func (s *Store) SaveAccessRule(r AccessRule, ifVersion int64, actor, via string, check RuleCheck) (before *AccessRule, after AccessRule, err error) {
	normalRule(&r)
	if r.Origin != "" {
		return nil, AccessRule{}, ErrDirectRule
	}
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before = nil
		action := "access_rule_add"
		if r.ID == "" {
			r.ID = newRuleID("ar-")
			r.Version, r.Created, r.CreatedBy = 1, now, actor
		} else {
			var old AccessRule
			if !decodeKey(tx, bucketAccessRules, []byte(r.ID), &old) {
				return fmt.Errorf("%w: no access rule %q", ErrNotFound, r.ID)
			}
			if old.Direct() {
				return ErrDirectRule
			}
			if ifVersion != 0 && ifVersion != old.Version {
				return ErrConflict
			}
			before = &old
			action = "access_rule_update"
			r.Version, r.Created, r.CreatedBy, r.Updated, r.UpdatedBy = old.Version+1, old.Created, old.CreatedBy, now, actor
			r.MachineUntil = keepMachineUntil(r, old)
		}
		if err := checkRule(tx, r); err != nil {
			return err
		}
		if check != nil {
			if err := check(before, &r); err != nil {
				return err
			}
		}
		if err := putAccessRule(tx, r); err != nil {
			return err
		}
		after = r
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Action: action, Object: "rule:" + r.ID,
			Detail: RuleSummary(r)})
	})
	return before, after, err
}

// keepMachineUntil keeps the ends the old rule gave its named machines (a critical mark's, say), unless
// the new rule gives another.
func keepMachineUntil(r, old AccessRule) map[string]time.Time {
	out := maps.Clone(r.MachineUntil)
	for m, u := range old.MachineUntil {
		if _, given := out[m]; given || !slices.Contains(r.Machines.Names, m) {
			continue
		}
		if out == nil {
			out = map[string]time.Time{}
		}
		out[m] = u
	}
	return out
}

// DeleteAccessRule removes a rule. Taking access away is recorded, and goes ahead whatever the audit
// log says.
func (s *Store) DeleteAccessRule(id, actor, via string, check RuleCheck) (AccessRule, error) {
	var old AccessRule
	err := s.db.Update(func(tx kv.Tx) error {
		if !decodeKey(tx, bucketAccessRules, []byte(id), &old) {
			return fmt.Errorf("%w: no access rule %q", ErrNotFound, id)
		}
		if old.Direct() {
			return ErrDirectRule
		}
		if check != nil {
			if err := check(&old, nil); err != nil {
				return err
			}
		}
		return tx.Delete(bucketAccessRules, []byte(id))
	})
	if err != nil {
		return AccessRule{}, err
	}
	_ = s.Audit(AuditEntry{Actor: actor, Via: via, Action: "access_rule_remove", Target: "rule:" + id, Detail: RuleSummary(old)})
	return old, nil
}

// RuleSummary says a rule in a line, for the audit log.
func RuleSummary(r AccessRule) string {
	var subs []string
	for _, s := range r.Subjects {
		subs = append(subs, s.Key())
	}
	var sel []string
	if r.Machines.All {
		sel = append(sel, "all")
	}
	sel = append(sel, r.Machines.Names...)
	for _, g := range r.Machines.Groups {
		sel = append(sel, "group:"+g)
	}
	for _, l := range r.Machines.Labels {
		sel = append(sel, "label:"+l.Key+"="+l.Value)
	}
	accounts := "every account"
	if len(r.Accounts) > 0 {
		accounts = strings.Join(r.Accounts, ",")
	}
	var out string
	if r.Machines.Empty() {
		out = fmt.Sprintf("%q: %s", r.Name, strings.Join(subs, ","))
	} else {
		actions := slices.DeleteFunc(slices.Clone(r.Actions), func(a string) bool { return a == ActionKube })
		out = fmt.Sprintf("%q: %s -> %s as %s: %s", r.Name, strings.Join(subs, ","), strings.Join(sel, ","), accounts, strings.Join(actions, ","))
	}
	if !r.Clusters.Empty() {
		out += " -> clusters " + selectorWords(r.Clusters) + ": " + ActionKube
	}
	if !r.ValidFrom.IsZero() {
		out += "; from " + r.ValidFrom.Format(time.RFC3339)
	}
	if !r.ValidUntil.IsZero() {
		out += "; until " + r.ValidUntil.Format(time.RFC3339)
	}
	out += conditionSummary(r)
	if r.Disabled {
		out += "; disabled"
	}
	return out
}

// selectorWords says a selector in the audit log's words: all, names, group:ID, label:K=V.
func selectorWords(s MachineSelector) string {
	var sel []string
	if s.All {
		sel = append(sel, "all")
	}
	sel = append(sel, s.Names...)
	for _, g := range s.Groups {
		sel = append(sel, "group:"+g)
	}
	for _, l := range s.Labels {
		sel = append(sel, "label:"+l.Key+"="+l.Value)
	}
	return strings.Join(sel, ",")
}

// dropGroupFromRules stops the rules that select a machine group from selecting it, machines and
// clusters alike (the group goes), and takes it from the clusters in it.
func dropGroupFromRules(tx kv.Tx, id string) error {
	for _, r := range accessRules(tx) {
		if !slices.Contains(r.Machines.Groups, id) && !slices.Contains(r.Clusters.Groups, id) {
			continue
		}
		r.Machines.Groups = slices.DeleteFunc(r.Machines.Groups, func(g string) bool { return g == id })
		r.Clusters.Groups = slices.DeleteFunc(r.Clusters.Groups, func(g string) bool { return g == id })
		if err := putAccessRule(tx, r); err != nil {
			return err
		}
	}
	if err := dropGroupFromClusters(tx, id); err != nil {
		return err
	}
	return dropGroupFromCommandRules(tx, id)
}

// dropSubject takes a subject that is gone (an agent, a token, a person) out of every rule, and removes
// its own rule.
func dropSubject(tx kv.Tx, key string) error {
	if err := tx.Delete(bucketAccessRules, []byte(directRuleID(key))); err != nil {
		return err
	}
	for _, r := range accessRules(tx) {
		n := len(r.Subjects)
		r.Subjects = slices.DeleteFunc(r.Subjects, func(s Subject) bool { return s.Key() == key })
		if len(r.Subjects) == n {
			continue
		}
		if err := putAccessRule(tx, r); err != nil {
			return err
		}
	}
	return dropSubjectFromCommandRules(tx, key)
}

// ---- a subject's own machine access, as one rule

// directRuleID is the ID of the rule holding the machine access of the subject key (user:NAME,
// agent:NAME, token:NAME).
func directRuleID(key string) string { return "direct:" + key }

// directAccess is the subject's own machine access, from its rule: none without one.
func directAccess(tx kv.Tx, key string) MachineAccess {
	var r AccessRule
	if !decodeKey(tx, bucketAccessRules, []byte(directRuleID(key)), &r) {
		return NamedAccess()
	}
	return ruleAccess(r)
}

// ruleAccess is a subject's own rule as a machine access.
func ruleAccess(r AccessRule) MachineAccess {
	a := MachineAccess{Access: AccessNamed, Machines: slices.Clone(r.Machines.Names), MachineUntil: maps.Clone(r.MachineUntil)}
	if r.Machines.All {
		a.Access = AccessAll
	}
	return a.normal()
}

// putDirectAccess makes access the subject's own machine access: its rule allows every account and every
// action on the machines it covers; none removes the rule.
func putDirectAccess(tx kv.Tx, key string, access MachineAccess, now time.Time) error {
	access = access.normal()
	id := directRuleID(key)
	if access.None() {
		return tx.Delete(bucketAccessRules, []byte(id))
	}
	sub, ok := SubjectOf(key)
	if !ok {
		return fmt.Errorf("%w: subject %q", ErrBadRule, key)
	}
	var r AccessRule
	if decodeKey(tx, bucketAccessRules, []byte(id), &r) {
		r.Version++
		r.Updated = now
	} else {
		r = AccessRule{ID: id, Version: 1, Created: now}
	}
	r.Name = sub.Kind + " " + sub.Name + ": own machine access"
	r.Origin, r.Subjects = key, []Subject{sub}
	r.Machines = MachineSelector{All: access.IsAll(), Names: slices.Clone(access.Machines)}
	r.MachineUntil = maps.Clone(access.MachineUntil)
	r.Accounts, r.Actions = nil, slices.Clone(Actions)
	normalRule(&r)
	return putAccessRule(tx, r)
}

func sameAccess(a, b MachineAccess) bool {
	a, b = a.normal(), b.normal()
	return a.Access == b.Access && slices.Equal(a.Machines, b.Machines) && maps.EqualFunc(a.MachineUntil, b.MachineUntil, time.Time.Equal)
}

// ---- who reaches what

// subjectKeys are the subject keys a principal matches: a person's own, their groups' and everyone; an
// agent's or a token's own.
func subjectKeys(tx kv.Tx, key string) []string {
	if user, ok := strings.CutPrefix(key, "user:"); ok {
		keys := []string{key, SubjectEveryone}
		for _, g := range memberGroups(tx, user) {
			keys = append(keys, "group:"+g)
		}
		return keys
	}
	return []string{key}
}

// accessLayer is what one layer of a principal allows: every machine as every account (an owner), or
// what its live rules allow.
type accessLayer struct {
	every bool
	rules []AccessRule
}

// layerFor is the layer of the subject key at now: its live rules, within their time windows.
func layerFor(tx kv.Tx, key string, now time.Time) accessLayer {
	keys := subjectKeys(tx, key)
	var l accessLayer
	for _, r := range accessRules(tx) {
		if r.Live(now) && r.InWindow(now) && r.Matches(keys...) {
			l.rules = append(l.rules, r)
		}
	}
	return l
}

// coarse is the layer as a machine access over the machines there are: all when a rule selects all,
// and the machines its rules select otherwise, each until the latest end a rule gives it. A rule limited
// to source addresses counts from o's address, and from anywhere when o has none (the address is not
// known yet: Principal.From narrows it once it is).
func (l accessLayer) coarse(machines []Machine, f MachineFacts, now time.Time, o origin) MachineAccess {
	if l.every {
		return MachineAccess{Access: AccessEvery}
	}
	if !o.addr.IsValid() {
		o.any = true
	}
	l.rules = slices.DeleteFunc(slices.Clone(l.rules), func(r AccessRule) bool { return !r.admits(o) })
	out := MachineAccess{Access: AccessNamed}
	for _, r := range l.rules {
		if r.Machines.All {
			out.Access = AccessAll
		}
	}
	type reach struct {
		forever bool
		until   time.Time
	}
	named := map[string]*reach{}
	add := func(name string, u time.Time) {
		x := named[name]
		if x == nil {
			x = &reach{}
			named[name] = x
		}
		switch {
		case u.IsZero():
			x.forever = true
		case u.After(x.until):
			x.until = u
		}
	}
	critical := map[string]bool{}
	for _, m := range machines {
		critical[m.Name] = m.Critical
	}
	// Named machines are reached whether enrolled yet or not; the others only as selected now.
	for _, r := range l.rules {
		for _, name := range r.Machines.Names {
			if u := r.MachineUntil[name]; !u.IsZero() && !now.Before(u) {
				continue
			}
			if out.Access == AccessAll && !critical[name] {
				continue
			}
			add(name, r.end(name))
		}
	}
	if out.Access != AccessAll {
		for _, m := range machines {
			if m.Critical {
				continue
			}
			for _, r := range l.rules {
				if len(r.Machines.Groups)+len(r.Machines.Labels) > 0 && r.Selects(m, f, now) {
					add(m.Name, r.end(m.Name))
				}
			}
		}
	}
	for name, x := range named {
		out.Machines = append(out.Machines, name)
		if !x.forever {
			if out.MachineUntil == nil {
				out.MachineUntil = map[string]time.Time{}
			}
			out.MachineUntil[name] = x.until
		}
	}
	return out.normal()
}

// allows reports whether the layer lets its principal act on m as account, from o.
func (l accessLayer) allows(m Machine, account, action string, f MachineFacts, now time.Time, o origin) bool {
	if l.every {
		return m.HasAccount(account)
	}
	for _, r := range l.rules {
		if r.Live(now) && r.InWindow(now) && r.admits(o) && r.Selects(m, f, now) && r.AllowsAccount(m, account) && r.Allows(action) {
			return true
		}
	}
	return false
}

// machineFacts reads the machines and the facts selecting them needs.
func machineFacts(tx kv.Tx) ([]Machine, MachineFacts) {
	var ms []Machine
	tx.Range(bucketMachines, kv.Range{}, func(_, v []byte) bool {
		var m Machine
		if json.Unmarshal(v, &m) == nil {
			ms = append(ms, m)
		}
		return true
	})
	return ms, MachineFacts{Descendants: GroupDescendants(machineGroups(tx))}
}

// Allows reports whether the principal may act on machine m as account: it holds machines:ssh, its
// machine access covers m (every layer, the OAuth consent's too), and every layer has a live rule that
// selects m, the account and the action, within the rule's time windows and from one of its source
// addresses (Principal.From; a principal without an address gets nothing from a rule limited to
// addresses). The machine is as the caller read it, now.
func (p Principal) Allows(m Machine, account, action string) bool {
	if !p.Has("machines:ssh") || !p.MachineAccess.Covers(m.Name, m.Critical) || !m.HasAccount(account) {
		return false
	}
	if len(p.layers) == 0 {
		return false
	}
	for _, l := range p.layers {
		if !l.allows(m, account, action, p.facts, p.at, p.from) {
			return false
		}
	}
	return true
}

// AllowsAny reports whether the principal may act on m as account in any of actions.
func (p Principal) AllowsAny(m Machine, account string, actions ...string) bool {
	return slices.ContainsFunc(actions, func(a string) bool { return p.Allows(m, account, a) })
}

// Grants is what the principal may do on m: for each account it may sign in as, the actions allowed, in
// the machine's order of accounts.
func (p Principal) Grants(m Machine) []AccountGrant {
	var out []AccountGrant
	for _, account := range m.AccountNames() {
		var actions []string
		for _, a := range Actions {
			if p.Allows(m, account, a) {
				actions = append(actions, a)
			}
		}
		if len(actions) > 0 {
			out = append(out, AccountGrant{Account: account, Actions: actions})
		}
	}
	return out
}

// AccountGrant is an account on a machine and the actions allowed as it.
type AccountGrant struct {
	Account string   `json:"account"`
	Actions []string `json:"actions"`
}

// RulesFor lists the live rules that give the principal's own layer access to m (an owner's: none).
func (p Principal) RulesFor(m Machine) []AccessRule {
	if len(p.layers) == 0 {
		return nil
	}
	var out []AccessRule
	for _, r := range p.layers[0].rules {
		if r.Selects(m, p.facts, p.at) {
			out = append(out, r)
		}
	}
	return out
}

// ---- the move from credentials' machine lists to rules

var metaAccessRules = []byte("access_rules_v1")

// EveryoneRuleID is the rule the move to access rules gives every person: every machine that is not
// critical, as every account, for every action, as people reached them before rules.
const EveryoneRuleID = "everyone-machines"

// MigrateAccessRules moves machine access onto rules, once, so that nobody reaches more or less than
// before: each token of its own, agent and person (the critical machines named on their account) gets
// its own rule holding the machine access it had, with the same ends; and a rule gives every person
// every machine that is not critical, which their role gave them before. OAuth sign-ins keep their
// consent, which bounds their agent as before. Each rule is in the audit log, in the same transaction. A
// database moved already is left alone.
func (s *Store) MigrateAccessRules() ([]AccessRule, error) {
	var out []AccessRule
	now := s.now().UTC()
	s.tokenMu.Lock()
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		out = nil
		if tx.Get(bucketMeta, metaAccessRules) != nil {
			return nil
		}
		type move struct {
			key    string
			access MachineAccess
			bucket []byte
			record []byte
			v      any
		}
		var moves []move
		var fail error
		tx.Range(bucketTokens, kv.Range{}, func(k, v []byte) bool {
			var t Token
			if fail = json.Unmarshal(v, &t); fail != nil {
				return false
			}
			if t.Agent != "" {
				return true
			}
			access := t.MachineAccess
			t.MachineAccess = MachineAccess{}
			moves = append(moves, move{"token:" + t.Name, access, bucketTokens, bytesClone(k), t})
			return true
		})
		if fail != nil {
			return fail
		}
		tx.Range(bucketAgents, kv.Range{}, func(k, v []byte) bool {
			var a Agent
			if fail = json.Unmarshal(v, &a); fail != nil {
				return false
			}
			access := a.MachineAccess
			a.MachineAccess = MachineAccess{}
			moves = append(moves, move{"agent:" + a.Name, access, bucketAgents, bytesClone(k), a})
			return true
		})
		if fail != nil {
			return fail
		}
		tx.Range(bucketAccounts, kv.Range{}, func(k, v []byte) bool {
			var a Account
			if fail = json.Unmarshal(v, &a); fail != nil {
				return false
			}
			if len(a.CriticalMachines) == 0 {
				return true
			}
			access := a.CriticalAccess()
			a.CriticalMachines, a.CriticalUntil = nil, nil
			moves = append(moves, move{"user:" + a.Username, access, bucketAccounts, bytesClone(k), a})
			return true
		})
		if fail != nil {
			return fail
		}
		var entries []*events.Event
		for _, m := range moves {
			b, err := json.Marshal(m.v)
			if err != nil {
				return err
			}
			if err := tx.Put(m.bucket, m.record, b); err != nil {
				return err
			}
			if m.access.None() { // stored without its access: it reaches nothing, as before
				continue
			}
			if err := putDirectAccess(tx, m.key, m.access, now); err != nil {
				return err
			}
			var r AccessRule
			decodeKey(tx, bucketAccessRules, []byte(directRuleID(m.key)), &r)
			out = append(out, r)
			entries = append(entries, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "access_rule_migrate",
				Object: m.key, Detail: "machine access moved to rule " + r.ID + ": " + m.access.String()})
		}
		everyone := everyoneRule(now)
		if err := putAccessRule(tx, everyone); err != nil {
			return err
		}
		out = append(out, everyone)
		entries = append(entries, &events.Event{Time: now, Actor: "beacon", Via: "migration", Action: "access_rule_migrate",
			Object: "rule:" + everyone.ID, Detail: RuleSummary(everyone)})
		for _, e := range entries {
			if err := s.audit.AppendTx(raw, e); err != nil {
				return err
			}
		}
		return tx.Put(bucketMeta, metaAccessRules, []byte(now.Format(time.RFC3339Nano)))
	})
	s.tokenMu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		if err := s.RefreshTokens(); err != nil {
			return out, err
		}
	}
	return out, nil
}

// seedAccessRules moves a database to access rules at once when it has no credential that might still
// need machine access made explicit first (MigrateMachineAccess): a new database, or one whose access is
// explicit already. Any other is moved when the service starts, after that.
func (s *Store) seedAccessRules() error {
	done, explicit, empty := false, false, false
	_ = s.db.View(func(tx kv.Tx) error {
		done = tx.Get(bucketMeta, metaAccessRules) != nil
		explicit = tx.Get(bucketMeta, metaMachineAccess) != nil
		empty = tx.Count(bucketTokens) == 0 && tx.Count(bucketAgents) == 0 && tx.Count(bucketAccounts) == 0 && tx.Count(bucketGrants) == 0
		return nil
	})
	switch {
	case done:
		return nil
	case empty: // nobody to move: the rule every person starts with, as a setting's default, unrecorded
		now := s.now().UTC()
		return s.db.Update(func(tx kv.Tx) error {
			if err := putAccessRule(tx, everyoneRule(now)); err != nil {
				return err
			}
			return tx.Put(bucketMeta, metaAccessRules, []byte(now.Format(time.RFC3339Nano)))
		})
	case explicit:
		_, err := s.MigrateAccessRules()
		return err
	}
	return nil
}

// everyoneRule gives every person every machine that is not critical, as every account, for every
// action: what their role gave them before access rules.
func everyoneRule(now time.Time) AccessRule {
	return AccessRule{ID: EveryoneRuleID, Name: "Everyone: machines that are not critical",
		Description: "Every person reaches every machine that is not critical, as far as their role allows. Narrow or remove it to give people only the machines their rules name.",
		Subjects:    []Subject{{Kind: SubjectEveryone}}, Machines: MachineSelector{All: true}, Actions: slices.Clone(Actions),
		Version: 1, Created: now, CreatedBy: "beacon"}
}

// ---- groups of people

// memberGroups lists the groups of people (user_groups.go) username belongs to.
func memberGroups(tx kv.Tx, username string) []string {
	// Collect the names first: PostgreSQL cannot read inside a range it is still walking.
	var names, out []string
	tx.Range(bucketUserGroups, kv.Range{}, func(k, _ []byte) bool {
		names = append(names, string(k))
		return true
	})
	for _, name := range names {
		if g, ok := getUserGroup(tx, name); ok && slices.Contains(g.Members, username) {
			out = append(out, g.Name)
		}
	}
	return out
}

// groupExists reports whether a group of people called name exists.
func groupExists(tx kv.Tx, name string) bool { return tx.Get(bucketUserGroups, []byte(name)) != nil }
