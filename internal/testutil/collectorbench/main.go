// Command collectorbench measures beacon-probe as a machine's collector: it stands in for Beacon's
// gateway (a collection configuration with every plugin and every kind of security event on, at the
// interval asked for), starts the collector against it, makes the machine busy the way a machine is
// (programs started, a login written to the auth log, a watched file changed), and prints the
// collector's resident memory and CPU over the measured time, the series of one push and the events
// received. scripts/collector-measure.sh runs it in a Linux container; the memory and CPU are read from
// /proc and so are measured on Linux only.
//
//	collectorbench -probe ./beacon-probe -interval 5 -warm 30s -measure 2m
package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type gateway struct {
	mu       sync.Mutex
	settings []byte
	pushes   int
	bytes    int
	series   map[string]bool // of the last push
	names    map[string]bool
	events   map[string]int
	sources  map[string]string // how each kind of security event is collected, from the collector's own metric
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch r.URL.Path {
	case "/api/v1/agent":
		_, _ = w.Write(g.settings)
	case "/api/v1/import/prometheus":
		raw, _ := io.ReadAll(r.Body)
		zr, err := gzip.NewReader(strings.NewReader(string(raw)))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		text, _ := io.ReadAll(zr)
		g.pushes++
		g.bytes += len(raw)
		g.series, g.names = map[string]bool{}, map[string]bool{}
		for l := range strings.Lines(string(text)) {
			end := strings.LastIndexByte(l, '}')
			if end < 0 {
				continue
			}
			g.series[l[:end+1]] = true
			g.names[l[:strings.IndexByte(l, '{')]] = true
			if rest, ok := strings.CutPrefix(l, "beacon_probe_security_collecting{"); ok {
				kind, source := between(rest, `kind="`), between(rest, `source="`)
				if !strings.HasPrefix(l[end+1:], " 1 ") {
					source += " (not collected)"
				}
				g.sources[kind] = source
			}
		}
		w.WriteHeader(http.StatusNoContent)
	case "/api/v1/events":
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		dec := json.NewDecoder(zr)
		for {
			var e struct {
				Kind string `json:"kind"`
			}
			if dec.Decode(&e) != nil {
				break
			}
			g.events[e.Kind]++
		}
		w.WriteHeader(http.StatusNoContent)
	default: // targets, modules, requests: a machine's token has none
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"the token lacks the scope probe:write","code":"auth.scope"}`)
	}
}

func between(s, after string) string {
	_, rest, ok := strings.Cut(s, after)
	if !ok {
		return ""
	}
	v, _, _ := strings.Cut(rest, `"`)
	return v
}

// usage is the collector's resident memory in bytes and the CPU time it has used, from /proc.
func usage(pid int) (rss int64, cpu time.Duration, ok bool) {
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, 0, false
	}
	for l := range strings.Lines(string(status)) {
		if v, found := strings.CutPrefix(l, "VmRSS:"); found {
			if f := strings.Fields(v); len(f) > 0 {
				kb, _ := strconv.ParseInt(f[0], 10, 64)
				rss = kb << 10
			}
		}
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, false
	}
	f := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(f) < 13 {
		return 0, 0, false
	}
	utime, _ := strconv.ParseInt(f[11], 10, 64)
	stime, _ := strconv.ParseInt(f[12], 10, 64)
	return rss, time.Duration(utime+stime) * 10 * time.Millisecond, true
}

func main() {
	probe := flag.String("probe", "./beacon-probe", "the collector's binary")
	interval := flag.Int("interval", 15, "the collection interval in seconds")
	warm := flag.Duration("warm", 30*time.Second, "how long the collector runs before it is measured")
	measure := flag.Duration("measure", 2*time.Minute, "how long it is measured")
	starts := flag.Int("starts", 5, "programs started a second while it runs")
	flag.Parse()

	work, err := os.MkdirTemp("", "collectorbench")
	if err != nil {
		panic(err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	watched := filepath.Join(work, "authorized_keys")
	authlog := "/var/log/auth.log"
	plugins := map[string]bool{}
	for _, p := range []string{"cpu", "memory", "filesystem", "disk", "network", "pressure", "time", "filefd", "vmstat", "netstat", "sockstat", "conntrack", "stat", "processes", "systemd"} {
		plugins[p] = true
	}
	settings, _ := json.Marshal(map[string]any{"location": "", "collection": map[string]any{
		"interval_seconds": *interval, "plugins": plugins,
		"processes": []map[string]string{{"name": "collector", "comm": "beacon-probe"}, {"name": "sshd", "comm": "sshd"}},
		"security": map[string]any{"logins": true, "processes": true, "ports": true,
			"files": []string{watched, "/etc/passwd", "/etc/shadow", "/etc/sudoers", "/etc/sudoers.d", "/etc/crontab", "/etc/cron.d", "/var/spool/cron", "/etc/systemd/system"}},
	}})
	g := &gateway{settings: settings, events: map[string]int{}, sources: map[string]string{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() { _ = http.Serve(ln, g) }() //nolint:gosec // a stand-in on the loopback, for the time of a measurement

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, *probe, "agent", "-gateway", "http://"+ln.Addr().String(), "-state", filepath.Join(work, "state"), //nolint:gosec // the binary to measure
		"-textfile", "", "-listen", "", "-interval", "1h")
	cmd.Env = append(os.Environ(), "BEACON_PROBE_TOKEN=lbt_bench", "GOGC=50")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	pid := cmd.Process.Pid

	// the machine's own life, while the collector runs
	go func() {
		t := time.NewTicker(time.Second / time.Duration(max(*starts, 1)))
		defer t.Stop()
		n := 0
		for range t.C {
			if ctx.Err() != nil {
				return
			}
			if *starts > 0 {
				_ = exec.Command("true").Run()
			}
			if n++; n%(10**starts+1) == 0 {
				_ = os.WriteFile(watched, []byte(strconv.Itoa(n)), 0o600)
				if f, err := os.OpenFile(authlog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
					_, _ = fmt.Fprintf(f, "%s bench sshd[%d]: Failed password for invalid user admin from 203.0.113.9 port 40000 ssh2\n", time.Now().Format(time.RFC3339), n)
					_ = f.Close()
				}
				if l, err := net.Listen("tcp", "127.0.0.1:0"); err == nil { // a port that opens, and closes a cycle later
					time.AfterFunc(2*time.Duration(*interval)*time.Second, func() { _ = l.Close() })
				}
			}
		}
	}()

	time.Sleep(*warm)
	_, cpu0, ok := usage(pid)
	var peak, sum int64
	samples := 0
	start := time.Now()
	for time.Since(start) < *measure {
		time.Sleep(time.Second)
		if rss, _, ok := usage(pid); ok {
			peak, sum, samples = max(peak, rss), sum+rss, samples+1
		}
	}
	elapsed := time.Since(start)
	_, cpu1, _ := usage(pid)

	g.mu.Lock()
	defer g.mu.Unlock()
	fmt.Printf("collection interval      %d s, every plugin and every kind of security event on, %d programs started a second\n", *interval, *starts)
	if ok && samples > 0 {
		fmt.Printf("resident memory          %.1f MB on average, %.1f MB at most, over %s after %s\n", float64(sum)/float64(samples)/(1<<20), float64(peak)/(1<<20), elapsed.Round(time.Second), *warm)
		fmt.Printf("CPU                      %.2f %% of one core (%s in %s)\n", 100*(cpu1-cpu0).Seconds()/elapsed.Seconds(), (cpu1 - cpu0).Round(10*time.Millisecond), elapsed.Round(time.Second))
	} else {
		fmt.Println("resident memory and CPU  not measured: no /proc here")
	}
	fmt.Printf("series in a push         %d, of %d metric names\n", len(g.series), len(g.names))
	if g.pushes > 0 {
		fmt.Printf("pushes                   %d, %d bytes compressed on average\n", g.pushes, g.bytes/g.pushes)
	}
	fmt.Printf("security events          %v\n", g.events)
	fmt.Printf("collected from           %v\n", g.sources)
}
