package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
// it without letting it cover an outage (ByAgent). Only a person's window stops paging.

// MaintenancePrefix begins the comment of every silence that is a maintenance window.
const MaintenancePrefix = "maintenance:"

const (
	maxMaintenance      = 7 * 24 * time.Hour  // the longest window
	maxMaintenanceAhead = 90 * 24 * time.Hour // how far ahead a window may be planned
	maxMaintenanceSvcs  = 50
)

// ErrNoMaintenance means there is no maintenance window with that id; ErrMaintenanceEnded that it has
// ended, or was called off, already.
var (
	ErrNoMaintenance    = errors.New("no such maintenance window")
	ErrMaintenanceEnded = errors.New("the maintenance window has ended")
)

// MaintenanceInput is a maintenance window to plan. A start in the past, or none, is now: a window
// cannot cover what already happened.
type MaintenanceInput struct {
	Services    []string  `json:"services"`
	StartsAt    time.Time `json:"starts_at,omitzero"`
	EndsAt      time.Time `json:"ends_at,omitzero"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	// Schedule makes it last until ended (manual) or recur (weekly, monthly, cron) between StartsAt
	// and EndsAt (a year when left out); nil or once is the single window.
	Schedule *store.MaintenanceSchedule `json:"schedule,omitempty"`
}

// maxRecurring is how long a recurring or manual maintenance may run before it is planned again.
const maxRecurring = 366 * 24 * time.Hour

// PreviewMaintenance checks and normalises the details exactly as scheduling does. It changes nothing.
func (b *Bridge) PreviewMaintenance(in MaintenanceInput) (MaintenanceInput, error) {
	return prepareMaintenance(b.now(), in)
}

func prepareMaintenance(now time.Time, in MaintenanceInput) (MaintenanceInput, error) {
	title, desc := cleanLine(strings.TrimSpace(in.Title)), clean(strings.TrimSpace(in.Description), maxLong, true)
	start, end := in.StartsAt, in.EndsAt
	if start.Before(now) {
		start = now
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
			end = start.Add(maxRecurring)
		}
		switch {
		case title == "":
			return MaintenanceInput{}, fmt.Errorf("%w: give the maintenance a title: what is done, for the status pages", ErrBadInput)
		case len(svcs) == 0 || len(svcs) > maxMaintenanceSvcs:
			return MaintenanceInput{}, fmt.Errorf("%w: name the monitors the work touches (1 to %d)", ErrBadInput, maxMaintenanceSvcs)
		case slices.ContainsFunc(svcs, func(s string) bool { return !safeValue(s) }):
			return MaintenanceInput{}, fmt.Errorf("%w: a monitor is named by its id, without quotes, backslashes or control characters", ErrBadInput)
		case !end.After(start) || end.Sub(start) > maxRecurring:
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
	case slices.ContainsFunc(svcs, func(s string) bool { return !safeValue(s) }):
		return MaintenanceInput{}, fmt.Errorf("%w: a service is a service label's value, without quotes, backslashes or control characters", ErrBadInput)
	case end.IsZero() || !end.After(start):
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
	next, err := prepareMaintenance(now, in)
	if err != nil {
		return store.Maintenance{}, err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return store.Maintenance{}, err
	}
	m := store.Maintenance{ID: "m-" + hex.EncodeToString(raw), Title: next.Title, Description: next.Description,
		Services: next.Services, StartsAt: next.StartsAt, EndsAt: next.EndsAt,
		CreatedBy: who.Name, Via: who.Via, Created: now, ByAgent: !pausesPeople(who), Schedule: next.Schedule}
	b.mu.Lock()
	defer b.mu.Unlock()
	undo := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for _, id := range m.Silences {
			if err := b.d.AM.ExpireSilence(ctx, id); err != nil {
				b.d.Log.Error("could not undo a maintenance silence", "window", m.ID, "silence", id, "err", err)
			}
		}
	}
	// A single window silences its services' alerts for its time; manual and recurring maintenance
	// quiets them while it is active (InMaintenance), as the monitors and the router ask.
	for _, s := range m.Services {
		if m.Schedule != nil {
			break
		}
		id, err := b.createSilence(ctx, map[string]string{"service": s}, m.StartsAt, m.EndsAt, who, MaintenancePrefix+" "+m.Title)
		if err != nil {
			undo()
			return store.Maintenance{}, err
		}
		m.Silences = append(m.Silences, id)
	}
	if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
		undo()
		return store.Maintenance{}, err
	}
	what := strings.Join(m.Services, ", ")
	_ = b.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "maintenance", Target: m.ID,
		Detail: fmt.Sprintf("%s from %s to %s: %s", what, m.StartsAt.UTC().Format(time.RFC3339), m.EndsAt.UTC().Format(time.RFC3339), m.Title)})
	b.echo(ctx, b.t("%s planned maintenance \"%s\" of %s from %s to %s via %s", who.Name, m.Title, what, b.when(m.StartsAt), b.when(m.EndsAt), b.viaName(who.Via)))
	return m, nil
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
	m.Ended = now
	m.Cancelled = now.Before(m.StartsAt)
	if err := b.d.Store.PutMaintenance(m, now.Add(-store.KeepStatus)); err != nil {
		return store.Maintenance{}, err
	}
	_ = b.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Action: "end_maintenance", Target: m.ID, Detail: m.Title})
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
// a time. Maintenance an agent planned is announced but quiets nothing.
func (b *Bridge) InMaintenance(id string, at time.Time) bool {
	for _, w := range b.d.Store.MaintenanceWindows() {
		if !w.ByAgent && slices.Contains(w.Services, id) && w.ActiveAt(at) {
			return true
		}
	}
	return false
}

// when is a time as the chat reads it, where the configuration says Beacon is.
func (b *Bridge) when(t time.Time) string {
	loc := b.d.Config.Location
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 MST")
}
