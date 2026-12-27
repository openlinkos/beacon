package bridge

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
)

// A timeline read by After, for a reader that comes back for what it has not seen: a supervisor that polls,
// an agent's activity callback (activity.go). A window in time misses what is recorded after it was read: a
// command is written when it ends, under the time it began. So After follows the order things were recorded
// in. Each log is read by its sequence, and what has none (alerts, changes, monitors) by when Beacon learned
// of it, a few seconds late, so that nothing is written behind the reader. Each answer has the place it read
// to (TimelinePage.Resume), which is the next After, whatever the queries narrow it to.

// settled is how old something without a sequence is before a reader is told of it.
const settled = 3 * time.Second

// following is where a reader is: from is how far it had read each log and at how far what is kept by time,
// to and upto how far there is to read now, and looked how far this answer has read.
type following struct {
	from, to, looked store.Place
	at               cursor
	upto             time.Time
}

// place is Resume, before it is encoded.
type place struct {
	Commands  uint64 `json:"c"`
	Transfers uint64 `json:"f"`
	Audit     uint64 `json:"a"`
	SignIns   uint64 `json:"i"`
	Sessions  uint64 `json:"s"`
	Time      int64  `json:"t"`
	Rank      int    `json:"r"`
	Key       string `json:"k,omitempty"`
}

// following is the place after names: an RFC 3339 time to begin at, at most seven days back, or the resume of
// the last answer.
func (b *Bridge) following(after string) (*following, error) {
	now := b.now().UTC()
	f := &following{upto: now.Add(-settled)}
	var err error
	if f.to, err = b.d.Store.Recorded(); err != nil {
		return nil, err
	}
	bad := fmt.Errorf("%w: after is an RFC 3339 time, such as 2026-11-03T02:00:00Z, or the resume of the last answer, as it was given", ErrBadInput)
	if t, err := time.Parse(time.RFC3339, after); err == nil {
		switch t = t.UTC(); {
		case t.After(now):
			t = now
		case now.Sub(t) > MaxTimelineWindow:
			return nil, fmt.Errorf("%w: after begins at most 7 days (168h) back", ErrBadInput)
		}
		if f.from, err = b.d.Store.RecordedBefore(t); err != nil {
			return nil, err
		}
		f.at = cursor{set: true, at: t, rank: -1}
	} else {
		raw, err := base64.RawURLEncoding.DecodeString(after)
		var p place
		if err != nil || json.Unmarshal(raw, &p) != nil || p.Time <= 0 {
			return nil, bad
		}
		f.from = store.Place{Commands: p.Commands, Transfers: p.Transfers, Audit: p.Audit, SignIns: p.SignIns, Sessions: p.Sessions}
		f.at = cursor{set: true, at: time.Unix(0, p.Time).UTC(), rank: p.Rank, key: p.Key}
	}
	if !f.from.Behind(f.to) { // a database put back from a backup: what is recorded now would be skipped
		return nil, fmt.Errorf("%w: after is beyond what is recorded; begin again with a time", ErrBadInput)
	}
	f.looked = f.to
	return f, nil
}

func (f *following) resume(read store.Place, at cursor) string {
	raw, _ := json.Marshal(place{Commands: read.Commands, Transfers: read.Transfers, Audit: read.Audit, SignIns: read.SignIns, Sessions: read.Sessions,
		Time: at.at.UnixNano(), Rank: at.rank, Key: at.key})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// of is the place in the log of a source, by its rank; nil for one without.
func of(p *store.Place, rank int) *uint64 {
	switch rank {
	case rankCommand:
		return &p.Commands
	case rankFile:
		return &p.Transfers
	case rankAudit:
		return &p.Audit
	case rankSignIn:
		return &p.SignIns
	case rankSession:
		return &p.Sessions
	}
	return nil
}

// logs are the sources read by sequence.
var logs = []int{rankCommand, rankFile, rankAudit, rankSignIn, rankSession}

// inLog is what of an events log a source reads, at most n records: the window's, after the cursor, or what
// was recorded since (follow). False: nothing.
func (s *scope) inLog(rank int, c cursor, n int) (events.Filter, bool) {
	if s.follow == nil {
		f := events.Filter{From: s.from, To: s.to, Ascending: true, Limit: n}
		c.filter(rank, &f)
		return f, true
	}
	from, to := *of(&s.follow.from, rank), *of(&s.follow.to, rank)
	return events.Filter{Recorded: true, MinSeq: from + 1, MaxSeq: to, Limit: n, Uncounted: true}, from < to
}

// lookedTo notes that a query of a log gave got records, asked for at most n: with as many, there may be
// more after the last one.
func (s *scope) lookedTo(rank, got, n int, last uint64) {
	if s.follow != nil && got >= n {
		at := of(&s.follow.looked, rank)
		*at = min(*at, last)
	}
}

// unread notes that a log could not be read: the reader stays where it is in it.
func (s *scope) unread(rank int) {
	if s.follow != nil {
		*of(&s.follow.looked, rank) = *of(&s.follow.from, rank)
	}
}

// learned is when Beacon learned of e.
func (e Event) learned() time.Time {
	if e.noted.After(e.At) {
		return e.noted
	}
	return e.At
}

// pageAfter reads what was recorded since the place s.follow is at, in that order, at most s.limit events.
func (b *Bridge) pageAfter(ctx context.Context, s *scope) (TimelinePage, error) {
	f, n := s.follow, s.limit+1
	var byTime []Event
	if s.status && f.at.at.Before(f.upto) {
		for _, evs := range [][]Event{b.groupEvents(ctx, s), b.changeEvents(s, cursor{}), b.monitorEvents(s)} {
			for _, e := range evs {
				e.noted = e.learned()
				if s.wants(e.Kind) && !e.At.IsZero() && !e.noted.After(f.upto) && f.at.after(Event{At: e.noted, rank: e.rank, key: e.key}) {
					byTime = append(byTime, e)
				}
			}
		}
	}
	all := byTime
	for _, evs := range [][]Event{b.sessionEvents(ctx, s, cursor{}, n), b.commandEvents(s, cursor{}, n), b.fileEvents(s, cursor{}, n),
		b.auditLogEvents(s, n), b.signInEvents(s, cursor{}, n)} {
		slices.SortFunc(evs, func(x, y Event) int { return cmp.Compare(x.seq, y.seq) })
		var last time.Time
		for _, e := range evs {
			if e.seq > *of(&f.looked, e.rank) || !s.wants(e.Kind) {
				continue
			}
			e.noted = e.learned()
			if e.noted.Before(last) { // recorded after the one before it, whatever its time says
				e.noted = last
			}
			last, e.key = e.noted, seqKey(e.seq)
			all = append(all, e)
		}
	}
	place := func(e Event) Event { return Event{At: e.noted, rank: e.rank, key: e.key} }
	slices.SortStableFunc(all, func(x, y Event) int {
		switch {
		case less(place(x), place(y)):
			return -1
		case less(place(y), place(x)):
			return 1
		}
		return 0
	})
	read, at := f.looked, cursor{set: true, at: f.upto, rank: math.MaxInt32}
	if !f.at.at.Before(f.upto) {
		at = f.at
	}
	more := read != f.to
	if len(all) > s.limit {
		kept, left := all[:s.limit], all[s.limit:]
		more, all = true, kept
		for _, rank := range logs { // of a log that is not read out, as far as its last event kept
			mine := func(e Event) bool { return e.rank == rank && e.seq > 0 }
			if !slices.ContainsFunc(left, mine) {
				continue
			}
			*of(&read, rank) = *of(&f.from, rank)
			for _, e := range kept {
				if mine(e) {
					*of(&read, rank) = e.seq
				}
			}
		}
		if slices.ContainsFunc(left, func(e Event) bool { return e.seq == 0 }) {
			at = f.at
			for _, e := range kept {
				if e.seq == 0 {
					at = cursor{set: true, at: e.noted, rank: e.rank, key: e.key}
				}
			}
		}
	}
	for i := range all {
		all[i].Summary = summary(all[i])
	}
	if all == nil {
		all = []Event{}
	}
	return TimelinePage{Window: Window{From: s.from, To: b.now().UTC()}, Kinds: s.kindList(), Events: all, Resume: f.resume(read, at), More: more,
		Untrusted: timelineUntrusted()}, nil
}

// auditLogEvents is auditEvents for a reader that may read the operation log.
func (b *Bridge) auditLogEvents(s *scope, n int) []Event {
	if !s.status {
		return nil
	}
	return b.auditEvents(s, cursor{}, n)
}
