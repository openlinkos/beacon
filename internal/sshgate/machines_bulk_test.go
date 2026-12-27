package sshgate

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestChangeMachines checks a change of several machines at once: each machine checked as the change to
// one is (a core machine only by an owner), each recorded as its own version and audit entry, the others
// going on past one refused, and the chat told once.
func TestChangeMachines(t *testing.T) {
	t.Parallel()
	e := setup(t, "status:read", "machines:ssh", "machines:write")
	who := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	cli := Actor{Name: "ada", Via: "cli"}
	for _, m := range []store.Machine{
		{Name: "web-1", Address: "127.0.0.1:1", User: "beacon", Labels: map[string]string{"env": "dev", "old": "yes"}},
		{Name: "web-2", Address: "127.0.0.1:2", User: "beacon"},
		{Name: "core-1", Address: "127.0.0.1:3", User: "beacon", Critical: true},
	} {
		if err := e.st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	web, err := e.g.SaveMachineGroup(t.Context(), cli, store.MachineGroup{Name: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	audited := len(e.st.AuditLog(1000))

	results, err := e.g.ChangeMachines(t.Context(), who, MachinesChange{Machines: []string{"web-2", "web-1", "core-1", "web-1", "nope"},
		AddGroups: []string{web.ID}, SetLabels: map[string]string{"env": "prod"}, RemoveLabels: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]MachineResult{}
	for _, r := range results {
		byName[r.Machine] = r
	}
	if len(results) != 4 || !byName["web-1"].OK || !byName["web-1"].Changed || !byName["web-2"].OK ||
		byName["core-1"].OK || byName["core-1"].Code != "machine.forbidden" || byName["nope"].Code != "machine.not_found" {
		t.Fatalf("results: %+v", results)
	}
	m1, _ := e.st.Machine("web-1")
	if !maps.Equal(m1.Labels, map[string]string{"env": "prod"}) || !slices.Equal(m1.Groups, []string{web.ID}) {
		t.Errorf("web-1 after the change: %v %v", m1.Labels, m1.Groups)
	}
	if core, _ := e.st.Machine("core-1"); len(core.Groups) != 0 {
		t.Error("a core machine changed by someone who is not an owner")
	}
	audit := e.st.AuditLog(1000)[:len(e.st.AuditLog(1000))-audited]
	if len(audit) != 2 {
		t.Errorf("one audit entry per machine changed: %+v", audit)
	}
	e.g.echo.flush(t.Context(), true)
	if chat := e.bot.all(); strings.Count(chat, "claude-code changed 2 machines: web-1, web-2") != 1 {
		t.Errorf("the chat: %s", chat)
	}

	// a machine already as asked is left as it is
	again, err := e.g.ChangeMachines(t.Context(), who, MachinesChange{Machines: []string{"web-1"}, AddGroups: []string{web.ID}})
	if err != nil || !again[0].OK || again[0].Changed {
		t.Errorf("a change already made: %+v %v", again, err)
	}
	if _, err := e.g.ChangeMachines(t.Context(), who, MachinesChange{Machines: []string{"web-1"}, AddGroups: []string{"nowhere"}}); !errors.Is(err, ErrNoGroup) {
		t.Error("a group that is none was taken")
	}
	for _, bad := range []MachinesChange{
		{},
		{Machines: []string{"web-1"}},
		{Machines: []string{"web-1"}, Remove: true, RemoveLabels: []string{"env"}},
	} {
		if _, err := e.g.ChangeMachines(t.Context(), who, bad); ErrorCode(err) != "bad_input" {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	// removal, each machine as its own
	results, err = e.g.ChangeMachines(t.Context(), who, MachinesChange{Machines: []string{"web-1", "web-2", "core-1"}, Remove: true})
	if err != nil || !results[2].OK || !results[1].OK || results[0].Code != "machine.forbidden" {
		t.Fatalf("removal: %+v %v", results, err)
	}
	if _, ok := e.st.Machine("web-1"); ok {
		t.Error("web-1 was not removed")
	}
	if _, ok := e.st.Machine("core-1"); !ok {
		t.Error("a core machine removed by someone who is not an owner")
	}
}

// TestChangeMachinesAccountsAndNote checks accounts and a note given to several machines at once: only a
// person changes accounts, an owner a core machine's; an account a machine has stays as it is; a machine
// keeps at least one account, and the first left is its default when its default goes; each machine is
// its own version and audit entry.
func TestChangeMachinesAccountsAndNote(t *testing.T) {
	t.Parallel()
	e := setup(t, "status:read", "machines:ssh", "machines:write")
	alice, bob := e.people(t)
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	for _, m := range []store.Machine{
		{Name: "web-1", Address: "127.0.0.1:1", User: "beacon", Note: "old"},
		{Name: "web-2", Address: "127.0.0.1:2", User: "beacon", Accounts: []store.MachineAccount{{Name: "beacon"}, {Name: "deploy", Note: "kept"}}},
		{Name: "core-1", Address: "127.0.0.1:3", User: "beacon", Critical: true},
	} {
		if err := e.st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	add := MachinesChange{Machines: []string{"web-1", "web-2", "core-1"}, AddAccounts: []store.MachineAccount{{Name: "deploy", Note: " releases "}}}

	byName := func(results []MachineResult) map[string]MachineResult {
		out := map[string]MachineResult{}
		for _, r := range results {
			out[r.Machine] = r
		}
		return out
	}
	// a token changes no machine's accounts, and its refusal says why for each; web-2 is as asked already
	results, err := e.g.ChangeMachines(t.Context(), agent, add)
	if r := byName(results); err != nil || r["web-1"].Code != "machine.forbidden" || r["core-1"].Code != "machine.forbidden" || !r["web-2"].OK {
		t.Fatalf("a token adding accounts: %+v %v", results, err)
	}
	// an operator adds to the machines that are not core; web-2 has deploy already, as it is
	audited := len(e.st.AuditLog(1000))
	results, err = e.g.ChangeMachines(t.Context(), bob, add)
	if r := byName(results); err != nil || !r["web-1"].Changed || !r["web-2"].OK || r["web-2"].Changed || r["core-1"].Code != "machine.forbidden" {
		t.Fatalf("an operator adding deploy: %+v %v", results, err)
	}
	if m, _ := e.st.Machine("web-1"); !slices.Equal(m.AccountList(), []store.MachineAccount{{Name: "beacon"}, {Name: "deploy", Note: "releases"}}) {
		t.Errorf("web-1's accounts: %+v", m.AccountList())
	}
	if m, _ := e.st.Machine("web-2"); m.AccountList()[1].Note != "kept" {
		t.Errorf("web-2's own deploy changed: %+v", m.AccountList())
	}
	if got := len(e.st.AuditLog(1000)) - audited; got != 1 {
		t.Errorf("audit entries for one machine changed: %d", got)
	}
	// an owner sets a note on all three, and gives the core machine deploy too
	note := " batch "
	results, err = e.g.ChangeMachines(t.Context(), alice, MachinesChange{Machines: []string{"web-1", "web-2", "core-1"}, Note: &note, AddAccounts: add.AddAccounts})
	if err != nil || slices.ContainsFunc(results, func(r MachineResult) bool { return !r.OK || !r.Changed }) {
		t.Fatalf("an owner's note: %+v %v", results, err)
	}
	for _, name := range []string{"web-1", "web-2", "core-1"} {
		if m, _ := e.st.Machine(name); m.Note != "batch" || !m.HasAccount("deploy") {
			t.Errorf("%s: note %q accounts %v", name, m.Note, m.AccountNames())
		}
	}
	// taking the default away leaves the first left as the default; taking every account away is refused
	results, err = e.g.ChangeMachines(t.Context(), bob, MachinesChange{Machines: []string{"web-1"}, RemoveAccounts: []string{"beacon"}})
	if m, _ := e.st.Machine("web-1"); err != nil || !results[0].Changed || m.User != "deploy" || len(m.AccountNames()) != 1 {
		t.Errorf("the default taken away: %+v %v %+v", results, err, m)
	}
	results, err = e.g.ChangeMachines(t.Context(), bob, MachinesChange{Machines: []string{"web-1"}, RemoveAccounts: []string{"deploy"}})
	if err != nil || results[0].OK || results[0].Code != "bad_input" {
		t.Errorf("the last account taken away: %+v %v", results, err)
	}
	empty := ""
	if results, err = e.g.ChangeMachines(t.Context(), bob, MachinesChange{Machines: []string{"web-2"}, Note: &empty}); err != nil || !results[0].Changed {
		t.Errorf("clearing a note: %+v %v", results, err)
	}
	if m, _ := e.st.Machine("web-2"); m.Note != "" {
		t.Errorf("web-2's note: %q", m.Note)
	}
	for _, bad := range []MachinesChange{
		{Machines: []string{"web-1"}, AddAccounts: []store.MachineAccount{{Name: "Not An Account"}}},
		{Machines: []string{"web-1"}, AddAccounts: []store.MachineAccount{{Name: "ops"}}, RemoveAccounts: []string{"ops"}},
		{Machines: []string{"web-1"}, AddAccounts: []store.MachineAccount{{Name: "ops", Note: "two\nlines"}}},
		{Machines: []string{"web-1"}, Note: &empty, Remove: true},
	} {
		if _, err := e.g.ChangeMachines(t.Context(), bob, bad); ErrorCode(err) != "bad_input" {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
