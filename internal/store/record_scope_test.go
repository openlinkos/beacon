package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/events"
)

// TestRecordsOfAnEarlierEnrolment: a machine, a cluster or a database added again under a name that was
// used before shows whoever covers it only what was done since then, in every way the records are read;
// what was done on the one before stays an owner's, and theirs who cover every machine, whose sessions
// they see too (SessionAccess.Visible).
func TestRecordsOfAnEarlierEnrolment(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "carol", "oncall")
	invite(t, s, "dave", "oncall")
	if _, err := s.DeleteAccessRule(EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	add := func() {
		t.Helper()
		if _, err := s.RegisterMachine(Machine{Name: "edge-1", User: "beacon", Added: *now}, nil, "api"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.AddCluster(Cluster{Name: "prod", Server: "https://k8s.example.com", Credential: CredentialToken, Sealed: []byte("sealed")}, false, "alice", "api", nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.AddDatabase(Database{Name: "orders", Engine: DatabasePostgres, Address: "db.example.com:5432", Accounts: []DatabaseAccount{{Name: "ro"}}}, false, "alice", "api", nil); err != nil {
			t.Fatal(err)
		}
	}
	targets := []string{"edge-1", ClusterTarget("prod"), DatabaseTarget("orders")}
	work := func(what string) (out []SessionRecord) {
		t.Helper()
		for i, target := range targets {
			r := SessionRecord{ID: now.UTC().Format("20060102-150405") + "-aaaaa" + string(rune('a'+i)) + "-1", Agent: "alice", Machine: target, Kind: "exec", Started: *now, Ended: now.Add(time.Second)}
			if m, ok := s.Machine(target); ok {
				r.MachineRegistration = m.Registration()
			}
			if err := s.PutSession(r); err != nil {
				t.Fatal(err)
			}
			if err := s.RecordCommand(CommandRecord{Time: *now, Session: r.ID, Actor: "alice", Via: "api", Kind: "exec", Machine: target, Command: what}); err != nil {
				t.Fatal(err)
			}
			if err := s.RecordTransfer(TransferRecord{Time: *now, Session: r.ID, Actor: "alice", Via: "api", Machine: target, Operation: TransferUpload, Path: "/" + what, Result: TransferOK}); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	add()
	*now = now.Add(time.Hour)
	before := work("before")
	*now = now.Add(time.Hour)
	if err := s.DeleteMachine("edge-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteCluster("prod", "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteDatabase("orders", "alice", "api", nil); err != nil {
		t.Fatal(err)
	}
	add()
	for _, r := range []AccessRule{
		{Name: "carol: these", Subjects: []Subject{{Kind: SubjectPerson, Name: "carol"}}, Machines: MachineSelector{Names: []string{"edge-1"}},
			Clusters: MachineSelector{Names: []string{"prod"}}, Databases: MachineSelector{Names: []string{"orders"}}},
		{Name: "dave: every machine", Subjects: []Subject{{Kind: SubjectPerson, Name: "dave"}}, Machines: MachineSelector{All: true}},
	} {
		if _, _, err := s.SaveAccessRule(r, 0, "alice", "api", nil); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(time.Hour)
	since := work("since")
	sessions := slices.Concat(before, since)

	for _, c := range []struct {
		who, session  string
		before, since []string // on which of the targets each is seen
	}{
		{"alice", "an owner", targets, targets},
		{"carol", "with the three", nil, targets},
		{"dave", "with every machine", targets[:1], targets[:1]},
	} {
		p, _ := s.AccountPrincipal(c.who)
		want := map[string][]string{"before": c.before, "since": c.since}
		is := func(how string, got map[string][]string) {
			t.Helper()
			for _, what := range []string{"before", "since"} {
				slices.Sort(got[what])
				w := slices.Sorted(slices.Values(want[what]))
				if !slices.Equal(got[what], w) {
					t.Errorf("%s, %s: %s of what was done %s: %v, want %v", c.who, c.session, how, what, got[what], w)
				}
			}
		}
		access := s.SessionAccess(p)
		got := map[string][]string{}
		for _, r := range before {
			if access.Visible(r) {
				got["before"] = append(got["before"], r.Machine)
			}
		}
		for _, r := range since {
			if access.Visible(r) {
				got["since"] = append(got["since"], r.Machine)
			}
		}
		is("sessions", got)

		scope, ok := s.RecordScope(p)
		if !ok {
			t.Fatalf("%s reads no records", c.who)
		}
		got = map[string][]string{}
		commands, n, err := s.CommandRecordsOn(RecordFilter{}, scope)
		if err != nil || n != len(commands) {
			t.Fatalf("%d of %d, %v", len(commands), n, err)
		}
		for _, r := range commands {
			got[r.Command] = append(got[r.Command], r.Machine)
		}
		is("command records", got)

		got = map[string][]string{}
		transfers, n, err := s.TransferRecordsOn(RecordFilter{}, scope)
		if err != nil || n != len(transfers) {
			t.Fatalf("%d of %d, %v", len(transfers), n, err)
		}
		for _, r := range transfers {
			got[r.Path[1:]] = append(got[r.Path[1:]], r.Machine)
		}
		is("file transfers", got)

		got = map[string][]string{}
		counts, err := s.CommandsOf(context.Background(), sessions, scope)
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range sessions {
			if counts[r.ID] > 0 {
				got[[]string{"before", "since"}[i/len(targets)]] = append(got[[]string{"before", "since"}[i/len(targets)]], r.Machine)
			}
		}
		is("the sessions' numbers of commands", got)

		start := before[0].Started
		for how, tallies := range map[string]func() ([]events.Tally, error){
			"commands counted": func() ([]events.Tally, error) {
				return s.CommandTallies(context.Background(), scope, nil, start, *now, time.Hour)
			},
			"transfers counted": func() ([]events.Tally, error) {
				return s.TransferTallies(context.Background(), scope, start, *now, time.Hour)
			},
		} {
			ts, err := tallies()
			if err != nil {
				t.Fatal(err)
			}
			got = map[string][]string{}
			for _, x := range ts {
				what := "since"
				if x.Slot == 0 {
					what = "before"
				}
				got[what] = append(got[what], x.Object)
			}
			is(how, got)
		}
	}
}
