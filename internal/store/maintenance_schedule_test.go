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

	// every 3 days from the day it starts, 01:30 in Shanghai for 2 hours: December 1, 4, 7…
	interval := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceInterval, IntervalDays: 3,
		StartTime: "01:30", Minutes: 120, TimeZone: "Asia/Shanghai"}}
	if err := interval.Schedule.Check(); err != nil {
		t.Fatal(err)
	}
	if !interval.ActiveAt(at(2026, 12, 4, 2, 0, sh)) || !interval.ActiveAt(at(2026, 12, 7, 3, 29, sh)) || interval.ActiveAt(at(2026, 12, 5, 2, 0, sh)) ||
		interval.ActiveAt(at(2026, 12, 4, 3, 31, sh)) || interval.ActiveAt(at(2026, 12, 4, 1, 29, sh)) {
		t.Error("every 3 days at 01:30 Shanghai for 2 hours")
	}
	// December 1, 01:30 in Shanghai is before the maintenance starts (midnight UTC is 08:00 there), so
	// the first occurrence is on the 4th
	s, e, ok = interval.Occurrence(start)
	if !ok || !s.Equal(at(2026, 12, 4, 1, 30, sh)) || !e.Equal(at(2026, 12, 4, 3, 30, sh)) {
		t.Errorf("next occurrence every 3 days: %v %v %v", s, e, ok)
	}
	s, e, ok = interval.Occurrence(at(2026, 12, 4, 2, 0, sh))
	if !ok || !s.Equal(at(2026, 12, 4, 1, 30, sh)) || !e.Equal(at(2026, 12, 4, 3, 30, sh)) {
		t.Errorf("the occurrence in force: %v %v %v", s, e, ok)
	}
	// far apart, and found without walking: every 90 days, the next one after the first
	quarterly := Maintenance{StartsAt: start, EndsAt: far, Schedule: &MaintenanceSchedule{Strategy: MaintenanceInterval, IntervalDays: 90,
		StartTime: "03:00", Minutes: 30}}
	s, _, ok = quarterly.Occurrence(start.Add(5 * time.Hour))
	if !ok || !s.Equal(at(2027, 3, 1, 3, 0, time.UTC)) {
		t.Errorf("every 90 days: %v %v", s, ok)
	}
	if !quarterly.ActiveAt(at(2027, 3, 1, 3, 10, time.UTC)) || quarterly.ActiveAt(at(2027, 2, 28, 3, 10, time.UTC)) {
		t.Error("every 90 days, active")
	}
	if _, _, ok := quarterly.Occurrence(far.Add(-time.Hour)); ok {
		t.Error("no occurrence after the maintenance stops")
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
		{Strategy: MaintenanceInterval, StartTime: "02:00", Minutes: 10},
		{Strategy: MaintenanceInterval, StartTime: "02:00", IntervalDays: 366, Minutes: 10},
		{Strategy: MaintenanceInterval, IntervalDays: 2, Minutes: 10},
	} {
		if err := bad.Check(); err == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}
