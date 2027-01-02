package secevents

import "time"

// How many events of one machine are kept. A machine that sends more than its budget, by a fault or because
// somebody on it means to fill the database or to bury an event under many, has the rest left out of the list
// and counted (Dropped). The detections saw them all the same.
//
// A machine has two budgets. Every event takes from the ordinary one: 2000 at once, refilled by one every two
// seconds, which is 43 200 a day. An event that joined an alert takes from a reserve first (200 at once, one
// more every twenty seconds), so that a flood of ordinary events does not keep the ones that matter out of
// the list. The budgets are as full as can be after a restart.
const (
	ordinaryBurst = 2000
	ordinaryEvery = 2 * time.Second
	reserveBurst  = 200
	reserveEvery  = 20 * time.Second
)

type bucket struct {
	spent float64 // of the burst
	at    time.Time
}

func (b *bucket) take(burst int, every time.Duration, now time.Time) bool {
	if !b.at.IsZero() && now.After(b.at) {
		b.spent = max(0, b.spent-float64(now.Sub(b.at))/float64(every))
	}
	b.at = now
	if b.spent+1 > float64(burst) {
		return false
	}
	b.spent++
	return true
}

type budget struct{ ordinary, reserve bucket }

// take reports whether one more event of the machine is kept; notable says that it joined an alert.
func (b *budget) take(notable bool, now time.Time) bool {
	if notable && b.reserve.take(reserveBurst, reserveEvery, now) {
		return true
	}
	return b.ordinary.take(ordinaryBurst, ordinaryEvery, now)
}

// Dropped counts the events of a machine that were not kept, for one reason: its kind (login, process, port,
// file) when the machine sent more than its budget, invalid for what is no event of a known kind, old for one
// from before what is kept.
type Dropped struct {
	Count uint64    `json:"count"`
	Since time.Time `json:"since"`
	Last  time.Time `json:"last"`
}
