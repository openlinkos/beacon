package bridge

import "context"

// A timeline read by After, for a supervisor that comes back for what it has not seen: the records, read as the
// activity callbacks read them (activity_read.go), and what has no sequence (alerts, changes, monitors) by when
// Beacon learned of it. TimelinePage.Resume is the next After.

// pageAfter reads what was recorded since the place s.follow is at, in that order, at most s.limit events.
func (b *Bridge) pageAfter(ctx context.Context, s *scope) (TimelinePage, error) {
	f := s.follow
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
	read := b.readRecorded(ctx, s, byTime)
	return TimelinePage{Window: Window{From: s.from, To: b.now().UTC()}, Kinds: s.kindList(), Events: read.Events, Resume: read.Resume, More: read.More,
		Untrusted: read.Untrusted}, nil
}
