package store

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCommandRecordDuration: a command that ended and a statement whose answer was read say how long they
// took, under a millisecond as 0; a record whose duration is not known leaves it out.
func TestCommandRecordDuration(t *testing.T) {
	zero, rows := 0, int64(1)
	for _, c := range []struct {
		rec  CommandRecord
		want string
	}{
		{CommandRecord{Kind: KindSQL, Rows: &rows}, `"duration_ms":0`},
		{CommandRecord{Kind: KindSQL, Error: "42703 column \"bad\" does not exist"}, `"duration_ms":0`},
		{CommandRecord{Kind: "exec", Exit: &zero}, `"duration_ms":0`},
		{CommandRecord{Kind: KindSQL, Rows: &rows, Ms: 12}, `"duration_ms":12`},
		{CommandRecord{Kind: KindSQL}, ""},
		{CommandRecord{Kind: "shell"}, ""},
		{CommandRecord{Kind: "exec", Error: "not run: the machine did not accept it"}, ""},
	} {
		b, err := json.Marshal(c.rec)
		if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		if strings.Count(got, "duration_ms") > 1 || c.want != "" && !strings.Contains(got, c.want) || c.want == "" && strings.Contains(got, "duration_ms") {
			t.Errorf("%+v: %s", c.rec, got)
		}
		var back CommandRecord
		if err := json.Unmarshal(b, &back); err != nil || back.Ms != c.rec.Ms || back.Kind != c.rec.Kind {
			t.Errorf("read back: %+v %v", back, err)
		}
	}
}

// TestCommandRecordFilters: the command records come newest first by when they started, whenever they
// were written, with the filters a list has; a command that runs still is selected by the same ones.
func TestCommandRecordFilters(t *testing.T) {
	s, now := openTest(t)
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute).UTC() }
	zero, one := 0, 1
	s1, s2 := now.UTC().Format("20060102-150405")+"-aaaaaa-1", now.UTC().Format("20060102-150405")+"-bbbbbb-1"
	for _, r := range []CommandRecord{
		{Time: at(2), Session: s1, Actor: "alice", Person: "alice", Via: "console", Kind: "shell", Machine: "web", Account: "deploy", Command: "ls\n  -l", Within: "sudo -i", Exit: &zero},
		{Time: at(1), Session: s1, Actor: "alice", Person: "alice", Via: "console", Kind: "shell", Machine: "web", Account: "deploy", Command: "sudo -i", Exit: &one}, // ended last
		{Time: at(3), Session: s2, Actor: "alice / claude", Person: "alice", Agent: "claude", Via: "api", Kind: "exec", Machine: "db", Account: "root", Command: "uptime", Error: "not run: no"},
		{Time: at(4), Session: s2, Actor: "bob", Person: "bob", Via: "console", Kind: "job", Machine: "db", Account: "root", Command: "uptime", Exit: &zero},
		{Time: at(5), Session: s2, Actor: "bob", Person: "bob", Via: "console", Kind: KindBeacon, Machine: "web", Account: "root", Command: "getent passwd", Exit: &zero},
	} {
		if err := s.RecordCommand(r); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		f    RecordFilter
		want []uint64
	}{
		"all":                    {RecordFilter{}, []uint64{5, 4, 3, 1, 2}},
		"no job, none of Beacon": {RecordFilter{Exclude: []string{"job", KindBeacon}}, []uint64{3, 1, 2}},
		"excluded and asked for": {RecordFilter{Exclude: []string{"job"}, Kind: "job"}, nil},
		"an account":             {RecordFilter{Account: "root"}, []uint64{5, 4, 3}},
		"a part of an account":   {RecordFilter{Account: "roo"}, nil},
		"a session":              {RecordFilter{Session: s1}, []uint64{1, 2}},
		"a session by no id":     {RecordFilter{Session: `x","account":"root`}, nil},
		"failed":                 {RecordFilter{Failed: true}, []uint64{3, 2}},
		"by an agent's name":     {RecordFilter{By: "claude"}, []uint64{3}},
		"by a person":            {RecordFilter{By: "alice"}, []uint64{3, 1, 2}},
		"written before":         {RecordFilter{MaxSeq: 2}, []uint64{1, 2}},
		"started in between":     {RecordFilter{From: at(2), To: at(3)}, []uint64{3, 1}},
	} {
		got, total, err := s.CommandRecords(c.f)
		if err != nil {
			t.Fatal(name, err)
		}
		var seqs []uint64
		for _, r := range got {
			seqs = append(seqs, r.Seq)
			r.Exit, r.Error = nil, ""
			if !c.f.Failed && c.f.MaxSeq == 0 && !c.f.Running(r) {
				t.Errorf("%s: selects %d, but not as it ran", name, r.Seq)
			}
		}
		if !slices.Equal(seqs, c.want) || total != len(c.want) {
			t.Errorf("%s: %v of %d, want %v", name, seqs, total, c.want)
		}
	}
	// with the session's own record, whose machine and end bound the search
	if err := s.PutSession(SessionRecord{ID: s1, Machine: "web", Started: at(0), Ended: at(2)}); err != nil {
		t.Fatal(err)
	}
	for want, f := range map[string]RecordFilter{"2": {Session: s1}, "0": {Session: s1, Machine: "db"}, "1": {Session: s1, To: at(1)}} {
		if _, total, err := s.CommandRecords(f); err != nil || strconv.Itoa(total) != want {
			t.Errorf("a session on record: %d %v, want %s", total, err, want)
		}
	}
	first, _ := s.CommandRecord(1)
	if first.Within != "sudo -i" || first.Command != "ls\n  -l" || !first.Time.Equal(at(2)) || s.LastCommand() != 5 {
		t.Errorf("a record as it was written: %+v, the last %d", first, s.LastCommand())
	}
	for name, f := range map[string]RecordFilter{"failed": {Failed: true}, "excluded": {Exclude: []string{"shell"}}, "another machine": {Machine: "db"},
		"another account": {Account: "root"}, "another session": {Session: s2}, "other text": {Search: "uptime"}, "earlier": {To: at(1)}, "later": {From: at(3)},
		"someone else": {By: "bob"}, "a risk": {Risk: "high"}} {
		if f.Running(first) {
			t.Errorf("%s: a running command it does not select", name)
		}
	}
	if !(RecordFilter{Search: "LS"}).Running(first) {
		t.Error("a search takes one case for the other")
	}
}
