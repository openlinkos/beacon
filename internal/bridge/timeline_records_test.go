package bridge

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// oldTimeline is the alert's timeline as Beacon told it before the timeline of any window, kept here so
// that the alert's view of the new one can be held to it.
func oldTimeline(ctx context.Context, b *Bridge, g *store.Group, w Window, access *store.SessionAccess) []Event {
	ev := []Event{{At: g.StartsAt, Kind: "started", Service: cleanLine(b.service(g))}}
	add := func(e Event) {
		if !e.At.IsZero() {
			ev = append(ev, e)
		}
	}
	notifications := notificationEvents(g)
	for _, e := range notifications {
		if e.Event == "" {
			add(e)
		}
	}
	for _, a := range g.PriorAcks {
		add(Event{At: a.At, Kind: "acknowledged", By: a.By, Via: a.Via, Type: a.Kind, From: a.From, Text: clean(a.Note, maxLong, true)})
	}
	if g.Ack != nil {
		add(Event{At: g.Ack.At, Kind: "acknowledged", By: g.Ack.By, Via: g.Ack.Via, Type: g.Ack.Kind, From: g.Ack.From, Text: clean(g.Ack.Note, maxLong, true)})
	}
	for _, n := range g.Notes {
		add(Event{At: n.At, Kind: "note", By: n.By, Via: n.Via, Text: clean(n.Text, maxLong, true)})
	}
	for _, s := range b.silences(g, w) {
		until := s.EndsAt
		add(Event{At: s.StartsAt, Kind: "silenced", By: s.By, Text: s.Comment, ID: s.ID, Until: &until})
		if !s.EndsAt.After(b.now()) {
			add(Event{At: s.EndsAt, Kind: "silence_ended", ID: s.ID})
		}
	}
	for _, c := range g.Agents {
		at := c.At
		if !c.Done.IsZero() {
			at = c.Done
		}
		add(Event{At: at, Kind: "agent", By: c.Hook, Type: c.Kind, Event: c.Event, ID: c.Delivery, Result: c.Status, Text: cleanLine(c.Error)})
		for _, r := range []*store.AgentRun{c.RunStart, c.Run} {
			if r != nil {
				add(Event{At: r.At, Kind: "agent_run", By: c.Hook, Via: r.Via, Type: c.Kind,
					Event: c.Event, ID: c.Delivery, Result: r.Status, Exit: r.ExitCode})
			}
		}
	}
	for _, run := range g.ProbeRuns {
		add(Event{At: run.At, Kind: "probe_now", By: run.By, Via: run.Via, ID: run.ID, Probes: run.Results})
	}
	machines := b.machines(g)
	for _, c := range b.changesAround(g, w, machines) {
		add(Event{At: c.Time, Kind: "change", By: c.Source, Type: c.Kind, Text: c.Summary, Service: c.Service, Machine: c.Machine, ID: c.ID,
			URL: c.URL, Related: c.Related, Phase: c.Phase})
	}
	ss := b.sessions(g, w, machines, access)
	if access == nil || access.Details() {
		b.withCommands(ss)
	}
	for _, s := range ss {
		add(Event{At: s.Started, Kind: "session", By: s.Agent, Via: s.Via, Type: s.Kind, Machine: s.Machine, Text: s.Command, ID: s.ID,
			Exit: s.Exit, URL: s.Page, Related: s.Related, Phase: s.Phase})
		for _, c := range s.ShellCommands {
			add(Event{At: c.Started, Kind: "command", By: s.Agent, Via: s.Via, Type: s.Kind, Machine: s.Machine, Text: c.Command, ID: s.ID,
				Exit: c.Exit, URL: s.Page, Related: s.Related, Phase: phase(g, c.Started)})
		}
	}
	for _, h := range b.heartbeats(ctx, g, w) {
		if h.LastSuccess != nil {
			add(Event{At: *h.LastSuccess, Kind: "heartbeat", ID: h.Name, Machine: h.Machine, Text: h.Description, Phase: phase(g, *h.LastSuccess)})
		}
	}
	if !g.Firing() {
		add(Event{At: g.ResolvedAt, Kind: "resolved"})
	}
	for _, e := range notifications {
		if e.Event != "" {
			add(e)
		}
	}
	sort.SliceStable(ev, func(i, j int) bool { return ev[i].At.Before(ev[j].At) })
	return ev
}

// old is the part of an event the old timeline had.
func old(e Event) Event {
	return Event{At: e.At, Kind: e.Kind, By: e.By, Via: e.Via, Text: e.Text, Type: e.Type, From: e.From, Machine: e.Machine, Service: e.Service,
		ID: e.ID, Until: e.Until, Event: e.Event, Result: e.Result, Exit: e.Exit, URL: e.URL, Related: e.Related, Phase: e.Phase, Probes: e.Probes}
}

// incident sets up an alert with most of what a timeline tells: a change before it, sessions on its
// machine (one a shell with commands, one a command), an acknowledgement, a note, a silence, an agent
// woken, and a resolution; some of it at the same instant, to hold the order of the old timeline.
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

func TestAlertViewIsTheOldTimeline(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.Config.PublicURL = "https://beacon.example.com"
	id := incident(t, e)
	g, _ := e.st.Group(id)
	w := e.b.window(&g, defaultBefore)
	for _, tc := range []struct {
		name string
		p    *store.Principal
	}{
		{"trusted", nil},
		{"an owner", &store.Principal{User: "owner", MachineAccess: store.MachineAccess{Access: store.AccessEvery}, Scopes: []string{"status:read", "sessions:read"}}},
		{"metadata only", &store.Principal{User: "viewer", Scopes: []string{"status:read"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []Event
			var got Timeline
			var err error
			if tc.p == nil {
				want = oldTimeline(ctx, e.b, &g, w, nil)
				got, err = e.b.Timeline(ctx, id, "")
			} else {
				access := e.st.SessionAccess(*tc.p)
				want = oldTimeline(ctx, e.b, &g, w, &access)
				got, err = e.b.TimelineFor(ctx, *tc.p, id, "")
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Events) != len(want) {
				t.Fatalf("events: %d, the old timeline had %d", len(got.Events), len(want))
			}
			for i := range want {
				if !reflect.DeepEqual(old(got.Events[i]), want[i]) {
					t.Errorf("event %d:\n %+v\nthe old timeline had\n %+v", i, old(got.Events[i]), want[i])
				}
			}
			if got.Next != "" {
				t.Errorf("the whole timeline has no next page: %q", got.Next)
			}
		})
	}
	// The new fields: the run and its reason, the drill-in ids, the summary.
	tl, _ := e.b.Timeline(ctx, id, "")
	var ack, command, session Event
	for _, ev := range tl.Events {
		switch {
		case ev.Kind == "acknowledged":
			ack = ev
		case ev.Kind == "command" && ev.Text == "systemctl restart relay":
			command = ev
		case ev.Kind == "session" && ev.Type == "exec":
			session = ev
		}
	}
	if ack.Run != id+"/d-1" || ack.Reason != "on it" || !strings.Contains(ack.Summary, "acknowledged") {
		t.Errorf("acknowledgement: %+v", ack)
	}
	if command.Command == 0 || command.Session == "" || command.Run != id+"/d-1" || command.Reason != "restart the relay" {
		t.Errorf("a shell's command: %+v", command)
	}
	if session.Command == 0 || session.Session == "" {
		t.Errorf("a command's session: %+v", session)
	}
}

func TestAlertTimelinePages(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := incident(t, e)
	p := store.Principal{User: "owner", MachineAccess: store.MachineAccess{Access: store.AccessEvery}, Scopes: []string{"status:read", "sessions:read"}}
	whole, err := e.b.TimelineFor(ctx, p, id, "")
	if err != nil {
		t.Fatal(err)
	}
	var paged []Event
	cursor := ""
	for range 50 {
		tl, err := e.b.AlertTimelineFor(ctx, p, id, "", cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(tl.Events) > 3 {
			t.Fatalf("a page of 3 has %d", len(tl.Events))
		}
		paged = append(paged, tl.Events...)
		if cursor = tl.Next; cursor == "" {
			break
		}
	}
	if len(paged) != len(whole.Events) {
		t.Fatalf("pages hold %d events, the whole timeline %d", len(paged), len(whole.Events))
	}
	for i := range paged {
		if !reflect.DeepEqual(paged[i], whole.Events[i]) {
			t.Errorf("event %d differs in pages: %+v vs %+v", i, paged[i], whole.Events[i])
		}
	}
	if _, err := e.b.AlertTimelineFor(ctx, p, id, "", "not a cursor", 3); !errors.Is(err, ErrBadInput) {
		t.Errorf("a bad cursor: %v", err)
	}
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

// An alert whose labels name no machine is about the one its monitor is on: its own timeline says who was
// there while it fired and what they ran, in a terminal still open too, with where to replay it, to
// whoever may see that machine's sessions, and the machine's name to nobody else.
func TestAlertTimelineHasTheWorkOnItsMonitorsMachine(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.Config.PublicURL = "https://beacon.example.com"
	for _, m := range []string{"pay-01", "web-1"} {
		if _, err := e.st.RegisterMachine(store.Machine{Name: m, Address: m + ".example.com:22", Added: e.now.Add(-24 * time.Hour)}, nil, "test"); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := e.st.Machine("pay-01")
	bound := true
	e.b.d.MonitorMachine = func(s targets.OutageScope, _ time.Time) (store.MonitorMachine, bool) {
		return store.MonitorMachine{Service: s.Service, Name: "pay-01", Registration: m.Registration()}, bound
	}
	w := hook("firing", "critical", "f1")
	w.Alerts[0].Labels = w.CommonLabels
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	at := e.now.Add(2 * time.Minute)
	e.now = at.Add(time.Minute)
	stamp := at.Format("20060102-150405")
	shell := store.SessionRecord{ID: stamp + "-aaaaaa-1", Agent: "wang", Via: "console", Machine: "pay-01", Kind: "shell", Started: at} // still open
	other := store.SessionRecord{ID: stamp + "-bbbbbb-1", Agent: "wang", Via: "console", Machine: "web-1", Kind: "exec", Command: "uptime",
		Started: at, Ended: at.Add(time.Second)}
	for _, r := range []store.SessionRecord{shell, other} {
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.RecordCommands([]store.CommandRecord{{Time: at.Add(8 * time.Second), Session: shell.ID, Offset: 8, Actor: "wang", Via: "console",
		Kind: "shell", Machine: "pay-01", Command: "sudo systemctl start payment"}}); err != nil {
		t.Fatal(err)
	}
	e.b.d.ShellCommands = func(sid string) []ShellCommand { // there is a transcript once the session has ended
		if sid != shell.ID || shell.Ended.IsZero() {
			return nil
		}
		return []ShellCommand{{Command: "sudo systemctl start payment", Started: at.Add(8 * time.Second), Offset: 8}}
	}
	told := func(p *store.Principal) (string, Timeline) {
		t.Helper()
		tl, err := e.b.Timeline(ctx, id, "")
		if p != nil {
			tl, err = e.b.TimelineFor(ctx, *p, id, "")
		}
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, ev := range tl.Events {
			if ev.Kind == "session" || ev.Kind == "command" {
				out = append(out, strings.TrimSpace(ev.Kind+" "+ev.By+" "+ev.Machine+" "+ev.Text))
			}
		}
		return strings.Join(out, "; "), tl
	}
	const work = "session wang pay-01; command wang pay-01 sudo systemctl start payment"
	owner := store.Principal{User: "wang", MachineAccess: store.MachineAccess{Access: store.AccessEvery}, Scopes: []string{"status:read", "sessions:read", "machines:ssh"}}
	limited := store.Principal{User: "carol", Scopes: []string{"status:read", "sessions:read", "machines:ssh"}, Machines: []string{"web-1"}}
	check := func(when string) {
		t.Helper()
		got, tl := told(&owner)
		if got != work {
			t.Errorf("%s, an owner is told %q", when, got)
		}
		for _, ev := range tl.Events {
			if ev.Kind == "command" && (ev.Phase != "during" || !strings.Contains(ev.Replay, shell.ID) || ev.Offset == nil || *ev.Offset != 8) {
				t.Errorf("%s, the command leads to no replay: %+v", when, ev)
			}
		}
		if got, _ := told(nil); got != work {
			t.Errorf("%s, with nothing hidden: %q", when, got)
		}
		if got, _ := told(&limited); got != "" {
			t.Errorf("%s, a reader of web-1 alone is told %q", when, got)
		}
		for _, c := range []struct {
			p    store.Principal
			want []string
		}{{owner, []string{"pay-01"}}, {limited, []string{}}} {
			ev, err := e.b.EvidenceFor(ctx, c.p, id, "")
			if err != nil || !slices.Equal(ev.Done.Machines, c.want) {
				t.Errorf("%s, %s reads the machines %v, want %v (%v)", when, c.p.User, ev.Done.Machines, c.want, err)
			}
		}
	}
	check("while it fires")

	bound = false // the monitor has moved since
	shell.Ended, shell.Commands = at.Add(time.Minute), 1
	if err := e.st.PutSession(shell); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(10 * time.Minute)
	w.Status, w.Alerts[0].Status = "resolved", "resolved"
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	check("the next morning")
	g, _ := e.st.Group(id)
	if o := e.b.archiveOutcome(g, e.now, time.Time{}); o == nil || !slices.Equal(o.Sessions, []string{shell.ID}) {
		t.Errorf("what is kept of it: %+v", o)
	}
}
