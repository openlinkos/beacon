package mcpserver

import (
	"net/http"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestAuditorTools: an auditor agent reads the records with the tools and through call_api, and none of them
// is a way past its role: not to what its scopes leave out, not to a secret, and not to an input request,
// neither asked for more than it may do nor filled in.
func TestAuditorTools(t *testing.T) {
	t.Parallel()
	e, _, url, _ := wholeMCP(t)
	if err := e.Store.PutMachine(store.Machine{Name: "web-1", Address: "192.0.2.7:22", User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	watcher := connect(t, url+"/mcp", newAgent(t, e, "watcher", store.PresetAuditor))
	for _, path := range []string{"/api/v1/audit", "/api/v1/commands", "/api/v1/sign-ins", "/api/v1/me"} {
		if out, failed, text := callAPIWith(t, watcher, args{"method": "GET", "path": path}); failed || out.Status != http.StatusOK {
			t.Errorf("GET %s: %s", path, text)
		}
	}
	before := len(e.Store.AuditLog(1000))
	for _, in := range []args{
		{"method": "GET", "path": "/api/v1/settings"},
		{"method": "POST", "path": "/api/v1/monitors", "body": args{"name": "Shop"}},
		{"method": "POST", "path": "/api/v1/machines", "body": args{"name": "web-2", "address": "192.0.2.8"}},
		{"method": "POST", "path": "/api/v1/machines/web-1/run", "body": args{"command": "id"}},
		{"method": "PATCH", "path": "/api/v1/agents/watcher", "body": args{"preset": "owner"}},
		{"method": "POST", "path": "/api/v1/ssh/pause"},
	} {
		if out, failed, text := callAPIWith(t, watcher, in); !failed || out.Status != http.StatusForbidden || out.Code != "auth.scope" {
			t.Errorf("%v %v: %s", in["method"], in["path"], text)
		}
	}
	for _, path := range []string{"/api/v1/inputs/x/fill", "/api/v1/inputs/x/decline"} {
		if out, failed, text := callAPIWith(t, watcher, args{"method": "POST", "path": path, "body": args{"values": args{"v": "x"}}}); !failed || out.Code != "auth.person_required" {
			t.Errorf("POST %s: %s", path, text)
		}
	}
	secret := []args{{"id": "0123456789abcdef0123456789abcdef", "env": "A"}}
	for tool, in := range map[string]args{
		"run_command": {"machine": "web-1", "command": "true", "secrets": secret},
		"write_file":  {"machine": "web-1", "path": "/tmp/x", "content": "{{secret:a}}", "secrets": []args{{"id": "0123456789abcdef0123456789abcdef", "name": "a"}}},
		"use_secret":  {"id": "0123456789abcdef0123456789abcdef", "method": "GET", "path": "/"},
	} {
		if res, text := call(t, watcher, tool, in); !res.IsError || !strings.Contains(text, "scope") {
			t.Errorf("%s: %s", tool, text)
		}
	}
	if n := len(e.Store.AuditLog(1000)); n != before {
		t.Errorf("an auditor changed something: %+v", e.Store.AuditLog(n-before))
	}
}
