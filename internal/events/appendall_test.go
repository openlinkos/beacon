package events

import (
	"fmt"
	"testing"
	"time"
)

// AppendAll makes the chain that one Append after another makes, whatever the number, with one checkpoint
// when it is due, and leaves what it was given as it was.
func TestAppendAll(t *testing.T) {
	at := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	event := func(i int) Event {
		return Event{Time: at.Add(time.Duration(i) * time.Millisecond), Actor: "amy", Action: "sql", Object: "box", Detail: fmt.Sprintf("SELECT %d", i)}
	}
	one, all := open(t, Options{}).log, open(t, Options{}).log
	next := 0
	for _, n := range []int{1, 2, insertRows - 1, insertRows, insertRows + 1, 5*insertRows + 7} {
		es := make([]Event, 0, n)
		for range n {
			next++
			es = append(es, event(next))
			if _, err := one.Append(event(next)); err != nil {
				t.Fatal(err)
			}
		}
		if err := all.AppendAll(es); err != nil {
			t.Fatal(err)
		}
		if es[0].Seq != 0 || es[0].Hash != "" {
			t.Fatal("what was given is changed")
		}
	}
	want, _, err := one.Query(Filter{Limit: next + 1})
	if err != nil {
		t.Fatal(err)
	}
	got, total, err := all.Query(Filter{Limit: next + 1})
	if err != nil || total != next || len(got) != len(want) {
		t.Fatalf("%d of %d records, %v", total, next, err)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("record %d is %+v, not %+v", i, got[i], want[i])
		}
	}
	if res, err := all.Verify(); err != nil || int(res.Events) != next {
		t.Errorf("the chain: %+v, %v", res, err)
	}
	if cs, err := all.Checkpoints(); err != nil || len(cs) != 1 {
		t.Errorf("%d checkpoints, %v", len(cs), err)
	}
}
