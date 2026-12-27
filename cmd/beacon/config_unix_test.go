//go:build !windows

package main

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// A setting changed by the command line while Beacon still starts reaches all it is for: the token of the rule engine
// rotated as soon as the socket is there is the one its alerts need, and the old one is not.
func TestARotationDuringTheStartHolds(t *testing.T) {
	for try := 1; !rotatedDuringTheStart(t); try++ {
		if try == 20 {
			t.Fatal("no start left the rotation alone")
		}
	}
}

// rotatedDuringTheStart is false when the settings Beacon reads again as it starts were read before the rotation and
// put back after it (config.Manager.Reload), which leaves nothing to see here.
func rotatedDuringTheStart(t *testing.T) bool {
	h := newHost(t)
	token := func(args ...string) string {
		_, out, _ := h.cli(append([]string{"config", "rules-token"}, args...)...)
		return strings.TrimSpace(out)
	}
	var old, now string
	rotated := make(chan struct{})
	h.then = func(flag string) {
		if flag != "socket" {
			return
		}
		time.Sleep(50 * time.Millisecond) // mostly enough for that reading
		old = token()
		go func() { now = token("-rotate"); close(rotated) }()
		for end := time.Now().Add(5 * time.Second); token() == old && time.Now().Before(end); { // until it is stored
			time.Sleep(time.Millisecond)
		}
	}
	h.start()
	defer h.stop()
	<-rotated
	if token() == old {
		return false
	}
	for _, tc := range []struct {
		what, token string
		want        int
	}{{"the new token", now, http.StatusOK}, {"the old token", old, http.StatusUnauthorized}} {
		req, _ := http.NewRequest(http.MethodPost, h.url()+"/api/v2/alerts", strings.NewReader("[]"))
		req.Header.Set("Authorization", "Bearer "+tc.token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: %d, not %d", tc.what, resp.StatusCode, tc.want)
		}
	}
	return true
}
