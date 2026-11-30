package store

import (
	"testing"
	"time"
)

func TestMaintenanceSchedules(t *testing.T) {
	sh, _ := time.LoadLocation("Asia/Shanghai")
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) // a Tuesday
	far := start.AddDate(1, 0, 0)
	at := func(y int, mo time.Month, d, h, mi int, loc *time.Location) time.Time {
		return time.Date(y, mo, d, h, mi, 0, 0, loc)
	}

	weekly := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceWeekly, Weekdays: []int{0}, StartTime: "02:00", Minutes: 90, TimeZone: "Asia/Shanghai"}}
	if err := weekly.Schedule.Check(); err != nil {
		t.Fatal(err)
	}
	if !weekly.ActiveAt(at(2026, 12, 6, 2, 30, sh)) || weekly.ActiveAt(at(2026, 12, 6, 3, 31, sh)) || weekly.ActiveAt(at(2026, 12, 7, 2, 30, sh)) {
		t.Error("weekly on Sundays 02:00-03:30 Shanghai")
	}
	s, e, ok := weekly.Occurrence(start)
	if !ok || !s.Equal(at(2026, 12, 6, 2, 0, sh)) || !e.Equal(at(2026, 12, 6, 3, 30, sh)) {
		t.Errorf("next occurrence: %v %v %v", s, e, ok)
	}

	monthly := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceMonthly, DaysOfMonth: []int{-1}, StartTime: "23:00", Minutes: 60}}
	if !monthly.ActiveAt(at(2026, 12, 31, 23, 30, time.UTC)) || monthly.ActiveAt(at(2026, 12, 30, 23, 30, time.UTC)) || !monthly.ActiveAt(at(2027, 2, 28, 23, 10, time.UTC)) {
		t.Error("monthly on the last day")
	}

	cron := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceCron, Cron: "*/30 4 * * 1-5", Minutes: 10}}
	if !cron.ActiveAt(at(2026, 12, 1, 4, 35, time.UTC)) || cron.ActiveAt(at(2026, 12, 1, 4, 45, time.UTC)) || cron.ActiveAt(at(2026, 12, 6, 4, 5, time.UTC)) {
		t.Error("cron every 30 minutes at 4, weekdays")
	}

	manual := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceManual}}
	if !manual.ActiveAt(start.Add(time.Hour)) {
		t.Error("manual is active until ended")
	}
	manual.Ended = start.Add(2 * time.Hour)
	if manual.ActiveAt(start.Add(3 * time.Hour)) {
		t.Error("ended")
	}
	once := Maintenance{StartsAt: start, EndsAt: start.Add(time.Hour)}
	if !once.ActiveAt(start.Add(time.Minute)) || once.ActiveAt(start.Add(2*time.Hour)) {
		t.Error("once")
	}
	for _, bad := range []MaintenanceSchedule{
		{Strategy: "yearly"},
		{Strategy: MaintenanceWeekly, StartTime: "25:00", Weekdays: []int{1}, Minutes: 10},
		{Strategy: MaintenanceWeekly, StartTime: "02:00", Weekdays: []int{7}, Minutes: 10},
		{Strategy: MaintenanceMonthly, StartTime: "02:00", DaysOfMonth: []int{32}, Minutes: 10},
		{Strategy: MaintenanceCron, Cron: "61 * * * *", Minutes: 10},
		{Strategy: MaintenanceCron, Cron: "* * *", Minutes: 10},
		{Strategy: MaintenanceWeekly, StartTime: "02:00", Weekdays: []int{1}},
		{Strategy: MaintenanceWeekly, StartTime: "02:00", Weekdays: []int{1}, Minutes: 10, TimeZone: "Mars/Olympus"},
	} {
		if err := bad.Check(); err == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}
