package configdb

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Monitor returns the monitor with id.
func (st *State) Monitor(id string) (monitor.Monitor, bool) {
	i, ok := st.monitorIdx[id]
	if !ok {
		return monitor.Monitor{}, false
	}
	return st.Monitors[i], true
}

// Monitors are the monitors in force, by id.
func (s *Service) Monitors() []monitor.Monitor { return s.state.Load().Monitors }

// Monitor returns the monitor with id.
func (s *Service) Monitor(id string) (monitor.Monitor, bool) { return s.state.Load().Monitor(id) }

// Tags are the tags with their colours, by name.
func (s *Service) Tags() []monitor.TagDef { return s.state.Load().Tags }

// SaveMonitor adds or replaces a monitor, at version (0: whatever is in force). The monitor is
// normalised and checked with the whole configuration; tags it names that have no colour yet get one.
func (s *Service) SaveMonitor(ctx context.Context, who Actor, m monitor.Monitor, note string, version int64) (monitor.Monitor, store.ConfigChange, error) {
	if err := m.Refused(); err != nil {
		return monitor.Monitor{}, store.ConfigChange{}, fmt.Errorf("%w: monitor %s: %w", ErrInvalid, m.ID, err)
	}
	m.Normalize()
	if !monitor.ValidID(m.ID) {
		return monitor.Monitor{}, store.ConfigChange{}, fmt.Errorf("%w: id %q: lower case letters, digits, dots, underscores and dashes", ErrBadInput, m.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if err := expect(cur, version); err != nil {
		return monitor.Monitor{}, store.ConfigChange{}, err
	}
	next := maps.Clone(cur.entries)
	if next == nil {
		next = map[string][]byte{}
	}
	raw, _ := json.Marshal(m)
	if err := set(next, KindMonitor, m.ID, raw); err != nil {
		return monitor.Monitor{}, store.ConfigChange{}, err
	}
	for _, t := range m.Tags {
		if !slices.ContainsFunc(cur.Tags, func(d monitor.TagDef) bool { return d.Name == t.Name }) && monitor.ValidTagName(t.Name) {
			b, _ := json.Marshal(monitor.TagDef{Name: t.Name, Color: TagColor(t.Name)})
			next[entryKey(KindTag, t.Name)] = b
		}
	}
	action := "put"
	ch, err := s.commitChecked(ctx, who, action, note, 0, next, false, version, nil)
	if err != nil {
		return monitor.Monitor{}, store.ConfigChange{}, err
	}
	saved, _ := s.state.Load().Monitor(m.ID)
	return saved, ch, nil
}

// AddChannel adds a notification channel to every monitor that does not name it yet, as one change.
func (s *Service) AddChannel(ctx context.Context, who Actor, channel string) (store.ConfigChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	next := maps.Clone(cur.entries)
	for _, m := range cur.Monitors {
		if slices.Contains(m.Channels, channel) || m.Type == monitor.TypeGroup {
			continue
		}
		m.Channels = append(slices.Clone(m.Channels), channel)
		raw, _ := json.Marshal(m)
		if err := set(next, KindMonitor, m.ID, raw); err != nil {
			return store.ConfigChange{}, err
		}
	}
	if store.Rehearsing(ctx) { // the channel is not there yet, and who hears of what with it is for the channels to check
		st := build(next, s.builtin)
		if st.problem != nil {
			return store.ConfigChange{}, fmt.Errorf("%w: %w", ErrInvalid, st.problem)
		}
		_, err := s.checkMachines(who, cur, st)
		return store.ConfigChange{}, err
	}
	return s.commitChecked(ctx, who, "put", "notification channel "+channel+" for every monitor", 0, next, false, 0, nil)
}

// SetPaused pauses or resumes monitors as one change.
func (s *Service) SetPaused(ctx context.Context, who Actor, ids []string, paused bool, note string) (store.ConfigChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	next := maps.Clone(cur.entries)
	for _, id := range ids {
		m, ok := cur.Monitor(id)
		if !ok {
			return store.ConfigChange{}, fmt.Errorf("%w: no monitor %q", ErrNotFound, id)
		}
		m.Paused = paused
		raw, _ := json.Marshal(m)
		if err := set(next, KindMonitor, id, raw); err != nil {
			return store.ConfigChange{}, err
		}
	}
	return s.commitChecked(ctx, who, "put", note, 0, next, false, 0, nil)
}

// DeleteMonitors removes monitors as one change. Monitors in a group that is removed leave it.
func (s *Service) DeleteMonitors(ctx context.Context, who Actor, ids []string, note string) (store.ConfigChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	next := maps.Clone(cur.entries)
	gone := map[string]bool{}
	for _, id := range ids {
		if _, ok := cur.Monitor(id); !ok {
			return store.ConfigChange{}, fmt.Errorf("%w: no monitor %q", ErrNotFound, id)
		}
		delete(next, entryKey(KindMonitor, id))
		gone[id] = true
	}
	for _, m := range cur.Monitors {
		if gone[m.ID] || !gone[m.Parent] {
			continue
		}
		m.Parent = ""
		raw, _ := json.Marshal(m)
		if err := set(next, KindMonitor, m.ID, raw); err != nil {
			return store.ConfigChange{}, err
		}
	}
	return s.commitChecked(ctx, who, "delete", note, 0, next, false, 0, nil)
}

// SaveTag adds or changes a tag's colour; with rename set, it renames the tag on every monitor too.
func (s *Service) SaveTag(ctx context.Context, who Actor, name string, t monitor.TagDef, note string) (store.ConfigChange, error) {
	t.Name, t.Color = strings.TrimSpace(t.Name), strings.TrimSpace(t.Color)
	if t.Color == "" {
		t.Color = TagColor(t.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	next := maps.Clone(cur.entries)
	if next == nil {
		next = map[string][]byte{}
	}
	if name != "" && name != t.Name {
		if _, ok := next[entryKey(KindTag, t.Name)]; ok {
			return store.ConfigChange{}, fmt.Errorf("%w: tag %q exists", ErrConflict, t.Name)
		}
		delete(next, entryKey(KindTag, name))
		for _, m := range cur.Monitors {
			if !m.HasTag(name) {
				continue
			}
			for i := range m.Tags {
				if m.Tags[i].Name == name {
					m.Tags[i].Name = t.Name
				}
			}
			raw, _ := json.Marshal(m)
			if err := set(next, KindMonitor, m.ID, raw); err != nil {
				return store.ConfigChange{}, err
			}
		}
	}
	raw, _ := json.Marshal(t)
	if err := set(next, KindTag, t.Name, raw); err != nil {
		return store.ConfigChange{}, err
	}
	return s.commitChecked(ctx, who, "put", note, 0, next, false, 0, nil)
}

// DeleteTag removes a tag from every monitor and its colour.
func (s *Service) DeleteTag(ctx context.Context, who Actor, name, note string) (store.ConfigChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	next := maps.Clone(cur.entries)
	_, defined := next[entryKey(KindTag, name)]
	used := false
	for _, m := range cur.Monitors {
		if !m.HasTag(name) {
			continue
		}
		used = true
		m.Tags = slices.DeleteFunc(m.Tags, func(t monitor.Tag) bool { return t.Name == name })
		raw, _ := json.Marshal(m)
		if err := set(next, KindMonitor, m.ID, raw); err != nil {
			return store.ConfigChange{}, err
		}
	}
	if !defined && !used {
		return store.ConfigChange{}, fmt.Errorf("%w: no tag %q", ErrNotFound, name)
	}
	delete(next, entryKey(KindTag, name))
	return s.commitChecked(ctx, who, "delete", note, 0, next, false, 0, nil)
}

// tagColors are the colours tags get until someone chooses one.
var tagColors = []string{"#2563eb", "#16a34a", "#d97706", "#dc2626", "#7c3aed", "#0891b2", "#db2777", "#4b5563"}

// TagColor is the colour a new tag gets, the same for the same name.
func TagColor(name string) string {
	h := 0
	for _, r := range name {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return tagColors[h%len(tagColors)]
}

// Migrate stores a configuration read from heartbeats, target sets and a module file as the monitors
// it was read as, in one change by Beacon, and points status page components at the monitors of the
// services they named. It changes nothing when there is nothing to migrate, so that it can run at
// every start.
func (s *Service) Migrate(ctx context.Context) (store.ConfigChange, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.state.Load()
	if !cur.legacy {
		return store.ConfigChange{Unchanged: true}, nil, nil
	}
	next := map[string][]byte{}
	for k, v := range cur.entries {
		kind, _, _ := strings.Cut(k, "/")
		if k == modulesKey || kind == kindHeartbeat || kind == kindTargets {
			continue
		}
		next[k] = v
	}
	for _, m := range cur.Monitors {
		raw, _ := json.Marshal(m)
		next[entryKey(KindMonitor, m.ID)] = raw
	}
	for _, p := range cur.Catalog.StatusPages {
		changed := false
		for i := range p.Components {
			c := &p.Components[i]
			var svcs []string
			for _, svc := range c.Services {
				if ids, ok := cur.renamed[svc]; ok {
					svcs = append(svcs, ids...)
					changed = true
				} else {
					svcs = append(svcs, svc)
				}
			}
			c.Services = svcs
		}
		if changed {
			raw, _ := json.Marshal(p)
			next[entryKey(KindStatus, p.Name)] = raw
		}
	}
	ch, err := s.commitChecked(ctx, Actor{Name: "beacon", Via: "start"}, "migrate",
		"heartbeats, target sets and modules became monitors", 0, next, false, 0, nil)
	return ch, cur.legacyNotes, err
}

// MonitorMachine is the machine designated for the service of an alert when it started; the alert
// scope names the monitor by its service label.
func (s *Service) MonitorMachine(service string) (store.MonitorMachine, bool) {
	m, ok := s.Monitor(service)
	if !ok || m.Machine == nil || m.Machine.Registration == "" {
		return store.MonitorMachine{}, false
	}
	return store.MonitorMachine{Service: m.ID, Name: m.Machine.Name, Registration: m.Machine.Registration}, true
}

// MonitorMachineForScope is MonitorMachine for the scope an outage alert names: the monitor its service
// label names, when its severity and failure domain, and the page and visibility labels the alert
// carries, are the monitor's.
func (s *Service) MonitorMachineForScope(scope targets.OutageScope, _ time.Time) (store.MonitorMachine, bool) {
	m, ok := s.Monitor(scope.Service)
	if !ok || (scope.Severity != "" && scope.Severity != m.Severity) || (scope.FailureDomain != "" && scope.FailureDomain != m.FailureDomain) ||
		(scope.Page != "" && scope.Page != m.Labels["page"]) || (scope.Visibility != "" && scope.Visibility != m.Labels["visibility"]) {
		return store.MonitorMachine{}, false
	}
	return s.MonitorMachine(scope.Service)
}

// pageServices are the monitors that back a status page component: those it names, and those labelled
// with its page label, unless labelled visibility: internal.
func (st *State) pageServices(c catalog.StatusComponent) []string {
	out := slices.Clone(c.Services)
	if c.Page != "" {
		for _, m := range st.Monitors {
			if m.Labels["page"] == c.Page && m.Labels["visibility"] != "internal" && !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
		}
	}
	slices.Sort(out)
	return out
}
