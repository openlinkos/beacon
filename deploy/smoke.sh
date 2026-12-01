#!/usr/bin/env bash
# Exercises the reference deployment on a disposable Linux runner with Docker and systemd: the release that
# .env.example pins, or, with BEACON_SMOKE_FROM_CHECKOUT=1 (the deploy workflow sets it until that release is
# published), the same version built from this checkout. Local DNS and Caddy's local CA replace public DNS
# and ACME. The probe talks over verified HTTPS.
set -euo pipefail

cd "$(dirname "$0")"
# shellcheck source=smoke-failed-agent.sh
source ./smoke-failed-agent.sh
# shellcheck source=smoke-status-publication.sh
source ./smoke-status-publication.sh
# shellcheck source=smoke-page-links.sh
source ./smoke-page-links.sh
# shellcheck source=smoke-session-access.sh
source ./smoke-session-access.sh
# shellcheck source=smoke-personal-incident.sh
source ./smoke-personal-incident.sh
# shellcheck source=smoke-vault.sh
source ./smoke-vault.sh
if [[ $(uname -s) != Linux || -e .env || -e secrets || -e /etc/beacon-probe || -e /opt/beacon-probe ]] ||
  id beacon >/dev/null 2>&1; then
  echo 'Use a clean checkout on a disposable Linux runner.' >&2
  exit 1
fi
docker info >/dev/null
# The reference installer uses fixed names. Refuse a runner that already holds any of its resources.
for container in beacon beacon-victoriametrics beacon-vmalert beacon-caddy; do
  if docker container inspect "$container" >/dev/null 2>&1; then
    echo "The runner already has the container $container." >&2
    exit 1
  fi
done
for volume in beacon_beacon-data beacon_victoriametrics-data beacon_caddy-data beacon_caddy-config; do
  if docker volume inspect "$volume" >/dev/null 2>&1; then
    echo "The runner already has the volume $volume." >&2
    exit 1
  fi
done
if docker network inspect beacon >/dev/null 2>&1; then
  echo 'The runner already has the beacon network.' >&2
  exit 1
fi
work=$(mktemp -d "${RUNNER_TEMP:?use a disposable Linux runner}/beacon-reference.XXXXXX")
start=$SECONDS
second_probe=
oncall_pid=
phone_pid=
private_hook_rule=false
token=
read_token=
recovery_volume=
cleanup() {
  local result=$?
  smoke_restore_starter_status_file || true
  if (( result != 0 )) && [[ -n "$read_token" ]]; then
    for monitor in drill beacon; do
      curl -fsS --max-time 5 "https://beacon-status.test/api/v1/monitors/$monitor" -H "Authorization: Bearer $read_token" |
        jq -c '{id, state: (.state | {status, reason, failing, since}),
          locations: [.location_results[]? | {location, status, http_status, reason, at}]}' || true
    done
    curl -fsS --max-time 5 "https://beacon-status.test/api/v1/alerts?state=all" -H "Authorization: Bearer $read_token" |
      jq -c '[.alerts[] | {id, service, status, labels}]' || true
    if [[ -n "${current_check:-}" && -n "${alert:-}" ]]; then
      printf '%s failed; the alert keeps these outcomes:\n' "$current_check" >&2
      curl -fsS --max-time 5 "https://beacon-status.test/api/v1/alerts/$alert" -H "Authorization: Bearer $read_token" |
        jq -c '[.outcomes[] | {group, started_at, opening_severity, origin, exercise_run, passing_check}]' >&2 || true
      docker compose logs beacon 2>&1 | grep -E 'exercise|drill' | tail -n 20 >&2 || true
    fi
    if [[ -f "$work/fail-agent" ]]; then
      tail -n 8 "$work/oncall.log" "$work/phone.log" >&2 || true
    fi
  fi
  if [[ -n "$second_probe" ]]; then
    kill "$second_probe" 2>/dev/null || true
  fi
  if [[ -n "$oncall_pid" ]]; then
    kill "$oncall_pid" 2>/dev/null || true
  fi
  if [[ -n "$phone_pid" ]]; then
    kill "$phone_pid" 2>/dev/null || true
  fi
  if sudo test -s "$work/sshd.pid"; then
    sudo kill "$(sudo cat "$work/sshd.pid")" 2>/dev/null || true
  fi
  if sudo test -s "$work/second_sshd.pid"; then
    sudo kill "$(sudo cat "$work/second_sshd.pid")" 2>/dev/null || true
  fi
  sudo systemctl stop beacon-probe 2>/dev/null || true
  docker compose down -v >/dev/null 2>&1 || true
  if [[ "$private_hook_rule" == true ]]; then
    sudo iptables -D INPUT ! -i "$bridge" -d "$host/32" -p tcp --dport 22301 -j DROP 2>/dev/null || true
  fi
  if [[ -n "$recovery_volume" ]]; then
    docker volume rm "$recovery_volume" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

status_host=beacon-status.test
metrics_host=beacon-metrics.test
status_url=https://$status_host
metrics_url=https://$metrics_host
version=$(sed -n 's/^BEACON_VERSION=//p' .env.example)
test "$version" = "$(sed -n 's/^BEACON_VERSION=//p' try/.env.example)"
test "$version" = "$(sed -n 's/^version=\([^ ]*\).*/\1/p' probe/install.sh)"
from_checkout=${BEACON_SMOKE_FROM_CHECKOUT:-0}
build=$work/build
probe_binary=()
if [[ "$from_checkout" == 1 ]]; then
  # The image, the probe and the harness of this checkout, as the release workflow would build them.
  commit=$(git -C .. rev-parse HEAD)
  (cd .. && sh scripts/build-workspace.sh >/dev/null)
  for command in beacon beacon-probe beacon-oncall; do
    (cd .. && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$build/linux/amd64/$command" \
      -ldflags "-s -w -X github.com/openlinkos/beacon/internal/version.Version=${version#v} -X github.com/openlinkos/beacon/internal/version.Commit=$commit" \
      "./cmd/$command")
  done
  docker build -q --platform linux/amd64 -t "ghcr.io/openlinkos/beacon:$version" -f ../Dockerfile "$build" >/dev/null
  probe_binary=(-binary "$build/linux/amd64/beacon-probe")
  printf 'Built %s from this checkout (%s): it is not published yet.\n' "$version" "$commit"
fi
# Start the first-page acceptance with an empty catalogue, then restore the shipped example.
mv catalog/status_pages.yaml "$work/starter-status-pages.yaml"
printf '127.0.0.1 %s %s\n' "$status_host" "$metrics_host" | sudo tee -a /etc/hosts >/dev/null
sed -i '/^{$\(STATUS_HOST\|METRICS_HOST\)} {/a\	tls internal' Caddyfile
# Keep the probes entirely on the runner and keep the other shipped monitors.
sed -i 's#target: https://example.com/$#target: https://status.example.com/healthz#' monitors/monitors.yaml
test "$(grep -Fxc '    target: https://status.example.com/healthz' monitors/monitors.yaml)" = 2
if grep -q '^ *target: https://example\.com/' monitors/monitors.yaml; then
  echo 'A starter monitor still checks example.com.' >&2
  exit 1
fi
sudo env STATUS_HOST="$status_host" METRICS_HOST="$metrics_host" ACME_EMAIL=ops@ci.invalid BEACON_SKIP_PULL="$from_checkout" ./install.sh
docker exec beacon beacon version | grep -F "beacon ${version#v} ("
docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt "$work/caddy.crt"
sudo install -m 0644 "$work/caddy.crt" /usr/local/share/ca-certificates/beacon-smoke.crt
sudo update-ca-certificates >/dev/null
curl -fsS "$status_url/healthz" >/dev/null
test "$(curl -sS -o /dev/null -w '%{http_code}' "$metrics_url/api/v1/targets")" = 401
printf 'Reference centre ready after %ss\n' "$((SECONDS - start))"

umask 077
beacon() { docker exec beacon beacon "$@"; }
settings_token=$(beacon token create smoke-settings -scopes accounts:write,config:write)
printf '::add-mask::%s\n' "$settings_token"
read_token=$(beacon token create smoke-read -scopes status:read)
printf '::add-mask::%s\n' "$read_token"
update_settings() {
  local jq_prog=$1 secrets_json=${2:-null} current body
  current=$(curl -fsS -H "Authorization: Bearer $settings_token" "$status_url/api/v1/settings")
  body=$(jq -nc --argjson cur "$current" --argjson sec "$secrets_json" \
    "(\$cur.settings | $jq_prog) as \$next | {if_version: \$cur.version, settings: \$next} + (if \$sec == null then {} else {secrets: \$sec} end)")
  curl -fsS -X PUT -H "Authorization: Bearer $settings_token" -H 'Content-Type: application/json' \
    --data "$body" "$status_url/api/v1/settings" >/dev/null
}
update_settings ".gateway.exercise_target = \"$status_url/drill/healthz\""
# The reference monitors were imported on the first start, as the shipped file has them.
curl -fsS -H "Authorization: Bearer $read_token" "$status_url/api/v1/monitors" |
  jq -e '[.monitors[].id] | sort == ["beacon", "drill", "example.com"]' >/dev/null
beacon enroll probe edge-1 > "$work/edge-1.token"
sudo sh probe/install.sh -gateway "$metrics_url" -token-file "$work/edge-1.token" "${probe_binary[@]}"
/opt/beacon-probe/bin/beacon-probe version | grep -F "${version#v} ("
cat >> catalog/locations.yaml <<'YAML'
  - id: edge-2
    name: Test East
    region: overseas
    network: BGP
YAML
beacon config import /etc/beacon -dry-run
beacon config import /etc/beacon -note 'second test location'
beacon enroll probe edge-2 > "$work/edge-2.token"
/opt/beacon-probe/bin/beacon-probe agent -gateway "$metrics_url" -token-file "$work/edge-2.token" \
  -state "$work/edge-2" -interval 15s -listen 127.0.0.1:27009 > "$work/probe.log" 2>&1 &
second_probe=$!
query() { curl -fsSG http://127.0.0.1:8428/api/v1/query --data-urlencode "query=$1"; }
wait_for() {
  local description=$1 timeout=$2 deadline
  shift 2
  deadline=$((SECONDS + timeout))
  until "$@"; do
    if (( SECONDS >= deadline )); then
      printf '%s timed out after %ss\n' "$description" "$timeout" >&2
      return 1
    fi
    sleep 3
  done
  printf '%s after %ss\n' "$description" "$((SECONDS - start))"
}
# What Beacon judged of the drill monitor at each location: up (1), or failing with the drill's 503 (0).
probes() {
  curl -fsS --max-time 8 -H "Authorization: Bearer $read_token" "$status_url/api/v1/monitors/drill" |
    jq -e --arg want "$1" '[.location_results[] |
      select(if $want == "1" then .status == "up" else .status != "up" and .http_status == 503 end) | .location] |
      unique | sort == ["edge-1", "edge-2"]' >/dev/null
}
wait_for 'Both installed probes reported a healthy drill' 120 probes 1
# The results reach VictoriaMetrics too, labelled by the gateway, for the evidence and the rules.
probe_series() {
  query 'probe_success{job="probe",service="drill",monitor="drill",module="monitor-drill"}' |
    jq -e '[.data.result[] | select(.metric.host == .metric.location) | .metric.location] | unique | sort == ["edge-1", "edge-2"]' >/dev/null
}
wait_for 'VictoriaMetrics holds both locations results for the drill' 90 probe_series

# Receive a real signed wake in the released harness. The fixture program only accepts the ServiceDown episode.
host=$(docker network inspect beacon --format '{{(index .IPAM.Config 0).Gateway}}')
bridge=$(ip -o -4 address show | awk -v gateway="$host" '{split($4, address, "/"); if (address[1] == gateway) print $2}')
test -n "$bridge"
sudo iptables -I INPUT 1 ! -i "$bridge" -d "$host/32" -p tcp --dport 22301 -j DROP
private_hook_rule=true
if [[ "$from_checkout" == 1 ]]; then
  install -m 0755 "$build/linux/amd64/beacon-oncall" "$work/beacon-oncall"
else
  oncall_archive="beacon-oncall_${version#v}_linux_amd64.tar.gz"
  release="https://github.com/openlinkos/beacon/releases/download/$version"
  curl -fsSL --retry 3 "$release/SHA256SUMS" -o "$work/SHA256SUMS"
  curl -fsSL --retry 3 "$release/$oncall_archive" -o "$work/$oncall_archive"
  (cd "$work" && awk -v file="$oncall_archive" '$2 == file' SHA256SUMS | sha256sum -c --status)
  tar -xzf "$work/$oncall_archive" -C "$work" beacon-oncall
fi
"$work/beacon-oncall" version | grep -F "beacon-oncall ${version#v} ("
smoke_runner_reports_supported "$work/beacon-oncall"
reporter_name=smoke-runner
reporter_token=$(beacon token create "$reporter_name" -scopes alerts:report)
printf '::add-mask::%s\n' "$reporter_token"
printf '%s\n' "$reporter_token" > "$work/report-token"
openssl rand -hex 32 > "$work/hook-secret"
hook_secret_val=$(cat "$work/hook-secret")
printf '::add-mask::%s\n' "$hook_secret_val"
"$work/beacon-oncall" -listen "$host:22301" -secret-file "$work/hook-secret" -log-dir "$work/hook-logs" \
  -report-url "$status_url" -report-token-file "$work/report-token" \
  -run "jq -ce 'select(.event == \"firing\" and .alert.labels.alertname == \"ServiceDown\")' > '$work/hook.tmp' && mv '$work/hook.tmp' '$work/hook.json' && if test -f '$work/fail-agent'; then exit 79; fi" \
  > "$work/oncall.log" 2>&1 &
oncall_pid=$!
hook_health() { docker compose exec -T caddy wget -q -O /dev/null "http://$host:22301/healthz"; }
wait_for 'Beacon network can reach the private on-call harness' 15 hook_health
if curl -fsS --noproxy '*' --max-time 2 "http://$host:22301/healthz" >/dev/null 2>&1; then
  echo 'The private hook accepted a connection outside the Beacon bridge.' >&2
  exit 1
fi
hook_rejection=$(docker compose exec -T caddy wget -S -O /dev/null \
  --header 'X-Beacon-Signature: sha256=00' --post-data '{}' "http://$host:22301/beacon" 2>&1 || true)
if [[ $(sed -n 's/^ *HTTP\/[0-9.]* \([0-9]*\).*/\1/p' <<< "$hook_rejection" | tail -1) != 401 ]]; then
  printf 'Expected the private on-call harness to reject a bad signature with HTTP 401.\n%s\n' "$hook_rejection" >&2
  exit 1
fi
test ! -e "$work/hook.json"
printf 'Private on-call harness rejected a bad signature from the Beacon network (HTTP 401).\n'
hook_secrets_json=$(jq -nc --arg s "$hook_secret_val" '{agent_secrets: {"smoke-oncall": {secret: $s}}}')
update_settings ".credentials.allowed_hosts = [\"127.0.0.1:1\"] | .agents = [{name: \"smoke-oncall\", kind: \"webhook\", severities: [\"critical\"], service: \"drill\", url: \"http://$host:22301/beacon\", reporter: \"token:$reporter_name\"}]" "$hook_secrets_json"
centre_health() { curl -fsS "$status_url/healthz" >/dev/null; }
wait_for 'Reference centre is ready with its on-call hook' 45 centre_health
test "$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $reporter_token" "$status_url/api/v1/alerts")" = 403

# The one-time setup link opens the console's setup page, which makes the owner through REST and signs them in.
setup=$(beacon setup)
[[ "$setup" == "$status_url/workspace/setup?code="* ]]
curl -fsS -o /dev/null "$setup"
setup_link="$status_url/api/v1/links/${setup##*code=}"
curl -fsS "$setup_link" | jq -e '.kind == "setup" and .role == "owner"' >/dev/null
password=$(openssl rand -hex 20)
owner_csrf=$(curl -fsS -c "$work/cookies" -H "Origin: $status_url" -H 'Content-Type: application/json' \
  --data "$(jq -nc --arg password "$password" '{username: "duty-person", display_name: "Test Operator", password: $password}')" \
  "$setup_link" | jq -er 'select(.status == "signed_in" and .user.username == "duty-person") | .csrf | select(length > 0)')
printf '::add-mask::%s\n' "$owner_csrf"
# The owner's console session works the REST API, with its CSRF secret for changes, as the console does.
curl -fsS -b "$work/cookies" "$status_url/api/v1/me" |
  jq -e --arg csrf "$owner_csrf" '.kind == "person" and .credential == "console" and .username == "duty-person" and
    .display_name == "Test Operator" and .role == "owner" and .csrf == $csrf' >/dev/null
owner_api() {
  local method=$1 path=$2
  shift 2
  curl -fsS --max-time 15 -X "$method" -b "$work/cookies" -H "Origin: $status_url" -H "X-CSRF-Token: $owner_csrf" \
    -H 'Content-Type: application/json' "$@" "$status_url/api/v1$path"
}
test "$(curl -sS -o /dev/null -w '%{http_code}' -X DELETE -b "$work/cookies" "$status_url/api/v1/config/status_pages/status")" = 403
smoke_first_status_page
smoke_restore_starter_status_file
beacon config import /etc/beacon -note 'restore the starter status page after testing first publication'
smoke_first_status_restored
smoke_status_publication

# A real OpenSSH server trusts the reference install's CA and hosts the restricted account.
if [[ ! -x /usr/sbin/sshd ]]; then
  sudo apt-get -qq update
  sudo apt-get -y -qq install openssh-server
fi
ssh-keygen -q -t ed25519 -N '' -f "$work/target_key"
ca_public_key=$(beacon machine ca)
printf '%s\n' "$ca_public_key" > "$work/ca.pub"
sudo install -m 0644 "$work/ca.pub" /etc/ssh/beacon-reference-ca.pub
sudo install -d -m 0755 /run/sshd
sudo useradd -m -s /bin/sh -p '*' beacon
cat > "$work/sshd.conf" <<CONFIG
ListenAddress $host
Port 22300
HostKey $work/target_key
PidFile $work/sshd.pid
TrustedUserCAKeys /etc/ssh/beacon-reference-ca.pub
AuthenticationMethods publickey
PasswordAuthentication no
PermitRootLogin no
AllowUsers beacon
CONFIG
sudo /usr/sbin/sshd -f "$work/sshd.conf"
beacon machine add target "$host:22300"
# The agent reaches the machine through an access rule of its own, never beyond its owner.
if ! token=$(beacon agent add recovery -owner duty-person -preset operator 2>"$work/agent-instructions"); then
  echo 'Could not enrol the MCP agent' >&2
  exit 1
fi
printf '::add-mask::%s\n' "$token"
recovery_rule=$(beacon access add -name 'Reference recovery agent' -subjects agent:recovery -machines target \
  -actions shell,exec,upload,download | sed -n 's/^access rule \([^ ]*\) added:.*/\1/p')
test -n "$recovery_rule"
beacon access reach agent:recovery | grep -Eq '^[[:space:]]+target[[:space:]]+beacon \(shell,exec,upload,download\)$'
owner_api GET /machines/target/access |
  jq -e --arg rule "$recovery_rule" 'any(.reachers[]; .subject == "agent:recovery" and .rules == [$rule] and
    .access == [{account: "beacon", actions: ["shell", "exec", "upload", "download"]}])' >/dev/null
printf '%s\n' "$token" > "$work/agent-check-token"
check_args=(-url "$status_url" -owner duty-person -agent recovery -machine target
  -agent-token-file "$work/agent-check-token" -report-token-file "$work/report-token")
"$work/beacon-oncall" check "${check_args[@]}" -reporter "$reporter_name" > "$work/check-ready.log"
grep -Fq 'is limited to enrolled machine "target"' "$work/check-ready.log"
if "$work/beacon-oncall" check "${check_args[@]}" -reporter recovery > "$work/check-wrong.log" 2>&1; then
  echo 'The first drill check accepted a different configured reporter.' >&2
  exit 1
fi
grep -Fq 'the report token must be the standalone token named' "$work/check-wrong.log"
test ! -e "$work/hook.json"
printf 'The signed first-drill checker verified the Agent access rule and reporter access and refused a reporter mismatch before injecting a fault.\n'
curl -fsS -H "Authorization: Bearer $reporter_token" "$status_url/api/v1/agent-hooks/smoke-oncall/first-drill" |
  jq -e '.signed_webhook and .matches_drill and .drill_only and .critical_chat == "none"' >/dev/null
if "$work/beacon-oncall" check "${check_args[@]}" -reporter "$reporter_name" \
  -hook smoke-oncall -chat notification_webhook > "$work/check-no-chat.log" 2>&1; then
  echo 'The first drill check accepted a deployment without a critical chat route.' >&2
  exit 1
fi
grep -Fq 'there is no configured critical chat route' "$work/check-no-chat.log"
test ! -e "$work/hook.json"
printf 'The signed checker inspected the loaded first-drill hook and refused the absent critical chat before dispatch.\n'
rpc() {
  curl -fsS "$status_url/mcp" -H "Authorization: Bearer $token" \
    -H 'Accept: application/json, text/event-stream' -H 'Content-Type: application/json' \
    -H 'MCP-Protocol-Version: 2025-03-26' --data "$1"
}
rpc '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"reference-smoke","version":"1"}}}' |
  jq -e '.result.serverInfo.name != null' >/dev/null
# MCP offers the tools agents work with, named after what they already do, and nothing else.
rpc '{"jsonrpc":"2.0","id":60,"method":"tools/list"}' |
  jq -e '[.result.tools[].name] | length == 28 and (. as $tools | ["whoami", "list_alerts", "get_alert", "ack_alert",
    "add_note", "probe_now", "list_monitors", "get_monitor", "list_machines", "run_command", "search_files",
    "list_sessions", "get_session", "list_secrets", "use_secret"] | all(. as $t | $tools | index($t)))' >/dev/null

curl -fsS -X POST -H "Authorization: Bearer $token" "$status_url/api/v1/machines/target/check" |
  jq -e '.machine == "target" and .route == "direct" and .status == "ready" and (.check_id | length > 0)' >/dev/null
rpc '{"jsonrpc":"2.0","id":63,"method":"tools/call","params":{"name":"list_machines","arguments":{}}}' |
  jq -e '.result.structuredContent.machines | map(select(.reachable) | .name) == ["target"]' >/dev/null
curl -fsS -H "Authorization: Bearer $token" "$status_url/api/v1/sessions?machine=target" |
  jq -e '.sessions | length == 0' >/dev/null
printf 'The release verified the enrolled SSH route and certificate through REST, and MCP lists only the machine the rule gives, before any recorded command.\n'

# Designate the response machine on the drill monitor: the probes' targets stay exactly as they were.
probe_target_groups() {
  printf 'header = "Authorization: Bearer %s"\n' "$(cat "$work/edge-1.token")" |
    curl -fsS --config - "$metrics_url/api/v1/targets?protocol=3" |
    jq -Sc .
}
assignment_token=$(beacon token create monitor-assignment -scopes status:read,config:write,machines:write,machines:ssh -expires 1h)
printf '::add-mask::%s\n' "$assignment_token"
assignment_rule=$(beacon access add -name 'Reference monitor assignment' -subjects token:monitor-assignment -machines target |
  sed -n 's/^access rule \([^ ]*\) added:.*/\1/p')
test -n "$assignment_rule"
monitor_version=$(curl -fsS -H "Authorization: Bearer $assignment_token" "$status_url/api/v1/monitors/drill" |
  jq -er '.version | select(. > 0)')
registration=$(curl -fsS -H "Authorization: Bearer $assignment_token" "$status_url/api/v1/machines" |
  jq -er '.machines[] | select(.name == "target") | .registration | select(length > 0)')
probe_target_groups > "$work/targets-before-machine"
body=$(jq -nc --arg registration "$registration" '{machine: {name: "target", registration: $registration}}')
curl -fsS -X PATCH -H "Authorization: Bearer $assignment_token" -H 'Content-Type: application/json' \
  --data "$body" "$status_url/api/v1/monitors/drill?if_version=$monitor_version&note=Reference+response+machine" |
  jq -e --argjson version "$monitor_version" '.version == ($version + 1) and .monitor.machine.name == "target"' >/dev/null
probe_target_groups > "$work/targets-after-machine"
cmp "$work/targets-before-machine" "$work/targets-after-machine"
beacon token revoke monitor-assignment >/dev/null
beacon access remove "$assignment_rule" >/dev/null

drill_started=$SECONDS
drill_output=$(beacon drill fail 15m)
printf '%s\n' "$drill_output"
drill_run=$(sed -n 's/^drill run //p' <<< "$drill_output")
test "$(curl -sS -o /dev/null -w '%{http_code}' "$status_url/drill/healthz")" = 503
wait_for 'Both probes saw the failed drill' 120 probes 0
firing() {
  curl -fsS "$status_url/api/v1/alerts" -H "Authorization: Bearer $token" |
    jq -er '[.alerts[] | select(.labels.alertname == "ServiceDown" and .service == "drill" and .status == "firing") | .id][0] // empty'
}
wait_for 'Beacon judged the drill down and opened its alert' "$((drill_started + 300 - SECONDS))" firing > "$work/alert"
alert=$(head -1 "$work/alert")
tail -1 "$work/alert"
printf 'The alert reached Beacon %ss after the injected failure\n' "$((SECONDS - drill_started))"
hook_firing() {
  [[ -s "$work/hook.json" ]] && jq -e --arg alert "$alert" '.alert.id == $alert' "$work/hook.json" >/dev/null
}
wait_for 'Signed drill alert started the Agent fixture' "$((drill_started + 300 - SECONDS))" hook_firing
(( SECONDS <= drill_started + 300 ))
printf 'The on-call harness started the Agent fixture %ss after the injected failure\n' "$((SECONDS - drill_started))"

# The episode the hook named, open now and kept after it resolves and after a cold restore: REST and MCP.
retained_started_episode() {
  local state=$1 request
  if [[ "$state" == open ]]; then
    curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
      jq -e --arg episode "$cohort_episode" --arg start "$episode_started" \
        '.alert | .episode == $episode and .starts_at == $start and .status == "firing" and .severity == "critical"' >/dev/null
    request=$(jq -nc '{jsonrpc:"2.0",id:64,method:"tools/call",params:{name:"list_alerts",arguments:{state:"firing",service:"drill"}}}')
    rpc "$request" | jq -e --arg alert "$alert" --arg episode "$cohort_episode" \
      '.result.structuredContent | any(.alerts[]; .id == $alert and .episode == $episode)' >/dev/null
    return
  fi
  # $group and $start are jq arguments shared by the REST and MCP assertions.
  # shellcheck disable=SC2016
  local match='any(.outcomes[]; .group == $group and .started_at == $start and .opening_severity == "critical")'
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e --arg group "$alert" --arg start "$episode_started" "$match" >/dev/null
  request=$(jq -nc '{jsonrpc:"2.0",id:65,method:"tools/call",params:{name:"list_alerts",arguments:{state:"resolved"}}}')
  rpc "$request" | jq -e --arg group "$alert" --arg start "$episode_started" ".result.structuredContent.history | $match" >/dev/null
}
cohort_episode=$(jq -er '.alert.episode | select(length > 0)' "$work/hook.json")
episode_started=$(curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" | jq -er '.alert.starts_at')
retained_started_episode open
# The console's session finds the open episode by its start time.
curl -fsSG -b "$work/cookies" "$status_url/api/v1/alerts" --data-urlencode state=firing --data-urlencode "since=$episode_started" |
  jq -e --arg alert "$alert" --arg episode "$cohort_episode" --arg start "$episode_started" \
    'any(.alerts[]; .id == $alert and .episode == $episode and .starts_at == $start)' >/dev/null

retained_designated_machine() {
  local request
  local match='.designated_machines == [{service:"drill",name:"target"}]'
  curl -fsS -H "Authorization: Bearer $token" "$status_url/api/v1/alerts/$alert" | jq -e ".evidence | $match" >/dev/null
  request=$(jq -nc --arg alert "$alert" '{jsonrpc:"2.0",id:66,method:"tools/call",params:{name:"get_alert",arguments:{id:$alert}}}')
  rpc "$request" | jq -e ".result.structuredContent.evidence | $match" >/dev/null
}
retained_designated_machine
curl -fsS -b "$work/cookies" "$status_url/api/v1/alerts/$alert" |
  jq -e '.evidence.designated_machines == [{service:"drill",name:"target"}]' >/dev/null
run=$(rpc '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_command","arguments":{"machine":"target","command":"id -un"}}}')
jq -e '.result.structuredContent | .exit_code == 0 and .stdout == "beacon\n"' <<< "$run" >/dev/null
session=$(jq -er '.result.structuredContent.session' <<< "$run")
curl -fsS "$status_url/api/v1/sessions/$session/recording" -H "Authorization: Bearer $token" > "$work/recording"
test -s "$work/recording"
note_text='Verified restricted machine access and the recorded session.'
note=$(jq -nc --arg alert "$alert" --arg text "$note_text" '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"add_note","arguments":{"id":$alert,"text":$text}}}')
rpc "$note" | jq -e '.result != null and .result.isError != true' >/dev/null
beacon drill off
probe=$(jq -nc --arg alert "$alert" --arg episode "$cohort_episode" \
  '{jsonrpc:"2.0",id:4,method:"tools/call",params:{name:"probe_now",arguments:{alert_id:$alert,expected_episode:$episode,wait:45}}}')
probe_result=$(rpc "$probe")
jq -e '.result.structuredContent | .complete and (.results | length == 2 and all(.[]; .ok) and (map(.location) | unique | sort == ["edge-1", "edge-2"]))' <<< "$probe_result" >/dev/null
wait_for 'Both probes saw recovery' 120 probes 1
resolved() {
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e '.alert.status == "resolved"' >/dev/null
}
wait_for 'The same alert resolved' 150 resolved
retained_agent_check() {
  local check_id request
  check_id=$(jq -er '.result.structuredContent.id' <<< "$probe_result")
  # $id is a jq argument shared by the REST and MCP assertions.
  # shellcheck disable=SC2016
  local match='any(.outcomes[]; .passing_check.id == $id and .passing_check.actor_kind == "agent" and
    .passing_check.by == "duty-person / recovery" and .passing_check.passed == 2 and
    .passing_check.failed == 0 and .passing_check.missing == 0)'
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e --arg id "$check_id" "$match" >/dev/null
  request=$(jq -nc --arg alert "$alert" '{jsonrpc:"2.0",id:62,method:"tools/call",params:{name:"get_alert",arguments:{id:$alert}}}')
  rpc "$request" | jq -e --arg id "$check_id" ".result.structuredContent | $match" >/dev/null
}
retained_exercise_origin() {
  test -n "$drill_run"
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e --arg run "$drill_run" --arg start "$episode_started" \
      'any(.outcomes[]; .started_at == $start and .origin == "exercise" and .exercise_run == $run)' >/dev/null
}
# Each retained-evidence check is named while it runs, so that a failure says which one (cleanup).
current_check='The resolved episode check'
retained_started_episode resolved
current_check="The Agent's passing check"
retained_agent_check
current_check="The drill's exercise origin"
retained_exercise_origin
current_check=
printf 'Fresh reference install, Agent MCP, SSH recording and recovered drill passed in %ss\n' "$((SECONDS - start))"
smoke_session_access "$session" "$host:22303"
smoke_page_link_revocation "$alert" "$session"
smoke_session_evidence "$session"
smoke_scoped_search

# Give an Agent a vault item and take it back before the backup. The endpoint is inside the Beacon
# container and is unused by the test: the grant is checked without sending any upstream request.
smoke_vault_grant

# Rehearse the documented cold backup and restore with the same Alpine helper. The independent
# epoch is captured from the stopped service into its own directory before restoring the archive.
mkdir "$work/archive" "$work/anchor"
docker compose stop beacon
docker run --rm --volumes-from beacon:ro -v "$work/archive:/backup" -v "$work/anchor:/anchor" alpine \
  sh -ec 'umask 077
    cd /var/lib/beacon
    set -- master.key beacon.db*
    if [ -d recordings ]; then set -- "$@" recordings; fi
    if [ -d vault-attachments ]; then set -- "$@" vault-attachments; fi
    test -s team-credentials/epochs
    cp team-credentials/epochs /anchor/team-credential-epochs
    tar -czf /backup/beacon.tgz "$@" team-credentials/epochs'

volume_name="beacon-smoke-restore-${work##*.}"
if docker volume inspect "$volume_name" >/dev/null 2>&1; then
  echo 'The recovery volume already exists.' >&2
  exit 1
fi
recovery_volume=$(docker volume create "$volume_name")
docker run --rm -v "$recovery_volume:/var/lib/beacon" -v "$work/archive:/backup:ro" alpine \
  sh -ec 'test -z "$(ls -A /var/lib/beacon)"
    tar -C /var/lib/beacon --exclude=team-credentials/epochs -xzf /backup/beacon.tgz
    test -s /var/lib/beacon/master.key
    test -s /var/lib/beacon/beacon.db
    test -d /var/lib/beacon/recordings
    test ! -e /var/lib/beacon/team-credentials/epochs
    chown -R 65532:65532 /var/lib/beacon
    chmod 0700 /var/lib/beacon'
cat > "$work/recovery.compose.yml" <<YAML
volumes:
  beacon-data:
    name: $recovery_volume
    external: true
YAML
restore_compose() { docker compose -f compose.yaml -f "$work/recovery.compose.yml" "$@"; }
restore_compose up -d --no-deps --force-recreate beacon
test "$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/var/lib/beacon"}}{{.Name}}{{end}}{{end}}' beacon)" = "$recovery_volume"
wait_for 'Restored centre is ready' 60 centre_health
smoke_vault_without_anchor

restore_compose stop beacon
docker run --rm --volumes-from beacon -v "$work/anchor:/backup:ro" alpine \
  sh -ec 'test -s /backup/team-credential-epochs
    install -d -m 0700 -o 65532 -g 65532 /var/lib/beacon/team-credentials
    install -m 0600 -o 65532 -g 65532 /backup/team-credential-epochs /var/lib/beacon/team-credentials/epochs
    sync'
restore_compose start beacon
wait_for 'Restored centre is ready with the independent anchor' 60 centre_health

# A fresh sign-in on the restored centre, through REST as the console does.
curl -fsS -c "$work/restored-cookies" -H 'Content-Type: application/json' \
  --data "$(jq -nc --arg password "$password" '{username: "duty-person", password: $password}')" \
  "$status_url/api/v1/sign-in" | jq -e '.status == "signed_in"' >/dev/null
smoke_vault_restored

resolved
retained_agent_check
retained_exercise_origin
printf 'REST and MCP retained the identified Agent passing check before and after cold restore.\n'
printf 'The reference matched the recorded exercise run to the first quorum and preserved it after cold restore.\n'
retained_started_episode resolved
printf 'REST and MCP retained the same started episode while open, after resolution and after cold restore.\n'
retained_designated_machine
printf 'The designated response machine kept probe targets identical and stayed visible in the incident after cold restore.\n'
curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
  jq -e --arg note "$note_text" 'any(.timeline.events[]; .kind == "note" and .text == $note)' >/dev/null
curl -fsS "$status_url/api/v1/sessions/$session/recording" -H "Authorization: Bearer $token" > "$work/restored-recording"
cmp "$work/recording" "$work/restored-recording"
# The fresh console session offers the replay and plays the same recording.
curl -fsS -b "$work/restored-cookies" "$status_url/api/v1/sessions/$session" |
  jq -e '.recording_available and .recording_state == "complete"' >/dev/null
curl -fsS -b "$work/restored-cookies" "$status_url/api/v1/sessions/$session/recording" > "$work/restored-console-recording"
cmp "$work/recording" "$work/restored-console-recording"
smoke_page_links_restored
printf 'Cold SQLite restore preserved account access, the incident note, SSH replay and the vault grant'"'"'s revocation after %ss\n' "$((SECONDS - start))"

# A fresh episode preserves the separate successful Agent and restore checks above. The Bark
# endpoint belongs to this runner and records provider acceptance without reaching a device.
smoke_phone_receiver "$host" 22302 "$work" > "$work/phone.log" 2>&1 &
phone_pid=$!
phone_health() { curl -fsS --noproxy '*' "http://$host:22302/healthz" >/dev/null; }
wait_for 'The isolated phone receiver is listening' 15 phone_health
bark_secrets_json=$(jq -nc --arg u "http://$host:22302/bark" '{bark_url: $u}')
update_settings '.escalation.critical = {channel: "none", buzz: "0s", pushover: "0s", bark: "20s"}' "$bark_secrets_json"
wait_for 'The restored centre is ready for the failed-Agent drill' 45 centre_health
test "$(curl -fsS -o /dev/null -w '%{http_code}' "$status_url/drill/healthz")" = 200
wait_for 'Both probes see a healthy service before the failed-Agent drill' 90 probes 1
smoke_failed_agent_drill "$alert"
smoke_personal_incident
