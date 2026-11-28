//go:build !windows

package main

import (
	"bytes"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestServeAndConfigCommands starts Beacon with zero configuration files, verifies
// auto-generated SSH keys, rules token and default modules, and exercises config import/export/revert.
func TestServeAndConfigCommands(t *testing.T) {
	hold := make(chan os.Signal, 16)
	signal.Notify(hold, syscall.SIGTERM)
	defer signal.Stop(hold)

	d := t.TempDir()
	put := func(path, body string) {
		t.Helper()
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data := filepath.Join(d, "data")
	t.Setenv("BEACON_DATA_DIR", data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1")

	var logs syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run([]string{
			"serve",
			"-data-dir", data,
			"-listen", "127.0.0.1:0",
			"-gateway-listen", "127.0.0.1:0",
			"-ssh-listen", "127.0.0.1:0",
		}, &logs, &logs)
	}()
	cli := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String() + errb.String()
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if code, _ := cli("config", "history"); code == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service did not answer on its socket:\n%s", logs.String())
		}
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

	exp := filepath.Join(d, "export")
	if code, out := cli("config", "export", exp); code != 0 || !strings.Contains(out, "exported version 1") {
		t.Fatalf("export: %d %s", code, out)
	}
	if code, out := cli("config", "import", exp, "-dry-run"); code != 0 || !strings.Contains(out, "nothing to change") {
		t.Errorf("an export imports to nothing new: %d %s", code, out)
	}
	put(filepath.Join(exp, "catalog", "locations.yaml"), "locations:\n  - {id: edge-1, name: United States - Los Angeles, region: overseas}\n")
	put(filepath.Join(exp, "targets", "overseas-nodes.yaml"), "- targets: ['203.0.113.2:443']\n  labels: {module: http_head, service: node}\n")
	if code, out := cli("config", "import", exp, "-dry-run"); code != 0 || !strings.Contains(out, "would change 2 items") {
		t.Errorf("dry run: %d %s", code, out)
	}
	if code, out := cli("config", "import", exp, "-note", "more nodes"); code != 0 || !strings.Contains(out, "version 2: import of 2 items") {
		t.Fatalf("import: %d %s", code, out)
	}
	put(filepath.Join(exp, "catalog", "locations.yaml"), "locations: [{id: edge-1, name: x, region: earth}]\n")
	if code, out := cli("config", "import", exp); code != 1 || !strings.Contains(out, "region must be overseas or mainland") {
		t.Errorf("an import that fails its checks: %d %s", code, out)
	}
	if code, out := cli("config", "revert", "2", "-note", "not yet"); code != 0 || !strings.Contains(out, "version 3: revert of 2 items") {
		t.Errorf("revert: %d %s", code, out)
	}

	_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("serve ended with %d:\n%s", code, logs.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop on SIGTERM")
	}
}
