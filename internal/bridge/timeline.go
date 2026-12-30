package bridge

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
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

// Event is one entry of a timeline. Kind is started, severity_raised (From the severity before, Result the one
// it took), alert_added (another alert began to fire in the group: Text which), notified, buzzed, pushover, notification, acknowledged, note,
// silenced, silence_ended, agent, agent_run, job (a saved job run for the alert), change, session, command (one run at a shell's prompt, or one
// command record), heartbeat (its last success), probe_now, resolved, monitor (a monitor's change of state:
// Result the state it took, Type the one it left, Text why and where, and the same in parts in TargetName,
// FailureReason, Locations and LocationNames), screenshot (what a location's browser saw of a monitor's
// page: Type failure or success, Text the location and why it failed, and the same in parts in Location,
// LocationName, FailureReason and HTTPStatus, URL its image),
// sql (a statement sent to a database), file (a file moved, made, renamed or removed), kube (a request to a
// cluster), secret (a use of the vault), sign_in or config (any other change on the audit log); the other
// fields say what each needs. URL is a change's link, or the signed link to a session's page, where people
// replay it. Phase, on changes, sessions, commands, heartbeats, screenshots and its monitors' changes of
// state in an alert's timeline, says whether the event came before the group started, while it fired or
// after it resolved.
//
// Run and Reason are the agent run the actor said it acted for and why, as given. Target is what the event
// touched when that is not a machine: a cluster, a monitor, an alert group, a vault item, a setting.
// Summary says the event in one line. Alert, Session, Command, Transfer and Audit are the ids to read more:
// the alert group, the session, the command record (its output: GET /api/v1/commands/{seq}/output), the
// file transfer (its diff: GET /api/v1/file-transfers/{id}/diff) and the audit entry's sequence. Replay
// is where a session, or a command in it, is replayed.
//
// Cluster is the Kubernetes cluster a request, a session in a pod or a command there was on, and Page
// the console's page of what it touched there: the object a request named (a pod's logs for its logs),
// the kind it listed, the pod of a session, or the cluster itself.
type Event struct {
	At      time.Time                `json:"at"`
	Kind    string                   `json:"kind"`
	By      string                   `json:"by,omitempty"`   // a person, a token, a hook, a change's source
	Via     string                   `json:"via,omitempty"`  // how: feishu, pushover, api, mcp, ssh; the channel people were told on
	Text    string                   `json:"text,omitempty"` // a note, a comment, a change's summary, a command, why a call failed, a heartbeat's description
	Type    string                   `json:"type,omitempty"` // a change's kind, a session's kind, a hook's kind
	From    string                   `json:"from,omitempty"` // an acknowledgement that took the alert over: whose it replaced
	Machine string                   `json:"machine,omitempty"`
	Service string                   `json:"service,omitempty"`
	ID      string                   `json:"id,omitempty"` // the session (of a command too), change, silence or hook delivery; the heartbeat's name
	Until   *time.Time               `json:"until,omitempty"`
	Event   string                   `json:"event,omitempty"`  // notification or agent call phase, or emergency cancellation
	Result  string                   `json:"result,omitempty"` // provider result or reported execution phase
	Exit    *int                     `json:"exit,omitempty"`   // a session, command or programme exit status
	URL     string                   `json:"url,omitempty"`
	Related string                   `json:"related,omitempty"` // why a change or session is listed: service, machine or agent
	Phase   string                   `json:"phase,omitempty"`   // before, during or after
	Probes  []store.ProbeObservation `json:"probes,omitempty"`  // on-demand observations, including missing results

	Run      string   `json:"run,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Target   string   `json:"target,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Alert    string   `json:"alert,omitempty"`
	Session  string   `json:"session,omitempty"`
	Command  uint64   `json:"command,omitempty"`
	Transfer uint64   `json:"transfer,omitempty"`
	Audit    uint64   `json:"audit,omitempty"`
	Replay   string   `json:"replay,omitempty"`
	Offset   *float64 `json:"offset,omitempty"` // where a command starts in its session's recording, in seconds
	Diff     bool     `json:"diff,omitempty"`   // a file transfer has a diff to read
	Cluster  string   `json:"cluster,omitempty"`
	Page     string   `json:"page,omitempty"`

	// A screenshot's check, in parts: the probe location (its id, and its public name), why the check
	// failed (the probe's reason, such as body) and the page's HTTP status.
	Location      string `json:"location,omitempty"`
	LocationName  string `json:"location_name,omitempty"`
	FailureReason string `json:"failure_reason,omitempty"`
	HTTPStatus    int    `json:"http_status,omitempty"`

	// A monitor's change of state, in parts: the monitor's name, why (FailureReason, the reason it was
	// judged by, such as connect or no_push), and the locations failing by id and by public name (a
	// group's: its monitors failing, by id and by name).
	// It has with it what the check saw and expected, where the reason alone hides it (seen, expected).
	monitor.Facts
	TargetName    string   `json:"target_name,omitempty"`
	Locations     []string `json:"locations,omitempty"`
	LocationNames []string `json:"location_names,omitempty"`
	// A run of a saved job for the alert (kind job): By is whose rights it ran with, Rule the healing rule that
	// ran it (none: by hand), TargetName the saved job, Machines where, Result how it went (pending, running,
	// ok, failed, skipped or refused), FailureReason the stable code of why not, and Job the run in the
	// execution history, once it started.
	Rule     string   `json:"rule,omitempty"`
	RuleName string   `json:"rule_name,omitempty"` // what the rule was called then, when that is not its ID
	Job      string   `json:"job,omitempty"`
	Machines []string `json:"machines,omitempty"`

	// MemberOf, in a group monitor's alert, marks a change of one of its members (Target): the group the
	// member is in, the alert's own or one in it.
	MemberOf string `json:"member_of,omitempty"`

	rank int    // its source's place among events at the same moment
	key  string // its place within its source

	seq   uint64    // its place in the order its source's records were written in, where they have one
	noted time.Time // when Beacon learned of it, where that is not when it was (timeline_after.go)
}

// The kinds a timeline can be narrowed to (TimelineQuery.Kinds). Each event's kind falls in one: the
// alert's own events (started, notified, acknowledged, silenced, agent, job, resolved…) in alert, a heartbeat's
// last success in monitor.
const (
	KindAlert   = "alert"
	KindMonitor = "monitor"
	KindChange  = "change"
	KindSession = "session"
	KindCommand = "command"
	KindFile    = "file"
	KindSQL     = "sql"
	KindKube    = "kube"
	KindSecret  = "secret"
	KindSignIn  = "sign_in"
	KindConfig  = "config"
	KindNote    = "note"
)

// TimelineKinds are the kinds a timeline can be narrowed to.
var TimelineKinds = []string{KindAlert, KindMonitor, KindChange, KindSession, KindCommand, KindFile, KindSQL, KindKube, KindSecret,
	KindSignIn, KindConfig, KindNote}

// alertKinds are what an alert's own timeline shows.
var alertKinds = []string{KindAlert, KindNote, KindChange, KindSession, KindCommand, KindMonitor}

// classOf is the kind a timeline is narrowed by that an event of kind falls in.
func classOf(kind string) string {
	switch kind {
	case "started", "severity_raised", "alert_added", "notified", "buzzed", "pushover", "notification", "acknowledged", "silenced", "silence_ended", "agent", "agent_run", "job",
		"probe_now", "resolved":
		return KindAlert
	case "heartbeat", "screenshot":
		return KindMonitor
	}
	return kind
}

// Limits of a timeline.
const (
	DefaultTimelineWindow = time.Hour
	MaxTimelineWindow     = 7 * 24 * time.Hour
	DefaultTimelineLimit  = 100
	MaxTimelineLimit      = 1000
	alertTimelinePage     = 300 // the events of an alert's timeline get_alert returns at once
	allEvents             = math.MaxInt32
)

// The order of an event's source among events at the same moment: an alert's own story first, as it was
// always told, then the records.
const (
	rankStarted = iota
	rankNotified
	rankAck
	rankNote
	rankSilence
	rankAgent
	rankProbe
	rankChange
	rankSession
	rankHeartbeat
	rankResolved
	rankNotifiedLater
	rankMonitor
	rankCommand
	rankFile
	rankAudit
	rankSignIn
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

// timelineUntrusted are the fields of a timeline that hold text from outside Beacon.
func timelineUntrusted(extra ...string) Untrusted {
	return untrusted(append(extra, "events[].by", "events[].type", "events[].text", "events[].seen", "events[].service", "events[].url",
		"events[].probes[].instance", "events[].probes[].module", "events[].probes[].reason", "events[].reason", "events[].target",
		"events[].summary", "events[].page", "events[].failure_reason")...)
}

// ---- cursors

// cursor is the place of the last event a page returned: its time, its source's rank and its key.
type cursor struct {
	set  bool
	at   time.Time
	rank int
	key  string
}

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

// less orders events: by time, then by source, then within it.
func less(a, b Event) bool {
	if !a.At.Equal(b.At) {
		return a.At.Before(b.At)
	}
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	return a.key < b.key
}

// after reports whether e comes after the cursor.
func (c cursor) after(e Event) bool {
	if !c.set {
		return true
	}
	return less(Event{At: c.at, rank: c.rank, key: c.key}, e)
}

// filter is where a source of the events logs continues from: the records after the cursor, among
// those at the cursor's moment the ones its rank and key leave.
func (c cursor) filter(rank int, f *events.Filter) {
	if !c.set {
		return
	}
	f.After, f.AfterTime = true, c.at
	switch {
	case rank < c.rank: // after the cursor's moment
		f.AfterSeq = math.MaxInt64
	case rank > c.rank: // from the cursor's moment
		f.AfterTime, f.AfterSeq = c.at.Add(-time.Nanosecond), math.MaxInt64
	default:
		seq, _ := strconv.ParseUint(c.key, 10, 64)
		f.AfterSeq = seq
	}
}

// seqKey is the key of a record of an events log: its sequence, so that keys sort as they do.
func seqKey(seq uint64) string { return fmt.Sprintf("%020d", seq) }

// ---- the scope of a query

// scope is a query resolved: its window, the alert it is about, what narrows it and what its reader may
// see.
type scope struct {
	from, to time.Time
	group    *store.Group
	window   Window   // the alert's window
	machines []string // the alert's machines
	only     map[string]bool
	cluster  string
	database string
	actor    string
	run      string
	kinds    map[string]bool

	trusted    bool
	p          store.Principal
	status     bool                 // alerts, changes, monitors and the audit log
	access     *store.SessionAccess // sessions; nil: trusted
	records    *store.RecordScope   // which command records and file transfers; nil: any
	recordsOK  bool
	signIns    string // the person whose sign-ins it sees; "*" every one; "" none
	limit      int
	alertExact bool       // an alert's own timeline, as it always was: no new kinds
	follow     *following // read by After; nil: a window
}

// machineFilter is the machines events must be on: those asked for, or the alert's; nil for any.
func (s *scope) machineFilter() map[string]bool {
	if s.only != nil {
		return s.only
	}
	if s.group != nil {
		m := map[string]bool{}
		for _, name := range s.machines {
			m[name] = true
		}
		return m
	}
	return nil
}

// narrowed reports whether events that are on no machine, cluster or database are left out: when
// machines, a cluster or a database are asked for, or an alert's machines.
func (s *scope) narrowed() bool {
	return s.only != nil || s.cluster != "" || s.database != "" || s.group != nil
}

// target is the record's name of the cluster or the database asked for; none when neither is.
func (s *scope) target() string {
	switch {
	case s.cluster != "":
		return store.ClusterTarget(s.cluster)
	case s.database != "":
		return store.DatabaseTarget(s.database)
	}
	return ""
}

func (s *scope) wants(kind string) bool { return s.kinds[classOf(kind)] }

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
		var err error
		if s.follow, err = b.following(after); err != nil {
			return nil, err
		}
		s.from, s.to = s.follow.at.at, s.follow.upto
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
	if p == nil {
		s.status, s.recordsOK, s.signIns = true, true, "*"
		return s, nil
	}
	s.p = *p
	s.status = p.Has("status:read")
	access := b.d.Store.SessionAccess(*p)
	s.access = &access
	s.records, s.recordsOK = b.d.Store.RecordScope(*p)
	switch who := ActorOf(*p, ""); {
	case b.readsSignIns(who):
		s.signIns = "*"
	case p.Person():
		s.signIns = p.User
	}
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

// ownEvents are g's own events, each with its rank and, as its key, its place in the order they were
// always told in.
func (b *Bridge) ownEvents(g *store.Group, w Window) []Event {
	var ev []Event
	add := func(rank int, e Event) {
		if e.At.IsZero() {
			return
		}
		e.rank, e.key = rank, fmt.Sprintf("%06d", len(ev))
		ev = append(ev, e)
	}
	add(rankStarted, Event{At: g.StartsAt, Kind: "started", Service: cleanLine(b.service(g)), noted: g.Opened})
	notifications := notificationEvents(g)
	for _, e := range notifications {
		if e.Event == "" {
			add(rankNotified, e)
		}
	}
	for _, r := range g.Rises {
		add(rankStarted, Event{At: r.At, Kind: "severity_raised", From: r.From, Result: r.To})
	}
	for _, j := range g.Joins {
		add(rankStarted, Event{At: j.At, Kind: "alert_added", Text: b.addedWords(j, asIs)})
	}
	for _, a := range g.PriorAcks {
		add(rankAck, Event{At: a.At, Kind: "acknowledged", By: a.By, Via: a.Via, Type: a.Kind, From: a.From, Text: clean(a.Note, maxLong, true),
			Run: a.Run, Reason: a.Reason})
	}
	if g.Ack != nil {
		add(rankAck, Event{At: g.Ack.At, Kind: "acknowledged", By: g.Ack.By, Via: g.Ack.Via, Type: g.Ack.Kind, From: g.Ack.From,
			Text: clean(g.Ack.Note, maxLong, true), Run: g.Ack.Run, Reason: g.Ack.Reason})
	}
	for _, n := range g.Notes {
		add(rankNote, Event{At: n.At, Kind: "note", By: n.By, Via: n.Via, Text: clean(n.Text, maxLong, true), Run: n.Run, Reason: n.Reason})
	}
	for _, s := range b.silences(g, w) {
		until := s.EndsAt
		add(rankSilence, Event{At: s.StartsAt, Kind: "silenced", By: s.By, Text: s.Comment, ID: s.ID, Until: &until})
		if !s.EndsAt.After(b.now()) {
			add(rankSilence, Event{At: s.EndsAt, Kind: "silence_ended", ID: s.ID})
		}
	}
	for _, c := range g.Agents {
		at := c.At
		if !c.Done.IsZero() {
			at = c.Done
		}
		if c.Kind == store.KindJob {
			add(rankAgent, Event{At: at, Kind: "job", By: c.By, Rule: c.Hook, RuleName: c.HookName, ID: c.Delivery, Result: c.Status, Text: cleanLine(c.Error),
				TargetName: c.JobName, FailureReason: c.Reason, Job: c.Job, Machines: c.Machines})
			continue
		}
		run := g.ID + "/" + c.Delivery
		add(rankAgent, Event{At: at, Kind: "agent", By: c.Called(), Type: c.Kind, Event: c.Event, ID: c.Delivery, Result: c.Status, Text: cleanLine(c.Error),
			FailureReason: c.Reason, Run: run})
		for _, r := range []*store.AgentRun{c.RunStart, c.Run} {
			if r != nil {
				add(rankAgent, Event{At: r.At, Kind: "agent_run", By: c.Called(), Via: r.Via, Type: c.Kind,
					Event: c.Event, ID: c.Delivery, Result: r.Status, Exit: r.ExitCode, Run: run})
			}
		}
	}
	for _, run := range g.ProbeRuns {
		add(rankProbe, Event{At: run.At, Kind: "probe_now", By: run.By, Via: run.Via, ID: run.ID, Probes: run.Results})
	}
	if !g.Firing() {
		add(rankResolved, Event{At: g.ResolvedAt, Kind: "resolved"})
	}
	for _, e := range notifications {
		if e.Event != "" {
			add(rankNotifiedLater, e)
		}
	}
	return ev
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
	filter := s.machineFilter()
	keep := func(r store.SessionRecord) bool {
		switch {
		case s.access != nil && !s.access.Visible(r),
			filter != nil && !filter[r.Machine],
			s.cluster != "" && r.Cluster != s.cluster,
			s.database != "" && r.Machine != store.DatabaseTarget(s.database),
			s.actor != "" && !store.RanBy(r.Agent, s.actor),
			s.run != "" && r.Run != s.run:
			return false
		}
		return true
	}
	var rs []store.SessionRecord
	var order []uint64
	if s.follow == nil {
		rs = b.sessionsApart(ctx, s, from, n+1, keep)
	} else if s.wants(KindSession) {
		rs, order, s.follow.looked.Sessions = b.d.Store.SessionsRecorded(s.follow.from.Sessions, s.follow.to.Sessions, n, keep)
		told, kept := b.toldElsewhere(ctx, s, rs), 0
		for i, r := range rs {
			if told[r.ID] || oneCommand(r) && r.Ended.IsZero() { // its command follows, once it has ended
				continue
			}
			rs[kept], order[kept] = r, order[i]
			kept++
		}
		rs, order = rs[:kept], order[:kept]
	}
	details := s.access == nil || s.access.Details()
	out := make([]Event, 0, len(rs))
	for i, r := range rs {
		e := Event{At: r.Started, Kind: "session", By: r.Agent, Via: r.Via, Type: r.Kind, Machine: r.Machine, ID: r.ID, Session: r.ID, Exit: r.Exit,
			Run: r.Run, Reason: r.Reason, rank: rankSession, key: r.ID}
		if order != nil {
			e.seq = order[i]
		}
		if r.Cluster != "" {
			e.Machine, e.Target = "", "cluster "+r.Cluster+" pod "+r.Namespace+"/"+r.Pod
			e.Cluster, e.Page = r.Cluster, b.clusterPage(r.Cluster, &store.KubeRequest{Resource: "pods", Namespace: r.Namespace, Name: r.Pod})
		}
		if db, ok := store.TargetDatabase(r.Machine); ok {
			e.Machine, e.Target = "", "database "+db+" as "+r.Account
		}
		if details {
			e.Text = cleanLine(r.Command)
			e.Replay = b.replay(s, r.ID, -1)
			e.URL = e.Replay
		}
		out = append(out, e)
	}
	return out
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

// toldElsewhere says which of rs are told by the record of the one thing they did, which the reader may
// see: a command, or a file one of the tools read or wrote.
func (b *Bridge) toldElsewhere(ctx context.Context, s *scope, rs []store.SessionRecord) map[string]bool {
	told := map[string]bool{}
	if !s.recordsOK {
		return told
	}
	for _, x := range []struct {
		one   func(store.SessionRecord) bool
		count func(context.Context, []store.SessionRecord, *store.RecordScope) (map[string]int, error)
	}{
		{oneCommand, b.d.Store.CommandsOf},
		{func(r store.SessionRecord) bool { return r.Kind == "file" }, b.d.Store.TransfersOf},
	} {
		var of []store.SessionRecord
		for _, r := range rs {
			if x.one(r) {
				of = append(of, r)
			}
		}
		if len(of) == 0 {
			continue
		}
		counts, err := x.count(ctx, of, s.records)
		if err != nil {
			b.d.Log.Warn("timeline: the records of sessions could not be counted", "err", err)
			continue
		}
		for id, n := range counts {
			told[id] = told[id] || n > 0
		}
	}
	return told
}

// oneCommand reports whether r was opened to run one command, on a machine or, without a terminal, in a pod.
func oneCommand(r store.SessionRecord) bool {
	return r.Kind == "exec" || r.Kind == "kube_exec" && (r.PTY == nil || !*r.PTY)
}

// replay is where a session is replayed, from offset seconds into it (none: from its start).
func (b *Bridge) replay(s *scope, id string, offset float64) string {
	path := link.SessionPath(id)
	if offset >= 0 {
		path += "#t=" + strconv.FormatFloat(offset, 'f', 3, 64)
	}
	if s.trusted {
		if offset < 0 {
			return b.SessionPage(id)
		}
		return ""
	}
	return b.apiURL(link.SignInPath(path))
}

// clusterKinds are the kinds of object the console browses on a cluster's page, by API group and
// resource, and whether they are in a namespace.
var clusterKinds = map[string]bool{
	"/namespaces": false, "/nodes": false, "/events": true, "/pods": true, "/services": true, "/configmaps": true, "/secrets": true,
	"apps/deployments": true, "apps/statefulsets": true, "apps/daemonsets": true, "batch/jobs": true, "batch/cronjobs": true,
	"networking.k8s.io/ingresses": true,
}

// clusterPage is the console's page of what a request to cluster touched (k; nil: the cluster): the
// object it named, or a pod's logs for its logs; the kind it listed, in its namespace; or the cluster.
func (b *Bridge) clusterPage(cluster string, k *store.KubeRequest) string {
	path := "/workspace/clusters/" + url.PathEscape(cluster)
	if k == nil {
		return b.apiURL(path)
	}
	namespaced, browsed := clusterKinds[k.APIGroup+"/"+k.Resource]
	switch {
	case !browsed:
	case k.Name != "" && (!namespaced || k.Namespace != ""):
		path += "/" + k.Resource
		if namespaced {
			path += "/" + url.PathEscape(k.Namespace)
		}
		path += "/" + url.PathEscape(k.Name)
		if k.Resource == "pods" && k.Subresource == "log" {
			path += "/logs"
		}
	default:
		path += "/" + k.Resource
		if namespaced && k.Namespace != "" {
			path += "?namespace=" + url.QueryEscape(k.Namespace)
		}
	}
	return b.apiURL(path)
}

// recordFilter is what of the command records and file transfers the scope reads: none (ok false),
// or those of its machines (nil: any; none, as of an alert on no machine: none) that its reader may
// see.
func (s *scope) recordFilter(rank int, c cursor, n int) (events.Filter, bool) {
	if !s.recordsOK {
		return events.Filter{}, false
	}
	f, ok := s.inLog(rank, c, n)
	if !ok {
		return f, false
	}
	f.ContextContains, f.ActorOrPart = store.RunContext(s.run), s.actor
	var machines []string
	switch filter := s.machineFilter(); {
	case s.target() != "":
		machines = []string{s.target()}
	case filter != nil:
		machines = make([]string, 0, len(filter)) // not nil, however few
		for m := range filter {
			machines = append(machines, m)
		}
		slices.Sort(machines)
	}
	switch {
	case s.records == nil:
		f.Objects = machines
	case machines == nil:
		f.Objects = s.records.Machines
	default:
		f.Objects = slices.DeleteFunc(machines, func(m string) bool { return !slices.Contains(s.records.Machines, m) })
	}
	if s.records != nil {
		f.Since = s.records.Since
	}
	if (s.records != nil || machines != nil) && len(f.Objects) == 0 {
		return f, false
	}
	return f, true
}

// commandEvents are the command records in the window: each command and SQL statement. An alert's own
// timeline has its shells' commands from their transcripts instead, and its statements from here.
func (b *Bridge) commandEvents(s *scope, c cursor, n int) []Event {
	if s.alertExact || !s.wants(KindCommand) && !s.wants(KindSQL) {
		return nil
	}
	f, ok := s.recordFilter(rankCommand, c, n)
	if !ok {
		return nil
	}
	switch {
	case s.group != nil || !s.wants(KindCommand):
		f.Actions = []string{store.KindSQL}
	case !s.wants(KindSQL):
		f.NotActions = []string{store.KindSQL}
	}
	recs, err := b.d.Store.CommandRecordsWhere(f)
	if err != nil {
		b.d.Log.Warn("timeline: command records could not be read", "err", err)
		s.unread(rankCommand)
		return nil
	}
	if len(recs) > 0 {
		s.lookedTo(rankCommand, len(recs), n, recs[len(recs)-1].Seq)
	}
	out := make([]Event, 0, len(recs))
	for _, r := range recs {
		e := Event{At: r.Time, Kind: KindCommand, By: r.Actor, Via: r.Via, Type: r.Kind, Machine: r.Machine, Text: cleanLine(r.Command), Exit: r.Exit,
			ID: r.Session, Session: r.Session, Command: r.Seq, Run: r.Run, Reason: r.Reason, rank: rankCommand, key: seqKey(r.Seq), seq: r.Seq,
			noted: r.Time.Add(time.Duration(r.Ms) * time.Millisecond)}
		if r.Kind == store.KindSQL {
			e.Kind, e.Type, e.Target = KindSQL, "sql", cleanLine(strings.Trim(r.DatabaseUser+"@"+r.Database, "@"))
		} else if r.Error != "" { // it did not run, and why
			e.Result = cleanLine(r.Error)
		}
		if cluster, ok := store.TargetCluster(r.Machine); ok {
			e.Machine, e.Target = "", "cluster "+cluster
			e.Cluster, e.Page = cluster, b.clusterPage(cluster, nil)
		}
		db, onDatabase := store.TargetDatabase(r.Machine)
		if onDatabase { // a database Beacon keeps the login of: its account, its rows or its error
			e.Machine, e.Target = "", cleanLine("database "+db+" as "+r.Account+" ("+strings.Trim(r.DatabaseUser+"@"+r.Database, "@")+")")
			e.Result = sqlResult(r)
		}
		if r.Kind != store.KindSQL || onDatabase { // a forward to a machine's port has no recording to replay
			off := r.Offset
			e.Replay, e.Offset = b.replay(s, r.Session, r.Offset), &off
		}
		out = append(out, e)
	}
	return out
}

// fileEvents are the file transfers in the window: each file moved, made, renamed or removed.
func (b *Bridge) fileEvents(s *scope, c cursor, n int) []Event {
	if s.alertExact || !s.wants(KindFile) {
		return nil
	}
	f, ok := s.recordFilter(rankFile, c, n)
	if !ok {
		return nil
	}
	recs, err := b.d.Store.TransferRecordsWhere(f)
	if err != nil {
		b.d.Log.Warn("timeline: file transfers could not be read", "err", err)
		s.unread(rankFile)
		return nil
	}
	if len(recs) > 0 {
		s.lookedTo(rankFile, len(recs), n, recs[len(recs)-1].Seq)
	}
	out := make([]Event, 0, len(recs))
	for _, t := range recs {
		text := t.Path
		if t.To != "" {
			text += " -> " + t.To
		}
		if set := attributesSet(t); set != "" {
			text += " (" + set + ")"
		}
		out = append(out, Event{At: t.Time, Kind: KindFile, By: t.Actor, Via: t.Via, Type: t.Operation, Machine: t.Machine, Text: cleanLine(text),
			Result: t.Result, ID: t.Session, Session: t.Session, Transfer: t.Seq, Diff: t.Diff, Run: t.Run, Reason: t.Reason,
			rank: rankFile, key: seqKey(t.Seq), seq: t.Seq})
	}
	return out
}

// attributesSet says what a file transfer set on its file: mode 0600, owner 1000:1000.
func attributesSet(t store.TransferRecord) string {
	var out []string
	if t.Mode != "" {
		out = append(out, "mode "+t.Mode)
	}
	if t.Owner != "" {
		out = append(out, "owner "+t.Owner)
	}
	if t.NewSize != nil {
		out = append(out, fmt.Sprintf("size %d", *t.NewSize))
	}
	if !t.Modified.IsZero() {
		out = append(out, "modified "+t.Modified.UTC().Format(time.RFC3339))
	}
	return strings.Join(out, ", ")
}

// ---- the audit log and the sign-ins

// The audit log's actions another source tells: a session's, which its session record holds, and those
// an alert group keeps (while Beacon keeps the group).
var (
	sessionActions = []string{"ssh_exec", "ssh_shell", "ssh_file", "ssh_sftp", "ssh_subsystem", "ssh_forward", "telnet_shell", "telnet_exec",
		"kube_exec", "kube_attach", "kube_port_forward", "database_session"}
	alertActions = []string{"ack", "silence", "expire_silence", "probe_now", "report_agent_run", "wake_agent", "add_note", "healing_not_run"}
	kubeActions  = []string{store.KubeRequestAction, store.KubeStreamAction}
)

func withRefused(actions []string) []string {
	out := slices.Clone(actions)
	for _, a := range actions {
		out = append(out, a+"_refused")
	}
	return out
}

// auditEvents are the audit log's entries in the window that no other source tells: requests to
// clusters (kube), uses of the vault (secret), the alert groups' entries once Beacon no longer keeps the
// group, and every other change (config); as the reader may see them (FilterSessionAudit).
func (b *Bridge) auditEvents(s *scope, c cursor, n int) []Event {
	if s.alertExact {
		return nil
	}
	base, ok := s.inLog(rankAudit, c, n)
	if !ok {
		return nil
	}
	base.ContextContains, base.ActorOrPart = store.RunContext(s.run), s.actor
	filter := s.machineFilter()
	var targets []string
	switch {
	case s.target() != "":
		targets = []string{s.target()}
	case filter != nil:
		for m := range filter {
			targets = append(targets, m)
		}
		slices.Sort(targets)
	}
	var queries []events.Filter
	if s.wants(KindKube) && (s.cluster != "" || !s.narrowed()) {
		f := base
		f.Actions, f.Objects = kubeActions, targets
		queries = append(queries, f)
	}
	if s.wants(KindSecret) && (!s.narrowed() || s.target() == "" && len(targets) > 0) {
		f := base
		f.ActionPrefix = "vault."
		for _, m := range targets { // the machines a secret was used on
			f.ContextAny = append(f.ContextAny, store.MachineContext(m))
		}
		queries = append(queries, f)
	}
	if s.wants(KindConfig) && (!s.narrowed() || len(targets) > 0) {
		f := base
		f.NotActions = slices.Concat(withRefused(sessionActions), kubeActions, alertActions)
		f.NotActionPrefix, f.Objects = "vault.", targets
		queries = append(queries, f)
	}
	if (s.wants(KindAlert) || s.wants(KindNote)) && !s.narrowed() {
		f := base
		f.Actions = alertActions
		queries = append(queries, f)
	}
	var entries []store.AuditEntry
	for _, f := range queries {
		got, err := b.d.Store.AuditWhere(f)
		if err != nil {
			b.d.Log.Warn("timeline: the audit log could not be read", "err", err)
			s.unread(rankAudit)
			continue
		}
		if len(got) > 0 {
			s.lookedTo(rankAudit, len(got), n, got[len(got)-1].Seq)
		}
		entries = append(entries, got...)
	}
	if !s.trusted {
		b.FilterSessionAudit(s.p, entries)
	}
	var names map[string]string // of the vault's items its reader sees
	if ask := b.itemNames.Load(); ask != nil && !s.trusted && slices.ContainsFunc(entries, func(a store.AuditEntry) bool { return aboutItem(a.Action) }) {
		names = (*ask)(s.p)
	}
	out := make([]Event, 0, len(entries))
	for _, a := range entries {
		e := Event{At: a.Time, By: a.Actor, Via: a.Via, Type: a.Action, Target: cleanLine(a.Target), Text: cleanLine(a.Detail), Audit: a.Seq,
			Run: a.Run, Reason: a.Reason, rank: rankAudit, key: seqKey(a.Seq), seq: a.Seq}
		switch {
		case slices.Contains(kubeActions, a.Action):
			e.Kind = KindKube
			if cluster, ok := store.TargetCluster(a.Target); ok {
				e.Target = "cluster " + cluster
				e.Cluster, e.Page = cluster, b.clusterPage(cluster, a.Kube)
			}
			if k := a.Kube; k != nil {
				e.Result = strconv.Itoa(k.Status)
				e.Session = k.Session
			}
		case strings.HasPrefix(a.Action, "vault."):
			e.Kind, e.Machine, e.Session = KindSecret, a.Machine, a.Session
			if aboutItem(a.Action) {
				e.TargetName = cleanLine(names[a.Target])
			}
		case strings.HasPrefix(a.Target, "database:"):
			e.Kind = KindConfig
			if db, ok := store.TargetDatabase(a.Target); ok {
				e.Target = "database " + db
			}
		case slices.Contains(alertActions, a.Action):
			if _, kept := b.d.Store.Group(a.Target); kept {
				continue // the group tells it
			}
			e.Kind, e.Alert = KindAlert, a.Target
			if a.Action == "add_note" {
				e.Kind = KindNote
			}
		default:
			e.Kind = KindConfig
			if store.MachineName.MatchString(a.Target) && filter != nil && filter[a.Target] {
				e.Machine = a.Target
			}
		}
		out = append(out, e)
	}
	return out
}

// signInEvents are the attempts to sign in in the window: every one for an administrator, a person's
// own for a person, none for an agent or a token.
func (b *Bridge) signInEvents(s *scope, c cursor, n int) []Event {
	if s.signIns == "" || !s.wants(KindSignIn) || s.narrowed() || s.run != "" {
		return nil
	}
	f, ok := s.inLog(rankSignIn, c, n)
	if !ok {
		return nil
	}
	f.ActorOrPart = s.actor
	if s.signIns != "*" {
		if s.actor != "" && !store.RanBy(s.signIns, s.actor) {
			return nil
		}
		f.Actor, f.ActorOrPart = s.signIns, ""
	}
	got, err := b.d.Store.SignInsWhere(f)
	if err != nil {
		b.d.Log.Warn("timeline: the sign-in log could not be read", "err", err)
		s.unread(rankSignIn)
		return nil
	}
	if len(got) > 0 {
		s.lookedTo(rankSignIn, len(got), n, got[len(got)-1].Seq)
	}
	out := make([]Event, 0, len(got))
	for _, si := range got {
		by := si.Username
		if si.Agent != "" {
			by += " / " + si.Agent
		}
		out = append(out, Event{At: si.Time, Kind: KindSignIn, By: cleanLine(by), Via: si.Method, Type: si.Kind, Result: si.Result,
			Text: cleanLine(si.Detail), Target: cleanLine(si.Address), rank: rankSignIn, key: seqKey(si.Seq), seq: si.Seq})
	}
	return out
}

// aboutItem reports whether an action of the vault's is on an item, whose id its entry has as its target.
func aboutItem(action string) bool {
	return strings.HasPrefix(action, "vault.item.") || strings.HasPrefix(action, "vault.attachment.") || strings.HasPrefix(action, "vault.passkey.")
}

// ---- summaries

// summary says an event in one line, from its fields.
func summary(e Event) string {
	who := e.By
	if who == "" {
		who = "someone"
	}
	where := ""
	switch {
	case e.Machine != "":
		where = " on " + e.Machine
	case e.Target != "" && (e.Kind == "session" || e.Kind == KindCommand || e.Kind == KindKube):
		where = " on " + e.Target
	}
	exit := ""
	if e.Exit != nil {
		exit = fmt.Sprintf(" (exit %d)", *e.Exit)
	}
	var s string
	switch e.Kind {
	case "started":
		s = "the alert started"
		if e.Target != "" {
			s += ": " + e.Target
		}
	case "notified":
		s = "people were told on " + e.Via
	case "buzzed":
		s = "the recipients were buzzed in Feishu"
	case "pushover":
		s = "a Pushover emergency went out (" + e.Result + ")"
	case "notification":
		s = strings.TrimSpace("notification on " + e.Via + ": " + e.Result + " " + e.Event)
	case "acknowledged":
		s = who + " acknowledged the alert"
		if e.Text != "" {
			s += ": " + e.Text
		}
	case KindNote:
		s = who + " left a note: " + e.Text
	case "silenced":
		s = who + " silenced the alert"
		if e.Text != "" {
			s += ": " + e.Text
		}
	case "silence_ended":
		s = "a silence ended"
	case "severity_raised":
		s = "the severity rose from " + e.From + " to " + e.Result
	case "alert_added":
		s = "another alert began to fire in the group: " + e.Text
	case "agent":
		s = "healing rule " + who + " called an agent (" + e.Event + "): " + e.Result
	case "job":
		s = who + " ran job " + e.TargetName + ": " + e.Result
		if e.Rule != "" {
			s = "healing rule " + e.RuleCalled() + ", job " + e.TargetName + ": " + e.Result
		}
		if len(e.Machines) > 0 {
			s += ", on " + strings.Join(e.Machines, ", ")
		}
		if e.Text != "" {
			s += ": " + e.Text
		}
	case "agent_run":
		s = "the agent run reported " + e.Result + exit
	case "probe_now":
		s = who + " had every location check again"
	case "resolved":
		s = "the alert resolved"
	case "heartbeat":
		s = "heartbeat " + e.ID + " last succeeded" + where
	case "change":
		s = "change from " + who + where + ": " + e.Text
	case "monitor":
		s = "monitor " + e.Target + " became " + e.Result
		if e.MemberOf != "" {
			s = "monitor " + e.Target + ", in group " + e.MemberOf + ", became " + e.Result
		}
		if e.Text != "" {
			s += ": " + e.Text
		}
	case "screenshot":
		s = "screenshot of " + e.Target + " passing, from " + e.Text
		if e.Type == store.ScreenshotFailure {
			s = "screenshot of " + e.Target + " failing, from " + e.Text
		}
	case "session":
		s = who + " opened a session (" + e.Type + ")" + where
		if e.Text != "" {
			s += ": " + e.Text
		}
	case KindCommand:
		s = who + " ran " + e.Text + where + exit
		if e.Result != "" { // not run: why
			s = who + " asked for " + e.Text + where + ": " + e.Result
		}
	case KindSQL:
		s = who + " sent SQL" + where + ": " + e.Text
	case KindFile:
		s = who + " " + e.Type + " " + e.Text + where
		if e.Result != "" && e.Result != store.TransferOK {
			s += " (" + e.Result + ")"
		}
	case KindKube:
		s = who + ": " + e.Text
	case KindSecret, KindConfig, KindAlert:
		if fields, what, ok := strings.Cut(e.Text, " for "); ok && e.Type == "vault.item.use" && e.Machine != "" {
			s = who + " used the " + fields + " of " + cmp.Or(e.TargetName, "vault item "+e.Target) + " for " + what
			break
		}
		s = who + ": " + e.Type
		if e.TargetName != "" {
			s += " " + e.TargetName
		} else if e.Target != "" {
			s += " " + e.Target
		}
		if e.Text != "" {
			s += ": " + e.Text
		}
	case KindSignIn:
		s = who + " signed in to " + e.Type + ": " + e.Result
	default:
		s = who + ": " + e.Kind
	}
	if e.Reason != "" {
		s += " (why: " + e.Reason + ")"
	}
	return cleanLine(s)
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

// sqlResult says what came of a statement on a database Beacon keeps the login of: its rows, or its
// error; none when its answer was not read.
func sqlResult(r store.CommandRecord) string {
	switch {
	case r.Error != "":
		return cleanLine(r.Error)
	case r.Rows != nil:
		return strconv.FormatInt(*r.Rows, 10) + " rows"
	}
	return ""
}
