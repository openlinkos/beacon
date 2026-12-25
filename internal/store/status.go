package store

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// What the public status pages need to remember for longer than Beacon keeps alert groups and
// silences (7 days after they end): the incidents, as snapshots of the alert groups they came from, and
// the maintenance windows. Both are kept for KeepStatus after they end, as long as a page's history
// reaches. The buckets are made when first written, so a database from an older version needs nothing.

var (
	bucketIncidents           = []byte("status_incidents")
	bucketMaintenance         = []byte("maintenance")
	bucketMaintenanceRevision = []byte("maintenance_revision")
)

// KeepStatus is how long an incident or a maintenance window stays after it ended.
const KeepStatus = 91 * 24 * time.Hour

// Incident is an episode of an alert group (one outage) as a public status page may show it, its text
// already cleaned. ID is IncidentID's, Group the alert group's. Services are the services of all its
// alerts; Firing those of the alerts firing now (none once it resolved). Notes are every note on it;
// the page decides which to publish.
type Incident struct {
	ID         string         `json:"id"`
	Group      string         `json:"group,omitempty"`
	AlertName  string         `json:"alertname"`
	Severity   string         `json:"severity"`
	Status     string         `json:"status"` // firing or resolved
	Services   []string       `json:"services"`
	Firing     []string       `json:"firing,omitempty"`
	StartsAt   time.Time      `json:"starts_at"`
	ResolvedAt time.Time      `json:"resolved_at,omitzero"`
	AckedAt    time.Time      `json:"acked_at,omitzero"`
	Notes      []IncidentNote `json:"notes,omitempty"`
}

// IncidentNote is a note on an incident: when, what, and whether an agent (a token through the API or
// MCP) or a person (the console, a card) left it.
type IncidentNote struct {
	At    time.Time `json:"at"`
	Text  string    `json:"text"`
	Agent bool      `json:"agent,omitempty"`
}

// IncidentID names an episode of an alert group as an incident, so that each outage is one: the group's
// ID and the episode's. A group from before episodes is named by its ID alone.
func IncidentID(group, episode string) string {
	if episode == "" {
		return group
	}
	return group + "-" + episode
}

// Ended is when the incident resolved, or the zero time while it fires.
func (i Incident) Ended() time.Time {
	if i.Status == "firing" {
		return time.Time{}
	}
	return i.ResolvedAt
}

// PutIncidents saves the incidents that changed and forgets those that ended before forget. It reports
// whether anything was written. An incident of a group's later episode ends what is kept of an earlier
// one still firing, which resolved unseen before it began; one kept under its group's ID alone, before
// each outage was an incident, stays under it.
func (s *Store) PutIncidents(in []Incident, forget time.Time) (bool, error) {
	wrote := false
	err := s.db.Update(func(tx kv.Tx) error {
		put := func(i Incident) error {
			b, err := json.Marshal(i)
			if err != nil {
				return err
			}
			if old := tx.Get(bucketIncidents, []byte(i.ID)); bytes.Equal(old, b) {
				return nil
			}
			wrote = true
			return tx.Put(bucketIncidents, []byte(i.ID), b)
		}
		kept := statusRecords[Incident](tx, bucketIncidents)
		for _, i := range in {
			for _, old := range kept {
				if i.Group == "" || old.ID == i.ID || old.Group != i.Group && old.ID != i.Group {
					continue
				}
				switch {
				case old.ID == i.Group && old.StartsAt.Equal(i.StartsAt):
					i.ID = old.ID
				case old.Status == "firing":
					old.Status, old.Firing, old.ResolvedAt = "resolved", nil, i.StartsAt
					if err := put(old); err != nil {
						return err
					}
				}
			}
			if err := put(i); err != nil {
				return err
			}
		}
		var old [][]byte
		tx.Range(bucketIncidents, kv.Range{}, func(k, v []byte) bool {
			var i Incident
			if json.Unmarshal(v, &i) == nil && !i.Ended().IsZero() && i.Ended().Before(forget) {
				old = append(old, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range old {
			if err := tx.Delete(bucketIncidents, k); err != nil {
				return err
			}
			wrote = true
		}
		if wrote {
			_, err := tx.NextSequence(bucketMaintenanceRevision)
			return err
		}
		return nil
	})
	return wrote, err
}

// Incidents lists the incidents kept, the newest first.
func (s *Store) Incidents() []Incident {
	var out []Incident
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketIncidents, kv.Range{}, func(_, v []byte) bool {
			var i Incident
			if json.Unmarshal(v, &i) == nil {
				out = append(out, i)
			}
			return true
		})
		return nil
	})
	sort.Slice(out, func(a, b int) bool {
		if !out[a].StartsAt.Equal(out[b].StartsAt) {
			return out[a].StartsAt.After(out[b].StartsAt)
		}
		return out[a].ID < out[b].ID
	})
	return out
}

// Maintenance is a maintenance window: the services it covers, when, what for (Title and Description
// are public, on the status pages), who planned it and through what, and the silences that keep its
// alerts from paging people meanwhile. Ended is when it was ended early, and Cancelled says it was
// called off before it began.
type Maintenance struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Services    []string  `json:"services"`
	StartsAt    time.Time `json:"starts_at"`
	EndsAt      time.Time `json:"ends_at"`
	CreatedBy   string    `json:"created_by"`
	Via         string    `json:"via"`
	Created     time.Time `json:"created"`
	Silences    []string  `json:"silences,omitempty"`
	Ended       time.Time `json:"ended,omitzero"`
	Cancelled   bool      `json:"cancelled,omitempty"`
	// ByAgent marks a window that is not a person's (an agent or a token scheduled it, PausesPeople):
	// its silences mute nothing, and the status pages announce it without letting it cover what happens
	// meanwhile.
	ByAgent bool `json:"by_agent,omitempty"`
	// Quiet is, on one of an agent's that a person planned, what goes on being theirs: the monitors and the
	// time that both the person's plan and every change since have. There it mutes and covers as the
	// person's did (Quiets); the rest is announced.
	Quiet *MaintenanceSpan `json:"quiet,omitempty"`
	// Schedule makes it recur, or last until ended (maintenance_schedule.go); without one it is the
	// single window from StartsAt to EndsAt.
	Schedule *MaintenanceSchedule `json:"schedule,omitempty"`
	// Version grows by one with each change of it, its end included.
	Version   int64     `json:"version"`
	Updated   time.Time `json:"updated,omitzero"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	// CoversFrom is when a change took effect that was made while it was in force, or once it had recurred:
	// its monitors and times hold from then on, and Covered is what it covered before. So the status pages'
	// history keeps what was planned work then, and gains none that was not.
	CoversFrom time.Time         `json:"covers_from,omitzero"`
	Covered    []MaintenanceSpan `json:"covered,omitempty"`
}

// MaintenanceSpan is a time maintenance covered some services: all of it, or with a Schedule the times it
// recurred at. Title is what it was called and Began the start its schedule counted from; ByAgent says
// that it was an agent's then, announced alone.
type MaintenanceSpan struct {
	Services []string             `json:"services"`
	From     time.Time            `json:"from"`
	To       time.Time            `json:"to"`
	Schedule *MaintenanceSchedule `json:"schedule,omitempty"`
	Title    string               `json:"title,omitempty"`
	Began    time.Time            `json:"began,omitzero"`
	ByAgent  bool                 `json:"by_agent,omitempty"`
}

// Times are when the maintenance was in force in the span, since from.
func (s MaintenanceSpan) Times(from time.Time) []MaintenanceTime {
	if from.Before(s.From) {
		from = s.From
	}
	m := Maintenance{StartsAt: s.From, EndsAt: s.To, Schedule: s.Schedule}
	if s.Schedule != nil {
		m.StartsAt = s.Began
	}
	return m.Times(from, s.To)
}

// Within is what of the span s lies between from and to on services too; nil when nothing does.
func (s MaintenanceSpan) Within(services []string, from, to time.Time) *MaintenanceSpan {
	s.Services = slices.DeleteFunc(slices.Clone(s.Services), func(x string) bool { return !slices.Contains(services, x) })
	if from.After(s.From) {
		s.From = from
	}
	if to.Before(s.To) {
		s.To = to
	}
	if len(s.Services) == 0 || !s.To.After(s.From) {
		return nil
	}
	return &s
}

// Persons is what of the maintenance is a person's: all of one a person planned or changed last, Quiet of
// one an agent changed since, nil of an agent's own.
func (m Maintenance) Persons() *MaintenanceSpan {
	if m.ByAgent {
		return m.Quiet
	}
	return &MaintenanceSpan{Services: m.Services, From: m.StartsAt, To: m.EndsAt}
}

// Quiets reports whether the maintenance keeps people from being told of the monitor service (a service
// label's value) at a time: a person's does while it is in force, an agent's only what is a person's of it.
func (m Maintenance) Quiets(service string, at time.Time) bool {
	p := m.Persons()
	return p != nil && slices.Contains(p.Services, service) && !at.Before(p.From) && at.Before(p.To) && m.ActiveAt(at)
}

// End is when the window ends: when it was ended early, or as planned.
func (m Maintenance) End() time.Time {
	if !m.Ended.IsZero() && m.Ended.Before(m.EndsAt) {
		return m.Ended
	}
	return m.EndsAt
}

// MaintenanceSnapshot holds both sources of public maintenance and the shared publication revision.
type MaintenanceSnapshot struct {
	Revision uint64
	Windows  []Maintenance
	Silences []SilenceRecord
}

func (s *Store) MaintenanceSnapshot() (MaintenanceSnapshot, error) {
	var out MaintenanceSnapshot
	err := s.db.View(func(tx kv.Tx) error {
		out = maintenanceSnapshot(tx)
		return nil
	})
	return out, err
}

func maintenanceSnapshot(tx kv.Tx) MaintenanceSnapshot {
	return MaintenanceSnapshot{
		Revision: tx.Sequence(bucketMaintenanceRevision),
		Windows:  statusRecords[Maintenance](tx, bucketMaintenance),
		Silences: statusRecords[SilenceRecord](tx, bucketSilences),
	}
}

func statusRecords[T any](tx kv.Tx, bucket []byte) []T {
	var out []T
	tx.Range(bucket, kv.Range{}, func(_, v []byte) bool {
		var row T
		if json.Unmarshal(v, &row) == nil {
			out = append(out, row)
		}
		return true
	})
	return out
}

// PutMaintenance saves a maintenance window and forgets those that ended before forget.
func (s *Store) PutMaintenance(m Maintenance, forget time.Time) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx kv.Tx) error {
		if _, err := tx.NextSequence(bucketMaintenanceRevision); err != nil {
			return err
		}
		var old [][]byte
		tx.Range(bucketMaintenance, kv.Range{}, func(k, v []byte) bool {
			var x Maintenance
			if json.Unmarshal(v, &x) == nil && x.End().Before(forget) {
				old = append(old, append([]byte(nil), k...))
			}
			return true
		})
		for _, k := range old {
			if err := tx.Delete(bucketMaintenance, k); err != nil {
				return err
			}
		}
		return tx.Put(bucketMaintenance, []byte(m.ID), b)
	})
}

// MaintenanceWindows lists the maintenance windows kept, the latest to start first.
func (s *Store) MaintenanceWindows() []Maintenance {
	var out []Maintenance
	_ = s.db.View(func(tx kv.Tx) error {
		out = statusRecords[Maintenance](tx, bucketMaintenance)
		return nil
	})
	for i := range out {
		out[i].Version = max(out[i].Version, 1) // one planned before Beacon counted them
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].StartsAt.Equal(out[b].StartsAt) {
			return out[a].StartsAt.After(out[b].StartsAt)
		}
		return out[a].ID < out[b].ID
	})
	return out
}

// MaintenanceWindow returns the maintenance window with id.
func (s *Store) MaintenanceWindow(id string) (Maintenance, bool) {
	var m Maintenance
	found := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketMaintenance, []byte(id)); v != nil {
			found = json.Unmarshal(v, &m) == nil
		}
		return nil
	})
	m.Version = max(m.Version, 1)
	return m, found
}
