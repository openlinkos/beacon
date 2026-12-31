package bridge

import (
	"fmt"
	"sort"

	"github.com/openlinkos/beacon/internal/store"
)

// An alert's own record: what happened to the alert itself, and nothing that only happened meanwhile. When it
// started, its severity rose, other alerts joined it and it resolved; who was told of it, how and with what
// result; who acknowledged and silenced it, and the notes left on it; which agents were called for it and how
// each call and its run went; the saved jobs run for it, and the checks asked for again. All of it is kept with
// the alert group, but for the silences, which are those of the window asked for that cover it. What else was
// done meanwhile, changes, sessions, commands, monitors' changes of state, is each in its own list.

// recordLimit is how many events an alert's record is answered with, the latest.
const recordLimit = 300

// record is g's whole record, the oldest event first, each with its summary.
func (b *Bridge) record(g *store.Group) []Event {
	evs := b.ownEvents(g, b.life(g))
	sort.SliceStable(evs, func(i, j int) bool { return less(evs[i], evs[j]) })
	for i := range evs {
		evs[i].Summary = summary(evs[i])
	}
	return evs
}

// life is the time g fires or fired, for which a silence that covers it is its own.
func (b *Bridge) life(g *store.Group) Window {
	w := Window{From: g.StartsAt, To: b.now()}
	if !g.Firing() && !g.ResolvedAt.IsZero() {
		w.To = g.ResolvedAt
	}
	return w
}

// LatestOfRecord cuts a record to its latest recordLimit events, and says whether older ones were left out.
func LatestOfRecord(evs []Event) (latest []Event, truncated bool) {
	from := max(0, len(evs)-recordLimit)
	return append([]Event{}, evs[from:]...), from > 0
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
		add(rankSilence, Event{At: s.StartsAt, Kind: "silenced", By: s.By, Text: s.Comment, ID: s.ID, Until: &until, UntilResolved: s.UntilResolved})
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
