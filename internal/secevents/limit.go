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
//
// The ports a collector says were listening when it started (Event.Initial) come all at once and are no burst
// of the machine's: they have a budget of their own, 1024 at once and one more every minute, and take nothing
// from the ordinary one. One that joined an alert takes from the reserve first, as any event does.
//
// An event that has an id is kept once (recent, and the list itself): one that comes again is counted apart,
// as a duplicate, and spends nothing.
const (
	ordinaryBurst = 2000
	ordinaryEvery = 2 * time.Second
	reserveBurst  = 200
	reserveEvery  = 20 * time.Second
	initialBurst  = 1024
	initialEvery  = time.Minute

	maxRecent = 1024 // ids of one machine's latest events that are remembered, with what was judged of each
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

type budget struct{ ordinary, reserve, initial bucket }

// take reports whether one more event of the machine is kept; notable says that it joined an alert, initial
// that it is a port that listened when the collector started.
func (b *budget) take(notable, initial bool, now time.Time) bool {
	if notable && b.reserve.take(reserveBurst, reserveEvery, now) {
		return true
	}
	if initial {
		return b.initial.take(initialBurst, initialEvery, now)
	}
	return b.ordinary.take(ordinaryBurst, ordinaryEvery, now)
}

// verdict is what was judged of an event: the alert it joined, and whether the event is in the list.
type verdict struct {
	alert, severity string
	kept            bool
}

// recent are the ids of a machine's latest events, so that one the collector sends again is neither judged
// nor kept a second time. It is not kept over a restart: the list says then whether an event is in it, and an
// event that was judged and not kept before the restart is judged once more.
type recent struct {
	of    map[string]verdict
	order []string // the ids, oldest first
}

func (r *recent) put(id string, v verdict) {
	if r.of == nil {
		r.of = map[string]verdict{}
	}
	if _, had := r.of[id]; !had {
		if len(r.order) >= maxRecent {
			delete(r.of, r.order[0])
			r.order = r.order[1:]
		}
		r.order = append(r.order, id)
	}
	r.of[id] = v
}

// Dropped counts the events of a machine that were not kept, for one reason: its kind (login, process, port,
// file) when the machine sent more than its budget, invalid for what is no event of a known kind, old for one
// from before what is kept.
type Dropped struct {
	Count uint64    `json:"count"`
	Since time.Time `json:"since"`
	Last  time.Time `json:"last"`
}
