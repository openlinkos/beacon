//go:build !windows

package sshgate

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// setupBox is a stand-in for a machine that a setup script runs on: the directories it writes to, and the commands it
// calls. Its sshd refuses a configuration as a real one does: with the exemption unless it knows it, and any while
// something else in it is wrong.
type setupBox struct {
	dir     string
	knows   bool   // sshd is OpenSSH 9.8 or later
	broken  bool   // a line of the machine's own that no sshd takes
	service string // what systemd runs sshd as; empty: it is not running
	noUsers bool   // useradd fails
}

// oldConnectorConf is what the script before this one wrote on every machine behind NAT.
const oldConnectorConf = "PerSourcePenaltyExemptList 127.0.0.1,::1\nMatch User beacon,deploy\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n"

const trustConf = "Match User beacon,deploy\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n"

func newSetupBox(t *testing.T) *setupBox {
	t.Helper()
	b := &setupBox{dir: t.TempDir(), service: "ssh"}
	for _, d := range []string{"etc/ssh/sshd_config.d", "etc/systemd/system", "run", "bin"} {
		if err := os.MkdirAll(filepath.Join(b.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"sshd": `opt=
while [ $# -gt 0 ]; do [ "$1" != -o ] || { opt=$2; shift; }; shift; done
if [ -z "$KNOWS" ]; then case $opt in PerSourcePenalty*) echo 'command-line: line 0: Bad configuration option: PerSourcePenaltyExemptList' >&2; exit 1;; esac; fi
[ -d "$BOX/run/sshd" ] || { echo 'Missing privilege separation directory: /run/sshd' >&2; exit 255; }
for f in "$BOX"/etc/ssh/sshd_config.d/*.conf; do
  if [ -z "$KNOWS" ] && grep -q '^PerSourcePenalty' "$f" 2>/dev/null; then echo "$f: line 1: Bad configuration option: PerSourcePenaltyExemptList" >&2; bad=1; fi
done
[ -z "$BROKEN" ] || { printf '/etc/ssh/sshd_config: line 9: Bad configuration option: PermitRotLogin\r\n' >&2; bad=1; }
[ -z "$bad" ] || { echo '/etc/ssh/sshd_config: terminating, 1 bad configuration options' >&2; exit 255; }`,
		"systemctl": `echo "$*" >> "$BOX/systemctl"
case $1 in
is-active) [ -n "$SERVICE" ] && [ "$3" = "$SERVICE" ];;
reload) [ "$2" = "$SERVICE" ] || { echo "Unit $2.service not found." >&2; exit 5; };;
esac`,
		"id":         `exit 1`,
		"useradd":    `[ -z "$NOUSERS" ] || { echo 'useradd: cannot lock /etc/passwd' >&2; exit 1; }`,
		"chown":      `:`,
		"ssh-keygen": `while [ $# -gt 1 ]; do shift; done; echo key > "$1"`,
	} {
		if err := os.WriteFile(filepath.Join(b.dir, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// run runs the script on the box with a shell, and returns what it said and whether it ended well.
func (b *setupBox) run(t *testing.T, script string, shell ...string) (string, bool) {
	t.Helper()
	for _, p := range []string{"/etc/", "/run/"} {
		script = strings.ReplaceAll(script, p, b.dir+p)
	}
	flag := func(on bool) string {
		if on {
			return "1"
		}
		return ""
	}
	cmd := exec.Command(shell[0], shell[1:]...)
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = []string{"PATH=" + filepath.Join(b.dir, "bin") + ":/usr/bin:/bin", "BOX=" + b.dir, "KNOWS=" + flag(b.knows), "BROKEN=" + flag(b.broken), "SERVICE=" + b.service, "NOUSERS=" + flag(b.noUsers)}
	out, err := cmd.CombinedOutput()
	return strings.ReplaceAll(string(out), b.dir, ""), err == nil
}

// file is a file of the box, with its own paths as the machine has them; "-" when it is not there.
func (b *setupBox) file(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(b.dir, path))
	if os.IsNotExist(err) {
		return "-"
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), b.dir, "")
}

// TestSetupScriptLeavesSSHDThatStarts: whatever sshd the machine has, a setup script leaves no line in it that this
// sshd refuses, which would keep it from starting again; the exemption is written where it is known; and where the
// configuration is refused for a reason of the machine's own, what was there is kept, sshd is not reloaded, and nothing
// after it runs. A machine that the earlier script left with the bad line is mended.
func TestSetupScriptLeavesSSHDThatStarts(t *testing.T) {
	t.Parallel()
	e := setup(t)
	e.g.d.PublicAddress = "ssh.example.com:17002"
	accounts := []store.MachineAccount{{Name: "beacon"}, {Name: "deploy"}}
	nat := e.g.connectorSetup(store.Machine{Name: "nat-1", Address: store.ConnectorAddress, User: "beacon", Accounts: accounts}).Script
	dialled := store.Machine{Name: "web-1", Address: "192.0.2.7:22", User: "beacon", Accounts: accounts}
	natSetup := store.Machine{Name: "nat-1", Address: store.ConnectorAddress, User: "beacon", Accounts: accounts}
	const own = "Match User backup\n  PasswordAuthentication no\nMatch all\n"
	for _, tt := range []struct {
		name   string
		script string
		had    string // beacon.conf before; empty: none
		box    func(*setupBox)
		want   string // beacon.conf after
		fails  string // what it says as it stops; empty: it ends well
		reload string
	}{
		{"behind NAT, before 9.8", nat, "", func(*setupBox) {}, trustConf, "", "ssh"},
		{"behind NAT, 9.8", nat, "", func(b *setupBox) { b.knows = true }, oldConnectorConf, "", "ssh"},
		{"behind NAT, left with the bad line", nat, oldConnectorConf, func(*setupBox) {}, trustConf, "", "ssh"},
		{"behind NAT, run again on 9.8", nat, oldConnectorConf, func(b *setupBox) { b.knows = true }, oldConnectorConf, "", "ssh"},
		{"behind NAT, the machine's own mistake", nat, own, func(b *setupBox) { b.broken = true }, own, "PermitRotLogin", ""},
		{"behind NAT, the machine's own mistake on 9.8", nat, oldConnectorConf, func(b *setupBox) { b.broken, b.knows = true, true }, oldConnectorConf, "PermitRotLogin", ""},
		{"behind NAT, the machine's own mistake and the bad line", nat, oldConnectorConf, func(b *setupBox) { b.broken = true }, trustConf, "PermitRotLogin", ""},
		{"behind NAT, the machine's own mistake, nothing before", nat, "", func(b *setupBox) { b.broken = true }, "-", "PermitRotLogin", ""},
		{"behind NAT, sshd as sshd", nat, "", func(b *setupBox) { b.service = "sshd" }, trustConf, "", "sshd"},
		{"behind NAT, sshd starts at a connection", nat, "", func(b *setupBox) { b.service = "" }, trustConf, "", ""},
		{"behind NAT, no account made", nat, own, func(b *setupBox) { b.noUsers = true }, own, "cannot lock", ""},
		{"behind NAT, set up by Beacon", e.g.setupScript(natSetup), "", func(b *setupBox) { b.knows = true }, oldConnectorConf, "", "ssh"},
		{"dialled, before 9.8", e.g.setupScript(dialled), "", func(*setupBox) {}, trustConf, "", "ssh"},
		{"dialled, 9.8", e.g.setupScript(dialled), "", func(b *setupBox) { b.knows = true }, trustConf, "", "ssh"},
		{"dialled, the machine's own mistake", e.g.setupScript(dialled), own, func(b *setupBox) { b.broken = true }, own, "PermitRotLogin", ""},
		{"dialled, sshd as sshd", e.g.setupScript(dialled), "", func(b *setupBox) { b.service = "sshd" }, trustConf, "", "sshd"},
	} {
		// as a script, and pasted into root's shell as the CLI prints it, with its lines indented
		for how, shell := range map[string][]string{"script": {"sh", "-s"}, "pasted": {"bash", "--norc", "-i"}} {
			t.Run(tt.name+"/"+how, func(t *testing.T) {
				t.Parallel()
				script := tt.script
				if how == "pasted" {
					if _, err := exec.LookPath("bash"); err != nil {
						t.Skip("no bash")
					}
					script = "  " + strings.ReplaceAll(strings.TrimSuffix(script, "\n"), "\n", "\n  ") + "\n"
				}
				b := newSetupBox(t)
				tt.box(b)
				conf := filepath.Join(b.dir, "etc/ssh/sshd_config.d/beacon.conf")
				if tt.had != "" {
					if err := os.WriteFile(conf, []byte(tt.had), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				said, well := b.run(t, script, shell...)
				if well != (tt.fails == "") || !strings.Contains(said, tt.fails) || how == "script" && strings.Contains(said, "\r") { // a terminal would write over the line
					t.Errorf("ended well %v, said %q", well, said)
				}
				if got := b.file(t, "etc/ssh/sshd_config.d/beacon.conf"); got != tt.want {
					t.Errorf("beacon.conf %q, want %q\n%s", got, tt.want, said)
				}
				calls := strings.Split(b.file(t, "systemctl"), "\n")
				reloads := slices.DeleteFunc(slices.Clone(calls), func(c string) bool { return !strings.HasPrefix(c, "reload") })
				if want := map[bool][]string{true: {"reload " + tt.reload}, false: {}}[tt.reload != ""]; !slices.Equal(reloads, want) {
					t.Errorf("reloads %q, want %q", reloads, want)
				}
				if tt.script == nat {
					unit := b.file(t, "etc/systemd/system/beacon-connector.service")
					if started := slices.Contains(calls, "enable --now beacon-connector"); started != (tt.fails == "") || started != strings.Contains(unit, "[Service]\nUser="+connectorUser+"\nExecStart=/usr/bin/ssh -N -R") {
						t.Errorf("the connector started %v, its unit %q", started, unit)
					}
				}
				left, _ := filepath.Glob(filepath.Join(b.dir, "etc/ssh/sshd_config.d/*"))
				if len(left) > 1 || len(left) == 1 && left[0] != conf {
					t.Errorf("left behind %q", left)
				}
			})
		}
	}
}
