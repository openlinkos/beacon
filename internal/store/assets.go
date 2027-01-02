package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Assets: what a machine is besides where it is. A machine has accounts, the login names it accepts
// Beacon's certificates for, each with a note on what it may do there (the first is the default,
// Machine.User); a platform; labels (key: value); and the machine groups it sits in. Groups form a tree,
// and a machine may sit in several. Access rules select machines by name, by group (a group and every
// group under it) and by label (access_rules.go).

// MachineAccount is a login name a machine accepts Beacon's certificates for. Note says what it may do
// there: its privileges, sudo rules, what it is for.
type MachineAccount struct {
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
}

// MachineDatabase is a port behind a machine that speaks a database's protocol: a forward through the
// machine to that port, on any host, is read as Kind (postgres or mysql), and the statements sent through
// it are recorded as far as can be told (sshgate's dbinspect.go).
type MachineDatabase struct {
	Port int    `json:"port"`
	Kind string `json:"kind"`
}

// Database engines: the kinds a machine's port can be (PostgreSQL and MySQL), and the engines of a
// database Beacon keeps the logins of (all of them).
const (
	DatabasePostgres  = "postgres"
	DatabaseMySQL     = "mysql"
	DatabaseSQLServer = "sqlserver"
	DatabaseMongoDB   = "mongodb"
	DatabaseRedis     = "redis"
)

// MaxMachineDatabases is how many database ports a machine declares at most.
const MaxMachineDatabases = 16

// wellKnownDatabases are the ports read as databases on a machine that declares none.
var wellKnownDatabases = []MachineDatabase{{Port: 3306, Kind: DatabaseMySQL}, {Port: 5432, Kind: DatabasePostgres}}

// DatabaseOn is the database protocol a forward through the machine to port is read as: the kind the
// machine declares for it, or, when it declares none at all, PostgreSQL on 5432 and MySQL on 3306; ""
// for a port that is not a database's.
func (m Machine) DatabaseOn(port int) string {
	list := m.Databases
	if len(list) == 0 {
		list = wellKnownDatabases
	}
	for _, d := range list {
		if d.Port == port {
			return d.Kind
		}
	}
	return ""
}

// CheckDatabases checks a machine's database ports: each a port from 1 to 65535 of kind postgres or
// mysql, none twice, at most MaxMachineDatabases.
func CheckDatabases(list []MachineDatabase) error {
	if len(list) > MaxMachineDatabases {
		return fmt.Errorf("%w: a machine declares at most %d database ports", ErrMachineDatabases, MaxMachineDatabases)
	}
	seen := map[int]bool{}
	for _, d := range list {
		switch {
		case d.Port < 1 || d.Port > 65535:
			return fmt.Errorf("%w: %d is not a port", ErrMachineDatabases, d.Port)
		case d.Kind != DatabasePostgres && d.Kind != DatabaseMySQL:
			return fmt.Errorf("%w: port %d: the kind is postgres or mysql", ErrMachineDatabases, d.Port)
		case seen[d.Port]:
			return fmt.Errorf("%w: port %d is listed twice", ErrMachineDatabases, d.Port)
		}
		seen[d.Port] = true
	}
	return nil
}

// DatabasesText writes database ports as port=kind, as the history and the command line show them.
func DatabasesText(list []MachineDatabase) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		parts = append(parts, fmt.Sprintf("%d=%s", d.Port, d.Kind))
	}
	return strings.Join(parts, ",")
}

// Platforms a machine can be.
const (
	PlatformLinux = "linux"
	PlatformOther = "other"
)

// MaxMachineAccounts is how many accounts a machine lists at most.
const MaxMachineAccounts = 16

var (
	labelKeyRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,62}$`)
	machineGroupRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

	ErrMachineAccounts  = errors.New("invalid machine accounts")
	ErrMachineLabels    = errors.New("invalid machine labels")
	ErrMachineGroups    = errors.New("invalid machine groups")
	ErrMachinePlatform  = errors.New("platform is linux or other")
	ErrMachineDatabases = errors.New("invalid database ports")
	ErrBadGroup         = errors.New("invalid machine group")
	ErrGroupNotEmpty    = errors.New("the machine group has groups under it; move or remove them first")
	ErrGroupCycle       = errors.New("a machine group cannot sit under itself or a group under it")
)

// AccountList is the machine's accounts, the default (User) first. A machine stored before accounts were
// listed has its one account, User.
func (m Machine) AccountList() []MachineAccount {
	out := []MachineAccount{{Name: m.User}}
	for _, a := range m.Accounts {
		if a.Name == m.User {
			out[0].Note = a.Note
			continue
		}
		out = append(out, a)
	}
	if m.User == "" {
		out = out[1:]
	}
	return out
}

// AccountNames lists the machine's account names, the default first.
func (m Machine) AccountNames() []string {
	var out []string
	for _, a := range m.AccountList() {
		out = append(out, a.Name)
	}
	return out
}

// HasAccount reports whether the machine accepts Beacon's certificates for account.
func (m Machine) HasAccount(account string) bool { return slices.Contains(m.AccountNames(), account) }

// PlatformName is the machine's platform, linux unless it says otherwise.
func (m Machine) PlatformName() string {
	if m.Platform == "" {
		return PlatformLinux
	}
	return m.Platform
}

// HasLabel reports whether the machine carries the label key with value ("" for any value).
func (m Machine) HasLabel(key, value string) bool {
	v, ok := m.Labels[key]
	return ok && (value == "" || v == value)
}

// normalAssets puts the accounts in their order (the default first, as User says), and drops empty
// labels and repeated groups.
func normalAssets(m *Machine) {
	if len(m.Accounts) > 0 && m.User == "" {
		m.User = m.Accounts[0].Name
	}
	if m.User != "" {
		m.Accounts = m.AccountList()
	}
	if len(m.Accounts) == 1 && m.Accounts[0].Note == "" {
		m.Accounts = nil // one account without a note is User alone, as stored before accounts were listed
	}
	m.Groups = compactNames(m.Groups)
	if len(m.Labels) == 0 {
		m.Labels = nil
	}
	if m.Platform == PlatformLinux {
		m.Platform = ""
	}
	if len(m.Databases) == 0 {
		m.Databases = nil
	} else {
		m.Databases = slices.Clone(m.Databases)
		slices.SortStableFunc(m.Databases, func(a, b MachineDatabase) int { return a.Port - b.Port })
	}
}

// checkAssets checks a machine's accounts, labels, platform and groups (which must exist in tx).
func checkAssets(tx kv.Tx, m Machine) error {
	if m.User != "" && !ValidMachineUser(m.User) { // a fixture's machine may have none
		return fmt.Errorf("%w: %q is not an account name", ErrMachineUser, m.User)
	}
	list := m.AccountList()
	if len(list) > MaxMachineAccounts {
		return fmt.Errorf("%w: a machine lists at most %d accounts", ErrMachineAccounts, MaxMachineAccounts)
	}
	seen := map[string]bool{}
	for _, a := range list {
		switch {
		case !ValidMachineUser(a.Name):
			return fmt.Errorf("%w: %q is not an account name", ErrMachineAccounts, a.Name)
		case seen[a.Name]:
			return fmt.Errorf("%w: %s is listed twice", ErrMachineAccounts, a.Name)
		case utf8.RuneCountInString(a.Note) > 200 || strings.ContainsAny(a.Note, "\r\n"):
			return fmt.Errorf("%w: the note on %s is one line of at most 200 characters", ErrMachineAccounts, a.Name)
		}
		seen[a.Name] = true
	}
	if len(m.Labels) > 32 {
		return fmt.Errorf("%w: a machine carries at most 32 labels", ErrMachineLabels)
	}
	for k, v := range m.Labels {
		if err := CheckLabel(k, v); err != nil {
			return err
		}
	}
	switch m.Platform {
	case "", PlatformLinux, PlatformOther:
	default:
		return ErrMachinePlatform
	}
	for _, id := range m.Groups {
		if tx.Get(bucketMachineGroups, []byte(id)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrMachineGroups, id)
		}
	}
	return CheckDatabases(m.Databases)
}

// CheckMachineAssets checks a machine's accounts, labels, platform and groups as adding it would.
func (s *Store) CheckMachineAssets(m Machine) error {
	normalAssets(&m)
	return s.db.View(func(tx kv.Tx) error { return checkAssets(tx, m) })
}

// CheckLabel checks a label: its key lower case letters, digits, dots, dashes, underscores and slashes;
// its value 1 to 128 characters without control characters.
func CheckLabel(k, v string) error {
	if !labelKeyRe.MatchString(k) {
		return fmt.Errorf("%w: label key %q: lower case letters, digits, dots, dashes, underscores and slashes", ErrMachineLabels, k)
	}
	if v == "" || utf8.RuneCountInString(v) > 128 || strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fmt.Errorf("%w: the value of label %s is 1 to 128 characters without control characters", ErrMachineLabels, k)
	}
	return nil
}

// ---- machine groups

var bucketMachineGroups = []byte("machine_groups")

// MachineGroup is a node of the machine tree. Parent is the group it sits under ("" at the top). ID is
// what rules and machines name it by; Name is what people read, unique among its siblings.
type MachineGroup struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Parent    string    `json:"parent,omitempty"`
	Note      string    `json:"note,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	Version   int64     `json:"version"` // moves with the name, the parent and the note (versions.go)
}

// MachineGroups lists the machine groups, by path.
func (s *Store) MachineGroups() []MachineGroup {
	var out []MachineGroup
	_ = s.db.View(func(tx kv.Tx) error {
		out = machineGroups(tx)
		return nil
	})
	paths := GroupPaths(out)
	sort.Slice(out, func(i, j int) bool { return paths[out[i].ID] < paths[out[j].ID] })
	return out
}

func machineGroups(tx kv.Tx) []MachineGroup {
	var out []MachineGroup
	tx.Range(bucketMachineGroups, kv.Range{}, func(_, v []byte) bool {
		var g MachineGroup
		if json.Unmarshal(v, &g) == nil {
			out = append(out, g)
		}
		return true
	})
	return out
}

// MachineGroup returns the group with id.
func (s *Store) MachineGroup(id string) (MachineGroup, bool) {
	var g MachineGroup
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketMachineGroups, []byte(id)); v != nil {
			ok = json.Unmarshal(v, &g) == nil
		}
		return nil
	})
	return g, ok
}

// GroupPaths names each group by its path from the top: "Production / Databases".
func GroupPaths(groups []MachineGroup) map[string]string {
	byID := map[string]MachineGroup{}
	for _, g := range groups {
		byID[g.ID] = g
	}
	out := map[string]string{}
	for _, g := range groups {
		parts := []string{g.Name}
		seen := map[string]bool{g.ID: true}
		for p := g.Parent; p != "" && !seen[p]; p = byID[p].Parent {
			seen[p] = true
			parts = append([]string{byID[p].Name}, parts...)
		}
		out[g.ID] = strings.Join(parts, " / ")
	}
	return out
}

// GroupDescendants maps each group to itself and every group under it.
func GroupDescendants(groups []MachineGroup) map[string][]string {
	children := map[string][]string{}
	for _, g := range groups {
		children[g.Parent] = append(children[g.Parent], g.ID)
	}
	out := map[string][]string{}
	var walk func(id string, seen map[string]bool) []string
	walk = func(id string, seen map[string]bool) []string {
		if seen[id] {
			return nil
		}
		seen[id] = true
		ids := []string{id}
		for _, c := range children[id] {
			ids = append(ids, walk(c, seen)...)
		}
		return ids
	}
	for _, g := range groups {
		out[g.ID] = walk(g.ID, map[string]bool{})
	}
	return out
}

// MachineGroupID makes a group's ID from its name: lower case letters, digits and dashes.
func MachineGroupID(name string) string {
	id := strings.ReplaceAll(AgentName(name), ".", "-")
	if !machineGroupRe.MatchString(id) {
		return "group"
	}
	return id
}

// SaveMachineGroup adds a group (no ID yet: one is made from its name) or changes one: its name, note and
// parent. The change and its audit entry are one write.
func (s *Store) SaveMachineGroup(g MachineGroup, actor, via string) (MachineGroup, error) {
	return s.SaveMachineGroupAtVersion(g, nil, actor, via, nil)
}

// SaveMachineGroupAtVersion is SaveMachineGroup for whoever read the group at ifVersion (CheckVersion). check,
// when not nil, decides in the same transaction whether the group may be saved as it is given; its error is
// returned and nothing is written.
func (s *Store) SaveMachineGroupAtVersion(g MachineGroup, ifVersion *int64, actor, via string, check func(MachineGroup) error, why ...Cause) (MachineGroup, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.Note = strings.TrimSpace(g.Note)
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 64 || strings.ContainsAny(g.Name, "/\r\n") {
		return MachineGroup{}, fmt.Errorf("%w: a group's name is 1 to 64 characters, without slashes", ErrBadGroup)
	}
	if utf8.RuneCountInString(g.Note) > 500 {
		return MachineGroup{}, fmt.Errorf("%w: a group's note is at most 500 characters", ErrBadGroup)
	}
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		groups := machineGroups(tx)
		action := "machine_group_update"
		if g.ID == "" {
			action = "machine_group_add"
			base := MachineGroupID(g.Name)
			g.ID = base
			for i := 2; tx.Get(bucketMachineGroups, []byte(g.ID)) != nil; i++ {
				g.ID = fmt.Sprintf("%s-%d", base, i)
			}
			g.Created, g.CreatedBy, g.Version = s.now().UTC(), actor, 1
		} else {
			v := tx.Get(bucketMachineGroups, []byte(g.ID))
			if v == nil {
				return fmt.Errorf("%w: no machine group %q", ErrNotFound, g.ID)
			}
			var old MachineGroup
			if err := json.Unmarshal(v, &old); err != nil {
				return err
			}
			if err := CheckVersion(ifVersion, old.Version); err != nil {
				return err
			}
			g.Created, g.CreatedBy, g.Version = old.Created, old.CreatedBy, old.Version
			if g != old {
				g.Version++
			}
		}
		others := slices.DeleteFunc(slices.Clone(groups), func(o MachineGroup) bool { return o.ID == g.ID })
		if g.Parent != "" {
			if tx.Get(bucketMachineGroups, []byte(g.Parent)) == nil {
				return fmt.Errorf("%w: no machine group %q", ErrBadGroup, g.Parent)
			}
			if slices.Contains(GroupDescendants(append(others, g))[g.ID], g.Parent) {
				return ErrGroupCycle
			}
		}
		for _, o := range others {
			if o.Parent == g.Parent && strings.EqualFold(o.Name, g.Name) {
				return fmt.Errorf("%w: a group called %s is there already", ErrExists, o.Name)
			}
		}
		if check != nil {
			if err := check(g); err != nil {
				return err
			}
		}
		b, err := json.Marshal(g)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketMachineGroups, []byte(g.ID), b); err != nil {
			return err
		}
		paths := GroupPaths(append(others, g))
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Context: causeContext(why), Action: action,
			Object: "group:" + g.ID, Detail: paths[g.ID]})
	})
	return g, err
}

// DeleteMachineGroup removes a group with no groups under it: the machines in it leave it, and the access
// and command rules that select it stop doing so. It reports how many machines left it.
func (s *Store) DeleteMachineGroup(id, actor, via string, why ...Cause) (int, error) {
	n := 0
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		n = 0
		if tx.Get(bucketMachineGroups, []byte(id)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrNotFound, id)
		}
		for _, g := range machineGroups(tx) {
			if g.Parent == id {
				return ErrGroupNotEmpty
			}
		}
		var puts []Machine
		tx.Range(bucketMachines, kv.Range{}, func(_, v []byte) bool {
			var m Machine
			if json.Unmarshal(v, &m) == nil && slices.Contains(m.Groups, id) {
				m.Groups = slices.DeleteFunc(m.Groups, func(g string) bool { return g == id })
				puts = append(puts, m)
			}
			return true
		})
		for _, m := range puts {
			if err := writeMachine(tx, m); err != nil {
				return err
			}
		}
		n = len(puts)
		if err := dropGroupFromRules(tx, id); err != nil {
			return err
		}
		if err := tx.Delete(bucketMachineGroups, []byte(id)); err != nil {
			return err
		}
		if err := tx.Delete(bucketCollection, collectionKey(CollectionGroup, id)); err != nil { // its collection configuration
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Context: causeContext(why), Action: "machine_group_remove",
			Object: "group:" + id, Detail: fmt.Sprintf("%d machines left it", len(puts))})
	})
	return n, err
}

// machineMetadataEqual reports whether two machines' restorable settings are the same.
func machineMetadataEqual(a, b MachineMetadata) bool {
	return a.User == b.User && a.Critical == b.Critical && a.Note == b.Note && a.Platform == b.Platform &&
		slices.Equal(a.Accounts, b.Accounts) && slices.Equal(a.Groups, b.Groups) && maps.Equal(a.Labels, b.Labels) &&
		slices.Equal(a.Databases, b.Databases) && a.Gateway == b.Gateway
}

// MachineEqual reports whether two records of a machine are the same.
func MachineEqual(a, b Machine) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

// labelText writes labels as key=value, by key.
func labelText(labels map[string]string) string {
	keys := slices.Sorted(maps.Keys(labels))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+labels[k])
	}
	return strings.Join(parts, ",")
}
