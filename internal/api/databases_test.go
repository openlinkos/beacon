package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
)

// TestDatabaseRoutes: a database is added, changed and listed through the API; a person gives Beacon an
// account's login, which no answer, list or audit entry ever holds; a token may not give it; who may use
// it is an access rule's to say, and run says why it cannot run (no login kept, an account no rule gives,
// a database the caller may not see).
func TestDatabaseRoutes(t *testing.T) {
	t.Parallel()
	e, c, gate := bastionSetup(t)
	people(t, e)
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{9}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(key)
	writer := e.Token(t, "writer", "status:read", "machines:write")
	runner := e.Token(t, "runner", "machines:ssh")

	for _, bad := range []string{
		`{"name":"orders","engine":"oracle","address":"db.example.com","accounts":[{"name":"ro"}]}`,
		`{"name":"orders","engine":"postgres","address":"db.example.com"}`,
		`{"name":"orders","engine":"postgres","address":"db.example.com","tls":"verify","ca":"not PEM","accounts":[{"name":"ro"}]}`,
		`{"name":"orders","engine":"postgres","address":"db.example.com","via":"nowhere","accounts":[{"name":"ro"}]}`,
	} {
		if code, out := c.do(http.MethodPost, "/api/v1/databases", writer, bad); code != 400 || out["code"] != "bad_input" {
			t.Errorf("%s: %d %v", bad, code, out)
		}
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases", writer, `{"name":"local","engine":"postgres","address":"127.0.0.1","accounts":[{"name":"ro"}]}`); code != 403 ||
		out["code"] != "machine.forbidden" {
		t.Errorf("a database on Beacon's own host: %d %v", code, out)
	}
	code, out := c.do(http.MethodPost, "/api/v1/databases", writer,
		`{"name":"orders","engine":"postgres","address":"db.example.com","via":"web","tls":"require","default_database":"orders","accounts":[{"name":"ro","note":"reads"},{"name":"rw"}]}`)
	if code != 201 || out["address"] != "db.example.com:5432" || out["via"] != "web" || out["use"] != false {
		t.Fatalf("adding: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases", writer, `{"name":"orders","engine":"postgres","address":"db.example.com","accounts":[{"name":"ro"}]}`); code != 409 ||
		out["code"] != "database.exists" {
		t.Errorf("adding twice: %d %v", code, out)
	}

	const secret = "pa55-Wd-for-orders"
	body := `{"user":"orders_ro","password":"` + secret + `"}`
	if code, out := c.do(http.MethodPut, "/api/v1/databases/orders/accounts/ro/login", writer, body); code != 403 || out["code"] != "machine.forbidden" {
		t.Errorf("a token gives Beacon a database's login: %d %v", code, out)
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{alice}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	person := browser{c: client{t, srv}, csrf: "csrf"}
	if code, out := person.do(http.MethodPut, "/api/v1/databases/orders/accounts/nobody/login", body); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a login for an account it does not have: %d %v", code, out)
	}
	code, out = person.do(http.MethodPut, "/api/v1/databases/orders/accounts/ro/login", body)
	answer, _ := json.Marshal(out)
	if code != 200 || !strings.Contains(string(answer), `"login_set":true`) || strings.Contains(string(answer), secret) || strings.Contains(string(answer), "orders_ro") {
		t.Fatalf("keeping the login: %d %s", code, answer)
	}
	if code, raw := c.raw(http.MethodGet, "/api/v1/databases/orders", writer); code != 200 || !strings.Contains(raw, `"login_set": true`) || strings.Contains(raw, secret) {
		t.Errorf("the database: %d %s", code, raw)
	}

	// the runner sees no database until a rule gives it one
	if code, out := c.do(http.MethodGet, "/api/v1/databases", runner, ""); code != 200 || len(out["databases"].([]any)) != 0 {
		t.Errorf("the runner's list without a rule: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/run", runner, `{"statement":"SELECT 1"}`); code != 404 || out["code"] != "database.not_found" {
		t.Errorf("run without a rule: %d %v", code, out)
	}
	if code, out := person.do(http.MethodPost, "/api/v1/access-rules",
		`{"name":"runner reads orders","subjects":[{"kind":"token","name":"runner"}],"databases":{"names":["orders"]},"database_accounts":["rw"]}`); code != 201 ||
		out["database_accounts"] == nil {
		t.Fatalf("a rule: %d %v", code, out)
	}
	code, out = c.do(http.MethodGet, "/api/v1/databases/orders", runner, "")
	accounts, _ := out["accounts"].([]any)
	if code != 200 || out["use"] != true || len(accounts) != 2 || accounts[0].(map[string]any)["use"] != false || accounts[1].(map[string]any)["use"] != true {
		t.Fatalf("the runner's view: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/run", runner, `{"statement":"SELECT 1","account":"ro"}`); code != 403 || out["code"] != "access.denied" {
		t.Errorf("run as an account no rule gives: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/run", runner, `{"statement":"SELECT 1"}`); code != 409 || out["code"] != "database.no_login" {
		t.Errorf("run as an account without a login: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/run", runner, `{"statement":""}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("run nothing: %d %v", code, out)
	}

	// checking a login: whoever may use the account, or whoever keeps the logins; the answer never holds it
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/accounts/ro/check", runner, ""); code != 403 || out["code"] != "access.denied" {
		t.Errorf("checking an account no rule gives: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/accounts/rw/check", runner, ""); code != 200 || out["status"] != "no_login" || out["check_id"] == "" {
		t.Errorf("checking an account without a login: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/accounts/nobody/check", writer, ""); code != 400 || out["code"] != "bad_input" {
		t.Errorf("checking an account it does not have: %d %v", code, out)
	}
	if code, raw := c.raw(http.MethodPost, "/api/v1/databases/orders/accounts/ro/check", writer); code != 200 || !strings.Contains(raw, `"status": "unreachable"`) ||
		!strings.Contains(raw, `"via": "web"`) || strings.Contains(raw, secret) || strings.Contains(raw, "orders_ro") {
		t.Errorf("checking through a machine that is not there: %d %s", code, raw)
	}
	reader := e.Token(t, "reader", "status:read")
	if code, out := c.do(http.MethodPost, "/api/v1/databases/orders/accounts/ro/check", reader, ""); code != 403 || out["code"] != "auth.scope" {
		t.Errorf("checking without machines:ssh or machines:write: %d %v", code, out)
	}

	// a change of route forgets the login
	code, out = c.do(http.MethodPatch, "/api/v1/databases/orders", writer, `{"address":"db2.example.com:5433","if_version":1}`)
	if answer, _ := json.Marshal(out); code != 200 || strings.Contains(string(answer), `"login_set":true`) {
		t.Fatalf("moving it: %d %s", code, answer)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/databases/orders", writer, `{"note":"x","if_version":1}`); code != 409 || out["code"] != "database.changed" {
		t.Errorf("a stale version: %d %v", code, out)
	}
	if code, _ := c.do(http.MethodDelete, "/api/v1/databases/orders", writer, ""); code != 204 {
		t.Errorf("removing: %d", code)
	}
	var set bool
	for _, en := range e.Store.AuditLog(100) {
		set = set || en.Action == "database_login_set" && en.Actor == "alice"
		if strings.Contains(en.Detail, secret) {
			t.Errorf("the audit log holds the password: %+v", en)
		}
	}
	if !set {
		t.Error("the audit log does not say the login was kept")
	}
}
