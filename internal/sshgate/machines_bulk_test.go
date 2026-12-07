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
	if chat := e.bot.all(); strings.Count(chat, "claude-code changed the groups or labels of 2 machines: web-1, web-2") != 1 {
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
