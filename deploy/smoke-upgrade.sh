#!/usr/bin/env bash
# An installation of v0.3.0-rc.64, made with that release's install.sh (four containers, two host names, vmalert
# judging the resources), on a disposable Linux runner: first only its image becomes this checkout's, then
# compose.yaml replaces its files. The data, the probe that reports to the old host name and the alert that fires
# must come through both, and the alert must stay the same one. smoke-image.sh has built the image.
set -euo pipefail

deploy=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=smoke-common.sh
source "$deploy/smoke-common.sh"
old=v0.3.0-rc.64
new=$(sed -n 's/.*BEACON_VERSION:-\(v[^}]*\)}.*/\1/p' "$deploy/compose.yaml")
if [[ $(uname -s) != Linux ]] || docker container inspect beacon >/dev/null 2>&1 ||
  docker volume inspect beacon_beacon-data >/dev/null 2>&1; then
  echo 'Use a disposable Linux runner with Docker.' >&2
  exit 1
fi
work=$(mktemp -d "${RUNNER_TEMP:?use a disposable Linux runner}/beacon-upgrade.XXXXXX")
status_host=beacon-smoke.internal
metrics_host=beacon-metrics.internal
status_url=https://$status_host
start=$SECONDS
cleanup() {
  local result=$?
  if ((result != 0)); then
    docker compose ps -a >&2 || true
    docker compose logs --tail 60 >&2 || true
    docker logs --tail 20 edge-1 >&2 2>&1 || true
    smoke_ports
  fi
  docker rm -f edge-1 >/dev/null 2>&1 || true
  docker compose down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

# 1. The old installation, with a domain that expires in five days. Its rule looks every 15 seconds here.
git -C "$deploy" fetch -q --depth 1 origin "refs/tags/$old:refs/tags/$old"
git -C "$deploy/.." archive "$old" deploy | tar -x -C "$work"
smoke_https_on_loopback "$work/deploy" # stays when compose.yaml comes
cd "$work/deploy"
sed -i 's/interval: 5m/interval: 15s/' rules/expiry.yml
grep -Fq 'interval: 15s' rules/expiry.yml
printf 'resources:\n  - {name: example.com, kind: domain, expires: %s}\n' "$(date -u -d '+5 days' +%F)" > catalog/resources.yaml
printf '127.0.0.1 %s %s\n' "$status_host" "$metrics_host" | sudo tee -a /etc/hosts >/dev/null
sudo env STATUS_HOST="$status_host" METRICS_HOST="$metrics_host" ACME_EMAIL=ops@ci.invalid sh ./install.sh
docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt "$work/caddy.crt"
sudo install -m 0644 "$work/caddy.crt" /usr/local/share/ca-certificates/beacon-smoke.crt
sudo update-ca-certificates >/dev/null
passed "$old is installed"

beacon() { docker exec beacon beacon "$@"; }
password=$(openssl rand -hex 20)
link=$(beacon setup)
curl -fsS -H "Origin: $status_url" -H 'Content-Type: application/json' \
  --data "$(jq -nc --arg password "$password" '{username: "owner", display_name: "Owner", password: $password}')" \
  "$status_url/api/v1/links/${link##*code=}" | jq -e '.status == "signed_in"' >/dev/null
token=$(beacon token create upgrade -scopes status:read,config:write,accounts:write)
printf '::add-mask::%s\n' "$token"
probe_token=$(beacon enroll probe edge-1)
printf '::add-mask::%s\n' "$probe_token"
printf '%s\n' "$probe_token" > "$work/probe-token"
chmod 0644 "$work/probe-token"
# An agent of the old release, which keeps the old host name throughout.
docker run -d --name edge-1 --network host -v "$work/probe-token:/token:ro" \
  -v /etc/ssl/certs/ca-certificates.crt:/etc/ssl/certs/ca-certificates.crt:ro \
  --entrypoint beacon-probe "ghcr.io/openlinkos/beacon:$old" \
  agent -gateway "https://$metrics_host" -token-file /token -state /tmp/state -interval 15s >/dev/null

api() { curl -fsS --max-time 15 -H "Authorization: Bearer $token" -H 'Content-Type: application/json' "$@"; }
alerts() { # alerts STATE: the resource's alerts in it, each with the time it began
  api "$status_url/api/v1/alerts?state=$1" |
    jq -c '[.alerts[] | select(.labels.alertname == "ResourceExpiring") | [.id, .episode, .starts_at, .severity]]'
}
fires() { test "$(alerts firing | jq length)" = 1; }
wait_for 'vmalert warns of the domain' 240 fires
checked_since() { # checked_since TIME: the probe's result for the monitor beacon is newer
  api "$status_url/api/v1/monitors/beacon" | jq -e --arg since "$1" \
    'any(.location_results[]; .location == "edge-1" and .status == "up" and (.at | sub("\\.[0-9]+"; "") | fromdateiso8601) > ($since | tonumber))' >/dev/null
}
reports() { wait_for "The old probe reports ($1)" 180 checked_since "$(date +%s)"; }
reports "$old"
the_alert=$(alerts firing)
authority=$(beacon machine ca)
monitors=$(api "$status_url/api/v1/monitors" | jq -c '[.monitors[].id] | sort')

# Watches for longer than an alert outlives the judge that no longer repeats it.
same_alert() {
  local until=$((SECONDS + $2))
  while ((SECONDS < until)); do
    if [[ "$(alerts firing)" != "$the_alert" || "$(alerts resolved)" != '[]' ]]; then
      printf 'The alert changed (%s): %s became %s; resolved: %s\n' "$1" "$the_alert" "$(alerts firing)" "$(alerts resolved)" >&2
      return 1
    fi
    sleep 10
  done
  passed "The alert is the same one ($1)"
}
intact() {
  beacon version | grep -F "beacon ${new#v} (" >/dev/null
  test "$(beacon machine ca)" = "$authority"
  test "$(api "$status_url/api/v1/monitors" | jq -c '[.monitors[].id] | sort')" = "$monitors"
  curl -fsS -H "Origin: $status_url" -H 'Content-Type: application/json' \
    --data "$(jq -nc --arg password "$password" '{username: "owner", password: $password}')" \
    "$status_url/api/v1/sign-in" | jq -e '.status == "signed_in"' >/dev/null
  passed "The account, the monitors and the SSH authority are there ($1)"
}
ready() { curl -fsS -o /dev/null http://127.0.0.1:17001/readyz; }

# 2. The new release under the old files: vmalert goes on, and both of them judge the domain.
sudo sed -i "s/^BEACON_VERSION=.*/BEACON_VERSION=$new/" .env
docker compose up -d --wait --wait-timeout 180
wait_for 'It is ready, with vmalert' 60 ready
intact 'new image, old files'
same_alert 'new image, old files' 90
reports 'new image, old files'

# 3. compose.yaml in place of the old files, as the page says it, in this directory, with this checkout's file and
#    these names. The names of the project, its services and its volumes are the same.
on_page reference/deployment.md > "$work/aside" <<'PAGE'
cd /opt/beacon
mkdir old && mv .env compose.yaml Caddyfile install.sh rules metrics secrets catalog monitors old/
curl -fsSLO https://beacon.openlinkos.com/compose.yaml
PAGE
sed -i -e "s#^cd .*#cd '$PWD'#" -e "s#^curl .*#install -m 0644 '$deploy/compose.yaml' compose.yaml#" "$work/aside"
sudo bash -e "$work/aside"
on_page reference/deployment.md <<'PAGE' |
BEACON_PUBLIC_URL=https://status.example.com
COMPOSE_PROFILES=https
CADDY_SITES=https://status.example.com, https://metrics.example.com
PAGE
  sed -e "s/status\.example\.com/$status_host/g" -e "s/metrics\.example\.com/$metrics_host/g" | sudo tee .env >/dev/null
on_page reference/deployment.md > "$work/move" <<'PAGE'
docker compose up -d --remove-orphans
docker network rm beacon
PAGE
bash -e "$work/move"
wait_for 'It answers from compose.yaml' 120 curl -fsS -o /dev/null "$status_url/healthz"
if docker container inspect beacon-vmalert >/dev/null 2>&1; then
  echo 'vmalert is still there.' >&2
  exit 1
fi
intact 'compose.yaml'
reports 'compose.yaml'
same_alert 'compose.yaml, without vmalert' 330
# The old installation expects a Watchdog until it is told that there is no rule engine any more.
version=$(api "$status_url/api/v1/settings/storage" | jq -er '.version')
api -X PATCH "$status_url/api/v1/settings/storage" \
  --data "{\"if_version\": $version, \"settings\": {\"rule_engine\": {\"expected\": false}}}" >/dev/null
wait_for 'It is ready, without vmalert' 30 ready
