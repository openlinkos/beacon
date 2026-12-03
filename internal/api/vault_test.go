package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// vaultServer serves the vault's routes as the real API does, except that a person (who reaches the API
// with their console session) is named by the test's X-Test-Person header.
func vaultServer(t *testing.T) (*httptest.Server, map[string]store.Principal, string) {
	t.Helper()
	srv, people, token, _ := vaultServerWith(t)
	return srv, people, token
}

// vaultServerWith is vaultServer with the vault it serves.
func vaultServerWith(t *testing.T) (*httptest.Server, map[string]store.Principal, string, *vault.Service) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	people := map[string]store.Principal{}
	join := func(name, role string) {
		var code string
		if role == "owner" {
			code, _, err = db.CreateSetupLink()
		} else {
			code, _, err = db.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: "user:alice"})
		}
		if err != nil {
			t.Fatal(err)
		}
		a, err := db.Join(code, name, name, "password-of-"+name)
		if err != nil {
			t.Fatal(err)
		}
		sid, _, _ := db.CreateAccountSession(a, time.Hour, store.SessionInfo{})
		p, _ := db.AccountPrincipal(name)
		people[name] = unlockedIn(t, db, p.InConsoleSession(sid))
	}
	join("alice", "owner")
	join("bob", "viewer")
	if _, err := db.CreateAgent(store.Agent{Name: "duty-agent", Owner: "alice", Preset: store.PresetCustom,
		Scopes: []string{"status:read", vault.UseScope}, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := db.CreateAgentToken("duty-agent", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(bytes.Repeat([]byte{7}, 32), vault.Deps{Store: db, AnchorDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Auth: &Auth{Store: db}, Log: slog.Default(), Vault: v}
	people["anyone"] = store.Principal{}
	mux := http.NewServeMux()
	for _, rt := range vaultRoutes {
		real := s.withPrincipal("", s.vaultHandle(rt.h))
		mux.Handle(rt.pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name := r.Header.Get("X-Test-Person"); name != "" {
				s.vaultHandle(rt.h)(w, r, people[name])
				return
			}
			real.ServeHTTP(w, r)
		}))
	}
	mux.HandleFunc(vaultPublicRoute, s.accessSend)
	mux.HandleFunc(vaultPublicFileRoute, s.downloadSendFile)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, people, token, v
}

func vaultDo(t *testing.T, srv *httptest.Server, who, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.HasPrefix(who, "lbt_") {
		req.Header.Set("Authorization", "Bearer "+who)
	} else if who != "" {
		req.Header.Set("X-Test-Person", who)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func TestVaultREST(t *testing.T) {
	srv, _, agent := vaultServer(t)
	code, coll := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/collections", `{"name":"Ops","members":[{"kind":"person","name":"bob","permission":"view_without_secrets"}]}`)
	if code != http.StatusCreated || coll["permission"] != "manage" {
		t.Fatalf("collection: %d %v", code, coll)
	}
	cid := coll["id"].(string)
	code, item := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items", `{"type":"login","name":"DB","collection_ids":["`+cid+`"],
		"login":{"username":"app","password":"Hunter-22-x","totp":"JBSWY3DPEHPK3PXP","uris":[{"uri":"https://db.example.com"}]},
		"fields":[{"name":"pin","type":"hidden","value":"9999"}]}`)
	if code != http.StatusCreated || item["revision"] != float64(1) || item["summary"].(map[string]any)["username"] != "app" {
		t.Fatalf("create: %d %v", code, item)
	}
	id := item["id"].(string)

	code, got := vaultDo(t, srv, "bob", "GET", "/api/v1/vault/items/"+id, "")
	login, _ := got["login"].(map[string]any)
	fields, _ := got["fields"].([]any)
	if code != http.StatusOK || login["password"] != nil || login["username"] != "app" || len(fields) != 1 || fields[0].(map[string]any)["value"] != nil {
		t.Fatalf("detail without secrets: %d %v", code, got)
	}
	code, out := vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/"+id+"/reveal", "")
	if code != http.StatusForbidden || out["code"] != "vault.denied" {
		t.Fatalf("reveal without secrets: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items/"+id+"/reveal", `{"field":"password","purpose":"copy"}`)
	if code != http.StatusOK || out["login"].(map[string]any)["password"] != "Hunter-22-x" || out["totp"].(map[string]any)["code"] == nil {
		t.Fatalf("reveal: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "PATCH", "/api/v1/vault/items/"+id, `{"revision":7,"name":"x"}`)
	if code != http.StatusConflict || out["code"] != "vault.conflict" {
		t.Fatalf("stale: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "GET", "/api/v1/vault/items/"+strings.Repeat("0", 32), "")
	if code != http.StatusNotFound || out["code"] != "vault.not_found" {
		t.Fatalf("missing: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "anyone", "GET", "/api/v1/vault/items", "")
	if code != http.StatusForbidden || out["code"] != "vault.denied" {
		t.Fatalf("no identity: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "GET", "/api/v1/vault/items/"+id+"/history", "")
	if code != http.StatusOK || len(out["activity"].([]any)) < 2 {
		t.Fatalf("history: %d %v", code, out)
	}

	// a clone: bob's copy has no secrets, he views without them; into Ops he may not add
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/"+id+"/clone", "")
	if code != http.StatusCreated || out["name"] != "DB - Clone" || out["owner"] != "bob" || out["summary"].(map[string]any)["has_password"] != nil {
		t.Fatalf("bob's clone: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/"+id+"/clone", `{"collection_ids":["`+cid+`"]}`)
	if code != http.StatusForbidden || out["code"] != "vault.denied" {
		t.Fatalf("bob's clone into Ops: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items/"+id+"/clone", `{"name":"DB copy","collection_ids":["`+cid+`"]}`)
	if code != http.StatusCreated || out["name"] != "DB copy" || out["summary"].(map[string]any)["has_password"] != true {
		t.Fatalf("alice's clone: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/"+id+"/clone", "")
	if code != http.StatusForbidden || out["code"] != "vault.denied" {
		t.Fatalf("an agent's clone: %d %v", code, out)
	}

	// an agent through its bearer token
	code, out = vaultDo(t, srv, agent, "GET", "/api/v1/vault/items", "")
	if code != http.StatusOK || len(out["items"].([]any)) != 0 {
		t.Fatalf("agent without grants: %d %v", code, out)
	}
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	code, out = vaultDo(t, srv, "alice", "POST", "/api/v1/vault/grants", `{"agent":"duty-agent","collection_id":"`+cid+`","mode":"read","until":"`+until+`"}`)
	if code != http.StatusCreated || out["collection_name"] != "Ops" {
		t.Fatalf("grant: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/"+id+"/reveal", `{"reason":"rotate"}`)
	if code != http.StatusOK || out["login"].(map[string]any)["password"] != "Hunter-22-x" {
		t.Fatalf("agent read: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, agent, "POST", "/api/v1/vault/items", `{"type":"note","name":"x"}`)
	if code != http.StatusForbidden {
		t.Fatalf("agent create: %d %v", code, out)
	}

	// generator, Send, import, export, reports
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/generate", `{"type":"passphrase","words":4}`)
	if code != http.StatusOK || len(strings.Split(out["value"].(string), "-")) != 4 {
		t.Fatalf("generate: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, agent, "POST", "/api/v1/vault/generate", `{"type":"username","username_type":"catch_all","domain":"example.com"}`)
	if code != http.StatusOK || !strings.HasSuffix(out["value"].(string), "@example.com") {
		t.Fatalf("a username: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/generate", `{"type":"username","username_type":"plus_email","email":"bob"}`)
	if code != http.StatusBadRequest || out["code"] != "bad_input" {
		t.Fatalf("a username without an address: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/sends", `{"ciphertext":"`+strings.Repeat("A", 40)+`","iv":"AAAAAAAAAAAAAAAA","max_views":1}`)
	if code != http.StatusCreated {
		t.Fatalf("send: %d %v", code, out)
	}
	sendID := out["id"].(string)
	code, out = vaultDo(t, srv, "", "POST", "/api/v1/vault/sends/"+sendID+"/access", "")
	if code != http.StatusOK || out["sender"] != "bob" || out["ciphertext"] == "" {
		t.Fatalf("public access: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "", "POST", "/api/v1/vault/sends/"+sendID+"/access", "")
	if code != http.StatusNotFound || out["code"] != "send.not_found" {
		t.Fatalf("used up: %d %v", code, out)
	}
	csv := `{"format":"chrome_csv","content":"name,url,username,password\nmail,https://mail.example.com,bob,pw-1\n"}`
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/import/preview", csv)
	if code != http.StatusOK || out["total"] != float64(1) {
		t.Fatalf("preview: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/import", csv)
	if code != http.StatusOK || out["imported"] != float64(1) {
		t.Fatalf("import: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/export", `{"format":"json","password":"nope"}`)
	if code != http.StatusForbidden || out["code"] != "vault.password_wrong" {
		t.Fatalf("export with a wrong password: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/export", `{"format":"json","password":"password-of-bob"}`)
	if code != http.StatusOK || out["items"] != float64(2) || !strings.Contains(out["content"].(string), "pw-1") {
		t.Fatalf("export: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/export", `{"format":"csv","password":"password-of-bob"}`)
	if code != http.StatusOK || out["items"] != float64(2) || !strings.HasPrefix(out["content"].(string), "folder,favorite,type,name,") || !strings.HasSuffix(out["filename"].(string), ".csv") {
		t.Fatalf("a CSV export: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "GET", "/api/v1/vault/reports?exposed=true", "")
	if code != http.StatusConflict || out["code"] != "vault.exposed_check_off" {
		t.Fatalf("exposed off: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "GET", "/api/v1/vault/reports", "")
	if code != http.StatusOK || out["checked"] != float64(1) || len(out["weak"].([]any)) != 1 {
		t.Fatalf("reports: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "alice", "GET", "/api/v1/vault", "")
	if code != http.StatusOK || out["verified_until"] == nil {
		t.Fatalf("status: %d %v", code, out)
	}
}
