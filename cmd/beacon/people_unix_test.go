//go:build !windows

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPeopleCommands(t *testing.T) {
	hold := make(chan os.Signal, 16)
	signal.Notify(hold, syscall.SIGTERM)
	defer signal.Stop(hold)

	d := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	data := filepath.Join(d, "data")
	t.Setenv("BEACON_DATA_DIR", data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_PUBLIC_URL", "https://status.example.com")
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1")

	var logs syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run([]string{
			"serve",
			"-data-dir", data,
			"-listen", addr,
			"-gateway-listen", "off",
			"-ssh-listen", "127.0.0.1:0",
		}, &logs, &logs)
	}()
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	// The admin socket may answer before the HTTP listener opens: wait for both.
	listening := func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if code, _, _ := cli("user", "list"); code == 0 && listening() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service did not answer on its socket:\n%s", logs.String())
		}
	}
	defer func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("serve did not stop on SIGTERM")
		}
	}()

	if !strings.Contains(logs.String(), "https://status.example.com/workspace/setup?code=") {
		t.Fatalf("no setup link in the log:\n%s", logs.String())
	}
	code, out, errOut := cli("setup")
	if code != 0 || !strings.HasPrefix(out, "https://status.example.com/workspace/setup?code=") || strings.Count(out, "\n") != 1 {
		t.Fatalf("setup: %d %s", code, out)
	}
	if !strings.Contains(errOut, "Agents › Connect agent") || !strings.Contains(errOut, "beacon agent add claude-code -owner USERNAME -machines all") {
		t.Errorf("setup does not say how to connect an agent: %s", errOut)
	}
	link, _ := url.Parse(strings.TrimSpace(out))

	if page, _ := fetch(t, "http://"+addr+"/api/v1/links/"+url.PathEscape(link.Query().Get("code")), ""); !strings.Contains(page, `"kind": "setup"`) {
		t.Fatalf("the setup link: %s", page)
	}
	if _, set := fetch(t, "http://"+addr+"/api/v1/links/"+url.PathEscape(link.Query().Get("code")),
		`{"username": "alice", "password": "correct horse battery"}`); !strings.Contains(set, "__Host-beacon-console=") {
		t.Fatalf("setup did not sign alice in: %q", set)
	}
	if code, _, errOut := cli("setup"); code != 1 || !strings.Contains(errOut, "accounts already") {
		t.Errorf("setup again: %d %s", code, errOut)
	}

	code, out, errOut = cli("user", "invite", "-role", "oncall", "-note", "bob")
	if code != 0 || !strings.HasPrefix(out, "https://status.example.com/workspace/join?code=") || !strings.Contains(errOut, "works once") {
		t.Errorf("invite: %d %s %s", code, out, errOut)
	}
	if code, out, _ := cli("user", "list"); code != 0 || !strings.Contains(out, "alice") || !strings.Contains(out, "owner") || !strings.Contains(out, "1 invitations not yet used") {
		t.Errorf("user list: %d %s", code, out)
	}
	if code, _, errOut := cli("user", "role", "alice", "viewer"); code != 1 || !strings.Contains(errOut, "without an owner") {
		t.Errorf("demoting the last owner: %d %s", code, errOut)
	}
	if code, out, errOut := cli("user", "reset", "alice"); code != 0 || !strings.HasPrefix(out, "https://status.example.com/workspace/reset?code=") ||
		!strings.Contains(errOut, "\nIt also removes their SSH keys, passkeys and security keys.\n") {
		t.Errorf("reset: %d %s %s", code, out, errOut)
	}
	if code, _, errOut := cli("user", "two-factor-reset", "alice"); code != 1 || !strings.Contains(errOut, "not set up") {
		t.Errorf("resetting a second factor alice does not have: %d %s", code, errOut)
	}
	if code, _, errOut := cli("user", "two-factor-reset", "nobody"); code != 1 || !strings.Contains(errOut, "no account") {
		t.Errorf("resetting nobody's second factor: %d %s", code, errOut)
	}

	code, out, errOut = cli("agent", "add", "ci-bot", "-owner", "alice", "-preset", "oncall", "-machines", "edge-1", "-expires", "90d")
	secret := strings.TrimSpace(out)
	if code != 0 || !strings.HasPrefix(secret, "lbt_") || strings.Count(out, "\n") != 1 ||
		!strings.Contains(errOut, "claude mcp add --transport http --scope user beacon https://status.example.com/mcp --header") ||
		!strings.Contains(errOut, "codex mcp add beacon --url https://status.example.com/mcp --bearer-token-env-var BEACON_TOKEN") {
		t.Fatalf("agent add: %d %q %s", code, out, errOut)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/token", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b), `"actor": "alice / ci-bot"`) {
		t.Errorf("whoami: %d %s", res.StatusCode, b)
	}
	// What agent add says the agent may do is what its token may do, the vault's scope with it; an agent
	// that reaches no machine has no machines:ssh.
	sameScopes := func(secret, errOut string) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/token", nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var token struct {
			Scopes []string `json:"scopes"`
		}
		_ = json.NewDecoder(res.Body).Decode(&token)
		_ = res.Body.Close()
		said := regexp.MustCompile(`may do ([a-z:,]+)\)`).FindStringSubmatch(errOut)
		if len(said) != 2 || said[1] != strings.Join(token.Scopes, ",") || !slices.Contains(token.Scopes, "secrets:use") {
			t.Errorf("agent add said %q; the token may do %v", said, token.Scopes)
		}
	}
	sameScopes(secret, errOut)
	if !strings.Contains(errOut, "https://status.example.com/mcp\nAuthorization: Bearer "+secret) || !strings.Contains(errOut, "~/.cursor/mcp.json") || strings.Contains(errOut, "cannot reach") {
		t.Errorf("what connects another client: %s", errOut)
	}
	code, out, errOut = cli("agent", "add", "docs-bot", "-owner", "alice", "-role", "oncall", "-expires", "90d")
	if code != 0 || strings.Contains(errOut, "machines:ssh") || !strings.Contains(errOut, "beacon agent machines docs-bot all") {
		t.Fatalf("an agent without machines: %d %s", code, errOut)
	}
	sameScopes(strings.TrimSpace(out), errOut)
	if code, out, _ := cli("agent", "list"); code != 0 || !strings.Contains(out, "ci-bot") || !strings.Contains(out, "edge-1") || !regexp.MustCompile(`docs-bot +alice +oncall`).MatchString(out) {
		t.Errorf("agent list: %d %s", code, out)
	}
	supervising(t, cli, "docs-bot")

	if code, _, errOut := cli("token", "create", "old-bot", "-scopes", "status:read,sessions:read", "-expires", "30d"); code != 0 {
		t.Fatalf("token create: %d %s", code, errOut)
	}
	if code, out, _ := cli("token", "claim", "old-bot", "-owner", "alice"); code != 0 || !strings.Contains(out, "alice / old-bot") || !strings.Contains(out, "readonly") {
		t.Errorf("token claim: %d %s", code, out)
	}
	if code, out, _ := cli("agent", "remove", "ci-bot"); code != 0 || !strings.Contains(out, "removed") {
		t.Errorf("agent remove: %d %s", code, out)
	}
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Errorf("a removed agent's token: %v %v", res, err)
	} else {
		_ = res.Body.Close()
	}
	if code, out, _ := cli("user", "disable", "alice"); code != 1 || out != "" {
		t.Errorf("disabling the last owner: %d %s", code, out)
	}
}

func fetch(t *testing.T, u, body string) (string, string) {
	t.Helper()
	method, reader := http.MethodGet, io.Reader(nil)
	if body != "" {
		method, reader = http.MethodPost, strings.NewReader(body)
	}
	req, err := http.NewRequest(method, u, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	var set []string
	for _, c := range res.Cookies() {
		set = append(set, c.Name+"="+c.Value)
	}
	return string(b), strings.Join(set, "; ")
}
