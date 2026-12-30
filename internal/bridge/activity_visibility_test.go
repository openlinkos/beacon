package bridge

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// records puts on record, around e.now, the work of two agents on two machines and a person's change of
// a setting: sessions, commands, a SQL statement, file transfers, a request to a cluster, a use of the
// vault and sign-ins.
func records(t *testing.T, e *env) {
	t.Helper()
	at := func(d time.Duration) time.Time { return e.now.Add(d) }
	zero := 0
	sessions := []store.SessionRecord{
		{ID: at(-50*time.Minute).Format("20060102-150405") + "-000001-1", Agent: "alice / claude", Principal: "agent:claude", Via: "ssh",
			Machine: "web-1", Kind: "exec", Command: "uptime", Started: at(-50 * time.Minute), Ended: at(-49 * time.Minute), Run: "A1/d1", Reason: "check load"},
		{ID: at(-40*time.Minute).Format("20060102-150405") + "-000002-1", Agent: "bob / codex", Principal: "agent:codex", Via: "mcp",
			Machine: "db-1", Kind: "exec", Command: "df -h", Started: at(-40 * time.Minute), Ended: at(-39 * time.Minute)},
		{ID: at(-30*time.Minute).Format("20060102-150405") + "-000003-1", Agent: "alice / claude", Principal: "agent:claude", Via: "kube",
			Machine: store.ClusterTarget("prod"), Kind: "kube_exec", Command: "ls", Cluster: "prod", Namespace: "default", Pod: "web-0",
			Started: at(-30 * time.Minute), Ended: at(-29 * time.Minute), Run: "A1/d1"},
	}
	early := store.SessionRecord{ID: at(-3*time.Hour).Format("20060102-150405") + "-000004-1", Agent: "alice / claude", Via: "ssh", Machine: "web-1", Kind: "exec",
		Command: "too early", Started: at(-3 * time.Hour), Ended: at(-3 * time.Hour).Add(time.Second)}
	for _, r := range append([]store.SessionRecord{early}, sessions...) {
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.RecordCommands([]store.CommandRecord{
		{Time: at(-49 * time.Minute), Session: sessions[0].ID, Actor: "alice / claude", Person: "alice", Agent: "claude", Via: "ssh", Kind: "exec",
			Machine: "web-1", Command: "uptime", Exit: &zero, Run: "A1/d1", Reason: "check load"},
		{Time: at(-39 * time.Minute), Session: sessions[1].ID, Actor: "bob / codex", Person: "bob", Agent: "codex", Via: "mcp", Kind: "exec",
			Machine: "db-1", Command: "df -h", Exit: &zero},
		{Time: at(-38 * time.Minute), Session: sessions[1].ID, Actor: "bob / codex", Via: "ssh", Kind: store.KindSQL, Machine: "db-1",
			Command: "SELECT 1", Database: "app", DatabaseUser: "app"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, x := range []store.TransferRecord{
		{Time: at(-48 * time.Minute), Session: sessions[0].ID, Actor: "alice / claude", Via: "mcp", Machine: "web-1", Operation: "upload",
			Path: "/etc/app.conf", Size: 10, Result: "ok", Protocol: "tool", Run: "A1/d1", Reason: "check load", SHA256Before: strings.Repeat("a", 64),
			SHA256After: strings.Repeat("b", 64), DiffFile: "r/x.1.diff"},
		{Time: at(-37 * time.Minute), Session: sessions[1].ID, Actor: "bob / codex", Via: "ssh", Machine: "db-1", Operation: "download",
			Path: "/var/log/db.log", Size: 100, Result: "ok", Protocol: "sftp"},
	} {
		if err := e.st.RecordTransfer(x); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []store.AuditEntry{
		{Time: at(-30 * time.Minute), Actor: "alice / claude", Via: "kube", Action: store.KubeRequestAction, Target: store.ClusterTarget("prod"),
			Detail: "get pods", Kube: &store.KubeRequest{Cluster: "prod", Verb: "list", Method: "GET", Path: "/api/v1/pods", Status: 200, Run: "A1/d1"}},
		{Time: at(-20 * time.Minute), Actor: "alice / claude", Via: "mcp", Action: "vault.item.use", Target: "item-1", Detail: "api call",
			Run: "A1/d1", Reason: "rotate"},
		{Time: at(-10 * time.Minute), Actor: "alice", Via: "console", Action: "machine_update", Target: "web-1", Detail: "labels"},
		{Time: at(-50 * time.Minute), Actor: "alice / claude", Via: "ssh", Action: "ssh_exec", Target: "web-1", Detail: "uptime"}, // its session tells it
	} {
		if err := e.st.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	for _, si := range []store.SignIn{
		{Time: at(-55 * time.Minute), Username: "alice", Kind: store.SignInConsole, Method: "password", Result: store.SignInSuccess},
		{Time: at(-54 * time.Minute), Username: "bob", Kind: store.SignInConsole, Method: "password", Result: store.SignInWrongPassword},
	} {
		if err := e.st.RecordSignIn(si); err != nil {
			t.Fatal(err)
		}
	}
}

func kindsOf(evs []Event) []string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

// sinceAnHour is what p reads of what was recorded in the last hour, of kinds (none: of every kind).
func sinceAnHour(t *testing.T, e *env, p *store.Principal, kinds ...string) []Event {
	t.Helper()
	page, err := e.b.readActivity(t.Context(), p, e.now.Add(-time.Hour).Format(time.RFC3339), kinds, 100)
	if err != nil || page.More {
		t.Fatalf("more to read %v, %v", page.More, err)
	}
	return page.Events
}

// TestActivityVisibility: what a reader is told follows from its scopes and the machines it covers, as the lists
// of sessions, commands and file transfers, the operation log and the sign-in log show it.
func TestActivityVisibility(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{"web-1", "db-1"} {
		if _, err := e.st.RegisterMachine(store.Machine{Name: m, Address: m + ".example.com:22", Added: e.now.Add(-24 * time.Hour)}, nil, "test"); err != nil {
			t.Fatal(err)
		}
	}
	records(t, e)
	if got := strings.Join(kindsOf(sinceAnHour(t, e, nil)), " "); got != "sign_in sign_in command file command sql file session kube secret config" {
		t.Errorf("all of it: %s", got) // a session of one command is its command
	}
	owner := store.Principal{User: "alice", MachineAccess: store.MachineAccess{Access: store.AccessEvery}, Scopes: []string{"status:read", "sessions:read", "accounts:write"}}
	if got := strings.Join(kindsOf(sinceAnHour(t, e, &owner)), " "); got != "sign_in command file command sql file session kube secret config" { // a person sees their own sign-ins
		t.Errorf("an owner sees: %s", got)
	}
	// A reader limited to web-1 sees its sessions and records, and the operation log as its route shows it.
	limited := store.Principal{User: "carol", Scopes: []string{"status:read", "sessions:read"}, Machines: []string{"web-1"}}
	seen := sinceAnHour(t, e, &limited)
	if got := strings.Join(kindsOf(seen), " "); got != "command file kube secret config" {
		t.Errorf("a reader limited to web-1 sees: %s", got)
	}
	for _, ev := range seen {
		if ev.Machine == "db-1" || ev.Kind == KindSQL || ev.Kind == KindSignIn {
			t.Errorf("leaked: %+v", ev)
		}
		if ev.Kind == KindKube && ev.Text != "" {
			t.Errorf("a cluster's request in detail to a reader who does not cover it: %+v", ev)
		}
	}
	// Metadata only: sessions without their commands, and no command records or transfers.
	meta := store.Principal{User: "dave", Scopes: []string{"status:read"}, Machines: []string{"web-1"}}
	seen = sinceAnHour(t, e, &meta)
	if got := strings.Join(kindsOf(seen), " "); got != "session kube secret config" {
		t.Errorf("a reader with status:read alone sees: %s", got)
	}
	for _, ev := range seen {
		if ev.Kind == KindSession && (ev.Text != "" || ev.Replay != "") {
			t.Errorf("metadata only, yet a session's detail: %+v", ev)
		}
	}
	// Without status:read: no operation log; sessions as the scopes allow.
	agent := store.Principal{User: "alice", Agent: "claude", Scopes: []string{"machines:ssh"}, Machines: []string{"web-1"}}
	if got := strings.Join(kindsOf(sinceAnHour(t, e, &agent)), " "); got != "command file" {
		t.Errorf("an agent with machines:ssh on web-1 sees: %s", got)
	}
}

// TestActivityCommandNotRun: a command that did not run is told as asked for, with why, not as run.
func TestActivityCommandNotRun(t *testing.T) {
	e := newEnv(t)
	owner := store.Principal{User: "alice", Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	if err := e.st.RecordCommand(store.CommandRecord{Time: e.now.Add(-time.Minute), Session: "20261203-101500-abcdef-1", Actor: "alice", Via: "ssh", Kind: "exec",
		Machine: "web-1", Command: "reboot", Error: "not run: the machine did not accept it"}); err != nil {
		t.Fatal(err)
	}
	seen := sinceAnHour(t, e, &owner, KindCommand)
	if len(seen) != 1 {
		t.Fatalf("told: %+v", seen)
	}
	if ev := seen[0]; ev.Result != "not run: the machine did not accept it" || ev.Summary != "alice asked for reboot on web-1: not run: the machine did not accept it" {
		t.Errorf("the command: %+v", ev)
	}
}

// TestActivitySessionsBeyondCommands: asked for sessions alone, a reader gets each of them however many of one
// command, which their command records tell, stand between them.
func TestActivitySessionsBeyondCommands(t *testing.T) {
	e := newEnv(t)
	r := &activityReader{t: t, e: e, after: e.now.Add(-time.Hour).Format(time.RFC3339), kinds: []string{KindSession}, limit: 2}
	for i := range 60 {
		at := e.now.Add(time.Duration(i-60) * time.Second)
		s := store.SessionRecord{ID: at.Format("20060102-150405") + "-aaaaaa-1", Agent: "alice / codex", Via: "mcp", Machine: "pve-us1", Kind: "exec", Command: "uptime", Started: at, Ended: at}
		if i%20 == 19 {
			s.Kind, s.Command = "shell", fmt.Sprint("shell ", i)
		} else if err := e.st.RecordCommand(store.CommandRecord{Time: at, Session: s.ID, Actor: s.Agent, Via: "mcp", Kind: "exec", Machine: s.Machine, Command: s.Command}); err != nil {
			t.Fatal(err)
		}
		if err := e.st.PutSession(s); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := r.poll(), []string{"session shell 19", "session shell 39", "session shell 59"}; !slices.Equal(got, want) {
		t.Errorf("sessions: %q, want %q", got, want)
	}
}

// TestActivityWhatATransferSet: the owner, the size and the time a file was given are told with its transfer.
func TestActivityWhatATransferSet(t *testing.T) {
	e := newEnv(t)
	size := int64(0)
	if err := e.st.RecordTransfer(store.TransferRecord{Time: e.now.Add(-time.Minute), Actor: "alice", Via: "ssh", Machine: "web-1", Operation: store.TransferAttributes,
		Path: "/etc/app.conf", Mode: "0600", Owner: "0:20", NewSize: &size, Modified: time.Unix(1577934245, 0).UTC(), Result: "ok", Protocol: "sftp"}); err != nil {
		t.Fatal(err)
	}
	if seen := sinceAnHour(t, e, nil, KindFile); len(seen) != 1 || seen[0].Text != "/etc/app.conf (mode 0600, owner 0:20, size 0, modified 2020-01-02T03:04:05Z)" {
		t.Errorf("told: %+v", seen)
	}
}

// TestActivityNamesAnItemToWhoSeesIt: the use of an item in someone's own vault is told by the item's name and
// what it was used for to its owner, and by its id alone to anybody else.
func TestActivityNamesAnItemToWhoSeesIt(t *testing.T) {
	e := newEnv(t)
	e.b.SetVault(func(p store.Principal, entries []store.AuditEntry) []bool {
		may := make([]bool, len(entries))
		for i := range may {
			may[i] = p.User == "alice"
		}
		return may
	})
	e.b.SetItemNames(func(p store.Principal) map[string]string {
		if p.User == "alice" {
			return map[string]string{"item-9": "Own database"}
		}
		return nil
	})
	if err := e.st.Audit(store.AuditEntry{Time: e.now.Add(-time.Minute), Actor: "alice / claude", Via: "mcp", Action: "vault.item.use", Target: "item-9", Vault: store.VaultPersonal,
		Machine: "db-1", Detail: "password for a command on db-1", Reason: "nightly dump"}); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string][2]string{
		"alice": {"Own database", "alice / claude used the password of Own database for a command on db-1 (why: nightly dump)"},
		"bob":   {"", "alice / claude: vault.item.use item-9"},
	} {
		p := store.Principal{User: user, Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
		if seen := sinceAnHour(t, e, &p, KindSecret); len(seen) != 1 || seen[0].TargetName != want[0] || seen[0].Summary != want[1] {
			t.Errorf("%s is told %+v", user, seen)
		}
	}
}
