package events

import (
	"testing"
	"time"
)

// TestRecordedOrder: read by Recorded, what was written later comes later, whatever time it carries; Before
// is the place before everything of a time on, and Head after everything, records pruned since included.
func TestRecordedOrder(t *testing.T) {
	f := open(t, Options{})
	if head, err := f.log.Head(); err != nil || head != 0 {
		t.Fatalf("an empty log: %d %v", head, err)
	}
	if at, err := f.log.Before(f.now); err != nil || at != 0 {
		t.Fatalf("before a time in an empty log: %d %v", at, err)
	}
	for _, ago := range []time.Duration{time.Hour, 10 * time.Minute, 2 * time.Hour, time.Minute} { // the third ran long
		if _, err := f.log.Append(Event{Time: f.now.Add(-ago), Actor: "alice", Action: "run"}); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := f.log.Query(Filter{Recorded: true, MinSeq: 2, MaxSeq: 4, Limit: 2})
	if err != nil || len(got) != 2 || got[0].Seq != 2 || got[1].Seq != 3 {
		t.Fatalf("after the first: %+v %v", got, err)
	}
	for ago, want := range map[time.Duration]uint64{3 * time.Hour: 0, 30 * time.Minute: 1, 5 * time.Minute: 3, 0: 4} {
		if at, err := f.log.Before(f.now.Add(-ago)); err != nil || at != want {
			t.Errorf("before %s ago: %d %v, want %d", ago, at, err, want)
		}
	}
	if head, _ := f.log.Head(); head != 4 {
		t.Errorf("head %d", head)
	}
}
