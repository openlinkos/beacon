package probe

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tailscale prober against a fake tailscaled local API on a Unix socket, and a fake tailscale
// command.

// fakeTailscaled answers the local API as tailscaled does: its status, and disco pings by address. nas
// answers through DERP first, then directly; relayed only ever through DERP; silent never; the probe's
// own address is local.
type fakeTailscaled struct {
	t     *testing.T
	state string
	mu    sync.Mutex
	pings map[string]int
}

func (f *fakeTailscaled) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != "local-tailscaled.sock" || r.Header.Get("Origin") != "" || r.Referer() != "" {
		http.Error(w, "invalid localapi request", http.StatusForbidden) // as tailscaled refuses a request from a browser
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/localapi/v0/status":
		_, _ = io.WriteString(w, `{"Version": "1.80.0", "BackendState": "`+f.state+`",
			"Self": {"HostName": "probe-1", "DNSName": "probe-1.tail1234.ts.net.", "TailscaleIPs": ["100.64.0.1", "fd7a:115c:a1e0::1"]},
			"Peer": {
				"nodekey:a": {"HostName": "NAS", "DNSName": "nas.tail1234.ts.net.", "TailscaleIPs": ["fd7a:115c:a1e0::2", "100.64.0.2"], "Online": true},
				"nodekey:b": {"HostName": "relayed", "DNSName": "relayed.tail1234.ts.net.", "TailscaleIPs": ["100.64.0.3"]},
				"nodekey:c": {"HostName": "silent", "DNSName": "silent.tail1234.ts.net.", "TailscaleIPs": ["100.64.0.4"]},
				"nodekey:d": {"HostName": "web", "DNSName": "web.tail1234.ts.net.", "TailscaleIPs": ["100.64.0.5"]},
				"nodekey:e": {"HostName": "web", "DNSName": "web-1.tail1234.ts.net.", "TailscaleIPs": ["100.64.0.6"]}
			}}`)
	case "/localapi/v0/ping":
		if r.Method != http.MethodPost || r.URL.Query().Get("type") != "disco" {
			f.t.Errorf("a ping the probe should not send: %s %s", r.Method, r.URL)
			http.Error(w, "want POST", http.StatusBadRequest)
			return
		}
		ip := r.URL.Query().Get("ip")
		f.mu.Lock()
		f.pings[ip]++
		n := f.pings[ip]
		f.mu.Unlock()
		var res map[string]any
		switch ip {
		case "100.64.0.1":
			res = map[string]any{"IP": ip, "Err": ip + " is local Tailscale IP", "IsLocalIP": true}
		case "100.64.0.2":
			res = map[string]any{"IP": ip, "NodeName": "nas", "LatencySeconds": 0.031, "DERPRegionID": 4, "DERPRegionCode": "fra"}
			if n > 1 {
				res = map[string]any{"IP": ip, "NodeName": "nas", "LatencySeconds": 0.004, "Endpoint": "198.51.100.7:41641"}
			}
		case "100.64.0.3":
			res = map[string]any{"IP": ip, "NodeName": "relayed", "LatencySeconds": 0.052, "DERPRegionID": 1, "DERPRegionCode": "nyc"}
		case "100.64.0.4":
			<-r.Context().Done()
			return
		case "100.64.0.9":
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Tailscale is stopped"})
			return
		default:
			res = map[string]any{"IP": ip, "Err": "no matching peer"}
		}
		_ = json.NewEncoder(w).Encode(res)
	default:
		http.NotFound(w, r)
	}
}

// tailscaleSocket serves h on a Unix socket at a path short enough for every system.
func tailscaleSocket(t *testing.T, h http.Handler) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("tailscaled's local API is a Unix socket here")
	}
	dir, err := os.MkdirTemp("", "ts")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "tailscaled.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return path
}

// noTailscaleHere keeps the test from finding a real Tailscale on the machine running it.
func noTailscaleHere(t *testing.T) {
	sockets, commands, gap := TailscaleSockets, tailscaleCommands, tailscaleGap
	TailscaleSockets, tailscaleCommands, tailscaleGap = []string{filepath.Join(t.TempDir(), "none.sock")}, []string{"beacon-no-such-tailscale"}, 50*time.Millisecond
	t.Cleanup(func() { TailscaleSockets, tailscaleCommands, tailscaleGap = sockets, commands, gap })
}

func TestTailscale(t *testing.T) {
	noTailscaleHere(t)
	fake := &fakeTailscaled{t: t, state: "Running", pings: map[string]int{}}
	sock := tailscaleSocket(t, fake)
	p := &Prober{TailscaleSocket: sock}
	m := Module{Prober: "tailscale"}
	if m.check() != nil || m.Protocol() != 7 {
		t.Fatalf("a tailscale module is of protocol 7: %d", m.Protocol())
	}

	r := runService(t, p, m, "nas")
	if !r.Success || !hasSample(r, "probe_tailscale_direct", "", 1) || r.Duration != 4*time.Millisecond ||
		!hasSample(r, "probe_tailscale_latency_seconds", "", 0.004) || fake.pings["100.64.0.2"] != 2 {
		t.Errorf("a node that answers directly at the second ping: %+v, %d pings", r, fake.pings["100.64.0.2"])
	}
	for _, name := range []string{"nas.tail1234.ts.net", "NAS.tail1234.ts.net.", "100.64.0.2"} {
		wantReason(t, name, runService(t, p, m, name), "")
	}
	r = runService(t, p, m, "relayed")
	if !r.Success || !hasSample(r, "probe_tailscale_direct", "", 0) || r.Duration != 52*time.Millisecond || fake.pings["100.64.0.3"] != tailscalePings ||
		!strings.Contains(r.Detail, "DERP(nyc)") {
		t.Errorf("a node reached only through DERP: %+v, %d pings", r, fake.pings["100.64.0.3"])
	}
	wantReason(t, "the probe's own node", runService(t, p, m, "probe-1"), "")
	wantReason(t, "a name no node has", runService(t, p, m, "printer"), ReasonDNS)
	wantReason(t, "an address no node has", runService(t, p, m, "100.64.0.77"), ReasonConnect)
	wantReason(t, "two nodes called web", runService(t, p, m, "web"), ReasonConfig)
	wantReason(t, "web-1 in full", runService(t, p, m, "web-1.tail1234.ts.net"), ReasonConnect)
	wantReason(t, "a target that is not a name", runService(t, p, m, "-x"), ReasonConfig)
	wantReason(t, "tailscaled cannot ping", runService(t, p, m, "100.64.0.9"), ReasonTailscale)
	silent := m
	silent.Timeout = Duration(300 * time.Millisecond)
	r = runService(t, p, silent, "silent")
	if r.Reason != ReasonNoReply || !strings.Contains(r.Detail, "no pong from silent") {
		t.Errorf("a node that does not answer: %+v", r)
	}

	fake.state = "Stopped"
	r = runService(t, p, m, "nas")
	if r.Reason != ReasonTailscale || !strings.Contains(r.Detail, "Stopped") {
		t.Errorf("Tailscale stopped: %+v", r)
	}

	// no Tailscale at all, one that refuses the probe, one whose socket the probe may not open
	r = runService(t, &Prober{}, m, "nas")
	if r.Reason != ReasonTailscale || !strings.Contains(r.Detail, "no Tailscale at this probe") {
		t.Errorf("no Tailscale: %+v", r)
	}
	wantReason(t, "a socket with nothing behind it", runService(t, &Prober{TailscaleSocket: sock + ".gone"}, m, "nas"), ReasonTailscale)
	refusing := tailscaleSocket(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "localapi read access denied", http.StatusForbidden)
	}))
	r = runService(t, &Prober{TailscaleSocket: refusing}, m, "nas")
	if r.Reason != ReasonTailscale || !strings.Contains(r.Detail, "refused the probe") {
		t.Errorf("a tailscaled that refuses the probe: %+v", r)
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(sock, 0); err != nil {
			t.Fatal(err)
		}
		r = runService(t, p, m, "nas")
		_ = os.Chmod(sock, 0o600)
		if r.Reason != ReasonTailscale || !strings.Contains(r.Detail, "may not open") {
			t.Errorf("a socket the probe may not open: %+v", r)
		}
	}
	// without the operator's socket, the probe finds tailscaled's at its usual place
	TailscaleSockets = []string{sock + ".elsewhere", sock}
	fake.state = "Running"
	wantReason(t, "the usual socket", runService(t, &Prober{}, m, "nas"), "")
}

// TestTailscaleCommand: a probe without tailscaled's socket runs the tailscale command and reads its
// pongs.
func TestTailscaleCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake command is a shell script")
	}
	noTailscaleHere(t)
	dir := t.TempDir()
	cli := filepath.Join(dir, "tailscale")
	script := `#!/bin/sh
[ "$1" = ping ] && [ "$2" = --c ] && [ "$3" = 3 ] && [ "$4" = --timeout ] || { echo "unexpected arguments: $*" >&2; exit 2; }
case "$6" in
nas) echo "pong from nas (100.64.0.2) via DERP(fra) in 31ms"; echo "pong from nas (100.64.0.2) via 198.51.100.7:41641 in 4ms" ;;
relayed) echo "pong from relayed (100.64.0.3) via DERP(nyc) in 52ms"; echo "pong from relayed (100.64.0.3) via DERP(nyc) in 50ms"; echo "direct connection not established" >&2; exit 1 ;;
silent) echo 'ping "100.64.0.4" timed out'; echo "no reply" >&2; exit 1 ;;
printer) echo 'error looking up IP of "printer": no matching peer' >&2; exit 1 ;;
*) echo "failed to connect to local Tailscale service; is Tailscale running?" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p := &Prober{tailscaleCLI: cli}
	m := Module{Prober: "tailscale"}
	r := runService(t, p, m, "nas")
	if !r.Success || !hasSample(r, "probe_tailscale_direct", "", 1) || r.Duration != 4*time.Millisecond {
		t.Errorf("a direct pong: %+v", r)
	}
	r = runService(t, p, m, "relayed")
	if !r.Success || !hasSample(r, "probe_tailscale_direct", "", 0) || r.Duration != 50*time.Millisecond {
		t.Errorf("relayed pongs, the command failing for want of a direct path: %+v", r)
	}
	wantReason(t, "no pong", runService(t, p, m, "silent"), ReasonNoReply)
	wantReason(t, "no such node", runService(t, p, m, "printer"), ReasonDNS)
	wantReason(t, "Tailscale not running", runService(t, p, m, "stopped"), ReasonTailscale)

	// found on the path, as an operator installs it
	tailscaleCommands = []string{cli}
	wantReason(t, "the command found", runService(t, &Prober{}, m, "nas"), "")

	for line, want := range map[string]string{
		"pong from nas (100.64.0.2) via 198.51.100.7:41641 in 4ms":                  "direct 4ms",
		"pong from nas (100.64.0.2, 52345) via DERP(fra) in 1.25s":                  "relayed 1.25s",
		"pong from nas (100.64.0.2) via peer-relay(198.51.100.8:7777:vni:3) in 9ms": "relayed 9ms",
		"pong from nas (100.64.0.2) via DERP(fra) in soon":                          "",
		"ping \"100.64.0.4\" timed out":                                             "",
	} {
		pg, ok := parsePong(line)
		got := ""
		if ok {
			got = map[bool]string{true: "direct", false: "relayed"}[pg.direct] + " " + pg.latency.String()
		}
		if got != want {
			t.Errorf("%q: %q", line, got)
		}
	}
}
