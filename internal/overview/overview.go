// Package overview assembles the console's overview, which REST and MCP answer alike: how the monitors,
// the machines and the people did over the last day, week or month, against the time just before, and what
// needs handling. It keeps nothing of its own. Each part is read as its own route reads it, with the same
// scopes, machine access and person rules, and is left out for a caller who could not read it there.
package overview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The most each list holds.
const (
	maxMonitors  = 200
	maxChanges   = 200
	maxAttention = 50
	maxTop       = 8
	maxOnline    = 20
)

const (
	afterWithin = 30 * time.Minute // how long before an outage a deployment still counts as before it
	alertSlack  = 2 * time.Minute  // how far an alert's start may be from its outage's
)

// metricsTimeout is how long VictoriaMetrics may take before its values are left empty; tests shorten it.
var metricsTimeout = 3 * time.Second

// Scopes are what each part's own route needs, any one of them (a|b), as package api registers them.
const (
	monitorScopes = "status:read|config:write"
	statusScopes  = "status:read"
	machineScopes = "status:read|machines:ssh"
	sessionScopes = "status:read|machines:ssh|" + store.ClusterKubeScope
	commandScopes = "sessions:read|machines:ssh|" + store.ClusterKubeScope
	recordScopes  = "sessions:read|machines:ssh"  // file transfers, jobs and saved jobs
	ruleScopes    = "config:write|accounts:write" // healing rules
)

// buckets are how many values a series has over each number of days, and the widths they come to: half an
// hour, three hours and twelve hours.
var buckets = map[int]int{1: 48, 7: 56, 30: 60}

// Service holds what the overview is assembled from. Gate is nil while the SSH channel is off, Monitors
// where no monitors are judged; their parts are then left out.
type Service struct {
	Bridge   *bridge.Bridge
	Store    *store.Store
	Gate     *sshgate.Gate
	Monitors *monitors.Service
	Channels *channels.Service // nil: nothing is said of them
	// Inputs are the open input requests that ask p (package api); nil: nothing is said of them.
	Inputs func(p store.Principal) []store.InputRequest
	// AccessRequests are the open access requests p may give what is asked for (package api); nil: nothing is said of them.
	AccessRequests func(p store.Principal) []store.AccessRequest
	Now            func() time.Time
}

// Figure is one number over the range, the same over the time just before it, and its course. Nil is no
// data. Seconds is how long outages lasted within the range, all monitors together. Agents is the part of
// Series that agents did, and Failed how many of the jobs' runs failed on a machine.
type Figure struct {
	Value    *float64   `json:"value"`
	Previous *float64   `json:"previous"`
	Seconds  *int64     `json:"seconds,omitempty"`
	Series   []*float64 `json:"series"`
	Agents   []*float64 `json:"agents,omitempty"`
	Failed   *int       `json:"failed,omitempty"`
}

// Figures are the overview's numbers.
type Figures struct {
	Uptime         *Figure `json:"uptime,omitempty"`
	Outages        *Figure `json:"outages,omitempty"`
	ResponseMS     *Figure `json:"response_ms,omitempty"`
	Sessions       *Figure `json:"sessions,omitempty"`
	Commands       *Figure `json:"commands,omitempty"`
	Transfers      *Figure `json:"transfers,omitempty"`
	Jobs           *Figure `json:"jobs,omitempty"`
	SignInFailures *Figure `json:"sign_in_failures,omitempty"`
}

// Monitor is a monitor over the range.
type Monitor struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Status     string   `json:"status"`
	Uptime     *float64 `json:"uptime"`
	ResponseMS *float64 `json:"response_ms"`
	// Since is from when Beacon knows the monitor's states, when that is after the range began.
	Since       *time.Time `json:"since,omitempty"`
	Outages     []Outage   `json:"outages"`
	Maintenance []Span     `json:"maintenance"`
}

// Outage is a time a monitor was down. From can be before the range; To is left out while it lasts.
type Outage struct {
	From   time.Time  `json:"from"`
	To     *time.Time `json:"to,omitempty"`
	Reason string     `json:"reason,omitempty"`
	Alert  string     `json:"alert,omitempty"`
	After  *After     `json:"after,omitempty"`
}

// After is the last deployment before an outage and how long before it.
type After struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Seconds int64  `json:"seconds"`
}

// Span is a time from From to To, which is left out while it lasts.
type Span struct {
	From time.Time  `json:"from"`
	To   *time.Time `json:"to,omitempty"`
}

// Change is a change event.
type Change struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Summary string    `json:"summary"`
	Target  string    `json:"target,omitempty"`
	Source  string    `json:"source"`
}

// The kinds of what needs handling.
const (
	KindCertificate = "certificate"
	KindDomain      = "domain"
	KindMachine     = "machine"
	KindJob         = "job"
	KindRule        = "rule" // a healing rule that cannot run its job, or keeps failing
	KindLocation    = "location"
	KindToken       = "token"
	KindMaintenance = "maintenance"
	KindUnheard     = "unheard" // critical alerts that reach nobody
	KindChannel     = "channel" // a notification channel that fails again and again
	KindInput       = "input"   // a call an agent prepared that waits for a value from the caller
	KindAccess      = "access"  // access someone asks for that the caller may give
)

// JobRefused is the status of a job that did not run at all: its row leads to the saved job, not to a run.
const JobRefused = "refused"

// RuleFailing is the status of a healing rule whose latest runs failed; any other says why it cannot run.
const RuleFailing = "failing"

// LocationExpired is the status of a location whose machine's registered expiry has passed, so that its
// results are refused; without one, it stopped reporting.
const LocationExpired = "expired"

// ChannelRecipients is the status of the Feishu app when it does not reach some recipients in their own chats: the
// row's name is theirs.
const ChannelRecipients = "recipients"

// Attention is something that needs handling: At is when it expires or starts, or when it was last seen.
type Attention struct {
	Kind   string     `json:"kind"`
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Status string     `json:"status,omitempty"`
	At     time.Time  `json:"at"`
	Until  *time.Time `json:"until,omitempty"`
	Days   *int       `json:"days,omitempty"`

	now bool // it is so already, rather than coming
}

// Machines are the machines the caller has, how many of them the last check reached, and how many were
// used in the range, the most used by name.
type Machines struct {
	Total     int          `json:"total"`
	Reachable int          `json:"reachable"`
	Used      int          `json:"used"`
	Top       []MachineUse `json:"top"`
}

// MachineUse is how much a machine was used. A count the caller may not read is left out.
type MachineUse struct {
	Name     string `json:"name"`
	Note     string `json:"note,omitempty"`
	Sessions *int   `json:"sessions,omitempty"`
	Commands *int   `json:"commands,omitempty"`
}

// People are those who did the most.
type People struct {
	Top []PersonUse `json:"top"`
}

// PersonUse is how much a person, an agent (as "person / agent") or a token did.
type PersonUse struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Kind        string `json:"kind"`
	Sessions    *int   `json:"sessions,omitempty"`
	Commands    *int   `json:"commands,omitempty"`
}

// Online is a session open now.
type Online struct {
	ID      string    `json:"id"`
	Machine string    `json:"machine"`
	Actor   string    `json:"actor"`
	Kind    string    `json:"kind"`
	Started time.Time `json:"started"`
}

// Overview is the answer. A part the caller may not read is nil, and its key left out.
type Overview struct {
	From          time.Time         `json:"from"`
	To            time.Time         `json:"to"`
	BucketSeconds int               `json:"bucket_seconds"`
	Figures       Figures           `json:"figures"`
	Monitors      []Monitor         `json:"monitors,omitzero"`
	MonitorsTotal *int              `json:"monitors_total,omitempty"`
	Changes       []Change          `json:"changes,omitzero"`
	Attention     []Attention       `json:"attention,omitzero"`
	Machines      *Machines         `json:"machines,omitempty"`
	People        *People           `json:"people,omitempty"`
	Online        []Online          `json:"online,omitzero"`
	Untrusted     *bridge.Untrusted `json:"untrusted,omitempty"`
}

// span is the range asked for: n buckets of width from from to to, and as many before from.
type span struct {
	from, to time.Time
	days     int
	width    time.Duration
	n        int
}

// before is when the time the range is compared with begins.
func (r span) before() time.Time { return r.from.Add(-time.Duration(r.n) * r.width) }

// slot is the bucket t falls in, counted from before(): below n is the time before the range. What
// happened while the answer was being made falls in the last.
func (r span) slot(t time.Time) int { return min(int(t.Sub(r.before())/r.width), 2*r.n-1) }

// Overview assembles the overview of the last days (1, 7 or 30) for p, who came by via (api or mcp).
func (s *Service) Overview(ctx context.Context, p store.Principal, via string, days int) (Overview, error) {
	n, ok := buckets[days]
	if !ok {
		return Overview{}, fmt.Errorf("%w: days is 1, 7 or 30", bridge.ErrBadInput)
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	r := span{to: now().UTC().Truncate(time.Millisecond), days: days, n: n, width: time.Duration(days) * 24 * time.Hour / time.Duration(n)}
	r.from = r.to.Add(-time.Duration(days) * 24 * time.Hour)
	out := Overview{From: r.from, To: r.to, BucketSeconds: int(r.width.Seconds())}
	who := bridge.ActorOf(p, via)

	var ms []monitor.Monitor // not paused
	watched := s.Monitors != nil && may(p, monitorScopes)
	if watched {
		ms = slices.DeleteFunc(slices.Clone(s.Monitors.Config.Monitors()), func(m monitor.Monitor) bool { return m.Paused })
		if err := s.monitors(ctx, p, r, ms, &out); err != nil {
			return Overview{}, err
		}
	}
	if may(p, statusScopes) {
		if err := s.changes(r, &out); err != nil {
			return Overview{}, err
		}
	}
	views, err := s.use(ctx, p, who, r, &out)
	if err != nil {
		return Overview{}, err
	}
	if out.Figures.SignInFailures, err = s.signIns(ctx, who, r); err != nil {
		return Overview{}, err
	}
	if out.Attention, err = s.attention(ctx, p, who, r.to, ms, watched, views); err != nil {
		return Overview{}, err
	}
	return out, nil
}

// may reports whether p holds any of the scopes, joined with |.
func may(p store.Principal, scopes string) bool {
	return slices.ContainsFunc(strings.Split(scopes, "|"), p.Has)
}

// ---- the monitors

func (s *Service) monitors(ctx context.Context, p store.Principal, r span, ms []monitor.Monitor, out *Overview) error {
	type times struct {
		by map[string][]*float64
		ok bool
	}
	response := make(chan times, 1)
	go func() { // while the rest is read
		ctx, cancel := context.WithTimeout(ctx, metricsTimeout)
		defer cancel()
		by, ok := s.Bridge.ResponseTimes(ctx, r.before(), r.width, 2*r.n)
		response <- times{by, ok}
	}()

	histories, courses := map[string]monitor.History{}, map[string]monitor.UptimeCourse{}
	if e := s.Monitors.Eval; e != nil {
		histories, courses = e.Histories(ms), e.UptimeCourses(ms, r.days, r.from, r.width, r.n)
	}
	uptime := series{r: r, by: make([]mean, 2*r.n)}
	outages := Figure{Series: zeros(r.n), Seconds: new(int64(0))}
	before, reaches, began, lasted := 0.0, false, 0.0, time.Duration(0)
	whole := true // every monitor's changes reach back over the time before the range
	list := make([]Monitor, 0, len(ms))
	first := r.from
	for _, m := range ms {
		h, ok := histories[m.ID]
		if !ok {
			h.Status = monitor.StatusUnknown
		}
		v := Monitor{ID: m.ID, Name: m.Name, Type: m.Type, Status: h.Status, Outages: []Outage{}, Maintenance: []Span{}}
		if v.Name == "" {
			v.Name = m.ID
		}
		c := courses[m.ID] // as the monitor's own page counts it
		if c.Value != nil {
			v.Uptime = percent(*c.Value)
			uptime.value.add(*c.Value)
		}
		if c.Previous != nil {
			uptime.previous.add(*c.Previous)
		}
		for i, share := range c.Slots {
			if share != nil {
				uptime.by[r.n+i].add(*share)
			}
		}
		if len(h.Stretches) > 0 {
			reach := h.Stretches[0].From
			if reach.After(r.from) {
				v.Since = &reach
			}
			reaches = reaches || h.Known.Before(r.from)
			whole = whole && (!reach.After(h.Known) || !reach.After(r.before()))
		}
		for _, x := range h.Outages(r.before()) {
			end := r.to
			if !x.To.IsZero() {
				end = x.To
			}
			if x.From.Before(r.from) {
				if !x.From.Before(r.before()) {
					before++
				}
			} else if !x.From.After(r.to) {
				began++
				*outages.Series[r.slot(x.From)-r.n]++
			}
			if !end.After(r.from) {
				continue
			}
			lasted += end.Sub(later(x.From, r.from))
			v.Outages = append(v.Outages, Outage{From: x.From.UTC(), To: tp(x.To), Reason: x.Reason})
			if x.From.Before(first) {
				first = x.From
			}
		}
		for _, x := range h.Maintenance(r.from) {
			v.Maintenance = append(v.Maintenance, Span{From: x.From.UTC(), To: tp(x.To)})
		}
		list = append(list, v)
	}
	outages.Value = &began
	if reaches && whole {
		outages.Previous = &before
	}
	*outages.Seconds = int64(math.Round(lasted.Seconds()))
	out.Figures.Outages = &outages
	out.Figures.Uptime = uptime.figure(percent)

	speeds := <-response
	speed := series{r: r, by: make([]mean, 2*r.n)}
	for i := range list {
		slots := speeds.by[list[i].ID]
		if !speeds.ok || len(slots) != 2*r.n {
			continue
		}
		var now, then mean
		for j, v := range slots {
			if v == nil {
				continue
			}
			speed.by[j].add(*v)
			if j < r.n {
				then.add(*v)
			} else {
				now.add(*v)
			}
		}
		if v, ok := now.of(); ok {
			list[i].ResponseMS = tenth(v)
			speed.value.add(v)
		}
		if v, ok := then.of(); ok {
			speed.previous.add(v)
		}
	}
	out.Figures.ResponseMS = speed.figure(tenth)

	slices.SortFunc(list, steadiest)
	out.MonitorsTotal = new(len(list))
	out.Monitors = list[:min(len(list), maxMonitors)]
	if !may(p, statusScopes) { // alerts and change events are read with status:read alone
		return nil
	}
	return s.causes(ctx, first, out.Monitors)
}

// steadiest puts the least steady monitor first: down now, then the lowest uptime (none known last), then
// by name.
func steadiest(a, b Monitor) int {
	down := func(m Monitor) int {
		if m.Status == monitor.StatusDown {
			return 0
		}
		return 1
	}
	share := func(m Monitor) float64 {
		if m.Uptime == nil {
			return math.Inf(1)
		}
		return *m.Uptime
	}
	return cmp.Or(cmp.Compare(down(a), down(b)), cmp.Compare(share(a), share(b)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
}

// causes gives each outage its alert and the deployment just before it. first is when the earliest began.
func (s *Service) causes(ctx context.Context, first time.Time, list []Monitor) error {
	if !slices.ContainsFunc(list, func(m Monitor) bool { return len(m.Outages) > 0 }) {
		return nil
	}
	alerts, err := s.Bridge.MonitorAlerts(ctx, first.Add(-alertSlack))
	if err != nil {
		return err
	}
	for i := range list {
		for j := range list[i].Outages {
			o := &list[i].Outages[j]
			for _, a := range alerts[list[i].ID] {
				if a.Began.Sub(o.From).Abs() <= alertSlack {
					o.Alert = a.Group
					break
				}
			}
			if c, ok := s.Bridge.DeploymentBefore(o.From, afterWithin); ok {
				o.After = &After{ID: c.ID, Summary: c.Summary, Seconds: int64(o.From.Sub(c.Time).Seconds())}
			}
		}
	}
	return nil
}

// ---- change events

func (s *Service) changes(r span, out *Overview) error {
	cs, err := s.Bridge.Changes(bridge.ChangeQuery{Since: r.from.Format(time.RFC3339Nano), Limit: maxChanges})
	if err != nil {
		return err
	}
	out.Changes = make([]Change, 0, len(cs))
	for _, c := range slices.Backward(cs) { // the newest were kept; the oldest come first
		out.Changes = append(out.Changes, Change{ID: c.ID, At: c.Time.UTC(), Kind: c.Kind, Summary: c.Summary,
			Target: cmp.Or(c.Service, c.Machine, c.Object), Source: c.Source})
	}
	out.Untrusted = new(bridge.UntrustedFields("changes[].kind", "changes[].summary", "changes[].target", "changes[].source", "monitors[].outages[].after.summary"))
	return nil
}

// ---- machines and people

// uses counts what was done, by machine and by person.
type uses struct{ sessions, commands int }

// use counts the sessions and commands the caller may see, and says who and what machines they were of;
// it returns the machines the caller has.
func (s *Service) use(ctx context.Context, p store.Principal, who bridge.Actor, r span, out *Overview) ([]sshgate.MachineView, error) {
	if s.Gate == nil {
		return nil, nil
	}
	kept, _ := s.Bridge.Kept()
	sessions, commands := may(p, sessionScopes), may(p, commandScopes)
	machines, people, kinds := map[string]*uses{}, map[string]*uses{}, map[string]string{}
	of := func(by map[string]*uses, name string) *uses {
		if by[name] == nil {
			by[name] = &uses{}
		}
		return by[name]
	}
	if sessions {
		counts, agents := make([]int, 2*r.n), make([]int, 2*r.n)
		err := s.Gate.SessionsStartedFor(p, r.before(), r.to.Add(time.Second), func(rec store.SessionRecord) {
			i := r.slot(rec.Started)
			counts[i]++
			kind, _, known := strings.Cut(rec.Principal, ":")
			if isAgent(rec.Agent, kind) {
				agents[i]++
			}
			if i >= r.n {
				of(machines, rec.Machine).sessions++
				of(people, rec.Agent).sessions++
				if known {
					kinds[rec.Agent] = kind
				}
			}
		})
		if err != nil {
			return nil, err
		}
		if out.Figures.Sessions, err = counted(r, counts, kept, func() (bool, error) {
			older, err := s.Gate.SessionsFor(p, sshgate.SessionFilter{To: r.from, Exclude: []string{"exec"}, Limit: 1})
			return len(older) > 0, err
		}); err != nil {
			return nil, err
		}
		out.Figures.Sessions.Agents = course(r, agents)
		live, err := s.Gate.LiveFor(p, maxOnline)
		if err != nil {
			return nil, err
		}
		out.Online = make([]Online, 0, len(live))
		for _, v := range live {
			out.Online = append(out.Online, Online{ID: v.ID, Machine: v.Machine, Actor: v.Agent, Kind: v.Kind, Started: v.Started.UTC()})
		}
	}
	if commands {
		tallies, err := s.Gate.CommandTallies(ctx, p, sshgate.CommandsApart, r.before(), r.to.Add(time.Second), r.width)
		if err != nil {
			return nil, err
		}
		counts, agents := slots(r, tallies)
		for _, t := range tallies {
			if t.Slot >= r.n {
				of(machines, t.Object).commands += t.N
				of(people, t.Actor).commands += t.N
			}
		}
		if out.Figures.Commands, err = counted(r, counts, kept, func() (bool, error) {
			_, older, err := s.Gate.CommandRecords(p, store.RecordFilter{To: r.from, Exclude: sshgate.CommandsApart, Limit: 1})
			return older > 0, err
		}); err != nil {
			return nil, err
		}
		out.Figures.Commands.Agents = course(r, agents)
	}
	if may(p, recordScopes) {
		if err := s.moved(ctx, p, r, kept, out); err != nil {
			return nil, err
		}
	}
	if sessions || commands {
		out.People = &People{Top: s.people(who, people, kinds, sessions, commands)}
	}
	if !may(p, machineScopes) {
		return nil, nil
	}
	all, err := s.Gate.List(sshgate.Actor{Name: who.Name, Via: who.Via, Key: who.Key, Cred: who.Cred}, "")
	if err != nil {
		return nil, err
	}
	// of the list, the caller's own: what they may use, or look after
	views := slices.DeleteFunc(all.Machines, func(v sshgate.MachineView) bool { return !p.Covers(v.Name) && !p.Has("machines:write") })
	m := Machines{Total: len(views), Top: []MachineUse{}}
	for _, v := range views {
		if v.Connectivity != nil && v.Connectivity.Status == sshgate.SSHCheckReady {
			m.Reachable++
		}
		if u := machines[v.Name]; u != nil {
			m.Used++
			m.Top = append(m.Top, MachineUse{Name: v.Name, Note: v.Note, Sessions: given(sessions, u.sessions), Commands: given(commands, u.commands)})
		}
	}
	slices.SortStableFunc(m.Top, func(a, b MachineUse) int {
		return cmp.Or(cmp.Compare(sum(b.Sessions, b.Commands), sum(a.Sessions, a.Commands)), strings.Compare(a.Name, b.Name))
	})
	m.Top = m.Top[:min(len(m.Top), maxTop)]
	out.Machines = &m
	return views, nil
}

// moved counts the file transfers and the runs of jobs the caller may see.
func (s *Service) moved(ctx context.Context, p store.Principal, r span, kept time.Duration, out *Overview) error {
	tallies, err := s.Gate.TransferTallies(ctx, p, r.before(), r.to.Add(time.Second), r.width)
	if err != nil {
		return err
	}
	counts, agents := slots(r, tallies)
	if out.Figures.Transfers, err = counted(r, counts, kept, func() (bool, error) {
		_, older, err := s.Gate.TransferRecords(p, store.RecordFilter{To: r.from, Limit: 1})
		return older > 0, err
	}); err != nil {
		return err
	}
	out.Figures.Transfers.Agents = course(r, agents)

	counts, agents = make([]int, 2*r.n), make([]int, 2*r.n)
	failed := 0
	if err := s.Gate.JobsStartedFor(p, r.before(), r.to.Add(time.Second), func(j store.Job) bool {
		i := r.slot(j.Created)
		counts[i]++
		if kind, _, _ := strings.Cut(j.Principal, ":"); isAgent(j.Actor, kind) {
			agents[i]++
		}
		if i >= r.n && sshgate.JobFailed(j) {
			failed++
		}
		return true
	}); err != nil {
		return err
	}
	if out.Figures.Jobs, err = counted(r, counts, kept, func() (bool, error) {
		older := false
		err := s.Gate.JobsStartedFor(p, time.Time{}, r.before(), func(store.Job) bool {
			older = true
			return false
		})
		return older, err
	}); err != nil {
		return err
	}
	out.Figures.Jobs.Agents, out.Figures.Jobs.Failed = course(r, agents), &failed
	return nil
}

// isAgent reports whether who did something is an agent: by the kind of its principal, where that is
// known, or by its name, "person / agent".
func isAgent(name, kind string) bool { return kind == "agent" || strings.Contains(name, " / ") }

// people are those who did the most, with the names their accounts show where the caller may read them:
// an administrator everyone's, a person their own.
func (s *Service) people(who bridge.Actor, by map[string]*uses, kinds map[string]string, sessions, commands bool) []PersonUse {
	top := make([]PersonUse, 0, len(by))
	for name, u := range by {
		top = append(top, PersonUse{Name: name, Sessions: given(sessions, u.sessions), Commands: given(commands, u.commands)})
	}
	slices.SortFunc(top, func(a, b PersonUse) int {
		return cmp.Or(cmp.Compare(sum(b.Sessions, b.Commands), sum(a.Sessions, a.Commands)), strings.Compare(a.Name, b.Name))
	})
	top = top[:min(len(top), maxTop)]
	for i := range top {
		t := &top[i]
		_, isAccount := s.Store.Account(t.Name)
		switch kind := kinds[t.Name]; {
		case isAgent(t.Name, kind):
			t.Kind = "agent"
		case kind == "token" || kind == "" && !isAccount && s.isToken(t.Name):
			t.Kind = "token"
		default:
			t.Kind = "person"
			if u, err := s.Bridge.User(who, t.Name); err == nil {
				t.DisplayName = u.DisplayName
			}
		}
	}
	return top
}

func (s *Service) isToken(name string) bool {
	return slices.ContainsFunc(s.Store.Tokens(), func(t store.Token) bool { return t.Name == name })
}

// ---- sign-ins

// signIns counts the sign-ins that failed, nil for a caller who reads no sign-in log.
func (s *Service) signIns(ctx context.Context, who bridge.Actor, r span) (*Figure, error) {
	tallies, err := s.Bridge.FailedSignIns(ctx, who, r.before(), r.to.Add(time.Second), r.width)
	if errors.Is(err, bridge.ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, kept := s.Bridge.Kept()
	counts, _ := slots(r, tallies)
	return counted(r, counts, kept, func() (bool, error) {
		_, older, err := s.Bridge.SignIns(who, store.SignInFilter{To: r.from, Limit: 1})
		return older > 0, err
	})
}

// ---- numbers

// mean is an average being made.
type mean struct {
	sum float64
	n   int
}

func (m *mean) add(v float64) { m.sum, m.n = m.sum+v, m.n+1 }

func (m mean) of() (float64, bool) {
	if m.n == 0 {
		return 0, false
	}
	return m.sum / float64(m.n), true
}

// series is a figure that is an average over the monitors, over the range, the time before it and in each
// bucket of both.
type series struct {
	r               span
	value, previous mean
	by              []mean
}

func (s series) figure(round func(float64) *float64) *Figure {
	of := func(m mean) *float64 {
		if v, ok := m.of(); ok {
			return round(v)
		}
		return nil
	}
	f := &Figure{Value: of(s.value), Previous: of(s.previous), Series: make([]*float64, s.r.n)}
	for i := range f.Series {
		f.Series[i] = of(s.by[s.r.n+i])
	}
	return f
}

// percent is a share as a percentage, precise enough to be shown as the monitors' page shows the share.
func percent(share float64) *float64 { return new(math.Round(share*1e8) / 1e6) }

// tenth keeps one decimal.
func tenth(v float64) *float64 { return new(math.Round(v*10) / 10) }

func zeros(n int) []*float64 {
	out := make([]*float64, n)
	for i := range out {
		out[i] = new(0.0)
	}
	return out
}

// slots adds the tallies up by bucket, those of the time before the range first: all, and the agents'.
func slots(r span, tallies []events.Tally) (all, agents []int) {
	all, agents = make([]int, 2*r.n), make([]int, 2*r.n)
	for i := range tallies {
		t := &tallies[i]
		t.Slot = min(t.Slot, 2*r.n-1) // what came while the answer was being made
		all[t.Slot] += t.N
		if isAgent(t.Actor, "") {
			agents[t.Slot] += t.N
		}
	}
	return all, agents
}

// course is the range's part of counts, without the time before it.
func course(r span, counts []int) []*float64 {
	out := zeros(r.n)
	for i := range out {
		*out[i] = float64(counts[r.n+i])
	}
	return out
}

// counted is a figure that counts records kept for kept. The time before the range has no number when
// they are not kept that long, or when none is that old (older): nothing was recorded then.
func counted(r span, counts []int, kept time.Duration, older func() (bool, error)) (*Figure, error) {
	f := &Figure{Value: new(0.0), Series: course(r, counts)}
	then := 0
	for i, n := range counts {
		if i < r.n {
			then += n
		} else {
			*f.Value += float64(n)
		}
	}
	if kept > 0 && kept < r.to.Sub(r.before()) {
		return f, nil
	}
	if then == 0 {
		if any, err := older(); err != nil || !any {
			return f, err
		}
	}
	f.Previous = new(float64(then))
	return f, nil
}

func given(may bool, n int) *int {
	if !may {
		return nil
	}
	return &n
}

func sum(ns ...*int) int {
	out := 0
	for _, n := range ns {
		if n != nil {
			out += *n
		}
	}
	return out
}

func tp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return new(t.UTC())
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
