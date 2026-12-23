package sshgate

import (
	"fmt"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// connectorExemption keeps sshd's penalties (OpenSSH 9.8 and later) off the machine's own address, from which every
// connection arrives on a machine behind NAT. An earlier sshd does not know it, and does not start with it.
const connectorExemption = "PerSourcePenaltyExemptList 127.0.0.1,::1"

// asRoot is lines to run on a machine as root, pasted or as a script, that end at the first one that fails: a group of
// their own, so that nothing after it runs and the shell they are pasted into stays.
func asRoot(lines string) string {
	return "(\nset -e\nPATH=$PATH:/usr/sbin:/sbin\n" + lines + ")\n"
}

// trustLines are the lines, for asRoot, that make m's accounts and have its sshd trust Beacon's certificate authority
// for them, and for no other (root included unless listed). A change of the accounts in Beacon takes them run again.
//
// They leave no configuration behind that sshd refuses, which would keep it from starting again and everybody out. What
// every sshd knows is written first and checked; when it is refused, what was there before is put back and nothing is
// reloaded. Then sshd itself is asked for connectorExemption, where it is wanted, and it is written only where that sshd
// takes it: a machine that an earlier script left with a line its sshd does not know is mended.
func (g *Gate) trustLines(m store.Machine) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "echo '%s' > /etc/ssh/beacon_ca.pub\n", g.CAPublicKey())
	for _, a := range m.AccountNames() {
		fmt.Fprintf(&sb, "id %s >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' %s\n", a, a)
	}
	fmt.Fprintf(&sb, `conf=/etc/ssh/sshd_config.d/beacon.conf
trust() { printf 'Match User %s\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n'; }
put() { cat > $conf.new && mv -f $conf.new $conf; }
mkdir -p /run/sshd 2>/dev/null || :  # sshd -t asks for it where sshd starts at the first connection
rm -f $conf.old
[ ! -f $conf ] || cp -p $conf $conf.old
trust | put
if ! why=$(sshd -t 2>&1); then
  if [ -f $conf.old ]; then mv -f $conf.old $conf; else rm -f $conf; fi
  case $(sshd -t 2>&1) in *PerSourcePenaltyExemptList*) trust | put;; esac
  echo "Stopped: sshd refuses its configuration and was not reloaded. Correct it, then run this again:" $(echo "$why" | tr -d '\r') >&2
  exit 1
fi
`, strings.Join(m.AccountNames(), ","))
	if m.Connector() {
		fmt.Fprintf(&sb, `if sshd -t -o '%[1]s' 2>/dev/null; then
  { echo '%[1]s'; trust; } | put
  sshd -t 2>/dev/null || trust | put
fi
`, connectorExemption)
	}
	sb.WriteString(`rm -f $conf.old
if systemctl is-active -q ssh 2>/dev/null; then systemctl reload ssh
elif systemctl is-active -q sshd 2>/dev/null; then systemctl reload sshd
else echo 'sshd is not running as the service ssh or sshd: it takes this when it starts'; fi
`)
	return sb.String()
}

// writeLines is a shell command that writes text to file, a line at a time: a here-document would not end where the
// script is copied with its lines indented, as the CLI prints it.
func writeLines(file, text string) string {
	return "printf '%s\\n' \\\n  '" + strings.Join(strings.Split(strings.TrimSuffix(text, "\n"), "\n"), "' \\\n  '") + "' > " + file + "\n"
}
