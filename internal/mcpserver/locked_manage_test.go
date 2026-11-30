package mcpserver

// LOCKED acceptance and security tests for the MCP side of managing machines. Agents and their custom
// scopes are administration, over REST and the console only since MCP was slimmed; their locked tests
// are the REST ones (internal/api/locked_manage_test.go).
//
// The MCP contract these tests pin, the same operation as the REST route and through the same gate
// method:
//
//	save_machine    {name, note?, critical?, user?, …}                     machines:write

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

func lockSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func lockMCP(t *testing.T) (*testutil.Env, string) {
	t.Helper()
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := testutil.New(t)
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: lockSigner(t), CA: lockSigner(t), Dir: filepath.Join(t.TempDir(), "rec"),
		Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	hk := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(lockSigner(t).PublicKey())))
	if err := e.Store.PutMachine(store.Machine{Name: "edge-1", Address: "192.0.2.10:22", User: "beacon", HostKey: hk, Note: "relay", Added: time.Now()}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	code, _, _ := e.Store.CreateSetupLink()
	if _, err := e.Bridge.Join(ctx, code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _ := e.Bridge.Invite(ctx, bridge.Actor{Name: "cli:root", Via: "cli"}, "oncall", "")
	u, _ := url.Parse(inv.URL)
	if _, err := e.Bridge.Join(ctx, u.Query().Get("code"), "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{Gate: gate}, &api.Auth{Store: e.Store}, slog.Default()))
	t.Cleanup(srv.Close)
	return e, srv.URL
}

func TestLockMCPUpdateMachine(t *testing.T) {
	e, u := lockMCP(t)
	before, _ := e.Store.Machine("edge-1")
	reader := connect(t, u, e.Token(t, "reader", "status:read", "machines:ssh"))
	if res, text := call(t, reader, "save_machine", map[string]any{"name": "edge-1", "note": "x"}); !res.IsError || !strings.Contains(text, "machines:write") {
		t.Errorf("without machines:write: %v %s", res.IsError, text)
	}
	if m, _ := e.Store.Machine("edge-1"); m.Note != "relay" {
		t.Fatal("a refused update changed the machine")
	}
	op := connect(t, u, e.Token(t, "op-script", "status:read", "machines:write"))
	// a token marks no machine critical: an owner or beacon on the host does
	if res, text := call(t, op, "save_machine", map[string]any{"name": "edge-1", "note": "moved", "critical": true}); !res.IsError || !strings.Contains(text, "owner") {
		t.Errorf("a token marks a machine critical: %v %s", res.IsError, text)
	}
	if m, _ := e.Store.Machine("edge-1"); !store.MachineEqual(m, before) {
		t.Fatalf("a refused update changed the machine: %+v", m)
	}
	if res, text := call(t, op, "save_machine", map[string]any{"name": "edge-1", "note": "moved"}); res.IsError {
		t.Fatalf("save_machine: %s", text)
	}
	m, _ := e.Store.Machine("edge-1")
	if m.Note != "moved" || m.Critical || m.HostKey != before.HostKey || m.User != "beacon" {
		t.Errorf("after save_machine: %+v", m)
	}
	found := false
	for _, a := range e.Store.AuditLog(100) {
		if a.Action == "machine_update" && a.Target == "edge-1" && a.Via == "mcp" {
			found = true
		}
	}
	if !found {
		t.Errorf("save_machine is not audited as MCP's: %+v", e.Store.AuditLog(5))
	}
	if res, _ := call(t, op, "save_machine", map[string]any{"name": "nope", "note": "x"}); !res.IsError {
		t.Error("an unknown machine")
	}
}
