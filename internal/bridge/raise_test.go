package bridge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

var supervisor = Actor{Name: "alice / supervisor", Key: "agent:supervisor", Via: "mcp", Run: "watch-1", Reason: "the night's commands"}

type raising struct{ *routed }

func newRaising(t *testing.T) raising {
	e := raising{newRouted(t)}
	e.restart()
	return e
}

// restart is Beacon stopped and started again: the router remembers nothing.
func (e raising) restart() {
	e.r = router.New(router.Config{GroupBy: []string{"alertname"}, GroupWait: 30 * time.Second, ResolveTimeout: 5 * time.Minute}, e.st, e.b,
		func() time.Time { return e.now }, nil)
	e.b.d.AM, e.b.d.Raise = e.r, e.r.Raise
	e.r.Restore(e.st.Groups())
	e.b.RestoreRaised()
}

func (e raising) raise(t *testing.T, who Actor, in RaiseInput) Raised {
	t.Helper()
	out, err := e.b.RaiseAlert(context.Background(), who, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An alert somebody raises goes to people like any other, under the raiser's name, stands across restarts
// for as long as it was given, and is on the operation log with the run that raised it.
func TestRaisedAlertStands(t *testing.T) {
	e := newRaising(t)
	out := e.raise(t, supervisor, RaiseInput{Name: "UnusualCommands", Severity: "critical", Summary: "builder ran 400 commands in a minute",
		Details: "Most of them read /etc.", Machine: "edge-1", Labels: map[string]string{"agent": "builder"}, For: "2h"})
	if out.Status != "firing" || out.Labels["sender"] != "alice / supervisor" || !out.EndsAt.Equal(e.now.Add(2*time.Hour)) {
		t.Fatalf("raised %+v", out)
	}
	e.after(31 * time.Second)
	g := e.group()
	if g.ID != out.AlertID || g.Severity != "critical" || len(e.fs.sends) != 1 || !strings.Contains(cardText(e.fs.sends[0]), "builder ran 400 commands") ||
		!strings.Contains(cardText(e.fs.sends[0]), "**Raised by**: alice / supervisor") {
		t.Fatalf("told: %+v, %d cards", g, len(e.fs.sends))
	}
	for range 3 { // the router alone would end it 5 minutes after a restart
		e.restart()
		e.after(20 * time.Minute)
	}
	if g := e.group(); !g.Firing() || len(e.fs.sends) != 1 {
		t.Fatalf("after restarts: %s, %d cards", g.Status, len(e.fs.sends))
	}
	e.after(62 * time.Minute)
	if g := e.group(); g.Firing() || len(e.st.RaisedAlerts(e.now)) != 0 {
		t.Fatalf("past its end: %s", g.Status)
	}
	log := slices.DeleteFunc(e.st.AuditLog(100), func(a store.AuditEntry) bool { return a.Action != "raise_alert" })
	if len(log) != 1 || log[0].Actor != "alice / supervisor" || log[0].Target != out.AlertID ||
		log[0].Run != "watch-1" || log[0].Reason == "" || !strings.Contains(log[0].Detail, "UnusualCommands, critical") {
		t.Fatalf("on the log: %+v", log)
	}
}

// The same name and labels are one alert, whatever its severity, until it is ended.
func TestRaisedAgainIsTheSameAlert(t *testing.T) {
	e := newRaising(t)
	first := e.raise(t, alice, RaiseInput{Name: "DiskNoise", Summary: "a disk of edge-1 clicks", Machine: "edge-1"})
	if first.Severity != "warning" || !first.EndsAt.Equal(e.now.Add(4*time.Hour)) || first.Labels["sender"] != "user:alice" {
		t.Fatalf("by default: %+v", first)
	}
	e.after(10 * time.Minute)
	again := e.raise(t, alice, RaiseInput{Name: "DiskNoise", Severity: "critical", Summary: "it clicks louder", Machine: "edge-1"})
	if !again.RaisedAt.Equal(first.RaisedAt) || again.AlertID != first.AlertID {
		t.Fatalf("raised again: %+v, first %+v", again, first)
	}
	e.after(10 * time.Minute)
	if g := e.group(); g.Severity != "critical" || len(firingNow(&g)) != 1 || len(e.st.RaisedAlerts(e.now)) != 1 {
		t.Fatalf("after another severity: %+v", g)
	}
	other := e.raise(t, alice, RaiseInput{Name: "DiskNoise", Summary: "edge-2 too", Machine: "edge-2"})
	if other.AlertID != first.AlertID || len(e.st.RaisedAlerts(e.now)) != 2 {
		t.Fatal("another machine's alert replaced the first")
	}
	if ended := e.raise(t, alice, RaiseInput{Name: "DiskNoise", Machine: "edge-1", Resolved: true}); ended.Ended != 1 || ended.Status != "resolved" {
		t.Fatalf("ended one: %+v", ended)
	}
	if ended := e.raise(t, alice, RaiseInput{Name: "DiskNoise", Resolved: true}); ended.Ended != 1 {
		t.Fatalf("ended the rest: %+v", ended)
	}
	e.after(10 * time.Minute)
	if g := e.group(); g.Firing() {
		t.Fatal("ended, and it still fires")
	}
	if _, err := e.b.RaiseAlert(context.Background(), alice, RaiseInput{Name: "DiskNoise", Resolved: true}); !errors.Is(err, ErrNotRaised) {
		t.Fatalf("ended twice: %v", err)
	}
}

// Nobody ends or rewrites another's alert: not another agent, nor a token that is called as a person is.
func TestRaisedAlertIsItsRaisers(t *testing.T) {
	e := newRaising(t)
	in := RaiseInput{Name: "Tampering", Severity: "critical", Summary: "the log was cut"}
	e.raise(t, supervisor, in)
	e.raise(t, alice, in)
	e.after(time.Minute)
	for _, who := range []Actor{
		{Name: "alice / builder", Key: "agent:builder"},
		{Name: "bob / supervisor2", Key: "agent:supervisor2"},
		{Name: "alice", Key: "token:alice"},
		{Name: "supervisor", Key: "token:supervisor"},
	} {
		if _, err := e.b.RaiseAlert(context.Background(), who, RaiseInput{Name: "Tampering", Resolved: true}); !errors.Is(err, ErrNotRaised) {
			t.Errorf("%s (%s) ended another's alert: %v", who.Name, who.Key, err)
		}
	}
	// nor through the gateway's door for alerts:send tokens, where a token's name is the sender
	over := []router.Postable{{Labels: map[string]string{"alertname": "Tampering", "severity": "critical", "sender": "user:alice"}, EndsAt: e.now}}
	if err := e.r.Ingest("alice", over); err != nil {
		t.Fatal(err)
	}
	e.after(time.Minute)
	if n := e.r.Firing(); n != 2 {
		t.Fatalf("%d of 2 alerts still fire", n)
	}
}

// An owner, and an agent with the owner role, ends an alert somebody else raised, their own first; an operator,
// and the owner's agent with a smaller role, does not.
func TestWhoAdministersEndsRaisedAlerts(t *testing.T) {
	e := newRaising(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	for name, preset := range map[string]string{"root": store.PresetOwner, "hand": "operator"} {
		if _, err := e.st.CreateAgent(store.Agent{Name: name, Owner: "alice", Preset: preset}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.st.CreateAgentToken(name, time.Hour, "alice"); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(name string) Actor { return Actor{Name: "alice / " + name, Key: "agent:" + name, Via: "mcp"} }
	end := RaiseInput{Name: "Tampering", Resolved: true}
	for _, who := range []Actor{agent("root"), {Name: "alice", Key: "user:alice", Via: "console"}} {
		in := RaiseInput{Name: "Tampering", Summary: "the log was cut"}
		e.raise(t, supervisor, in)
		e.raise(t, who, in)
		if _, err := e.b.RaiseAlert(t.Context(), agent("hand"), end); !errors.Is(err, ErrNotRaised) {
			t.Errorf("an operator agent ended them: %v", err)
		}
		if out := e.raise(t, who, end); out.Ended != 1 || out.Labels["sender"] == supervisor.Name {
			t.Errorf("%s ends their own first: %+v", who.Name, out)
		}
		if out := e.raise(t, who, end); out.Ended != 1 || out.Labels["sender"] != supervisor.Name {
			t.Errorf("%s ends another's: %+v", who.Name, out)
		}
		if a := e.st.AuditLog(1)[0]; a.Action != "end_alert" || a.Actor != who.Name || a.Detail != "Tampering, raised by alice / supervisor: the log was cut" {
			t.Errorf("on the log: %+v", a)
		}
	}
	e.after(time.Minute)
	if n := e.r.Firing(); n != 0 {
		t.Errorf("%d still fire", n)
	}
}

// What an alert says is text from outside: cleaned of what hides or reorders it, escaped on the card, and
// it can pass for none of Beacon's own.
func TestRaisedTextIsUntrusted(t *testing.T) {
	e := newRaising(t)
	e.raise(t, supervisor, RaiseInput{Name: "Odd", Summary: "read \x1b[31mthis\u202e <at id=all></at>\nand that",
		Details: "line one\nline two\u200b", Labels: map[string]string{"path": "a\u202eb"}})
	e.after(time.Minute)
	a := e.group().Alerts[0]
	if a.Annotations["summary"] != "read this <at id=all></at> and that" || a.Annotations["description"] != "line one\nline two" || a.Labels["path"] != "ab" {
		t.Fatalf("kept as %+v", a)
	}
	if strings.Contains(cardText(e.fs.sends[0]), "<at id=all>") {
		t.Fatal("a raised alert mentions everyone on the card")
	}
	for _, name := range []string{"ServiceDown", "ProbeLocationDown", "Watchdog", "", "two words", "9lives", strings.Repeat("a", 65)} {
		if _, err := e.b.RaiseAlert(context.Background(), supervisor, RaiseInput{Name: name, Summary: "x"}); !errors.Is(err, ErrBadInput) {
			t.Errorf("the name %q was taken: %v", name, err)
		}
	}
	for what, in := range map[string]RaiseInput{
		"no summary":         {Name: "A"},
		"severity none":      {Name: "A", Summary: "x", Severity: "none"},
		"a sender":           {Name: "A", Summary: "x", Labels: map[string]string{"sender": "prometheus"}},
		"a severity label":   {Name: "A", Summary: "x", Labels: map[string]string{"severity": "none"}},
		"a bad label":        {Name: "A", Summary: "x", Labels: map[string]string{"a-b": "c"}},
		"a bad machine":      {Name: "A", Summary: "x", Machine: "../etc"},
		"no time":            {Name: "A", Summary: "x", For: "0s"},
		"8 days":             {Name: "A", Summary: "x", For: "8d"},
		"a time without one": {Name: "A", Summary: "x", For: "soon"},
	} {
		if _, err := e.b.RaiseAlert(context.Background(), supervisor, in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s was taken: %v", what, err)
		}
	}
}

// Whoever raises more than a sender may hold is told, and what was not raised is not on the log.
func TestRaisedAlertsAreCapped(t *testing.T) {
	e := newRaising(t)
	for i := range router.SenderGroups {
		e.raise(t, supervisor, RaiseInput{Name: "A" + strings.Repeat("a", i), Summary: "x"})
	}
	if _, err := e.b.RaiseAlert(context.Background(), supervisor, RaiseInput{Name: "Straw", Summary: "x"}); !errors.Is(err, ErrRaisedFull) {
		t.Fatalf("one more: %v", err)
	}
	if n := len(e.st.RaisedAlerts(e.now)); n != router.SenderGroups {
		t.Fatalf("%d are kept", n)
	}
	if slices.ContainsFunc(e.st.AuditLog(100), func(a store.AuditEntry) bool { return strings.HasPrefix(a.Detail, "Straw") }) {
		t.Fatal("the log has an alert that was not raised")
	}
	e.raise(t, alice, RaiseInput{Name: "Straw", Summary: "another's are counted apart"})
}
