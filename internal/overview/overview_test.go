package overview

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/quick"
	"github.com/openlinkos/beacon/internal/vm"
)

func TestMain(m *testing.M) { quick.Main(m) }

var cli = bridge.Actor{Name: "cli:root", Via: "cli"}

// metrics answers the one range query: series by monitor, a value for every slot of the range asked.
type metrics struct {
	asked int
	given time.Duration // how long the last query with a deadline had
	slow  bool
	err   error
	by    map[string]func(i int) (seconds float64, ok bool)
}

func (m *metrics) Query(context.Context, string) ([]vm.Sample, error) { return nil, nil }
func (m *metrics) QueryAt(context.Context, string, time.Time) ([]vm.Sample, error) {
	return nil, nil
}
func (m *metrics) QueryRange(ctx context.Context, _ string, start, end time.Time, step time.Duration) ([]vm.Series, error) {
	m.asked++
	if until, bound := ctx.Deadline(); bound {
		m.given = time.Until(until)
	}
	if m.slow {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if m.err != nil {
		return nil, m.err
	}
	var out []vm.Series
	for id, value := range m.by {
		s := vm.Series{Labels: map[string]string{"monitor": id}}
		for i, t := 0, start; !t.After(end); i, t = i+1, t.Add(step) {
			if v, ok := value(i); ok {
				s.Points = append(s.Points, vm.Point{T: t, V: v})
			}
		}
		out = append(out, s)
	}
	return out, nil
}

type env struct {
	*testutil.Env
	svc  Service
	vm   *metrics
	ev   *monitor.Evaluator
	gate *sshgate.Gate
	now  time.Time
	n    int
	cfg  *config.Config
}

func (e *env) ago(d time.Duration) time.Time { return e.now.Add(-d) }

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// counts are a monitor's hours for the last two days and days for the last 70, up but for down minutes of
// the hours named by how many hours ago they are.
func (e *env) counts(from time.Time, down map[int]float64) (hours, days []map[string]any) {
	hour, day := e.now.UTC().Truncate(time.Hour), e.now.UTC().Truncate(24*time.Hour)
	lost := map[int64]float64{}
	for h := 47; h >= 0; h-- {
		at := hour.Add(-time.Duration(h) * time.Hour)
		if at.Add(time.Hour).After(from) {
			hours = append(hours, map[string]any{"s": at.Unix(), "u": 60, "ut": 3600 - 60*down[h], "dt": 60 * down[h]})
			lost[at.Truncate(24*time.Hour).Unix()] += down[h]
		}
	}
	for d := 69; d >= 0; d-- {
		at := day.AddDate(0, 0, -d)
		if at.Add(24 * time.Hour).After(from) {
			l := lost[at.Unix()]
			days = append(days, map[string]any{"s": at.Unix(), "u": 1440, "ut": 86400 - 60*l, "dt": 60 * l})
		}
	}
	return hours, days
}

// newEnv is a Beacon with four monitors and one paused, two machines, an owner (alice), a viewer without
// machines (vera) and an on-call person who may use web alone (bob), and what they did.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{now: time.Now().UTC().Truncate(time.Second), vm: &metrics{by: map[string]func(int) (float64, bool){
		"shop": func(i int) (float64, bool) { return 0.1, i >= 40 }, // from eight buckets before the range on
		"pay":  func(i int) (float64, bool) { return 0.3, i%2 == 0 },
		"gone": func(int) (float64, bool) { return 9, true },
	}}}
	e.Env = testutil.NewWith(t, func(d *bridge.Deps) { d.VM, e.cfg = e.vm, d.Config })
	ctx := t.Context()

	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	put := func(kind, name, body string) {
		t.Helper()
		_ = must[any](t)(cfg.Put(ctx, configdb.Actor{Name: "test", Via: "cli"}, kind, name, json.RawMessage(body), ""))
	}
	put(configdb.KindLocation, "us", `{"name": "Los Angeles", "region": "overseas"}`)
	put(configdb.KindLocation, "de", `{"name": "Frankfurt", "region": "overseas"}`)
	put(configdb.KindMonitor, "shop", `{"name": "Shop", "type": "http", "target": "https://shop.example.com/"}`)
	put(configdb.KindMonitor, "pay", `{"name": "Payments", "type": "http", "target": "https://pay.example.com/", "cert_expiry_days": 5}`)
	put(configdb.KindMonitor, "domain", `{"name": "example.com", "type": "rdap", "target": "example.com"}`)
	put(configdb.KindMonitor, "new", `{"name": "New", "type": "tcp", "target": "new.example.com:443"}`)
	put(configdb.KindMonitor, "idle", `{"name": "Idle", "type": "http", "target": "https://idle.example.com/", "paused": true}`)

	state := func(id string, s map[string]any) {
		t.Helper()
		ok(t, e.Store.PutMonitorStates(map[string][]byte{id: must[[]byte](t)(json.Marshal(s))}))
	}
	long := e.ago(70 * 24 * time.Hour)
	event := func(at time.Time, status, previous, reason string) map[string]any {
		return map[string]any{"at": at, "status": status, "previous": previous, "reason": reason}
	}
	result := func(at time.Time, more map[string]any) map[string]any {
		out := map[string]any{"at": at, "ok": true}
		maps.Copy(out, more)
		return out
	}
	// Shop went down three hours ago for 30 minutes, right after a deployment, and 30 hours ago for six.
	hours, days := e.counts(long, map[int]float64{3: 30, 30: 60, 29: 60, 28: 60, 27: 60, 26: 60, 25: 60})
	state("shop", map[string]any{"status": "up", "since": e.ago(150 * time.Minute), "first_seen": long, "hours": hours, "days": days,
		"events": []any{event(e.ago(30*time.Hour), "down", "up", "timeout"), event(e.ago(24*time.Hour+30*time.Minute), "up", "down", ""),
			event(e.ago(6*time.Hour), "maintenance", "up", ""), event(e.ago(5*time.Hour), "up", "maintenance", ""),
			event(e.ago(3*time.Hour), "down", "up", "http_status"), event(e.ago(150*time.Minute), "up", "down", "")},
		"locations": map[string]any{"us": result(e.ago(time.Minute), map[string]any{"cert_expiry": e.now.Add(12*24*time.Hour + time.Hour)}), "de": result(e.ago(20*time.Minute), nil)}})
	// Payments has been down since 26 hours ago.
	hours, days = e.counts(long, map[int]float64{0: 60, 1: 60, 2: 60})
	state("pay", map[string]any{"status": "down", "since": e.ago(26 * time.Hour), "reason": "connect", "first_seen": long, "hours": hours, "days": days,
		"events":    []any{event(e.ago(26*time.Hour), "down", "up", "connect")},
		"locations": map[string]any{"us": result(e.ago(time.Minute), map[string]any{"cert_expiry": e.now.Add(12 * 24 * time.Hour)})}})
	hours, days = e.counts(long, nil)
	state("domain", map[string]any{"status": "up", "since": long, "first_seen": long, "hours": hours, "days": days,
		"locations": map[string]any{"us": result(e.ago(time.Minute), map[string]any{"domain_expiry": e.now.Add(20*24*time.Hour + time.Hour)})}})
	hours, days = e.counts(e.ago(2*time.Hour), nil)
	state("new", map[string]any{"status": "up", "since": e.ago(2 * time.Hour), "first_seen": e.ago(2*time.Hour + time.Second), "hours": hours, "days": days,
		"events": []any{event(e.ago(2*time.Hour), "up", "unknown", "")}})
	e.ev = monitor.New(monitor.Deps{Monitors: cfg.Monitors, Locations: func() map[string]string { return map[string]string{"us": "overseas", "de": "overseas"} }, Store: e.Store})

	e.gate = must[*sshgate.Gate](t)(sshgate.New(sshgate.Deps{Store: e.Store, Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()}))
	for _, m := range []store.Machine{{Name: "web", Address: "web.example.com:22", User: "deploy", Note: "The shop", Added: long}, {Name: "db", Address: "db.example.com:22", User: "deploy", Added: long}} {
		ok(t, e.Store.PutMachine(m))
	}
	code, _, err := e.Store.CreateSetupLink()
	ok(t, err)
	_ = must[any](t)(e.Bridge.Join(ctx, code, "alice", "Alice Ng", "correct horse battery"))
	for name, role := range map[string]string{"bob": "oncall", "vera": "viewer"} {
		inv := must[bridge.LinkView](t)(e.Bridge.Invite(ctx, cli, role, ""))
		u := must[*url.URL](t)(url.Parse(inv.URL))
		_ = must[any](t)(e.Bridge.Join(ctx, u.Query().Get("code"), name, strings.ToUpper(name), "correct horse battery"))
	}
	_, err = e.Store.DeleteAccessRule(store.EveryoneRuleID, "test", "test", nil) // which gives everyone every machine
	ok(t, err)
	e.rule(t, "bob on web", store.Subject{Kind: store.SubjectPerson, Name: "bob"}, "web")

	e.session(t, "alice", "web", "shell", 2*time.Hour)
	e.session(t, "alice", "db", "shell", time.Hour)
	e.session(t, "alice", "db", "exec", time.Hour) // a command, not a session
	e.session(t, "bob", "web", "shell", 23*time.Hour)
	e.session(t, "bob", "web", "shell", 25*time.Hour)
	e.session(t, "bob", "web", "shell", 40*time.Hour)
	for i := range 5 {
		e.command(t, "alice", "db", time.Duration(i+1)*time.Hour)
	}
	e.command(t, "bob / codex", "web", 30*time.Minute)
	for _, kind := range []string{"job", store.KindBeacon} { // listed apart, and counted nowhere here
		ok(t, e.Store.RecordCommand(store.CommandRecord{Time: e.ago(20 * time.Minute), Session: "20261101-000000-abcdef-1", Actor: "carol", Machine: "web", Kind: kind, Via: "console", Command: "cat /etc/hidden-command"}))
	}
	for _, s := range []store.SignIn{
		{Username: "bob", Kind: store.SignInConsole, Method: "password", Result: store.SignInWrongPassword, Time: e.ago(5 * time.Hour)},
		{Username: "bob", Kind: store.SignInConsole, Method: "password", Result: store.SignInSuccess, Time: e.ago(5 * time.Hour)},
		{Username: "alice", Kind: store.SignInConsole, Method: "password", Result: store.SignInLocked, Time: e.ago(4 * time.Hour)},
		{Username: "alice", Kind: store.SignInConsole, Method: "password", Result: store.SignInSuccess, Time: e.ago(60 * time.Hour)},
	} {
		ok(t, e.Store.RecordSignIn(s))
	}
	for _, c := range []store.Change{
		{Time: e.ago(3*time.Hour + 20*time.Minute), Kind: "deploy", Service: "shop", Summary: "shop 2.17.9", Source: "ci"},
		{Time: e.ago(3*time.Hour + 6*time.Minute), Kind: "deploy", Service: "shop", Summary: "shop 2.18.0", Source: "ci"},
		{Time: e.ago(3*time.Hour + time.Minute), Kind: "config", Machine: "web", Summary: "nginx reloaded", Source: "ci"},
		{Time: e.ago(26*time.Hour + 31*time.Minute), Kind: "deploy", Service: "pay", Summary: "pay 3.2.0", Source: "ci"},
	} {
		_ = must[any](t)(e.Store.PutChange(c, e.ago(60*24*time.Hour)))
	}
	e.svc = Service{Bridge: e.Bridge, Store: e.Store, Gate: e.gate, Now: func() time.Time { return e.now },
		Monitors: &monitors.Service{Config: cfg, Eval: e.ev, Bridge: e.Bridge}}
	return e
}

func (e *env) rule(t *testing.T, name string, who store.Subject, machines ...string) {
	t.Helper()
	_, _, err := e.Store.SaveAccessRule(store.AccessRule{Name: name, Subjects: []store.Subject{who}, Machines: store.MachineSelector{Names: machines}}, 0, "test", "test", nil)
	ok(t, err)
}

func (e *env) session(t *testing.T, who, machine, kind string, ago time.Duration) {
	t.Helper()
	e.n++
	start := e.ago(ago)
	m, _ := e.Store.Machine(machine)
	r := store.SessionRecord{ID: fmt.Sprintf("%s-%06x-1", start.Format("20060102-150405"), e.n), Agent: who, Principal: "user:" + who, Via: "ssh", Machine: machine, MachineRegistration: m.Registration(),
		Kind: kind, Started: start, Ended: start.Add(time.Minute)}
	if kind == "exec" {
		r.Command = "cat /etc/hidden-command"
	}
	ok(t, e.Store.PutSession(r))
}

func (e *env) command(t *testing.T, who, machine string, ago time.Duration) {
	t.Helper()
	ok(t, e.Store.RecordCommand(store.CommandRecord{Time: e.ago(ago), Session: "20261101-000000-abcdef-1", Actor: who, Machine: machine, Kind: "exec", Via: "ssh", Command: "cat /etc/hidden-command"}))
}

func (e *env) person(t *testing.T, name string) store.Principal {
	t.Helper()
	p, found := e.Store.PrincipalWith("user:"+name, "")
	if !found {
		t.Fatalf("no account %s", name)
	}
	return p
}

func (e *env) token(t *testing.T, scopes ...string) store.Principal {
	t.Helper()
	e.n++
	name := fmt.Sprintf("script-%d", e.n)
	e.Token(t, name, scopes...)
	p, found := e.Store.PrincipalWith("token:"+name, "token:"+name)
	if !found {
		t.Fatalf("no token %s", name)
	}
	return p
}

func (e *env) get(t *testing.T, p store.Principal, days int) Overview {
	t.Helper()
	out, err := e.svc.Overview(t.Context(), p, "api", days)
	ok(t, err)
	return out
}

// keys are an answer's keys and its figures', and the answer as it is sent.
func keys(t *testing.T, o Overview) (parts, figures, body string) {
	t.Helper()
	b := must[[]byte](t)(json.Marshal(o))
	var m, f map[string]json.RawMessage
	ok(t, json.Unmarshal(b, &m))
	ok(t, json.Unmarshal(m["figures"], &f))
	for _, k := range []string{"from", "to", "bucket_seconds", "figures"} {
		if _, ok := m[k]; !ok {
			t.Errorf("no %s", k)
		}
		delete(m, k)
	}
	return strings.Join(slices.Sorted(maps.Keys(m)), " "), strings.Join(slices.Sorted(maps.Keys(f)), " "), string(b)
}

func num(v *float64) any {
	if v == nil {
		return "null"
	}
	return *v
}

func is(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		t.Errorf("%s: %v, want %v", what, num(got), want)
	}
}

func total(series []*float64) float64 {
	n := 0.0
	for _, v := range series {
		if v != nil {
			n += *v
		}
	}
	return n
}

func (o Overview) monitor(t *testing.T, id string) Monitor {
	t.Helper()
	i := slices.IndexFunc(o.Monitors, func(m Monitor) bool { return m.ID == id })
	if i < 0 {
		t.Fatalf("no monitor %s", id)
	}
	return o.Monitors[i]
}

// Each part is there for whoever could read it on its own route, and for nobody else.
func TestPartsByScope(t *testing.T) {
	e := newEnv(t)
	watched, status := "outages response_ms uptime", "attention changes machines monitors monitors_total online people untrusted"
	for _, c := range []struct {
		name           string
		who            store.Principal
		parts, figures string
	}{
		{"an unrelated token", e.token(t, "metrics:read"), "attention", ""},
		{"config:write", e.token(t, "config:write"), "attention monitors monitors_total", watched},
		{"status:read", e.token(t, "status:read"), status, "outages response_ms sessions uptime"},
		{"sessions:read", e.token(t, "sessions:read"), "attention people", "commands jobs transfers"},
		{"machines:ssh", e.token(t, "machines:ssh"), "attention machines online people", "commands jobs sessions transfers"},
		{"kubernetes:access", e.token(t, "kubernetes:access"), "attention online people", "commands sessions"},
		{"accounts:write", e.token(t, "accounts:write"), "attention", "sign_in_failures"},
		{"a viewer", e.person(t, "vera"), status, "commands jobs outages response_ms sessions sign_in_failures transfers uptime"},
		{"an owner", e.person(t, "alice"), status, "commands jobs outages response_ms sessions sign_in_failures transfers uptime"},
	} {
		o := e.get(t, c.who, 1)
		parts, figures, body := keys(t, o)
		if parts != c.parts || figures != c.figures {
			t.Errorf("%s: parts %q, figures %q; want %q, %q", c.name, parts, figures, c.parts, c.figures)
		}
		if strings.Contains(body, "hidden-command") {
			t.Errorf("%s: a command's text is in the answer", c.name)
		}
		if out := slices.ContainsFunc(o.Monitors, func(m Monitor) bool {
			return slices.ContainsFunc(m.Outages, func(x Outage) bool { return x.After != nil })
		}); out != strings.Contains(c.parts, "changes") {
			t.Errorf("%s: a deployment before an outage: %v", c.name, out)
		}
	}
	// without the SSH channel, and without monitors, their parts are left out
	e.svc.Gate, e.svc.Monitors = nil, nil
	if parts, figures, _ := keys(t, e.get(t, e.person(t, "alice"), 1)); parts != "attention changes untrusted" || figures != "sign_in_failures" {
		t.Errorf("without a gate and monitors: %q, %q", parts, figures)
	}
}

func TestMachineAccess(t *testing.T) {
	e := newEnv(t)
	ok(t, func() error {
		_, _, err := e.Store.SetMachineConnectivity("db", e.registration("db"), "deploy", "unreachable", e.ago(time.Minute))
		return err
	}())

	// a person without machine access sees no machine, session, person or command of others
	vera := e.get(t, e.person(t, "vera"), 1)
	_, _, body := keys(t, vera)
	for _, hidden := range []string{"alice", "bob", "codex", `"db"`, "db.example.com", `"web"`} {
		if strings.Contains(strings.ReplaceAll(body, `"target":"web"`, ""), hidden) { // a change event names it: /changes shows vera that
			t.Errorf("%s is in the answer for a person without machine access", hidden)
		}
	}
	is(t, "vera's sessions", vera.Figures.Sessions.Value, 0)
	is(t, "vera's commands", vera.Figures.Commands.Value, 0)
	is(t, "vera's failed sign-ins", vera.Figures.SignInFailures.Value, 0)
	if vera.Machines.Total != 0 || len(vera.Machines.Top) != 0 || len(vera.People.Top) != 0 || len(vera.Online) != 0 {
		t.Errorf("vera: %+v %+v %+v", vera.Machines, vera.People, vera.Online)
	}
	if vera.Figures.Sessions.Previous != nil || vera.Figures.Commands.Previous != nil {
		t.Error("vera has no records to compare with, and must not learn that others have")
	}

	// one who may use web sees web, whoever used it
	bob := e.get(t, e.person(t, "bob"), 1)
	is(t, "bob's sessions", bob.Figures.Sessions.Value, 2)
	is(t, "bob's commands", bob.Figures.Commands.Value, 1)
	is(t, "bob's failed sign-ins", bob.Figures.SignInFailures.Value, 1)
	if m := bob.Machines; m.Total != 1 || m.Used != 1 || len(m.Top) != 1 || m.Top[0].Name != "web" || m.Top[0].Note != "The shop" || *m.Top[0].Sessions != 2 || *m.Top[0].Commands != 1 {
		t.Errorf("bob's machines: %+v", bob.Machines)
	}
	if slices.ContainsFunc(bob.Attention, func(a Attention) bool { return a.Kind == KindMachine }) {
		t.Errorf("bob sees that db is unreachable: %+v", bob.Attention)
	}
	names := map[string]PersonUse{}
	for _, p := range bob.People.Top {
		names[p.Name] = p
	}
	if names["bob"].DisplayName != "BOB" || names["alice"].DisplayName != "" || names["bob / codex"].Kind != "agent" || names["alice"].Kind != "person" {
		t.Errorf("bob's people: %+v", bob.People.Top)
	}

	// the owner sees everything
	alice := e.get(t, e.person(t, "alice"), 1)
	is(t, "alice's sessions", alice.Figures.Sessions.Value, 3) // one command's session is not one
	is(t, "alice's commands", alice.Figures.Commands.Value, 6)
	is(t, "alice's failed sign-ins", alice.Figures.SignInFailures.Value, 2)
	if m := alice.Machines; m.Total != 2 || m.Reachable != 0 || m.Used != 2 || m.Top[0].Name != "db" || *m.Top[0].Sessions != 1 || *m.Top[0].Commands != 5 {
		t.Errorf("alice's machines: %+v", alice.Machines)
	}
	if p := alice.People.Top; len(p) != 3 || p[0].Name != "alice" || p[0].DisplayName != "Alice Ng" || *p[0].Sessions != 2 || *p[0].Commands != 5 || p[1].Name != "bob" && p[1].Name != "bob / codex" {
		t.Errorf("alice's people: %+v", alice.People.Top)
	}
	// a count the caller may not read is left out, not nought
	meta := e.get(t, e.token(t, "status:read"), 1)
	if len(meta.Machines.Top) != 2 || meta.Machines.Top[0].Commands != nil || meta.People.Top[0].Sessions == nil || meta.People.Top[0].Commands != nil {
		t.Errorf("status:read reads no commands: %+v", meta.Machines.Top)
	}
}

func (e *env) registration(machine string) string {
	m, _ := e.Store.Machine(machine)
	return m.Registration()
}

func TestRangesAndBuckets(t *testing.T) {
	e := newEnv(t)
	alice := e.person(t, "alice")
	for days, want := range map[int][2]int{1: {48, 1800}, 7: {56, 10800}, 30: {60, 43200}} {
		o := e.get(t, alice, days)
		if !o.To.Equal(e.now) || !o.From.Equal(e.now.AddDate(0, 0, -days)) || o.BucketSeconds != want[1] {
			t.Errorf("%d days: from %v to %v by %d", days, o.From, o.To, o.BucketSeconds)
		}
		f := o.Figures
		for name, x := range map[string]*Figure{"uptime": f.Uptime, "outages": f.Outages, "response_ms": f.ResponseMS, "sessions": f.Sessions, "commands": f.Commands, "sign_in_failures": f.SignInFailures} {
			if len(x.Series) != want[0] {
				t.Errorf("%d days: %s has %d values, want %d", days, name, len(x.Series), want[0])
			}
		}
		for name, x := range map[string]*Figure{"outages": f.Outages, "sessions": f.Sessions, "commands": f.Commands, "sign_in_failures": f.SignInFailures} {
			is(t, fmt.Sprintf("%d days: the sum of %s", days, name), x.Value, total(x.Series))
		}
	}
	day := e.get(t, alice, 1)
	is(t, "two hours ago", day.Figures.Sessions.Series[44], 1)
	is(t, "23 hours ago", day.Figures.Sessions.Series[2], 1)
	for _, days := range []int{0, 2, -1, 31, 365} {
		if _, err := e.svc.Overview(t.Context(), alice, "api", days); !errors.Is(err, bridge.ErrBadInput) {
			t.Errorf("%d days: %v", days, err)
		}
	}
}

func TestPrevious(t *testing.T) {
	e := newEnv(t)
	alice := e.person(t, "alice")
	day, week := e.get(t, alice, 1).Figures, e.get(t, alice, 7).Figures
	is(t, "sessions the day before", day.Sessions.Previous, 2)
	is(t, "outages the day before", day.Outages.Previous, 2)
	is(t, "failed sign-ins the day before, when one signed in earlier still", day.SignInFailures.Previous, 0)
	if day.Commands.Previous != nil {
		t.Errorf("no command is older than a day: %v", *day.Commands.Previous)
	}
	if week.Sessions.Previous != nil || week.SignInFailures.Previous != nil {
		t.Errorf("nothing is older than a week: %v %v", num(week.Sessions.Previous), num(week.SignInFailures.Previous))
	}
	is(t, "outages the week before", week.Outages.Previous, 0) // the monitors were there
	// a quiet day after a busy one has none, rather than nothing known
	is(t, "commands of bob's machine", e.get(t, e.person(t, "bob"), 1).Figures.Commands.Value, 1)
	e.command(t, "alice", "db", 50*time.Hour)
	is(t, "commands the day before, when one is older", e.get(t, alice, 1).Figures.Commands.Previous, 0)

	// what is not kept long enough to compare with has no number
	r := span{from: e.ago(24 * time.Hour), to: e.now, days: 1, width: 30 * time.Minute, n: 48}
	f, err := counted(r, make([]int, 96), 36*time.Hour, func() (bool, error) { return true, nil })
	if err != nil || f.Previous != nil {
		t.Errorf("kept a day and a half: %+v %v", f, err)
	}
}

func TestMonitors(t *testing.T) {
	e := newEnv(t)
	shopDown := e.ago(3 * time.Hour)
	ok(t, e.Bridge.HandleWebhook(t.Context(), alertmanager.Webhook{Version: "4", GroupKey: `{}:{service="shop"}`, Status: "firing",
		GroupLabels: map[string]string{"alertname": "ServiceDown", "service": "shop"}, CommonLabels: map[string]string{"alertname": "ServiceDown", "service": "shop", "severity": "critical"},
		Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "s", StartsAt: shopDown, Labels: map[string]string{"alertname": "ServiceDown", "service": "shop", "monitor": "shop"}}}}))
	o := e.get(t, e.person(t, "alice"), 1)

	var order []string
	for _, m := range o.Monitors {
		order = append(order, m.ID)
	}
	if strings.Join(order, " ") != "pay shop domain new" || *o.MonitorsTotal != 4 {
		t.Errorf("the least steady first, the paused one left out: %v of %d", order, *o.MonitorsTotal)
	}
	// one began before the range and goes on
	pay := o.monitor(t, "pay")
	if len(pay.Outages) != 1 || !pay.Outages[0].From.Equal(e.ago(26*time.Hour)) || pay.Outages[0].To != nil || pay.Outages[0].Reason != "connect" {
		t.Errorf("pay: %+v", pay.Outages)
	}
	if pay.Outages[0].After != nil { // 31 minutes before
		t.Errorf("a deployment too long before: %+v", pay.Outages[0].After)
	}
	// one is over; the last deployment before it, not the change of configuration after that
	shop := o.monitor(t, "shop")
	if len(shop.Outages) != 1 || !shop.Outages[0].From.Equal(shopDown) || !shop.Outages[0].To.Equal(e.ago(150*time.Minute)) {
		t.Fatalf("shop: %+v", shop.Outages)
	}
	if a := shop.Outages[0].After; a == nil || a.Summary != "shop 2.18.0" || a.Seconds != 360 || a.ID == "" {
		t.Errorf("after: %+v", a)
	}
	if shop.Outages[0].Alert != bridge.GroupID(`{}:{service="shop"}`) || pay.Outages[0].Alert != "" {
		t.Errorf("alerts: %q %q", shop.Outages[0].Alert, pay.Outages[0].Alert)
	}
	if m := shop.Maintenance; len(m) != 1 || !m[0].From.Equal(e.ago(6*time.Hour)) || !m[0].To.Equal(e.ago(5*time.Hour)) {
		t.Errorf("maintenance: %+v", m)
	}
	if s := o.monitor(t, "new").Since; s == nil || !s.Equal(e.ago(2*time.Hour)) || shop.Since != nil || o.monitor(t, "domain").Since != nil {
		t.Errorf("known since: %v %v", s, shop.Since)
	}

	// one outage began in the range; both count towards the time
	is(t, "outages", o.Figures.Outages.Value, 1)
	is(t, "its bucket", o.Figures.Outages.Series[42], 1)
	if *o.Figures.Outages.Seconds != 24*3600+1800 {
		t.Errorf("down for %d seconds", *o.Figures.Outages.Seconds)
	}

	is(t, "shop's response time", shop.ResponseMS, 100)
	is(t, "pay's response time", pay.ResponseMS, 300)
	if o.monitor(t, "domain").ResponseMS != nil {
		t.Error("a response time nobody measured")
	}
	is(t, "response time", o.Figures.ResponseMS.Value, 200)
	is(t, "response time the day before", o.Figures.ResponseMS.Previous, 200)
	is(t, "both", o.Figures.ResponseMS.Series[0], 200)
	is(t, "shop alone", o.Figures.ResponseMS.Series[1], 100)
	if e.vm.asked != 1 {
		t.Errorf("%d queries for the response times", e.vm.asked)
	}

	if c := o.Changes; len(c) != 3 || c[0].Summary != "shop 2.17.9" || c[2].Kind != "config" || c[2].Target != "web" || c[1].Target != "shop" || c[1].Source != "ci" {
		t.Errorf("changes, the oldest first: %+v", c)
	}
}

// A monitor's uptime is the number the monitors' page gives for the same time.
func TestUptimeIsTheMonitorsPage(t *testing.T) {
	e := newEnv(t)
	alice := e.person(t, "alice")
	day, week, month := e.get(t, alice, 1), e.get(t, alice, 7), e.get(t, alice, 30)
	sum := map[int]float64{}
	same := func(id string, days int, got, want *float64) {
		t.Helper()
		if got == nil || want == nil || math.Abs(*got/100-*want) > 1e-8 {
			t.Errorf("%s over %d days: %v, on its page %v", id, days, num(got), num(want))
			return
		}
		sum[days] += *want
	}
	list := e.svc.Monitors.List(monitors.Filter{}).Monitors
	watched := 0
	for _, it := range list {
		if it.Paused {
			continue
		}
		watched++
		stats := e.ev.Stats(it.Monitor)
		same(it.ID, 1, day.monitor(t, it.ID).Uptime, it.State.Uptime24h)
		same(it.ID, 7, week.monitor(t, it.ID).Uptime, stats.Uptime7d)
		same(it.ID, 30, month.monitor(t, it.ID).Uptime, stats.Uptime30d)
	}
	for days, o := range map[int]Overview{1: day, 7: week, 30: month} {
		is(t, fmt.Sprintf("their mean over %d days", days), o.Figures.Uptime.Value, 100*sum[days]/float64(watched))
	}
	if *day.monitor(t, "pay").Uptime == 100 || *day.monitor(t, "shop").Uptime == 100 {
		t.Error("the test's outages do not show")
	}
	// the new monitor is not taken for one that was up before it was there
	if s := day.Figures.Uptime.Series; s[0] == nil || s[47] == nil {
		t.Errorf("the course: %v %v", num(s[0]), num(s[47]))
	}
}

func TestWithoutVictoriaMetrics(t *testing.T) {
	e := newEnv(t)
	alice := e.person(t, "alice")
	empty := func(why string) {
		t.Helper()
		o := e.get(t, alice, 1)
		f := o.Figures.ResponseMS
		if f == nil || f.Value != nil || f.Previous != nil || len(f.Series) != 48 || slices.ContainsFunc(f.Series, func(v *float64) bool { return v != nil }) || o.monitor(t, "shop").ResponseMS != nil {
			t.Errorf("%s: %+v", why, f)
		}
		if o.Figures.Uptime.Value == nil || *o.Figures.Outages.Value != 1 {
			t.Errorf("%s: what Beacon counts itself is gone", why)
		}
	}
	e.vm.err = errors.New("connection refused")
	empty("down")
	e.vm.err, e.vm.slow = nil, true
	defer func(d time.Duration) { metricsTimeout = d }(metricsTimeout)
	if metricsTimeout > 3*time.Second {
		t.Errorf("it may take %v", metricsTimeout)
	}
	metricsTimeout = 50 * time.Millisecond
	e.vm.given = time.Hour
	empty("slow") // it answers only when its time is up: with no deadline the test would hang
	if e.vm.given > metricsTimeout {
		t.Errorf("the query was given %v", e.vm.given)
	}
}

func TestAttention(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	_, _, err := e.Store.SetMachineConnectivity("db", e.registration("db"), "deploy", "unreachable", e.ago(2*time.Minute))
	ok(t, err)
	_, _, err = e.Store.SetMachineConnectivity("web", e.registration("web"), "deploy", "ready", e.ago(2*time.Minute))
	ok(t, err)
	for name, ttl := range map[string]time.Duration{"ci": 5*24*time.Hour + time.Hour, "later": 15 * 24 * time.Hour} {
		_, _, err := e.Store.CreateToken(name, []string{"status:read"}, ttl, "test")
		ok(t, err)
	}
	agent := must[bridge.AgentCreated](t)(e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "codex", Owner: "bob", Preset: "oncall", TTL: 3*24*time.Hour + time.Hour}))
	_ = must[any](t)(e.Store.CreateGrant(store.Grant{Agent: "codex", Client: "c", ClientName: "Codex", Expires: e.now.Add(2*24*time.Hour + time.Hour)}, false))
	day := 24 * time.Hour
	for _, w := range []store.Maintenance{
		{ID: "soon", Title: "Database upgrade", Services: []string{"pay"}, StartsAt: e.now.Add(2 * day), EndsAt: e.now.Add(2*day + time.Hour)},
		{ID: "far", Title: "Far", Services: []string{"pay"}, StartsAt: e.now.Add(8 * day), EndsAt: e.now.Add(8*day + time.Hour)},
		{ID: "off", Title: "Called off", Services: []string{"pay"}, StartsAt: e.now.Add(2 * day), EndsAt: e.now.Add(3 * day), Cancelled: true},
		{ID: "nightly", Title: "Backups", Services: []string{"pay"}, StartsAt: e.ago(40 * day), EndsAt: e.now.Add(300 * day), Schedule: &store.MaintenanceSchedule{Strategy: store.MaintenanceCron, Cron: "* * * * *", Minutes: 1}},
	} {
		ok(t, e.Store.PutMaintenance(w, e.ago(90*day)))
	}

	o := e.get(t, e.person(t, "alice"), 1)
	var got []string
	byID := map[string]Attention{}
	for _, a := range o.Attention {
		got = append(got, a.Kind+" "+a.ID)
		byID[a.ID] = a
	}
	grant := e.Store.Grants("codex")[0].ID
	want := []string{"location de", "machine db", "maintenance nightly", "maintenance soon", "token " + grant, "token " + agent.Token.Name, "token ci", "certificate shop", "domain domain"}
	if !slices.Equal(got, want) { // pay's certificate is past its own five days
		t.Errorf("attention:\n%v\nwant\n%v", got, want)
	}
	if a := byID["shop"]; a.Name != "Shop" || *a.Days != 12 {
		t.Errorf("certificate: %+v", a)
	}
	if a := byID["domain"]; a.Name != "example.com" || *a.Days != 20 {
		t.Errorf("domain: %+v", a)
	}
	if a := byID["db"]; a.Status != "unreachable" || !a.At.Equal(e.ago(2*time.Minute)) || a.Days != nil {
		t.Errorf("machine: %+v", a)
	}
	if a := byID["de"]; a.Name != "Frankfurt" || !a.At.Equal(e.ago(20*time.Minute)) {
		t.Errorf("location: %+v", a)
	}
	if a := byID["soon"]; a.Name != "Database upgrade" || !a.Until.Equal(e.now.Add(2*day+time.Hour)) {
		t.Errorf("maintenance: %+v", a)
	}
	if o.Machines.Reachable != 1 {
		t.Errorf("machines: %+v", o.Machines)
	}

	// bob sees his agent's credentials and nobody else's; a token of its own sees itself
	tokens := func(p store.Principal) (out []string) {
		for _, a := range e.get(t, p, 1).Attention {
			if a.Kind == KindToken {
				out = append(out, a.ID)
			}
		}
		return out
	}
	if got := tokens(e.person(t, "bob")); !slices.Equal(got, []string{grant, agent.Token.Name}) {
		t.Errorf("bob's tokens: %v", got)
	}
	if got := tokens(e.person(t, "vera")); got != nil {
		t.Errorf("vera's tokens: %v", got)
	}
	ci, _ := e.Store.PrincipalWith("token:ci", "token:ci")
	if got := tokens(ci); !slices.Equal(got, []string{"ci"}) {
		t.Errorf("ci's tokens: %v", got)
	}
}

// A healing rule that is on and cannot run its job is one line of what needs handling, for whoever may see
// the rules.
func TestAttentionOfRules(t *testing.T) {
	e := newEnv(t)
	off := false
	e.cfg.Agents = []config.Agent{
		{Name: "restart", Kind: config.RuleJob, Job: "gone", SavedBy: "user:alice"},
		{Name: "off", Kind: config.RuleJob, Job: "gone", SavedBy: "user:alice", Enabled: &off},
		{Name: "agent", Kind: config.RuleWebhook, URL: "https://agents.example.com/"},
	}
	rules := func(p store.Principal) (out []string) {
		for _, a := range e.get(t, p, 1).Attention {
			if a.Kind == KindRule {
				out = append(out, a.ID+" "+a.Status)
			}
		}
		return out
	}
	if got := rules(e.person(t, "alice")); !slices.Equal(got, []string{"restart ssh.disabled"}) {
		t.Errorf("an owner's: %v", got)
	}
	if got := rules(e.person(t, "vera")); got != nil {
		t.Errorf("a viewer's: %v", got)
	}
	// an agent sees them by what it may do, as people do: one that administers, not an operator, and not one
	// whose person is no owner
	for _, a := range []struct {
		name, owner, preset string
		want                []string
	}{{"root", "alice", store.PresetOwner, []string{"restart ssh.disabled"}}, {"worker", "alice", "operator", nil}, {"bobs", "bob", store.PresetOwner, nil}} {
		_ = must[store.Agent](t)(e.Store.CreateAgent(store.Agent{Name: a.name, Owner: a.owner, Preset: a.preset, CreatedBy: "cli:root"}))
		if _, _, err := e.Store.CreateAgentToken(a.name, time.Hour, "cli:root"); err != nil {
			t.Fatal(err)
		}
		p, found := e.Store.Principal("agent:" + a.name)
		if !found {
			t.Fatalf("no agent %s", a.name)
		}
		if got := rules(p); !slices.Equal(got, a.want) {
			t.Errorf("agent %s of %s: %v", a.name, a.owner, got)
		}
	}
}

// A callback whose latest runs failed is a line of what needs handling, until one arrives or it is off.
func TestAttentionToFailingRules(t *testing.T) {
	e := newEnv(t)
	status := http.StatusBadRequest
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	t.Cleanup(receiver.Close)
	e.cfg.Agents = []config.Agent{{Name: "callback", Kind: config.RuleWebhook, URL: receiver.URL, Secret: strings.Repeat("s", 32), Severities: []string{"critical"}}}
	alice := e.person(t, "alice")
	rows := func() (out []string) {
		for _, a := range e.get(t, alice, 1).Attention {
			if a.Kind == KindRule {
				out = append(out, a.ID+" "+a.Status)
			}
		}
		return out
	}
	calls := 0
	call := func() {
		t.Helper()
		calls++
		at := e.now.Add(time.Duration(calls-20) * time.Minute)
		w := alertmanager.Webhook{Version: "4", GroupKey: "g", Status: "firing", GroupLabels: map[string]string{"alertname": "ServiceDown", "service": "shop"},
			CommonLabels: map[string]string{"alertname": "ServiceDown", "service": "shop", "severity": "critical"}, CommonAnnotations: map[string]string{"summary": "Shop is down"},
			Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "f", StartsAt: at}}}
		for _, s := range []string{"firing", "resolved"} {
			w.Status, w.Alerts[0].Status = s, s
			if s == "resolved" {
				w.Alerts[0].EndsAt = at.Add(time.Second)
			}
			if err := e.Bridge.HandleWebhook(t.Context(), w); err != nil {
				t.Fatal(err)
			}
			for wait := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) { // the call is made aside
				r := e.Bridge.HealingRules("")[0].Runs
				if len(r) == calls && r[0].Status != "pending" {
					break
				}
				if time.Now().After(wait) {
					t.Fatalf("call %d was not made: %+v", calls, r)
				}
			}
		}
	}
	call()
	if got := rows(); got != nil {
		t.Errorf("one failure: %v", got)
	}
	call()
	if got := rows(); !slices.Equal(got, []string{"callback failing"}) {
		t.Errorf("two failures: %v", got)
	}
	off := false
	e.cfg.Agents[0].Enabled = &off
	if got := rows(); got != nil {
		t.Errorf("switched off: %v", got)
	}
	e.cfg.Agents[0].Enabled = nil
	status = http.StatusOK
	call()
	if got := rows(); got != nil {
		t.Errorf("one arrived: %v", got)
	}
}

// A location whose machine's registered expiry has passed says so, not that its probe is offline.
func TestAttentionToExpiredLocations(t *testing.T) {
	e := newEnv(t)
	alice, today := e.person(t, "alice"), e.now.UTC().Truncate(day)
	rows := func(expires time.Time) (out []string) {
		t.Helper()
		body := json.RawMessage(`{"kind": "vps", "expires": "` + expires.Format(time.DateOnly) + `"}`)
		if _, err := e.svc.Monitors.Config.Put(t.Context(), configdb.Actor{Name: "test", Via: "cli"}, configdb.KindResource, "de", body, ""); err != nil {
			t.Fatal(err)
		}
		for _, a := range e.get(t, alice, 1).Attention {
			if a.Kind == KindLocation && a.ID == "de" {
				out = append(out, a.Name+" "+a.Status+" "+a.At.Format(time.DateOnly))
			}
		}
		return out
	}
	if got := rows(today.AddDate(0, 0, -26)); !slices.Equal(got, []string{"Frankfurt expired " + today.AddDate(0, 0, -25).Format(time.DateOnly)}) {
		t.Errorf("expired 26 days ago: %v", got)
	}
	for _, a := range rows(today) { // its last day still counts
		if strings.Contains(a, LocationExpired) {
			t.Errorf("expires today: %v", a)
		}
	}
}

// TestAttentionToChannels: critical alerts that reach nobody are one row, the first, however many monitors
// they are of, and a channel that fails again and again is a row of its own; both only for whoever may read
// the channels.
func TestAttentionToChannels(t *testing.T) {
	e := newEnv(t)
	ctx, alice, who := t.Context(), e.person(t, "alice"), channels.Actor{Name: "alice", Via: "api"}
	e.cfg.Escalation = map[string]config.Policy{"critical": {Channel: "none"}, "warning": {Channel: "none"}, "info": {Channel: "none"}}
	fails := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	t.Cleanup(fails.Close)
	now, ms := e.now, e.svc.Monitors.Config.Monitors
	ch := must[*channels.Service](t)(channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32), Monitors: ms, Now: func() time.Time { return now }}))
	e.svc.Channels = ch
	rows := func(p store.Principal) (out []string) {
		for i, a := range e.get(t, p, 1).Attention {
			if a.Kind == KindUnheard || a.Kind == KindChannel {
				out = append(out, fmt.Sprint(i, " ", a.Kind, " ", a.ID, " ", a.Name, " ", a.Status))
			}
		}
		return out
	}
	is := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	is("no channel, no recipient", rows(alice), "0 unheard critical Critical alerts ")
	is("whoever may not read the channels", rows(e.token(t, "machines:ssh")))

	in := channels.Input{Name: "Ops", Type: "discord", Default: true, Secrets: map[string]string{"webhook_url": fails.URL}}
	_ = must[any](t)(ch.Save(ctx, who, in, false))
	is("a channel", rows(alice))
	for range 2 {
		ch.Notify(bridge.Transition{Event: "firing", Group: "g", Episode: "e", Severity: "critical", Title: "Shop is down", Monitor: "shop", StartsAt: e.now})
		ch.Deliver(ctx)
		now = now.Add(2 * time.Minute)
	}
	is("it fails twice, beside a location that is silent for longer", rows(alice), "1 channel ops Ops ")

	_ = must[any](t)(e.svc.Monitors.Config.Put(ctx, configdb.Actor{Name: "test", Via: "cli"}, configdb.KindMonitor, "pay", json.RawMessage(`{"name": "Payments", "type": "http", "target": "https://pay.example.com/", "channels": ["gone"]}`), ""))
	is("one monitor's reach nobody", rows(alice), "0 unheard pay Payments monitor", "2 channel ops Ops ")
	_ = must[any](t)(ch.Delete(ctx, who, "ops"))
	is("nor do the others: one row", rows(alice), "0 unheard critical Critical alerts ")
}

// away is a Feishu app that reaches nobody in their own chats.
type away struct{ feishu.API }

func (away) SendCard(context.Context, string, feishu.Card, string) (string, error) {
	return "", errors.New("feishu send: code 230013: Bot has NO availability to this user.")
}

// TestAttentionToRecipients: the recipients whom the Feishu app does not reach in their own chats are one row, by name.
func TestAttentionToRecipients(t *testing.T) {
	e := newEnv(t)
	now, cfg := e.now, *e.cfg
	cfg.Escalation = map[string]config.Policy{"critical": {Channel: "app"}}
	cfg.Feishu.OnCall = []config.OnCaller{{Name: "Alice", OpenID: "ou_a"}, {Name: "Bob", OpenID: "ou_b"}, {Name: "Carol", TelegramID: "7"}}
	b := bridge.New(bridge.Deps{Config: &cfg, Store: e.Store, AM: e.AM, Feishu: away{}, Now: func() time.Time { return now }})
	e.svc.Channels = must[*channels.Service](t)(channels.New(channels.Deps{Store: e.Store, Bridge: b, Key: make([]byte, 32), Now: func() time.Time { return now }}))
	alice := e.person(t, "alice")
	if err := b.HandleWebhook(t.Context(), alertmanager.Webhook{Version: "4", GroupKey: "k", Status: "firing",
		CommonLabels: map[string]string{"alertname": "Down", "service": "shop", "severity": "critical"},
		Alerts:       []alertmanager.Alert{{Status: "firing", Fingerprint: "k", StartsAt: now}}}); err != nil {
		t.Fatal(err)
	}
	row := func() string {
		for _, a := range e.get(t, alice, 1).Attention {
			if a.Kind == KindChannel {
				return a.ID + " " + a.Name + " " + a.Status
			}
		}
		return ""
	}
	if got := row(); got != "" {
		t.Errorf("after one try: %q", got)
	}
	now = now.Add(2 * time.Minute)
	b.Tick(t.Context())
	if got := row(); got != "feishu_app Alice, Bob "+ChannelRecipients {
		t.Errorf("after two: %q", got)
	}
}

// An open input request waits for the person it asks, and for nobody else: not an owner who is not asked, nor another
// person, nor an agent or a token, whoever asked.
func TestAttentionToInputs(t *testing.T) {
	e := newEnv(t)
	block := must[cipher.Block](t)(aes.NewCipher(make([]byte, 32)))
	e.Store.SetInputKey(must[cipher.AEAD](t)(cipher.NewGCM(block)))
	e.Store.SetClock(func() time.Time { return e.now })
	agent := must[bridge.AgentCreated](t)(e.Bridge.CreateAgent(t.Context(), cli, bridge.AgentInput{Name: "codex", Owner: "bob", Preset: "oncall", TTL: 30 * 24 * time.Hour}))
	codex, found := e.Store.Authenticate(agent.Secret)
	if !found {
		t.Fatal("the agent's token does not work")
	}
	r := must[store.InputRequest](t)(e.Store.AskInput(codex, store.InputRequest{Method: "POST", Path: "/api/v1/changes", Reason: "Which version?", To: "bob",
		Inputs: []store.InputField{{Name: "v", Label: "Version"}}}, []byte(`{"summary": {"$input": "v"}}`), func(store.InputRequest) []store.AuditEntry { return nil }))
	e.svc.Inputs = func(p store.Principal) []store.InputRequest { // as package api has it
		return slices.DeleteFunc(e.Store.Inputs(), func(r store.InputRequest) bool { return !r.MayFill(p) || r.StateAt(e.now) != store.InputOpen })
	}
	of := func(p store.Principal) (out []string) {
		for _, a := range e.get(t, p, 1).Attention {
			if a.Kind == KindInput {
				out = append(out, a.ID+" "+a.Name+" "+a.Status)
			}
		}
		return out
	}
	open := []string{r.ID + " bob / codex Which version?"}
	for _, c := range []struct {
		who  string
		p    store.Principal
		want []string
	}{
		{"its person", e.person(t, "bob"), open}, {"an owner who is not asked", e.person(t, "alice"), nil}, {"somebody else", e.person(t, "vera"), nil},
		{"the agent", codex, nil}, {"a token", e.token(t, "status:read", "accounts:write"), nil},
	} {
		if got := of(c.p); !slices.Equal(got, c.want) {
			t.Errorf("%s has %q, want %q", c.who, got, c.want)
		}
	}
	e.now = e.now.Add(store.InputTTL)
	if got := of(e.person(t, "bob")); got != nil {
		t.Errorf("after it expired: %q", got)
	}
}
