package sshgate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/store"
)

// fakeBinaries hands out one binary for every architecture, and counts how often it was asked.
type fakeBinaries struct {
	mu    sync.Mutex
	data  []byte
	asked int
	err   error
}

func (f *fakeBinaries) Get(_ context.Context, arch string) (*CollectorBinary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	if f.err != nil {
		return nil, f.err
	}
	sum := sha256.Sum256(f.data)
	return &CollectorBinary{Arch: arch, Version: "9.9.9", SHA256: hex.EncodeToString(sum[:]), Source: "image", Data: f.data}, nil
}

// collectorBox is a test machine as the collector's scripts see it: root is the directory that stands for its
// file system, and look what the first look says besides.
type collectorBox struct {
	root      string
	look      string // os, arch, root and systemd, as the preflight prints them
	forgotten []string
	mu        sync.Mutex
}

// The scripts that stand in for the real ones: they keep the real ones' contract (what the look prints, the
// arguments, the token on the standard input, the exit status) in a directory instead of the machine's own.
const (
	fakeLook = `root=$1 said=$2 action=$3
printf '%s\n' "$said" | tr ' ' '\n'
case "$said" in *root=no*) exit 0 ;; esac
if [ -s "$root/token" ]; then echo "token=$(tr -d '\n' < "$root/token" | { sha256sum 2>/dev/null || shasum -a 256; } | cut -c1-64)"; else echo token=; fi
[ "$action" = install ] || exit 0
case "$said" in *os=Linux*) ;; *) exit 0 ;; esac
case "$said" in *systemd=yes*) ;; *) exit 0 ;; esac
case "$said" in *missing=*|*riscv*) exit 0 ;; esac
echo "dir=$(mktemp -d /tmp/beacon-collector.XXXXXXXXXX)"
`
	fakeInstall = `root=$1 dir=$2 sum=$3 gateway=$4 token=$5
trap 'rm -rf "$dir"' EXIT
got=$({ sha256sum 2>/dev/null || shasum -a 256; } < "$dir/beacon-probe" | cut -c1-64)
[ "$got" = "$sum" ] || { echo "collector: the binary does not have the SHA-256 Beacon sent" >&2; exit 1; }
if [ "$token" = new ]; then
	cp "$root/token" "$root/token.old" 2>/dev/null
	(umask 077 && cat > "$root/token")
	echo "collector: the token is $(cat "$root/token")"
fi
if [ -e "$root/fail" ]; then
	if [ -e "$root/token.old" ]; then mv "$root/token.old" "$root/token"; else rm -f "$root/token"; fi
	echo "collector: beacon-probe.service did not stay up" >&2
	exit 1
fi
cp "$dir/beacon-probe" "$root/beacon-probe"
echo "$gateway" > "$root/gateway"
echo "collector: installed"
`
	fakeRemove = `root=$1
rm -f "$root/token" "$root/token.old" "$root/beacon-probe" "$root/gateway"
echo "collector: removed"
`
)

func collectorSetup(t *testing.T) (*env, *collectorBox, *fakeBinaries, Actor) {
	t.Helper()
	needShell(t)
	server := sftpServer()
	if server == "" {
		t.Skip("no sftp-server on this machine")
	}
	e := setup(t, "status:read", "machines:ssh", "machines:write")
	e.tg.sftp = server
	box := &collectorBox{root: t.TempDir(), look: "os=Linux arch=x86_64 root=yes systemd=yes"}
	e.g.testCollector = func(step string, args []string) string {
		box.mu.Lock()
		look := box.look
		box.mu.Unlock()
		switch step {
		case "look":
			return script(fakeLook, box.root, look, args[0])
		case "drop":
			return script(collectorDrop, args...)
		case "install":
			return script(fakeInstall, append([]string{box.root}, args...)...)
		}
		return script(fakeRemove, box.root)
	}
	bins := &fakeBinaries{data: []byte("#!/bin/sh\necho a collector\n")}
	e.g.SetCollectors(CollectorDeps{PublicURL: func() string { return "https://beacon.example.com/" }, Binaries: bins,
		Said: func(string) (collectors.Said, bool) { return collectors.Said{}, false },
		Forget: func(m string) {
			box.mu.Lock()
			box.forgotten = append(box.forgotten, m)
			box.mu.Unlock()
		}})
	return e, box, bins, Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
}

// hostTokens are the host tokens of a machine, by name.
func hostTokens(st *store.Store, machine string) map[string]store.Token {
	out := map[string]store.Token{}
	for _, t := range st.Tokens() {
		if t.Has("host:write") && t.Subject == machine {
			out[t.Name] = t
		}
	}
	return out
}

func (e *env) collectorJob(t *testing.T, who Actor, in CollectorInput) store.JobResult {
	t.Helper()
	j, err := e.g.StartCollectorJob(context.Background(), who, in)
	if err != nil {
		t.Fatal(err)
	}
	done := e.waitJob(t, j.ID)
	e.quiesce(t)
	if done.State != store.JobDone || len(done.Results) != 1 || done.Collector == nil || done.Collector.Action != in.Action {
		t.Fatalf("the job as filed: %+v", done)
	}
	return done.Results[0]
}

// nowhere fails the test when the secret is in any record of what was done: the jobs, the sessions'
// transcripts, the command records and the audit log.
func (e *env) nowhere(t *testing.T, secret string) {
	t.Helper()
	for _, rec := range e.st.Sessions(1000, nil) {
		tr, err := e.g.Session(rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		for what, text := range map[string]string{"stdin": tr.Stdin, "stdout": tr.Stdout, "stderr": tr.Stderr, "command": tr.Command, "raw": tr.raw} {
			if strings.Contains(text, secret) {
				t.Errorf("the token is in the %s of session %s (%s)", what, rec.ID, rec.Kind)
			}
		}
		if cast, err := e.g.d.Files.Open(rec.ID + ".cast"); err == nil {
			buf := make([]byte, 1<<20)
			n, _ := cast.Read(buf)
			_ = cast.Close()
			if strings.Contains(string(buf[:n]), secret) {
				t.Errorf("the token is in the recording of session %s", rec.ID)
			}
		}
	}
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Limit: 500})
	for _, a := range entries {
		if strings.Contains(a.Detail+a.Target, secret) {
			t.Errorf("the token is in the audit entry %s", a.Action)
		}
	}
	e.st.JobsBack(time.Time{}, time.Now().Add(time.Hour), func(j store.Job) bool {
		for _, r := range j.Results {
			if strings.Contains(r.Output+r.Error, secret) {
				t.Errorf("the token is in the output of job %s", j.ID)
			}
		}
		return true
	})
	_ = filepath.WalkDir(e.dir, func(p string, d os.DirEntry, err error) error { // whatever the channel keeps in files
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a file that went meanwhile
		}
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), secret) {
			t.Errorf("the token is in the file %s", p)
		}
		return nil
	})
}

func TestCollectorInstallUpgradeRemove(t *testing.T) {
	t.Parallel()
	e, box, bins, who := collectorSetup(t)
	install := CollectorInput{Action: CollectorInstall, Machines: []string{"box"}}

	// install: a token is made, sent on the standard input, and is in no record
	r := e.collectorJob(t, who, install)
	if r.State != "ok" || r.Session == "" {
		t.Fatalf("the installation: %+v", r)
	}
	secret, err := os.ReadFile(filepath.Join(box.root, "token"))
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(string(secret))
	if !strings.HasPrefix(token, store.TokenPrefix) {
		t.Fatalf("the machine's token: %q", token)
	}
	tokens := hostTokens(e.st, "box")
	if tk, ok := tokens["host-box"]; len(tokens) != 1 || !ok || tk.CreatedBy != "claude-code" || tk.Expired(time.Now().Add(700*24*time.Hour)) {
		t.Fatalf("the host tokens after the installation: %+v", tokens)
	}
	if !strings.Contains(r.Output, "the token is "+collectorTokenLabel) || !strings.Contains(r.Output, "collector: installed") {
		t.Errorf("the output should have the token's label where the machine printed it:\n%s", r.Output)
	}
	e.nowhere(t, token)
	if fi, err := os.Stat(filepath.Join(box.root, "token")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the token's file: %v %v", fi, err)
	}
	if gw, _ := os.ReadFile(filepath.Join(box.root, "gateway")); strings.TrimSpace(string(gw)) != "https://beacon.example.com" {
		t.Errorf("the gateway the collector was given: %q", gw)
	}
	rec, ok := e.st.MachineCollector("box")
	if !ok || !rec.Has() || rec.Pending != "" || rec.Token != "host-box" || rec.Version != "9.9.9" || rec.Arch != "amd64" || rec.Account != "beacon" || rec.By != "claude-code" {
		t.Fatalf("the collector's record: %+v", rec)
	}
	for _, action := range []string{"collector_install", "collector_installed", "enroll"} {
		if entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: action, Limit: 5}); len(entries) != 1 {
			t.Errorf("audit %s: %+v", action, entries)
		}
	}
	waitFor(t, "the chat to be told", func() bool {
		e.g.echo.flush(context.Background(), true)
		return strings.Contains(e.bot.all(), "claude-code installed the collector on 1 of 1 machine")
	})
	l, err := e.g.List(who, "")
	if err != nil || len(l.Machines) != 1 || l.Machines[0].Collector == nil || l.Machines[0].Collector.State != collectors.StateInstalling ||
		l.Machines[0].Collector.Version != "9.9.9" || l.Machines[0].Collector.IntervalSeconds != 15 {
		t.Errorf("the machine's collector in the list: %+v %v", l.Machines, err)
	}

	// installing again is an upgrade: the machine keeps its token, and no other is made
	first := rec.Installed
	later(first)
	r = e.collectorJob(t, who, install)
	if r.State != "ok" || !strings.Contains(r.Output, "the machine keeps its token host-box") {
		t.Fatalf("the upgrade: %+v", r)
	}
	if again := hostTokens(e.st, "box"); len(again) != 1 || again["host-box"].Hash != tokens["host-box"].Hash {
		t.Errorf("an upgrade changed the tokens: %+v", again)
	}
	if now, _ := os.ReadFile(filepath.Join(box.root, "token")); strings.TrimSpace(string(now)) != token {
		t.Error("an upgrade changed the machine's token")
	}
	if rec, _ = e.st.MachineCollector("box"); !rec.Installed.After(first) {
		t.Errorf("the record after the upgrade: %+v", rec)
	}

	// a machine whose token does not work gets a new one, and the one on record goes once it is in place
	if err := os.WriteFile(filepath.Join(box.root, "token"), []byte("lbt_notatoken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = e.collectorJob(t, who, install)
	if r.State != "ok" {
		t.Fatalf("the installation over a token that does not work: %+v", r)
	}
	replaced := hostTokens(e.st, "box")
	if _, old := replaced["host-box"]; len(replaced) != 1 || old {
		t.Fatalf("the host tokens after a new one replaced the old: %+v", replaced)
	}
	rec, _ = e.st.MachineCollector("box")
	if _, ok := replaced[rec.Token]; !ok || !strings.HasPrefix(rec.Token, "host-box.r") {
		t.Errorf("the record names the token %q, the tokens are %+v", rec.Token, replaced)
	}
	second, _ := os.ReadFile(filepath.Join(box.root, "token"))
	e.nowhere(t, strings.TrimSpace(string(second)))

	// an installation that fails takes its new token back, and leaves the collector that was there
	if err := os.WriteFile(filepath.Join(box.root, "token"), []byte("lbt_notatoken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(box.root, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r = e.collectorJob(t, who, install)
	if r.State != "failed" || r.Code != "collector.failed" || !strings.Contains(r.Error, "beacon-probe.service did not stay up") {
		t.Fatalf("the failed installation: %+v", r)
	}
	if after := hostTokens(e.st, "box"); len(after) != 1 || after[rec.Token].Hash != replaced[rec.Token].Hash {
		t.Errorf("the host tokens after a failed installation: %+v, want only %s", after, rec.Token)
	}
	if kept, _ := e.st.MachineCollector("box"); !kept.Has() || kept.Pending != "" || kept.Token != rec.Token || !kept.Installed.Equal(rec.Installed) {
		t.Errorf("the record after a failed installation: %+v, was %+v", kept, rec)
	}
	_ = os.Remove(filepath.Join(box.root, "fail"))

	// removing revokes the token and drops the record
	r = e.collectorJob(t, who, CollectorInput{Action: CollectorRemove, Machines: []string{"box"}})
	if r.State != "ok" || !strings.Contains(r.Output, "collector: removed") {
		t.Fatalf("the removal: %+v", r)
	}
	if left := hostTokens(e.st, "box"); len(left) != 0 {
		t.Errorf("host tokens after the removal: %+v", left)
	}
	if _, ok := e.st.MachineCollector("box"); ok {
		t.Error("the collector's record is still there after the removal")
	}
	box.mu.Lock()
	forgotten := strings.Join(box.forgotten, ",")
	box.mu.Unlock()
	if forgotten != "box" {
		t.Errorf("what the collector last said was not dropped: %q", forgotten)
	}
	if l, _ := e.g.List(who, ""); l.Machines[0].Collector == nil || l.Machines[0].Collector.State != collectors.StateNone {
		t.Errorf("the machine's collector after the removal: %+v", l.Machines[0].Collector)
	}
	if bins.asked != 4 {
		t.Errorf("the binary was asked for %d times, want 4", bins.asked)
	}
}

func TestCollectorRefusals(t *testing.T) {
	t.Parallel()
	e, box, bins, who := collectorSetup(t)
	ctx := context.Background()
	install := CollectorInput{Action: CollectorInstall, Machines: []string{"box"}}
	asked := func() int {
		e.tg.mu.Lock()
		defer e.tg.mu.Unlock()
		return len(e.tg.asked)
	}
	untouched := func(what string) {
		t.Helper()
		if files, _ := os.ReadDir(box.root); len(files) != 0 {
			t.Errorf("%s: the machine was changed: %v", what, files)
		}
		if tokens := hostTokens(e.st, "box"); len(tokens) != 0 {
			t.Errorf("%s: a token was made: %+v", what, tokens)
		}
		if _, ok := e.st.MachineCollector("box"); ok {
			t.Errorf("%s: a record of a collector was kept", what)
		}
	}

	// who may: machines:write and machines:ssh, and Beacon's address set
	if _, _, err := e.st.CreateToken("reader", []string{"status:read", "machines:ssh"}, time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateToken("reader", func(tk *store.Token) error { tk.MachineAccess = store.AllMachines(); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.StartCollectorJob(ctx, Actor{Name: "reader", Via: "api", Key: "token:reader"}, install); !errors.Is(err, ErrForbidden) {
		t.Errorf("without machines:write: %v", err)
	}
	if _, err := e.g.StartCollectorJob(ctx, who, CollectorInput{Action: "upgrade", Machines: []string{"box"}}); !errors.Is(err, ErrBadInput) {
		t.Errorf("an unknown action: %v", err)
	}
	e.g.SetCollectors(CollectorDeps{PublicURL: func() string { return "" }, Binaries: bins})
	if _, err := e.g.StartCollectorJob(ctx, who, install); !errors.Is(err, ErrNoPublicURL) || ErrorCode(err) != "collector.no_address" {
		t.Errorf("without Beacon's address: %v", err)
	}
	e.g.SetCollectors(CollectorDeps{PublicURL: func() string { return "https://beacon.example.com/$(id)" }, Binaries: bins})
	if _, err := e.g.StartCollectorJob(ctx, who, install); !errors.Is(err, ErrNoPublicURL) {
		t.Errorf("an address with a shell's characters: %v", err)
	}
	if asked() != 0 {
		t.Fatalf("the machine was asked something before the installation was admitted: %d commands", asked())
	}
	e.g.SetCollectors(CollectorDeps{PublicURL: func() string { return "http://203.0.113.7:17006" }, Binaries: bins})

	// an account that is not root and has no sudo without a password: found out first, nothing changed
	for look, code := range map[string]string{
		"os=Linux arch=x86_64 root=no":                              "collector.no_root",
		"os=Linux arch=riscv64 root=yes systemd=yes":                "collector.unsupported",
		"os=Darwin arch=arm64 root=yes systemd=no":                  "collector.unsupported",
		"os=Linux arch=aarch64 root=sudo systemd=no":                "collector.unsupported",
		"os=Linux arch=x86_64 root=yes systemd=yes missing=useradd": "collector.unsupported",
	} {
		box.mu.Lock()
		box.look = look
		box.mu.Unlock()
		r := e.collectorJob(t, who, install)
		if r.State != "refused" || r.Code != code || !strings.Contains(r.Error, "nothing was changed") {
			t.Errorf("%s: %+v, want refused with %s", look, r, code)
		}
		untouched(look)
	}
	if bins.asked != 0 {
		t.Errorf("a binary was fetched for a machine that cannot take it: %d", bins.asked)
	}

	// a machine whose beacon-probe is a probe location's keeps it
	box.mu.Lock()
	box.look = "os=Linux arch=aarch64 root=sudo systemd=yes"
	box.mu.Unlock()
	probe, _, err := e.st.CreateSubjectToken("probe-lo1", "lo1", []string{"probe:write"}, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(box.root, "token"), []byte(probe+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{CollectorInstall, CollectorRemove} {
		r := e.collectorJob(t, who, CollectorInput{Action: action, Machines: []string{"box"}})
		if r.State != "refused" || r.Code != "collector.probe_location" || !strings.Contains(r.Error, "lo1") {
			t.Errorf("%s on a probe location: %+v", action, r)
		}
		if now, _ := os.ReadFile(filepath.Join(box.root, "token")); strings.TrimSpace(string(now)) != probe {
			t.Errorf("%s changed the probe location's token", action)
		}
	}
	_ = os.Remove(filepath.Join(box.root, "token"))

	// a binary Beacon cannot get: nothing is sent
	bins.err = ErrCollectorBinary
	if r := e.collectorJob(t, who, install); r.State != "refused" || r.Code != "collector.binary" {
		t.Errorf("without a binary: %+v", r)
	}
	untouched("without a binary")
	bins.err = nil

	// a first installation that fails leaves no token and no record
	if err := os.WriteFile(filepath.Join(box.root, "fail"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := e.collectorJob(t, who, install); r.State != "failed" || r.Code != "collector.failed" {
		t.Errorf("a first installation that fails: %+v", r)
	}
	_ = os.Remove(filepath.Join(box.root, "fail"))
	untouched("a first installation that failed")

	// an installed collector goes with its machine: the token is revoked; and forget removes without the machine
	if r := e.collectorJob(t, who, install); r.State != "ok" {
		t.Fatalf("the installation: %+v", r)
	}
	e.tg.mu.Lock()
	before := len(e.tg.asked)
	e.tg.mu.Unlock()
	if r := e.collectorJob(t, who, CollectorInput{Action: CollectorRemove, Machines: []string{"box"}, Forget: true}); r.State != "ok" {
		t.Fatalf("forgetting: %+v", r)
	}
	if asked() != before {
		t.Error("forgetting a collector asked the machine something")
	}
	if tokens := hostTokens(e.st, "box"); len(tokens) != 0 {
		t.Errorf("tokens after forgetting: %+v", tokens)
	}
	if _, err := os.Stat(filepath.Join(box.root, "beacon-probe")); err != nil {
		t.Error("forgetting touched the machine")
	}
	if r := e.collectorJob(t, who, install); r.State != "ok" {
		t.Fatalf("the installation: %+v", r)
	}
	if err := e.g.forget(Actor{Via: "cli"}, "box"); err != nil {
		t.Fatal(err)
	}
	if tokens := hostTokens(e.st, "box"); len(tokens) != 0 {
		t.Errorf("a removed machine's collector keeps its token: %+v", tokens)
	}
}

func TestCollectorScripts(t *testing.T) {
	t.Parallel()
	// the unit runs as an unprivileged account, without the memory limits, and reads the token from its file
	for _, want := range []string{"User=beacon-probe", "NoNewPrivileges=yes", "AmbientCapabilities=CAP_DAC_READ_SEARCH CAP_SYS_PTRACE CAP_NET_ADMIN\n", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH CAP_SYS_PTRACE CAP_NET_ADMIN\n", "-token-file /etc/beacon-probe/token", "${GATEWAY}"} {
		if !strings.Contains(collectorUnit, want) {
			t.Errorf("the unit lacks %q", want)
		}
	}
	for _, not := range []string{"MemoryMax", "MemoryHigh", "GOMEMLIMIT"} {
		if strings.Contains(collectorUnit, not) {
			t.Errorf("the unit has %s", not)
		}
	}
	// the installation's command has the script and its arguments, and never the token
	cmd := rootScript(collectorInstall, "/tmp/beacon-collector.abc", "00ff", "https://beacon.example.com", "new")
	if !strings.Contains(cmd, "sudo -n sh -c") || !strings.Contains(cmd, "'/tmp/beacon-collector.abc' '00ff' 'https://beacon.example.com' 'new'") {
		t.Errorf("the command: %s", cmd)
	}
	l := ownSecret(cmd, "lbt_secret")
	p, err := l.place(nil, nil)
	if err != nil || p.command != cmd || string(p.stdin) != "lbt_secret\n" || strings.Contains(string(p.kept), "lbt_secret") || strings.Contains(p.command, "lbt_secret") {
		t.Errorf("the token's place: %+v %v", p, err)
	}
	// the order of the installation: the SHA-256 is checked before the binary is first run, and that before
	// anything is put in place
	order := []string{`[ "$got" = "$sum" ]`, `"$work/beacon-probe" version`, `run -modules "$work/gateway.yml"`, "switched=1", `mv -f "$work/beacon-probe" "$bin"`, "systemctl restart beacon-probe.service ||"}
	at := -1
	for _, step := range order {
		i := strings.Index(collectorInstall, step)
		if i < 0 || i < at {
			t.Errorf("the installation has %q out of its place", step)
		}
		at = i
	}
	for _, g := range []string{"", "ftp://beacon.example.com", "https://beacon.example.com/a b", "https://beacon.example.com/$(id)", "https://"} {
		if _, err := collectorGateway(g); !errors.Is(err, ErrNoPublicURL) {
			t.Errorf("the address %q: %v", g, err)
		}
	}
	if g, err := collectorGateway(" https://beacon.example.com:8443/beacon/ "); err != nil || g != "https://beacon.example.com:8443/beacon" {
		t.Errorf("an address with a path: %q %v", g, err)
	}
}

// TestCollectorUnitIsTheShippedOne holds the unit Beacon installs over SSH to the one install.sh -machine
// installs, so that a machine has the same collector whichever way it got it.
func TestCollectorUnitIsTheShippedOne(t *testing.T) {
	file, err := os.ReadFile("../../deploy/probe/beacon-probe-machine.service")
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for line := range strings.SplitAfterSeq(string(file), "\n") {
		if !strings.HasPrefix(line, "#") {
			want.WriteString(line)
		}
	}
	if collectorUnit != want.String() {
		t.Errorf("collectorUnit is not deploy/probe/beacon-probe-machine.service without its comments:\n%s", collectorUnit)
	}
}
