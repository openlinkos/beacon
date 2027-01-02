// Command beacon-probe is the probe agent: it checks targets for the status service (like the
// Blackbox Exporter, with the same metric names, plus a failure reason and multi-step checks) and
// reports a few host metrics (like a small Node Exporter). In agent mode it does everything itself:
// fetches its targets and modules from the status service's gateway, probes every minute, and pushes
// the results with a queue on disk for when the gateway cannot be reached.
//
// The agent's gateway and token come from BEACON_PROBE_GATEWAY and BEACON_PROBE_TOKEN too, which is how a
// container is given them.
//
// On a machine that is no probe location it is the machine's collector: started the same way with the
// machine's token (beacon enroll host NAME), it probes nothing, and collects the host's metrics and the
// security events as Beacon's collection configuration says, at the interval set there.
//
//	beacon-probe agent -gateway URL -token-file FILE [-state DIR] [-interval 1m] [-listen 127.0.0.1:17009] [-secrets-dir DIR] [-docker-host ADDR] [-browser ADDR] [-tailscale-socket PATH]
//	beacon-probe serve [-listen 127.0.0.1:17009] [-modules FILE] [-textfile DIR] [-proc /proc] [-secrets-dir DIR] [-docker-host ADDR] [-browser ADDR] [-tailscale-socket PATH]
//	beacon-probe check [-modules FILE]                 validate the module file
//	beacon-probe run [-modules FILE] [-screenshot FILE] MODULE TARGET     probe once and print the result
//	beacon-probe version
//
// The files modules name (password_file) are read from the secrets directory only, by name; a module
// that names a path is refused (reason config) and nothing outside the directory is ever read. The
// Docker Engine on the probe's own host that docker modules ask about their containers is -docker-host,
// the Chromium that browser modules load their pages in is -browser, and the Tailscale that tailscale
// modules ping through is the host's (-tailscale-socket), all the operator's choice: a module names the
// container, the page or the node, and at most a Docker Engine on TCP, never a socket.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/openlinkos/beacon/internal/agent"
	"github.com/openlinkos/beacon/internal/hostevents"
	"github.com/openlinkos/beacon/internal/hostmetrics"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/version"
)

const defaultModules = "/etc/beacon-probe/modules.yml"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  beacon-probe agent -gateway URL -token-file FILE [-state /var/lib/beacon-probe] [-interval 1m]
                     [-textfile DIR] [-proc /proc] [-listen 127.0.0.1:17009] [-secrets-dir `+probe.DefaultSecretsDir+`]
                     [-docker-host `+probe.DefaultDockerHost+`] [-browser ADDR] [-tailscale-socket PATH]
                                                     probe, collect and push to the gateway (the agent);
                                                     BEACON_PROBE_GATEWAY, BEACON_PROBE_TOKEN and
                                                     BEACON_PROBE_TOKEN_FILE stand for the first two.
                                                     With a machine's token (beacon enroll host NAME) it
                                                     is the machine's collector: nothing is probed, and
                                                     what it collects and how often is set in Beacon
  beacon-probe serve [-listen 127.0.0.1:17009] [-modules FILE] [-textfile DIR] [-proc /proc] [-secrets-dir DIR]
                     [-docker-host ADDR] [-browser ADDR] [-tailscale-socket PATH]
                                                     only answer /probe and /metrics (for a scraper)
  beacon-probe check [-modules FILE]                 validate the module file
  beacon-probe run [-modules FILE] [-secrets-dir DIR] [-docker-host ADDR] [-browser ADDR] [-tailscale-socket PATH]
                   [-screenshot FILE] MODULE TARGET  probe once and print the result
  beacon-probe version
The files modules name (password_file and every other *_file) are read from the secrets directory
only, by file name.
Docker containers on the probe's own host are asked of -docker-host (unix:///path or tcp://host:port);
a module may name only a Docker host of Beacon's, an Engine on TCP, never a socket. The probe only
reads, with GET /containers/{name}/json.
Pages of browser modules are loaded in the Chromium at -browser only, its DevTools address: such as
http://127.0.0.1:9222 for one started with --remote-debugging-port=9222, or ws://browserless:3000?token=…
for a browser service. The probe runs no browser of its own.
Nodes of the tailnet are pinged through the host's Tailscale: tailscaled's local API at
-tailscale-socket, or else at its usual paths, or else the tailscale command.
`)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "agent":
		return runAgent(args[1:], stderr)
	case "serve":
		return serve(args[1:], stderr)
	case "check":
		return check(args[1:], stdout, stderr)
	case "run":
		return once(args[1:], stdout, stderr)
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	usage(stderr)
	return 2
}

func userAgent() string { return "beacon-probe/" + version.Version }

// secretsDirFlag is the one directory the files modules name are read from.
func secretsDirFlag(fs *flag.FlagSet) *string {
	return fs.String("secrets-dir", probe.DefaultSecretsDir, "directory of the files modules name in password_file and the other *_file fields; they are named without a path, and nothing outside it is read")
}

// dockerHostFlag is the Docker Engine docker modules ask: the operator's, never a module's.
// BEACON_PROBE_DOCKER_HOST sets its default, so that the systemd unit's environment file can name it.
func dockerHostFlag(fs *flag.FlagSet) *string {
	def := probe.DefaultDockerHost
	if v := os.Getenv("BEACON_PROBE_DOCKER_HOST"); v != "" {
		def = v
	}
	return fs.String("docker-host", def, "the Docker Engine docker modules ask about their containers: unix:///path to its socket, "+
		"or tcp://host:port without TLS, such as a socket proxy that allows only container inspection (default from BEACON_PROBE_DOCKER_HOST)")
}

// checkDockerHost refuses an address the docker prober cannot use, before the probe starts.
func checkDockerHost(host string, stderr io.Writer) bool {
	if _, _, err := probe.DockerEndpoint(host); err != nil {
		fmt.Fprintln(stderr, "-docker-host:", err)
		return false
	}
	return true
}

// browserFlag is the Chromium browser modules load their pages in: the operator's, never a module's.
// BEACON_PROBE_BROWSER sets its default, so that the systemd unit's environment file can name it.
func browserFlag(fs *flag.FlagSet) *string {
	return fs.String("browser", os.Getenv("BEACON_PROBE_BROWSER"), "the DevTools address of the Chromium browser modules load their pages in: "+
		"http://host:port of one started with --remote-debugging-port (asked for its WebSocket before each check), or ws://… or wss://… "+
		"of its WebSocket, such as a browser service's; empty for none, when browser checks fail with the reason browser (default from BEACON_PROBE_BROWSER)")
}

// tailscaleFlag is the tailscaled local API socket tailscale modules ping through: the host's, never a
// module's. BEACON_PROBE_TAILSCALE_SOCKET sets its default, so that the systemd unit's environment file
// can name it.
func tailscaleFlag(fs *flag.FlagSet) *string {
	return fs.String("tailscale-socket", os.Getenv("BEACON_PROBE_TAILSCALE_SOCKET"), "the Unix socket of tailscaled's local API that tailscale "+
		"modules ping their nodes through; empty for "+strings.Join(probe.TailscaleSockets, " or ")+", or else the tailscale command, and "+
		"without either, tailscale checks fail with the reason tailscale (default from BEACON_PROBE_TAILSCALE_SOCKET)")
}

// checkBrowser refuses an address the browser prober cannot use, before the probe starts.
func checkBrowser(addr string, stderr io.Writer) bool {
	if err := probe.BrowserEndpoint(addr); err != nil {
		fmt.Fprintln(stderr, "-browser:", err)
		return false
	}
	return true
}

func serve(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "127.0.0.1:17009", "address to serve /probe and /metrics on")
	modules := fs.String("modules", defaultModules, "module file")
	textfile := fs.String("textfile", "/var/lib/beacon-probe/textfile", "directory of *.prom files (heartbeats); empty for none")
	proc := fs.String("proc", "/proc", "proc filesystem")
	secrets := secretsDirFlag(fs)
	docker := dockerHostFlag(fs)
	browser := browserFlag(fs)
	tailscale := tailscaleFlag(fs)
	if err := fs.Parse(args); err != nil || !checkDockerHost(*docker, stderr) || !checkBrowser(*browser, stderr) {
		return 2
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	ms, err := probe.LoadModules(*modules)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	var mods probe.Reloadable
	mods.Store(ms)
	p := &probe.Prober{UserAgent: userAgent(), SecretsDir: *secrets, DockerHost: *docker, Browser: *browser, TailscaleSocket: *tailscale}
	host := &hostmetrics.Collector{ProcRoot: *proc, TextfileDir: *textfile}

	mux := http.NewServeMux()
	mux.Handle("GET /probe", probe.Handler(p, mods.Load, func(module, target string, r probe.Result) {
		log.Info("probe failed", "module", module, "target", target, "reason", r.Reason, "detail", r.Detail)
	}))
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		samples := host.Collect()
		samples = append(samples, probe.Sample{Name: "beacon_probe_build_info", Help: "The probe agent's version", Labels: `version="` + version.Version + `"`, Value: 1},
			probe.Sample{Name: "beacon_probe_modules", Help: "Modules loaded from the module file", Value: float64(len(mods.Load().Modules))})
		if rss, ok := host.SelfRSS(); ok {
			samples = append(samples, probe.Sample{Name: "process_resident_memory_bytes", Help: "Resident memory size in bytes", Value: rss})
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_ = probe.WriteSamples(w, samples)
		for _, l := range host.Textfile() {
			_, _ = io.WriteString(w, l+"\n")
		}
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		hup := make(chan os.Signal, 1)
		signal.Notify(hup, syscall.SIGHUP)
		for {
			select {
			case <-ctx.Done():
				return
			case <-hup:
				if ms, err := probe.LoadModules(*modules); err != nil {
					log.Error("module reload failed; keeping the previous modules", "err", err)
				} else {
					mods.Store(ms)
					log.Info("modules reloaded", "modules", len(ms.Modules))
				}
			}
		}
	}()
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 2 * time.Minute}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("beacon-probe started", "version", version.Version, "listen", *listen, "modules", len(ms.Modules))
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			return 1
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	return 0
}

func envOr(key, otherwise string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return otherwise
}

// readToken is the location's token: BEACON_PROBE_TOKEN, or the file's, which is meant when the command line
// names it.
func readToken(file string, named bool) (string, error) {
	if t := strings.TrimSpace(os.Getenv("BEACON_PROBE_TOKEN")); t != "" && !named {
		return t, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // the operator names it
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", fmt.Errorf("%s is empty", file)
	}
	return t, nil
}

func runAgent(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	gateway := fs.String("gateway", os.Getenv("BEACON_PROBE_GATEWAY"), "Beacon's address for machines, such as https://beacon.example.com (BEACON_PROBE_GATEWAY)")
	tokenFile := fs.String("token-file", envOr("BEACON_PROBE_TOKEN_FILE", "/etc/beacon-probe/token"), "file with the token from 'beacon enroll probe NAME' (BEACON_PROBE_TOKEN_FILE); without the flag, BEACON_PROBE_TOKEN is the token itself")
	state := fs.String("state", "/var/lib/beacon-probe", "cache of targets and modules, and the queue")
	interval := fs.Duration("interval", time.Minute, "how often to probe and push; the host's metrics go as often until Beacon sets a collection interval")
	textfile := fs.String("textfile", "/var/lib/beacon-probe/textfile", "directory of *.prom files (heartbeats); empty for none")
	proc := fs.String("proc", "/proc", "proc filesystem")
	listen := fs.String("listen", "127.0.0.1:17009", "address for /healthz and /metrics (for a look by hand); empty for none")
	secrets := secretsDirFlag(fs)
	docker := dockerHostFlag(fs)
	browser := browserFlag(fs)
	tailscale := tailscaleFlag(fs)
	if err := fs.Parse(args); err != nil || !checkDockerHost(*docker, stderr) || !checkBrowser(*browser, stderr) {
		return 2
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	named := false
	fs.Visit(func(f *flag.Flag) { named = named || f.Name == "token-file" })
	token, err := readToken(*tokenFile, named)
	if err != nil || *gateway == "" {
		log.Error("cannot start: need -gateway (BEACON_PROBE_GATEWAY) and a token (BEACON_PROBE_TOKEN, or a readable -token-file)", "err", err)
		return 1
	}
	host := &hostmetrics.Collector{ProcRoot: *proc, TextfileDir: *textfile}
	// What Beacon's collection configuration switches on: nothing runs of it until the gateway sends one.
	security := &hostevents.Collector{ProcRoot: *proc, Log: log}
	a := agent.New(agent.Config{Gateway: *gateway, Token: token, StateDir: *state, Interval: *interval,
		Prober: &probe.Prober{UserAgent: userAgent(), SecretsDir: *secrets, DockerHost: *docker, Browser: *browser, TailscaleSocket: *tailscale},
		Host:   host, Events: security, Log: log})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *listen != "" {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
		mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			_ = probe.WriteSamples(w, append(host.Collect(), a.Status()...))
		})
		srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() { _ = srv.ListenAndServe() }()
		defer func() { _ = srv.Close() }()
	}
	browserLog := "none"
	if *browser != "" {
		browserLog = probe.RedactBrowser(*browser)
	}
	log.Info("beacon-probe agent started", "version", version.Version, "gateway", *gateway, "interval", *interval, "secrets_dir", *secrets,
		"docker_host", *docker, "browser", browserLog)
	a.Run(ctx)
	return 0
}

func check(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	modules := fs.String("modules", defaultModules, "module file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ms, err := probe.LoadModules(*modules)
	if err == nil {
		err = probe.CheckSecretFiles(ms) // as the centre checks it: a path in password_file is refused
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "modules OK: %d\n", len(ms.Modules))
	return 0
}

func once(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	modules := fs.String("modules", defaultModules, "module file")
	secrets := secretsDirFlag(fs)
	docker := dockerHostFlag(fs)
	browser := browserFlag(fs)
	tailscale := tailscaleFlag(fs)
	screenshot := fs.String("screenshot", "", "for a browser module, write a screenshot of the page (a JPEG) to this file, whether the check passes or fails")
	if err := fs.Parse(args); err != nil || !checkDockerHost(*docker, stderr) || !checkBrowser(*browser, stderr) {
		return 2
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(stderr, "run [-modules FILE] [-screenshot FILE] MODULE TARGET")
		return 2
	}
	ms, err := probe.LoadModules(*modules)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	m := ms.Modules[fs.Arg(0)]
	if m == nil {
		fmt.Fprintf(stderr, "no module %q\n", fs.Arg(0))
		return 2
	}
	ctx := context.Background()
	if *screenshot != "" {
		ctx = probe.WithScreenshots(ctx, probe.Screenshots{Failure: true, Success: true})
	}
	r := (&probe.Prober{UserAgent: userAgent(), SecretsDir: *secrets, DockerHost: *docker, Browser: *browser, TailscaleSocket: *tailscale}).Run(ctx, m, fs.Arg(1))
	_ = probe.Write(stdout, r)
	if *screenshot != "" && r.Screenshot != nil {
		if err := os.WriteFile(*screenshot, r.Screenshot, 0o600); err != nil {
			fmt.Fprintln(stderr, "screenshot:", err)
		}
	}
	if !r.Success {
		fmt.Fprintf(stderr, "failed: %s: %s\n", r.Reason, r.Detail)
		return 1
	}
	return 0
}
