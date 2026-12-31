package bridge

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// What people and agents did, read in the order Beacon recorded it, for a reader that comes back for what it
// has not seen: an agent's activity callback (activity.go). A window in time misses what is recorded after it
// was read: a command is written when it ends, under the time it began. So each of the five logs (commands,
// file transfers, the operation log, sign-ins, sessions) is read by its sequence. Each answer has the place it
// read to (Resume), which is the next after, whatever the reader narrows it to.

// activityBack is how far back a reader may begin.
const activityBack = 7 * 24 * time.Hour

// activityBatch is what one look reads: the events, the place it read to, and whether there is more to read now.
type activityBatch struct {
	Events    []Event
	Resume    string
	More      bool
	Untrusted Untrusted
}

// readActivity reads, as p may see it (nil: with nothing hidden), what of kinds (none: of every kind) was
// recorded after the place after names, at most limit events.
func (b *Bridge) readActivity(ctx context.Context, p *store.Principal, after string, kinds []string, limit int) (activityBatch, error) {
	f, err := b.following(after)
	if err != nil {
		return activityBatch{}, err
	}
	s := &scope{trusted: p == nil, kinds: kinds, limit: limit, follow: f}
	b.readAs(s, p)
	return b.readRecorded(ctx, s), nil
}

// readAs sets what s may read: what p may, or everything when p is nil.
func (b *Bridge) readAs(s *scope, p *store.Principal) {
	if p == nil {
		s.status, s.recordsOK, s.signIns = true, true, "*"
		return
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
}

// readRecorded reads what was recorded since the place s.follow is at, in that order, at most s.limit events.
func (b *Bridge) readRecorded(ctx context.Context, s *scope) activityBatch {
	f, n := s.follow, s.limit+1
	var all []Event
	for _, evs := range [][]Event{b.sessionEvents(ctx, s, n), b.commandEvents(s, n), b.fileEvents(s, n), b.auditEvents(s, n), b.signInEvents(s, n)} {
		slices.SortFunc(evs, func(x, y Event) int { return cmp.Compare(x.seq, y.seq) })
		var last time.Time
		for _, e := range evs {
			if e.seq > *of(&f.looked, e.rank) || !s.wants(e.Kind) {
				continue
			}
			e.noted = e.learned()
			if e.noted.Before(last) { // recorded after the one before it, whatever its time says
				e.noted = last
			}
			last, e.key = e.noted, seqKey(e.seq)
			all = append(all, e)
		}
	}
	place := func(e Event) Event { return Event{At: e.noted, rank: e.rank, key: e.key} }
	slices.SortStableFunc(all, func(x, y Event) int {
		switch {
		case less(place(x), place(y)):
			return -1
		case less(place(y), place(x)):
			return 1
		}
		return 0
	})
	read, at, more := f.looked, cursor{set: true, at: f.now, rank: math.MaxInt32}, f.looked != f.to
	if f.now.Before(f.at.at) { // the clock was set back
		at = f.at
	}
	if len(all) > s.limit {
		kept, left := all[:s.limit], all[s.limit:]
		more, all = true, kept
		for _, rank := range logs { // of a log that is not read out, as far as its last event kept
			mine := func(e Event) bool { return e.rank == rank }
			if !slices.ContainsFunc(left, mine) {
				continue
			}
			*of(&read, rank) = *of(&f.from, rank)
			for _, e := range kept {
				if mine(e) {
					*of(&read, rank) = e.seq
				}
			}
		}
	}
	for i := range all {
		all[i].Summary = summary(all[i])
	}
	if all == nil {
		all = []Event{}
	}
	return activityBatch{Events: all, Resume: f.resume(read, at), More: more, Untrusted: untrusted("events[].by", "events[].type", "events[].text",
		"events[].reason", "events[].target", "events[].summary", "events[].page")}
}

// ---- the place a reader is at

// cursor is the rest of a place, beside the number a reader is at in each log: when it last looked, and a source
// and a key at that moment, for sources without a sequence. All that are read now have one. The places that are
// stored (store.AgentCallback.After) have it all the same, so it is read and written as before.
type cursor struct {
	set  bool
	at   time.Time
	rank int
	key  string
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

// seqKey is the key of a record of an events log: its sequence, so that keys sort as they do.
func seqKey(seq uint64) string { return fmt.Sprintf("%020d", seq) }

// following is where a reader is: from is how far it had read each log, and at when that was; to is how far there
// is to read now; and looked is how far this answer has read.
type following struct {
	from, to, looked store.Place
	at               cursor
	now              time.Time
}

// place is Resume, before it is encoded.
type place struct {
	Commands  uint64 `json:"c"`
	Transfers uint64 `json:"f"`
	Audit     uint64 `json:"a"`
	SignIns   uint64 `json:"i"`
	Sessions  uint64 `json:"s"`
	Time      int64  `json:"t"`
	Rank      int    `json:"r"`
	Key       string `json:"k,omitempty"`
}

// following is the place after names: an RFC 3339 time to begin at, at most seven days back, or the resume of
// the last answer.
func (b *Bridge) following(after string) (*following, error) {
	now := b.now().UTC()
	f := &following{now: now}
	var err error
	if f.to, err = b.d.Store.Recorded(); err != nil {
		return nil, err
	}
	bad := fmt.Errorf("%w: after is an RFC 3339 time, such as 2026-11-03T02:00:00Z, or the resume of the last answer, as it was given", ErrBadInput)
	if t, err := time.Parse(time.RFC3339, after); err == nil {
		switch t = t.UTC(); {
		case t.After(now):
			t = now
		case now.Sub(t) > activityBack:
			return nil, fmt.Errorf("%w: after begins at most 7 days (168h) back", ErrBadInput)
		}
		if f.from, err = b.d.Store.RecordedBefore(t); err != nil {
			return nil, err
		}
		f.at = cursor{set: true, at: t, rank: -1}
	} else {
		raw, err := base64.RawURLEncoding.DecodeString(after)
		var p place
		if err != nil || json.Unmarshal(raw, &p) != nil || p.Time <= 0 {
			return nil, bad
		}
		f.from = store.Place{Commands: p.Commands, Transfers: p.Transfers, Audit: p.Audit, SignIns: p.SignIns, Sessions: p.Sessions}
		f.at = cursor{set: true, at: time.Unix(0, p.Time).UTC(), rank: p.Rank, key: p.Key}
	}
	if !f.from.Behind(f.to) { // a database put back from a backup: what is recorded now would be skipped
		return nil, fmt.Errorf("%w: after is beyond what is recorded; begin again with a time", ErrBadInput)
	}
	f.looked = f.to
	return f, nil
}

func (f *following) resume(read store.Place, at cursor) string {
	raw, _ := json.Marshal(place{Commands: read.Commands, Transfers: read.Transfers, Audit: read.Audit, SignIns: read.SignIns, Sessions: read.Sessions,
		Time: at.at.UnixNano(), Rank: at.rank, Key: at.key})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// of is the place in the log of a source, by its rank; nil for one that has none.
func of(p *store.Place, rank int) *uint64 {
	switch rank {
	case rankCommand:
		return &p.Commands
	case rankFile:
		return &p.Transfers
	case rankAudit:
		return &p.Audit
	case rankSignIn:
		return &p.SignIns
	case rankSession:
		return &p.Sessions
	}
	return nil
}

// logs are the sources read by sequence.
var logs = []int{rankCommand, rankFile, rankAudit, rankSignIn, rankSession}

// inLog is what of an events log a source reads: at most n of the records written since. False: there are none.
func (s *scope) inLog(rank, n int) (events.Filter, bool) {
	from, to := *of(&s.follow.from, rank), *of(&s.follow.to, rank)
	return events.Filter{Recorded: true, MinSeq: from + 1, MaxSeq: to, Limit: n, Uncounted: true}, from < to
}

// lookedTo notes that a query of a log gave got records, asked for at most n: with as many, there may be
// more after the last one.
func (s *scope) lookedTo(rank, got, n int, last uint64) {
	if got >= n {
		at := of(&s.follow.looked, rank)
		*at = min(*at, last)
	}
}

// unread notes that a log could not be read: the reader stays where it is in it.
func (s *scope) unread(rank int) { *of(&s.follow.looked, rank) = *of(&s.follow.from, rank) }

// learned is when Beacon learned of e.
func (e Event) learned() time.Time {
	if e.noted.After(e.At) {
		return e.noted
	}
	return e.At
}

// ---- events

// Event is one thing that happened: an entry of an alert's record (alert_record.go), or something people and
// agents did, for an activity callback.
//
// In an alert's record Kind is started, severity_raised (From the severity before, Result the one it took),
// alert_added (another alert began to fire in the group: Text which), notified, buzzed, pushover, notification,
// acknowledged, note, silenced, silence_ended, agent, agent_run, job (a saved job run for the alert), probe_now
// or resolved. Of what was done it is session, command, sql (a statement sent to a database), file (a file moved,
// made, renamed or removed), kube (a request to a cluster), secret (a use of the vault), sign_in or config (any
// other change on the audit log). The other fields say what each needs.
//
// Run and Reason are the agent run the actor said it acted for and why, as given. Target is what the event
// touched when that is not a machine: a cluster, a vault item, a setting. Summary says the event in one line.
// Session, Command, Transfer and Audit are the ids to read more: the session, the command record (its output:
// GET /api/v1/commands/{seq}/output), the file transfer (its diff: GET /api/v1/file-transfers/{id}/diff) and the
// audit entry's sequence. Replay is where a session, or a command in it, is replayed.
//
// Cluster is the Kubernetes cluster a request, a session in a pod or a command there was on, and Page
// the console's page of what it touched there: the object a request named (a pod's logs for its logs),
// the kind it listed, the pod of a session, or the cluster itself.
type Event struct {
	At      time.Time                `json:"at"`
	Kind    string                   `json:"kind"`
	By      string                   `json:"by,omitempty"`   // a person, a token, a hook
	Via     string                   `json:"via,omitempty"`  // how: feishu, pushover, api, mcp, ssh; the channel people were told on
	Text    string                   `json:"text,omitempty"` // a note, a comment, a command, why a call failed
	Type    string                   `json:"type,omitempty"` // a session's kind, a hook's kind, an audit entry's action
	From    string                   `json:"from,omitempty"` // an acknowledgement that took the alert over: whose it replaced
	Service string                   `json:"service,omitempty"`
	Machine string                   `json:"machine,omitempty"`
	ID      string                   `json:"id,omitempty"` // the session (of a command too), silence or hook delivery
	Until   *time.Time               `json:"until,omitempty"`
	Event   string                   `json:"event,omitempty"`  // notification or agent call phase, or emergency cancellation
	Result  string                   `json:"result,omitempty"` // provider result or reported execution phase
	Exit    *int                     `json:"exit,omitempty"`   // a session, command or programme exit status
	URL     string                   `json:"url,omitempty"`    // a session's page, as Replay
	Probes  []store.ProbeObservation `json:"probes,omitempty"` // on-demand observations, including missing results

	Run      string   `json:"run,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Target   string   `json:"target,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Session  string   `json:"session,omitempty"`
	Command  uint64   `json:"command,omitempty"`
	Transfer uint64   `json:"transfer,omitempty"`
	Audit    uint64   `json:"audit,omitempty"`
	Replay   string   `json:"replay,omitempty"`
	Offset   *float64 `json:"offset,omitempty"` // where a command starts in its session's recording, in seconds
	Diff     bool     `json:"diff,omitempty"`   // a file transfer has a diff to read
	Cluster  string   `json:"cluster,omitempty"`
	Page     string   `json:"page,omitempty"`

	// UntilResolved is a silence's that ends when the alert does: Until is the latest it lasts.
	UntilResolved bool `json:"until_resolved,omitempty"`

	// TargetName is what a target that is only an id is called, for whoever may know it: a vault item's name.
	// Of a run of a saved job for the alert (kind job) it is the saved job's: By is whose rights it ran with,
	// Rule the healing rule that ran it (none: by hand), Machines where, Result how it went (pending, running,
	// ok, failed, skipped or refused), FailureReason the stable code of why not, as of a call to an agent, and
	// Job the run in the execution history, once it started.
	TargetName    string   `json:"target_name,omitempty"`
	FailureReason string   `json:"failure_reason,omitempty"`
	Rule          string   `json:"rule,omitempty"`
	RuleName      string   `json:"rule_name,omitempty"` // what the rule was called then, when that is not its ID
	Job           string   `json:"job,omitempty"`
	Machines      []string `json:"machines,omitempty"`

	rank int    // its source's place among events at the same moment
	key  string // its place within its source

	seq   uint64    // its place in the order its source's records were written in, where they have one
	noted time.Time // when Beacon learned of it, where that is not when it was (learned)
}

// The kinds of what people and agents did, which a reader can ask for (readActivity).
const (
	KindSession = "session"
	KindCommand = "command"
	KindFile    = "file"
	KindSQL     = "sql"
	KindKube    = "kube"
	KindSecret  = "secret"
	KindSignIn  = "sign_in"
	KindConfig  = "config"
)

// The order of an event's source among events at the same moment: an alert's own story first, as it was
// always told, then the records. The places that are stored have these numbers (cursor): none is ever moved or
// taken out, one that no source has any more included (rankChange, rankHeartbeat, rankMonitor).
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

// ---- what a reader asks for and may see

// scope is what a reader asks for, what it may see and where it is.
type scope struct {
	kinds     []string // none: every one
	trusted   bool
	p         store.Principal
	status    bool                 // the audit log
	access    *store.SessionAccess // sessions; nil: trusted
	records   *store.RecordScope   // which command records and file transfers; nil: any
	recordsOK bool
	signIns   string // the person whose sign-ins it sees; "*" every one; "" none
	limit     int
	follow    *following
}

// wants reports whether events of kind are asked for.
func (s *scope) wants(kind string) bool { return len(s.kinds) == 0 || slices.Contains(s.kinds, kind) }

// ---- sessions and the records of the SSH channel

// sessionEvents are the sessions recorded since, as the reader may see them, but for those the record of the one
// thing they did tells.
func (b *Bridge) sessionEvents(ctx context.Context, s *scope, n int) []Event {
	if !s.wants(KindSession) {
		return nil
	}
	rs, order, looked := b.d.Store.SessionsRecorded(s.follow.from.Sessions, s.follow.to.Sessions, n, func(r store.SessionRecord) bool {
		return s.access == nil || s.access.Visible(r)
	})
	s.follow.looked.Sessions = looked
	told, kept := b.toldElsewhere(ctx, s, rs), 0
	for i, r := range rs {
		if told[r.ID] || oneCommand(r) && r.Ended.IsZero() { // its command follows, once it has ended
			continue
		}
		rs[kept], order[kept] = r, order[i]
		kept++
	}
	return b.eventsOfSessions(s, rs[:kept], order[:kept])
}

// eventsOfSessions are the sessions rs as events, each with the number it was recorded with, from order.
func (b *Bridge) eventsOfSessions(s *scope, rs []store.SessionRecord, order []uint64) []Event {
	details := s.access == nil || s.access.Details()
	out := make([]Event, 0, len(rs))
	for i, r := range rs {
		e := Event{At: r.Started, Kind: "session", By: r.Agent, Via: r.Via, Type: r.Kind, Machine: r.Machine, ID: r.ID, Session: r.ID, Exit: r.Exit,
			Run: r.Run, Reason: r.Reason, rank: rankSession, key: r.ID, seq: order[i]}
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
			b.d.Log.Warn("the records of sessions could not be counted", "err", err)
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

// recordFilter is what of the command records or the file transfers the reader is given: those written since
// that it may see. False: none.
func (s *scope) recordFilter(rank, n int) (events.Filter, bool) {
	if !s.recordsOK {
		return events.Filter{}, false
	}
	f, ok := s.inLog(rank, n)
	if !ok || s.records == nil {
		return f, ok
	}
	f.Objects, f.Since = s.records.Machines, s.records.Since
	return f, len(f.Objects) > 0
}

// commandEvents are the command records written since: each command and SQL statement.
func (b *Bridge) commandEvents(s *scope, n int) []Event {
	if !s.wants(KindCommand) && !s.wants(KindSQL) {
		return nil
	}
	f, ok := s.recordFilter(rankCommand, n)
	if !ok {
		return nil
	}
	switch {
	case !s.wants(KindCommand):
		f.Actions = []string{store.KindSQL}
	case !s.wants(KindSQL):
		f.NotActions = []string{store.KindSQL}
	}
	recs, err := b.d.Store.CommandRecordsWhere(f)
	if err != nil {
		b.d.Log.Warn("command records could not be read", "err", err)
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

// fileEvents are the file transfers written since: each file moved, made, renamed or removed.
func (b *Bridge) fileEvents(s *scope, n int) []Event {
	if !s.wants(KindFile) {
		return nil
	}
	f, ok := s.recordFilter(rankFile, n)
	if !ok {
		return nil
	}
	recs, err := b.d.Store.TransferRecordsWhere(f)
	if err != nil {
		b.d.Log.Warn("file transfers could not be read", "err", err)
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

// The audit log's actions another source tells: a session's, which its session record holds, and those on an
// alert's record.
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

// auditEvents are the audit log's entries written since that no other source tells: requests to clusters (kube),
// uses of the vault (secret), and every other change (config), as the reader may see them (FilterSessionAudit).
func (b *Bridge) auditEvents(s *scope, n int) []Event {
	if !s.status {
		return nil
	}
	base, ok := s.inLog(rankAudit, n)
	if !ok {
		return nil
	}
	var queries []events.Filter
	if s.wants(KindKube) {
		f := base
		f.Actions = kubeActions
		queries = append(queries, f)
	}
	if s.wants(KindSecret) {
		f := base
		f.ActionPrefix = "vault."
		queries = append(queries, f)
	}
	if s.wants(KindConfig) {
		f := base
		f.NotActions = slices.Concat(withRefused(sessionActions), kubeActions, alertActions)
		f.NotActionPrefix = "vault."
		queries = append(queries, f)
	}
	var entries []store.AuditEntry
	for _, f := range queries {
		got, err := b.d.Store.AuditWhere(f)
		if err != nil {
			b.d.Log.Warn("the operation log could not be read", "err", err)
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
		default:
			e.Kind = KindConfig
		}
		out = append(out, e)
	}
	return out
}

// signInEvents are the attempts to sign in recorded since: every one for an administrator, a person's own for a
// person, none for an agent or a token.
func (b *Bridge) signInEvents(s *scope, n int) []Event {
	if s.signIns == "" || !s.wants(KindSignIn) {
		return nil
	}
	f, ok := s.inLog(rankSignIn, n)
	if !ok {
		return nil
	}
	if s.signIns != "*" {
		f.Actor = s.signIns
	}
	got, err := b.d.Store.SignInsWhere(f)
	if err != nil {
		b.d.Log.Warn("the sign-in log could not be read", "err", err)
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
	case "note":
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
	case KindSecret, KindConfig:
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
