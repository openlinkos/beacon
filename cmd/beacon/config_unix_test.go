//go:build !windows

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestServeAndConfigCommands starts Beacon with zero configuration files, verifies
// auto-generated SSH keys, rules token and default modules, and exercises config import/export/revert.
func TestServeAndConfigCommands(t *testing.T) {
	h := newHost(t)
	h.start("-gateway-listen", "127.0.0.1:0", "-ssh-listen", "127.0.0.1:0")
	cli := func(args ...string) (int, string) {
		code, out, errs := h.cli(args...)
		return code, out + errs
	}

	// Rules token and SSH CA are available immediately without local secret files.
	code, tokOut := cli("config", "rules-token")
	if code != 0 || len(strings.TrimSpace(tokOut)) < 48 {
		t.Fatalf("rules-token: %d %q", code, tokOut)
	}
	code, rotatedOut := cli("config", "rules-token", "-rotate")
	if code != 0 || strings.TrimSpace(rotatedOut) == strings.TrimSpace(tokOut) {
		t.Fatalf("rules-token rotate: %d %q", code, rotatedOut)
	}
	if code, caOut := cli("machine", "ca"); code != 0 || !strings.Contains(caOut, "ssh-ed25519 ") {
		t.Fatalf("machine ca should be auto-generated: %d %s", code, caOut)
	}

	exp := filepath.Join(h.dir, "export")
	if code, out := cli("config", "export", exp); code != 0 || !strings.Contains(out, "exported version 0") {
		t.Fatalf("export: %d %s", code, out)
	}
	h.put("export/catalog/locations.yaml", "locations:\n  - {id: edge-1, name: United States - Los Angeles, region: overseas}\n")
	h.put("export/targets/overseas-nodes.yaml", "- targets: ['203.0.113.2:443']\n  labels: {module: http_head, service: node}\n")
	if code, out := cli("config", "import", exp, "-dry-run"); code != 0 || !strings.Contains(out, "would change 2 items") {
		t.Errorf("dry run: %d %s", code, out)
	}
	if code, out := cli("config", "import", exp, "-note", "more nodes"); code != 0 || !strings.Contains(out, "version 1: import of 2 items") {
		t.Fatalf("import: %d %s", code, out)
	}
	h.put("export/catalog/locations.yaml", "locations: [{id: edge-1, name: x, region: earth}]\n")
	if code, out := cli("config", "import", exp); code != 1 || !strings.Contains(out, "region must be overseas or mainland") {
		t.Errorf("an import that fails its checks: %d %s", code, out)
	}
	if code, out := cli("config", "revert", "1", "-note", "not yet"); code != 0 || !strings.Contains(out, "version 2: revert of 2 items") {
		t.Errorf("revert: %d %s", code, out)
	}

	h.stop()
}
