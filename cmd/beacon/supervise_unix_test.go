//go:build !windows

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/notify"
)

// supervising sets the agent's activity callback, tries it, disables and enables the agent, and waits for
// the running service to tell of both.
func supervising(t *testing.T, cli func(...string) (int, string, string), agent string) {
	t.Helper()
	got := make(chan string, 16)
	secret := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s := <-secret
		secret <- s
		if r.Header.Get("X-Beacon-Signature") != notify.SignWebhook(s, body) {
			t.Error("a call with another signature")
		}
		got <- string(body)
	}))
	defer srv.Close()
	code, out, errOut := cli("agent", "callback", agent, "-url", srv.URL, "-kinds", "agent")
	if code != 0 || len(strings.TrimSpace(out)) < 40 || !strings.Contains(errOut, "shown only now") {
		t.Fatalf("agent callback: %d %s %s", code, out, errOut)
	}
	secret <- strings.TrimSpace(out)
	if code, out, errOut := cli("agent", "callback", agent, "-test"); code != 0 || !strings.HasPrefix(out, "ok, 200") || !strings.Contains(<-got, `"event":"test"`) {
		t.Fatalf("trying it: %d %s %s", code, out, errOut)
	}
	if code, out, errOut := cli("agent", "disable", agent); code != 0 || !strings.Contains(out, "is disabled") {
		t.Fatalf("agent disable: %d %s %s", code, out, errOut)
	}
	if _, out, _ := cli("agent", "list"); !strings.Contains(out, "disabled") {
		t.Errorf("agent list after it: %s", out)
	}
	if code, out, errOut := cli("agent", "enable", agent); code != 0 || !strings.Contains(out, "is enabled") {
		t.Fatalf("agent enable: %d %s %s", code, out, errOut)
	}
	for state, says := range map[string]string{"on": "the names of what", "off": "only what it was given"} {
		if code, out, errOut := cli("agent", "directory", agent, state); code != 0 || !strings.Contains(out, says) {
			t.Errorf("agent directory %s: %d %s %s", state, code, out, errOut)
		}
	}
	if code, _, errOut := cli("agent", "directory", agent, "yes"); code != 2 || !strings.Contains(errOut, "on|off") {
		t.Errorf("agent directory yes: %d %s", code, errOut)
	}
	told := ""
	for end := time.After(30 * time.Second); !strings.Contains(told, "agent_disable") || !strings.Contains(told, "agent_enable"); {
		select {
		case body := <-got:
			told += body
		case <-end:
			t.Fatalf("it was not told that it was disabled and enabled: %s", told)
		}
	}
	short := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(short, []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := cli("agent", "callback", agent, "-url", srv.URL, "-secret-file", short); code != 1 || !strings.Contains(errOut, "24") {
		t.Errorf("a short secret: %d %s", code, errOut)
	}
	for _, args := range [][]string{{agent}, {agent, "-test", "-remove"}, {agent, "-url", srv.URL, "-test"}, {agent, "-remove", "-kinds", "file"}} {
		if code, _, _ := cli(append([]string{"agent", "callback"}, args...)...); code != 2 {
			t.Errorf("agent callback %v: %d", args, code)
		}
	}
	if code, out, errOut := cli("agent", "callback", agent, "-remove"); code != 0 || !strings.Contains(out, "no activity callback") {
		t.Errorf("taking it away: %d %s %s", code, out, errOut)
	}
}

// The help names every kind of activity there is: it is a plain text, which the docs read.
func TestCallbackHelpNamesTheKinds(t *testing.T) {
	var out, help bytes.Buffer
	agentCallback([]string{"-h"}, &out, &help)
	if want := strings.Join(bridge.ActivityKinds, ", "); !strings.Contains(help.String(), want) {
		t.Fatalf("the help does not name the kinds %s:\n%s", want, help.String())
	}
}
