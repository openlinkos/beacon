#!/usr/bin/env bash
# The real trial of a machine's collector, on a disposable Linux runner with Docker, Go, curl, jq and openssl (a
# GitHub Actions ubuntu runner): Beacon and beacon-probe built from this checkout and started on the runner, a
# container with systemd and sshd registered as a machine, and through the REST API its collector installed,
# heard, upgraded, stopped (MachineDown), started again and removed. It prints what it saw at each step and stops
# at the first that fails.
#   bash scripts/collector-install-trial.sh
# Then the whole way from a machine to whoever defends it: the collection interval set from Beacon, an alert rule
# on the machine's CPU that calls an address the moment it fires, a command on the machine with the agent's own
# token, and the security events of a login, a program from /tmp, a listening port and a changed file. It prints
# the seconds each took.
# What it does not exercise: a machine of another architecture than the runner's (the release download), a
# machine without systemd, a gateway that is not reached, and notifications to people.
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
    if [[ -s "$work/last-job" ]]; then
      echo "--- job $(cat "$work/last-job")" >&2
      api GET "/jobs/$(cat "$work/last-job")" | jq . >&2 || true
    fi
    if [[ -s "$work/calls" ]]; then
      echo '--- the calls the healing rule made' >&2
      jq -c '{arrived, event: .payload.event, alert: .payload.alert.labels.alertname}' "$work/calls" >&2 || true
    fi
  fi
  for pid in "$work/beacon.pid" "$work/listener.pid"; do
    if [[ -s "$pid" ]]; then kill "$(cat "$pid")" 2>/dev/null || true; fi
  done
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
      systemd systemd-sysv dbus openssh-server sudo ca-certificates netcat-openbsd procps >/dev/null \
 && useradd --create-home --shell /bin/bash ops && useradd --create-home --shell /bin/bash plain \
 && printf 'ops ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/ops && chmod 0440 /etc/sudoers.d/ops \
 && systemctl enable ssh.service >/dev/null 2>&1 \
 && systemctl mask systemd-resolved.service getty.target console-getty.service >/dev/null 2>&1
COPY beacon_ca.pub /etc/ssh/beacon_ca.pub
RUN printf 'Port 2222\nTrustedUserCAKeys /etc/ssh/beacon_ca.pub\nPasswordAuthentication no\n' > /etc/ssh/sshd_config.d/beacon.conf
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
DOCKERFILE
docker build -q -t beacon-trial-machine "$work/image" >/dev/null
# It shares the runner's network, so its sshd listens on 2222, at the bridge's address. The kernel's proc
# connector answers there, and tells of processes by their IDs in the runner's PID namespace, which are not the
# container's: the collector must see that and read /proc once a cycle. The connector itself is not exercised.
docker run -d --name "$machine" --privileged --cgroupns=host --network host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
  --tmpfs /run --tmpfs /run/lock beacon-trial-machine >/dev/null
on_machine() { docker exec "$machine" "$@"; }
systemd_runs() { on_machine systemctl is-system-running 2>/dev/null | grep -Eq 'running|degraded'; }
if ! wait_for 'systemd runs in the machine' 90 systemd_runs; then
  echo 'systemd does not run in a container on this runner: the installation is NOT exercised here.' >&2
  exit 1
fi
sshd_runs() { on_machine systemctl is-active --quiet ssh.service; }
wait_for 'sshd runs in the machine' 60 sshd_runs
address=$host
"$work/bin/beacon" machine add box "$address:2222" -user ops -accounts plain >/dev/null
"$work/bin/beacon" access add -name 'Trial' -subjects everyone -machines box -accounts ops,plain >/dev/null
api POST /machines/box/run --data '{"command": "id -un"}' | jq -e '.exit_code == 0 and .stdout == "ops\n"' >/dev/null
api GET /machines/box | jq -e '.machine.collector.state == "none"' >/dev/null
passed "The machine box ($address) takes commands as ops, and has no collector"

# A job of the collector's, followed to its end: prints each machine's outcome and answers it.
job() { # job METHOD PATH [curl arguments]: the first machine's result, as JSON
  local id result
  id=$(api "$@" | jq -er '.id')
  echo "$id" > "$work/last-job" # in a file: this runs in a subshell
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
api GET "/jobs/$(cat "$work/last-job")" > "$work/seen.job"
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
reports() { collector | jq -e '.state == "reporting" and .last_seen != null' >/dev/null; }
installed_at=$(date +%s)
if ! wait_for 'The collector reports' 120 reports; then
  echo "The machine's collector, as Beacon has it: $(collector)" >&2
  exit 1
fi
echo "    first push $(($(date +%s) - installed_at)) s or less after the installation: $(collector)"
collector | jq -e '.memory != null and .load1 != null' >/dev/null
# A container's root is an overlay, which the collector leaves out as node_exporter does: no root filesystem here.
root_fs=$(on_machine stat -f -c %T /)
if [[ "$root_fs" == overlay* ]]; then
  collector | jq -e '.disk == null' >/dev/null
  echo "    disk is null: the root of this machine is $root_fs, a container's, which is not collected"
else
  collector | jq -e '.disk != null' >/dev/null
fi
has_cpu() { collector | jq -e '.cpu != null' >/dev/null; }
wait_for 'CPU is there after a second push' 120 has_cpu
echo "    $(collector)"

# 7. Its collection configuration, from Beacon: every 5 seconds, and the collector follows without anyone on the
#    machine. The metrics store is asked directly, as of now, for when the machine's samples were collected.
now() { date +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN { printf "%.1f", b - a }'; }
store_query() { # store_query EXPRESSION: the instant query's result
  curl -fsS --max-time 10 http://127.0.0.1:18428/api/v1/query --data-urlencode "query=$1" --data-urlencode latency_offset=1s \
    --data-urlencode nocache=1 | jq -c '.data.result'
}
spacing() { # the seconds between the machine's last collections
  store_query 'node_load1{host="box"}[40s]' | jq -c '[(.[0].values // [])[][0]] | [.[1:], .[:-1]] | transpose | map(.[0] - .[1] | . * 10 | round / 10)'
}
echo "    collected every (seconds): $(spacing)"
api GET /collection | jq -c '.in_force.collection | .interval_seconds = 5' > "$work/collection.json"
changed=$(now)
api PUT /machines/box/collection --data @"$work/collection.json" |
  jq -e '.in_force.scope == "machine" and .in_force.collection.interval_seconds == 5 and .in_force.collection.security.logins' >/dev/null
collector | jq -e '.interval_seconds == 5' >/dev/null
every_five() { store_query 'node_load1{host="box"}[40s]' | jq -e '[(.[0].values // [])[][0]] | length >= 3 and (.[-1] - .[-3]) <= 11' >/dev/null; }
until every_five; do
  if awk -v s="$(since "$changed")" 'BEGIN { exit !(s > 90) }'; then
    echo "The collector does not collect every 5 seconds 90 seconds after the change: $(spacing)" >&2
    exit 1
  fi
  sleep 1
done
echo "    collected every (seconds): $(spacing)"
on_machine journalctl -u beacon-probe.service --no-pager -o cat 2>/dev/null | grep -i 'interval\|collection' | tail -n 3 | cut -c1-220 | sed 's/^/    /' || true
passed "The collection interval is set to 5 s from Beacon, and the collector follows $(since "$changed") s after the change"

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

# 9. From load on the machine to a call: an alert rule on its CPU, evaluated every 5 seconds and notified at
#    once, and a healing rule of the kind HTTP callback whose address is a listener on this runner.
python3 -I "$root/scripts/collector-trial-listener.py" 127.0.0.1 22301 "$work/calls" &
echo $! > "$work/listener.pid"
listener_up() { curl -fsS -o /dev/null http://127.0.0.1:22301/; }
wait_for 'The listener for the healing rule is up' 15 listener_up
openssl rand -hex 32 > "$work/hook-secret"
printf '::add-mask::%s\n' "$(cat "$work/hook-secret")"
jq -nc --rawfile secret "$work/hook-secret" '{
  settings: {agents: [{name: "trial-defend", kind: "webhook", severities: ["critical"], resolved: true, resolved_after: "0s",
    url: "http://127.0.0.1:22301/beacon"}]},
  secrets: {agent_secrets: {"trial-defend": {secret: ($secret | rtrimstr("\n"))}}}}' > "$work/healing.json"
api PATCH /settings/alerting --data @"$work/healing.json" | jq -e '.settings.agents[0].id == "trial-defend"' >/dev/null
api POST /alert-rules --data '{"id": "trial-host-cpu", "name": "TrialHostCPU", "severity": "critical", "interval": "5s", "for": "0s",
  "expr": "100 * (1 - avg by (host) (rate(node_cpu_seconds_total{mode=\"idle\"}[20s]))) > 80",
  "machines": ["box"], "notify_at_once": true, "summary": "CPU of {{ $labels.host }} is at {{ $value | printf \"%.0f\" }}%"}' |
  jq -e '.rule.id == "trial-host-cpu" and .rule.notify_at_once' >/dev/null
rule_runs() { api GET '/alert-rules?q=trial-host-cpu' | jq -e '.rules[0].status.health == "ok"' >/dev/null; }
wait_for 'The alert rule is evaluated' 60 rule_runs
called() { # called EVENT: the call for the rule's alert, as JSON
  jq -ce --arg event "$1" 'select(.payload.event == $event and .payload.alert.labels.alertname == "TrialHostCPU")' "$work/calls" 2>/dev/null | head -n 1 | grep .
}
wait_call() { # wait_call EVENT SECONDS
  local deadline=$((SECONDS + $2))
  until called "$1" >/dev/null; do
    if ((SECONDS >= deadline)); then
      echo "No $1 call for TrialHostCPU came within $2 seconds." >&2
      api GET '/alert-rules?q=trial-host-cpu' | jq -c '.rules[0].status' >&2 || true
      api GET /healing-rules | jq -c '.rules[0] | {enabled, problem, failing, runs}' >&2 || true
      return 1
    fi
    sleep 0.5
  done
}
cores=$(on_machine nproc)
loaded=$(now)
for _ in $(seq "$cores"); do docker exec -d "$machine" sha256sum /dev/zero; done
wait_call firing 120
call=$(called firing)
jq -e '.signed and .payload.alert.rule.id == "trial-host-cpu" and (.payload.alert.machines == ["box"]) and (.payload.alert.value | tonumber > 80)' <<<"$call" >/dev/null
echo "    the call: $(jq -c '{event: .payload.event, hook: .payload.hook, signed, alert: (.payload.alert | {title, severity, rule, value, machines})}' <<<"$call")"
passed "Load on $cores cores to the healing rule's call: $(jq -r --arg t "$loaded" '.arrived - ($t | tonumber) | . * 10 | round / 10' <<<"$call") s"

# 10. The way from the alert to the machine is open to the agent: a command there, with the agent's own token.
api POST /machines/box/run --data '{"command": "uptime; pgrep -c sha256sum"}' > "$work/run.json"
jq -e '.exit_code == 0' "$work/run.json" >/dev/null
echo "    the agent ran on box: $(jq -r '.stdout | split("\n") | map(select(length > 0)) | join(" | ")' "$work/run.json") (session $(jq -r '.session' "$work/run.json"))"
passed 'The agent that was called runs a command on the machine with its own token'

on_machine pkill sha256sum
unloaded=$(now)
wait_call resolved 180
passed "Load gone to the resolved call: $(jq -r --arg t "$unloaded" '.arrived - ($t | tonumber) | . * 10 | round / 10' <<<"$(called resolved)") s"
api DELETE /alert-rules/trial-host-cpu >/dev/null

# 11. Security events: a login that did not come through Beacon (from another container, with a key of its own),
#     a program started from /tmp, a port that listens, and /etc/passwd changed and put back.
ssh-keygen -q -t ed25519 -N '' -f "$work/direct_key"
docker exec -i "$machine" sh -c 'install -d -m 0700 -o ops -g ops /home/ops/.ssh && cat > /home/ops/.ssh/authorized_keys && chown ops:ops /home/ops/.ssh/authorized_keys && chmod 0600 /home/ops/.ssh/authorized_keys' < "$work/direct_key.pub"
events_from=$(date -u +%Y-%m-%dT%H:%M:%SZ)
happened=$(now)
docker run --rm -i --name beacon-trial-visitor --entrypoint sh beacon-trial-machine -c \
  'umask 077; cat > /key; ip=$(hostname -i); echo "visitor $ip"; ssh -p 2222 -i /key -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "ops@$0" "cp /bin/sleep /tmp/trial-tool && /tmp/trial-tool 12 && echo ran-from-tmp"' \
  "$address" < "$work/direct_key" > "$work/visitor.out"
grep -Fq ran-from-tmp "$work/visitor.out"
visitor=$(sed -n 's/^visitor //p' "$work/visitor.out")
docker exec -d "$machine" timeout 40 nc -lk 0.0.0.0 18080
on_machine sh -c 'cp -p /etc/passwd /root/passwd.before && echo "# beacon trial" >> /etc/passwd && sleep 3 && cat /root/passwd.before > /etc/passwd && rm -f /root/passwd.before /tmp/trial-tool'
events() { api GET "/security-events?machine=box&limit=200&from=$events_from&$1"; }
seen_event() { # seen_event KIND JQ-CONDITION: the first such event, as JSON
  events "kind=$1" | jq -ce "first(.events[] | select($2))"
}
kinds=(login process port file)
conditions=(
  ".result == \"accepted\" and .source == \"$visitor\""
  '.exe == "/tmp/trial-tool"'
  '.port == 18080 and .change == "opened"'
  '.path == "/etc/passwd"'
)
shows=(
  '{kind, result, user, source, method, service}'
  '{kind, exe, comm, parent, user}'
  '{kind, change, protocol, address, port, process}'
  '{kind, path, change, mode, owner}'
)
for i in "${!kinds[@]}"; do
  kind=${kinds[i]} condition=${conditions[i]} show=${shows[i]}
  deadline=$((SECONDS + 120))
  until event=$(seen_event "$kind" "$condition"); do
    if ((SECONDS >= deadline)); then
      echo "No $kind event came within 120 seconds; the machine's events of that kind:" >&2
      events "kind=$kind" | jq -c '.events[]' >&2 || true
      on_machine journalctl -u beacon-probe.service -n 20 --no-pager -o cat >&2 || true
      exit 1
    fi
    sleep 2
  done
  echo "    seen $(since "$happened") s after the visit began: $(jq -c "$show" <<<"$event")"
done
echo '    (the visit lasts 12 s, the time its program runs; the port and the file follow it)'
passed 'The login, the program from /tmp, the listening port and the changed file arrived as security events'
sleep 5
api GET '/alerts?state=all&machine=box' | jq -c '[.alerts[] | {alert: .labels.alertname, severity, status}] | unique' > "$work/alerts.json"
echo "    alerts about box: $(cat "$work/alerts.json")"
for name in UnexpectedLogin SuspiciousProcess WatchedFileChanged; do
  jq -e --arg name "$name" 'any(.[]; .alert == $name)' "$work/alerts.json" >/dev/null || { echo "$name was not raised." >&2; exit 1; }
done
jq -e 'any(.[]; .alert == "ListeningPortOpened")' "$work/alerts.json" >/dev/null ||
  echo '    ListeningPortOpened was not raised: the ports of a machine'"'"'s first 24 hours with a collector are learnt as its own'
# Beacon's own logins (the installation, the commands above) are events, and joined no UnexpectedLogin.
api GET '/security-events?machine=box&kind=login&limit=200' | jq -c --arg visitor "$visitor" '[.events[] | select(.result == "accepted" and .service == "sshd")] | {from_visitor: map(select(.source == $visitor)) | length, from_beacon: map(select(.source != $visitor)) | length, beacon_sources: (map(select(.source != $visitor) | .source) | unique), beacon_methods: (map(select(.source != $visitor) | .method) | unique)}' > "$work/logins.json"
api GET '/security-events?machine=box&alert=UnexpectedLogin&limit=200' | jq -c '[.events[] | .source] | unique' > "$work/unexpected.json"
echo "    accepted logins: $(cat "$work/logins.json"); UnexpectedLogin joined by logins from: $(cat "$work/unexpected.json")"
jq -e '.from_beacon > 0 and .from_visitor > 0' "$work/logins.json" >/dev/null
jq -e --arg visitor "$visitor" '. == [$visitor]' "$work/unexpected.json" >/dev/null
passed "Beacon's own logins raised no UnexpectedLogin; the one from $visitor did"
store_query 'beacon_probe_security_collecting{host="box"}' | jq -c 'map({kind: .metric.kind, source: .metric.source, on: .value[1]})' > "$work/sources.json"
echo "    what the collector collects from: $(cat "$work/sources.json")"
jq -e 'any(.[]; .kind == "processes" and .source == "proc" and .on == "1")' "$work/sources.json" >/dev/null || {
  echo 'In a PID namespace of its own the collector must read process starts from /proc, not from the proc connector.' >&2
  exit 1
}
on_machine journalctl -u beacon-probe.service --no-pager -o cat | grep -F 'proc connector' | tail -n 1 | cut -c1-330 | sed 's/^/    /' 
echo "    the collector's resident memory: $(on_machine ps -o rss= -C beacon-probe | awk '{ s += $1 } END { printf "%.1f MiB", s / 1024 }') (collecting every 5 s, every plugin of the default and the security events on)"

# 12. MachineDown: the collector stopped for three intervals and at least a minute, and ended when it writes again.
on_machine systemctl stop beacon-probe.service
machine_down() { api GET '/alerts?state=firing&machine=box' | jq -e 'tostring | contains("MachineDown")' >/dev/null; }
wait_for 'MachineDown fires for the stopped collector' 300 machine_down
collector | jq -e '.state == "silent" and .cpu == null' >/dev/null
on_machine systemctl start beacon-probe.service
machine_back() { ! machine_down; }
wait_for 'MachineDown ends when the collector writes again' 300 machine_back

# No alert about the machine but those the trial caused: a healthy machine's filesystems are not read-only.
api GET '/alerts?state=all&machine=box' | jq -c '[.alerts[] | {alert: .labels.alertname, severity, status, title}] | unique' > "$work/alerts.json"
echo "    every alert about box: $(jq -c 'map("\(.alert) (\(.status))")' "$work/alerts.json")"
if jq -e 'map(select(.alert | IN("TrialHostCPU", "UnexpectedLogin", "SuspiciousProcess", "WatchedFileChanged", "ListeningPortOpened", "MachineDown") | not)) | length > 0' "$work/alerts.json" >/dev/null; then
  echo "An alert the trial did not cause: $(cat "$work/alerts.json")" >&2
  store_query 'node_filesystem_readonly{host="box"}' | jq -c 'map({mountpoint: .metric.mountpoint, fstype: .metric.fstype, readonly: .value[1]})' >&2
  exit 1
fi
passed 'No alert about the machine but those the trial caused'

# 13. Remove: the service, its files, the account and the token.
result=$(job DELETE /machines/box/collector)
jq -e '.state == "ok" and (.output | contains("collector: removed"))' <<<"$result" >/dev/null
on_machine sh -c '! systemctl is-active --quiet beacon-probe.service && ! test -e /etc/systemd/system/beacon-probe.service &&
  ! test -e /opt/beacon-probe && ! test -e /etc/beacon-probe && ! test -e /var/lib/beacon-probe && ! id beacon-probe >/dev/null 2>&1'
test "$(host_tokens)" = 0
collector | jq -e '.state == "none" and .last_seen == null' >/dev/null || {
  echo "A removed collector is still in the machines' list: $(collector)" >&2
  exit 1
}
test "$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "http://$host:17001/api/v1/agent")" = 401
sleep 90
if machine_down; then
  echo 'MachineDown fired for a machine whose collector was removed.' >&2
  exit 1
fi
passed 'Removed: nothing of the collector is left on the machine, its token is revoked, and no alert follows'

echo 'The collector was installed, heard, configured, upgraded, loaded, visited, stopped, started and removed.'
