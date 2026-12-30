package mcpserver

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestLogTellsNoPersonalName: the operation log, through call_api, does not tell an agent what the items in
// someone's own vault are called, its owner's among them; what the agent did itself it reads.
func TestLogTellsNoPersonalName(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	account, err := e.Store.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := e.Store.AccountPrincipal("alice")
	session, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", vault.UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	agent, _, err := e.Store.CreateAgentToken("duty-agent", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e.Bridge.SetVault(v.MayRead)
	name := "Quokka bank"
	item, err := v.CreateItem(context.Background(), owner.InConsoleSession(session), "console", vault.ItemInput{Type: vault.TypeNote, Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []store.AuditEntry{ // as they were written before
		{Actor: "alice", Via: "console", Action: "vault.item.create", Target: item.ID, Detail: name},
		{Actor: "alice / duty-agent", Via: "mcp", Action: "vault.item.use", Target: item.ID, Detail: "GET https://api.example.com/v1"},
	} {
		if err := e.Store.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	rest := &api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.Default(), Vault: v}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, rest.Auth, slog.Default(), WithVault(v, true), WithAPI(rest)))
	t.Cleanup(srv.Close)
	for _, r := range []struct {
		token string
		own   bool
	}{{agent, true}, {e.Token(t, "reader", "status:read"), false}} {
		_, text := call(t, connect(t, srv.URL, r.token), "call_api", map[string]any{"method": "GET", "path": "/api/v1/audit"})
		if !strings.Contains(text, item.ID) || strings.Contains(text, "Quokka") || strings.Contains(text, "api.example.com") != r.own {
			t.Errorf("the log (an agent of the owner: %v): %s", r.own, text)
		}
	}
}
