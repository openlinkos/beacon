package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/store"
)

// Maintenance windows: planned work on some services, announced on the status pages ahead of time and
// shown there while it lasts. A window is a silence per service, from its start to its end, with the
// comment "maintenance: <title>", so that what the work breaks pages nobody; and a record of its own,
// kept as long as the pages' history (silences are forgotten a week after they end). A silence made
// some other way whose comment begins with "maintenance:" is shown on the pages too, while it lasts.
//
// A window an agent or a token schedules is an agent's, as its silence is (createSilence): its silences
// are recorded and mute nothing, so people are still paged for what breaks, and the status pages announce
// it without letting it cover an outage (ByAgent). Only a person's window stops paging. An agent may change
// a person's window: what the person planned and the agent leaves in it stays quiet (Maintenance.Quiet), and
// what the agent adds is announced.

// MaintenancePrefix begins the comment of every silence that is a maintenance window.
const MaintenancePrefix = "maintenance:"

const (
	maxMaintenance      = 7 * 24 * time.Hour  // the longest window
	maxMaintenanceAhead = 90 * 24 * time.Hour // how far ahead a window may be planned
	maxMaintenanceSvcs  = 50
)

// ErrNoMaintenance means there is no maintenance window with that id; ErrMaintenanceEnded that it has
// ended, or was called off, already; ErrMaintenanceChanged that it changed since the version the caller
// last saw; ErrPersonsMaintenance that a person planned it, and a token of its own does not change it.
var (
	ErrNoMaintenance      = errors.New("no such maintenance window")
	ErrMaintenanceEnded   = errors.New("the maintenance window has ended")
	ErrMaintenanceChanged = errors.New("the maintenance changed since it was read")
	ErrPersonsMaintenance = errors.New("a person planned this maintenance, and only a person or an agent changes it, not a token of its own; plan one of your own, or end it")
)

// MaintenanceInput is a maintenance window to plan. A start in the past, or none, is now: a window
// cannot cover what already happened.
type MaintenanceInput struct {
	Services    []string  `json:"services"`
	StartsAt    time.Time `json:"starts_at,omitzero"`
	EndsAt      time.Time `json:"ends_at,omitzero"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	// Schedule makes it last until ended (manual) or recur (interval, weekly, monthly, cron) between StartsAt
	// and EndsAt (a year when left out); nil or once is the single window.
	Schedule *store.MaintenanceSchedule `json:"schedule,omitempty"`
}

// maxRecurring is how long a recurring or manual maintenance may run before it is planned again.
const maxRecurring = 366 * 24 * time.Hour

// prepareMaintenance checks what is asked for, of a new one (began is zero) or of one that began at began:
// its start has passed and stays, unless a later one is asked for.
func prepareMaintenance(now time.Time, in MaintenanceInput, began time.Time) (MaintenanceInput, error) {
	title, desc := cleanLine(strings.TrimSpace(in.Title)), clean(strings.TrimSpace(in.Description), maxLong, true)
	start, end := in.StartsAt, in.EndsAt
	if start.Before(now) {
		start = now
	}
	from := start // recurring maintenance runs a year from its start, or from its latest change
	if !began.IsZero() && !start.After(now) {
		start = began
	}
	var svcs []string
	for _, s := range in.Services {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(svcs, s) {
			svcs = append(svcs, s)
		}
	}
	slices.Sort(svcs)
	sched := in.Schedule
	if sched != nil && sched.Strategy == store.MaintenanceOnce {
		sched = nil
	}
	if sched != nil {
		if err := sched.Check(); err != nil {
			return MaintenanceInput{}, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		if end.IsZero() {
			end = from.Add(maxRecurring)
		}
		switch {
		case title == "":
			return MaintenanceInput{}, fmt.Errorf("%w: give the maintenance a title: what is done, for the status pages", ErrBadInput)
		case utf8.RuneCountInString(title) > 200:
			return MaintenanceInput{}, fmt.Errorf("%w: the title is at most 200 characters", ErrBadInput)
		case len(svcs) == 0 || len(svcs) > maxMaintenanceSvcs:
			return MaintenanceInput{}, fmt.Errorf("%w: name the monitors the work touches (1 to %d)", ErrBadInput, maxMaintenanceSvcs)
		case slices.ContainsFunc(svcs, func(s string) bool { return !catalog.LabelValueOK(s) }):
			return MaintenanceInput{}, fmt.Errorf("%w: a monitor is named by its id, without quotes, backslashes or control characters", ErrBadInput)
		case !end.After(from) || end.Sub(from) > maxRecurring:
			return MaintenanceInput{}, fmt.Errorf("%w: ends_at is after starts_at, within a year", ErrBadInput)
		case start.Sub(now) > maxMaintenanceAhead:
			return MaintenanceInput{}, fmt.Errorf("%w: it starts within 90 days", ErrBadInput)
		}
		s := *sched
		return MaintenanceInput{Title: title, Description: desc, Services: svcs, StartsAt: start, EndsAt: end, Schedule: &s}, nil
	}
	switch {
	case title == "":
		return MaintenanceInput{}, fmt.Errorf("%w: give the window a title: what is done, for the status pages", ErrBadInput)
	case utf8.RuneCountInString(title) > 200:
		return MaintenanceInput{}, fmt.Errorf("%w: the title is at most 200 characters", ErrBadInput)
	case len(svcs) == 0 || len(svcs) > maxMaintenanceSvcs:
		return MaintenanceInput{}, fmt.Errorf("%w: name the services the work touches (1 to %d, as their probe targets' service label)", ErrBadInput, maxMaintenanceSvcs)
	case slices.ContainsFunc(svcs, func(s string) bool { return !catalog.LabelValueOK(s) }):
		return MaintenanceInput{}, fmt.Errorf("%w: a service is a service label's value, without quotes, backslashes or control characters", ErrBadInput)
	case end.IsZero() || !end.After(from):
		return MaintenanceInput{}, fmt.Errorf("%w: ends_at must be after starts_at and in the future", ErrBadInput)
	case end.Sub(start) > maxMaintenance:
		return MaintenanceInput{}, fmt.Errorf("%w: a window lasts at most 7 days", ErrBadInput)
	case start.Sub(now) > maxMaintenanceAhead:
		return MaintenanceInput{}, fmt.Errorf("%w: a window starts within 90 days", ErrBadInput)
	}
	return MaintenanceInput{Title: title, Description: desc, Services: svcs, StartsAt: start, EndsAt: end}, nil
}

// ScheduleMaintenance plans a maintenance window: its silences, its record, an audit entry and an echo
// to the alert chat.
func (b *Bridge) ScheduleMaintenance(ctx context.Context, who Actor, in MaintenanceInput) (store.Maintenance, error) {
	now := b.now()
	next, err := prepareMaintenance(now, in, time.Time{})
	if err != nil {
		return store.Maintenance{}, err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return store.Maintenance{}, err
	}
	m := store.Maintenance{ID: "m-" + hex.EncodeToString(raw), Title: next.Title, Description: next.Description,
		Services: next.Services, StartsAt: next.StartsAt, EndsAt: next.EndsAt,
		CreatedBy: who.Name, Via: who.Via, Created: now, ByAgent: !pausesPeople(who), Schedule: next.Schedule, Version: 1}
	b.mu.Lock()
	defer b.mu.Unlock()
	if m.Silences, err = b.silenceMaintenance(ctx, m, who, now); err != nil {
		return store.Maintenance{}, err
	}
	if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
		b.undoSilences(ctx, m.ID, m.Silences)
		return store.Maintenance{}, err
	}
	what := strings.Join(m.Services, ", ")
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "maintenance", Target: m.ID,
		Detail: fmt.Sprintf("%s from %s to %s: %s", what, m.StartsAt.UTC().Format(time.RFC3339), m.EndsAt.UTC().Format(time.RFC3339), m.Title)})
	b.echo(ctx, b.t("%s planned maintenance \"%s\" of %s from %s to %s via %s", who.Name, m.Title, what, b.when(m.StartsAt), b.when(m.EndsAt), b.viaName(who.Via)))
	return m, nil
}

// silenceMaintenance makes the silences of m, all or none. A single window silences its services' alerts
// for its time, from now on; manual and recurring maintenance quiets them while it is active
// (InMaintenance), as the monitors and the router ask.
func (b *Bridge) silenceMaintenance(ctx context.Context, m store.Maintenance, who Actor, now time.Time) ([]string, error) {
	if m.Schedule != nil {
		return nil, nil
	}
	start := m.StartsAt
	if start.Before(now) {
		start = now
	}
	var made []string
	for _, s := range m.Services {
		id, err := b.createSilence(ctx, map[string]string{"service": s}, start, m.EndsAt, who, MaintenancePrefix+" "+m.Title)
		if err != nil {
			b.undoSilences(ctx, m.ID, made)
			return nil, err
		}
		made = append(made, id)
	}
	return made, nil
}

func (b *Bridge) undoSilences(ctx context.Context, window string, ids []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, id := range ids {
		if err := b.d.AM.ExpireSilence(ctx, id); err != nil {
			b.d.Log.Error("could not undo a maintenance silence", "window", window, "silence", id, "err", err)
		}
	}
}

// UpdateMaintenance changes maintenance that has not ended, whole, at version ifVersion (0: whatever it is),
// as Uptime Kuma does: what is asked for holds at once. One in force keeps the start it had, or leaves
// force until a later start asked for; a monitor taken out alerts again, and one added is quiet from now
// on. What it covered until now, by the schedule it had, stays planned work on the status pages, and an
// added monitor's time before now does not become so (Covered, CoversFrom).
//
// An agent that changes a person's maintenance never has more quiet than the person planned: the monitors
// and the time that were in it and still are stay quiet, and what is added is announced alone (keptQuiet).
// One an agent changed or planned that a person changes is the person's from then on, and quiets all its
// monitors. A token of its own changes only what is no person's; whoever may change maintenance may end it,
// which brings the alerts back.
func (b *Bridge) UpdateMaintenance(ctx context.Context, id string, who Actor, in MaintenanceInput, ifVersion int64) (store.Maintenance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	was, ok := b.d.Store.MaintenanceWindow(id)
	if !ok {
		return store.Maintenance{}, ErrNoMaintenance
	}
	now := b.now()
	switch {
	case was.Cancelled || !was.End().After(now):
		return was, fmt.Errorf("%w: maintenance window %s ended already", ErrMaintenanceEnded, id)
	case was.Persons() != nil && actorKind(who) == "unattributed":
		return was, ErrPersonsMaintenance
	case ifVersion != 0 && ifVersion != was.Version:
		return was, fmt.Errorf("%w: version %d is in force, not %d", ErrMaintenanceChanged, was.Version, ifVersion)
	}
	began := time.Time{}
	if !was.StartsAt.After(now) {
		began = was.StartsAt
	}
	next, err := prepareMaintenance(now, in, began)
	if err != nil {
		return store.Maintenance{}, err
	}
	m := was
	m.Title, m.Description, m.Services, m.StartsAt, m.EndsAt, m.Schedule = next.Title, next.Description, next.Services, next.StartsAt, next.EndsAt, next.Schedule
	m.ByAgent, m.Version, m.Updated, m.UpdatedBy = !pausesPeople(who), was.Version+1, now, who.Name
	if m.Quiet = nil; m.ByAgent {
		m.Quiet = keptQuiet(was, m)
	}
	keepCovered(&m, was, now)
	if m.Schedule != nil || was.Schedule != nil || m.Title != was.Title || m.ByAgent != was.ByAgent || !slices.Equal(m.Services, was.Services) ||
		!m.StartsAt.Equal(was.StartsAt) || !m.EndsAt.Equal(was.EndsAt) {
		made, err := b.silenceMaintenance(ctx, m, who, now) // before the others end, so that nothing alerts in between
		if err != nil {
			return store.Maintenance{}, err
		}
		// Those a change ended stay its own: their comment would make windows of them on the status pages.
		m.Silences = append(made, was.Silences...)
		if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
			b.undoSilences(ctx, m.ID, made)
			return store.Maintenance{}, err
		}
		for _, s := range was.Silences {
			_ = b.d.AM.ExpireSilence(ctx, s) // one ended some other way stays ended
		}
	} else if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
		return store.Maintenance{}, err
	}
	what := strings.Join(m.Services, ", ")
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "maintenance_update", Target: m.ID,
		Detail: fmt.Sprintf("%s from %s to %s: %s (%s)", what, m.StartsAt.UTC().Format(time.RFC3339), m.EndsAt.UTC().Format(time.RFC3339), m.Title, maintenanceChange(was, m))})
	b.echo(ctx, b.t("%s changed maintenance \"%s\" of %s, now from %s to %s, via %s", who.Name, m.Title, what, b.when(m.StartsAt), b.when(m.EndsAt), b.viaName(who.Via)))
	return m, nil
}

// keptQuiet is what of was, a person's or in part, stays quiet once an agent has changed it to m: what both
// have. A new way of recurring, or a new day that an interval counts from, has other times altogether, and
// nothing is kept.
func keptQuiet(was, m store.Maintenance) *store.MaintenanceSpan {
	p := was.Persons()
	switch {
	case p == nil, !reflect.DeepEqual(was.Schedule, m.Schedule):
		return nil
	case m.Schedule != nil && m.Schedule.Strategy == store.MaintenanceInterval && !m.StartsAt.Equal(was.StartsAt):
		return nil
	}
	return p.Within(m.Services, m.StartsAt, m.EndsAt)
}

// keepCovered notes in m, changed from was at now, what was covered until now, unless m goes on covering
// the same from the same start: of recurring maintenance the schedule it had, and of one in force now the
// time since its start. What was a person's of an agent's is noted beside it, for itself (without a title).
func keepCovered(m *store.Maintenance, was store.Maintenance, now time.Time) {
	m.Covered = slices.DeleteFunc(slices.Clone(was.Covered), func(s store.MaintenanceSpan) bool { return s.To.Before(now.Add(-store.KeepStatus)) })
	var from, start time.Time
	if was.ActiveAt(now) {
		from, _, _ = was.Occurrence(now)
	}
	if m.ActiveAt(now) {
		start, _, _ = m.Occurrence(now)
	}
	same := !was.Recurs() || m.StartsAt.Equal(was.StartsAt) && reflect.DeepEqual(m.Schedule, was.Schedule)
	if same && from.Equal(start) && slices.Equal(m.Services, was.Services) && m.ByAgent == was.ByAgent && reflect.DeepEqual(m.Quiet, was.Quiet) {
		return
	}
	since := func(t time.Time) time.Time {
		if was.CoversFrom.After(t) {
			return was.CoversFrom
		}
		return t
	}
	keep := func(s store.MaintenanceSpan) {
		if s.To.After(s.From) {
			s.Services, s.ByAgent = was.Services, was.ByAgent
			m.Covered = append(m.Covered, s)
			if !was.ByAgent || was.Quiet == nil {
				return
			}
			if q := s.Within(was.Quiet.Services, was.Quiet.From, was.Quiet.To); q != nil {
				q.ByAgent, q.Title = false, ""
				m.Covered = append(m.Covered, *q)
			}
		}
	}
	if was.Recurs() {
		to := now
		if !from.IsZero() {
			to = from
		}
		keep(store.MaintenanceSpan{From: since(was.StartsAt), To: to, Schedule: was.Schedule, Title: was.Title, Began: was.StartsAt})
	}
	if !from.IsZero() {
		keep(store.MaintenanceSpan{From: since(from), To: now})
	}
	m.CoversFrom = now
}

// maintenanceChange says what differs between a and b, for the operation log.
func maintenanceChange(a, b store.Maintenance) string {
	var parts []string
	add := func(what, x, y string) {
		if x != y {
			parts = append(parts, what+" "+x+" -> "+y)
		}
	}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	add("title", fmt.Sprintf("%q", a.Title), fmt.Sprintf("%q", b.Title))
	if a.Description != b.Description {
		parts = append(parts, "description")
	}
	add("monitors", strings.Join(a.Services, ","), strings.Join(b.Services, ","))
	add("starts", at(a.StartsAt), at(b.StartsAt))
	add("ends", at(a.EndsAt), at(b.EndsAt))
	add("repeats", a.Schedule.String(), b.Schedule.String())
	switch {
	case a.ByAgent && !b.ByAgent:
		parts = append(parts, "a person's now, quieting its monitors")
	case a.Persons() != nil && b.Persons() == nil:
		parts = append(parts, "announced only")
	}
	if len(parts) == 0 {
		return "nothing changed"
	}
	return strings.Join(parts, "; ")
}

// EndMaintenance ends a maintenance window now, or calls it off before it began: its silences end, and
// the pages say so.
func (b *Bridge) EndMaintenance(ctx context.Context, id string, who Actor) (store.Maintenance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.d.Store.MaintenanceWindow(id)
	if !ok {
		return store.Maintenance{}, ErrNoMaintenance
	}
	now := b.now()
	if m.Cancelled || !m.End().After(now) {
		return m, fmt.Errorf("%w: maintenance window %s ended already", ErrMaintenanceEnded, id)
	}
	for _, s := range m.Silences {
		_ = b.d.AM.ExpireSilence(ctx, s) // one ended some other way stays ended
	}
	m.Ended, m.Version = now, m.Version+1
	m.Cancelled = now.Before(m.StartsAt)
	if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
		return store.Maintenance{}, err
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Actor: who.Name, Via: who.Via, Action: "end_maintenance", Target: m.ID, Detail: m.Title})
	if m.Cancelled {
		b.echo(ctx, b.t("%s called off maintenance \"%s\" via %s", who.Name, m.Title, b.viaName(who.Via)))
	} else {
		b.echo(ctx, b.t("%s ended maintenance \"%s\" via %s", who.Name, m.Title, b.viaName(who.Via)))
	}
	return m, nil
}

// MaintenanceWindows lists the maintenance windows kept, the latest to start first.
func (b *Bridge) MaintenanceWindows() []store.Maintenance {
	out := b.d.Store.MaintenanceWindows()
	if out == nil {
		out = []store.Maintenance{}
	}
	return out
}

// InMaintenance reports whether a person's maintenance covers the monitor (a service label's value) at
// a time (store.Maintenance.Quiets). Maintenance an agent planned is announced but quiets nothing.
func (b *Bridge) InMaintenance(id string, at time.Time) bool {
	return slices.ContainsFunc(b.d.Store.MaintenanceWindows(), func(w store.Maintenance) bool { return w.Quiets(id, at) })
}

// when is a time as the chat reads it, where the configuration says Beacon is.
func (b *Bridge) when(t time.Time) string {
	loc := b.d.Config.Location
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}
