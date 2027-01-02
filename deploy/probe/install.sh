#!/bin/sh
# Installs or updates beacon-probe on this machine as the systemd service beacon-probe: the probe agent of a
# probe location, or with -machine the collector of a machine that is none.
#   sudo sh install.sh -gateway https://beacon.example.com -token-file edge-1.token [-version v0.3.0-rc.83]
#   sudo sh install.sh -machine -gateway https://beacon.example.com -token-file web-1.token
# The token comes from `beacon enroll probe <location id>` on the centre (printed once), or for a machine
# from `beacon enroll host <machine name>`; the file is moved into /etc/beacon-probe/token. A machine's
# collector needs no probe location: it probes nothing, and what it collects and how often is set in
# Beacon. Its unit (beacon-probe-machine.service) gives it the capabilities the security collection needs. The binary is downloaded from the GitHub release and checked against its
# SHA256SUMS; -binary FILE installs one you fetched yourself (a machine without access to GitHub). Idempotent:
# run it again to update the binary (a new -version) or the token; only what changed is replaced.
set -eu

version=v0.3.0-rc.83 # the release deploy/compose.yaml runs: the probe and the service go together
gateway=""
token=""
binary=""
machine=""
usage() {
  echo "usage: install.sh [-machine] -gateway URL -token-file FILE [-version vX.Y.Z] [-binary FILE]" >&2
  exit 2
}
while [ $# -gt 0 ]; do
  case "$1" in
    -gateway) gateway=${2:-}; shift 2 ;;
    -token-file) token=${2:-}; shift 2 ;;
    -version) version=${2:-}; shift 2 ;;
    -binary) binary=${2:-}; shift 2 ;;
    -machine) machine=1; shift ;;
    *) usage ;;
  esac
done
die() { printf 'install.sh: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" = 0 ] || die "run it as root"
command -v systemctl >/dev/null 2>&1 || die "this machine has no systemd; run beacon-probe agent your own way (see the unit for the command line)"
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "no release for $(uname -m); build beacon-probe yourself and pass -binary" ;;
esac
here=$(cd "$(dirname "$0")" && pwd)

# the account, the directories: the token readable by the agent's group only; the textfile directory for heartbeats
id beacon-probe >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin beacon-probe
install -d -m 0755 /opt/beacon-probe /opt/beacon-probe/bin /var/lib/beacon-probe /var/lib/beacon-probe/textfile
install -d -o root -g beacon-probe -m 0750 /etc/beacon-probe

changed=""
put() { # put SOURCE TARGET MODE [OWNER:GROUP]: install when it differs
  if ! cmp -s "$1" "$2"; then
    install -o "${4%%:*}" -g "${4#*:}" -m "$3" "$1" "$2"
    changed="$changed ${2##*/}"
  fi
}
if [ -n "$token" ]; then
  [ -s "$token" ] || die "the token file $token is empty or missing"
  put "$token" /etc/beacon-probe/token 0640 root:beacon-probe
fi
[ -s /etc/beacon-probe/token ] || die "no token: -token-file FILE, with the output of 'beacon enroll probe <id>' or, with -machine, 'beacon enroll host <name>'"
if [ -n "$gateway" ]; then
  t=$(mktemp)
  printf 'GATEWAY=%s\n' "$gateway" > "$t"
  put "$t" /etc/beacon-probe/agent.env 0640 root:beacon-probe
  rm -f "$t"
fi
[ -s /etc/beacon-probe/agent.env ] || die "no gateway: -gateway https://beacon.example.com"

# the binary, from the release unless given
fetch() { # fetch URL FILE
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    die "neither curl nor wget is installed; pass -binary FILE"
  fi
}
if [ -z "$binary" ]; then
  d=$(mktemp -d)
  v=${version#v}
  base="https://github.com/openlinkos/beacon/releases/download/$version"
  archive="beacon-probe_${v}_linux_${arch}.tar.gz"
  fetch "$base/SHA256SUMS" "$d/SHA256SUMS" || die "cannot download $base/SHA256SUMS"
  fetch "$base/$archive" "$d/$archive" || die "cannot download $base/$archive"
  (cd "$d" && grep " $archive\$" SHA256SUMS | sha256sum -c --status) || die "$archive does not match SHA256SUMS"
  tar -xzf "$d/$archive" -C "$d" beacon-probe
  binary="$d/beacon-probe"
fi
put "$binary" /opt/beacon-probe/bin/beacon-probe 0755 root:root
# the unit: a machine's collector keeps its kind when the script runs again without -machine
unit=beacon-probe.service
if [ -n "$machine" ] || grep -qs '^Description=Beacon collector' /etc/systemd/system/beacon-probe.service; then
  unit=beacon-probe-machine.service
  machine=1
fi
[ -f "$here/$unit" ] || die "$here/$unit is missing: it comes with install.sh"
put "$here/$unit" /etc/systemd/system/beacon-probe.service 0644 root:root
[ ! -f "$here/beacon-heartbeat" ] || put "$here/beacon-heartbeat" /usr/local/bin/beacon-heartbeat 0755 root:root
rm -rf "${d:-}"

systemctl daemon-reload
systemctl enable beacon-probe >/dev/null 2>&1
if [ -n "$changed" ]; then
  systemctl restart beacon-probe
fi
systemctl is-active --quiet beacon-probe || systemctl start beacon-probe

if [ "$(timedatectl show -p NTPSynchronized --value 2>/dev/null || echo unknown)" != yes ]; then
  echo "warning: the clock is not synchronised with NTP; results carry timestamps, so install chrony or enable systemd-timesyncd" >&2
fi

# the first push: the agent's own /metrics says when the gateway last accepted one
get() {
  if command -v curl >/dev/null 2>&1; then curl -fsS --max-time 3 "$1" 2>/dev/null; else wget -q -O - "$1" 2>/dev/null; fi
}
ok=0
i=0
while [ $i -lt 75 ]; do
  if get http://127.0.0.1:17009/metrics | grep -Eq '^beacon_probe_last_push_timestamp_seconds [1-9]'; then
    ok=1
    break
  fi
  sleep 2
  i=$((i + 1))
done
rss=$(ps -o rss= -p "$(systemctl show -p MainPID --value beacon-probe)" 2>/dev/null | awk '{ printf "%.0f MB resident", $1 / 1024 }' || true)
gw=$(sed -n 's/^GATEWAY=//p' /etc/beacon-probe/agent.env)
echo "$(hostname): beacon-probe $(/opt/beacon-probe/bin/beacon-probe version 2>/dev/null | head -n 1)${changed:+; installed:$changed}; ${rss:-running}"
if [ $ok = 1 ] && [ -n "$machine" ]; then
  echo "the gateway at $gw accepted the first push; what the collector collects and how often is set in Beacon"
elif [ $ok = 1 ]; then
  echo "the gateway at $gw accepted the first push; the location's results arrive every minute"
else
  die "no push accepted by $gw within 150 seconds: journalctl -u beacon-probe -n 50"
fi
