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

// TestTelnetMachineRoutes: a Telnet device is added with protocol telnet (port 23 by default, no setup),
// every view says its protocol, the file tools refuse it with machine.telnet, and run takes neither a
// working directory nor standard input there; its protocol is no setting to patch, and a protocol of
// neither kind is bad input.
func TestTelnetMachineRoutes(t *testing.T) {
	t.Parallel()
	e, c, _ := lockSetup(t)
	writer := e.Token(t, "writer", "status:read", "machines:write")
	runner := e.Token(t, "runner", "machines:ssh")

	code, out := c.do(http.MethodPost, "/api/v1/machines", writer, `{"name":"switch-1","address":"192.0.2.20","protocol":"telnet","note":"core switch"}`)
	m, _ := out["machine"].(map[string]any)
	if code != 201 || m["protocol"] != "telnet" || m["address"] != "192.0.2.20:23" || m["host_key_fingerprint"] != "" || out["setup"] != nil {
		t.Fatalf("adding a Telnet device: %d %v", code, out)
	}
	code, out = c.do(http.MethodGet, "/api/v1/machines", writer, "")
	list, _ := out["machines"].([]any)
	protocols := map[string]any{}
	for _, x := range list {
		v := x.(map[string]any)
		protocols[v["name"].(string)] = v["protocol"]
	}
	if code != 200 || protocols["switch-1"] != "telnet" || protocols["edge-1"] != "ssh" {
		t.Fatalf("the list: %d %v", code, protocols)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/machines/switch-1/run", runner, `{"command":"show version","cwd":"/tmp"}`); code != 400 || out["code"] != "bad_input" ||
		!strings.Contains(out["error"].(string), "Telnet device") {
		t.Fatalf("run on a Telnet device with a working directory: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/machines/switch-1/files/text?path=/etc/motd", runner, ""); code != 409 || out["code"] != "machine.telnet" {
		t.Fatalf("read a file on a Telnet device: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/machines/switch-1/users", runner, ""); code != 409 || out["code"] != "machine.telnet" {
		t.Fatalf("read the users of a Telnet device: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/machines/switch-1", writer, `{"protocol":"ssh"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("patching the protocol: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPost, "/api/v1/machines", writer, `{"name":"odd","address":"192.0.2.21","protocol":"rdp"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("a protocol of neither kind: %d %v", code, out)
	}
	if code, out := c.do(http.MethodPatch, "/api/v1/machines/edge-1", writer, `{"gateway":"switch-1"}`); code != 400 || out["code"] != "bad_input" ||
		!strings.Contains(out["error"].(string), "Telnet device") {
		t.Fatalf("a Telnet device as a gateway: %d %v", code, out)
	}
}

// TestTelnetLoginRoutes: a person who may change the device gives Beacon its login with PUT
// .../accounts/{account}/login; the answer and every later view say login_set and never the login; a
// token may not give it, nor anyone for an SSH machine; a prompt that does not compile is bad input;
// DELETE forgets it. The audit log never holds the password.
func TestTelnetLoginRoutes(t *testing.T) {
	t.Parallel()
	e, c, gate := bastionSetup(t)
	people(t, e)
	key, err := secrets.DeriveAEAD(bytes.Repeat([]byte{9}, 32), "beacon/machine-logins/v1")
	if err != nil {
		t.Fatal(err)
	}
	e.Store.SetMachineLoginKey(key)
	writer := e.Token(t, "writer", "status:read", "machines:write")
	if code, out := c.do(http.MethodPost, "/api/v1/machines", writer, `{"name":"switch-1","address":"192.0.2.20","protocol":"telnet"}`); code != 201 {
		t.Fatalf("adding a Telnet device: %d %v", code, out)
	}
	const secret = "pa55-Wd-for-switch"
	body := `{"username":"admin","password":"` + secret + `","shell_prompt":"#\\s*$"}`
	if code, out := c.do(http.MethodPut, "/api/v1/machines/switch-1/accounts/beacon/login", writer, body); code != 403 || out["code"] != "machine.forbidden" {
		t.Errorf("a token gives Beacon a device's login: %d %v", code, out)
	}
	alice, _ := e.Store.AccountPrincipal("alice")
	mux := http.NewServeMux()
	(&Server{Bridge: e.Bridge, SSH: gate, Auth: &Auth{Store: e.Store}, Log: slog.Default(), Console: testConsole{alice}}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	person := browser{c: client{t, srv}, csrf: "csrf"}
	if code, out := person.do(http.MethodPut, "/api/v1/machines/web/accounts/deploy/login", body); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a login for an SSH machine: %d %v", code, out)
	}
	if code, out := person.do(http.MethodPut, "/api/v1/machines/switch-1/accounts/beacon/login", `{"username":"admin","password":"x","shell_prompt":"("}`); code != 400 || out["code"] != "bad_input" {
		t.Errorf("a prompt that does not compile: %d %v", code, out)
	}
	code, out := person.do(http.MethodPut, "/api/v1/machines/switch-1/accounts/beacon/login", body)
	answer, _ := json.Marshal(out)
	if code != 200 || !strings.Contains(string(answer), `"login_set":true`) || !strings.Contains(string(answer), `"shell_prompt":"#\\s*$"`) ||
		strings.Contains(string(answer), secret) || strings.Contains(string(answer), "admin") {
		t.Fatalf("keeping the login: %d %s", code, answer)
	}
	if code, raw := c.raw(http.MethodGet, "/api/v1/machines/switch-1", writer); code != 200 || !strings.Contains(raw, `"login_set": true`) || strings.Contains(raw, secret) {
		t.Errorf("the device: %d %s", code, raw)
	}
	if code, raw := c.raw(http.MethodGet, "/api/v1/machines", writer); code != 200 || strings.Contains(raw, secret) {
		t.Errorf("the list: %d", code)
	}
	code, out = person.do(http.MethodDelete, "/api/v1/machines/switch-1/accounts/beacon/login", "")
	if answer, _ := json.Marshal(out); code != 200 || strings.Contains(string(answer), "login_set") {
		t.Errorf("forgetting the login: %d %s", code, answer)
	}
	var set, cleared bool
	for _, en := range e.Store.AuditLog(100) {
		set = set || en.Action == "machine_login_set" && en.Actor == "alice"
		cleared = cleared || en.Action == "machine_login_clear" && en.Actor == "alice"
		if strings.Contains(en.Detail, secret) {
			t.Errorf("the audit log holds the password: %+v", en)
		}
	}
	if !set || !cleared {
		t.Errorf("the audit log: set %v, cleared %v", set, cleared)
	}
}
