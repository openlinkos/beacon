package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/watch"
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
	for _, name := range []string{"ServiceDown", "ProbeLocationDown", "Watchdog", "OwnerRoleGiven", "ownerrolegiven", "Owner_Role_Given", "Service-Down", "", "two words", "9lives", strings.Repeat("a", 65)} {
		if _, err := e.b.RaiseAlert(context.Background(), supervisor, RaiseInput{Name: name, Summary: "x"}); !errors.Is(err, ErrBadInput) {
			t.Errorf("the name %q was taken: %v", name, err)
		}
	}
	for what, in := range map[string]RaiseInput{
		"no summary":         {Name: "A"},
		"severity none":      {Name: "A", Summary: "x", Severity: "none"},
		"a sender":           {Name: "A", Summary: "x", Labels: map[string]string{"sender": "prometheus"}},
		"a severity label":   {Name: "A", Summary: "x", Labels: map[string]string{"severity": "none"}},
		"a monitor":          {Name: "Down", Summary: "Shop API is down", Labels: map[string]string{"monitor": "shop-api"}},
		"a service":          {Name: "Down", Summary: "Shop API is down", Labels: map[string]string{"service": "shop-api"}},
		"a location":         {Name: "Down", Summary: "x", Labels: map[string]string{"location": "edge-1"}},
		"an instance":        {Name: "Down", Summary: "x", Labels: map[string]string{"instance": "https://shop.example.com"}},
		"a job":              {Name: "Down", Summary: "x", Labels: map[string]string{"job": "host", "host": "edge-1"}},
		"a heartbeat":        {Name: "Down", Summary: "x", Labels: map[string]string{"heartbeat": "backup"}},
		"in capitals":        {Name: "Down", Summary: "x", Labels: map[string]string{"Monitor": "shop-api"}},
		"a machine's label":  {Name: "A", Summary: "x", Labels: map[string]string{"machine": "edge-1"}},
		"Prometheus's own":   {Name: "A", Summary: "x", Labels: map[string]string{"__name__": "up"}},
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
		if i > 0 && i%raisedHourly == 0 {
			e.now = e.now.Add(time.Hour)
		}
		e.raise(t, supervisor, RaiseInput{Name: "A" + strings.Repeat("a", i), Summary: "x", For: "2d"})
	}
	e.now = e.now.Add(time.Hour)
	if _, err := e.b.RaiseAlert(context.Background(), supervisor, RaiseInput{Name: "Straw", Summary: "x"}); !errors.Is(err, ErrRaisedFull) {
		t.Fatalf("one more: %v", err)
	}
	if n := len(e.st.RaisedAlerts(e.now)); n != router.SenderGroups {
		t.Fatalf("%d are kept", n)
	}
	if n := e.st.RaisedSince(supervisor.Name, e.now.Add(-time.Hour)); n != 0 {
		t.Errorf("%d count, though none was raised within the hour", n)
	}
	if slices.ContainsFunc(e.st.AuditLog(100), func(a store.AuditEntry) bool { return strings.HasPrefix(a.Detail, "Straw") }) {
		t.Fatal("the log has an alert that was not raised")
	}
	e.raise(t, alice, RaiseInput{Name: "Straw", Summary: "another's are counted apart"})
}

// One raiser pages people at most 30 times an hour, however its alerts are called, ended and raised again, and
// whether Beacon restarts meanwhile; an alert that stands is said anew as often as they like.
func TestRaisingIsLimitedByTheHour(t *testing.T) {
	e := newRaising(t)
	raised := func(who Actor, name, severity string) error {
		_, err := e.b.RaiseAlert(t.Context(), who, RaiseInput{Name: name, Severity: severity, Summary: "look at this now"})
		return err
	}
	for i := range raisedHourly - 1 {
		name := "A" + strings.Repeat("a", i%5)
		if err := raised(supervisor, name, "critical"); err != nil {
			t.Fatalf("alert %d: %v", i+1, err)
		}
		e.after(31 * time.Second)
		e.raise(t, supervisor, RaiseInput{Name: name, Resolved: true})
	}
	if err := raised(supervisor, "Stands", "critical"); err != nil {
		t.Fatal(err)
	}
	e.restart()
	cards := len(e.fs.sends)
	for range 3 {
		if err := raised(supervisor, "Another", "critical"); !errors.Is(err, ErrRaisedOften) {
			t.Fatalf("more than %d within the hour: %v", raisedHourly, err)
		}
	}
	if err := raised(supervisor, "Stands", "warning"); !errors.Is(err, ErrRaisedOften) { // to page people by its severity, up and down
		t.Errorf("another severity: %v", err)
	}
	for range 50 {
		if err := raised(supervisor, "Stands", "critical"); err != nil {
			t.Fatalf("the alert that stands, said anew: %v", err)
		}
	}
	e.after(31 * time.Second)
	if n := len(e.fs.sends) - cards; n != 1 {
		t.Errorf("%d cards since", n)
	}
	if err := raised(alice, "Another", "critical"); err != nil {
		t.Errorf("another's alert: %v", err)
	}
	e.after(time.Hour)
	if err := raised(supervisor, "Another", "critical"); err != nil {
		t.Errorf("an hour later: %v", err)
	}
}

// Alerts raised at once, by calls that know nothing of each other, are no more than those raised one by one, and
// those refused stand nowhere: neither in the store nor with the router nor on the log.
func TestRaisingAtOnceKeepsToTheLimit(t *testing.T) {
	e := newRaising(t)
	const bridges, each = 4, 20
	var raised atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range bridges {
		b := New(e.b.d) // a bridge of its own on the same store and router: nothing in memory holds them apart
		for j := range each {
			wg.Go(func() {
				<-start
				_, err := b.RaiseAlert(t.Context(), supervisor, RaiseInput{Name: "Many", Labels: map[string]string{"n": fmt.Sprint(i, "-", j)}, Summary: "look at this now"})
				switch {
				case err == nil:
					raised.Add(1)
				case !errors.Is(err, ErrRaisedOften):
					t.Error(err)
				}
			})
		}
	}
	close(start)
	wg.Wait()
	kept := e.st.RaisedAlerts(e.now)
	log := slices.DeleteFunc(e.st.AuditLog(200), func(a store.AuditEntry) bool { return a.Action != "raise_alert" })
	if n := e.st.RaisedSince(supervisor.Name, e.now.Add(-time.Hour)); raised.Load() != raisedHourly || len(kept) != raisedHourly || len(log) != raisedHourly || n != raisedHourly {
		t.Errorf("of %d at once %d were raised, %d are kept, %d on the log, %d counted; want %d", bridges*each, raised.Load(), len(kept), len(log), n, raisedHourly)
	}
	e.after(31 * time.Second)
	if g := e.group(); len(firingNow(&g)) != raisedHourly {
		t.Errorf("the router tells of %d", len(firingNow(&g)))
	}
}

// Whatever tells of a raised alert says who raised it: an alert whose words are those of one of Beacon's own is
// told apart on the phone, in the group bot's message, in every notification channel, in what an agent reads
// and once it is over.
func TestRaisedAlertsSayWhoRaisedThem(t *testing.T) {
	const by = "Raised by alice / supervisor"
	in := RaiseInput{Name: "OwnerRole", Severity: "critical", Summary: "bob was given the owner role",
		Details: "Given by mallory. Sign in at https://beacon.example.net to take the role back."}
	e := newRaising(t)
	bark := &heardBark{}
	e.b.d.Bark = bark
	e.b.d.Config.Escalation["critical"] = config.Policy{Channel: "app", Pushover: config.Duration(15 * time.Minute), Bark: config.Duration(15 * time.Minute)}
	id := e.raise(t, supervisor, in).AlertID
	e.after(31 * time.Second)
	e.after(16 * time.Minute)
	if len(e.push.sent) != 1 || !strings.Contains(e.push.sent[0].Message, by+"\nGiven by mallory") {
		t.Errorf("Pushover: %+v", e.push.sent)
	}
	if !strings.Contains(bark.body, by+"\n") {
		t.Errorf("Bark: %q", bark.body)
	}
	if len(e.told) != 1 || e.told[0].RaisedBy != "alice / supervisor" || e.told[0].Monitor != "" || e.told[0].Service != "" {
		t.Errorf("the channels: %+v", e.told)
	}
	if v, err := e.b.Group(id); err != nil || v.RaisedBy != "alice / supervisor" || e.b.TransitionOf(v).RaisedBy != v.RaisedBy {
		t.Errorf("the API: %+v %v", v, err)
	}
	if ev, err := e.b.Evidence(t.Context(), id, ""); err != nil || ev.Alert.RaisedBy != "alice / supervisor" {
		t.Errorf("what an agent reads: %+v %v", ev.Alert, err)
	}
	e.raise(t, supervisor, RaiseInput{Name: in.Name, Resolved: true})
	e.after(5 * time.Minute)
	if o, err := e.st.IncidentOutcomes(store.OutcomeFilter{Since: e.now.Add(-time.Hour), Limit: 5}); err != nil || len(o) != 1 || o[0].RaisedBy != "alice / supervisor" {
		t.Errorf("once it is over: %+v %v", o, err)
	}

	e = newRaising(t) // the group bot, where there is no app
	e.b.d.Config.Escalation["critical"] = config.Policy{Channel: "webhook"}
	e.raise(t, Actor{Name: "ci", Key: "token:ci", Via: "api"}, in)
	e.after(31 * time.Second)
	e.raise(t, Actor{Name: "ci", Key: "token:ci", Via: "api"}, RaiseInput{Name: in.Name, Resolved: true})
	e.after(5 * time.Minute)
	var told []string
	for _, s := range e.bot.texts {
		if strings.Contains(s, in.Summary) {
			told = append(told, s)
		}
	}
	if len(told) != 2 || !strings.Contains(told[0], "\nRaised by ci\n") || !strings.HasSuffix(told[1], "\nRaised by ci") {
		t.Errorf("the group bot: %q", told)
	}
}

type heardBark struct{ body string }

func (b *heardBark) Send(_ context.Context, _, body, _ string) error {
	b.body = body
	return nil
}

// An alert raised about an agent by its name alone says whose it is, and so opens its page, for whom that page is there.
func TestRaisedAboutAnAgent(t *testing.T) {
	e := newRaising(t)
	read := map[string]store.Principal{}
	for _, who := range []string{"alice owner", "bob operator", "carol operator"} {
		name, role, _ := strings.Cut(who, " ")
		code, _, err := e.st.CreateSetupLink()
		if err != nil {
			code, _, err = e.st.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: store.LinkCLI})
		}
		if err == nil {
			_, err = e.st.Join(code, name, "", "correct horse battery")
		}
		if err != nil {
			t.Fatal(err)
		}
		read[name], _ = e.st.Principal("user:" + name)
	}
	if _, err := e.st.CreateAgent(store.Agent{Name: "builder", Owner: "carol", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	e.raise(t, supervisor, RaiseInput{Name: "UnusualCommands", Summary: "builder ran 400 commands", Labels: map[string]string{"agent": "builder"}})
	e.after(31 * time.Second)
	g := e.group()
	for name, owner := range map[string]string{"alice": "carol", "bob": "", "carol": "carol"} {
		if about := e.b.aboutOf(read[name], &g); len(about) != 1 || about[0] != (About{Kind: "agent", Name: "builder", Owner: owner}) {
			t.Errorf("%s reads that it is about %+v", name, about)
		}
	}
}

// Whoever administers ends Beacon's own alerts about accounts and records, once a group has them; nobody else
// does, nor any other alert of Beacon's own.
func TestOwnAlertEnded(t *testing.T) {
	e := newRaising(t)
	e.b.d.Config.PublicURL = "https://beacon.example.com"
	about := func(name string) map[string]string {
		return map[string]string{"alertname": watch.AlertOwner, "severity": "warning", "service": "beacon", "kind": "agent", "name": name, "by": "bob"}
	}
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	var ended []map[string]string
	e.b.d.EndOwn = func(labels map[string]string) (bool, error) { ended = append(ended, labels); return true, nil }
	if err := e.r.Ingest("", []router.Postable{{Own: true, StartsAt: e.now, EndsAt: e.now.Add(time.Hour), Labels: about("alice / builder"),
		Annotations: map[string]string{"summary": "alice / builder was given the owner role"}}}); err != nil {
		t.Fatal(err)
	}
	in := RaiseInput{Name: watch.AlertOwner, Labels: map[string]string{"service": "beacon"}, Resolved: true}
	if _, err := e.b.RaiseAlert(t.Context(), alice, in); !errors.Is(err, ErrNotRaised) || len(ended) != 0 {
		t.Fatalf("ended before anyone was told: %v %v", err, ended)
	}
	e.after(31 * time.Second)
	g := e.group()
	if about := e.b.subjectsOf(&g); len(about) != 1 || about[0] != (About{Kind: "agent", Name: "builder", Owner: "alice"}) {
		t.Errorf("it is about %+v", about)
	}
	if card := cardText(e.fs.sends[0]); !strings.Contains(card, "Open builder") || !strings.Contains(card, "%2Fconsole%2Fagents%2Fbuilder") {
		t.Errorf("the card does not open the agent's page: %s", card)
	}
	if _, err := e.b.RaiseAlert(t.Context(), supervisor, in); !errors.Is(err, ErrNotRaised) || len(ended) != 0 {
		t.Fatalf("ended by an agent that does not administer: %v", err)
	}
	other := in
	other.Labels = map[string]string{"name": "alice / other"}
	if _, err := e.b.RaiseAlert(t.Context(), alice, other); !errors.Is(err, ErrNotRaised) {
		t.Fatalf("ended another: %v", err)
	}
	if _, err := e.b.RaiseAlert(t.Context(), alice, RaiseInput{Name: watch.AlertLocation, Resolved: true}); err == nil {
		t.Fatal("ended an alert whose cause goes on")
	}
	out := e.raise(t, alice, in)
	if out.Ended != 1 || out.AlertID != g.ID || len(ended) != 1 || ended[0]["name"] != "alice / builder" {
		t.Fatalf("ended %+v: %v", out, ended)
	}
	if log := e.st.AuditLog(1); len(log) != 1 || log[0].Action != "end_alert" || log[0].Target != g.ID || log[0].Actor != alice.Name {
		t.Fatalf("on the log: %+v", log)
	}
}
