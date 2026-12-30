package bridge

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// incident sets up an alert with most of what a timeline tells: a change before it, sessions on its
// machine (one a shell with commands, one a command), an acknowledgement, a note, a silence, an agent
// woken, and a resolution; some of it at the same instant.
func incident(t *testing.T, e *env) string {
	t.Helper()
	ctx := context.Background()
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	if err := e.b.HandleWebhook(ctx, outage("firing")); err != nil {
		t.Fatal(err)
	}
	id := GroupID(outage("firing").GroupKey)
	for i, summary := range []string{"relay 1.4.2", "relay 1.4.3"} {
		if _, err := e.b.RecordChange(ctx, store.Change{Source: "ci", Kind: "deploy", Machine: "pve-us1", Summary: summary,
			Time: start.Add(-5 * time.Minute)}, fmt.Sprint("ci-", i)); err != nil {
			t.Fatal(err)
		}
	}
	shellAt := e.now.Add(5 * time.Minute)
	shell := store.SessionRecord{ID: shellAt.Format("20060102-150405") + "-aaaaaa-1", Agent: "alice / codex", Principal: "agent:codex",
		Via: "ssh", Machine: "pve-us1", Kind: "shell", Started: shellAt, Ended: shellAt.Add(time.Minute), Commands: 2, Recording: "r/a",
		Run: id + "/d-1", Reason: "restart the relay"}
	exec := store.SessionRecord{ID: shellAt.Format("20060102-150405") + "-bbbbbb-1", Agent: "alice / codex", Via: "mcp", Machine: "pve-us1",
		Kind: "exec", Command: "systemctl status relay", Started: shellAt, Ended: shellAt.Add(time.Second), Recording: "r/b"}
	for _, r := range []store.SessionRecord{shell, exec} {
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	zero, one := 0, 1
	e.b.d.ShellCommands = func(sid string) []ShellCommand {
		if sid != shell.ID {
			return nil
		}
		return []ShellCommand{{Command: "systemctl restart relay", Exit: &zero, Started: shellAt.Add(10 * time.Second), Offset: 10},
			{Command: "false", Exit: &one, Started: shellAt.Add(20 * time.Second), Offset: 20}}
	}
	if err := e.st.RecordCommands([]store.CommandRecord{
		{Time: shellAt.Add(11 * time.Second), Session: shell.ID, Offset: 10, Actor: shell.Agent, Via: "ssh", Kind: "shell", Machine: "pve-us1",
			Command: "systemctl restart relay", Exit: &zero, Run: shell.Run, Reason: shell.Reason},
		{Time: shellAt.Add(21 * time.Second), Session: shell.ID, Offset: 20, Actor: shell.Agent, Via: "ssh", Kind: "shell", Machine: "pve-us1",
			Command: "false", Exit: &one, Run: shell.Run, Reason: shell.Reason},
		{Time: shellAt.Add(time.Second), Session: exec.ID, Actor: exec.Agent, Via: "mcp", Kind: "exec", Machine: "pve-us1",
			Command: exec.Command, Exit: &zero},
	}); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(11 * time.Minute)
	e.b.Tick(ctx)
	who := Actor{Name: "alice / codex", Via: "mcp", Run: id + "/d-1", Reason: "on it"}
	if _, err := e.b.Ack(ctx, id, who, "on it"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.AddNote(ctx, id, who, "restarted relay"); err != nil { // the same instant as the acknowledgement
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	_, _ = e.b.Silence(ctx, id, time.Hour, Actor{Name: "alice", Via: "console"}, "watching")
	_ = e.st.PutSilence(store.SilenceRecord{ID: "sil-1", Matchers: []store.Matcher{{Name: "alertname", Value: "ServiceDown", IsEqual: true}},
		StartsAt: e.now, EndsAt: e.now.Add(time.Hour), CreatedBy: "alice", Comment: "watching"})
	e.now = e.now.Add(time.Minute)
	_ = e.b.HandleWebhook(ctx, outage("resolved"))
	return id
}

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
		{ID: at(-3*time.Hour).Format("20060102-150405") + "-000004-1", Agent: "alice / claude", Via: "ssh", Machine: "web-1", Kind: "exec",
			Command: "too early", Started: at(-3 * time.Hour), Ended: at(-3 * time.Hour).Add(time.Second)},
	}
	for _, r := range sessions {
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

func TestTimelineOfAWindow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	records(t, e)
	page, err := e.b.TimelineTrusted(ctx, TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	want := "sign_in sign_in command file command sql file session kube secret config" // a session of one command is its command
	if got := strings.Join(kindsOf(page.Events), " "); got != want {
		t.Errorf("kinds:\n %s\nwant\n %s", got, want)
	}
	for i, ev := range page.Events {
		if i > 0 && ev.At.Before(page.Events[i-1].At) {
			t.Errorf("out of order at %d", i)
		}
		if ev.Summary == "" {
			t.Errorf("event %d has no summary: %+v", i, ev)
		}
	}
	file := page.Events[3]
	if file.Transfer == 0 || !file.Diff || file.Session == "" || file.Run != "A1/d1" || file.Reason != "check load" {
		t.Errorf("file: %+v", file)
	}
	if page.Events[2].Command == 0 || page.Events[9].Audit == 0 || page.Window.To.Sub(page.Window.From) != time.Hour {
		t.Errorf("ids or window: %+v", page)
	}

	// Paging gives the same events, in the same order.
	var paged []Event
	cursor := ""
	for range 20 {
		p, err := e.b.TimelineTrusted(ctx, TimelineQuery{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, p.Events...)
		if cursor = p.Next; cursor == "" {
			break
		}
	}
	if !reflect.DeepEqual(kindsOf(paged), kindsOf(page.Events)) {
		t.Errorf("paged: %v", kindsOf(paged))
	}

	// Filters.
	for _, tc := range []struct {
		name string
		q    TimelineQuery
		want string
	}{
		{"a machine", TimelineQuery{Machines: []string{"web-1"}}, "command file config"},
		{"two machines", TimelineQuery{Machines: []string{"web-1", "db-1"}}, "command file command sql file config"},
		{"a cluster", TimelineQuery{Cluster: "prod"}, "session kube"},
		{"an actor", TimelineQuery{Actor: "bob"}, "sign_in command sql file"},
		{"an agent", TimelineQuery{Actor: "claude"}, "command file session kube secret"},
		{"a run", TimelineQuery{Run: "A1/d1"}, "command file session kube secret"},
		{"kinds", TimelineQuery{Kinds: []string{"sql", "file"}}, "file sql file"},
		{"sessions alone", TimelineQuery{Kinds: []string{"session"}}, "session"},
		{"a window", TimelineQuery{From: e.now.Add(-4 * time.Hour), To: e.now.Add(-2 * time.Hour)}, "session"},
	} {
		p, err := e.b.TimelineTrusted(ctx, tc.q)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := strings.Join(kindsOf(p.Events), " "); got != tc.want {
			t.Errorf("%s:\n %s\nwant\n %s", tc.name, got, tc.want)
		}
	}
	for _, bad := range []TimelineQuery{
		{Kinds: []string{"nope"}},
		{Run: "a/b/c"},
		{From: e.now.Add(-8 * 24 * time.Hour)},
		{From: e.now, To: e.now.Add(-time.Hour)},
		{Limit: 5000},
		{Cursor: "%%%"},
	} {
		if _, err := e.b.TimelineTrusted(ctx, bad); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// TestTimelineOfAMachineHasItsSecrets: a secret used on a machine is told on that machine's timeline, by its
// whole name, and on no other machine's, cluster's or database's.
func TestTimelineOfAMachineHasItsSecrets(t *testing.T) {
	e := newEnv(t)
	records(t, e)
	for i, m := range []string{"web-1", "web-10"} {
		if err := e.st.Audit(store.AuditEntry{Time: e.now.Add(time.Duration(i-15) * time.Minute), Actor: "alice / claude", Via: "mcp", Action: "vault.item.use",
			Target: "item-2", Detail: "password for a command on " + m, Vault: store.VaultShared, Machine: m, Session: "20261130-120000-abcd"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		q    TimelineQuery
		want []string
	}{
		{TimelineQuery{Machines: []string{"web-1"}}, []string{"web-1"}},
		{TimelineQuery{Machines: []string{"web-1", "web-10"}}, []string{"web-1", "web-10"}},
		{TimelineQuery{Machines: []string{"db-1"}}, nil},
		{TimelineQuery{Cluster: "prod"}, nil},
		{TimelineQuery{Database: "app"}, nil},
	} {
		tc.q.Kinds = []string{KindSecret}
		page, err := e.b.TimelineTrusted(t.Context(), tc.q)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, ev := range page.Events {
			got = append(got, ev.Machine)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%+v: secrets used on %v, want %v", tc.q, got, tc.want)
		}
	}
}

func TestTimelineVisibility(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, m := range []string{"web-1", "db-1"} {
		if _, err := e.st.RegisterMachine(store.Machine{Name: m, Address: m + ".example.com:22", Added: e.now.Add(-24 * time.Hour)}, nil, "test"); err != nil {
			t.Fatal(err)
		}
	}
	records(t, e)
	owner := store.Principal{User: "alice", MachineAccess: store.MachineAccess{Access: store.AccessEvery}, Scopes: []string{"status:read", "sessions:read", "accounts:write"}}
	all, err := e.b.TimelineRecords(ctx, owner, TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kindsOf(all.Events), " "); got != "sign_in command file command sql file session kube secret config" { // a person sees their own sign-ins
		t.Errorf("an owner sees: %s", got)
	}
	// A reader limited to web-1 sees its sessions and records, and the audit log as its route shows it.
	limited := store.Principal{User: "carol", Scopes: []string{"status:read", "sessions:read"}, Machines: []string{"web-1"}}
	page, err := e.b.TimelineRecords(ctx, limited, TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kindsOf(page.Events), " "); got != "command file kube secret config" {
		t.Errorf("a reader limited to web-1 sees: %s", got)
	}
	for _, ev := range page.Events {
		if ev.Machine == "db-1" || ev.Kind == KindSQL || ev.Kind == KindSignIn {
			t.Errorf("leaked: %+v", ev)
		}
		if ev.Kind == KindKube && ev.Text != "" {
			t.Errorf("a cluster's request in detail to a reader who does not cover it: %+v", ev)
		}
	}
	// Metadata only: sessions without their commands, and no command records or transfers.
	meta := store.Principal{User: "dave", Scopes: []string{"status:read"}, Machines: []string{"web-1"}}
	page, err = e.b.TimelineRecords(ctx, meta, TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range page.Events {
		switch ev.Kind {
		case "session":
			if ev.Text != "" || ev.Replay != "" {
				t.Errorf("metadata only, yet a session's detail: %+v", ev)
			}
		case KindCommand, KindFile, KindSQL:
			t.Errorf("metadata only, yet a record: %+v", ev)
		}
	}
	// Without status:read: no alerts, changes or audit log; sessions as the scopes allow.
	agent := store.Principal{User: "alice", Agent: "claude", Scopes: []string{"machines:ssh"}, Machines: []string{"web-1"}}
	page, err = e.b.TimelineRecords(ctx, agent, TimelineQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kindsOf(page.Events), " "); got != "command file" {
		t.Errorf("an agent with machines:ssh on web-1 sees: %s", got)
	}
}

func TestTimelineOfARun(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := incident(t, e)
	run := id + "/d-1"
	page, err := e.b.TimelineTrusted(ctx, TimelineQuery{Run: run})
	if err != nil {
		t.Fatal(err)
	}
	if page.Window.From.After(time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)) {
		t.Errorf("a hook's run reads its alert's window: %+v", page.Window)
	}
	var kinds []string
	for _, ev := range page.Events {
		if ev.Run != run {
			t.Errorf("another run's event: %+v", ev)
		}
		kinds = append(kinds, ev.Kind)
	}
	if got := strings.Join(kinds, " "); got != "session command command acknowledged note" {
		t.Errorf("the run's events: %s", got)
	}
	alert, err := e.b.TimelineTrusted(ctx, TimelineQuery{Alert: id})
	if err != nil || alert.Alert == nil || alert.Alert.ID != id {
		t.Fatalf("an alert's timeline: %+v %v", alert.Alert, err)
	}
	if _, err := e.b.TimelineTrusted(ctx, TimelineQuery{Alert: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown alert: %v", err)
	}
}

// TestTimelineCommandNotRun: a command that did not run is told as asked for, with why, not as run.
func TestTimelineCommandNotRun(t *testing.T) {
	e := newEnv(t)
	owner := store.Principal{User: "alice", Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	if err := e.st.RecordCommand(store.CommandRecord{Time: e.now.Add(-time.Minute), Session: "20261203-101500-abcdef-1", Actor: "alice", Via: "ssh", Kind: "exec",
		Machine: "web-1", Command: "reboot", Error: "not run: the machine did not accept it"}); err != nil {
		t.Fatal(err)
	}
	page, err := e.b.TimelineRecords(context.Background(), owner, TimelineQuery{From: e.now.Add(-time.Hour), To: e.now, Kinds: []string{KindCommand}})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("the timeline: %+v %v", page, err)
	}
	if ev := page.Events[0]; ev.Result != "not run: the machine did not accept it" || ev.Summary != "alice asked for reboot on web-1: not run: the machine did not accept it" {
		t.Errorf("the command: %+v", ev)
	}
}
