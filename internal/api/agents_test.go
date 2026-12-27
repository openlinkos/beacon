package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAgentGrantStaysWithinCaller is the REST face of the bridge rule: a credential never gives an
// agent a scope or a machine it does not hold. A refusal is 403 auth.scope, creates nothing and writes
// no audit entry. Narrowing onto a preset that gives nothing new still works.
func TestAgentGrantStaysWithinCaller(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	ctx := context.Background()
	cli := bridge.Actor{Name: "cli:root", Via: "cli"}
	people(t, e)
	narrow := e.Token(t, "narrow", "status:read", "accounts:write")

	audits := len(e.Store.AuditLog(1000))
	code, out := c.do("POST", "/api/v1/agents", narrow, `{"name":"wide","owner":"alice","preset":"operator","expires":"90d"}`)
	if code != 403 || out["code"] != "auth.scope" || !strings.Contains(out["error"].(string), "you cannot grant") || !strings.Contains(out["error"].(string), "you do not hold it") {
		t.Fatalf("narrow token creates an operator: %d %v", code, out)
	}
	if _, ok := e.Store.Agent("wide"); ok {
		t.Fatal("the refused agent was created")
	}
	if len(e.Store.AuditLog(1000)) != audits {
		t.Fatalf("the refusal was audited: %+v", e.Store.AuditLog(4))
	}

	if _, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "reader", Owner: "alice", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	audits = len(e.Store.AuditLog(1000))
	code, out = c.do("PATCH", "/api/v1/agents/reader", narrow, `{"preset":"operator"}`)
	if code != 403 || out["code"] != "auth.scope" || !strings.Contains(out["error"].(string), "you do not hold it") {
		t.Fatalf("narrow token widens a preset: %d %v", code, out)
	}
	if a, _ := e.Store.Agent("reader"); a.Preset != "readonly" {
		t.Fatalf("the refused patch changed the agent: %+v", a)
	}
	if len(e.Store.AuditLog(1000)) != audits {
		t.Fatal("the refusal was audited")
	}

	admin, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "admin-bot", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "accounts:write"}, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := e.Store.Agent("admin-bot")
	audits = len(e.Store.AuditLog(1000))
	code, out = c.do("PATCH", "/api/v1/agents/admin-bot", admin.Secret, `{"preset":"operator"}`)
	if code != 403 || out["code"] != "auth.scope" {
		t.Fatalf("an agent widens itself: %d %v", code, out)
	}
	if a, _ := e.Store.Agent("admin-bot"); a.Preset != before.Preset || len(a.Scopes) != len(before.Scopes) {
		t.Fatalf("the agent changed itself: %+v", a)
	}
	if len(e.Store.AuditLog(1000)) != audits {
		t.Fatal("the refusal was audited")
	}

	held := append(append([]string{}, store.RoleScopes("operator")...), "accounts:write")
	boxed := e.Token(t, "boxed", held...)
	if _, err := e.Store.UpdateToken("boxed", func(tok *store.Token) error { tok.MachineAccess = store.NamedAccess("edge-1"); return nil }); err != nil {
		t.Fatal(err)
	}
	audits = len(e.Store.AuditLog(1000))
	code, out = c.do("POST", "/api/v1/agents", boxed, `{"name":"everywhere","owner":"alice","preset":"operator","machine_access":"all"}`)
	if code != 403 || out["code"] != "auth.scope" || !strings.Contains(out["error"].(string), "all machines") {
		t.Fatalf("a limited caller grants every machine: %d %v", code, out)
	}
	if _, ok := e.Store.Agent("everywhere"); ok {
		t.Fatal("the refused agent was created")
	}
	if len(e.Store.AuditLog(1000)) != audits {
		t.Fatal("the refusal was audited")
	}
	if _, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "local", Owner: "alice", Preset: "operator", Machines: store.NamedAccess("edge-1")}); err != nil {
		t.Fatal(err)
	}
	audits = len(e.Store.AuditLog(1000))
	code, out = c.do("PATCH", "/api/v1/agents/local", boxed, `{"machine_access":"all"}`)
	if code != 403 || out["code"] != "auth.scope" || !strings.Contains(out["error"].(string), "all machines") {
		t.Fatalf("a limited caller widens machines to all: %d %v", code, out)
	}
	if a, _ := e.Store.Agent("local"); len(a.Machines) != 1 {
		t.Fatalf("the machines changed: %+v", a)
	}
	if len(e.Store.AuditLog(1000)) != audits {
		t.Fatal("the refusal was audited")
	}

	// a preset that gives nothing the agent did not already want is not a grant
	if _, err := e.Bridge.CreateAgent(ctx, cli, bridge.AgentInput{Name: "hand", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "sessions:read", "accounts:write"}}); err != nil {
		t.Fatal(err)
	}
	code, out = c.do("PATCH", "/api/v1/agents/hand", narrow, `{"preset":"readonly"}`)
	if code != 200 || out["preset"] != "readonly" {
		t.Fatalf("a preset that is not wider: %d %v", code, out)
	}
	if a, _ := e.Store.Agent("hand"); a.Preset != "readonly" || len(a.Scopes) != 0 {
		t.Fatalf("moving off custom: %+v", a)
	}
}

// TestAgentEndsOverREST: an agent is made with its end and its keys, read with what connects a client that signs
// in as it, and its end is moved and taken away; what is no time is refused and changes nothing.
func TestAgentEndsOverREST(t *testing.T) {
	t.Parallel()
	e, c := setup(t)
	people(t, e)
	admin := e.Token(t, "admin", append(append([]string{}, store.RoleScopes("owner")...), "accounts:write")...)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testutil.Signer(t).PublicKey())))
	end := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	code, out := c.do("POST", "/api/v1/agents", admin, `{"name":"fleet","owner":"alice","preset":"readonly","expires":"90d","until":"`+end.Format(time.RFC3339)+`","ssh_keys":["`+line+`"]}`)
	if code != 201 || out["agent"].(map[string]any)["until"] != end.Format(time.RFC3339) || out["token"].(map[string]any)["expires"] != end.Format(time.RFC3339) || !strings.HasSuffix(out["address"].(string), "/mcp") {
		t.Fatalf("made: %d %v", code, out)
	}
	code, out = c.do("GET", "/api/v1/agents/fleet", admin, "")
	if code != 200 || out["name"] != "fleet" || len(out["ssh_keys"].([]any)) != 1 || out["until"] != end.Format(time.RFC3339) {
		t.Fatalf("read: %d %v", code, out)
	}
	connection := out["connection"].(map[string]any)
	if text := fmt.Sprint(connection); !strings.Contains(text, "claude mcp add") || strings.Contains(text, "Bearer") || strings.Contains(text, store.TokenPrefix) {
		t.Errorf("what connects it: %s", text)
	}
	if code, out = c.do("PATCH", "/api/v1/agents/fleet", admin, `{"until":"tomorrow"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an end that is no time: %d %v", code, out)
	}
	if code, out = c.do("PATCH", "/api/v1/agents/fleet", admin, `{"until":"2020-01-01T00:00:00Z"}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an end in the past: %d %v", code, out)
	}
	if a, _ := e.Store.Agent("fleet"); !a.Ends.Equal(end) {
		t.Errorf("the end after the refusals: %v", a.Ends)
	}
	if code, out = c.do("PATCH", "/api/v1/agents/fleet", admin, `{"until":""}`); code != 200 || out["until"] != nil {
		t.Errorf("no end: %d %v", code, out)
	}
	if code, _ = c.do("POST", "/api/v1/agents", admin, `{"name":"other","owner":"alice","until":"soon"}`); code != 400 {
		t.Errorf("made with an end that is no time: %d", code)
	}
	if _, ok := e.Store.Agent("other"); ok {
		t.Error("the refused agent was made")
	}
}
