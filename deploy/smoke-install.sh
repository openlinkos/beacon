#!/usr/bin/env bash
# What someone new to Beacon does, on a disposable runner with Docker: compose.yaml alone in an empty directory,
# up, the setup link, the first account, a monitor that goes down and comes back, a job that reports in, a second
# probe location, a machine whose session is recorded, and the containers made anew over the same volumes.
# smoke-image.sh has built the image it runs.
set -euo pipefail

deploy=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=smoke-common.sh
source "$deploy/smoke-common.sh"
docker info >/dev/null
if docker container inspect beacon >/dev/null 2>&1 || docker volume inspect beacon_beacon-data >/dev/null 2>&1; then
  echo 'This machine has a Beacon already: use a disposable runner.' >&2
  exit 1
fi
umask 077
work=$(mktemp -d "${RUNNER_TEMP:?use a disposable runner}/beacon-install.XXXXXX")
mkdir "$work/beacon"
install -m 0644 "$deploy/compose.yaml" "$work/beacon/compose.yaml"
cd "$work/beacon"
test "$(ls -A)" = compose.yaml

url=http://localhost:17001
start=$SECONDS
cleanup() {
  local result=$?
  if ((result != 0)); then
    docker compose ps -a >&2 || true
    docker compose logs --tail 60 >&2 || true
    docker logs --tail 20 beacon-probe >&2 2>&1 || true
    if [[ -n "${csrf:-}" ]]; then
      api GET /monitors | jq -c '.monitors[] | {id, state: (.state | {status, reason, failing, since})}' >&2 || true
    fi
    smoke_ports
  fi
  if [[ -s "$work/sshd.pid" ]]; then kill "$(cat "$work/sshd.pid")" 2>/dev/null || true; fi
  docker rm -f beacon-probe >/dev/null 2>&1 || true
  docker volume rm beacon-probe >/dev/null 2>&1 || true
  docker compose down -v >/dev/null 2>&1 || true
}
trap cleanup EXIT
passed() { printf '%4ds  %s\n' "$((SECONDS - start))" "$*"; }
wait_for() {
  local description=$1 deadline=$((SECONDS + $2))
  shift 2
  until "$@"; do
    if ((SECONDS >= deadline)); then
      printf 'Timed out: %s\n' "$description" >&2
      return 1
    fi
    sleep 2
  done
  passed "$description"
}

# 1. One file, one command. The image is this checkout's, so only the others are pulled.
docker compose up -d --wait --wait-timeout 120
curl -fsS "$url/healthz" >/dev/null
curl -fsS "$url/readyz" >/dev/null
passed 'Beacon is up from compose.yaml alone'

# 2. The setup link: in the log, and printed by beacon setup, alone on its standard output.
docker compose logs beacon | grep -F '"setup_link":"http://localhost:17001/workspace/setup?code=' >/dev/null
setup=$(docker compose exec -T beacon beacon setup 2>"$work/setup-notes")
[[ "$setup" == "$url/workspace/setup?code="* ]]
grep -Fq "/workspace/setup?code=${setup##*code=}" "$work/setup-notes"
curl -fsS -o /dev/null "$setup"
link="/api/v1/links/${setup##*code=}"
# The link works at whatever address the page is opened. Its page asks for the language and the time zone, which
# no variable gives.
curl -fsS "http://127.0.0.1:17001$link" |
  jq -e '.kind == "setup" and .role == "owner" and .choose == ["language", "timezone"]' >/dev/null
password=$(openssl rand -hex 20)
account=$(jq -nc --arg password "$password" '{username: "first-person", display_name: "First Person", password: $password,
  language: "en", timezone: "Europe/London"}')
csrf=$(curl -fsS -c "$work/cookies" -H "Origin: $url" -H 'Content-Type: application/json' --data "$account" "$url$link" |
  jq -er 'select(.status == "signed_in" and .user.username == "first-person") | .csrf | select(length > 0)')
test "$(curl -sS -o /dev/null -w '%{http_code}' "$url$link")" = 404
api() {
  local method=$1 path=$2
  shift 2
  curl -fsS --max-time 30 -X "$method" -b "$work/cookies" -H "Origin: $url" -H "X-CSRF-Token: $csrf" \
    -H 'Content-Type: application/json' "$@" "$url/api/v1$path"
}
api GET /me | jq -e '.role == "owner"' >/dev/null
api GET /settings | jq -e '.settings | .language == "en" and .timezone == "Europe/London"' >/dev/null
passed 'The first account is an owner, and its link is used up'

# 3. A monitor, checked from Beacon's own location alone: no other can find a name of compose.yaml's network. What it
#    watches is the metrics store, so that Beacon must see it fail while it cannot write a single result there.
api POST /monitors --data '{"id": "store", "name": "Metrics store", "type": "http", "locations": ["beacon"],
  "target": "http://victoriametrics:8428/health", "interval": 20, "timeout": 5, "severity": "warning"}' >/dev/null
status_is() { api GET "/monitors/$1" | jq -e --arg want "$2" '.state.status == $want' >/dev/null; }
wait_for 'The monitor is up' 120 status_is store up
docker compose stop victoriametrics
wait_for 'The monitor is down while the metrics store is stopped' 180 status_is store down
alert_is() {
  api GET "/alerts?state=$1" |
    jq -e '[.alerts[] | select(.labels.alertname == "ServiceDown" and .service == "store")] | length == 1' >/dev/null
}
wait_for 'It has one alert' 60 alert_is firing
docker compose start victoriametrics
wait_for 'The monitor is up again' 180 status_is store up
wait_for 'Its alert is resolved' 120 alert_is resolved
stored() {
  docker compose exec -T victoriametrics wget -q -O - 'http://127.0.0.1:8428/api/v1/query?query=probe_success' |
    jq -e '[.data.result[] | select(.metric.monitor == "store")] | length > 0' >/dev/null
}
wait_for 'The metrics store has its results' 90 stored

# 4. A job that reports in, at the address the answer gives: the same port as everything else. It reports once, and
#    is not due again before this test ends.
push=$(api POST /monitors --data '{"id": "backup", "name": "Hourly backup", "type": "push", "interval": 3600}' | jq -er '.push_url')
[[ "$push" == "$url"/* ]]
status_is backup unknown
curl -fsS "$push" >/dev/null
wait_for 'The job reported in' 60 status_is backup up

# 5. A second probe location, with the command beacon enroll probe prints. This runner is its own other machine:
#    on the host's network, localhost is Beacon.
api PUT /config/locations/second --data '{"id": "second", "name": "Second", "region": "overseas", "network": "BGP"}' >/dev/null
probe_token=$(docker compose exec -T beacon beacon enroll probe second 2>"$work/probe-notes")
sed -n '/^ *docker run /,/ agent$/p' "$work/probe-notes" > "$work/probe-command"
grep -Fq -- "BEACON_PROBE_GATEWAY=$url" "$work/probe-command"
if grep -Fq -- "$probe_token" "$work/probe-notes"; then
  echo 'The token is in the notes too, though standard output is not a terminal.' >&2
  exit 1
fi
sed -i.bak -e "s/BEACON_PROBE_TOKEN=TOKEN/BEACON_PROBE_TOKEN=$probe_token/" -e 's/docker run -d/docker run -d --network host/' "$work/probe-command"
bash "$work/probe-command" >/dev/null
both_up() {
  api GET /monitors/web | jq -e '[.location_results[] | select(.status == "up") | .location] | unique | length == 2' >/dev/null
}
api POST /monitors --data "{\"id\": \"web\", \"name\": \"Beacon\", \"type\": \"http\", \"target\": \"$url/healthz\", \"interval\": 20, \"timeout\": 5}" >/dev/null
wait_for 'Two locations check a monitor' 120 both_up
probe_healthy() { test "$(docker inspect -f '{{.State.Health.Status}}' beacon-probe)" = healthy; }
wait_for 'The probe container is healthy' 90 probe_healthy

# 6. A machine that trusts Beacon's certificates, a command on it, and its recording.
host=$(docker network inspect beacon_default --format '{{(index .IPAM.Config 0).Gateway}}')
if [[ ! -x /usr/sbin/sshd ]]; then
  sudo apt-get -qq update
  sudo apt-get -y -qq install openssh-server >/dev/null
fi
ssh-keygen -q -t ed25519 -N '' -f "$work/host_key"
docker compose exec -T beacon beacon machine ca > "$work/ca.pub"
cat > "$work/sshd.conf" <<CONFIG
ListenAddress $host
Port 22300
HostKey $work/host_key
PidFile $work/sshd.pid
TrustedUserCAKeys $work/ca.pub
AuthenticationMethods publickey
PasswordAuthentication no
UsePAM no
CONFIG
/usr/sbin/sshd -f "$work/sshd.conf" -E "$work/sshd.log"
docker compose exec -T beacon beacon machine add target "$host:22300" -user "$(id -un)" >/dev/null
docker compose exec -T beacon beacon access add -name 'First person' -subjects user:first-person -machines target >/dev/null
session=$(api POST /machines/target/run --data '{"command": "echo recorded-by-beacon"}' |
  jq -er 'select(.exit_code == 0 and .stdout == "recorded-by-beacon\n") | .session')
api GET "/sessions/$session/recording" > "$work/recording"
grep -Fq recorded-by-beacon "$work/recording"
passed 'A command ran on a machine and was recorded'

# 7. Whose address a request is recorded with. A proxy on this host is believed; someone on the network who
#    names another address, once the port is open to them, is not.
sign_in_from() { # sign_in_from ADDRESS CLAIMED: the address the sign-in log has for a wrong password
  curl -sS -o /dev/null -H "X-Forwarded-For: $2" -H 'Content-Type: application/json' \
    --data '{"username": "first-person", "password": "not the password"}' "http://$1:17001/api/v1/sign-in"
  api GET '/sign-ins?result=wrong_password&limit=1' | jq -er '.sign_ins[0].address'
}
test "$(sign_in_from 127.0.0.1 203.0.113.7)" = 203.0.113.7
passed 'A reverse proxy on the host is trusted'

# 8. Everything made anew over the same volumes, now with the port open to the network from .env.
printf 'BEACON_BIND=0.0.0.0\n' > .env
judged() { api GET "/monitors/$1" | jq -ce '.state | [.status, .since]'; }
backup=$(judged backup)
docker compose down
docker compose up -d --wait --wait-timeout 120
api GET /me | jq -e '.username == "first-person"' >/dev/null
api GET "/sessions/$session/recording" | cmp - "$work/recording"
status_is store up
status_is backup up
test "$(judged backup)" = "$backup"
passed 'The account, its sign-in, the recording and the monitors outlive the containers'
outside=$(ip -4 route get 192.0.2.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')
recorded=$(sign_in_from "$outside" 203.0.113.8)
if [[ "$recorded" == 203.0.113.8 ]]; then
  echo 'Beacon believed the address someone on the network claimed.' >&2
  exit 1
fi
passed "A claimed address from the network is not believed ($recorded was recorded)"
wait_for 'Both locations still report' 120 both_up
wait_for 'Beacon is ready' 60 curl -fsS -o /dev/null "$url/readyz"
