//go:build !windows

package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAccessCommands: machine groups, a machine's assets and access rules from the host.
func TestAccessCommands(t *testing.T) {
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
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1")

	// a machine's sshd that answers the host key question
	sshd, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sshd.Close() })
	hostKey := testutil.Signer(t)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(hostKey)
	go func() {
		for {
			nc, err := sshd.Accept()
			if err != nil {
				return
			}
			go func() { _, _, _, _ = ssh.NewServerConn(nc, cfg); _ = nc.Close() }()
		}
	}()

	var logs syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"serve", "-data-dir", data, "-listen", addr, "-gateway-listen", "off", "-ssh-listen", "127.0.0.1:0"}, &logs, &logs)
	}()
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if code, _, _ := cli("access", "list"); code == 0 {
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

	if code, out, errs := cli("access", "list"); code != 0 || !strings.Contains(out, "everyone-machines") {
		t.Fatalf("access list: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("machine", "group", "add", "Production"); code != 0 || !strings.Contains(out, "production") {
		t.Fatalf("group add: %d %s %s", code, out, errs)
	}
	code, out, errs := cli("machine", "add", "web-1", sshd.Addr().String(), "-accounts", "deploy:deploys", "-labels", "env=prod", "-groups", "production")
	if code != 0 || !strings.Contains(out, "as beacon,deploy") || !strings.Contains(out, "Match User beacon,deploy") {
		t.Fatalf("machine add: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("machine", "set", "web-1", "-labels", "env=staging"); code != 0 || !strings.Contains(out, "labels env=staging") {
		t.Errorf("machine set: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("machine", "add", "switch-1", "192.0.2.30", "-protocol", "telnet", "-groups", "production"); code != 0 ||
		!strings.Contains(out, "added the Telnet device switch-1 at 192.0.2.30:23") || !strings.Contains(out, "not encrypted") {
		t.Errorf("machine add -protocol telnet: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("machine", "list"); code != 0 || !strings.Contains(out, "192.0.2.30:23 (telnet)") || !strings.Contains(out, "none (Telnet)") {
		t.Errorf("machine list: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("access", "add", "-name", "deployers", "-subjects", "everyone", "-machines", "group:production", "-accounts", "deploy",
		"-actions", "exec"); code != 0 || !strings.Contains(out, "access rule ar-") {
		t.Errorf("access add: %d %s %s", code, out, errs)
	}
	if code, _, _ := cli("access", "commands", "list"); code != 2 {
		t.Errorf("access commands, which went with command rules: %d", code)
	}
	if code, out, errs := cli("access", "disable", "everyone-machines"); code != 0 || !strings.Contains(out, "disabled") {
		t.Errorf("access disable: %d %s %s", code, out, errs)
	}
	if code, out, _ := cli("access", "list"); code != 0 || !strings.Contains(out, "disabled") {
		t.Errorf("after disabling: %s", out)
	}
	if code, out, errs := cli("machine", "who", "web-1"); code != 0 || !strings.Contains(out, "WHO") {
		t.Errorf("machine who: %d %s %s", code, out, errs)
	}
	if code, _, errs := cli("ssh", "terminate", "20261130-120000-abcdef-1", "-reason", "x"); code == 0 || !strings.Contains(errs, "no such session") {
		t.Errorf("terminating a session that does not exist: %d %s", code, errs)
	}

	// a cluster, whose credential the running service lists with the vault: clusters are places of its links
	if code, out, errs := cli("kube", "add", "shop", "-server", "https://k8s.example.com", "-token", "typed"); code != 0 || !strings.Contains(out, "cluster shop added") {
		t.Fatalf("kube add: %d %s %s", code, out, errs)
	}
	code, out, errs = cli("token", "create", "keeper", "-scopes", "machines:write", "-machines", "all")
	if code != 0 {
		t.Fatalf("token create: %d %s", code, errs)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/vault/credentials", nil)
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(out))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(kept), `"kind": "cluster"`) || !strings.Contains(string(kept), `"place": "shop"`) {
		t.Errorf("the credentials Beacon keeps: %d %s", resp.StatusCode, kept)
	}

	// databases Beacon keeps the logins of: one on this host's own address, which only beacon on the host adds
	if code, out, errs := cli("database", "add", "orders", "-engine", "postgres", "-address", "127.0.0.1", "-accounts", "ro:reads,rw",
		"-groups", "production", "-default-database", "orders"); code != 0 || !strings.Contains(out, "added database orders (postgres at 127.0.0.1:5432, TLS off) with the accounts ro, rw") ||
		!strings.Contains(out, "beacon database login orders -account ro") {
		t.Fatalf("database add: %d %s %s", code, out, errs)
	}
	if code, _, errs := cli("database", "add", "orders"); code != 2 || !strings.Contains(errs, "database add NAME -engine") {
		t.Errorf("database add without its engine: %d %s", code, errs)
	}
	if code, out, errs := cli("database", "set", "orders", "-note", "orders, primary", "-labels", "env=prod"); code != 0 || !strings.Contains(out, "labels env=prod") ||
		strings.Contains(out, "forgets the logins") {
		t.Errorf("database set: %d %s %s", code, out, errs)
	}
	const secret = "pa55-Wd-for-orders"
	pw := filepath.Join(d, "password")
	if err := os.WriteFile(pw, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := cli("database", "login", "orders", "-user", "orders_ro", "-password-file", pw); code != 1 || !strings.Contains(errs, "name one with -account") {
		t.Errorf("a login without the account, on a database of two: %d %s", code, errs)
	}
	if code, out, errs := cli("database", "login", "orders", "-account", "ro", "-user", "orders_ro", "-password-file", pw); code != 0 ||
		!strings.Contains(out, "Beacon keeps the login for account ro of database orders") || strings.Contains(out+errs, secret) {
		t.Errorf("database login: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("database", "list"); code != 0 || !strings.Contains(out, "ro (login kept), rw (no login)") || strings.Contains(out, secret) ||
		strings.Contains(out, "orders_ro") {
		t.Errorf("database list: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("access", "add", "-name", "readers", "-subjects", "everyone", "-databases", "orders", "-database-accounts", "ro"); code != 0 ||
		!strings.Contains(out, "databases orders as ro") {
		t.Errorf("access add -databases: %d %s %s", code, out, errs)
	}
	if code, out, _ := cli("access", "list"); code != 0 || !strings.Contains(out, "orders as ro") {
		t.Errorf("access list with a database: %s", out)
	}
	if code, out, errs := cli("database", "set", "orders", "-address", "127.0.0.1:6432"); code != 0 || !strings.Contains(out, "ro (no login)") ||
		!strings.Contains(out, "forgets the logins") {
		t.Errorf("a new address forgets the logins: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("database", "login", "orders", "-account", "rw", "-clear"); code != 0 || !strings.Contains(out, "no login for account rw") {
		t.Errorf("database login -clear: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("database", "remove", "orders"); code != 0 || !strings.Contains(out, "database orders removed") {
		t.Errorf("database remove: %d %s %s", code, out, errs)
	}
	if code, _, errs := cli("database", "remove", "orders"); code != 1 || !strings.Contains(errs, "no such database") {
		t.Errorf("removing it twice: %d %s", code, errs)
	}
}
