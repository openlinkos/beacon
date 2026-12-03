package api

import (
	"net/http"
	"strings"
	"testing"
)

// TestTelnetMachineRoutes: a Telnet device is added with protocol telnet (port 23 by default, no setup),
// every view says its protocol, and the tools refuse it with machine.telnet; its protocol is no setting
// to patch, and a protocol of neither kind is bad input.
func TestTelnetMachineRoutes(t *testing.T) {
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
	if code, out := c.do(http.MethodPost, "/api/v1/machines/switch-1/run", runner, `{"command":"show version"}`); code != 409 || out["code"] != "machine.telnet" ||
		!strings.Contains(out["error"].(string), "Telnet device") {
		t.Fatalf("run on a Telnet device: %d %v", code, out)
	}
	if code, out := c.do(http.MethodGet, "/api/v1/machines/switch-1/files/text?path=/etc/motd", runner, ""); code != 409 || out["code"] != "machine.telnet" {
		t.Fatalf("read a file on a Telnet device: %d %v", code, out)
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
