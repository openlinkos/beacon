package store

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// TestOfRun: a run is found exactly, and an alert's runs by its id whole.
func TestOfRun(t *testing.T) {
	for _, c := range []struct {
		run, wanted, alert string
		want               bool
	}{
		{"", "", "", true}, {"a1/d1", "", "", true}, {"a1/d1", "a1/d1", "", true}, {"a1/d1", "a1/d", "", false}, {"a1/d1", "A1/d1", "", false},
		{"a1/d1", "", "a1", true}, {"a1x/d1", "", "a1", false}, {"a1", "", "a1", false}, {"", "", "a1", false},
		{"a1/d1", "a1/d1", "a1", true}, {"a1/d1", "a1/d2", "a1", false}, {"a2/d1", "a2/d1", "a1", false},
	} {
		if got := OfRun(c.run, c.wanted, c.alert); got != c.want {
			t.Errorf("%q, for the run %q and the alert %q: %v", c.run, c.wanted, c.alert, got)
		}
		if got := (RecordFilter{Run: c.wanted, Alert: c.alert}).Running(CommandRecord{Run: c.run}); got != c.want {
			t.Errorf("a command that runs, of %q, for the run %q and the alert %q: %v", c.run, c.wanted, c.alert, got)
		}
	}
}

// TestRecordsOfRun: the logs give the records OfRun takes, and no other: not one whose reason, command or target
// says the words.
func TestRecordsOfRun(t *testing.T) {
	s, _ := open(t)
	runs := []string{"a1/d1", "a1/d2", "a1x/d1", "a1", "A1/d1", "own", ""}
	for i, run := range runs {
		reason, name := `as "run":"a1/d1" did`, fmt.Sprint("n", i)
		for _, err := range []error{
			s.RecordCommand(CommandRecord{Session: "20261203-101500-abcdef-1", Machine: "web", Command: name, Run: run, Reason: reason}),
			s.RecordTransfer(TransferRecord{Session: "20261203-101500-abcdef-1", Machine: "web", Path: name, Run: run, Reason: reason}),
			s.Audit(AuditEntry{Action: "test", Target: name, Run: run, Reason: reason}),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, f := range []struct{ run, alert string }{{"a1/d1", ""}, {"a1", ""}, {"own", ""}, {"", "a1"}, {"", "a1x"}, {"", "own"}, {"a1/d2", "a1"}, {"own", "a1"}, {`a1/d1","reason":"as`, ""}, {"%", ""}, {"", ""}} {
		var want, cs, ts, as []string
		for i, run := range slices.Backward(runs) {
			if OfRun(run, f.run, f.alert) {
				want = append(want, fmt.Sprint("n", i))
			}
		}
		commands, _, err := s.CommandRecords(RecordFilter{Run: f.run, Alert: f.alert})
		transfers, _, err2 := s.TransferRecords(RecordFilter{Run: f.run, Alert: f.alert})
		entries, _, err3 := s.AuditQuery(AuditFilter{Run: f.run, Alert: f.alert, Action: "test"})
		if err != nil || err2 != nil || err3 != nil {
			t.Fatal(err, err2, err3)
		}
		for _, c := range commands {
			cs = append(cs, c.Command)
		}
		for _, x := range transfers {
			ts = append(ts, x.Path)
		}
		for _, e := range entries {
			as = append(as, e.Target)
		}
		slices.Sort(want)
		slices.Sort(cs) // commands are listed by when they began
		slices.Sort(ts)
		slices.Sort(as)
		if !slices.Equal(cs, want) || !slices.Equal(ts, want) || !slices.Equal(as, want) {
			t.Errorf("%+v: commands %q, transfers %q, entries %q, want %q", f, cs, ts, as, want)
		}
	}
}

// TestRecordedSince: the sign-ins and the sessions have a place in the order they were recorded, by number or
// from a time on, and what was recorded after it is read from there.
func TestRecordedSince(t *testing.T) {
	s, _ := open(t)
	now := time.Now().UTC().Truncate(time.Second)
	if n, err := s.SessionHead(); err != nil || n != 0 {
		t.Fatalf("before the first session: %d %v", n, err)
	}
	if got, total, err := s.SignIns(SignInFilter{Resume: true}); err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("before the first sign-in: %v %d %v", got, total, err)
	}
	for i := range 4 {
		at := now.Add(time.Duration(i-4) * time.Hour)
		if err := s.RecordSignIn(SignIn{Time: at, Username: "bob", Detail: fmt.Sprint("n", i)}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutSession(SessionRecord{ID: at.Format(sessionStamp) + "-abcdef-1", Started: at}); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		at     func(time.Time) (uint64, error)
		head   func() (uint64, error)
		before time.Time
		want   uint64
	}{
		"sign-ins": {s.SignInBefore, s.SignInHead, now.Add(-2 * time.Hour), 2}, "sessions": {s.SessionBefore, s.SessionHead, now.Add(-2 * time.Hour), 2},
		"every sign-in": {s.SignInBefore, s.SignInHead, now.Add(-9 * time.Hour), 0}, "every session": {s.SessionBefore, s.SessionHead, now.Add(-9 * time.Hour), 0},
		"no sign-in": {s.SignInBefore, s.SignInHead, now, 4}, "no session": {s.SessionBefore, s.SessionHead, now, 4},
	} {
		at, err := c.at(c.before)
		head, err2 := c.head()
		if err != nil || err2 != nil || at != c.want || head != 4 {
			t.Errorf("%s: %d of %d, want %d of 4 (%v, %v)", name, at, head, c.want, err, err2)
		}
	}
	got, total, err := s.SignIns(SignInFilter{Resume: true, After: 1, MaxSeq: 3, Limit: 1})
	if err != nil || total != 2 || len(got) != 1 || got[0].Detail != "n1" {
		t.Errorf("after the first sign-in, up to the third: %+v of %d, %v", got, total, err)
	}
	if got, total, err := s.SignIns(SignInFilter{Resume: true, After: 4, MaxSeq: 4}); err != nil || total != 0 || len(got) != 0 {
		t.Errorf("after the last sign-in: %+v of %d, %v", got, total, err)
	}
}
