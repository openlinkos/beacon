#!/usr/bin/env bash
# The real trial of a machine's collector, on a disposable Linux runner with Docker, Go, curl, jq and openssl (a
# GitHub Actions ubuntu runner): Beacon and beacon-probe built from this checkout and started on the runner, a
# container with systemd and sshd registered as a machine, and through the REST API its collector installed,
# heard, upgraded, stopped (MachineDown), started again and removed. It prints what it saw at each step and stops
# at the first that fails.
#   bash scripts/collector-install-trial.sh
# What it does not exercise: a machine of another architecture than the runner's (the release download), a
# machine without systemd, and a gateway that is not reached.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=../deploy/smoke-common.sh
source "$root/deploy/smoke-common.sh"
test "$(uname -s)" = Linux || { echo 'This trial needs a Linux runner with Docker.' >&2; exit 1; }
docker info >/dev/null
for tool in go curl jq openssl; do command -v "$tool" >/dev/null || { echo "This trial needs $tool." >&2; exit 1; }; done

umask 077
work=$(mktemp -d "${RUNNER_TEMP:-/tmp}/beacon-collector-trial.XXXXXX")
start=$SECONDS
machine=beacon-trial-machine
store=beacon-trial-victoriametrics
host=$(docker network inspect bridge --format '{{(index .IPAM.Config 0).Gateway}}')
url=http://$host:17001 # where the machine reaches Beacon: the runner's address on Docker's bridge
export BEACON_DATA_DIR=$work/data

cleanup() {
  local result=$?
  if ((result != 0)); then
    echo '--- Beacon, the last lines' >&2
    tail -n 60 "$work/beacon.log" >&2 || true
    echo '--- the machine: the unit and its journal' >&2
    docker exec "$machine" systemctl status beacon-probe.service --no-pager >&2 2>&1 || true
    docker exec "$machine" journalctl -u beacon-probe.service -n 30 --no-pager >&2 2>&1 || true
    if [[ -n "${last_job:-}" ]]; then
      echo "--- job $last_job" >&2
      api GET "/jobs/$last_job" | jq . >&2 || true
    fi
  fi
  if [[ -s "$work/beacon.pid" ]]; then kill "$(cat "$work/beacon.pid")" 2>/dev/null || true; fi
  docker rm -f "$machine" "$store" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# 1. Beacon and beacon-probe from this checkout, side by side, as the image has them: the collector a machine of
#    the runner's architecture is sent is the file beside beacon.
mkdir -p "$work/bin" "$BEACON_DATA_DIR"
if [[ ! -e "$root/internal/web/static/workspace/index.html" ]]; then (cd "$root" && sh scripts/build-workspace.sh >/dev/null); fi
for command in beacon beacon-probe; do
  (cd "$root" && CGO_ENABLED=0 go build -trimpath -o "$work/bin/$command" \
    -ldflags "-X github.com/openlinkos/beacon/internal/version.Version=0.0.0-trial" "./cmd/$command")
done
probe_sum=$(sha256sum < "$work/bin/beacon-probe" | cut -c1-64)
passed "Built beacon and beacon-probe (sha256 $probe_sum)"

# 2. The metrics store and Beacon.
vm_image=$(sed -n 's/^ *image: \(victoriametrics\/victoria-metrics:[^ ]*\).*/\1/p' "$root/deploy/compose.yaml")
docker run -d --name "$store" -p 127.0.0.1:18428:8428 "$vm_image" -storageDataPath=/storage -retentionPeriod=1d >/dev/null
BEACON_PUBLIC_URL=$url BEACON_VM_URL=http://127.0.0.1:18428 BEACON_BUILTIN_PROBE=off \
  "$work/bin/beacon" serve -data-dir "$BEACON_DATA_DIR" > "$work/beacon.log" 2>&1 &
echo $! > "$work/beacon.pid"
beacon_up() { curl -fsS -o /dev/null "$url/healthz"; }
wait_for 'Beacon is up' 60 beacon_up

setup=$("$work/bin/beacon" setup 2>/dev/null)
link="/api/v1/links/${setup##*code=}"
password=$(openssl rand -hex 20)
account=$(jq -nc --arg password "$password" '{username: "first-person", display_name: "First Person", password: $password,
  language: "en", timezone: "Europe/London"}')
curl -fsS -o /dev/null -H "Origin: $url" -H 'Content-Type: application/json' --data "$account" "$url$link"
# An agent of that person with the owner role, as one that looks after the machines has: its token in a file, and
# in no line this prints.
"$work/bin/beacon" agent add trial -owner first-person -role owner -machines all > "$work/agent-token" 2>/dev/null
printf '::add-mask::%s\n' "$(cat "$work/agent-token")"
api() {
  local method=$1 path=$2
  shift 2
  curl -fsS --max-time 30 -X "$method" -H "Authorization: Bearer $(cat "$work/agent-token")" \
    -H 'Content-Type: application/json' "$@" "$url/api/v1$path"
}
api GET /me | jq -c '{name, role, machine_access}' | sed 's/^/    /'
passed 'The first account is an owner, and its agent has a token'

# 3. The machine: a container that runs systemd and sshd, with an account that runs sudo without a password (ops)
#    and one that does not (plain), and Beacon's certificates trusted.
"$work/bin/beacon" machine ca > "$work/ca.pub"
mkdir "$work/image"
install -m 0644 "$work/ca.pub" "$work/image/beacon_ca.pub"
cat > "$work/image/Dockerfile" <<'DOCKERFILE'
FROM docker.io/library/ubuntu:24.04
ENV container=docker
RUN apt-get -qq update && DEBIAN_FRONTEND=noninteractive apt-get -y -qq install --no-install-recommends \
      systemd systemd-sysv dbus openssh-server sudo ca-certificates >/dev/null \
 && useradd --create-home --shell /bin/bash ops && useradd --create-home --shell /bin/bash plain \
 && printf 'ops ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/ops && chmod 0440 /etc/sudoers.d/ops \
 && systemctl enable ssh.service >/dev/null 2>&1 \
 && systemctl mask systemd-resolved.service getty.target console-getty.service >/dev/null 2>&1
COPY beacon_ca.pub /etc/ssh/beacon_ca.pub
RUN printf 'TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nPasswordAuthentication no\n' > /etc/ssh/sshd_config.d/beacon.conf
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
DOCKERFILE
docker build -q -t beacon-trial-machine "$work/image" >/dev/null
docker run -d --name "$machine" --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
  --tmpfs /run --tmpfs /run/lock beacon-trial-machine >/dev/null
on_machine() { docker exec "$machine" "$@"; }
systemd_runs() { on_machine systemctl is-system-running 2>/dev/null | grep -Eq 'running|degraded'; }
if ! wait_for 'systemd runs in the machine' 90 systemd_runs; then
  echo 'systemd does not run in a container on this runner: the installation is NOT exercised here.' >&2
  exit 1
fi
sshd_runs() { on_machine systemctl is-active --quiet ssh.service; }
wait_for 'sshd runs in the machine' 60 sshd_runs
address=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$machine")
"$work/bin/beacon" machine add box "$address:22" -user ops -accounts plain >/dev/null
"$work/bin/beacon" access add -name 'Trial' -subjects everyone -machines box -accounts ops,plain >/dev/null
api POST /machines/box/run --data '{"command": "id -un"}' | jq -e '.exit_code == 0 and .stdout == "ops\n"' >/dev/null
api GET /machines/box | jq -e '.machine.collector.state == "none"' >/dev/null
passed "The machine box ($address) takes commands as ops, and has no collector"

# A job of the collector's, followed to its end: prints each machine's outcome and answers it.
job() { # job METHOD PATH [curl arguments]: the first machine's result, as JSON
  local id result
  id=$(api "$@" | jq -er '.id')
  last_job=$id
  until result=$(api GET "/jobs/$id" | jq -ec 'select(.state != "running")'); do sleep 1; done
  jq -r '.results[] | "    \(.machine) as \(.account // "-"): \(.state) \(.code // "") \(.error // "")", (.output // "" | split("\n")[] | select(length > 0) | "      " + .)' <<<"$result" >&2
  jq -c '.results[0]' <<<"$result"
}
host_tokens() { "$work/bin/beacon" token list | grep -c 'host-box' || true; }
collector() { api GET /machines/box | jq -c '.machine.collector'; }

# 4. An account without root: refused before anything is changed.
result=$(job POST '/machines/box/collector?account=plain')
jq -e '.state == "refused" and .code == "collector.no_root"' <<<"$result" >/dev/null
test "$(host_tokens)" = 0
on_machine sh -c '! test -e /opt/beacon-probe && ! test -e /etc/beacon-probe && ! id beacon-probe >/dev/null 2>&1 && ! ls -d /tmp/beacon-collector.* >/dev/null 2>&1'
passed 'An account without sudo is refused, and the machine is as it was'

# 5. Install, as an account that runs sudo without a password.
result=$(job POST /machines/box/collector)
jq -e '.state == "ok"' <<<"$result" >/dev/null
jq -e --arg sum "$probe_sum" '.output | contains("sha256 " + $sum) and contains("collector: installed")' <<<"$result" >/dev/null
on_machine systemctl is-active --quiet beacon-probe.service
test "$(on_machine stat -c '%U:%G %a' /etc/beacon-probe/token)" = 'beacon-probe:beacon-probe 600'
test "$(on_machine sh -c 'sha256sum < /opt/beacon-probe/bin/beacon-probe | cut -c1-64')" = "$probe_sum"
test "$(on_machine sh -c 'ps -o user= -C beacon-probe | sort -u | tr -d " "')" = beacon-probe
on_machine sh -c '! ls -d /tmp/beacon-collector.* /opt/beacon-probe/.install.* >/dev/null 2>&1'
test "$(host_tokens)" = 1
token=$(on_machine cat /etc/beacon-probe/token)
[[ "$token" == lbt_* ]]
passed 'Installed: the service runs as beacon-probe, the binary is the one built, the token is 0600'

# The token is in no answer and no record: the jobs, the sessions' recordings, the operation log, Beacon's log.
leaks=0
api GET "/jobs/$last_job" > "$work/seen.job"
api GET '/audit?limit=200' > "$work/seen.audit"
session=$(jq -er '.session' <<<"$result") # the session of the installation, which was given the token
api GET "/sessions/$session" > "$work/seen.session"
api GET "/sessions/$session/recording" > "$work/seen.recording"
on_machine sh -c 'ps -eo args; journalctl --no-pager 2>/dev/null' > "$work/seen.machine"
for seen in "$work"/seen.* "$work/beacon.log"; do
  if grep -Fq "$token" "$seen"; then echo "The collector's token is in ${seen##*/}." >&2; leaks=1; fi
done
((leaks == 0))
passed 'The token is in no job, session, recording, operation log, command line or log'

# 6. Its first push: the machine reports, with its figures, CPU after the second push.
reports() { collector | jq -e '.state == "reporting" and .memory != null and .load1 != null and .disk != null and .last_seen != null' >/dev/null; }
wait_for 'The collector reports' 120 reports
has_cpu() { collector | jq -e '.cpu != null' >/dev/null; }
wait_for 'CPU is there after a second push' 120 has_cpu
echo "    $(collector)"

# 7. Its collection configuration, from Beacon.
api PUT /machines/box/collection --data '{"interval_seconds": 5, "plugins": {"systemd": true}}' |
  jq -e '.in_force.scope == "machine" and .in_force.collection.interval_seconds == 5' >/dev/null
collector | jq -e '.interval_seconds == 5' >/dev/null
api DELETE /machines/box/collection | jq -e '.in_force.scope == "default"' >/dev/null
passed 'The collection configuration is set for the machine and removed again'

# 8. Installing again is an upgrade: the same token, no second one, the service up.
installed=$(collector | jq -r '.installed')
result=$(job POST /machines/box/collector)
jq -e '.state == "ok" and (.output | contains("keeps its token"))' <<<"$result" >/dev/null
test "$(on_machine cat /etc/beacon-probe/token)" = "$token"
test "$(host_tokens)" = 1
on_machine systemctl is-active --quiet beacon-probe.service
test "$(collector | jq -r '.installed')" != "$installed"
wait_for 'The collector reports after the upgrade' 120 reports
passed 'Upgraded: the machine kept its token, and no other was made'

# 9. MachineDown: the collector stopped for three intervals and at least a minute, and ended when it writes again.
on_machine systemctl stop beacon-probe.service
machine_down() { api GET '/alerts?state=firing&machine=box' | jq -e 'tostring | contains("MachineDown")' >/dev/null; }
wait_for 'MachineDown fires for the stopped collector' 300 machine_down
collector | jq -e '.state == "silent" and .cpu == null' >/dev/null
on_machine systemctl start beacon-probe.service
machine_back() { ! machine_down; }
wait_for 'MachineDown ends when the collector writes again' 300 machine_back

# 10. Remove: the service, its files, the account and the token.
result=$(job DELETE /machines/box/collector)
jq -e '.state == "ok" and (.output | contains("collector: removed"))' <<<"$result" >/dev/null
on_machine sh -c '! systemctl is-active --quiet beacon-probe.service && ! test -e /etc/systemd/system/beacon-probe.service &&
  ! test -e /opt/beacon-probe && ! test -e /etc/beacon-probe && ! test -e /var/lib/beacon-probe && ! id beacon-probe >/dev/null 2>&1'
test "$(host_tokens)" = 0
collector | jq -e '.state == "none"' >/dev/null
test "$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "http://$host:17001/api/v1/agent")" = 401
sleep 90
if machine_down; then
  echo 'MachineDown fired for a machine whose collector was removed.' >&2
  exit 1
fi
passed 'Removed: nothing of the collector is left on the machine, its token is revoked, and no alert follows'

echo 'The collector was installed, heard, upgraded, stopped, started and removed.'
