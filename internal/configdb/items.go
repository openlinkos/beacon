package configdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The store holds one entry per item, under kind/key, as JSON in the shape of its file. Before
// monitors it also held heartbeats, target sets and the module file (under modulesKey); such entries
// are read as monitors (monitor.FromLegacy) until Migrate replaces them.
const modulesKey = "modules"

func entryKey(kind, key string) string { return kind + "/" + key }

// build makes the state from entries. It is always usable; problem says why it does not pass the
// checks, if it does not.
func build(entries map[string][]byte, builtin *catalog.Location) *State {
	st := &State{entries: entries, Catalog: &catalog.Catalog{}, monitorIdx: map[string]int{}, moduleProtocol: map[string]int{}}
	var errs []error
	legacy := monitor.Legacy{Sets: map[string][]targets.Group{}}
	for _, k := range sortedKeys(entries) {
		v := entries[k]
		if k == modulesKey {
			var text string
			if err := json.Unmarshal(v, &text); err != nil {
				errs = append(errs, fmt.Errorf("the module file: %w", err))
				continue
			}
			ms, err := probe.ParseModules([]byte(text))
			if err != nil {
				errs = append(errs, fmt.Errorf("the module file: %w", err))
			}
			legacy.Modules = ms
			continue
		}
		kind, key, _ := strings.Cut(k, "/")
		var err error
		switch kind {
		case KindLocation:
			var l catalog.Location
			if err = json.Unmarshal(v, &l); err == nil {
				st.Catalog.Locations = append(st.Catalog.Locations, l)
			}
		case KindResource:
			var r catalog.Resource
			if err = json.Unmarshal(v, &r); err == nil {
				st.Catalog.Resources = append(st.Catalog.Resources, r)
			}
		case KindStatus:
			var p catalog.StatusPage
			if err = json.Unmarshal(v, &p); err == nil {
				st.Catalog.StatusPages = append(st.Catalog.StatusPages, p)
			}
		case KindDocker:
			var h catalog.DockerHost
			if err = json.Unmarshal(v, &h); err == nil {
				st.Catalog.DockerHosts = append(st.Catalog.DockerHosts, h)
			}
		case KindMonitor:
			var m monitor.Monitor
			if err = json.Unmarshal(v, &m); err == nil {
				st.Monitors = append(st.Monitors, m)
			}
		case KindTag:
			var t monitor.TagDef
			if err = json.Unmarshal(v, &t); err == nil {
				st.Tags = append(st.Tags, t)
			}
		case KindRule:
			var r rules.Rule
			if err = json.Unmarshal(v, &r); err == nil {
				st.storedRules = append(st.storedRules, r)
			}
		case kindHeartbeat:
			var h catalog.Heartbeat
			if err = json.Unmarshal(v, &h); err == nil {
				legacy.Heartbeats = append(legacy.Heartbeats, h)
			}
		case kindTargets:
			var gs []targets.Group
			if err = json.Unmarshal(v, &gs); err == nil {
				legacy.Sets[key] = gs
			}
		default:
			err = errors.New("not a kind of item Beacon knows")
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s %s: %w", kind, key, err))
		}
	}
	if builtin != nil {
		if _, stored := st.Catalog.Location(builtin.ID); stored {
			errs = append(errs, fmt.Errorf("location %s: %w", builtin.ID, errBuiltinTaken))
		} else {
			st.Catalog.Locations = append(st.Catalog.Locations, *builtin)
			st.Builtin = builtin.ID
		}
	}
	if err := st.Catalog.Validate(); err != nil {
		errs = append(errs, err)
	}
	if !legacy.Empty() {
		legacy.Locations = locationIDs(st.Catalog)
		taken := map[string]bool{}
		for _, m := range st.Monitors {
			taken[m.ID] = true
		}
		converted, renamed, notes := monitor.FromLegacy(legacy, taken)
		st.Monitors = append(st.Monitors, converted...)
		st.legacy, st.renamed, st.legacyNotes = true, renamed, notes
	}
	errs = append(errs, st.index()...)
	errs = append(errs, st.indexRules()...)
	st.problem = errors.Join(errs...)
	return st
}

// index sorts and checks the monitors and tags, compiles what the probes read, and gives the catalogue
// the heartbeats of the push monitors (for the gateway, which lets a machine report for the push
// monitors whose machine it is).
func (st *State) index() []error {
	var errs []error
	slices.SortFunc(st.Monitors, func(a, b monitor.Monitor) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(st.Tags, func(a, b monitor.TagDef) int { return strings.Compare(a.Name, b.Name) })
	regions := map[string]string{}
	for _, l := range st.Catalog.Locations {
		regions[l.ID] = l.Region
	}
	known := monitor.Known{Locations: regions, Monitors: map[string]string{}, DockerHosts: map[string]probe.DockerModule{}}
	for _, h := range st.Catalog.DockerHosts {
		known.DockerHosts[h.Name] = h.Module()
	}
	for i, m := range st.Monitors {
		if _, dup := st.monitorIdx[m.ID]; dup {
			errs = append(errs, fmt.Errorf("monitor %s is listed twice", m.ID))
		}
		st.monitorIdx[m.ID] = i
		known.Monitors[m.ID] = m.Type
	}
	for i := range st.Monitors {
		m := st.Monitors[i]
		if err := m.Check(known); err != nil {
			errs = append(errs, fmt.Errorf("monitor %s: %w", m.ID, err))
		}
	}
	errs = append(errs, st.checkGroups()...)
	seen := map[string]bool{}
	for _, t := range st.Tags {
		switch {
		case !monitor.ValidTagName(t.Name):
			errs = append(errs, fmt.Errorf("tag %q: a name of 1 to 40 characters on one line", t.Name))
		case !monitor.ValidColor(t.Color):
			errs = append(errs, fmt.Errorf("tag %q: the colour is #rrggbb", t.Name))
		case seen[t.Name]:
			errs = append(errs, fmt.Errorf("tag %q is listed twice", t.Name))
		}
		seen[t.Name] = true
	}
	compiled, err := known.Compile(st.Monitors)
	if err != nil {
		errs = append(errs, err)
	}
	set, err := targets.Build(compiled.Sets, locationIDs(st.Catalog))
	st.Targets = set
	if err != nil {
		errs = append(errs, err)
	}
	for name, m := range compiled.Modules {
		st.moduleProtocol[name] = m.Protocol()
	}
	st.moduleFiles = map[int][]byte{}
	for p := 1; p <= probe.Protocol; p++ {
		mods := map[string]*probe.Module{}
		for name, m := range compiled.Modules {
			if st.moduleProtocol[name] <= p {
				mods[name] = m
			}
		}
		st.moduleFiles[p], _ = yaml.Marshal(&probe.Modules{Modules: mods})
	}
	st.Modules = st.moduleFiles[probe.Protocol]
	for _, m := range st.Monitors {
		if m.Type != monitor.TypePush {
			continue
		}
		h := catalog.Heartbeat{Name: m.ID, Severity: m.Severity, Description: m.Description,
			MaxAge: config.Duration(time.Duration(m.Interval) * time.Second)}
		if m.Machine != nil {
			h.Machine = m.Machine.Name
		}
		st.Catalog.Heartbeats = append(st.Catalog.Heartbeats, h)
	}
	return errs
}

// checkGroups refuses a group monitor that is, through its parents, its own parent.
func (st *State) checkGroups() []error {
	var errs []error
	for _, m := range st.Monitors {
		seen := map[string]bool{m.ID: true}
		for p := m.Parent; p != ""; {
			if seen[p] {
				errs = append(errs, fmt.Errorf("monitor %s: its groups make a loop through %s", m.ID, p))
				break
			}
			seen[p] = true
			i, ok := st.monitorIdx[p]
			if !ok {
				break
			}
			p = st.Monitors[i].Parent
		}
	}
	return errs
}

func locationIDs(c *catalog.Catalog) []string {
	ids := make([]string, 0, len(c.Locations))
	for _, l := range c.Locations {
		ids = append(ids, l.ID)
	}
	return ids
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

type itemKey struct{ kind, key string }

// items is every item with its value as JSON: the entries (the module file of a configuration from
// before monitors is one item, module modules.yml).
func items(entries map[string][]byte) map[itemKey][]byte {
	out := map[itemKey][]byte{}
	for k, v := range entries {
		if k == modulesKey {
			out[itemKey{kindModule, "modules.yml"}] = v
			continue
		}
		kind, key, _ := strings.Cut(k, "/")
		out[itemKey{kind, key}] = v
	}
	return out
}

// diff lists the items whose values differ between two sets of entries, by kind and key.
func diff(old, next map[string][]byte) []store.ConfigItem {
	a, b := items(old), items(next)
	keys := slices.Collect(maps.Keys(a))
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	order := func(k string) int {
		if i := slices.Index(kinds, k); i >= 0 {
			return i
		}
		return len(kinds)
	}
	slices.SortFunc(keys, func(x, y itemKey) int {
		if c := order(x.kind) - order(y.kind); c != 0 {
			return c
		}
		if c := strings.Compare(x.kind, y.kind); c != 0 {
			return c
		}
		return strings.Compare(x.key, y.key)
	})
	out := []store.ConfigItem{}
	for _, k := range keys {
		va, ina := a[k]
		vb, inb := b[k]
		switch {
		case !ina:
			out = append(out, store.ConfigItem{Kind: k.kind, Key: k.key, Op: "added", After: vb})
		case !inb:
			out = append(out, store.ConfigItem{Kind: k.kind, Key: k.key, Op: "removed", Before: va})
		case !bytes.Equal(va, vb):
			out = append(out, store.ConfigItem{Kind: k.kind, Key: k.key, Op: "changed", Before: va, After: vb})
		}
	}
	return out
}

// checkKey refuses keys that cannot name an item.
func checkKey(kind, key string) error {
	switch {
	case key == "":
		return fmt.Errorf("%w: name the %s", ErrBadInput, kind)
	case len(key) > 200 || !utf8.ValidString(key) || strings.ContainsFunc(key, unicode.IsControl) || strings.ContainsAny(key, `/\`):
		return fmt.Errorf("%w: %q cannot name a %s", ErrBadInput, key, kind)
	}
	return nil
}

// set puts one item into entries, given as JSON in the shape of its file; nil removes it. The item is
// read strictly (unknown fields are refused, as in the files) and stored in a canonical form; a monitor
// is normalised first (monitor.Normalize).
func set(entries map[string][]byte, kind, key string, raw json.RawMessage) error {
	if err := checkKey(kind, key); err != nil {
		return err
	}
	if kind == kindHeartbeat || kind == kindTargets || kind == kindModule {
		return fmt.Errorf("%w: heartbeats, target sets and modules are monitors now; put a monitor", ErrBadInput)
	}
	k := entryKey(kind, key)
	if raw == nil {
		delete(entries, k)
		return nil
	}
	var v any
	same := func(field, got string) error {
		if got != key {
			return fmt.Errorf("%w: the %s's %s is %q, not %q as in the path", ErrBadInput, kind, field, got, key)
		}
		return nil
	}
	switch kind {
	case KindLocation:
		var l catalog.Location
		if err := strict(raw, kind, &l); err != nil {
			return err
		}
		if l.ID == "" {
			l.ID = key
		}
		if err := same("id", l.ID); err != nil {
			return err
		}
		v = l
	case KindResource:
		var r catalog.Resource
		if err := strict(raw, kind, &r); err != nil {
			return err
		}
		if r.Name == "" {
			r.Name = key
		}
		if err := same("name", r.Name); err != nil {
			return err
		}
		v = r
	case KindMonitor:
		var m monitor.Monitor
		if err := strict(raw, "monitor {id, name, type, target, ...}", &m); err != nil {
			return err
		}
		if m.ID == "" {
			m.ID = key
		}
		if err := same("id", m.ID); err != nil {
			return err
		}
		m.Normalize()
		v = m
	case KindTag:
		var t monitor.TagDef
		if err := strict(raw, "tag {name, color}", &t); err != nil {
			return err
		}
		if t.Name == "" {
			t.Name = key
		}
		if err := same("name", t.Name); err != nil {
			return err
		}
		v = t
	case KindStatus:
		p, err := statusPage(raw, key)
		if err != nil {
			return err
		}
		v = p
	case KindRule:
		var r rules.Rule
		if err := strict(raw, "alert rule {id, name, expr, for, severity, ...}", &r); err != nil {
			return err
		}
		if r.ID == "" {
			r.ID = key
		}
		if err := same("id", r.ID); err != nil {
			return err
		}
		r.Normalize()
		r.Builtin = "" // Beacon says which rules are built in (rules.InForce)
		v = r
	case KindDocker:
		var h catalog.DockerHost
		if err := strict(raw, "Docker host {name, address, tls, ...}", &h); err != nil {
			return err
		}
		if h.Name == "" {
			h.Name = key
		}
		if err := same("name", h.Name); err != nil {
			return err
		}
		h.Address, h.ServerName = strings.TrimSpace(h.Address), strings.ToLower(strings.TrimSpace(h.ServerName))
		v = h
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrBadInput, kind)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	entries[k] = b
	return nil
}

// strict reads JSON into v, refusing unknown fields and anything after the value.
func strict(raw json.RawMessage, what string, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: not a %s: %v", ErrBadInput, what, err) //nolint:errorlint // the decoder's error is detail
	}
	if dec.More() {
		return fmt.Errorf("%w: not a %s: more after the value", ErrBadInput, what)
	}
	return nil
}

// View is the configuration, or a part of it, in the shapes of its files, with the version in force.
// Builtin, beside the locations, is the id of Beacon's own probe location among them: the settings', not
// the files' (builtin.go).
type View struct {
	Version     int64                `json:"version"`
	Builtin     string               `json:"builtin,omitempty"`
	Locations   []catalog.Location   `json:"locations,omitzero"`
	Resources   []catalog.Resource   `json:"resources,omitzero"`
	Monitors    []monitor.Monitor    `json:"monitors,omitzero"`
	Tags        []monitor.TagDef     `json:"tags,omitzero"`
	StatusPages []catalog.StatusPage `json:"status_pages,omitzero"`
	DockerHosts []catalog.DockerHost `json:"docker_hosts,omitzero"`
	AlertRules  []rules.Rule         `json:"alert_rules,omitzero"`
}

// Get returns the configuration (kind ""), the list of one kind, or one item (kind and key) in its list.
func (s *Service) Get(kind, key string) (View, error) {
	if kind != "" {
		k, ok := Kind(kind)
		if !ok {
			return View{}, fmt.Errorf("%w: "+kindsHint, ErrBadInput)
		}
		kind = k
	} else if key != "" {
		return View{}, fmt.Errorf("%w: name the kind of the item too", ErrBadInput)
	}
	st := s.state.Load()
	want := func(k string) bool { return kind == "" || kind == k }
	pick := func(k string) bool { return key == "" || key == k }
	v := View{Version: st.Version}
	found := false
	if want(KindLocation) {
		v.Builtin = st.Builtin
		v.Locations = []catalog.Location{}
		for _, l := range st.Catalog.Locations {
			if pick(l.ID) {
				v.Locations, found = append(v.Locations, l), true
			}
		}
	}
	if want(KindResource) {
		v.Resources = []catalog.Resource{}
		for _, r := range st.Catalog.Resources {
			if pick(r.Name) {
				v.Resources, found = append(v.Resources, r), true
			}
		}
	}
	if want(KindMonitor) {
		v.Monitors = []monitor.Monitor{}
		for _, m := range st.Monitors {
			if pick(m.ID) {
				v.Monitors, found = append(v.Monitors, m), true
			}
		}
	}
	if want(KindTag) {
		v.Tags = []monitor.TagDef{}
		for _, t := range st.Tags {
			if pick(t.Name) {
				v.Tags, found = append(v.Tags, t), true
			}
		}
	}
	if want(KindStatus) {
		v.StatusPages = []catalog.StatusPage{}
		for _, p := range st.Catalog.StatusPages {
			if pick(p.Name) {
				v.StatusPages, found = append(v.StatusPages, p), true
			}
		}
	}
	if want(KindDocker) {
		v.DockerHosts = []catalog.DockerHost{}
		for _, h := range st.Catalog.DockerHosts {
			if pick(h.Name) {
				v.DockerHosts, found = append(v.DockerHosts, h), true
			}
		}
	}
	if want(KindRule) {
		v.AlertRules = []rules.Rule{}
		for _, r := range st.AlertRules {
			if pick(r.ID) {
				v.AlertRules, found = append(v.AlertRules, r), true
			}
		}
	}
	if key != "" && !found {
		return View{}, fmt.Errorf("%w: no %s %q", ErrNotFound, kind, key)
	}
	return v, nil
}

// Item returns one item's value in the shape of its file, as Put takes it.
func (s *Service) Item(kind, key string) (json.RawMessage, error) {
	k, ok := Kind(kind)
	if !ok {
		return nil, fmt.Errorf("%w: "+kindsHint, ErrBadInput)
	}
	if v, ok := s.state.Load().entries[entryKey(k, key)]; ok {
		return v, nil
	}
	return nil, fmt.Errorf("%w: no %s %q", ErrNotFound, k, key)
}

// Put adds or replaces one item, given as JSON in the shape of its file. The whole configuration is
// checked as the files were, and takes effect at once.
func (s *Service) Put(ctx context.Context, who Actor, kind, key string, value json.RawMessage, note string) (store.ConfigChange, error) {
	return s.PutIf(ctx, who, kind, key, value, note, 0)
}

// PutIf is Put on condition that version, the one the caller last saw, is still in force (0: no
// condition): when the configuration moved on meanwhile, the change is refused with ErrConflict naming
// the version in force, and nothing changes, so that a caller never overwrites what it has not seen.
func (s *Service) PutIf(ctx context.Context, who Actor, kind, key string, value json.RawMessage, note string, version int64) (store.ConfigChange, error) {
	return s.putIf(ctx, who, kind, key, value, note, version, nil)
}

func (s *Service) putIf(ctx context.Context, who Actor, kind, key string, value json.RawMessage, note string, version int64, maintenance *uint64) (store.ConfigChange, error) {
	k, ok := Kind(kind)
	if !ok {
		return store.ConfigChange{}, fmt.Errorf("%w: "+kindsHint, ErrBadInput)
	}
	if len(bytes.TrimSpace(value)) == 0 || string(bytes.TrimSpace(value)) == "null" {
		return store.ConfigChange{}, fmt.Errorf("%w: give the %s's value; delete removes it", ErrBadInput, k)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if err := expect(cur, version); err != nil {
		return store.ConfigChange{}, err
	}
	if err := cur.notBuiltin(k, key); err != nil {
		return store.ConfigChange{}, err
	}
	next := maps.Clone(cur.entries)
	if next == nil {
		next = map[string][]byte{}
	}
	if k == KindMonitor {
		var m monitor.Monitor
		if json.Unmarshal(value, &m) == nil {
			if err := m.Refused(); err != nil {
				return store.ConfigChange{}, fmt.Errorf("%w: monitor %s: %w", ErrInvalid, key, err)
			}
		}
	}
	if err := set(next, k, key, value); err != nil {
		return store.ConfigChange{}, err
	}
	return s.commitChecked(ctx, who, "put", note, 0, next, false, version, maintenance)
}

// Delete removes one item.
func (s *Service) Delete(ctx context.Context, who Actor, kind, key, note string) (store.ConfigChange, error) {
	return s.DeleteIf(ctx, who, kind, key, note, 0)
}

// DeleteIf is Delete on the condition PutIf takes.
func (s *Service) DeleteIf(ctx context.Context, who Actor, kind, key, note string, version int64) (store.ConfigChange, error) {
	k, ok := Kind(kind)
	if !ok {
		return store.ConfigChange{}, fmt.Errorf("%w: "+kindsHint, ErrBadInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if err := expect(cur, version); err != nil {
		return store.ConfigChange{}, err
	}
	if err := cur.notBuiltin(k, key); err != nil {
		return store.ConfigChange{}, err
	}
	if _, ok := cur.entries[entryKey(k, key)]; !ok {
		return store.ConfigChange{}, fmt.Errorf("%w: no %s %q", ErrNotFound, k, key)
	}
	next := maps.Clone(cur.entries)
	if err := set(next, k, key, nil); err != nil {
		return store.ConfigChange{}, err
	}
	return s.commitChecked(ctx, who, "delete", note, 0, next, false, version, nil)
}

// Unversioned is the version a caller saw before the first change: GET /config answers 0 on a new
// installation, and if_version=0 says so. A change based on it is refused once any change has been made.
const Unversioned int64 = -1

// expect checks the version a caller's change is based on against the one in force (0: it says none).
func expect(cur *State, version int64) error {
	switch {
	case version == Unversioned && cur.Version != 0:
		return fmt.Errorf("%w: version %d is in force, not 0 as you last saw; read it again and retry", ErrConflict, cur.Version)
	case version == Unversioned:
	case version < 0:
		return fmt.Errorf("%w: if_version is a version, a whole number from 1", ErrBadInput)
	case version != 0 && cur.Version != version:
		return fmt.Errorf("%w: version %d is in force, not %d as you last saw; read it again and retry", ErrConflict, cur.Version, version)
	}
	return nil
}

// Revert undoes the change that made version v, as a new change: every item it touched gets back its
// value from before, provided no later change touched it. A change from before monitors (of heartbeats,
// target sets or modules) cannot be reverted.
func (s *Service) Revert(ctx context.Context, who Actor, v int64, note string) (store.ConfigChange, error) {
	ch, ok := s.d.Store.ConfigChangeAt(v)
	if !ok {
		return store.ConfigChange{}, fmt.Errorf("%w: no change made version %d", ErrNotFound, v)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	now := items(cur.entries)
	var conflicts []string
	for _, it := range ch.Items {
		if !bytes.Equal(now[itemKey{it.Kind, it.Key}], it.After) {
			later := s.d.Store.ConfigChanges(0, 1, func(c store.ConfigChange) bool { return c.Version > v && touches(c, it.Kind, it.Key) })
			at := ""
			if len(later) == 1 {
				at = fmt.Sprintf(" in version %d", later[0].Version)
			}
			conflicts = append(conflicts, fmt.Sprintf("%s %s changed again%s", it.Kind, it.Key, at))
		}
	}
	if len(conflicts) > 0 {
		return store.ConfigChange{}, fmt.Errorf("%w after version %d: %s; revert the later change first, or put the value you want",
			ErrConflict, v, strings.Join(conflicts, ", "))
	}
	next := maps.Clone(cur.entries)
	if next == nil {
		next = map[string][]byte{}
	}
	for _, it := range ch.Items {
		if err := set(next, it.Kind, it.Key, it.Before); err != nil {
			return store.ConfigChange{}, fmt.Errorf("%s %s: %w", it.Kind, it.Key, err)
		}
	}
	return s.commitChecked(ctx, who, "revert", note, v, next, false, 0, nil)
}

func touches(c store.ConfigChange, kind, key string) bool {
	return slices.ContainsFunc(c.Items, func(it store.ConfigItem) bool { return it.Kind == kind && (key == "" || it.Key == key) })
}

// HistoryFilter chooses changes: those that touched Kind (and Key), made before version Before (0: up
// to the newest), by Person (a person, or an agent of theirs) and between From and To (zero: open), at
// most Limit (default 50, at most 1000).
type HistoryFilter struct {
	Kind     string
	Key      string
	Before   int64
	Limit    int
	Person   string
	From, To time.Time
}

func (f HistoryFilter) admits(c store.ConfigChange) bool {
	return (f.Kind == "" || touches(c, f.Kind, f.Key)) && (f.Person == "" || c.Actor == f.Person || strings.HasPrefix(c.Actor, f.Person+" / ")) &&
		!c.Time.Before(f.From) && (f.To.IsZero() || c.Time.Before(f.To))
}

// History lists changes, the newest first, without the values (Change has them).
func (s *Service) History(f HistoryFilter) ([]store.ConfigChange, error) {
	if f.Kind != "" {
		k, ok := Kind(f.Kind)
		if !ok {
			return nil, fmt.Errorf("%w: "+kindsHint, ErrBadInput)
		}
		f.Kind = k
	} else if f.Key != "" {
		return nil, fmt.Errorf("%w: name the kind of the item too", ErrBadInput)
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	f.Limit = min(f.Limit, 1000)
	out := s.d.Store.ConfigChanges(f.Before, f.Limit, f.admits)
	for i := range out {
		for j := range out[i].Items {
			out[i].Items[j].Before, out[i].Items[j].After = nil, nil
		}
	}
	if out == nil {
		out = []store.ConfigChange{}
	}
	return out, nil
}

// Change returns the change that made version v, with every item's value before and after.
func (s *Service) Change(v int64) (store.ConfigChange, error) {
	ch, ok := s.d.Store.ConfigChangeAt(v)
	if !ok {
		return store.ConfigChange{}, fmt.Errorf("%w: no change made version %d", ErrNotFound, v)
	}
	return ch, nil
}
