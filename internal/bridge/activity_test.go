package bridge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/atrest"
)

// receiver is where a supervisor's harness listens.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	secret string
	got    []bridge.ActivityPayload
	bodies [][]byte
}

func newReceiver(t *testing.T) *receiver {
	r := &receiver{status: http.StatusAccepted}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		var p bridge.ActivityPayload
		if err := json.Unmarshal(body, &p); err != nil {
			t.Errorf("not a payload: %v", err)
		}
		if want := notify.SignWebhook(r.secret, body); q.Header.Get("X-Beacon-Signature") != want {
			t.Errorf("signed %q, want %q", q.Header.Get("X-Beacon-Signature"), want)
		}
		if q.Header.Get("X-Beacon-Event") != p.Event || q.Header.Get("X-Beacon-Delivery") != p.Delivery || p.Delivery == "" {
			t.Errorf("headers %v say otherwise than %s %s", q.Header, p.Event, p.Delivery)
		}
		r.got, r.bodies = append(r.got, p), append(r.bodies, body)
		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)
	return r
}

// calls are what came since the last look, each event in a word or two.
func (r *receiver) calls() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := [][]string{}
	for _, p := range r.got {
		one := []string{}
		for _, e := range p.Events {
			one = append(one, strings.Join(strings.Fields(e.Kind+" "+e.Type+" "+e.Text), " "))
		}
		out = append(out, one)
	}
	r.got = nil
	return out
}

func (r *receiver) answers(status int) { r.mu.Lock(); r.status = status; r.mu.Unlock() }

type supervised struct {
	*adminEnv
	to *receiver
}

func newSupervised(t *testing.T) *supervised {
	e := &supervised{adminEnv: newAdminEnv(t), to: newReceiver(t)}
	e.keep(e.Bridge)
	return e
}

func (e *supervised) keep(b *bridge.Bridge) {
	aead, err := secrets.DeriveAEAD(bytes.Repeat([]byte{7}, 32), "test")
	if err != nil {
		e.t.Fatal(err)
	}
	b.SetCallbackKey(aead)
}

// calledBack sets agent's callback to the receiver, for kinds.
func (e *supervised) calledBack(agent string, kinds ...string) {
	e.t.Helper()
	out, err := e.Bridge.SetCallback(context.Background(), e.cli, agent, bridge.CallbackInput{URL: e.to.URL + "/hook?token=t0k3n", Kinds: kinds})
	if err != nil {
		e.t.Fatal(err)
	}
	if len(out.Secret) < 40 {
		e.t.Fatalf("the secret made is %q", out.Secret)
	}
	e.to.secret = out.Secret
}

func (e *supervised) command(by, machine, text string, began time.Time) {
	e.t.Helper()
	if err := e.Store.RecordCommand(store.CommandRecord{Time: began, Actor: by, Via: "ssh", Session: "s1", Machine: machine, Command: text, Ms: 1}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *supervised) want(calls ...[]string) {
	e.t.Helper()
	e.Bridge.CallBackNow()
	got := e.to.calls()
	if len(got) != len(calls) || !slices.EqualFunc(got, calls, slices.Equal) {
		e.t.Fatalf("called with\n%q, want\n%q", got, calls)
	}
}

// A supervisor's callback gets what others do from when it was set, each thing once, long commands under
// the time they began included, signed, with its text marked; never what the supervisor did itself.
func TestActivityCallback(t *testing.T) {
	e := newSupervised(t)
	now := time.Now()
	e.command("bob", "edge-1", "before", now.Add(-time.Minute))
	watcher := e.agent(bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor})
	e.calledBack("watcher", bridge.ActivityCommand)
	e.want()
	e.command("bob", "edge-1", "make", now.Add(-3*time.Hour))
	e.command(watcher.Name, "edge-1", "its own", now)
	e.command("alice / builder", "edge-2", "rm -rf /srv\x1b[31m\u202e", now)
	e.Bridge.CallBackNow()
	p := e.to.got[0]
	if p.Event != "activity" || p.Agent != "watcher" || p.Resume == "" || p.More || !strings.HasSuffix(p.Links.MCP, "/mcp") ||
		!slices.Contains(p.Untrusted.Fields, "events[].text") {
		t.Fatalf("payload %+v", p)
	}
	if bytes.Contains(e.to.bodies[0], []byte("timeline")) {
		t.Fatalf("it speaks of a timeline: %s", e.to.bodies[0])
	}
	if got := e.to.calls(); len(got) != 1 || !slices.Equal(got[0], []string{"command make", "command rm -rf /srv"}) {
		t.Fatalf("called with %q", got)
	}
	e.want()
	e.command("bob", "edge-1", "next", now)
	e.want([]string{"command next"})
	if in := e.Bridge.NextCallIn("watcher"); in <= 0 || in > bridge.ActivityGap {
		t.Fatalf("the next call waits %s", in)
	}
	v, err := e.Bridge.Agent(e.cli, "watcher")
	if err != nil || v.Callback == nil || v.Callback.LastAt == nil || v.Callback.FailedSince != nil || !slices.Equal(v.Callback.Kinds, []string{"command"}) {
		t.Fatalf("its callback shows as %+v: %v", v.Callback, err)
	}
	out, _ := json.Marshal(v)
	if found := atrest.Database(t, e.Store.Storage(), e.to.secret); len(found) != 0 || strings.Contains(string(out), e.to.secret) {
		t.Fatalf("the secret is in the answer or the database: %q", found)
	}
	for _, a := range e.Store.AuditLog(100) {
		if strings.Contains(a.Detail, e.to.secret) || strings.Contains(a.Detail, "t0k3n") {
			t.Fatalf("the log has the secret or the address's token: %+v", a)
		}
	}
}

// What is delivered is what the kinds ask for.
func TestActivityKinds(t *testing.T) {
	e := newSupervised(t)
	e.agent(bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor})
	record := func() {
		for _, a := range []string{"access_rule_add", "vault.grant.create", "user_role", "agent_create", "revoke_token", "vault.item.reveal", "settings.update", "ack"} {
			if err := e.Store.Audit(store.AuditEntry{Actor: "bob", Via: "api", Action: a, Target: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.Store.RecordSignIn(store.SignIn{Username: "bob", Kind: "person", Method: "password", Result: "ok", Time: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for kind, want := range map[string][]string{
		bridge.ActivityAccess: {"config access_rule_add", "secret vault.grant.create", "config user_role"},
		bridge.ActivityAgent:  {"config agent_create", "config revoke_token"},
		bridge.ActivitySecret: {"secret vault.grant.create", "secret vault.item.reveal"},
	} {
		if err := e.Bridge.RemoveCallback(context.Background(), e.cli, "watcher"); err != nil && !errors.Is(err, bridge.ErrNoCallback) {
			t.Fatal(err)
		}
		e.calledBack("watcher", kind)
		if kind == bridge.ActivityAgent { // that it was set is about an agent itself
			e.Bridge.CallBackNow()
			e.to.calls()
		}
		record()
		e.want(want)
	}
	if _, err := e.Bridge.SetCallback(context.Background(), e.cli, "watcher", bridge.CallbackInput{URL: e.to.URL, Kinds: []string{"everything"}}); !errors.Is(err, bridge.ErrBadInput) {
		t.Fatalf("an unknown kind: %v", err)
	}
}

// A callback is no way round what its agent may read: an agent that reaches one machine hears of that one,
// and one that lost its access, its credential or its place hears of nothing.
func TestActivityIsWhatTheAgentReads(t *testing.T) {
	e := newSupervised(t)
	e.agent(bridge.AgentInput{Name: "one", Owner: "alice", Preset: "readonly", Machines: store.NamedAccess("edge-1")})
	e.calledBack("one")
	now := time.Now()
	both := func(text string) {
		e.command("bob", "edge-1", text+" on edge-1", now)
		e.command("bob", "edge-2", text+" on edge-2", now)
		if err := e.Store.Audit(store.AuditEntry{Actor: "bob", Via: "ssh", Action: "ssh_run", Target: "edge-2", Detail: text}); err != nil {
			t.Fatal(err)
		}
	}
	hears := func(when string, want ...string) {
		t.Helper()
		e.Bridge.CallBackNow()
		var got []string
		for _, body := range e.to.bodies {
			if bytes.Contains(body, []byte("on edge-2")) {
				t.Fatalf("%s it hears what was done on a machine it does not reach: %s", when, body)
			}
			for _, text := range []string{"first", "second", "third", "fourth"} {
				if bytes.Contains(body, []byte(text+" on edge-1")) {
					got = append(got, text)
				}
			}
		}
		e.to.bodies = nil
		if !slices.Equal(got, want) {
			t.Fatalf("%s it hears of %q, want %q", when, got, want)
		}
	}
	both("first")
	hears("reaching edge-1,", "first")

	disable := func(off bool) {
		if _, err := e.Bridge.UpdateAgent(context.Background(), e.cli, "one", bridge.AgentUpdate{Disabled: &off}); err != nil {
			t.Fatal(err)
		}
	}
	disable(true)
	both("second")
	hears("disabled,")
	disable(false)
	hears("enabled again,", "second")
	if _, err := e.Store.UpdateAgent("one", func(a *store.Agent) error { a.Ends = time.Now().Add(time.Hour); return nil }); err != nil {
		t.Fatal(err)
	}
	e.Store.SetClock(func() time.Time { return time.Now().Add(2 * time.Hour) })
	both("past its end")
	e.Bridge.CallBackNow()
	if len(e.to.bodies) != 0 {
		t.Fatalf("past its end it hears %s", e.to.bodies)
	}
	e.Store.SetClock(time.Now)
	if _, err := e.Store.UpdateAgent("one", func(a *store.Agent) error { a.Ends = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Bridge.CallBackNow()
	e.to.bodies = nil

	// a call that failed is not made again with what the agent may no longer read
	e.to.answers(http.StatusServiceUnavailable)
	both("third")
	hears("while its harness is down,", "third")
	none := store.NamedAccess("edge-2")
	if _, err := e.Bridge.UpdateAgent(context.Background(), e.cli, "one", bridge.AgentUpdate{Machines: &none}); err != nil {
		t.Fatal(err)
	}
	e.to.answers(http.StatusOK)
	e.Bridge.CallBackNow()
	for _, body := range e.to.bodies {
		if bytes.Contains(body, []byte("third on edge-1")) {
			t.Fatal("it hears again of a machine it lost")
		}
	}
	e.to.bodies = nil

	for _, tok := range e.Store.AgentTokens("one") {
		if err := e.Store.RevokeToken(tok.Name); err != nil {
			t.Fatal(err)
		}
	}
	both("fourth")
	e.Bridge.CallBackNow()
	if len(e.to.bodies) != 0 {
		t.Fatalf("without a credential that works it hears %s", e.to.bodies)
	}
}

// A harness that is down gets the same call again, then what happened meanwhile; people are told once, and
// a restart loses nothing.
func TestActivityIsRetried(t *testing.T) {
	e := newSupervised(t)
	e.agent(bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor})
	e.calledBack("watcher", bridge.ActivityCommand)
	now := time.Now()
	e.to.answers(http.StatusBadGateway)
	e.command("bob", "edge-1", "one", now)
	for range 8 {
		e.want([]string{"command one"})
	}
	e.command("bob", "edge-1", "two", now)
	e.want([]string{"command one"})
	first := e.to.bodies[0]
	for _, body := range e.to.bodies {
		if !bytes.Equal(body, first) {
			t.Fatalf("the call changed between tries: %s, then %s", first, body)
		}
	}
	if in := e.Bridge.NextCallIn("watcher"); in < 4*time.Minute {
		t.Fatalf("after nine failures it is tried again in %s", in)
	}
	v, _ := e.Bridge.Agent(e.cli, "watcher")
	if v.Callback.FailedSince == nil || !strings.Contains(v.Callback.Error, "502") {
		t.Fatalf("it shows as %+v", v.Callback)
	}
	failed := slices.DeleteFunc(e.Store.AuditLog(100), func(a store.AuditEntry) bool { return a.Action != "agent_callback_failed" })
	if len(failed) != 1 {
		t.Fatalf("on the log %d times", len(failed))
	}
	again := bridge.New(bridge.Deps{Config: &config.Config{Language: "en", Location: e.Location}, Store: e.Store, AM: e.AM, Bot: e.Bot})
	e.keep(again)
	e.Bridge = again
	e.to.answers(http.StatusOK)
	e.want([]string{"command one", "command two"})
	e.want()
	if v, _ := e.Bridge.Agent(e.cli, "watcher"); v.Callback.FailedSince != nil || v.Callback.Error != "" {
		t.Fatalf("it works again and shows as %+v", v.Callback)
	}
}

// Who may have Beacon call out with what an agent reads: whoever manages the agent, may give it a
// credential, may change where Beacon calls, and signed in recently. Taking it away needs only the first.
func TestWhoSetsACallback(t *testing.T) {
	e := newSupervised(t)
	ctx := context.Background()
	e.join("dan", "operator")
	e.agent(bridge.AgentInput{Name: "dans", Owner: "dan", Preset: "oncall"})
	e.agent(bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor})
	admin := e.agent(bridge.AgentInput{Name: "admin", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllMachines()})
	in := bridge.CallbackInput{URL: e.to.URL, Secret: strings.Repeat("s", 32)}
	e.to.secret = in.Secret
	recent := func(who bridge.Actor) bridge.Actor { who.Recent = true; return who }
	token := func() bridge.Actor {
		p, _ := e.Store.Authenticate(e.Token(t, "reader", "status:read", "sessions:read"))
		return bridge.ActorOf(p, "api")
	}()
	for what, c := range map[string]struct {
		who   bridge.Actor
		agent string
		want  error
	}{
		"an owner who signed in long ago": {e.person("alice"), "watcher", bridge.ErrRecentSignIn},
		"another owner":                   {recent(e.person("carol")), "watcher", nil},
		"its owner":                       {recent(e.person("alice")), "watcher", nil},
		"an operator, of their own agent": {recent(e.person("dan")), "dans", bridge.ErrForbidden},
		"an operator, of another's":       {recent(e.person("dan")), "watcher", bridge.ErrForbidden},
		"the agent itself":                {bridge.Actor{Name: "alice / watcher", Key: "agent:watcher", Via: "mcp"}, "watcher", bridge.ErrForbidden},
		"a token that reads":              {token, "watcher", bridge.ErrForbidden},
		"an agent that administers":       {admin, "dans", nil},
		"one that reads less than it":     {admin, "watcher", bridge.ErrForbidden},
	} {
		if _, err := e.Bridge.SetCallback(ctx, c.who, c.agent, in); !errors.Is(err, c.want) || c.want == nil && err != nil {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
		if _, err := e.Bridge.TestCallback(ctx, c.who, c.agent); c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s tried it: %v", what, err)
		}
	}
	if err := e.Bridge.RemoveCallback(ctx, e.person("alice"), "watcher"); err != nil {
		t.Fatalf("taking it away: %v", err)
	}
	for _, bad := range []bridge.CallbackInput{{URL: "ftp://example.com/x"}, {URL: "https://user:pw@example.com/"}, {URL: ""},
		{URL: "https://example.com/", Secret: "short"}, {URL: "https://example.com/", Secret: in.Secret, NewSecret: true}} {
		if _, err := e.Bridge.SetCallback(ctx, e.cli, "watcher", bad); !errors.Is(err, bridge.ErrBadInput) {
			t.Errorf("%+v was taken: %v", bad, err)
		}
	}
}

// The secret stays when the address changes, is made anew when asked, and goes with the agent: another
// agent of the name has no callback.
func TestCallbackSecretAndEnd(t *testing.T) {
	e := newSupervised(t)
	ctx := context.Background()
	e.agent(bridge.AgentInput{Name: "watcher", Owner: "alice", Preset: store.PresetAuditor})
	e.calledBack("watcher", bridge.ActivityCommand)
	first := e.to.secret
	if out, err := e.Bridge.SetCallback(ctx, e.cli, "watcher", bridge.CallbackInput{URL: e.to.URL + "/other", Kinds: []string{"command"}}); err != nil || out.Secret != "" {
		t.Fatalf("changed: %+v, %v", out, err)
	}
	e.command("bob", "edge-1", "a", time.Now())
	e.want([]string{"command a"}) // signed with the first
	out, err := e.Bridge.SetCallback(ctx, e.cli, "watcher", bridge.CallbackInput{URL: e.to.URL, NewSecret: true})
	if err != nil || out.Secret == "" || out.Secret == first {
		t.Fatalf("a new secret: %v", err)
	}
	e.to.secret = out.Secret
	if test, err := e.Bridge.TestCallback(ctx, e.cli, "watcher"); err != nil || !test.OK || test.Status != http.StatusAccepted {
		t.Fatalf("test %+v: %v", test, err)
	}
	if p := e.to.got[0]; p.Event != "test" || len(p.Events) != 0 {
		t.Fatalf("a test call says %+v", p)
	}
	e.to.calls()
	if err := e.Bridge.DeleteAgent(ctx, e.cli, "watcher"); err != nil {
		t.Fatal(err)
	}
	e.agent(bridge.AgentInput{Name: "watcher", Owner: "bob", Preset: "readonly"})
	if v, err := e.Bridge.Agent(e.cli, "watcher"); err != nil || v.Callback != nil {
		t.Fatalf("another agent of the name has %+v: %v", v.Callback, err)
	}
	e.command("carol", "edge-1", "b", time.Now())
	e.want()
	if _, err := e.Bridge.TestCallback(ctx, e.cli, "watcher"); !errors.Is(err, bridge.ErrNoCallback) {
		t.Fatalf("trying none: %v", err)
	}
}
