package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// TestLoginFromTheVault: the logins of a database and of a Telnet device take vault_item in place of the user name
// and the password. The answers say which item, to who sees it, and never the login; a refusal has the vault's code
// or the bastion's, and nothing is stored. An agent links what its access lets it read.
func TestLoginFromTheVault(t *testing.T) {
	t.Parallel()
	e, c, as, _ := agentsAndVault(t)
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{9}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(key)
	if _, err := e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Role = "operator"; return nil }); err != nil {
		t.Fatal(err)
	}
	alice, bob := as["alice"], as["bob"]
	made := func(b *browser, path, body string) map[string]any {
		t.Helper()
		code, out := b.do("POST", path, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		return out
	}
	const secret = "pa55-Wd-of-the-item"
	made(alice, "/api/v1/databases", `{"name":"orders","engine":"postgres","address":"db.example.com","accounts":[{"name":"app"}]}`)
	made(alice, "/api/v1/machines", `{"name":"switch-1","address":"192.0.2.20","protocol":"telnet"}`)
	coll := made(alice, "/api/v1/vault/collections", `{"name":"Databases"}`)["id"].(string)
	item := made(alice, "/api/v1/vault/items", `{"type":"login","name":"Orders database","collection_ids":["`+coll+`"],"login":{"username":"app-user","password":"`+secret+`"}}`)["id"].(string)
	own := made(alice, "/api/v1/vault/items", `{"type":"login","name":"Mine alone","login":{"username":"app-user","password":"`+secret+`"}}`)["id"].(string)
	made(alice, "/api/v1/agents", `{"name":"worker","preset":"operator","machine_access":"all"}`)
	agent := made(alice, "/api/v1/agents/worker/tokens", `{"expires":"1h"}`)["secret"].(string)
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	made(alice, "/api/v1/vault/grants", `{"agent":"worker","item_id":"`+item+`","mode":"use","until":"`+until+`"}`)

	const database, device = "/api/v1/databases/orders/accounts/app/login", "/api/v1/machines/switch-1/accounts/beacon/login"
	goes := map[string]string{database: "db.example.com:5432", device: "192.0.2.20:23"}
	from := func(item, path string) string {
		return `{"vault_item":"` + item + `","destination":"` + goes[path] + `"}`
	}
	do := map[string]func(path, body string) (int, map[string]any){
		"alice": func(path, body string) (int, map[string]any) { return alice.do("PUT", path, body) },
		"bob":   func(path, body string) (int, map[string]any) { return bob.do("PUT", path, body) },
		"agent": func(path, body string) (int, map[string]any) { return c.do("PUT", path, agent, body) },
	}
	for _, path := range []string{database, device} {
		for _, x := range []struct {
			what, who, body string
			status          int
			code            string
		}{
			{"typed as well", "alice", `{"vault_item":"` + item + `","password":"typed-Pass-9"}`, 400, "bad_input"},
			{"fields of no item", "alice", `{"vault_fields":{"password":"password"}}`, 400, "bad_input"},
			{"an item that is not there", "alice", from("0123456789abcdef0123456789abcdef", path), 404, "vault.not_found"},
			{"an item of one's own vault", "alice", from(own, path), 400, "bad_input"},
			{"an item he does not see", "bob", from(item, path), 404, "vault.not_found"},
			{"an item it may use", "agent", from(item, path), 403, "vault.use_only"},
		} {
			code, out := do[x.who](path, x.body)
			text, _ := json.Marshal(out)
			if code != x.status || out["code"] != x.code || strings.Contains(string(text), "Pass-9") || strings.Contains(string(text), secret) || x.who == "bob" && strings.Contains(string(text), "Orders") {
				t.Errorf("%s, %s: %d %s", path, x.what, code, text)
			}
		}
	}
	if d, _ := e.Store.Database("orders"); len(d.Accounts[0].Sealed) != 0 {
		t.Errorf("a refused link stored a login: %+v", d.Accounts[0])
	}

	made(alice, "/api/v1/vault/grants", `{"agent":"worker","item_id":"`+item+`","mode":"read","until":"`+until+`"}`)
	for path, who := range map[string]string{database: "agent", device: "alice"} {
		code, out := do[who](path, from(item, path))
		text, _ := json.Marshal(out)
		account, _ := out["accounts"].([]any)[0].(map[string]any)
		link, _ := account["link"].(map[string]any)
		if code != 200 || account["login_set"] != true || link["item_id"] != item || link["item_name"] != "Orders database" || link["state"] != "current" ||
			strings.Contains(string(text), secret) || strings.Contains(string(text), "app-user") {
			t.Fatalf("%s links %s: %d %s", who, path, code, text)
		}
	}
	for path, list := range map[string]string{"/api/v1/databases/orders": "/api/v1/databases", "/api/v1/machines/switch-1": "/api/v1/machines"} {
		for who, sees := range map[string]bool{"alice": true, "bob": false} {
			for _, p := range []string{path, list} {
				code, out := as[who].do("GET", p, "")
				text, _ := json.Marshal(out)
				if code != 200 || !strings.Contains(string(text), `"state":"current"`) || strings.Contains(string(text), "Orders database") != sees || strings.Contains(string(text), item) != sees || strings.Contains(string(text), secret) {
					t.Errorf("%s reads %s: %d %s", who, p, code, text)
				}
			}
		}
	}

	// a login the account does not have, and one for a machine reached over SSH, are refused as before
	if code, out := alice.do("PUT", "/api/v1/databases/orders/accounts/nobody/login", from(item, database)); code != 400 || out["code"] != "bad_input" {
		t.Errorf("an account it does not have: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/v1/databases/nowhere/accounts/app/login", from(item, database)); code != 404 || out["code"] != "database.not_found" {
		t.Errorf("a database that is not there: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/v1/machines/web/accounts/deploy/login", from(item, device)); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a machine reached over SSH: %d %v", code, out)
	}
	for _, en := range e.Store.AuditLog(200) {
		if strings.Contains(en.Detail, secret) || strings.Contains(en.Detail, "app-user") {
			t.Errorf("the operation log holds the login: %+v", en)
		}
	}
}

// TestLoginFromAClosedVault: while the vault is closed no item is linked, and the answer says so; a login is typed.
func TestLoginFromAClosedVault(t *testing.T) {
	t.Parallel()
	e, _, gate := bastionSetup(t)
	people(t, e)
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{9}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(key)
	alice, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{alice}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	person := browser{c: client{t, srv}, csrf: "csrf"}
	if code, out := person.do("POST", "/api/v1/databases", `{"name":"orders","engine":"postgres","address":"db.example.com","accounts":[{"name":"app"}]}`); code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	const path = "/api/v1/databases/orders/accounts/app/login"
	if code, out := person.do("PUT", path, `{"vault_item":"0123456789abcdef0123456789abcdef"}`); code != 503 || out["code"] != "vault.unavailable" {
		t.Errorf("an item: %d %v", code, out)
	}
	if code, out := person.do("PUT", path, `{"user":"app","password":"typed-Pass-9"}`); code != 200 {
		t.Errorf("a typed login: %d %v", code, out)
	}
}
