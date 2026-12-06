package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestIncidentsAndMaintenance(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if len(s.Incidents()) != 0 || len(s.MaintenanceWindows()) != 0 {
		t.Fatal("an older database has neither")
	}
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	old := Incident{ID: "old", AlertName: "ServiceDown", Status: "resolved", Services: []string{"a"}, StartsAt: now.Add(-100 * 24 * time.Hour),
		ResolvedAt: now.Add(-99 * 24 * time.Hour)}
	live := Incident{ID: "live", AlertName: "ServiceDown", Status: "firing", Services: []string{"a"}, Firing: []string{"a"}, StartsAt: now.Add(-time.Hour),
		Notes: []IncidentNote{{At: now, Text: "public: on it", Agent: true}}}
	if wrote, err := s.PutIncidents([]Incident{old, live}, now.Add(-KeepStatus)); err != nil || !wrote {
		t.Fatalf("put: %v %v", wrote, err)
	}
	got := s.Incidents()
	if len(got) != 1 || got[0].ID != "live" || !got[0].Notes[0].Agent {
		t.Errorf("an incident that ended before the history began is forgotten: %+v", got)
	}
	if wrote, _ := s.PutIncidents([]Incident{live}, now.Add(-KeepStatus)); wrote {
		t.Error("an unchanged incident is not written again")
	}

	m := Maintenance{ID: "m-1", Title: "Upgrade", Services: []string{"a"}, StartsAt: now, EndsAt: now.Add(time.Hour)}
	gone := Maintenance{ID: "m-0", Title: "Long ago", Services: []string{"a"}, StartsAt: now.Add(-200 * 24 * time.Hour), EndsAt: now.Add(-199 * 24 * time.Hour)}
	if err := s.PutMaintenance(gone, now.Add(-300*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.PutMaintenance(m, now.Add(-KeepStatus)); err != nil {
		t.Fatal(err)
	}
	if ws := s.MaintenanceWindows(); len(ws) != 1 || ws[0].ID != "m-1" {
		t.Errorf("windows: %+v", ws)
	}
	m.Ended = now.Add(10 * time.Minute)
	if m.End() != m.Ended {
		t.Error("a window ended early ends then")
	}
	if _, ok := s.MaintenanceWindow("m-1"); !ok {
		t.Error("by id")
	}
}

// Each outage of an alert group is an incident: one kept under its group's ID alone, from before, stays
// under it, and one still firing when the next outage of its group begins ended unseen before it.
func TestIncidentEpisodes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	forget := now.Add(-KeepStatus)
	legacy := Incident{ID: "g", AlertName: "ServiceDown", Status: "firing", Services: []string{"a"}, Firing: []string{"a"}, StartsAt: now.Add(-time.Hour)}
	if _, err := s.PutIncidents([]Incident{legacy}, forget); err != nil {
		t.Fatal(err)
	}
	same := legacy
	same.ID, same.Group = IncidentID("g", "e1"), "g"
	if _, err := s.PutIncidents([]Incident{same}, forget); err != nil {
		t.Fatal(err)
	}
	if got := s.Incidents(); len(got) != 1 || got[0].ID != "g" || got[0].Group != "g" {
		t.Fatalf("the outage keeps the name it had: %+v", got)
	}
	next := Incident{ID: IncidentID("g", "e2"), Group: "g", AlertName: "ServiceDown", Status: "firing", Services: []string{"a"}, Firing: []string{"a"},
		StartsAt: now}
	if _, err := s.PutIncidents([]Incident{next}, forget); err != nil {
		t.Fatal(err)
	}
	got := s.Incidents()
	if len(got) != 2 || got[0].ID != "g-e2" || got[0].Status != "firing" || got[1].ID != "g" || got[1].Status != "resolved" ||
		!got[1].ResolvedAt.Equal(now) || got[1].Firing != nil {
		t.Errorf("the next outage, and the one before ended as it began: %+v", got)
	}
}
