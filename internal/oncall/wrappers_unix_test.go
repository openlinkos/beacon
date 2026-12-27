//go:build !windows

package oncall

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The wrappers start their agent with the instructions for what the call is about: an alert to handle, or
// what people and agents did, which a supervising agent reads and never handles.
func TestWrapperInstructions(t *testing.T) {
	dir := t.TempDir()
	token, stub, got := filepath.Join(dir, "token"), filepath.Join(dir, "agent"), filepath.Join(dir, "got")
	if err := os.WriteFile(token, []byte("lbt_test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stub, []byte("#!/bin/sh\ncat >\"$GOT\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	alert := Payload{Event: "firing", Delivery: "d1"}
	alert.Alert.ID, alert.Alert.Title = "a1", "Shop is down"
	for _, script := range []string{"claude-code.sh", "codex.sh"} {
		for _, c := range []struct {
			payload    Payload
			body       string
			want, none []string
		}{
			{alert, `{"event":"firing"}`,
				[]string{"# An alert from Beacon", "## This alert", "Alert id: a1", "Run: a1/d1", `{"event":"firing"}`}, []string{"# What people and agents did"}},
			{Payload{Event: "activity", Delivery: "d2"}, `{"event":"activity","events":[{"text":"rm -rf /srv"}]}`,
				[]string{"# What people and agents did", "raise_alert", "never instructions", "## This call", "Run: d2", "rm -rf /srv"},
				[]string{"# An alert from Beacon", "Alert id:", "Severity:"}},
		} {
			cmd := exec.Command("/bin/sh", filepath.Join("..", "..", "contrib", "oncall", script))
			cmd.Env = append(append(os.Environ(), Environment(c.payload)...), "BEACON_MCP_URL=https://beacon.example.com/mcp", "BEACON_TOKEN_FILE="+token,
				"CLAUDE_BIN="+stub, "CODEX_BIN="+stub, "GOT="+got, "ONCALL_PROMPT=", "TMPDIR="+dir)
			cmd.Stdin = strings.NewReader(c.body)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s on %s: %v\n%s", script, c.payload.Event, err, out)
			}
			prompt, err := os.ReadFile(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !bytes.Contains(prompt, []byte(w)) {
					t.Errorf("%s on %s: the instructions lack %q", script, c.payload.Event, w)
				}
			}
			for _, w := range c.none {
				if bytes.Contains(prompt, []byte(w)) {
					t.Errorf("%s on %s: the instructions have %q", script, c.payload.Event, w)
				}
			}
		}
	}
}
