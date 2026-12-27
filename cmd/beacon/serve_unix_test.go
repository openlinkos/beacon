//go:build !windows

package main

import (
	"bytes"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// listeners are the addresses of the service a test runs, by the flag of each.
var listeners struct {
	sync.Mutex
	at   map[string]string
	then func(flag string) // the test's own, before serve goes on
}

func init() {
	opened = func(flag string, at net.Addr) {
		listeners.Lock()
		listeners.at[flag] = at.String()
		then := listeners.then
		listeners.Unlock()
		if then != nil {
			then(flag)
		}
	}
}

// host is a directory of this machine with a Beacon to run in it: beacon serve and the other commands, which reach
// it through its admin socket. Its metrics store is one that nobody runs, unless the test names another.
type host struct {
	t    *testing.T
	dir  string // the test's own
	data string // the service's, dir/data
	logs syncBuffer
	then func(flag string) // called as each listener opens, before the service goes on starting
	done chan int          // what the service ended with, one value
}

// newHost gives one host to a test, which sets what else its environment says after it. The service ends on the
// process's own SIGTERM, so no two may run at once.
func newHost(t *testing.T) *host {
	t.Helper()
	hold := make(chan os.Signal, 16) // the signal ends the service, never the test's process
	signal.Notify(hold, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(hold) })
	dir, err := os.MkdirTemp("", "beacon") // short: the admin socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	h := &host{t: t, dir: dir, data: filepath.Join(dir, "data")}
	t.Setenv("BEACON_DATA_DIR", h.data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1") // nothing listens there
	return h
}

// start runs beacon serve with its console and API on a port of the system's choice, the gateway's own port and SSH
// off unless args say otherwise, and returns once it answers. It is stopped when the test ends, if not before.
func (h *host) start(args ...string) {
	h.t.Helper()
	listeners.Lock()
	listeners.at, listeners.then = map[string]string{}, h.then
	listeners.Unlock()
	done := make(chan int, 1)
	h.done = done
	go func() {
		done <- run(append([]string{"serve", "-data-dir", h.data, "-listen", "127.0.0.1:0", "-gateway-listen", "off", "-ssh-listen", "off"}, args...), &h.logs, &h.logs)
	}()
	h.t.Cleanup(func() {
		if h.done == done {
			h.stop()
		}
	})
	h.wait("the service answers", func() bool {
		at := h.at("listen")
		if at == "" {
			return false
		}
		resp, err := http.Get("http://" + at + "/livez")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

// stop ends the service as systemd and Docker do, and holds it to a clean end.
func (h *host) stop() {
	h.t.Helper()
	done := h.done
	h.done = nil
	if len(done) == 0 {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}
	select {
	case code := <-done:
		if code != 0 {
			h.t.Errorf("serve ended with %d:\n%s", code, h.logs.String())
		}
	case <-time.After(time.Minute):
		h.t.Fatalf("serve did not stop on SIGTERM:\n%s", h.logs.String())
	}
}

// wait returns once ok says so; the test fails when the service ends first, or a minute passes.
func (h *host) wait(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(20 * time.Millisecond) {
		if len(h.done) != 0 {
			h.t.Fatalf("waiting until %s: the service ended:\n%s", what, h.logs.String())
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("waiting until %s: not within a minute:\n%s", what, h.logs.String())
		}
	}
}

// at is the address of the listener a flag of serve asked for, "" before it is open.
func (h *host) at(flag string) string {
	listeners.Lock()
	defer listeners.Unlock()
	return listeners.at[flag]
}

func (h *host) url() string { return "http://" + h.at("listen") }

// cli runs another command of the program on the host.
func (h *host) cli(args ...string) (code int, out, errs string) {
	var o, e bytes.Buffer
	code = run(args, &o, &e)
	return code, o.String(), e.String()
}

// ok runs a command that must succeed, and returns what it said on each output.
func (h *host) ok(args ...string) (out, errs string) {
	h.t.Helper()
	code, out, errs := h.cli(args...)
	if code != 0 {
		h.t.Fatalf("beacon %s: %d %s %s", strings.Join(args, " "), code, out, errs)
	}
	return strings.TrimSpace(out), errs
}

// put writes a file under the test's directory, and returns its path.
func (h *host) put(name, text string) string {
	h.t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		h.t.Fatal(err)
	}
	return path
}
