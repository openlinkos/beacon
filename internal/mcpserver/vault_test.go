package mcpserver

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

func TestMCPVaultTools(t *testing.T) {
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
	sessionID, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	owner = owner.InConsoleSession(sessionID)
	if _, err := e.Store.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", vault.UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := e.Store.CreateAgentToken("duty-agent", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "fixture-credential-api"
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("you sent " + secret + " to " + r.URL.Path))
	}))
	t.Cleanup(target.Close)
	uri, _ := url.Parse(target.URL)
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir(), AllowedHosts: []string{uri.Host},
		RootCAs: target.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	name, ep, sec := "Team API", target.URL+"/v1", secret
	coll, err := v.CreateCollection(ctx, owner, "console", vault.CollectionInput{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	item, err := v.CreateItem(ctx, owner, "console", vault.ItemInput{Type: vault.TypeAPI, Name: &name, CollectionIDs: &[]string{coll.ID},
		Content: vault.Content{API: &vault.API{Endpoint: &ep, Secret: &sec}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default(), WithVault(v, true)))
	t.Cleanup(srv.Close)
	session := connect(t, srv.URL, token)
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "secret") || strings.Contains(tool.Name, "credential") || strings.Contains(tool.Name, "vault") {
			names = append(names, tool.Name)
		}
	}
	if strings.Join(names, ",") != "list_secrets,read_secret,use_secret" {
		t.Fatalf("vault tools: %v", names)
	}
	in := map[string]any{"id": item.ID, "path": "/status"}
	answer, ungranted := call(t, session, "use_secret", in)
	if !answer.IsError || !strings.Contains(ungranted, "vault.not_found: ") || !strings.Contains(ungranted, "list_secrets") {
		t.Fatalf("an ungranted agent could use the secret, or is not told how to get it: %s", ungranted)
	}
	if _, none := call(t, session, "use_secret", map[string]any{"id": strings.Repeat("0", 32)}); none != ungranted {
		t.Fatalf("an item that is not there is told apart from one not granted: %s", none)
	}
	g, err := v.CreateGrant(ctx, owner, "console", vault.GrantInput{Agent: "duty-agent", ItemID: item.ID, Mode: vault.ModeUse, Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if answer, text := call(t, session, "list_secrets", map[string]any{}); answer.IsError || !strings.Contains(text, item.ID) || strings.Contains(text, secret) {
		t.Fatalf("list: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "use_secret", in); answer.IsError || !strings.Contains(text, "200") || strings.Contains(text, secret) ||
		!strings.Contains(text, "[redacted]") || !strings.Contains(text, "/v1/status") {
		t.Fatalf("use: %v %s", answer.IsError, text)
	}
	if answer, text := call(t, session, "read_secret", map[string]any{"id": item.ID, "reason": "check"}); !answer.IsError ||
		!strings.Contains(text, "vault.use_only: this item is granted to you for use only: use_secret") || !strings.Contains(text, "needs a read grant") {
		t.Fatalf("a use grant let the agent read, or it is not told what it may do: %s", text)
	}
	if err := v.RevokeGrant(ctx, owner, "console", g.ID); err != nil {
		t.Fatal(err)
	}
	if answer, _ := call(t, session, "use_secret", in); !answer.IsError {
		t.Fatal("the same MCP session could use a revoked grant")
	}
	if _, err := v.CreateGrant(ctx, owner, "console", vault.GrantInput{Agent: "duty-agent", CollectionID: coll.ID, Mode: vault.ModeRead, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if answer, text := call(t, session, "read_secret", map[string]any{"id": item.ID, "reason": "rotate the key"}); answer.IsError || !strings.Contains(text, secret) {
		t.Fatalf("read: %v %s", answer.IsError, text)
	}
}
