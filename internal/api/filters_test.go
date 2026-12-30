package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// listed asks for a list and gives a field of each of its rows, in order.
func (c client) listed(token, path, list, field string) []string {
	c.t.Helper()
	code, out := c.do("GET", path, token, "")
	rows, ok := out[list].([]any)
	if code != 200 || !ok {
		c.t.Fatalf("%s: %d %v", path, code, out)
	}
	got := []string{}
	for _, r := range rows {
		s, _ := r.(map[string]any)[field].(string)
		got = append(got, s)
	}
	return got
}

// TestListsByRun: the sessions, the command records, the file transfers and the operation log are narrowed to
// one agent run, exactly, and to every run for an alert, in JSON, in CSV and with after; whoever reaches one
// machine is told of no other by it, and what is no run and no alert's id is refused.
func TestListsByRun(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	start := time.Now().Add(-time.Minute).UTC()
	runs := []string{"a1b2/d1", "a1b2/d2", "a1b2x/d1", "a1b2", "A1B2/d1", "mine", ""}
	for i, run := range append(slices.Clone(runs), "a1b2/d3") { // the last on db, the others on web
		machine, name := "web", fmt.Sprint("n", i)
		if i == len(runs) {
			machine = "db"
		}
		m, _ := e.Store.Machine(machine)
		at := time.Now().UTC()
		id := at.Format("20060102-150405") + fmt.Sprintf("-abcdef-%d", i+1)
		for _, err := range []error{
			e.Store.PutSession(store.SessionRecord{ID: id, Agent: "bob / claude", Via: "ssh", Machine: machine, MachineRegistration: m.Registration(), Kind: "exec", Command: name,
				Started: at, Ended: at, Run: run}),
			e.Store.RecordCommand(store.CommandRecord{Session: id, Actor: "bob / claude", Via: "ssh", Machine: machine, Kind: "exec", Command: name, Run: run}),
			e.Store.RecordTransfer(store.TransferRecord{Session: id, Actor: "bob / claude", Via: "ssh", Machine: machine, Operation: "upload", Path: name, Result: "ok", Run: run}),
			e.Store.Audit(store.AuditEntry{Actor: "bob / claude", Via: "ssh", Action: "test", Target: name, Run: run}),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	op := e.Token(t, "op", "status:read", "sessions:read", "machines:ssh")
	db := limited(t, e.Store, "db", store.NamedAccess("db"), "status:read", "sessions:read")
	none := limited(t, e.Store, "none", store.NamedAccess(), "status:read", "sessions:read")
	for _, l := range []struct {
		path, list, field string
		column            int  // of field in the CSV
		every             bool // whoever reads the list reads every row of it
	}{
		{"/api/v1/sessions", "sessions", "command", 9, false}, {"/api/v1/commands", "commands", "command", 10, false},
		{"/api/v1/file-transfers", "transfers", "path", 10, false}, {"/api/v1/audit", "entries", "target", 4, true},
	} {
		for query, want := range map[string]string{
			"run=a1b2/d1":             "n0",
			"run=a1b2%2Fd1":           "n0",
			"run=a1b2":                "n3",
			"run=mine":                "n5",
			"run=other":               "",
			"alert=a1b2":              "n7 n1 n0",
			"alert=a1b2x":             "n2",
			"alert=a1b":               "",
			"alert=mine":              "",
			"alert=a1b2&run=a1b2/d2":  "n1",
			"alert=a1b2&run=mine":     "",
			"alert=a1b2&limit=2":      "n7 n1",
			"run=&alert=&limit=1":     "n7",
			"alert=a1b2&person=alice": "",
			"alert=a1b2&after=" + start.Format(time.RFC3339): "n0 n1 n7", // oldest first
		} {
			if got := strings.Join(c.listed(op, l.path+"?"+query, l.list, l.field), " "); got != want {
				t.Errorf("%s?%s: %q, want %q", l.path, query, got, want)
			}
		}
		resp, body := c.get(l.path+"?format=csv&alert=a1b2", op, "")
		var got []string
		for _, row := range readCSV(t, resp, body)[1:] {
			got = append(got, row[l.column])
		}
		if !slices.Equal(got, []string{"n7", "n1", "n0"}) {
			t.Errorf("%s as CSV: %q", l.path, got)
		}
		wants := map[string]string{db: "n7", none: ""}
		if l.every {
			wants = map[string]string{db: "n7 n1 n0", none: "n7 n1 n0"}
		}
		for token, want := range wants {
			field := l.field
			if l.list == "sessions" { // with sessions:read each of them reads the details of those it sees
				field = "command"
			}
			if got := strings.Join(c.listed(token, l.path+"?alert=a1b2", l.list, field), " "); got != want {
				t.Errorf("%s for whoever does not reach web: %q, want %q", l.path, got, want)
			}
			if got := c.listed(token, l.path+"?run=a1b2/d1", l.list, field); len(got) != strings.Count(want, "n0") {
				t.Errorf("%s of a run on web, for whoever does not reach it: %q", l.path, got)
			}
		}
		for _, bad := range []string{"run=a/b/c", "run=a%22b", "run=a%20b", "run=/d1", "alert=a1b2/d1", "alert=a1b2/", "alert=a%25"} {
			for _, format := range []string{"", "&format=csv"} {
				if code, out := c.do("GET", l.path+"?"+bad+format, op, ""); code != 400 || out["code"] != "bad_input" {
					t.Errorf("%s?%s%s: %d %v", l.path, bad, format, code, out)
				}
			}
		}
	}
}

// TestAuditRunIsTheEntrysOwn: a request to a cluster is found by the run it was made for, not by what its body
// says, which not everyone who reads the log may read.
func TestAuditRunIsTheEntrysOwn(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	body := json.RawMessage(`{"metadata":{"labels":{"run":"nginx"}},"run":"a1b2/d9","machine":"web"}`)
	for i, k := range []store.KubeRequest{{Run: "a1b2/d1", Reason: "to restart it", Body: body}, {Body: body}, {Run: "nginx"}} {
		k.Cluster, k.Verb = "prod", "create"
		if err := e.Store.Audit(store.AuditEntry{Actor: "bob", Via: "api", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod"), Detail: fmt.Sprint("n", i), Kube: &k, Run: k.Run, Reason: k.Reason}); err != nil {
			t.Fatal(err)
		}
	}
	auditor := e.Token(t, "auditor", store.AuditScope, "status:read")
	for query, want := range map[string]string{"run=nginx": "n2", "run=a1b2/d9": "", "run=a1b2/d1": "n0", "alert=a1b2": "n0", "machine=web": "", "machine=cluster:prod": "n2 n1 n0"} {
		if got := strings.Join(c.listed(auditor, "/api/v1/audit?"+query, "entries", "detail"), " "); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}

// TestAuditByMachine: machine selects the operation log's entries about a machine and those of what was done on
// it, and not those about an agent, a person or a token of the same name; the details stay with whoever may
// read them.
func TestAuditByMachine(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	e.Bridge.SetVault(func(p store.Principal, entries []store.AuditEntry) []bool {
		may := make([]bool, len(entries))
		for i := range may {
			may[i] = p.Has("sessions:read")
		}
		return may
	})
	want := []string{}
	for i, a := range []struct {
		store.AuditEntry
		on bool
	}{
		{store.AuditEntry{Action: "machine_add", Target: "web"}, true},
		{store.AuditEntry{Action: "machine_update", Target: "web"}, true},
		{store.AuditEntry{Action: "machine_ssh_check", Target: "web"}, true},
		{store.AuditEntry{Action: "connection_token_create", Target: "web"}, true},
		{store.AuditEntry{Action: "ssh_exec", Target: "web"}, true},
		{store.AuditEntry{Action: "ssh_shell_refused", Target: "web"}, true},
		{store.AuditEntry{Action: "ssh_refused", Target: "web"}, true},
		{store.AuditEntry{Action: "ssh_share_join", Target: "web"}, true},
		{store.AuditEntry{Action: "telnet_shell", Target: "web"}, true},
		{store.AuditEntry{Action: "vault.item.lend", Target: "item-1", Machine: "web", Session: "s1", Vault: store.VaultShared}, true},
		{store.AuditEntry{Action: "vault.item.lend", Target: "item-1", Machine: "web-2", Vault: store.VaultShared}, false},
		{store.AuditEntry{Action: "vault.item.lend", Target: "web", Vault: store.VaultShared}, false},
		{store.AuditEntry{Action: "machine_update", Target: "db"}, false},
		{store.AuditEntry{Action: "ssh_key_add", Target: "web"}, false}, // an agent, a person or a token
		{store.AuditEntry{Action: "ssh_key_remove", Target: "web"}, false},
		{store.AuditEntry{Action: "agent_update", Target: "web"}, false},
		{store.AuditEntry{Action: "user_role", Target: "web"}, false},
		{store.AuditEntry{Action: "revoke_token", Target: "web"}, false},
		{store.AuditEntry{Action: "job_start", Target: "j1"}, false},
		{store.AuditEntry{Action: "database_session", Target: store.DatabaseTarget("orders")}, false},
	} {
		a.Actor, a.Via, a.Detail = "bob", "api", fmt.Sprint("n", i)
		if err := e.Store.Audit(a.AuditEntry); err != nil {
			t.Fatal(err)
		}
		if a.on {
			want = append([]string{a.Detail}, want...)
		}
	}
	reader := e.Token(t, "reader", "status:read", "sessions:read", store.AuditScope)
	if got := c.listed(reader, "/api/v1/audit?machine=web", "entries", "detail"); !slices.Equal(got, want) {
		t.Errorf("on web: %q, want %q", got, want)
	}
	for query, want := range map[string]string{
		"machine=db": "n12", "machine=web-2": "n10", "machine=nas": "", "machine=database:orders": "n19", "machine=web&action=ssh_exec": "n4", "machine=web&target=item-1": "n9",
		"machine=web&q=n1": "n1", "machine=we%25": "", `machine=web%22,%22session%22:%22s1`: "",
	} {
		if got := strings.Join(c.listed(reader, "/api/v1/audit?"+query, "entries", "detail"), " "); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	// whoever does not reach the machine: the entries they see without the filter, as they see them
	outside := limited(t, e.Store, "outside", store.NamedAccess("db"), "status:read")
	all := c.listed(outside, "/api/v1/audit", "entries", "detail")
	got := c.listed(outside, "/api/v1/audit?machine=web", "entries", "detail")
	if len(got) != len(want) || slices.Contains(got, "n4") || slices.Contains(got, "n9") || slices.ContainsFunc(got, func(d string) bool { return !slices.Contains(all, d) }) {
		t.Errorf("on web, for whoever does not reach it: %q of %q", got, all)
	}
}

// TestListsNeedAScope: each list of records answers a credential with one of the scopes that read it, and refuses
// any other, however the list is narrowed.
func TestListsNeedAScope(t *testing.T) {
	t.Parallel()
	e, c, _ := bastionSetup(t)
	tokens := map[string]string{}
	for _, scope := range []string{"status:read", "sessions:read", "machines:ssh", "kubernetes:access", "secrets:use", "alerts:write"} {
		tokens[scope] = e.Token(t, strings.ReplaceAll(scope, ":", "-"), scope)
	}
	for path, may := range map[string][]string{
		"/api/v1/sessions":       {"status:read", "machines:ssh", "kubernetes:access"},
		"/api/v1/commands":       {"sessions:read", "machines:ssh", "kubernetes:access"},
		"/api/v1/file-transfers": {"sessions:read", "machines:ssh"},
		"/api/v1/audit":          {"status:read"},
	} {
		for scope, token := range tokens {
			want := 403
			if slices.Contains(may, scope) {
				want = 200
			}
			for _, narrow := range []string{"", "?alert=a1b2", "?machine=web"} {
				if code, out := c.do("GET", path+narrow, token, ""); code != want || code == 403 && out["code"] != "auth.scope" {
					t.Errorf("%s%s with %s: %d %v, want %d", path, narrow, scope, code, out["code"], want)
				}
			}
		}
	}
}
