package sshgate

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAccountTemplates checks an account template from start to end: added and changed as machines are,
// applied to machines by name, group and label, each machine checked and recorded as its own change
// (a token changes no accounts, an operator no core machine), its machines those with its account, and
// removed without touching them.
func TestAccountTemplates(t *testing.T) {
	e := setup(t, "status:read", "machines:ssh", "machines:write")
	alice, bob := e.people(t)
	token := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	ctx := t.Context()
	web, err := e.g.SaveMachineGroup(ctx, Actor{Name: "ada", Via: "cli"}, store.MachineGroup{Name: "Web"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.Machine{
		{Name: "web-1", Address: "127.0.0.1:1", User: "beacon", Groups: []string{web.ID}},
		{Name: "web-2", Address: "127.0.0.1:2", User: "beacon", Groups: []string{web.ID}},
		{Name: "db-1", Address: "127.0.0.1:3", User: "beacon", Labels: map[string]string{"role": "db"}},
		{Name: "core-1", Address: "127.0.0.1:4", User: "beacon", Labels: map[string]string{"role": "db"}, Critical: true},
	} {
		if err := e.st.PutMachine(m); err != nil {
			t.Fatal(err)
		}
	}

	// added, and changed, by whoever changes machines; root only on the host; a name taken refused
	tpl, err := e.g.SaveAccountTemplate(ctx, bob, store.AccountTemplate{Name: "deploy", Note: " releases the site "}, true)
	if err != nil || tpl.Note != "releases the site" || tpl.CreatedBy != "bob" || len(tpl.Machines) != 0 {
		t.Fatalf("added: %+v %v", tpl, err)
	}
	if _, err := e.g.SaveAccountTemplate(ctx, bob, store.AccountTemplate{Name: "deploy"}, true); ErrorCode(err) != "bad_input" {
		t.Errorf("a name taken: %v", err)
	}
	if _, err := e.g.SaveAccountTemplate(ctx, alice, store.AccountTemplate{Name: "root"}, true); !errors.Is(err, ErrForbidden) {
		t.Errorf("root by a person: %v", err)
	}
	if _, err := e.g.SaveAccountTemplate(ctx, bob, store.AccountTemplate{Name: "Not An Account"}, true); ErrorCode(err) != "bad_input" {
		t.Errorf("a name that is no account's: %v", err)
	}
	if _, err := e.g.SaveAccountTemplate(ctx, bob, store.AccountTemplate{Name: "ghost", Note: "x"}, false); !errors.Is(err, ErrNoTemplate) {
		t.Errorf("a template changed that is none: %v", err)
	}
	if tpl, err = e.g.SaveAccountTemplate(ctx, bob, store.AccountTemplate{Name: "deploy", Note: "deploys"}, false); err != nil || tpl.Note != "deploys" || tpl.UpdatedBy != "bob" {
		t.Errorf("its note changed: %+v %v", tpl, err)
	}

	// applied: a token changes no machine's accounts; an operator's reaches every machine selected but the core one
	if results, err := e.g.ApplyAccountTemplate(ctx, token, "deploy", store.MachineSelector{Groups: []string{web.ID}}); err != nil ||
		slices.ContainsFunc(results, func(r MachineResult) bool { return r.Code != "machine.forbidden" }) {
		t.Errorf("a token's: %+v %v", results, err)
	}
	audited := len(e.st.AuditLog(1000))
	results, err := e.g.ApplyAccountTemplate(ctx, bob, "deploy", store.MachineSelector{Groups: []string{web.ID}, Labels: []store.LabelSelector{{Key: "role", Value: "db"}}, Names: []string{"nope"}})
	if err != nil || len(results) != 5 {
		t.Fatalf("an operator's: %+v %v", results, err)
	}
	for _, r := range results {
		want := r.Machine != "core-1" && r.Machine != "nope"
		if r.OK != want || r.Changed != want {
			t.Errorf("%s: %+v", r.Machine, r)
		}
	}
	if m, _ := e.st.Machine("web-1"); !slices.Contains(m.AccountList(), store.MachineAccount{Name: "deploy", Note: "deploys"}) {
		t.Errorf("web-1's accounts: %+v", m.AccountList())
	}
	audit := e.st.AuditLog(1000)[:len(e.st.AuditLog(1000))-audited]
	applied := slices.IndexFunc(audit, func(a store.AuditEntry) bool { return a.Action == "account_template_apply" })
	if len(audit) != 4 || applied < 0 || !strings.Contains(audit[applied].Detail, "3 machines: db-1, web-1, web-2") {
		t.Errorf("one entry per machine and one for the template: %+v", audit)
	}
	views := e.g.AccountTemplates()
	if len(views) != 1 || !slices.Equal(views[0].Machines, []string{"db-1", "web-1", "web-2"}) {
		t.Errorf("its machines: %+v", views)
	}
	// again: every machine has it already, as it is
	results, err = e.g.ApplyAccountTemplate(ctx, alice, "deploy", store.MachineSelector{Names: []string{"web-1", "core-1"}})
	if err != nil || results[0].Machine != "core-1" || !results[0].Changed || results[1].Changed || !results[1].OK {
		t.Errorf("an owner's, again: %+v %v", results, err)
	}
	// through the bulk change, by name
	if _, err := e.g.ChangeMachines(ctx, alice, MachinesChange{Machines: []string{"web-1"}, Template: "ghost"}); !errors.Is(err, ErrNoTemplate) {
		t.Errorf("a template that is none: %v", err)
	}
	for _, sel := range []store.MachineSelector{{}, {Labels: []store.LabelSelector{{Key: "role", Value: "none"}}}} {
		if _, err := e.g.ApplyAccountTemplate(ctx, alice, "deploy", sel); ErrorCode(err) != "bad_input" {
			t.Errorf("%+v: %v", sel, err)
		}
	}
	if _, err := e.g.ApplyAccountTemplate(ctx, alice, "deploy", store.MachineSelector{Groups: []string{"nowhere"}}); !errors.Is(err, ErrNoGroup) {
		t.Errorf("a group that is none: %v", err)
	}

	// removed: the machines keep the account, and say so
	kept, err := e.g.RemoveAccountTemplate(ctx, bob, "deploy")
	if err != nil || !slices.Equal(kept, []string{"core-1", "db-1", "web-1", "web-2"}) {
		t.Errorf("removed: %v %v", kept, err)
	}
	if m, _ := e.st.Machine("web-2"); !m.HasAccount("deploy") {
		t.Error("removing the template took its account away")
	}
	if len(e.g.AccountTemplates()) != 0 {
		t.Error("the template is still there")
	}
	if _, err := e.g.RemoveAccountTemplate(ctx, bob, "deploy"); !errors.Is(err, ErrNoTemplate) {
		t.Errorf("removed twice: %v", err)
	}
	if _, err := e.g.RemoveAccountTemplate(ctx, token, "x"); !errors.Is(err, ErrNoTemplate) && !errors.Is(err, ErrForbidden) {
		t.Errorf("a token's removal: %v", err)
	}
	e.g.echo.flush(ctx, true)
	if chat := e.bot.all(); !strings.Contains(chat, "bob added account template deploy") || !strings.Contains(chat, "bob removed account template deploy; the machines keep the account") {
		t.Errorf("the chat: %s", chat)
	}
}
