package ctl

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// onHost is the command line on the host of a Beacon with alice, an owner, and bob with role.
func onHost(t *testing.T, role string) (*testutil.Env, *Client) {
	t.Helper()
	e := testutil.New(t)
	mux := http.NewServeMux()
	people := PeopleHandler(e.Bridge)
	for _, p := range PeoplePaths {
		mux.Handle(p, people)
	}
	mux.Handle("/", Handler(e.Store, nil, nil))
	c := dialTest(t, mux)
	ctx := t.Context()
	l, err := c.SetupLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	join := func(link bridge.LinkView, name string) {
		t.Helper()
		_, code, _ := strings.Cut(link.URL, "code=")
		if _, err := e.Bridge.Join(ctx, code, name, "", "correct horse battery"); err != nil {
			t.Fatal(err)
		}
	}
	join(l, "alice")
	inv, err := c.Invite(ctx, InviteRequest{Role: role})
	if err != nil {
		t.Fatal(err)
	}
	join(inv, "bob")
	return e, c
}

func dialTest(t *testing.T, h http.Handler) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return newClient(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", strings.TrimPrefix(srv.URL, "http://"))
	})
}

// recorded reports whether the audit log has action on target by the command line, with detail in it.
func recorded(e *testutil.Env, action, target, detail string) bool {
	return slices.ContainsFunc(e.Store.AuditLog(200), func(x store.AuditEntry) bool {
		return x.Action == action && x.Target == target && x.Via == "cli" && strings.HasPrefix(x.Actor, "cli:") && strings.Contains(x.Detail, detail)
	})
}

// TestAgentRoleOverTheSocket: the host gives an agent there is another role, up to what its owner's role
// allows; its token follows, and the change is recorded and told of as one made in the console.
func TestAgentRoleOverTheSocket(t *testing.T) {
	t.Parallel()
	e, c := onHost(t, "oncall")
	ctx := t.Context()
	made, err := c.AddAgent(ctx, AgentRequest{Name: "helper", Owner: "alice", Preset: "operator", Machines: []string{"all"}, TTL: "30d"})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := e.Store.Authenticate(made.Secret); !ok || p.Administers() || p.Has("accounts:write") {
		t.Fatalf("an operator's token: %+v %v", p, ok)
	}
	a, err := c.SetAgentRole(ctx, "helper", RoleRequest{Role: store.PresetOwner})
	if err != nil || a.Preset != store.PresetOwner || !slices.Contains(a.Scopes, "accounts:write") {
		t.Fatalf("the owner role: %+v %v", a, err)
	}
	if p, ok := e.Store.Authenticate(made.Secret); !ok || !p.Administers() {
		t.Errorf("its token does not follow: %+v %v", p, ok)
	}
	if !recorded(e, "agent_update", "helper", "operator ") || !recorded(e, "agent_update", "helper", "-> owner ") {
		t.Error("the change is not in the audit log")
	}
	if !slices.ContainsFunc(e.Bot.Texts, func(s string) bool { return strings.Contains(s, "changed agent helper to Owner") }) {
		t.Errorf("the chat was not told: %q", e.Bot.Texts)
	}
	if a, err = c.SetAgentRole(ctx, "helper", RoleRequest{Role: store.PresetCustom, Scopes: []string{"status:read"}}); err != nil || a.Preset != store.PresetCustom ||
		slices.Contains(a.Scopes, "accounts:write") {
		t.Errorf("custom scopes: %+v %v", a, err)
	}

	// never more than the owner's role
	if _, err := c.AddAgent(ctx, AgentRequest{Name: "bobs", Owner: "bob", TTL: "30d"}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []RoleRequest{{Role: "operator"}, {Role: store.PresetOwner}, {Role: store.PresetCustom, Scopes: []string{"machines:write"}}} {
		if _, err := c.SetAgentRole(ctx, "bobs", in); err == nil || !strings.Contains(err.Error(), "bob's role (oncall)") {
			t.Errorf("%+v for bob's agent: %v", in, err)
		}
	}
	if a, _ := e.Store.Agent("bobs"); a.Preset != "oncall" {
		t.Errorf("bob's agent: %+v", a)
	}
	if _, err := c.SetAgentRole(ctx, "nobody", RoleRequest{Role: "readonly"}); err == nil || !strings.Contains(err.Error(), "no agent") {
		t.Errorf("no such agent: %v", err)
	}
}

// TestAgentCredentialsOverTheSocket: the host gives an agent there is an end, another token and a key.
func TestAgentCredentialsOverTheSocket(t *testing.T) {
	t.Parallel()
	e, c := onHost(t, "oncall")
	ctx := t.Context()
	made, err := c.AddAgent(ctx, AgentRequest{Name: "helper", Owner: "alice", TTL: "30d", Until: "72h"})
	if err != nil || !made.Agent.Ends.After(time.Now().Add(71*time.Hour)) || made.Agent.Ends.After(time.Now().Add(73*time.Hour)) {
		t.Fatalf("an agent with an end: %+v %v", made.Agent, err)
	}
	a, err := c.SetAgentUntil(ctx, "helper", "90d")
	if err != nil || !a.Ends.After(time.Now().Add(89*24*time.Hour)) || !recorded(e, "agent_update", "helper", " until ") {
		t.Errorf("a later end: %+v %v", a, err)
	}
	if a, err = c.SetAgentUntil(ctx, "helper", "never"); err != nil || !a.Ends.IsZero() {
		t.Errorf("no end: %+v %v", a, err)
	}
	for _, bad := range []string{"soon", "2001-01-01"} {
		if _, err := c.SetAgentUntil(ctx, "helper", bad); err == nil {
			t.Errorf("an end of %s", bad)
		}
	}

	more, err := c.NewAgentToken(ctx, "helper", "90d")
	if err != nil || more.Secret == made.Secret || !strings.HasPrefix(more.Secret, store.TokenPrefix) || len(more.Agent.Tokens) != 2 || len(more.Snippets) == 0 {
		t.Fatalf("another token: %+v %v", more, err)
	}
	for _, secret := range []string{made.Secret, more.Secret} {
		if p, ok := e.Store.Authenticate(secret); !ok || p.Agent != "helper" {
			t.Errorf("a token of the agent's: %+v %v", p, ok)
		}
	}
	if !recorded(e, "agent_token", more.Token.Name, "helper expires ") {
		t.Error("the token is not in the audit log")
	}
	if _, err := c.NewAgentToken(ctx, "nobody", "90d"); err == nil {
		t.Error("a token for no agent")
	}

	// without an end, and with one again: the token stays, and so does its secret
	forever, err := c.NewAgentToken(ctx, "helper", "never")
	if err != nil || !forever.Token.Expires.IsZero() || forever.Token.Lifetime != "never" || !recorded(e, "agent_token", forever.Token.Name, "helper without an end") {
		t.Fatalf("a token without an end: %+v %v", forever.Token, err)
	}
	for _, step := range []struct {
		ttl, detail string
		endless     bool
	}{{"90d", "without an end -> expires ", false}, {"never", " -> without an end", true}} {
		tok, err := c.SetTokenLifetime(ctx, forever.Token.Name, step.ttl)
		if err != nil || tok.Lifetime != step.ttl || tok.Expires.IsZero() != step.endless || tok.Expired || !recorded(e, "token_lifetime", forever.Token.Name, step.detail) {
			t.Errorf("changed to %s: %+v %v", step.ttl, tok, err)
		}
		if p, ok := e.Store.Authenticate(forever.Secret); !ok || p.Token != forever.Token.Name || p.Expires.IsZero() != step.endless {
			t.Errorf("the secret after %s: %+v %v", step.ttl, p, ok)
		}
	}
	list, err := c.Tokens(ctx)
	if i := slices.IndexFunc(list, func(x TokenInfo) bool { return x.Name == forever.Token.Name }); err != nil || i < 0 || !list[i].Expires.IsZero() || list[i].Lifetime != "never" {
		t.Errorf("the list: %+v %v", list, err)
	}
	for name, ttl := range map[string]string{forever.Token.Name: "1m", "nobody": "never"} {
		if _, err := c.SetTokenLifetime(ctx, name, ttl); err == nil {
			t.Errorf("%s for %s", ttl, name)
		}
	}

	k, err := c.AddAgentSSHKey(ctx, "helper", string(ssh.MarshalAuthorizedKey(testutil.Signer(t).PublicKey())))
	if err != nil || !strings.HasPrefix(k.Fingerprint, "SHA256:") || !recorded(e, "ssh_key_add", "alice / helper", k.Fingerprint) {
		t.Fatalf("a key: %+v %v", k, err)
	}
	if err := c.RemoveAgentSSHKey(ctx, "helper", k.Fingerprint); err != nil || !recorded(e, "ssh_key_remove", "alice / helper", k.Fingerprint) {
		t.Errorf("without the key: %v", err)
	}
	if err := c.RemoveAgentSSHKey(ctx, "helper", k.Fingerprint); err == nil {
		t.Error("a key taken away twice")
	}
}
