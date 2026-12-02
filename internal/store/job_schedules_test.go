package store

import (
	"errors"
	"testing"
	"time"
)

// TestJobSchedules: a schedule is checked, works out its next run (cron in its time zone, or every so
// many minutes), is due once its time comes, keeps its latest runs, and a change keeps who made it and
// its history.
func TestJobSchedules(t *testing.T) {
	s, now := openTest(t) // 2026-11-02 10:00 UTC, a Monday
	base := JobSchedule{Name: "Rotate logs", Command: "logrotate /etc/logrotate.conf", Machines: []string{"web"}, Enabled: true,
		Creator: "user:alice", CreatorName: "alice"}
	for _, bad := range []JobSchedule{
		{Command: "x", Machines: []string{"web"}, Every: 5},
		{Name: "x", Machines: []string{"web"}, Every: 5},
		{Name: "x", Command: "x", Every: 5},
		{Name: "x", Command: "x", Machines: []string{"web"}},
		{Name: "x", Command: "x", Machines: []string{"web"}, Every: 5, Cron: "* * * * *"},
		{Name: "x", Command: "x", Machines: []string{"web"}, Cron: "61 * * * *"},
		{Name: "x", Command: "x", Machines: []string{"web"}, Cron: "0 3 * * *", TimeZone: "Mars/Olympus"},
	} {
		if _, _, err := s.SaveJobSchedule(bad, 0, "alice", "test", nil); !errors.Is(err, ErrBadSchedule) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	daily := base
	daily.Cron, daily.TimeZone = "30 3 * * *", "Asia/Shanghai" // 03:30 in Shanghai is 19:30 UTC the day before
	_, saved, err := s.SaveJobSchedule(daily, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 2, 19, 30, 0, 0, time.UTC); !saved.Next.Equal(want) || saved.ID == "" {
		t.Errorf("the next run: %v, want %v", saved.Next, want)
	}
	every := base
	every.Name, every.Every = "Every ten minutes", 10
	_, ten, err := s.SaveJobSchedule(every, 0, "alice", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ten.Next.Equal(now.Add(10 * time.Minute)) {
		t.Errorf("every ten minutes: %v", ten.Next)
	}
	if due := s.DueSchedules(now.Add(9 * time.Minute)); len(due) != 0 {
		t.Errorf("due too early: %v", due)
	}
	at := now.Add(10 * time.Minute)
	if due := s.DueSchedules(at); len(due) != 1 || due[0].ID != ten.ID {
		t.Fatalf("due: %+v", due)
	}
	for i := 0; i < MaxScheduleRuns+3; i++ {
		if _, err := s.RecordScheduleRun(ten.ID, ten.Version, ScheduleRun{At: at, State: RunStarted, Job: "j"}, at); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.JobSchedule(ten.ID)
	if len(got.Runs) != MaxScheduleRuns || !got.Next.Equal(at.Add(10*time.Minute)) {
		t.Errorf("after runs: %d runs, next %v", len(got.Runs), got.Next)
	}

	// a change keeps the maker and the history; switched off, it has no next run
	got.Enabled, got.Creator, got.CreatorName = false, "user:mallory", "mallory"
	_, off, err := s.SaveJobSchedule(got, got.Version, "bob", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if off.Creator != "user:alice" || len(off.Runs) != MaxScheduleRuns || !off.Next.IsZero() || off.Version != got.Version+1 {
		t.Errorf("switched off: %+v", off)
	}
	if _, _, err := s.SaveJobSchedule(got, got.Version, "bob", "test", nil); !errors.Is(err, ErrConflict) {
		t.Errorf("a stale version: %v", err)
	}
	if _, err := s.DeleteJobSchedule(off.ID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.JobSchedule(off.ID); ok {
		t.Error("removed, still there")
	}
}
