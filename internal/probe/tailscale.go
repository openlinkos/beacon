package probe

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// ---- tailscale

// Tailscale: a ping through the tailnet to the node the target names (a Tailscale address, a MagicDNS
// name or a node's host name), asked of the Tailscale on the probe's own host as tailscale ping asks
// it: a disco ping, which the node's tailscaled answers itself, so the check says whether the node is
// reachable over the tailnet whatever its own firewall lets in. The probe asks tailscaled's local API on
// its Unix socket (Prober.TailscaleSocket, or the usual paths, TailscaleSockets), which needs no binary
// and no root: tailscaled lets any local user ping and read its status. Where there is no such socket
// (Windows, the macOS app), it runs the tailscale command when it finds one, with the same pings. A
// module names nothing but the prober: which Tailscale a probe asks is its host's.
//
// Up on a pong. Its latency is the check's response time (probe_tailscale_latency_seconds too), and
// probe_tailscale_direct says whether it came straight from the node (1) or was relayed through DERP or
// a peer relay (0). A relayed pong is followed by up to two more pings a second apart, as tailscale ping
// pings until the path is direct, all within the module's timeout. Failures: tailscale (no Tailscale at
// the probe, it is not running, or it refused the probe), dns (no node of that name in the tailnet),
// connect (no node with that address), no_reply (no pong in time), config (a target that names no node).

// TailscaleSockets are where a probe looks for tailscaled's local API when its operator names no socket:
// Linux's and the BSDs', then the open-source tailscaled's on macOS.
var TailscaleSockets = []string{"/var/run/tailscale/tailscaled.sock", "/run/tailscale/tailscaled.sock", "/var/run/tailscaled.socket"}

// tailscaleCommands are the tailscale commands a probe without a socket runs, the first it finds.
var tailscaleCommands = []string{"tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale"}

// tailscaleGap is the pause between pings while the path is relayed, as tailscale ping pauses.
var tailscaleGap = time.Second

const (
	tailscalePings     = 3       // pings at most, until one comes back directly
	maxTailscaleStatus = 8 << 20 // the status of a large tailnet
	tailscaleAPIHost   = "local-tailscaled.sock"
)

// pong is what a ping found: the node's answer, and by which path.
type pong struct {
	latency time.Duration
	direct  bool
	via     string // the node's address and port, DERP(region) or peer-relay(…)
}

// ValidTailnetName reports whether s may name a node: an address, or a name of letters, digits, dots,
// dashes and underscores that does not start with a dash (it is passed to the tailscale command).
func ValidTailnetName(s string) bool {
	if _, err := tailnetIP(s); err == nil {
		return true
	}
	if s == "" || len(s) > 253 || s[0] == '-' || s[0] == '.' {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func tailnetIP(s string) (net.IP, error) {
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		return ip, nil
	}
	return nil, errors.New("not an address")
}

func (p *Prober) tailscale(ctx context.Context, target string) Result {
	target = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(target)), ".")
	if !ValidTailnetName(target) {
		return fail(ReasonConfig, fmt.Errorf("%q names no node: a Tailscale address, a MagicDNS name or a node's host name", target))
	}
	var pg pong
	var err error
	socket, cli := p.tailscaleWay()
	switch {
	case socket != "":
		pg, err = p.tailscaleAPI(ctx, socket, target)
	case cli != "":
		pg, err = tailscaleCommand(ctx, cli, target)
	default:
		where := p.TailscaleSocket
		if where == "" {
			where = strings.Join(TailscaleSockets, ", ")
		}
		err = &stepError{ReasonTailscale, fmt.Errorf("no Tailscale at this probe: no local API socket at %s (beacon-probe -tailscale-socket), "+
			"and no tailscale command", where)}
	}
	if err != nil {
		return failed(ctx, Result{}, err)
	}
	direct := 0.0
	if pg.direct {
		direct = 1
	}
	return Result{Success: true, Duration: max(pg.latency, time.Microsecond), Detail: "pong via " + pg.via, Samples: []Sample{
		{Name: "probe_tailscale_latency_seconds", Value: pg.latency.Seconds()},
		{Name: "probe_tailscale_direct", Value: direct},
	}}
}

// tailscaleWay is how the probe asks: the operator's socket; else the first of the usual sockets that
// is there; else a tailscale command; else neither.
func (p *Prober) tailscaleWay() (socket, cli string) {
	if p.TailscaleSocket != "" {
		return p.TailscaleSocket, ""
	}
	for _, s := range TailscaleSockets {
		if fi, err := os.Stat(s); err == nil && fi.Mode()&fs.ModeSocket != 0 {
			return s, ""
		}
	}
	if p.tailscaleCLI != "" {
		return "", p.tailscaleCLI
	}
	for _, c := range tailscaleCommands {
		if path, err := exec.LookPath(c); err == nil {
			return "", path
		}
	}
	return "", ""
}

// tailscaleAPI pings target through tailscaled's local API on socket: its status first for a name, to
// find the node's address, then disco pings.
func (p *Prober) tailscaleAPI(ctx context.Context, socket, target string) (pong, error) {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, "unix", socket)
		switch {
		case err == nil:
			return c, nil
		case ctx.Err() != nil:
			return nil, &stepError{ReasonTimeout, err}
		case errors.Is(err, fs.ErrPermission):
			return nil, &stepError{ReasonTailscale, fmt.Errorf("the probe may not open Tailscale's socket %s: %w", socket, err)}
		}
		return nil, &stepError{ReasonTailscale, fmt.Errorf("tailscaled does not answer at %s: %w", socket, err)}
	}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr}
	ip := target
	if _, err := tailnetIP(target); err != nil {
		if ip, err = p.tailnetAddress(ctx, c, target); err != nil {
			return pong{}, err
		}
	}
	var last *pong
	for i := range tailscalePings {
		pg, err := p.tailscalePing(ctx, c, ip, target)
		if err != nil {
			if last != nil { // a relayed pong came back; the deadline ended the search for a direct path
				return *last, nil
			}
			return pong{}, err
		}
		if last = &pg; pg.direct || i == tailscalePings-1 {
			break
		}
		if !pause(ctx, tailscaleGap) {
			break
		}
	}
	return *last, nil
}

// pause waits d, or until ctx is done; false when ctx would end first.
func pause(ctx context.Context, d time.Duration) bool {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < 2*d {
		return false // too little left for another ping
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// localAPI sends a request to tailscaled's local API and reads its answer, at most limit bytes.
func localAPI(ctx context.Context, c *http.Client, method, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://"+tailscaleAPIHost+path, nil)
	if err != nil {
		return nil, configError("%v", err)
	}
	resp, err := c.Do(req) //nolint:bodyclose // drain closes the body
	if err != nil {
		return nil, err
	}
	body := drain(resp.Body, limit+1)
	switch {
	case resp.StatusCode == http.StatusOK && int64(len(body)) > limit:
		return nil, &stepError{ReasonTailscale, fmt.Errorf("tailscaled answered %s with more than %d bytes", path, limit)}
	case resp.StatusCode == http.StatusOK:
		return body, nil
	case resp.StatusCode == http.StatusNotFound:
		return nil, &stepError{ReasonTailscale, fmt.Errorf("this tailscaled has no %s; upgrade Tailscale on the probe's host", path)}
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized:
		return nil, &stepError{ReasonTailscale, fmt.Errorf("tailscaled refused the probe (%s): %s", resp.Status, localAPIMessage(body))}
	}
	msg := localAPIMessage(body)
	if strings.Contains(msg, "no matching peer") {
		return nil, &stepError{ReasonConnect, errors.New("no node with this address in the tailnet")}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, &stepError{ReasonTailscale, fmt.Errorf("tailscaled answered %s: %s", resp.Status, msg)}
}

// localAPIMessage is the local API's error message, or the start of its answer.
func localAPIMessage(body []byte) string {
	var e struct{ Error string }
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return fmt.Sprintf("%.200q", strings.TrimSpace(string(body)))
}

// tailnetAddress is the Tailscale address of the node called name, from tailscaled's status: its
// MagicDNS name in full, or its first label, or its host name.
func (p *Prober) tailnetAddress(ctx context.Context, c *http.Client, name string) (string, error) {
	body, err := localAPI(ctx, c, http.MethodGet, "/localapi/v0/status", maxTailscaleStatus)
	if err != nil {
		return "", err
	}
	type node struct {
		HostName     string
		DNSName      string
		TailscaleIPs []string
	}
	var st struct {
		BackendState string
		Self         *node
		Peer         map[string]*node
	}
	if err := json.Unmarshal(body, &st); err != nil {
		return "", protocolError("not tailscaled's status: %v", err)
	}
	if st.BackendState != "" && st.BackendState != "Running" {
		return "", &stepError{ReasonTailscale, fmt.Errorf("tailscaled on the probe's host is %s, not running", st.BackendState)}
	}
	nodes := make([]*node, 0, len(st.Peer)+1)
	if st.Self != nil {
		nodes = append(nodes, st.Self)
	}
	for _, n := range st.Peer {
		if n != nil {
			nodes = append(nodes, n)
		}
	}
	var exact, short []*node
	for _, n := range nodes {
		full := strings.ToLower(strings.TrimSuffix(n.DNSName, "."))
		first, _, _ := strings.Cut(full, ".")
		switch {
		case full == name:
			exact = append(exact, n)
		case first == name || strings.EqualFold(n.HostName, name):
			short = append(short, n)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = short
	}
	switch {
	case len(matches) == 0:
		return "", &stepError{ReasonDNS, fmt.Errorf("no node called %s in the tailnet", name)}
	case len(matches) > 1:
		return "", configError("%d nodes are called %s; name one by its MagicDNS name in full, or by its Tailscale address", len(matches), name)
	}
	ips := slices.Clone(matches[0].TailscaleIPs)
	slices.SortStableFunc(ips, func(a, b string) int { // IPv4 first, as tailscale ping takes it
		return boolInt(strings.Contains(a, ":")) - boolInt(strings.Contains(b, ":"))
	})
	if len(ips) == 0 {
		return "", &stepError{ReasonDNS, fmt.Errorf("the node called %s has no Tailscale address", name)}
	}
	return ips[0], nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// tailscalePing sends one disco ping to ip through the local API.
func (p *Prober) tailscalePing(ctx context.Context, c *http.Client, ip, target string) (pong, error) {
	body, err := localAPI(ctx, c, http.MethodPost, "/localapi/v0/ping?"+url.Values{"ip": {ip}, "type": {"disco"}}.Encode(), 1<<16)
	if err != nil {
		if ctx.Err() != nil {
			return pong{}, &stepError{ReasonNoReply, fmt.Errorf("no pong from %s within the timeout", target)}
		}
		return pong{}, err
	}
	var r struct {
		Err            string
		LatencySeconds float64
		Endpoint       string
		PeerRelay      string
		DERPRegionCode string
		IsLocalIP      bool
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return pong{}, protocolError("not tailscaled's answer to a ping: %v", err)
	}
	switch {
	case r.IsLocalIP:
		return pong{direct: true, via: "this node"}, nil // the probe's own node answers itself
	case strings.Contains(r.Err, "no matching peer"):
		return pong{}, &stepError{ReasonConnect, fmt.Errorf("no node with the address %s in the tailnet", ip)}
	case r.Err != "":
		return pong{}, &stepError{ReasonNoReply, fmt.Errorf("no pong from %s: %s", target, r.Err)}
	}
	pg := pong{latency: time.Duration(r.LatencySeconds * float64(time.Second)), via: r.Endpoint}
	switch {
	case r.PeerRelay != "":
		pg.via = "peer-relay(" + r.PeerRelay + ")"
	case r.Endpoint == "" && r.DERPRegionCode != "":
		pg.via = "DERP(" + r.DERPRegionCode + ")"
	case r.Endpoint == "":
		pg.via = "DERP"
	default:
		pg.direct = true
	}
	return pg, nil
}

// tailscaleCommand pings target with the tailscale command, as tailscale ping does until the path is
// direct, at most three times, and reads its pongs: "pong from NAME (ADDRESS) via VIA in 12ms".
func tailscaleCommand(ctx context.Context, cli, target string) (pong, error) {
	each := 5 * time.Second
	if dl, ok := ctx.Deadline(); ok {
		each = max(time.Until(dl)/tailscalePings, 500*time.Millisecond).Round(100 * time.Millisecond)
	}
	var out limitedBuffer
	out.max = 1 << 16
	cmd := exec.CommandContext(ctx, cli, "ping", "--c", fmt.Sprint(tailscalePings), "--timeout", each.String(), target) //nolint:gosec // the probe's own tailscale; target checked by ValidTailnetName
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second // a child left holding the output does not hold the check past its timeout
	runErr := cmd.Run()
	var last *pong
	sc := bufio.NewScanner(bytes.NewReader(out.Bytes()))
	for sc.Scan() {
		if pg, ok := parsePong(sc.Text()); ok {
			last = &pg
		}
	}
	if last != nil {
		return *last, nil // a relayed path is still a pong, though the command says it found no direct one
	}
	text := strings.TrimSpace(out.String())
	first, _, _ := strings.Cut(text, "\n")
	switch {
	case ctx.Err() != nil, strings.Contains(text, "timed out"), strings.Contains(text, "no reply"):
		return pong{}, &stepError{ReasonNoReply, fmt.Errorf("no pong from %s within the timeout", target)}
	case strings.Contains(text, "no matching peer"), strings.Contains(text, "unknown peer"), strings.Contains(text, "no peer"):
		if _, err := tailnetIP(target); err == nil {
			return pong{}, &stepError{ReasonConnect, fmt.Errorf("no node with the address %s in the tailnet", target)}
		}
		return pong{}, &stepError{ReasonDNS, fmt.Errorf("no node called %s in the tailnet", target)}
	case runErr != nil && errors.Is(runErr, fs.ErrPermission):
		return pong{}, &stepError{ReasonTailscale, fmt.Errorf("the probe may not run %s: %w", cli, runErr)}
	}
	if first == "" && runErr != nil {
		first = runErr.Error()
	}
	return pong{}, &stepError{ReasonTailscale, fmt.Errorf("%s ping: %.200s", cli, first)}
}

// parsePong reads a pong line of tailscale ping.
func parsePong(line string) (pong, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "pong from ")
	if !ok {
		return pong{}, false
	}
	at := strings.LastIndex(rest, " via ")
	in := strings.LastIndex(rest, " in ")
	if at < 0 || in < at {
		return pong{}, false
	}
	latency, err := time.ParseDuration(strings.TrimSpace(rest[in+len(" in "):]))
	if err != nil {
		return pong{}, false
	}
	via := strings.TrimSpace(rest[at+len(" via ") : in])
	return pong{latency: latency, via: via, direct: !strings.HasPrefix(via, "DERP") && !strings.HasPrefix(via, "peer-relay")}, true
}

// limitedBuffer keeps the first max bytes written to it, and takes the rest without keeping it.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		_, _ = b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
