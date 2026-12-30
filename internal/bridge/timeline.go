package bridge

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// The timeline: what happened, in time order, for any window, from every record Beacon keeps. Alert
// groups and what was done about them (how people were told, acknowledgements, notes, silences, agents
// woken and their runs), changes, monitors' changes of state, sessions on machines and in pods, each
// command and SQL statement, each file moved, each request to a Kubernetes cluster, each use of the
// vault, sign-ins and every other change on the audit log. It is narrowed by machine, cluster, database, actor,
// agent run, alert (that alert's window, machines and services) and kind, and read in pages with a
// cursor. Each event says who did what, how, for which agent run and why, on what, and carries the ids
// to read more: the session (its replay), the command record (its output), the file transfer (its diff)
// and the audit entry.
//
// An alert's own timeline (get_alert, the alert's page) is a view of it: the alert's window, the kinds it
// always showed, and of the changes and sessions in that window only those that belong to the alert
// (changesAround and relatedSessionRecords), so that one that fires for weeks does not gather everything done
// meanwhile. Whoever wants all of a period asks for its window. A reader sees of it what the records' own
// routes show them: session_audit.go and the session and record filters.

// Timeline is an alert group's story in time order: when it started and how people were told, what
// people and agents did, which agents were woken, its monitors' changes of state, and the changes and
// sessions that belong to it, from before it started. Heartbeats are there when its labels name
// a heartbeat, as in the evidence. Next is the cursor of the events after these, when there are more.
type Timeline struct {
	Alert      AlertBrief      `json:"alert"`
	Window     Window          `json:"window"`
	Untrusted  Untrusted       `json:"untrusted"`
	Heartbeats []HeartbeatView `json:"heartbeats,omitempty"`
	Events     []Event         `json:"events"`
	Next       string          `json:"next,omitempty"`
}

// TimelineKinds are the kinds a timeline can be narrowed to.
var TimelineKinds = []string{KindAlert, KindMonitor, KindChange, KindSession, KindCommand, KindFile, KindSQL, KindKube, KindSecret,
	KindSignIn, KindConfig, KindNote}

// alertKinds are what an alert's own timeline shows.
var alertKinds = []string{KindAlert, KindNote, KindChange, KindSession, KindCommand, KindMonitor}

// Limits of a timeline.
const (
	DefaultTimelineWindow = time.Hour
	DefaultTimelineLimit  = 100
	MaxTimelineLimit      = 1000
	alertTimelinePage     = 300 // the events of an alert's timeline get_alert returns at once
	allEvents             = math.MaxInt32
)

// TimelineQuery chooses a timeline: a window (From and To; the last hour by default, at most seven
// days), machines, a cluster or a database Beacon keeps the login of, an actor (a person, matching their agents too, "person / agent", or a
// token), an agent run, an alert group (its window, unless From and To say otherwise, opening Before its
// start; its machines and services) and kinds; Cursor continues from a page before; Limit is how many
// events a page holds (100 by default, at most 1000). After reads instead what was recorded since a time or
// since the last answer (timeline_after.go), without a window, an alert or a cursor.
type TimelineQuery struct {
	From, To time.Time
	Machines []string
	Cluster  string
	Database string
	Actor    string
	Run      string
	Alert    string
	Before   string
	Kinds    []string
	Cursor   string
	After    string
	Limit    int
}

// TimelinePage is a page of a timeline: its window, the alert it is about, the kinds it shows, its
// events in time order and, when there are more, the cursor that continues it. Read by After, its events are
// in the order Beacon recorded them, Resume is what After takes next time, and More says that there is more
// to read now.
type TimelinePage struct {
	Window    Window      `json:"window"`
	Alert     *AlertBrief `json:"alert,omitempty"`
	Kinds     []string    `json:"kinds"`
	Untrusted Untrusted   `json:"untrusted"`
	Events    []Event     `json:"events"`
	Next      string      `json:"next,omitempty"`
	Resume    string      `json:"resume,omitempty"`
	More      bool        `json:"more,omitempty"`
}

// ---- cursors

func (e Event) cursor() string {
	s := strconv.FormatInt(e.At.UnixNano(), 10) + "." + strconv.Itoa(e.rank) + "." + e.key
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func parseCursor(s string) (cursor, error) {
	if s == "" {
		return cursor{}, nil
	}
	bad := fmt.Errorf("%w: cursor is the next of the page before, as it was given", ErrBadInput)
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, bad
	}
	parts := strings.SplitN(string(b), ".", 3)
	if len(parts) != 3 {
		return cursor{}, bad
	}
	ns, err1 := strconv.ParseInt(parts[0], 10, 64)
	rank, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return cursor{}, bad
	}
	return cursor{set: true, at: time.Unix(0, ns).UTC(), rank: rank, key: parts[2]}, nil
}

// after reports whether e comes after the cursor.
func (c cursor) after(e Event) bool {
	if !c.set {
		return true
	}
	return less(Event{At: c.at, rank: c.rank, key: c.key}, e)
}

// ---- the scope of a query

// keep reports whether an event's actor and run are those asked for.
func (s *scope) keep(e Event) bool {
	return (s.actor == "" || store.RanBy(e.By, s.actor)) && (s.run == "" || e.Run == s.run)
}

// TimelineRecords reads a page of the timeline q chooses, as p may see it.
func (b *Bridge) TimelineRecords(ctx context.Context, p store.Principal, q TimelineQuery) (TimelinePage, error) {
	s, err := b.scope(&p, q)
	if err != nil {
		return TimelinePage{}, err
	}
	if s.group != nil && !s.status {
		return TimelinePage{}, fmt.Errorf("%w: an alert's timeline needs status:read%s", ErrForbidden, p.RequestHint())
	}
	return b.page(ctx, s, q.Cursor)
}

// TimelineTrusted reads a page of the timeline q chooses with nothing hidden, for the command line and
// tests.
func (b *Bridge) TimelineTrusted(ctx context.Context, q TimelineQuery) (TimelinePage, error) {
	s, err := b.scope(nil, q)
	if err != nil {
		return TimelinePage{}, err
	}
	return b.page(ctx, s, q.Cursor)
}

func (b *Bridge) page(ctx context.Context, s *scope, from string) (TimelinePage, error) {
	if s.follow != nil {
		return b.pageAfter(ctx, s)
	}
	c, err := parseCursor(from)
	if err != nil {
		return TimelinePage{}, err
	}
	evs, next := b.collect(ctx, s, c)
	out := TimelinePage{Window: Window{From: s.from, To: s.to}, Kinds: s.kindList(), Events: evs, Next: next,
		Untrusted: timelineUntrusted("alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels")}
	if s.group != nil {
		brief := b.brief(s.p.Lang, s.group)
		out.Alert = &brief
	}
	return out, nil
}

func (s *scope) kindList() []string {
	out := []string{}
	for _, k := range TimelineKinds {
		if s.kinds[k] {
			out = append(out, k)
		}
	}
	return out
}

// scope resolves q for p (nil: nothing hidden).
func (b *Bridge) scope(p *store.Principal, q TimelineQuery) (*scope, error) {
	return b.scopeOf(p, q, nil)
}

// scopeOf is scope for the alert group g as read already (nil: read q.Alert).
func (b *Bridge) scopeOf(p *store.Principal, q TimelineQuery, read *store.Group) (*scope, error) {
	s := &scope{trusted: p == nil, actor: strings.TrimSpace(q.Actor), cluster: strings.TrimSpace(q.Cluster), database: strings.TrimSpace(q.Database),
		kinds: map[string]bool{}, limit: q.Limit}
	if s.cluster != "" && s.database != "" {
		return nil, fmt.Errorf("%w: give a cluster or a database, not both", ErrBadInput)
	}
	switch {
	case s.limit == 0:
		s.limit = DefaultTimelineLimit
	case s.limit < 0 || s.limit > MaxTimelineLimit && s.limit != allEvents:
		return nil, fmt.Errorf("%w: limit is 1 to %d", ErrBadInput, MaxTimelineLimit)
	}
	for _, k := range q.Kinds {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if !slices.Contains(TimelineKinds, k) {
			return nil, fmt.Errorf("%w: kinds are %s", ErrBadInput, strings.Join(TimelineKinds, ", "))
		}
		s.kinds[k] = true
	}
	if len(s.kinds) == 0 {
		for _, k := range TimelineKinds {
			s.kinds[k] = true
		}
	}
	if run := strings.TrimSpace(q.Run); run != "" {
		if !store.ValidRun(run) {
			return nil, fmt.Errorf("%w: run is ALERT/DELIVERY, or one id of letters, digits, dashes, underscores and dots", ErrBadInput)
		}
		s.run = run
	}
	for _, m := range q.Machines {
		if m = strings.TrimSpace(m); m != "" {
			if s.only == nil {
				s.only = map[string]bool{}
			}
			s.only[m] = true
		}
	}
	explicit := !q.From.IsZero() || !q.To.IsZero()
	if after := strings.TrimSpace(q.After); after != "" {
		if explicit || q.Alert != "" || q.Before != "" || q.Cursor != "" {
			return nil, fmt.Errorf("%w: after goes without from, to, alert, before and cursor", ErrBadInput)
		}
		if err := b.readFrom(s, after); err != nil {
			return nil, err
		}
	} else if q.Alert != "" {
		d, err := parseBefore(q.Before)
		if err != nil {
			return nil, err
		}
		g, ok := store.Group{}, read != nil
		if read != nil {
			g = *read
		} else {
			g, ok = b.d.Store.Group(q.Alert)
		}
		if !ok {
			return nil, ErrNotFound
		}
		s.group, s.machines = &g, b.machines(&g)
		s.window = b.window(&g, d)
		s.from, s.to = s.window.From, s.window.To
	} else if alert, _, ok := strings.Cut(s.run, "/"); ok && !explicit {
		if g, found := b.d.Store.Group(alert); found { // a hook's run: its alert's window
			w := b.window(&g, defaultBefore)
			s.from, s.to = w.From, w.To
			if s.to.Sub(s.from) > MaxTimelineWindow {
				s.from = s.to.Add(-MaxTimelineWindow)
			}
		}
	}
	if s.follow == nil && (explicit || s.from.IsZero()) {
		to := q.To
		if to.IsZero() {
			to = b.now()
		}
		from := q.From
		if from.IsZero() {
			from = to.Add(-DefaultTimelineWindow)
		}
		switch {
		case !to.After(from):
			return nil, fmt.Errorf("%w: to is after from", ErrBadInput)
		case to.Sub(from) > MaxTimelineWindow:
			return nil, fmt.Errorf("%w: a timeline's window is at most 7 days (168h)", ErrBadInput)
		}
		s.from, s.to = from.UTC(), to.UTC()
	}
	b.readAs(s, p)
	return s, nil
}

// collect gathers the events after c from every source, in order, and cuts them to the scope's limit;
// next continues after the last one kept, when there are more.
func (b *Bridge) collect(ctx context.Context, s *scope, c cursor) ([]Event, string) {
	n := s.limit
	if n < allEvents {
		n++ // one more, to tell that there are more
	}
	var all []Event
	add := func(evs []Event) {
		for _, e := range evs {
			if !e.At.IsZero() && c.after(e) && s.wants(e.Kind) {
				all = append(all, e)
			}
		}
	}
	if s.status {
		add(b.groupEvents(ctx, s))
		add(b.changeEvents(s, c))
		add(b.monitorEvents(s))
	}
	add(b.sessionEvents(ctx, s, c, n))
	add(b.commandEvents(s, c, n))
	add(b.fileEvents(s, c, n))
	if s.status {
		add(b.auditEvents(s, c, n))
	}
	add(b.signInEvents(s, c, n))
	sort.SliceStable(all, func(i, j int) bool { return less(all[i], all[j]) })
	next := ""
	if s.limit < allEvents && len(all) > s.limit {
		all = all[:s.limit]
		next = all[len(all)-1].cursor()
	}
	for i := range all {
		all[i].Summary = summary(all[i])
	}
	if all == nil {
		all = []Event{}
	}
	return all, next
}

// ---- alert groups

// groupEvents are the alert groups' own events: the alert's, in an alert's timeline, with its changes,
// sessions, commands and heartbeats as they were always told; every group's in the window otherwise.
func (b *Bridge) groupEvents(ctx context.Context, s *scope) []Event {
	if s.group != nil {
		return b.alertEvents(ctx, s)
	}
	if s.target() != "" {
		return nil
	}
	var out []Event
	filter := s.machineFilter()
	for _, g := range b.d.Store.Groups() {
		if g.StartsAt.After(s.to) || !g.Firing() && !g.ResolvedAt.IsZero() && g.ResolvedAt.Before(s.from) {
			continue
		}
		if filter != nil && !slices.ContainsFunc(b.machines(&g), func(m string) bool { return filter[m] }) {
			continue
		}
		title := cleanLine(b.titleIn(s.p.Lang, &g))
		for _, e := range b.ownEvents(&g, Window{From: s.from, To: s.to}) {
			at := e.At
			if s.follow != nil {
				at = e.learned()
			}
			if at.Before(s.from) || at.After(s.to) || !s.keep(e) {
				continue
			}
			e.Alert, e.Target, e.key = g.ID, title, g.ID+"/"+e.key
			out = append(out, e)
		}
	}
	return out
}

// alertEvents is an alert's own timeline: its events, the changes that concern it or may explain it, the
// sessions on its machines and of the work on it elsewhere, with their commands, and its heartbeats, as the
// alert's timeline always told them; and, unless it is that view alone, the other records on its machines.
func (b *Bridge) alertEvents(ctx context.Context, s *scope) []Event {
	g, w := s.group, s.window
	var out []Event
	for _, e := range b.ownEvents(g, w) {
		if s.keep(e) {
			out = append(out, e)
		}
	}
	machines := s.machines
	for i, c := range b.changesAround(g, w, machines) {
		e := Event{At: c.Time, Kind: "change", By: c.Source, Type: c.Kind, Text: c.Summary, Service: c.Service, Machine: c.Machine, ID: c.ID,
			URL: c.URL, Related: c.Related, Phase: c.Phase, rank: rankChange, key: fmt.Sprintf("%06d", i)}
		if s.keep(e) && (s.only == nil || s.only[c.Machine]) {
			out = append(out, e)
		}
	}
	ss := b.sessions(g, w, machines, s.access)
	if s.access == nil || s.access.Details() {
		b.withCommands(ss)
	}
	for i, v := range ss {
		if s.only != nil && !s.only[v.Machine] {
			continue
		}
		r, _ := b.d.Store.Session(v.ID)
		if r.Job != "" && slices.ContainsFunc(g.Agents, func(c store.AgentCall) bool { return c.Job == r.Job }) {
			continue // the run says it, and leads to it
		}
		e := Event{At: v.Started, Kind: "session", By: v.Agent, Via: v.Via, Type: v.Kind, Machine: v.Machine, Text: v.Command, ID: v.ID,
			Exit: v.Exit, URL: v.Page, Related: v.Related, Phase: v.Phase, Session: v.ID, Replay: v.Page, Run: r.Run, Reason: r.Reason,
			rank: rankSession, key: fmt.Sprintf("%06d", i)}
		e.Command, _ = b.commandOf(r)
		if s.keep(e) {
			out = append(out, e)
		}
		seqs := b.commandSeqs(r, v.ShellCommands)
		for j, c := range v.ShellCommands {
			ce := Event{At: c.Started, Kind: "command", By: v.Agent, Via: v.Via, Type: v.Kind, Machine: v.Machine, Text: c.Command, ID: v.ID,
				Exit: c.Exit, URL: v.Page, Related: v.Related, Phase: phase(g, c.Started), Session: v.ID, Command: seqs[j], Run: r.Run, Reason: r.Reason,
				rank: rankSession, key: fmt.Sprintf("%06d/%06d", i, j)}
			if v.Page != "" {
				off := c.Offset
				ce.Replay, ce.Offset = b.replay(s, v.ID, c.Offset), &off
			}
			if s.keep(ce) {
				out = append(out, ce)
			}
		}
	}
	if s.only == nil {
		for _, e := range b.screenshotEvents(b.groupServices(g), w) {
			e.Phase = phase(g, e.At)
			if s.keep(e) {
				out = append(out, e)
			}
		}
	}
	for i, h := range b.heartbeats(ctx, g, w) {
		if h.LastSuccess != nil { // even when it is before the window: it is when the story began
			e := Event{At: *h.LastSuccess, Kind: "heartbeat", ID: h.Name, Machine: h.Machine, Text: h.Description, Phase: phase(g, *h.LastSuccess),
				rank: rankHeartbeat, key: fmt.Sprintf("%06d", i)}
			if s.only == nil && s.keep(e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// commandOf is the command record of a session that ran one command, and its offset.
func (b *Bridge) commandOf(r store.SessionRecord) (uint64, float64) {
	if r.ID == "" || r.Kind != "exec" {
		return 0, 0
	}
	recs, _, err := b.d.Store.CommandRecordsOn(store.RecordFilter{Session: r.ID, Limit: 1}, nil)
	if err != nil || len(recs) == 0 {
		return 0, 0
	}
	return recs[0].Seq, recs[0].Offset
}

// commandSeqs are the command records of a shell's commands, as the transcript lists them: the record
// that starts where each does, or 0.
func (b *Bridge) commandSeqs(r store.SessionRecord, cs []ShellCommand) []uint64 {
	out := make([]uint64, len(cs))
	if r.ID == "" || len(cs) == 0 {
		return out
	}
	recs, _, err := b.d.Store.CommandRecordsOn(store.RecordFilter{Session: r.ID, Limit: 1000}, nil)
	if err != nil {
		return out
	}
	for i, c := range cs {
		for _, rec := range recs {
			if math.Abs(rec.Offset-c.Offset) < 0.002 {
				out[i] = rec.Seq
				break
			}
		}
	}
	return out
}

// ---- changes and monitors

// changeEvents are the change events in the window, on the machines asked for when some are; an
// alert's are among its own events.
func (b *Bridge) changeEvents(s *scope, c cursor) []Event {
	if s.group != nil || s.target() != "" || s.run != "" {
		return nil
	}
	from := s.from
	if c.set && c.at.After(from) {
		from = c.at
	}
	filter := store.ChangeFilter{From: from, To: s.to, Limit: 10000}
	if s.follow != nil { // by when they were received: a sender tells of them later
		filter.From, filter.To = from.Add(-MaxTimelineWindow), time.Time{}
		filter.Keep = func(ch store.Change) bool { return !ch.Received.Before(s.from) && !ch.Received.After(s.to) }
	}
	var out []Event
	for _, ch := range b.d.Store.Changes(filter) {
		if s.only != nil && !s.only[ch.Machine] {
			continue
		}
		e := Event{At: ch.Time, Kind: "change", By: ch.Source, Type: ch.Kind, Text: ch.Summary, Service: ch.Service, Machine: ch.Machine, ID: ch.ID,
			URL: ch.URL, rank: rankChange, key: ch.ID, noted: ch.Received}
		if s.keep(e) {
			out = append(out, e)
		}
	}
	return out
}

// MonitorChange is a monitor's change of state, for the timeline (Deps.MonitorEvents): Name is the
// monitor's, Names what Locations are called (the probe locations' public names, or a group's monitors'
// names), in the same order; Seq is the order it was recorded in among every monitor's changes. Groups
// are the group monitors it is in: its own, then the group that one is in, and so on.
type MonitorChange struct {
	At        time.Time
	Seq       uint64
	Monitor   string
	Name      string
	Status    string
	Previous  string
	Reason    string
	Facts     monitor.Facts
	Locations []string
	Names     []string
	Groups    []string
}

// monitorEvents are the monitors' changes of state in the window: not on any machine, so left out when
// the timeline is narrowed to some; an alert's are its own monitors', and a group's members' with the
// group each is in (MemberOf), in the phase of its story each falls in.
func (b *Bridge) monitorEvents(s *scope) []Event {
	if s.only != nil || s.target() != "" || s.actor != "" || s.run != "" {
		return nil
	}
	var mine []string // the alert's monitors; nil for every monitor
	if s.group != nil {
		if mine = labelValues(s.group, "monitor"); len(mine) == 0 {
			return nil
		}
	}
	var changes []MonitorChange
	if b.d.MonitorEvents != nil {
		changes = b.d.MonitorEvents(s.from, s.to)
	}
	var out []Event
	for i, m := range changes { // the newest first
		member := mine != nil && !slices.Contains(mine, m.Monitor)
		if m.At.Before(s.from) || m.At.After(s.to) || member && !slices.ContainsFunc(m.Groups, func(g string) bool { return slices.Contains(mine, g) }) {
			continue
		}
		text := cleanLine(m.Reason)
		facts := monitor.Facts{Seen: cleanLine(m.Facts.Seen), Expected: cleanLine(m.Facts.Expected)}
		if words := monitor.Why(i18n.EN, m.Reason, facts); words != monitor.ReasonWords(i18n.EN, m.Reason) {
			text += ": " + words
		}
		if len(m.Locations) > 0 {
			text = strings.TrimSpace(text + " (" + cleanLine(strings.Join(m.Locations, ", ")) + ")")
		}
		e := Event{At: m.At, Kind: "monitor", Target: cleanLine(m.Monitor), TargetName: cleanLine(m.Name), Result: m.Status, Type: m.Previous,
			Text: text, FailureReason: cleanLine(m.Reason), Facts: facts, rank: rankMonitor, key: fmt.Sprintf("%s/%s/%06d", seqKey(m.Seq), m.Monitor, len(changes)-i)}
		for _, l := range m.Locations {
			e.Locations = append(e.Locations, cleanLine(l))
		}
		for _, n := range m.Names {
			e.LocationNames = append(e.LocationNames, cleanLine(n))
		}
		if s.group != nil {
			e.Phase = phase(s.group, m.At)
		}
		if member {
			e.MemberOf = cleanLine(m.Groups[0])
		}
		out = append(out, e)
	}
	if s.group != nil {
		return out // its screenshots are among its own events
	}
	return append(out, b.screenshotEvents(nil, Window{From: s.from, To: s.to})...)
}

// screenshotEvents are the screenshots of the monitors (every monitor's for nil) taken within w: Text
// says from where and, of a failed check, why (edge-1: http_status 503), and the same in parts for
// whoever says it in words (Location, LocationName, FailureReason, HTTPStatus).
func (b *Bridge) screenshotEvents(monitors []string, w Window) []Event {
	var out []Event
	cat := b.d.Catalog()
	for _, v := range b.screenshotsIn(monitors, w) {
		text := v.Location
		e := Event{At: v.At, Kind: "screenshot", Target: cleanLine(v.Monitor), Service: cleanLine(v.Monitor), Type: v.Kind, URL: v.URL,
			Location: cleanLine(v.Location), HTTPStatus: v.HTTPStatus, rank: rankMonitor, key: "shot/" + v.Monitor + "/" + v.Location + "/" + v.Kind}
		if l, ok := cat.Location(v.Location); ok {
			e.LocationName = cleanLine(l.Name)
		}
		if v.Kind == store.ScreenshotFailure {
			e.FailureReason = v.Reason
			text += ": " + v.Reason
			if v.HTTPStatus > 0 {
				text += " " + strconv.Itoa(v.HTTPStatus)
			}
		}
		e.Text = cleanLine(text)
		out = append(out, e)
	}
	return out
}

// ---- sessions and the records of the SSH channel

// sessionEvents are the sessions that started in the window, as the reader may see them; an alert's are
// among its own events.
func (b *Bridge) sessionEvents(ctx context.Context, s *scope, c cursor, n int) []Event {
	if s.group != nil {
		return nil
	}
	from := s.from
	if c.set && c.at.After(from) {
		from = c.at
	}
	return b.eventsOfSessions(s, b.sessionsApart(ctx, s, from, n+1, s.sessionFilter()), nil)
}

// sessionsApart are the sessions started from from on that are a line of their own, oldest first: n at
// least when there are as many. When commands are read as well, those that tell of the sessions left out
// count among the n, as they are on the same page.
func (b *Bridge) sessionsApart(ctx context.Context, s *scope, from time.Time, n int, keep func(store.SessionRecord) bool) []store.SessionRecord {
	var out []store.SessionRecord
	seen := map[string]bool{}
	for limit := n; ; limit *= 2 {
		rs := b.d.Store.SessionsStarted(from, s.to, limit, func(r store.SessionRecord) bool { return !seen[r.ID] && keep(r) })
		told := b.toldElsewhere(ctx, s, rs)
		for _, r := range rs {
			seen[r.ID] = true
			if !told[r.ID] {
				out = append(out, r)
			}
		}
		if len(rs) < limit || len(out) >= n || s.wants(KindCommand) && s.wants(KindFile) || ctx.Err() != nil {
			return out
		}
		from = rs[limit-1].Started
	}
}

// ---- an alert's own timeline

// TimelineFor applies the authenticated principal's machine and session scopes to related sessions.
func (b *Bridge) TimelineFor(ctx context.Context, p store.Principal, id, before string) (Timeline, error) {
	return b.AlertTimelineFor(ctx, p, id, before, "", allEvents)
}

// Timeline returns the alert group id's timeline, over the window of its evidence.
func (b *Bridge) Timeline(ctx context.Context, id, before string) (Timeline, error) {
	return b.alertTimeline(ctx, nil, id, before, "", allEvents)
}

// AlertTimelineFor is a page of the alert group id's own timeline for p: limit events after cursor.
func (b *Bridge) AlertTimelineFor(ctx context.Context, p store.Principal, id, before, cursor string, limit int) (Timeline, error) {
	return b.alertTimeline(ctx, &p, id, before, cursor, limit)
}

func (b *Bridge) alertTimeline(ctx context.Context, p *store.Principal, id, before, from string, limit int) (Timeline, error) {
	if _, err := parseBefore(before); err != nil {
		return Timeline{}, err
	}
	g, ok := b.d.Store.Group(id)
	if !ok {
		return Timeline{}, ErrNotFound
	}
	return b.alertTimelineOf(ctx, p, &g, before, from, limit)
}

// alertTimelineOf is a page of g's own timeline, as read already.
func (b *Bridge) alertTimelineOf(ctx context.Context, p *store.Principal, g *store.Group, before, from string, limit int) (Timeline, error) {
	s, err := b.scopeOf(p, TimelineQuery{Alert: g.ID, Before: before, Kinds: alertKinds, Limit: limit}, g)
	if err != nil {
		return Timeline{}, err
	}
	s.alertExact = true
	if p != nil {
		s.status = true // the alert's own: the caller checked its scope
	}
	c, err := parseCursor(from)
	if err != nil {
		return Timeline{}, err
	}
	evs, next := b.collect(ctx, s, c)
	return Timeline{Alert: b.brief(s.p.Lang, g), Window: s.window, Heartbeats: b.heartbeats(ctx, g, s.window), Events: evs, Next: next,
		Untrusted: timelineUntrusted("alert.title", "alert.description", "alert.annotations", "alert.service", "alert.services", "alert.labels",
			"heartbeats[].description", "heartbeats[].error")}, nil
}
