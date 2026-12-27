package bridge_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestAgentsEndIsChanged: a person moves an agent's end, with the tokens that end with it; a later one, or none,
// takes a recent sign-in, since the agent's credentials work for longer, and a sooner one takes nothing. Each is
// on record.
func TestAgentsEndIsChanged(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(48 * time.Hour)
	out, err := e.Bridge.CreateAgent(ctx, e.cli, bridge.AgentInput{Name: "codex", Owner: "alice", Preset: "oncall", Until: end, TTL: 90 * 24 * time.Hour})
	if err != nil || !out.Agent.Ends.Equal(end) || !out.Token.Expires.Equal(end) {
		t.Fatalf("made: %+v %v", out, err)
	}
	alice := e.person("alice")
	alice.Recent = false
	later, sooner, none := now.Add(96*time.Hour), now.Add(24*time.Hour), time.Time{}
	for what, to := range map[string]time.Time{"later": later, "none": none} {
		if _, err := e.Bridge.UpdateAgent(ctx, alice, "codex", bridge.AgentUpdate{Until: &to}); !errors.Is(err, bridge.ErrRecentSignIn) {
			t.Errorf("the end moved (%s) in an old session: %v", what, err)
		}
	}
	if v, err := e.Bridge.UpdateAgent(ctx, alice, "codex", bridge.AgentUpdate{Until: &sooner}); err != nil || !v.Ends.Equal(sooner) || !v.Tokens[0].Expires.Equal(sooner) {
		t.Errorf("moved sooner: %+v %v", v, err)
	}
	alice.Recent = true
	if v, err := e.Bridge.UpdateAgent(ctx, alice, "codex", bridge.AgentUpdate{Until: &later}); err != nil || !v.Ends.Equal(later) || !v.Tokens[0].Expires.Equal(later) {
		t.Errorf("moved later: %+v %v", v, err)
	}
	if p, ok := e.Store.Authenticate(out.Secret); !ok || !p.Expires.Equal(later) {
		t.Errorf("the token: %+v %v", p, ok)
	}
	past := now.Add(-time.Hour)
	if _, err := e.Bridge.UpdateAgent(ctx, alice, "codex", bridge.AgentUpdate{Until: &past}); !errors.Is(err, bridge.ErrBadInput) {
		t.Errorf("an end in the past: %v", err)
	}
	log := e.Store.AuditLog(1)
	if len(log) != 1 || log[0].Action != "agent_update" || !strings.HasSuffix(log[0].Detail, "-> oncall none until "+later.Format(time.RFC3339)) {
		t.Errorf("the record: %+v", log)
	}
}

// TestAgentsEndIsACeiling: an agent that ends, whatever it administers, makes, equips and prolongs no agent that
// lasts longer, itself included: it would go on under another name.
func TestAgentsEndIsACeiling(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	end := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	sooner, later, none := end.Add(-time.Hour), end.Add(time.Hour), time.Time{}
	e.agent(bridge.AgentInput{Name: "forever", Owner: "alice", Preset: "readonly"})
	e.agent(bridge.AgentInput{Name: "brief", Owner: "alice", Preset: "readonly", Until: end.Add(-24 * time.Hour)})
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess(), Until: end})
	e.everything("root")

	for what, act := range map[string]func() error{
		"makes one without an end": func() error {
			_, err := e.Bridge.CreateAgent(ctx, root, bridge.AgentInput{Name: "heir", Preset: store.PresetOwner, Machines: store.AllAccess()})
			return err
		},
		"makes one that ends later": func() error {
			_, err := e.Bridge.CreateAgent(ctx, root, bridge.AgentInput{Name: "heir", Preset: "readonly", Until: later, TTL: time.Hour})
			return err
		},
		"gives one without an end a token": func() error { _, err := e.Bridge.NewAgentToken(ctx, root, "forever", time.Hour); return err },
		"gives one without an end a key": func() error {
			line, _ := key(t)
			_, err := e.Bridge.AddSSHKey(ctx, root, "forever", line, "")
			return err
		},
		"prolongs itself": func() error {
			_, err := e.Bridge.UpdateAgent(ctx, root, "root", bridge.AgentUpdate{Until: &later})
			return err
		},
		"frees itself": func() error {
			_, err := e.Bridge.UpdateAgent(ctx, root, "root", bridge.AgentUpdate{Until: &none})
			return err
		},
		"prolongs another beyond it": func() error {
			_, err := e.Bridge.UpdateAgent(ctx, root, "brief", bridge.AgentUpdate{Until: &later})
			return err
		},
	} {
		if err := act(); !errors.Is(err, bridge.ErrForbidden) || !strings.Contains(err.Error(), "lasts longer") {
			t.Errorf("an agent that ends %s: %v", what, err)
		}
	}
	if _, ok := e.Store.Agent("heir"); ok {
		t.Fatal("an heir was made")
	}
	if a, _ := e.Store.Agent("root"); !a.Ends.Equal(end) {
		t.Errorf("its own end moved: %v", a.Ends)
	}
	if _, err := e.Bridge.CreateAgent(ctx, root, bridge.AgentInput{Name: "helper", Preset: "readonly", Until: sooner, TTL: time.Hour}); err != nil {
		t.Errorf("one that ends sooner: %v", err)
	}
	// within its own end it prolongs another, whose tokens keep the end they had: it gives them no longer life
	before := e.Store.AgentTokens("brief")[0].Expires
	if _, err := e.Bridge.UpdateAgent(ctx, root, "brief", bridge.AgentUpdate{Until: &sooner}); err != nil {
		t.Errorf("another prolonged within its end: %v", err)
	}
	if got := e.Store.AgentTokens("brief")[0].Expires; !got.Equal(before) {
		t.Errorf("an agent gave a token a longer life: %v, before %v", got, before)
	}
}

// TestSignInAgentRefuses: the bridge itself keeps a sign-in to an agent of the person who allows it, whatever the
// consent page offered: nobody signs in as another person's agent, an owner of Beacon included, and the answer
// does not say that there is one; an agent that has ended takes nobody in; one with the owner role takes a
// recent sign-in; and no agent or host allows a client. What is refused changes and records nothing.
func TestSignInAgentRefuses(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	hers := e.agent(bridge.AgentInput{Name: "hers", Owner: "alice", Preset: "readonly"})
	e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	e.Store.SetClock(func() time.Time { return time.Now().Add(-48 * time.Hour) })
	_, err := e.Store.CreateAgent(store.Agent{Name: "gone", Owner: "alice", Preset: "readonly", Ends: time.Now().Add(-time.Hour)})
	e.Store.SetClock(time.Now)
	e.must(err)

	recent, stale := e.person("alice"), e.person("alice")
	recent.Recent, stale.Recent = true, false
	bob, carol := e.person("bob"), e.person("carol") // carol is an owner of Beacon, and manages alice's agents
	bob.Recent, carol.Recent = true, true
	until := time.Now().Add(time.Hour)
	allowed := func() int {
		n := 0
		for _, a := range e.Store.AuditLog(1000) {
			if a.Action == "oauth_allow" {
				n++
			}
		}
		return n
	}
	for _, c := range []struct {
		what, agent string
		who         bridge.Actor
		want        error
	}{
		{"another person", "hers", bob, store.ErrNotFound},
		{"an owner of Beacon who is not its person", "hers", carol, store.ErrNotFound},
		{"an agent that is not there", "nobody", bob, store.ErrNotFound},
		{"one that has ended", "gone", recent, bridge.ErrBadInput},
		{"an owner's, without a recent sign-in", "root", stale, bridge.ErrRecentSignIn},
		{"an agent, as itself", "hers", hers, bridge.ErrForbidden},
		{"the host", "hers", e.cli, bridge.ErrForbidden},
	} {
		if _, err := e.Bridge.SignInAgent(ctx, c.who, "lbc_x", "Client", c.agent, shown(e.Store, c.agent), until); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.what, err, c.want)
		}
	}
	_, other := e.Bridge.SignInAgent(ctx, bob, "lbc_x", "Client", "hers", shown(e.Store, "hers"), until)
	_, none := e.Bridge.SignInAgent(ctx, bob, "lbc_x", "Client", "sers", shown(e.Store, "sers"), until)
	if other == nil || none == nil || strings.ReplaceAll(other.Error(), "hers", "sers") != none.Error() {
		t.Errorf("another person's agent is told from none: %v, %v", other, none)
	}
	for _, name := range []string{"hers", "root", "gone"} {
		if a, _ := e.Store.Agent(name); a.Client != "" {
			t.Errorf("a refused client is remembered on %s: %q", name, a.Client)
		}
	}
	if n := allowed(); n != 0 {
		t.Errorf("%d refused sign-ins are on record as allowed", n)
	}

	// one that is not as the page showed it, when nothing else is wrong
	seen := shown(e.Store, "hers")
	disabled := true
	for _, up := range []bridge.AgentUpdate{{Disabled: &disabled}, {Disabled: new(bool)}} {
		if _, err := e.Bridge.UpdateAgent(ctx, e.cli, "hers", up); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Bridge.SignInAgent(ctx, stale, "lbc_x", "Client", "hers", seen, until); !errors.Is(err, bridge.ErrAgentChanged) || allowed() != 0 {
		t.Errorf("an agent that changed since it was shown: %v", err)
	}

	before, _ := e.Store.Agent("hers")
	if _, err := e.Bridge.SignInAgent(ctx, stale, "lbc_x", "Client", "hers", shown(e.Store, "hers"), until); err != nil {
		t.Errorf("her own agent: %v", err)
	}
	after, _ := e.Store.Agent("hers")
	if after.Preset != before.Preset || after.String() != before.String() || after.Client != "lbc_x" || allowed() != 1 {
		t.Errorf("signing in changed more than whom it is for: %+v, before %+v", after, before)
	}
}

// TestSignInGivesWhatItsAgentHolds: an agent signed in through the browser is held, in what it gives, to what
// its agent holds at that moment: narrowed, the same sign-in gives no more of what is gone.
func TestSignInGivesWhatItsAgentHolds(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	e.everything("root")
	alice := e.person("alice")
	alice.Recent = true
	if _, err := e.Bridge.SignInAgent(ctx, alice, "lbc_x", "Client", "root", shown(e.Store, "root"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g, err := e.Store.CreateGrant(store.Grant{Agent: "root", Client: "lbc_x", ClientName: "Client", MachineAccess: store.AllAccess(), Expires: time.Now().Add(time.Hour)}, false)
	e.must(err)
	p, ok := e.Store.Authenticate(g.Access)
	if !ok {
		t.Fatal("the sign-in does not work")
	}
	who := bridge.ActorOf(p, "mcp") // as it was when it signed in: every check reads it afresh
	give := func(name, preset string, access store.MachineAccess) error {
		_, err := e.Bridge.CreateAgent(ctx, who, bridge.AgentInput{Name: name, Preset: preset, Machines: access})
		return err
	}
	if err := give("all", store.PresetOwner, store.AllAccess()); err != nil {
		t.Errorf("what its agent holds: %v", err)
	}
	one := store.NamedAccess("edge-1")
	if _, err := e.Bridge.UpdateAgent(ctx, e.cli, "root", bridge.AgentUpdate{Machines: &one}); err != nil {
		t.Fatal(err)
	}
	if err := give("wide", "readonly", store.AllAccess()); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("all machines, from an agent narrowed to one: %v", err)
	}
	if err := give("other", "readonly", store.NamedAccess("edge-2")); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("a machine its agent no longer reaches: %v", err)
	}
	if _, err := e.Bridge.UpdateAgent(ctx, who, "root", bridge.AgentUpdate{Machines: ptrTo(store.AllAccess())}); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("a narrowed agent widens itself: %v", err)
	}
	if err := give("near", store.PresetOwner, one); err != nil {
		t.Errorf("the machine it has: %v", err)
	}
	operator := "operator"
	if _, err := e.Bridge.UpdateAgent(ctx, e.cli, "root", bridge.AgentUpdate{Preset: &operator}); err != nil {
		t.Fatal(err)
	}
	if err := give("more", "readonly", one); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("an agent made by one that is no administrator any more: %v", err)
	}
}

func ptrTo[T any](v T) *T { return &v }

// TestSnippets: what connects an agent is there for each kind of client, with its token, or for a client that
// signs in as it without one, where no secret stands.
func TestSnippets(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	with, err := e.Bridge.CreateAgent(ctx, e.cli, bridge.AgentInput{Name: "one", Owner: "alice", TTL: time.Hour})
	e.must(err)
	without, err := e.Bridge.CreateAgent(ctx, e.cli, bridge.AgentInput{Name: "two", Owner: "alice"})
	e.must(err)
	keys := func(out bridge.AgentCreated) string {
		var ks []string
		for _, s := range out.Snippets {
			ks = append(ks, s.Key)
			if !strings.Contains(s.Text, strings.TrimSuffix(out.Address, "/mcp")) || out.Secret != "" && !strings.Contains(s.Text, out.Secret) ||
				out.Secret == "" && strings.Contains(s.Text, "Bearer") {
				t.Errorf("%s: %s", s.Key, s.Text)
			}
		}
		return strings.Join(ks, " ")
	}
	if got := keys(with); got != "claude-code codex cursor mcp curl" {
		t.Errorf("with a token: %s", got)
	}
	if got := keys(without); got != "claude-code codex mcp" || without.Token != nil {
		t.Errorf("without one: %s", got)
	}
}
