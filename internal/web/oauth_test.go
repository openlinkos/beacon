package web

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
)

// TestDay: the consent page says the day of what was or will be, and the time of what is today, today being the
// reader's: 16:30 UTC is the next day in Shanghai.
func TestDay(t *testing.T) {
	now := time.Date(2026, 12, 30, 16, 30, 0, 0, time.UTC)
	s := &Server{Lang: i18n.EN, Location: time.FixedZone("UTC+8", 8*3600), Now: func() time.Time { return now }}
	for at, want := range map[time.Time]string{
		now.Add(-11 * time.Minute):     "today 00:19",
		now.Add(-31 * time.Minute):     "2026-12-30",
		now.Add(23 * time.Hour):        "today 23:30",
		now.Add(90 * 24 * time.Hour):   "2027-03-31",
		now.Add(-365 * 24 * time.Hour): "2025-12-31",
	} {
		if got := s.day(at); got != want {
			t.Errorf("%s: %q, want %q", at, got, want)
		}
	}
}
