//go:build !windows

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// TestAccessCommands: machine groups, a machine's assets, access rules and command rules from the host.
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
	hostKey := testSigner(t)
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
	if code, out, errs := cli("access", "commands", "add", "-name", "no reboot", "-pattern", "^reboot"); code != 0 || !strings.Contains(out, "command rule cr-") {
		t.Errorf("command rule: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("access", "commands", "list"); code != 0 || !strings.Contains(out, "no reboot") {
		t.Errorf("command rules: %d %s %s", code, out, errs)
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
}

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
