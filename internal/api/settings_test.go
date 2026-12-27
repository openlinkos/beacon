package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

func TestSettingsEnrollDeleteAgentAndCredentialRead(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	people(t, e)

	master := bytes.Repeat([]byte{0x5a}, 32)
	mgr, err := config.OpenManager(e.Store, master, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	vlt, err := vault.Open(master, vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	(&Server{
		Bridge:   e.Bridge,
		Auth:     &Auth{Store: e.Store},
		Log:      slog.Default(),
		Settings: mgr,
		Vault:    vlt,
	}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := client{t, srv}

	admin := e.Token(t, "admin", "status:read", "accounts:write", "config:write", "machines:write")

	// 1. Read and update settings; an agent without the owner preset reads them, and changes monitoring's
	// alone (TestMonitoringRoutesByPermission has the others).
	code, out := c.do("GET", "/api/v1/settings", admin, "")
	if code != http.StatusOK || out["version"] == nil {
		t.Fatalf("get settings: %d %v", code, out)
	}
	botCreated, err := e.Bridge.CreateAgent(context.Background(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{
		Name: "ops-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", "config:write", "accounts:write", "machines:write", "secrets:use"},
		TTL:    time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, out := c.do("GET", "/api/v1/settings", botCreated.Secret, ""); code != http.StatusOK || out["version"] != float64(1) {
		t.Fatalf("an agent with the scopes reads the settings: %d %v", code, out)
	}
	if code, out := c.do("PUT", "/api/v1/settings", botCreated.Secret, `{"settings": {"public_url": "https://elsewhere.example.com"}}`); code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Fatalf("an agent that does not administer changes them all: %d %v", code, out)
	}

	nextCfg := mgr.View().Settings
	nextCfg.Language = "zh"
	botURL := "https://open.feishu.cn/open-apis/bot/v2/hook/x"
	body, _ := json.Marshal(config.SettingsInput{
		IfVersion: 1,
		Settings:  &nextCfg,
		Secrets:   &config.SecretUpdates{FeishuWebhookURL: &botURL},
	})
	code, out = c.do("PUT", "/api/v1/settings", admin, string(body))
	if code != http.StatusOK || out["version"] != float64(2) {
		t.Fatalf("put settings: %d %v", code, out)
	}
	// Stale if_version returns 409 settings.conflict.
	code, out = c.do("PUT", "/api/v1/settings", admin, string(body))
	if code != http.StatusConflict || out["code"] != "settings.conflict" {
		t.Fatalf("stale settings put: %d %v", code, out)
	}

	// Rotate rules token.
	code, out = c.do("POST", "/api/v1/settings/rules-token", admin, "")
	if code != http.StatusOK || len(out["rules_token"].(string)) < 32 {
		t.Fatalf("rotate rules token: %d %v", code, out)
	}

	// 2. Enroll a heartbeat node and rotate it.
	code, out = c.do("POST", "/api/v1/enrolments", admin, `{"kind":"heartbeat","subject":"nightly-backup"}`)
	if code != http.StatusCreated || out["secret"] == "" {
		t.Fatalf("enroll heartbeat: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/enrolments", admin, `{"kind":"heartbeat","subject":"nightly-backup"}`)
	if code != http.StatusConflict || out["code"] != "enroll.exists" {
		t.Fatalf("duplicate enroll without rotate: %d %v", code, out)
	}
	code, out = c.do("POST", "/api/v1/enrolments", admin, `{"kind":"heartbeat","subject":"nightly-backup","rotate":true}`)
	if code != http.StatusCreated || out["secret"] == "" {
		t.Fatalf("rotate enrolled heartbeat: %d %v", code, out)
	}

	// 3. Policy-gated audited credential read for an agent.
	aliceAcc, _ := e.Store.Account("alice")
	sessID, _, err := e.Store.CreateAccountSession(aliceAcc, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	ownerPrincipal, _ := e.Store.AccountPrincipal("alice")
	ownerPrincipal = ownerPrincipal.InConsoleSession(sessID)
	name, pw, user := "DB Password", "s3cr3t-db-pw", "app"
	coll, err := vlt.CreateCollection(context.Background(), ownerPrincipal, "console", vault.CollectionInput{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	cred, err := vlt.CreateItem(context.Background(), ownerPrincipal, "console", vault.ItemInput{Type: vault.TypeLogin, Name: &name,
		CollectionIDs: &[]string{coll.ID}, Content: vault.Content{Login: &vault.Login{Username: &user, Password: &pw}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vlt.CreateGrant(context.Background(), ownerPrincipal, "console", vault.GrantInput{Agent: "ops-agent", ItemID: cred.ID,
		Mode: vault.ModeRead, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.do("POST", "/api/v1/vault/items/"+cred.ID+"/reveal", botCreated.Secret, `{"reason":""}`); code != http.StatusBadRequest {
		t.Fatalf("agent read without reason must fail: %d", code)
	}
	code, out = c.do("POST", "/api/v1/vault/items/"+cred.ID+"/reveal", botCreated.Secret, `{"reason":"diagnose replica lag"}`)
	if login, _ := out["login"].(map[string]any); code != http.StatusOK || login["password"] != "s3cr3t-db-pw" {
		t.Fatalf("agent permitted read: %d %v", code, out)
	}

	// 4. Delete agent via REST and confirm its token stops working immediately.
	code, out = c.do("DELETE", "/api/v1/agents/ops-agent", admin, "")
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("delete agent: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/token", botCreated.Secret, ""); code != http.StatusUnauthorized {
		t.Fatalf("deleted agent token still worked: %d", code)
	}
}
