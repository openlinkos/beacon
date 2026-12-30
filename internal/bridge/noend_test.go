package bridge_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestTokenLifetimeChanges: whoever may give an agent a token changes how long one it has lasts, to no end and back,
// after a recent sign-in; the lists, the record and the chat say so, and nobody else learns that the token is there.
func TestTokenLifetimeChanges(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	day := 24 * time.Hour
	made, err := e.Bridge.CreateAgent(ctx, e.cli, bridge.AgentInput{Name: "bot", Owner: "bob", Preset: "readonly", TTL: 30 * day})
	e.must(err)
	name := made.Token.Name
	bob, carol := e.person("bob"), e.person("carol") // carol is an owner of Beacon
	bob.Recent, carol.Recent = true, true

	stale := bob
	stale.Recent = false
	if _, err := e.Bridge.SetTokenLifetime(ctx, stale, name, store.NoEnd); !errors.Is(err, bridge.ErrRecentSignIn) {
		t.Errorf("no end from an old session: %v", err)
	}
	v, err := e.Bridge.SetTokenLifetime(ctx, bob, name, store.NoEnd)
	if err != nil || !v.Expires.IsZero() || v.Lifetime != "never" || v.Expired || v.Agent != "bot" || v.Owner != "bob" {
		t.Fatalf("to no end: %+v %v", v, err)
	}
	if p, ok := e.Store.Authenticate(made.Secret); !ok || !p.Expires.IsZero() {
		t.Errorf("its secret: %+v %v", p, ok)
	}
	a, err := e.Bridge.Agent(bob, "bot")
	if err != nil || len(a.Tokens) != 1 || !a.Tokens[0].Expires.IsZero() || a.Tokens[0].Lifetime != "never" {
		t.Errorf("on the agent's page: %+v %v", a.Tokens, err)
	}
	if v, err = e.Bridge.SetTokenLifetime(ctx, carol, name, 7*day); err != nil || v.Lifetime != "7d" || time.Until(v.Expires) > 7*day || time.Until(v.Expires) < 7*day-time.Minute {
		t.Errorf("and back: %+v %v", v, err)
	}
	until := v.Expires.Format(time.DateOnly)
	log := e.Store.AuditLog(2)
	if log[0].Action != "token_lifetime" || log[0].Target != name || log[0].Actor != "carol" || log[0].Detail != "without an end -> expires "+until ||
		log[1].Actor != "bob" || !strings.HasPrefix(log[1].Detail, "expires ") || !strings.HasSuffix(log[1].Detail, " -> without an end") {
		t.Errorf("the record: %+v", log)
	}
	for _, says := range []string{"bob changed token " + name + " of agent bot to have no end, via ", "carol changed token " + name + " of agent bot to expire "} {
		if !slices.ContainsFunc(e.Bot.Texts, func(s string) bool { return strings.HasPrefix(s, says) }) {
			t.Errorf("the chat was not told %q: %q", says, e.Bot.Texts)
		}
	}

	// alice's agent is not bob's: he learns nothing of its token, nor of one that is no agent's
	e.agent(bridge.AgentInput{Name: "hers", Owner: "alice", Preset: "readonly"})
	_, _, err = e.Store.CreateToken("script", []string{"status:read"}, day, "test")
	e.must(err)
	_, none := e.Bridge.SetTokenLifetime(ctx, bob, "none", store.NoEnd)
	for _, other := range []string{"hers", "script"} {
		_, err := e.Bridge.SetTokenLifetime(ctx, bob, other, store.NoEnd)
		if !errors.Is(err, store.ErrNotFound) || none == nil || strings.ReplaceAll(err.Error(), other, "none") != none.Error() {
			t.Errorf("%s: %v, and for none: %v", other, err, none)
		}
	}
	if _, err := e.Bridge.SetTokenLifetime(ctx, bob, name, time.Minute); !errors.Is(err, bridge.ErrBadInput) {
		t.Errorf("a minute: %v", err)
	}
	if n := len(e.Store.AuditLog(1000)); slices.IndexFunc(e.Store.AuditLog(1000), func(x store.AuditEntry) bool { return x.Action == "token_lifetime" && x.Target != name }) >= 0 {
		t.Errorf("a refused change is among the %d records", n)
	}
}

// TestEndingAgentGivesNoEnd: an agent that ends, whatever it administers, gives no credential without an end, not
// to itself either; one that does not end gives them within what it holds. A token of an agent that ends goes with it.
func TestEndingAgentGivesNoEnd(t *testing.T) {
	e := newAdminEnv(t)
	ctx := context.Background()
	end := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	root := e.agent(bridge.AgentInput{Name: "root", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess(), Until: end})
	e.everything("root")
	e.agent(bridge.AgentInput{Name: "brief", Owner: "alice", Preset: "readonly", Until: end.Add(-time.Hour)})
	expiry := func(name string) time.Time { return e.Store.AgentTokens(name)[0].Expires }
	before := expiry("brief")
	for what, act := range map[string]func() error{
		"makes one with a token without an end": func() error {
			_, err := e.Bridge.CreateAgent(ctx, root, bridge.AgentInput{Name: "heir", Preset: "readonly", Until: end.Add(-time.Hour), TTL: store.NoEnd})
			return err
		},
		"gives another a token without an end": func() error { _, err := e.Bridge.NewAgentToken(ctx, root, "brief", store.NoEnd); return err },
		"gives itself a token without an end":  func() error { _, err := e.Bridge.NewAgentToken(ctx, root, "root", store.NoEnd); return err },
		"changes another's token to no end":    func() error { _, err := e.Bridge.SetTokenLifetime(ctx, root, "brief", store.NoEnd); return err },
		"changes its own token to have no end": func() error { _, err := e.Bridge.SetTokenLifetime(ctx, root, "root", store.NoEnd); return err },
	} {
		if err := act(); !errors.Is(err, bridge.ErrForbidden) || !strings.Contains(err.Error(), "lasts longer") {
			t.Errorf("an agent that ends %s: %v", what, err)
		}
	}
	if _, ok := e.Store.Agent("heir"); ok {
		t.Error("an heir was made")
	}
	if n := len(e.Store.AgentTokens("root")) + len(e.Store.AgentTokens("brief")); n != 2 || !expiry("brief").Equal(before) {
		t.Errorf("%d tokens, the other's until %v", n, expiry("brief"))
	}

	// a person gives it one: it ends with the agent
	alice := e.person("alice")
	alice.Recent = true
	if out, err := e.Bridge.NewAgentToken(ctx, alice, "root", store.NoEnd); err != nil || !out.Token.Expires.Equal(end) {
		t.Errorf("a token of an agent that ends: %+v %v", out.Token, err)
	}
	steady := e.agent(bridge.AgentInput{Name: "steady", Owner: "alice", Preset: store.PresetOwner, Machines: store.AllAccess()})
	e.everything("steady")
	e.agent(bridge.AgentInput{Name: "helper", Owner: "alice", Preset: "readonly"})
	if out, err := e.Bridge.NewAgentToken(ctx, steady, "helper", store.NoEnd); err != nil || !out.Token.Expires.IsZero() {
		t.Errorf("by an agent without an end: %+v %v", out.Token, err)
	}
	if _, err := e.Bridge.NewAgentToken(ctx, steady, "brief", store.NoEnd); err != nil {
		t.Errorf("for an agent that ends: %v", err)
	}
	reader := e.agent(bridge.AgentInput{Name: "reader", Owner: "alice", Preset: "readonly"})
	if _, err := e.Bridge.SetTokenLifetime(ctx, reader, "helper", store.NoEnd); !errors.Is(err, bridge.ErrForbidden) {
		t.Errorf("by an agent that administers nothing: %v", err)
	}
}
