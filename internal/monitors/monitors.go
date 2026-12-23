// Package monitors is what REST and MCP do with monitors, in one place: list them with their states,
// read one with its checks, figures, locations and events, add, change, pause, clone and remove them,
// and keep their tags. The configuration (package configdb) holds the monitors, the evaluation
// (package monitor) their states, and the bridge the push tokens and response times.
package monitors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// Errors, wrapped with details; configdb's errors pass through as they are.
var (
	ErrNotFound    = errors.New("no such monitor")
	ErrUnavailable = errors.New("monitors are not judged here")
)

// Service holds the monitors' collaborators. Bridge may be nil (no push tokens, no response times).
type Service struct {
	Config *configdb.Service
	Eval   *monitor.Evaluator
	Bridge *bridge.Bridge
	// DefaultChannels are the notification channels a new monitor gets when it names none.
	DefaultChannels func() []string
	// Address is the machines' address (config.Config.MachineURL), where push monitors' jobs report.
	Address func() string
	Now     func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// PushPath is the path a push monitor's job reports to, with its token at the end.
const PushPath = "/api/v1/push/"

// PushURL is the address a push monitor's job reports to with a token; "" while Beacon's own is not set.
func (s *Service) PushURL(token string) string {
	if s.Address == nil || s.Address() == "" {
		return ""
	}
	return s.Address() + PushPath + token
}

// Item is a monitor with its state.
type Item struct {
	monitor.Monitor
	State monitor.Summary `json:"state"`
	// PushURL is where a push monitor's job reports, with its token in place of {token}, "" while Beacon's
	// own address is not set; PushPath is its path. HasPushToken says whether it has a token.
	PushURL      string `json:"push_url,omitempty"`
	PushPath     string `json:"push_path,omitempty"`
	HasPushToken bool   `json:"has_push_token,omitempty"`
}

// TagView is a tag with its colour and how many monitors carry it.
type TagView struct {
	Name     string `json:"name"`
	Color    string `json:"color"`
	Monitors int    `json:"monitors"`
}

// List is the monitors chosen, with every state's count over all of them.
type List struct {
	Monitors []Item         `json:"monitors"`
	Counts   map[string]int `json:"counts"`
	Total    int            `json:"total"`
	Version  int64          `json:"version"`
	// Maintenance is the maintenance in force now or still to come (ended maintenance is left out);
	// Alerting how the way to people stands: whether it is ready, the alerts firing by severity, the
	// configured routes and the chat's budget.
	Maintenance []store.Maintenance `json:"maintenance"`
	Alerting    *bridge.Summary     `json:"alerting,omitempty"`
}

// Filter chooses monitors: by state, tag (name, or name:value), type, group and a text found in the
// id, name, target or description; Beats asks for that many of each one's latest checks.
type Filter struct {
	Status, Tag, Type, Parent, Query string
	Beats                            int
}

func (s *Service) item(m monitor.Monitor, sum monitor.Summary) Item {
	it := Item{Monitor: m, State: sum}
	if m.Type == monitor.TypePush {
		it.PushURL, it.PushPath = s.PushURL("{token}"), PushPath+"{token}"
		if s.Bridge != nil {
			it.HasPushToken = s.Bridge.HasPushToken(m.ID)
		}
	}
	return it
}

func (s *Service) summaries(ms []monitor.Monitor, beats int) map[string]monitor.Summary {
	if s.Eval == nil {
		out := map[string]monitor.Summary{}
		for _, m := range ms {
			out[m.ID] = monitor.Summary{Status: monitor.StatusUnknown}
		}
		return out
	}
	return s.Eval.Summaries(ms, beats)
}

// List lists the monitors f chooses, by name.
func (s *Service) List(f Filter) List {
	ms := s.Config.Monitors()
	beats := min(max(f.Beats, 0), 100)
	sums := s.summaries(ms, beats)
	out := List{Monitors: []Item{}, Counts: map[string]int{}, Total: len(ms), Version: s.Config.Version()}
	for _, st := range monitor.Statuses {
		out.Counts[st] = 0
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	tagName, tagValue, byValue := strings.Cut(f.Tag, ":")
	for _, m := range ms {
		sum := sums[m.ID]
		out.Counts[sum.Status]++
		switch {
		case f.Status != "" && !slices.Contains(strings.Split(f.Status, ","), sum.Status),
			f.Type != "" && m.Type != f.Type,
			f.Parent != "" && m.Parent != f.Parent,
			f.Tag != "" && !slices.ContainsFunc(m.Tags, func(t monitor.Tag) bool { return t.Name == tagName && (!byValue || t.Value == tagValue) }),
			q != "" && !strings.Contains(strings.ToLower(m.ID+"\n"+m.Name+"\n"+m.Target+"\n"+m.Description), q):
			continue
		}
		out.Monitors = append(out.Monitors, s.item(m, sum))
	}
	slices.SortStableFunc(out.Monitors, func(a, b Item) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	out.Maintenance = []store.Maintenance{}
	if s.Bridge != nil {
		now := s.now()
		for _, w := range s.Bridge.MaintenanceWindows() {
			if w.End().After(now) {
				out.Maintenance = append(out.Maintenance, w)
			}
		}
		sum := s.Bridge.Summarize()
		out.Alerting = &sum
	}
	return out
}

// LocationView is one location's latest result of a monitor, with the location's public name.
type LocationView struct {
	monitor.LocationState
	Name   string `json:"name,omitempty"`
	Region string `json:"region,omitempty"`
}

// PageRef is a status page that shows a monitor.
type PageRef struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// Detail is a monitor with everything its page shows.
type Detail struct {
	Item
	Stats           monitor.Stats         `json:"stats"`
	LocationResults []LocationView        `json:"location_results"` // each location's latest result; locations names the chosen ones
	Events          []monitor.Event       `json:"events"`
	Maintenance     []store.Maintenance   `json:"maintenance"`
	StatusPages     []PageRef             `json:"status_pages"`
	Children        []string              `json:"children,omitempty"`
	Machine         *store.MonitorMachine `json:"designated_machine,omitempty"`
	Labels          map[string]string     `json:"result_labels"`
	Version         int64                 `json:"version"`
	// Screenshots are a browser monitor's: what each location's browser saw at its latest failed check
	// and its latest passed one, with where to read each image.
	Screenshots []bridge.ScreenshotView `json:"screenshots,omitempty"`
}

// Errors of a screenshot's image.
var (
	ErrNoScreenshot = errors.New("no such screenshot")
	ErrBadKind      = errors.New("a screenshot's kind is failure or success")
)

// Screenshot is the image of a monitor's screenshot from a location, of its latest failed check
// (store.ScreenshotFailure) or passed one (store.ScreenshotSuccess).
func (s *Service) Screenshot(id, location, kind string) (store.Screenshot, error) {
	if _, ok := s.Config.Monitor(id); !ok {
		return store.Screenshot{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if kind != store.ScreenshotFailure && kind != store.ScreenshotSuccess {
		return store.Screenshot{}, ErrBadKind
	}
	if s.Bridge == nil {
		return store.Screenshot{}, ErrNoScreenshot
	}
	shot, ok := s.Bridge.ScreenshotImage(id, location, kind)
	if !ok {
		return store.Screenshot{}, fmt.Errorf("%w: of %s from %s, of a %s", ErrNoScreenshot, id, location, kind)
	}
	return shot, nil
}

// Get is one monitor with its state, latest checks (beats of them), figures, locations, events, the
// maintenance that covers it and the status pages that show it.
func (s *Service) Get(id string, beats int) (Detail, error) {
	st := s.Config.State()
	m, ok := st.Monitor(id)
	if !ok {
		return Detail{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	beats = min(max(beats, 0), 100)
	sum := s.summaries([]monitor.Monitor{m}, beats)[m.ID]
	d := Detail{Item: s.item(m, sum), LocationResults: []LocationView{}, Events: []monitor.Event{}, Maintenance: []store.Maintenance{},
		StatusPages: []PageRef{}, Labels: m.ResultLabels(), Version: st.Version}
	if s.Eval != nil {
		d.Stats = s.Eval.Stats(m)
		d.Events = s.Eval.Events(id, 20)
		seen := map[string]bool{}
		for _, l := range s.Eval.Locations(m) {
			seen[l.Location] = true
			d.LocationResults = append(d.LocationResults, s.locationView(l))
		}
		if m.Probes() {
			regions := map[string]string{}
			for _, l := range st.Catalog.Locations {
				regions[l.ID] = l.Region
			}
			for _, l := range st.Catalog.Locations {
				if !seen[l.ID] && m.CheckedFrom(l.ID, regions) {
					d.LocationResults = append(d.LocationResults, s.locationView(monitor.LocationState{Location: l.ID, Status: monitor.StatusUnknown}))
				}
			}
		}
	}
	for _, c := range st.Monitors {
		if c.Parent == m.ID {
			d.Children = append(d.Children, c.ID)
		}
	}
	for _, p := range st.Catalog.StatusPages {
		for _, c := range p.Components {
			if slices.Contains(st.PageServices(c), m.ID) {
				d.StatusPages = append(d.StatusPages, PageRef{Name: p.Name, Title: p.Title.In("en")})
				break
			}
		}
	}
	if mm, ok := s.Config.MonitorMachine(m.ID); ok {
		d.Machine = &mm
	}
	if s.Bridge != nil {
		now := s.now()
		for _, w := range s.Bridge.MaintenanceWindows() {
			if slices.Contains(w.Services, m.ID) && w.End().After(now) && !w.Cancelled {
				d.Maintenance = append(d.Maintenance, w)
			}
		}
		if m.Type == monitor.TypeBrowser {
			d.Screenshots = s.Bridge.Screenshots(m.ID)
		}
	}
	return d, nil
}

func (s *Service) locationView(l monitor.LocationState) LocationView {
	v := LocationView{LocationState: l}
	if loc, ok := s.Config.Catalog().Location(l.Location); ok {
		v.Name, v.Region = loc.Name, loc.Region
	}
	return v
}

// Saved is what a change of a monitor answers: the monitor as it is now, the configuration's version,
// and for a new push monitor the token its job pushes with, shown once.
type Saved struct {
	Monitor Item                 `json:"monitor"`
	Version int64                `json:"version"`
	Change  store.ConfigChange   `json:"change"`
	Push    *bridge.EnrolledNode `json:"push_token,omitempty"`
	PushURL string               `json:"push_url,omitempty"` // the new token's address
}

// Create adds a monitor. Without an id it gets one from its name; an id in use is a conflict. One that does
// not say when to warn of its certificate or its domain warns by default.
func (s *Service) Create(ctx context.Context, who configdb.Actor, actor bridge.Actor, m monitor.Monitor, note string) (Saved, error) {
	m.Normalize()
	m.WarnByDefault(m.Docker != nil && slices.ContainsFunc(s.Config.State().Catalog.DockerHosts, func(h catalog.DockerHost) bool { return h.Name == m.Docker.Host && h.TLS }))
	return s.create(ctx, who, actor, m, note)
}

func (s *Service) create(ctx context.Context, who configdb.Actor, actor bridge.Actor, m monitor.Monitor, note string) (Saved, error) {
	st := s.Config.State()
	if strings.TrimSpace(m.ID) == "" {
		m.ID = s.freeID(st, monitor.Slug(m.Name))
	} else if _, taken := st.Monitor(strings.TrimSpace(m.ID)); taken {
		return Saved{}, fmt.Errorf("%w: monitor %q exists; put it to change it", configdb.ErrConflict, m.ID)
	}
	if len(m.Channels) == 0 && m.Type != monitor.TypeGroup && s.DefaultChannels != nil {
		m.Channels = s.DefaultChannels()
	}
	saved, ch, err := s.Config.SaveMonitor(ctx, who, m, note, 0)
	if err != nil {
		return Saved{}, err
	}
	out := Saved{Version: ch.Version, Change: ch}
	if saved.Type == monitor.TypePush && s.Bridge != nil && !s.Bridge.HasPushToken(saved.ID) {
		if tok, err := s.Bridge.PushToken(ctx, actor, saved.ID, false); err == nil {
			out.Push, out.PushURL = &tok, s.PushURL(tok.Secret)
		}
	}
	out.Monitor = s.item(saved, s.summaries([]monitor.Monitor{saved}, 0)[saved.ID])
	return out, nil
}

func (s *Service) freeID(st *configdb.State, base string) string {
	id := base
	for n := 2; ; n++ {
		if _, taken := st.Monitor(id); !taken {
			return id
		}
		suffix := "-" + strconv.Itoa(n)
		id = base
		if len(id)+len(suffix) > 63 {
			id = id[:63-len(suffix)]
		}
		id += suffix
	}
}

// Replace puts a monitor whole, at ifVersion (0: whatever is in force).
func (s *Service) Replace(ctx context.Context, who configdb.Actor, id string, m monitor.Monitor, note string, ifVersion int64) (Saved, error) {
	if m.ID == "" {
		m.ID = id
	}
	if m.ID != id {
		return Saved{}, fmt.Errorf("%w: the monitor's id is %q, not %q as in the path; clone it for a new id", configdb.ErrBadInput, m.ID, id)
	}
	if _, ok := s.Config.Monitor(id); !ok {
		return Saved{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return s.save(ctx, who, m, note, ifVersion)
}

func (s *Service) save(ctx context.Context, who configdb.Actor, m monitor.Monitor, note string, ifVersion int64) (Saved, error) {
	saved, ch, err := s.Config.SaveMonitor(ctx, who, m, note, ifVersion)
	if err != nil {
		return Saved{}, err
	}
	return Saved{Monitor: s.item(saved, s.summaries([]monitor.Monitor{saved}, 0)[saved.ID]), Version: ch.Version, Change: ch}, nil
}

// Patch changes some of a monitor's fields: patch is a JSON merge patch (RFC 7396) of the monitor.
func (s *Service) Patch(ctx context.Context, who configdb.Actor, id string, patch json.RawMessage, note string, ifVersion int64) (Saved, error) {
	cur, ok := s.Config.Monitor(id)
	if !ok {
		return Saved{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	var p map[string]any
	if err := json.Unmarshal(patch, &p); err != nil || p == nil {
		return Saved{}, fmt.Errorf("%w: a patch is a JSON object of the fields to change (null removes one)", configdb.ErrBadInput)
	}
	raw, _ := json.Marshal(cur)
	var base map[string]any
	_ = json.Unmarshal(raw, &base)
	merged, _ := json.Marshal(mergePatch(base, p))
	var next monitor.Monitor
	dec := json.NewDecoder(strings.NewReader(string(merged)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&next); err != nil {
		return Saved{}, fmt.Errorf("%w: not a monitor: %v", configdb.ErrBadInput, err) //nolint:errorlint // detail
	}
	if next.ID != id {
		return Saved{}, fmt.Errorf("%w: a monitor's id cannot change; clone it for a new id", configdb.ErrBadInput)
	}
	return s.save(ctx, who, next, note, ifVersion)
}

// mergePatch applies an RFC 7396 merge patch.
func mergePatch(base, patch map[string]any) map[string]any {
	out := maps.Clone(base)
	if out == nil {
		out = map[string]any{}
	}
	for k, v := range patch {
		if v == nil {
			delete(out, k)
			continue
		}
		if pv, ok := v.(map[string]any); ok {
			bv, _ := out[k].(map[string]any)
			out[k] = mergePatch(bv, pv)
			continue
		}
		out[k] = v
	}
	return out
}

// SetPaused pauses or resumes monitors.
func (s *Service) SetPaused(ctx context.Context, who configdb.Actor, ids []string, paused bool, note string) (store.ConfigChange, error) {
	if len(ids) == 0 {
		return store.ConfigChange{}, fmt.Errorf("%w: name the monitors", configdb.ErrBadInput)
	}
	return s.Config.SetPaused(ctx, who, ids, paused, note)
}

// Delete removes monitors, and the push tokens of those that had them.
func (s *Service) Delete(ctx context.Context, who configdb.Actor, ids []string, note string) (store.ConfigChange, error) {
	if len(ids) == 0 {
		return store.ConfigChange{}, fmt.Errorf("%w: name the monitors", configdb.ErrBadInput)
	}
	var push []string
	for _, id := range ids {
		if m, ok := s.Config.Monitor(id); ok && m.Type == monitor.TypePush {
			push = append(push, id)
		}
	}
	ch, err := s.Config.DeleteMonitors(ctx, who, ids, note)
	if err == nil && s.Bridge != nil {
		for _, id := range push {
			s.Bridge.RevokePushToken(id)
		}
	}
	return ch, err
}

// Clone adds a copy of a monitor, paused, under a new id and name (by default the original's with
// "copy").
func (s *Service) Clone(ctx context.Context, who configdb.Actor, actor bridge.Actor, id, newID, name string) (Saved, error) {
	m, ok := s.Config.Monitor(id)
	if !ok {
		return Saved{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	c := m.Clone()
	c.ID, c.Name, c.Paused = newID, name, true
	if c.Name == "" {
		c.Name = m.Name + " (copy)"
	}
	if c.ID == "" {
		c.ID = s.freeID(s.Config.State(), m.ID+"-copy")
	}
	c.Machine = nil                                     // a designated machine is chosen anew, with the access it takes
	return s.create(ctx, who, actor, c, "clone of "+id) // which warns as the original does
}

// RotatePushToken issues a push monitor's token anew; the old one stops working.
func (s *Service) RotatePushToken(ctx context.Context, actor bridge.Actor, id string) (bridge.EnrolledNode, error) {
	m, ok := s.Config.Monitor(id)
	if !ok {
		return bridge.EnrolledNode{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if m.Type != monitor.TypePush {
		return bridge.EnrolledNode{}, fmt.Errorf("%w: only a push monitor has a push token", configdb.ErrBadInput)
	}
	if s.Bridge == nil {
		return bridge.EnrolledNode{}, ErrUnavailable
	}
	return s.Bridge.PushToken(ctx, actor, id, s.Bridge.HasPushToken(id))
}

// ClearStats forgets a monitor's statistics kept by Beacon (uptime over a day, 30 days and a year, its
// latest checks and response times, its changes of state), after recording who asked. The probes'
// results in VictoriaMetrics, which the response-time chart and the status pages' history read, stay.
func (s *Service) ClearStats(ctx context.Context, actor bridge.Actor, id string) error {
	if _, ok := s.Config.Monitor(id); !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if s.Eval == nil {
		return ErrUnavailable
	}
	if s.Bridge != nil {
		if err := s.Bridge.RecordStatsCleared(ctx, actor, id); err != nil {
			return err
		}
	}
	s.Eval.ClearStats(id)
	return nil
}

// Heartbeats are a monitor's latest checks, the newest first.
func (s *Service) Heartbeats(id, location string, limit int) ([]monitor.Beat, error) {
	if _, ok := s.Config.Monitor(id); !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if s.Eval == nil {
		return []monitor.Beat{}, nil
	}
	if limit <= 0 {
		limit = 100
	}
	return s.Eval.Heartbeats(id, location, min(limit, 100)), nil
}

// Events are a monitor's changes of state, the newest first.
func (s *Service) Events(id string, limit int) ([]monitor.Event, error) {
	if _, ok := s.Config.Monitor(id); !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if s.Eval == nil {
		return []monitor.Event{}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	return s.Eval.Events(id, min(limit, 100)), nil
}

// RecentEvents are every monitor's changes since from, the newest first.
func (s *Service) RecentEvents(from time.Time, limit int) []monitor.MonitorEvent {
	if s.Eval == nil {
		return []monitor.MonitorEvent{}
	}
	if limit <= 0 {
		limit = 50
	}
	out := s.Eval.RecentEvents(from, min(limit, 500))
	if out == nil {
		out = []monitor.MonitorEvent{}
	}
	return out
}

// Ranges are the spans the response-time chart shows, and the step of each.
var Ranges = map[string]struct{ Span, Step time.Duration }{
	"1h": {time.Hour, time.Minute}, "3h": {3 * time.Hour, 2 * time.Minute}, "6h": {6 * time.Hour, 5 * time.Minute},
	"24h": {24 * time.Hour, 15 * time.Minute}, "7d": {7 * 24 * time.Hour, time.Hour},
}

// ResponseTimes are a monitor's response times over a range, by location.
type ResponseTimes struct {
	Range       string                 `json:"range"`
	From        time.Time              `json:"from"`
	To          time.Time              `json:"to"`
	StepSeconds int                    `json:"step_seconds"`
	Source      string                 `json:"source"` // victoriametrics, or beacon (its latest checks) when that cannot be read
	Series      []bridge.LatencySeries `json:"series"`
}

// Stats are a monitor's figures and its response times over a range (1h, 3h, 6h, 24h or 7d).
func (s *Service) Stats(ctx context.Context, id, rng string) (monitor.Stats, ResponseTimes, error) {
	m, ok := s.Config.Monitor(id)
	if !ok {
		return monitor.Stats{}, ResponseTimes{}, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if rng == "" {
		rng = "24h"
	}
	r, ok := Ranges[rng]
	if !ok {
		return monitor.Stats{}, ResponseTimes{}, fmt.Errorf("%w: range is 1h, 3h, 6h, 24h or 7d", configdb.ErrBadInput)
	}
	var st monitor.Stats
	if s.Eval != nil {
		st = s.Eval.Stats(m)
	}
	now := s.now()
	to := now.Truncate(r.Step).Add(r.Step)
	out := ResponseTimes{Range: rng, From: to.Add(-r.Span), To: to, StepSeconds: int(r.Step.Seconds()), Series: []bridge.LatencySeries{}}
	if s.Bridge != nil && m.Probes() {
		if series, ok := s.Bridge.MonitorLatency(ctx, id, out.From, to, r.Step); ok {
			out.Source, out.Series = "victoriametrics", upToNow(series, now)
			return st, out, nil
		}
	}
	out.Source = "beacon"
	if s.Eval != nil {
		byLoc := map[string]*bridge.LatencySeries{}
		beats := s.Eval.Heartbeats(id, "", 100)
		for i := len(beats) - 1; i >= 0; i-- {
			b := beats[i]
			if b.LatencyMS == nil || b.At.Before(out.From) {
				continue
			}
			ls := byLoc[b.Location]
			if ls == nil {
				ls = &bridge.LatencySeries{Location: b.Location}
				byLoc[b.Location] = ls
			}
			ls.Points = append(ls.Points, [2]float64{float64(b.At.Unix()), *b.LatencyMS})
		}
		for _, k := range slices.Sorted(maps.Keys(byLoc)) {
			out.Series = append(out.Series, *byLoc[k])
		}
	}
	return st, out, nil
}

// upToNow puts the points of the last step, which ends after now, at now. Each point is the average of
// the step before its time, so the last one holds the checks so far; a chart showing it at the end of
// its step would show a time still to come.
func upToNow(series []bridge.LatencySeries, now time.Time) []bridge.LatencySeries {
	limit := float64(now.Unix())
	for i := range series {
		for j := range series[i].Points {
			series[i].Points[j][0] = min(series[i].Points[j][0], limit)
		}
	}
	return series
}

// Tags are the tags with their colours, and how many monitors carry each; a tag a monitor carries
// without a colour of its own has the colour it would get.
func (s *Service) Tags() []TagView {
	count := map[string]int{}
	for _, m := range s.Config.Monitors() {
		for _, t := range m.Tags {
			count[t.Name]++
		}
	}
	out := []TagView{}
	seen := map[string]bool{}
	for _, t := range s.Config.Tags() {
		out = append(out, TagView{Name: t.Name, Color: t.Color, Monitors: count[t.Name]})
		seen[t.Name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(count)) {
		if !seen[name] {
			out = append(out, TagView{Name: name, Color: configdb.TagColor(name), Monitors: count[name]})
		}
	}
	slices.SortFunc(out, func(a, b TagView) int { return strings.Compare(a.Name, b.Name) })
	return out
}
