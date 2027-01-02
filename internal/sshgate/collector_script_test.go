package sshgate

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The scripts themselves, run by this machine's sh on a directory that stands for a machine's file system: their
// paths are moved under it, and the commands that need root or systemd (id, useradd, systemctl, chown, install)
// are stand-ins that keep to it. What they do to files, in which order, and what they leave after a failure
// is the scripts' own.

type scriptBox struct {
	t     *testing.T
	root  string // the machine's file system
	stubs string
}

var unmoved = regexp.MustCompile(`[^@A-Za-z0-9_.-]/(opt|etc|var|run)/`)

// moved is a script with the machine's paths under the box's root. It fails the test when a path of the
// machine's is left where it was.
func (b *scriptBox) moved(body string) string {
	b.t.Helper()
	body = strings.TrimPrefix(body, collectorPath)
	body = strings.NewReplacer(
		"/etc/systemd/system/beacon-probe.service", "@ROOT@/etc/systemd/system/beacon-probe.service",
		"/etc/beacon-probe", "@ROOT@/etc/beacon-probe", "/opt/beacon-probe", "@ROOT@/opt/beacon-probe",
		"/var/lib/beacon-probe", "@ROOT@/var/lib/beacon-probe", "/run/systemd/system", "@ROOT@/run/systemd/system",
	).Replace(body)
	if at := unmoved.FindString(body); at != "" {
		b.t.Fatalf("the script names %q, which is not moved under the test's directory", at)
	}
	return strings.ReplaceAll(body, "@ROOT@", b.root)
}

const (
	stubID = `case "$1" in -u) cat "$BOX/uid" ;; beacon-probe) [ -e "$BOX/user" ] ;; *) exit 1 ;; esac`
	// systemctl: the service is active while $BOX/active is there; nostart makes a start fail, dies one that
	// does not last.
	stubSystemctl = `echo "$*" >> "$BOX/systemctl.log"
case "$1" in
is-active) if [ -e "$BOX/active" ]; then [ "$2" = --quiet ] || echo active; exit 0; fi; [ "$2" = --quiet ] || echo inactive; exit 3 ;;
restart) [ ! -e "$BOX/nostart" ] || exit 1; if [ -e "$BOX/dies" ]; then rm -f "$BOX/active"; else : > "$BOX/active"; fi ;;
stop) rm -f "$BOX/active" ;;
disable) rm -f "$BOX/active" ;;
esac
exit 0`
	stubInstall = `while [ $# -gt 0 ]; do case "$1" in -d) shift ;; -o | -g | -m) shift 2 ;; *) mkdir -p "$1" || exit 1; shift ;; esac; done`
	stubSha     = `if [ -x /usr/bin/sha256sum ]; then exec /usr/bin/sha256sum "$@"; elif [ -x /sbin/sha256sum ]; then exec /sbin/sha256sum "$@"; else exec shasum -a 256 "$@"; fi`
	stubUname   = `case "$1" in -s) cat "$BOX/os" ;; -m) cat "$BOX/arch" ;; esac`
	// the collector: its version, and the check of Beacon's address, which needs the token where it is told
	fakeProbe = `#!/bin/sh
case "$1" in
version) echo "beacon-probe VERSION (test)" ;;
run)
	echo "$*" >> "$BOX/probe.log"
	[ "$2" = -modules ] && [ "$4" = -secrets-dir ] && [ -s "$5/token" ] || { echo "failed: config: no token" >&2; exit 1; }
	grep -q 'bearer_token_file: token' "$3" || { echo "failed: config: no token in the module" >&2; exit 1; }
	cat "$5/token" > "$BOX/token.sent"
	[ ! -e "$BOX/unreachable" ] || { echo "failed: connect: connection refused" >&2; exit 1; }
	;;
esac
`
)

func newScriptBox(t *testing.T) *scriptBox {
	t.Helper()
	needShell(t)
	b := &scriptBox{t: t, root: t.TempDir(), stubs: t.TempDir()}
	for name, body := range map[string]string{
		"id": stubID, "systemctl": stubSystemctl, "install": stubInstall, "sha256sum": stubSha, "uname": stubUname,
		"useradd": `: > "$BOX/user"`, "userdel": `rm -f "$BOX/user"`, "chown": `exit 0`, "chgrp": `exit 0`, "runuser": `exit 1`, "setpriv": `exit 1`,
		"sleep": `exit 0`, "journalctl": `echo "probe: cannot read its token"`, "sudo": `[ -e "$BOX/sudo" ] || exit 1; shift; exec "$@"`,
	} {
		if err := os.WriteFile(filepath.Join(b.stubs, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.set("uid", "0")
	b.set("os", "Linux")
	b.set("arch", "x86_64")
	for _, dir := range []string{"run/systemd/system", "etc/systemd/system"} { // as a machine that runs systemd has them
		if err := os.MkdirAll(filepath.Join(b.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func (b *scriptBox) path(name string) string { return filepath.Join(b.root, name) }

func (b *scriptBox) set(name, content string) {
	b.t.Helper()
	if err := os.WriteFile(b.path(name), []byte(content+"\n"), 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *scriptBox) unset(name string) { _ = os.Remove(b.path(name)) }

func (b *scriptBox) read(name string) string {
	data, err := os.ReadFile(b.path(name))
	if err != nil {
		return ""
	}
	return string(data)
}

func (b *scriptBox) has(name string) bool {
	_, err := os.Lstat(b.path(name))
	return err == nil
}

// run runs a script as the machine would, and answers its output, its errors and whether it succeeded.
func (b *scriptBox) run(body, stdin string, args ...string) (string, string, bool) {
	b.t.Helper()
	cmd := exec.Command("sh", append([]string{"-c", b.moved(body), "beacon"}, args...)...)
	cmd.Env = append(os.Environ(), "BOX="+b.root, "PATH="+b.stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(stdin)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	return out.String(), errs.String(), err == nil
}

// look runs the preflight and answers what it says, by key.
func (b *scriptBox) look(action string) map[string]string {
	b.t.Helper()
	out, errs, ok := b.run(collectorPreflight, "", action)
	if !ok {
		b.t.Fatalf("the preflight failed: %s%s", out, errs)
	}
	said := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			said[k] = v
		}
	}
	return said
}

// send is the preflight's directory with a collector of a version in it, and the SHA-256 of that.
func (b *scriptBox) send(version string) (dir, sum string) {
	b.t.Helper()
	dir = b.look(CollectorInstall)["dir"]
	if !collectorDir.MatchString(dir) {
		b.t.Fatalf("the preflight named the directory %q", dir)
	}
	b.t.Cleanup(func() { _ = os.RemoveAll(dir) })
	bin := []byte(strings.ReplaceAll(fakeProbe, "VERSION", version))
	if err := os.WriteFile(filepath.Join(dir, "beacon-probe"), bin, 0o600); err != nil {
		b.t.Fatal(err)
	}
	return dir, sumOf(bin)
}

// nothing fails the test when the machine has anything of a collector.
func (b *scriptBox) nothing(why string) {
	b.t.Helper()
	for _, name := range []string{"opt/beacon-probe", "etc/beacon-probe", "var/lib/beacon-probe", "etc/systemd/system/beacon-probe.service", "user", "active"} {
		if b.has(name) {
			b.t.Errorf("%s: the machine has %s", why, name)
		}
	}
}

const (
	pBin   = "opt/beacon-probe/bin/beacon-probe"
	pToken = "etc/beacon-probe/token"
	pEnv   = "etc/beacon-probe/agent.env"
	pUnit  = "etc/systemd/system/beacon-probe.service"
)

func TestCollectorScriptsParse(t *testing.T) {
	t.Parallel()
	needShell(t)
	for name, body := range map[string]string{"preflight": collectorPreflight, "drop": collectorDrop, "install": collectorPath + collectorInstall,
		"remove": collectorPath + collectorRemove} {
		if out, err := exec.Command("sh", "-n", "-c", body).CombinedOutput(); err != nil {
			t.Errorf("sh does not parse the %s script: %v\n%s", name, err, out)
		}
	}
}

func TestCollectorPreflightScript(t *testing.T) {
	t.Parallel()
	b := newScriptBox(t)

	// an account that is not root and has no sudo without a password: said, and nothing more is done
	b.set("uid", "1000")
	said := b.look(CollectorInstall)
	if said["root"] != "no" || said["dir"] != "" || said["os"] != "Linux" || said["arch"] != "x86_64" {
		t.Errorf("no root: %v", said)
	}
	if _, has := said["systemd"]; has {
		t.Errorf("the look went on without root: %v", said)
	}
	b.set("sudo", "")
	if said = b.look(CollectorInstall); said["root"] != "sudo" || said["systemd"] != "yes" || !collectorDir.MatchString(said["dir"]) {
		t.Errorf("sudo without a password: %v", said)
	}
	_ = os.RemoveAll(said["dir"])
	b.set("uid", "0")

	// what cannot take a collector gets no directory
	for what, change := range map[string]func(){
		"another system":       func() { b.set("os", "Darwin") },
		"another architecture": func() { b.set("arch", "riscv64") },
		"no systemd":           func() { _ = os.RemoveAll(b.path("run/systemd/system")) },
	} {
		change()
		if said := b.look(CollectorInstall); said["dir"] != "" || said["root"] != "yes" {
			t.Errorf("%s: %v", what, said)
		}
		b.set("os", "Linux")
		b.set("arch", "x86_64")
		_ = os.MkdirAll(b.path("run/systemd/system"), 0o755)
	}

	// a machine that can: a directory of the account's alone; a removal needs none
	said = b.look(CollectorInstall)
	fi, err := os.Stat(said["dir"])
	if err != nil || fi.Mode().Perm() != 0o700 || said["token"] != "" || said["unit"] != "inactive" || said["systemd"] != "yes" {
		t.Errorf("a machine that can take a collector: %v, its directory %v %v", said, fi, err)
	}
	_ = os.RemoveAll(said["dir"])
	if said = b.look(CollectorRemove); said["dir"] != "" || said["root"] != "yes" {
		t.Errorf("before a removal: %v", said)
	}

	// the drop removes such a directory and no other
	keep := t.TempDir()
	dir := b.look(CollectorInstall)["dir"]
	for _, d := range []string{keep, dir + "/../" + filepath.Base(keep), "/tmp/beacon-collector.x/../../" + keep} {
		b.run(collectorDrop, "", d)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("the drop removed a directory that is not the preflight's")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Error("the drop followed a path out of /tmp and back")
	}
	b.run(collectorDrop, "", dir)
	if _, err := os.Stat(dir); err == nil {
		t.Error("the drop left the preflight's directory")
	}
}

func TestCollectorInstallScript(t *testing.T) {
	t.Parallel()
	b := newScriptBox(t)
	const gateway = "https://beacon.example.com"

	// not root: nothing
	b.set("uid", "1000")
	if _, errs, ok := b.run(collectorInstall, "lbt_one\n", "/tmp/beacon-collector.aaaaaaaaaa", "00", gateway, "new"); ok || !strings.Contains(errs, "not root") {
		t.Errorf("not root: %s", errs)
	}
	b.set("uid", "0")
	b.nothing("not root")

	// a binary that is not what Beacon sent is not run, and nothing is left
	dir, _ := b.send("1.0.0")
	_, errs, ok := b.run(collectorInstall, "lbt_one\n", dir, strings.Repeat("0", 64), gateway, "new")
	if ok || !strings.Contains(errs, "does not have the SHA-256 Beacon sent") || !strings.Contains(errs, "nothing was installed") {
		t.Errorf("a binary with another SHA-256: %v %s", ok, errs)
	}
	b.nothing("a binary with another SHA-256")
	if b.has("probe.log") || b.has("token.sent") {
		t.Error("a binary that was not verified was run")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the directory of a refused binary stands")
	}

	// Beacon is not reached from the machine: nothing is installed, and the account made for the check goes
	dir, sum := b.send("1.0.0")
	b.set("unreachable", "")
	_, errs, ok = b.run(collectorInstall, "lbt_one\n", dir, sum, gateway, "new")
	if ok || !strings.Contains(errs, "Beacon does not take the collector at "+gateway+" from this machine (failed: connect: connection refused); nothing was installed") {
		t.Errorf("Beacon not reached: %v %s", ok, errs)
	}
	b.nothing("Beacon not reached")
	if got := b.read("probe.log"); !strings.Contains(got, "gateway "+gateway+"/api/v1/agent") {
		t.Errorf("what the check asked: %q", got)
	}
	if b.read("token.sent") != "lbt_one\n" {
		t.Errorf("the check went without the collector's token: %q", b.read("token.sent"))
	}
	b.unset("unreachable")
	if b.has("systemctl.log") && strings.Contains(b.read("systemctl.log"), "restart") {
		t.Errorf("a service was started: %s", b.read("systemctl.log"))
	}

	// a service that does not start on a machine that had none: nothing is left
	dir, sum = b.send("1.0.0")
	b.set("nostart", "")
	_, errs, ok = b.run(collectorInstall, "lbt_one\n", dir, sum, gateway, "new")
	if ok || !strings.Contains(errs, "beacon-probe.service did not start: probe: cannot read its token") {
		t.Errorf("a service that does not start: %v %s", ok, errs)
	}
	b.nothing("a service that does not start")
	b.unset("nostart")

	// the first installation
	dir, sum = b.send("1.0.0")
	out, errs, ok := b.run(collectorInstall, "lbt_one\n", dir, sum, gateway, "new")
	if !ok || !strings.Contains(out, "collector: binary verified: sha256 "+sum) || !strings.Contains(out, "collector: Beacon answers at "+gateway) ||
		!strings.Contains(out, "collector: installed 1.0.0 as beacon-probe.service") {
		t.Fatalf("the installation: %v\n%s%s", ok, out, errs)
	}
	if strings.Contains(out+errs, "lbt_one") {
		t.Error("the script printed the token")
	}
	if fi, err := os.Stat(b.path(pToken)); err != nil || fi.Mode().Perm() != 0o600 || b.read(pToken) != "lbt_one\n" {
		t.Errorf("the token's file: %v %v %q", fi, err, b.read(pToken))
	}
	if fi, err := os.Stat(b.path(pEnv)); err != nil || fi.Mode().Perm() != 0o640 || b.read(pEnv) != "GATEWAY="+gateway+"\n" {
		t.Errorf("agent.env: %v %v %q", fi, err, b.read(pEnv))
	}
	if fi, err := os.Stat(b.path(pBin)); err != nil || fi.Mode().Perm() != 0o755 || !strings.Contains(b.read(pBin), "1.0.0") {
		t.Errorf("the binary: %v %v", fi, err)
	}
	if got, want := b.read(pUnit), b.moved(collectorUnit); got != want {
		t.Errorf("the unit:\n%s\nwant\n%s", got, want)
	}
	if !b.has("user") || !b.has("active") || !b.has("var/lib/beacon-probe/textfile") {
		t.Error("the account, the service or the state directory is missing")
	}
	if log := b.read("systemctl.log"); !strings.Contains(log, "daemon-reload\nenable beacon-probe.service\nrestart beacon-probe.service\n") {
		t.Errorf("systemctl was asked: %s", log)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the directory the binary was sent to stands")
	}
	if left, _ := filepath.Glob(b.path("opt/beacon-probe/.install.*")); len(left) > 0 {
		t.Errorf("the installation left %v", left)
	}

	// the preflight of a machine that has one: the SHA-256 of its token, its service, its version
	tokenSum := sumOf([]byte("lbt_one"))
	if said := b.look(CollectorRemove); said["token"] != tokenSum || said["unit"] != "active" || said["installed"] != "1.0.0" {
		t.Errorf("the look at a machine with a collector: %v, want the token %s", said, tokenSum)
	}

	// an upgrade that keeps the token: nothing comes on the standard input
	dir, sum = b.send("1.1.0")
	out, errs, ok = b.run(collectorInstall, "", dir, sum, gateway+"/beacon", "keep")
	if !ok || !strings.Contains(out, "installed 1.1.0") {
		t.Fatalf("the upgrade: %v\n%s%s", ok, out, errs)
	}
	if b.read(pToken) != "lbt_one\n" || !strings.Contains(b.read(pBin), "1.1.0") || b.read(pEnv) != "GATEWAY="+gateway+"/beacon\n" || b.read("token.sent") != "lbt_one\n" {
		t.Errorf("after the upgrade: token %q, env %q, checked with %q", b.read(pToken), b.read(pEnv), b.read("token.sent"))
	}

	// an upgrade whose service does not stay up puts back the binary, the token, the address and the unit
	dir, sum = b.send("2.0.0")
	b.set("dies", "")
	unit := b.read(pUnit)
	b.set(pUnit, "# the unit someone changed")
	out, errs, ok = b.run(collectorInstall, "lbt_two\n", dir, sum, gateway, "new")
	if ok || !strings.Contains(errs, "beacon-probe.service did not stay up") || !strings.Contains(out, "what was installed before is back in place") {
		t.Fatalf("an upgrade that does not stay up: %v\n%s%s", ok, out, errs)
	}
	if b.read(pToken) != "lbt_one\n" || !strings.Contains(b.read(pBin), "1.1.0") || b.read(pEnv) != "GATEWAY="+gateway+"/beacon\n" || b.read(pUnit) != "# the unit someone changed\n" {
		t.Errorf("after the failed upgrade: token %q, env %q, unit %q", b.read(pToken), b.read(pEnv), b.read(pUnit))
	}
	if fi, err := os.Stat(b.path(pToken)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the token's file after it was put back: %v %v", fi, err)
	}
	if !b.has("user") {
		t.Error("a failed upgrade removed the account")
	}
	if left, _ := filepath.Glob(b.path("opt/beacon-probe/.install.*")); len(left) > 0 {
		t.Errorf("the failed upgrade left %v, with the new token in it", left)
	}
	if log := b.read("systemctl.log"); !strings.HasSuffix(log, "daemon-reload\nrestart beacon-probe.service\n") {
		t.Errorf("the service that ran before was not started again: %s", log)
	}
	b.unset("dies")
	b.set(pUnit, strings.TrimSuffix(unit, "\n"))

	// an upgrade with a new token, which is checked before the old one goes
	dir, sum = b.send("2.0.0")
	if out, errs, ok = b.run(collectorInstall, "lbt_two\n", dir, sum, gateway, "new"); !ok {
		t.Fatalf("the upgrade with a new token: %s%s", out, errs)
	}
	if b.read(pToken) != "lbt_two\n" || b.read("token.sent") != "lbt_two\n" || !strings.Contains(b.read(pBin), "2.0.0") {
		t.Errorf("after the upgrade with a new token: %q, checked with %q", b.read(pToken), b.read("token.sent"))
	}
	// keeping a token the machine does not have is refused before anything changes
	b.unset(pToken)
	dir, sum = b.send("2.1.0")
	if _, errs, ok = b.run(collectorInstall, "", dir, sum, gateway, "keep"); ok || !strings.Contains(errs, "no token to keep") || !strings.Contains(b.read(pBin), "2.0.0") {
		t.Errorf("keeping a token that is not there: %v %s", ok, errs)
	}
	// a directory that is not the preflight's is not taken
	if _, errs, ok = b.run(collectorInstall, "", "/tmp/beacon-collector.x/../../etc", sum, gateway, "keep"); ok || !strings.Contains(errs, "no directory with the binary") {
		t.Errorf("a directory with a path in its name: %v %s", ok, errs)
	}

	// removal: the service, the files and the account
	out, errs, ok = b.run(collectorRemove, "")
	if !ok || !strings.Contains(out, "collector: removed the service, its files and the account beacon-probe") {
		t.Fatalf("the removal: %v\n%s%s", ok, out, errs)
	}
	b.nothing("after the removal")
	if out, _, ok = b.run(collectorRemove, ""); !ok || !strings.Contains(out, "removed") {
		t.Errorf("removing what is not there: %v %s", ok, out)
	}
	b.set("uid", "1000")
	if _, errs, ok = b.run(collectorRemove, ""); ok || !strings.Contains(errs, "not root") {
		t.Errorf("a removal that is not root: %v %s", ok, errs)
	}
}
