package mcpserver

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestDirectoryTools: list_secrets and list_machines name what an agent's person has and it was not given once that
// person shows it, as the REST API does, and request_access takes what they name; until then they are what they were.
func TestDirectoryTools(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	account, err := e.Store.Join(code, "olivia", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	olivia, _ := e.Store.AccountPrincipal("olivia")
	olivia = olivia.InConsoleSession(session)
	v, err := vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }
	item, err := v.CreateItem(t.Context(), olivia, "console", vault.ItemInput{Type: vault.TypeLogin, Name: str("Grafana admin"), Content: vault.Content{
		Login: &vault.Login{Username: str("quokka"), Password: str("Pw-Of-Quokka-1"), URIs: []vault.URI{{URI: "https://grafana.example.com/hooks/Path-Token-2"}}}, Notes: str("Note-3")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.AddCluster(store.Cluster{Name: "shop", Server: "https://hidden.example.com:6443", Credential: store.CredentialToken, Sealed: []byte("sealed")}, false, "olivia", "api", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.AddDatabase(store.Database{Name: "orders", Engine: store.DatabasePostgres, Address: "hidden.example.com:5432", Local: true, Default: "orders", Accounts: []store.DatabaseAccount{{Name: "app"}}}, false, "olivia", "api", nil); err != nil {
		t.Fatal(err)
	}
	gate, err := sshgate.New(sshgate.Deps{Store: e.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Bot: e.Bot, Log: slog.Default()})
	if err != nil {
		t.Fatal(err)
	}
	made, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: "reader", Owner: "olivia", Preset: "oncall", Machines: store.NamedAccess(), TTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	rest := &api.Server{Bridge: e.Bridge, SSH: gate, Auth: &api.Auth{Store: e.Store}, Log: slog.Default(), Vault: v}
	mux := http.NewServeMux()
	rest.Register(mux)
	mux.Handle("/mcp", Handler(e.Bridge, SSH{Gate: gate}, rest.Auth, slog.Default(), WithInputs(rest), WithAPI(rest), WithVault(v, true), WithMe(func(p store.Principal) api.Me { return rest.MeOf(p, i18n.EN) })))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	s := connect(t, srv.URL+"/mcp", made.Secret)

	if res, text := call(t, s, "list_secrets", map[string]any{}); res.IsError || strings.Contains(text, "may_ask_for") {
		t.Errorf("list_secrets as it was: %s", text)
	}
	if res, text := call(t, s, "list_secrets", map[string]any{"directory": true}); !res.IsError || !strings.Contains(text, "vault.directory_off: you are not shown the names of what olivia has") {
		t.Errorf("not shown: %s", text)
	}
	if res, text := call(t, s, "list_machines", map[string]any{}); res.IsError || strings.Contains(text, "may_ask_for") || strings.Contains(text, "orders") {
		t.Errorf("list_machines as it was: %s", text)
	}
	if res, text := call(t, s, "read_secret", map[string]any{"id": item.ID, "reason": "look"}); !res.IsError || !strings.Contains(text, "with directory for the names of what olivia has") {
		t.Errorf("a secret it was not given: %s", text)
	}

	res, text := call(t, s, "request_access", map[string]any{"directory": true, "reason": "To find the login for Grafana"})
	if res.IsError || !strings.Contains(text, `"kind":"directory"`) {
		t.Fatalf("asking to be shown it: %s", text)
	}
	on := true
	if _, err := e.Bridge.UpdateAgent(t.Context(), bridge.ActorOf(olivia, "console"), "reader", bridge.AgentUpdate{Directory: &on}); err != nil {
		t.Fatal(err)
	}
	res, text = call(t, s, "list_secrets", map[string]any{"directory": true, "uri": "https://grafana.example.com/login"})
	if want := `"may_ask_for":[{"id":"` + item.ID + `","type":"login","name":"Grafana admin","addresses":["https://grafana.example.com"]}]`; res.IsError || !strings.Contains(text, want) || !strings.Contains(text, `"secrets":[]`) {
		t.Errorf("the directory: %s, without %s", text, want)
	}
	for _, hidden := range []string{"quokka", "Pw-Of-Quokka-1", "Path-Token-2", "Note-3"} {
		if strings.Contains(text, hidden) {
			t.Errorf("it tells %q: %s", hidden, text)
		}
	}
	if res, text := call(t, s, "list_secrets", map[string]any{"directory": true, "search": "nothing"}); res.IsError || !strings.Contains(text, `"may_ask_for":[]`) {
		t.Errorf("nothing found: %s", text)
	}
	if res, text := call(t, s, "list_machines", map[string]any{}); res.IsError || !strings.Contains(text, `"may_ask_for":{"clusters":[{"name":"shop"}],"databases":[{"name":"orders","engine":"postgres"}]}`) || strings.Contains(text, "hidden.example.com") {
		t.Errorf("the clusters and databases: %s", text)
	}
	if res, text := call(t, s, "whoami", map[string]any{}); res.IsError || !strings.Contains(text, `"directory":true`) || !strings.Contains(text, "name what else olivia has") {
		t.Errorf("whoami: %s", text)
	}
	for _, in := range []map[string]any{{"item": item.ID, "reason": "To see the dashboard"}, {"databases": []any{"orders"}, "reason": "To count orders"}} {
		if res, text := call(t, s, "request_access", in); res.IsError || !strings.Contains(text, `"state":"open"`) {
			t.Errorf("asking for %v: %s", in, text)
		}
	}
	// what it asked for itself is read as any request's outcome is
	if res, text := call(t, s, "read_secret", map[string]any{"id": item.ID, "reason": "look"}); !res.IsError || !strings.Contains(text, "list_secrets") || strings.Contains(text, "Grafana") {
		t.Errorf("reading what it only asked for: %s", text)
	}
}
