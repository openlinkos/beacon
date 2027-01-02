package sshgate

import "strings"

// What Beacon runs on a machine to install, upgrade and remove its collector. The layout is that of
// deploy/probe/install.sh, so that either may upgrade what the other installed: the binary in
// /opt/beacon-probe/bin, the token and the gateway's address in /etc/beacon-probe, the state in
// /var/lib/beacon-probe, the unit beacon-probe.service, the account beacon-probe.

// collectorPath is the PATH the scripts run with: an account's own may lack the system directories.
const collectorPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH\n"

// collectorUnit is the unit of a machine's collector: deploy/probe/beacon-probe-machine.service without its
// comments (TestCollectorUnitIsTheShippedOne), which say why each line is there. The account beacon-probe,
// with the three capabilities that only read, which the security collection needs, and no memory limit.
const collectorUnit = `[Unit]
Description=Beacon collector (beacon-probe)
Documentation=https://github.com/openlinkos/beacon
Wants=network-online.target
After=network-online.target

[Service]
User=beacon-probe
Group=beacon-probe
EnvironmentFile=/etc/beacon-probe/agent.env
Environment=GOGC=50
StateDirectory=beacon-probe/state
ExecStart=/opt/beacon-probe/bin/beacon-probe agent -gateway ${GATEWAY} -token-file /etc/beacon-probe/token \
  -state /var/lib/beacon-probe/state -textfile /var/lib/beacon-probe/textfile -listen 127.0.0.1:17009
Restart=always
RestartSec=10
OOMScoreAdjust=500
AmbientCapabilities=CAP_DAC_READ_SEARCH CAP_SYS_PTRACE CAP_NET_ADMIN
CapabilityBoundingSet=CAP_DAC_READ_SEARCH CAP_SYS_PTRACE CAP_NET_ADMIN
NoNewPrivileges=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
ProtectSystem=strict
ProtectHome=read-only

[Install]
WantedBy=multi-user.target
`

// rootScript runs a script with arguments as root: as it is for root, through sudo without a password for
// another account. The script and its arguments are words of the command; what is secret goes on its
// standard input.
func rootScript(body string, args ...string) string {
	const elevate = `if [ "$(id -u)" = 0 ]; then exec sh -c "$0" "$@"; else exec sudo -n sh -c "$0" "$@"; fi`
	q := make([]string, 0, len(args))
	for _, a := range args {
		q = append(q, quote(a))
	}
	return "sh -c " + quote(elevate) + " " + quote(collectorPath+body) + " beacon " + strings.Join(q, " ")
}

// collectorPreflight changes nothing until the machine can take a collector: it says who the account is
// (root: yes, sudo or no), the system and its architecture, whether systemd runs, which tools are missing,
// the SHA-256 of the token the machine has, whether its service runs and the version installed. Only then
// it makes the directory the binary is sent to, for the account alone, and names it (dir=). $1 is install
// or remove: a removal needs neither the architecture nor the directory.
const collectorPreflight = collectorPath + `echo "os=$(uname -s)"
echo "arch=$(uname -m)"
if [ "$(id -u)" = 0 ]; then r=; echo root=yes
elif sudo -n true 2>/dev/null; then r="sudo -n"; echo root=sudo
else echo root=no; exit 0; fi
if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then echo systemd=yes; else echo systemd=no; fi
for t in sha256sum useradd install mktemp; do command -v "$t" >/dev/null 2>&1 || echo "missing=$t"; done
echo "token=$($r sh -c 'if [ -s /etc/beacon-probe/token ]; then tr -d "\n" < /etc/beacon-probe/token | sha256sum | cut -c1-64; fi' 2>/dev/null)"
echo "unit=$($r systemctl is-active beacon-probe.service 2>/dev/null)"
if [ -x /opt/beacon-probe/bin/beacon-probe ]; then echo "installed=$(/opt/beacon-probe/bin/beacon-probe version 2>/dev/null | head -n 1 | cut -d' ' -f2)"; fi
[ "$1" = install ] || exit 0
case "$(uname -s) $(uname -m)" in "Linux x86_64" | "Linux aarch64" | "Linux arm64") ;; *) exit 0 ;; esac
command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ] || exit 0
command -v sha256sum >/dev/null 2>&1 && command -v useradd >/dev/null 2>&1 && command -v install >/dev/null 2>&1 || exit 0
d=$(umask 077 && mktemp -d /tmp/beacon-collector.XXXXXXXXXX) && echo "dir=$d"
`

// collectorDrop removes the directory $1 the binary was sent to, when the installation does not go on. It is
// one the preflight made, directly in /tmp: a name with more of a path in it is left alone.
const collectorDrop = `case "$1" in /tmp/beacon-collector.*/*) ;; /tmp/beacon-collector.*) rm -rf -- "$1" ;; esac`

// collectorInstall installs or upgrades the collector, as root. $1 is the directory the binary was sent to,
// $2 the binary's SHA-256, $3 Beacon's address, $4 new when the token is on the standard input and keep when
// the machine keeps the one it has. The order is: nothing is changed until the binary, copied to where only
// root writes, has the SHA-256 Beacon sent, runs on this machine, and is answered by Beacon from here, as
// the collector's account with the collector's token; then the files are put in place and the service is
// started. Whatever fails after that puts back what was there, and a machine that had no collector has none:
// no service, no file, no account. The token is written from the standard input to a file of mode 0600 that belongs to the
// collector's account, and is no word of any command.
const collectorInstall = `set -u
dir=$1 sum=$2 gateway=$3 token=$4
opt=/opt/beacon-probe etc=/etc/beacon-probe var=/var/lib/beacon-probe
bin=$opt/bin/beacon-probe unit=/etc/systemd/system/beacon-probe.service
say() { echo "collector: $*"; }
work= switched=0 ok=0 fresh=1 made_user=0 made_opt=0 was=
if [ -e "$bin" ] || [ -e "$unit" ] || [ -e "$etc" ]; then fresh=0; fi
was=$(systemctl is-active beacon-probe.service 2>/dev/null)
back() {
	[ "$switched" = 1 ] || return 0
	if [ "$fresh" = 1 ]; then
		systemctl disable --now beacon-probe.service >/dev/null 2>&1
		rm -rf "$unit" "$etc" "$var"
		systemctl daemon-reload >/dev/null 2>&1
		systemctl reset-failed beacon-probe.service >/dev/null 2>&1
		return 0
	fi
	for f in bin token env unit; do
		case $f in bin) to=$bin ;; token) to=$etc/token ;; env) to=$etc/agent.env ;; unit) to=$unit ;; esac
		if [ -e "$work/old.$f" ]; then cp -p "$work/old.$f" "$to.back" && mv -f "$to.back" "$to"; else rm -f "$to"; fi
	done
	systemctl daemon-reload >/dev/null 2>&1
	if [ "$was" = active ]; then systemctl restart beacon-probe.service >/dev/null 2>&1; else systemctl stop beacon-probe.service >/dev/null 2>&1; fi
	say "what was installed before is back in place"
}
end() {
	code=$?
	if [ "$ok" != 1 ]; then
		back
		if [ "$fresh" = 1 ]; then
			if [ "$made_user" = 1 ]; then userdel beacon-probe >/dev/null 2>&1; fi
			if [ "$made_opt" = 1 ]; then rm -rf "$opt"; fi
		fi
		[ "$code" != 0 ] || code=1
	fi
	[ -z "$work" ] || rm -rf "$work"
	case "$dir" in /tmp/beacon-collector.*/*) ;; /tmp/beacon-collector.*) rm -rf -- "$dir" ;; esac
	exit "$code"
}
trap end EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
fail() { echo "collector: $*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || fail "not root; nothing was changed"
case "$dir" in /tmp/beacon-collector.*/*) fail "no directory with the binary; nothing was changed" ;; /tmp/beacon-collector.*) ;; *) fail "no directory with the binary; nothing was changed" ;; esac
[ -f "$dir/beacon-probe" ] && [ ! -L "$dir/beacon-probe" ] || fail "the binary did not arrive; nothing was changed"

# the binary: copied to where only root writes, then checked there
[ -d "$opt" ] || made_opt=1
install -d -o root -g root -m 0755 "$opt" "$opt/bin" || fail "cannot make $opt; nothing was changed"
work=$(mktemp -d "$opt/.install.XXXXXXXXXX") || fail "cannot make a directory in $opt; nothing was changed"
chmod 0755 "$work"
cp -- "$dir/beacon-probe" "$work/beacon-probe" && chown root:root "$work/beacon-probe" && chmod 0755 "$work/beacon-probe" ||
	fail "cannot copy the binary; nothing was changed"
got=$(sha256sum < "$work/beacon-probe" | cut -c1-64)
[ "$got" = "$sum" ] || fail "the binary does not have the SHA-256 Beacon sent (want $sum, got $got); nothing was installed"
say "binary verified: sha256 $sum"

# the account, and a first run as it
if ! id beacon-probe >/dev/null 2>&1; then
	useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin beacon-probe || fail "cannot make the account beacon-probe; nothing was installed"
	made_user=1
fi
if runuser -u beacon-probe -- true >/dev/null 2>&1; then as() { runuser -u beacon-probe -- "$@"; }
elif setpriv --reuid beacon-probe --regid beacon-probe --clear-groups true >/dev/null 2>&1; then as() { setpriv --reuid beacon-probe --regid beacon-probe --clear-groups "$@"; }
else as() { "$@"; }; fi
version=$(as "$work/beacon-probe" version 2>/dev/null | head -n 1 | cut -d' ' -f2)
[ -n "$version" ] || fail "the binary does not run on this machine; nothing was installed"

# the token: from the standard input to a file of the collector's account alone, or the one the machine has
if [ "$token" = new ]; then
	(umask 077 && cat > "$work/token") || fail "the token did not arrive; nothing was installed"
	[ -s "$work/token" ] || fail "the token did not arrive; nothing was installed"
	chown beacon-probe:beacon-probe "$work/token" && chmod 0600 "$work/token" || fail "cannot prepare the token; nothing was installed"
	secrets=$work
else
	[ -s "$etc/token" ] || fail "the machine has no token to keep; nothing was installed"
	secrets=$etc
fi

# Beacon's address, asked from this machine as the collector will: with the binary, as its account, with its token
printf 'modules:\n  gateway:\n    prober: http\n    timeout: 10s\n    http: {valid_status_codes: [200, 403], follow_redirects: false, bearer_token_file: token}\n' > "$work/gateway.yml" &&
	chmod 0644 "$work/gateway.yml" || fail "cannot write in $work; nothing was installed"
if ! said=$(as "$work/beacon-probe" run -modules "$work/gateway.yml" -secrets-dir "$secrets" gateway "$gateway/api/v1/agent" 2>&1); then
	fail "Beacon does not take the collector at $gateway from this machine ($(printf '%s\n' "$said" | tail -n 1)); nothing was installed"
fi
say "Beacon answers at $gateway"

# what is there now, to put back should a step fail
if [ "$fresh" = 0 ]; then
	for f in bin token env unit; do
		case $f in bin) from=$bin ;; token) from=$etc/token ;; env) from=$etc/agent.env ;; unit) from=$unit ;; esac
		if [ -e "$from" ]; then (umask 077 && cp -p "$from" "$work/old.$f") || fail "cannot keep a copy of $from; nothing was installed"; fi
	done
fi

switched=1
install -d -o root -g root -m 0755 "$var" "$var/textfile" || fail "cannot make $var"
install -d -o root -g beacon-probe -m 0750 "$etc" || fail "cannot make $etc"
if [ "$token" = new ]; then
	mv -f "$work/token" "$etc/token" || fail "cannot write the token"
else
	chown beacon-probe:beacon-probe "$etc/token" && chmod 0600 "$etc/token" || fail "cannot set the token's mode"
fi
(umask 027 && printf 'GATEWAY=%s\n' "$gateway" > "$etc/agent.env.new") && chgrp beacon-probe "$etc/agent.env.new" && mv -f "$etc/agent.env.new" "$etc/agent.env" ||
	fail "cannot write $etc/agent.env"
mv -f "$work/beacon-probe" "$bin" || fail "cannot put the binary in place"
cat > "$unit.new" <<'BEACON_UNIT' && chmod 0644 "$unit.new" && mv -f "$unit.new" "$unit" || fail "cannot write $unit"
` + collectorUnit + `BEACON_UNIT
systemctl daemon-reload || fail "systemctl daemon-reload failed"
systemctl enable beacon-probe.service >/dev/null 2>&1 || fail "cannot enable beacon-probe.service"
systemctl restart beacon-probe.service || fail "beacon-probe.service did not start: $(journalctl -u beacon-probe.service -n 5 --no-pager -o cat 2>/dev/null | tail -n 5)"
i=0
while [ "$i" -lt 5 ]; do
	sleep 1
	systemctl is-active --quiet beacon-probe.service || fail "beacon-probe.service did not stay up: $(journalctl -u beacon-probe.service -n 5 --no-pager -o cat 2>/dev/null | tail -n 5)"
	i=$((i + 1))
done
ok=1
say "installed $version as beacon-probe.service, which runs as the account beacon-probe"
`

// collectorRemove stops the collector's service and removes what the installation made: the unit, the binary,
// the token and the state, and the account. It says removed only when nothing of it is left.
const collectorRemove = `set -u
unit=/etc/systemd/system/beacon-probe.service
[ "$(id -u)" = 0 ] || { echo "collector: not root; nothing was changed" >&2; exit 1; }
systemctl disable --now beacon-probe.service >/dev/null 2>&1
if systemctl is-active --quiet beacon-probe.service; then echo "collector: beacon-probe.service does not stop; nothing was removed" >&2; exit 1; fi
rm -f "$unit"
systemctl daemon-reload >/dev/null 2>&1
systemctl reset-failed beacon-probe.service >/dev/null 2>&1
rm -rf /opt/beacon-probe /etc/beacon-probe /var/lib/beacon-probe
if id beacon-probe >/dev/null 2>&1; then userdel beacon-probe >/dev/null 2>&1; fi
left=
for f in "$unit" /opt/beacon-probe /etc/beacon-probe /var/lib/beacon-probe; do [ ! -e "$f" ] || left="$left $f"; done
if [ -n "$left" ]; then echo "collector: could not remove$left" >&2; exit 1; fi
echo "collector: removed the service, its files and the account beacon-probe"
`
