#!/usr/bin/env bash
# Runs the commands of the documentation as its pages give them (on_page), each part on a disposable runner of its
# own, where Docker has the image smoke-image.sh built:
#   bash deploy/smoke-docs.sh backup            back up; restore over the data and on an empty server
#   bash deploy/smoke-docs.sh postgresql        move to PostgreSQL; back up and restore there
#   bash deploy/smoke-docs.sh victoriametrics   a VictoriaMetrics of one's own
#   bash deploy/smoke-docs.sh vmalert           rules of one's own
# What was kept is proved by an item of the vault with its password and its file, and by a command on a machine with the
# recording of its session.
set -euo pipefail

part=${1:?backup, postgresql, victoriametrics or vmalert}
deploy=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=smoke-common.sh
source "$deploy/smoke-common.sh"
docker info >/dev/null
if docker container inspect beacon >/dev/null 2>&1 || docker volume inspect beacon_beacon-data >/dev/null 2>&1; then
  echo 'This machine has a Beacon already: use a disposable runner.' >&2
  exit 1
fi
work=$(mktemp -d "${RUNNER_TEMP:?use a disposable runner}/beacon-docs.XXXXXX")
url=http://localhost:17001
start=$SECONDS
cleanup() {
  local result=$?
  if ((result != 0)); then
    docker compose ps -a >&2 || true
    docker compose logs --tail 60 >&2 || true
    docker logs --tail 20 beacon-test-store >&2 2>&1 || true
    smoke_ports
  fi
  if [[ -s "$work/sshd.pid" ]]; then kill "$(cat "$work/sshd.pid")" 2>/dev/null || true; fi
  docker rm -f beacon-test-store >/dev/null 2>&1 || true
  docker compose down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

# run PAGE: runs a block of commands of the page (the standard input), as someone does who copies it.
run() {
  local commands
  commands=$(mktemp "$work/commands.XXXXXX")
  on_page "$1" > "$commands"
  bash -e "$commands" < /dev/null
}
answers() { wait_for "${1:-Beacon answers}" 120 curl -fsS -o /dev/null "$url/healthz"; }
ready() { wait_for 'Beacon is ready' 120 curl -fsS -o /dev/null "$url/readyz"; }

# The one-time link makes the account; signing in again is what someone does after a restore.
password=$(openssl rand -hex 20)
api() {
  local method=$1 path=$2
  shift 2
  curl -fsS --max-time 30 -X "$method" -b "$work/cookies" -H "Origin: $url" -H "X-CSRF-Token: $csrf" \
    -H 'Content-Type: application/json' "$@" "$url/api/v1$path"
}
first_account() {
  local link
  link=$(docker compose exec -T beacon beacon setup 2>/dev/null)
  csrf=$(jq -nc --arg password "$password" '{username: "first-person", display_name: "First Person", password: $password,
    language: "en", timezone: "Europe/London"}' |
    curl -fsS -c "$work/cookies" -H "Origin: $url" -H 'Content-Type: application/json' --data @- \
      "$url/api/v1/links/${link##*code=}" | jq -er '.csrf | select(length > 0)')
}
sign_in() {
  rm -f "$work/cookies"
  jq -nc --arg password "$password" '{username: "first-person", password: $password}' |
    curl -fsS -c "$work/cookies" -H "Origin: $url" -H 'Content-Type: application/json' --data @- "$url/api/v1/sign-in" |
    jq -e '.status == "signed_in"' >/dev/null
  csrf=$(curl -fsS -b "$work/cookies" "$url/api/v1/me" | jq -er '.csrf | select(length > 0)')
}

# add NAME: an item of the vault with a password and a file, and a command on the machine, whose session is recorded.
add() {
  local kept=$work/$1 item
  mkdir "$kept"
  openssl rand -hex 16 | tr -d '\n' > "$kept/password"
  openssl rand -hex 2000 > "$kept/file"
  item=$(jq -nc --arg name "$1" --rawfile password "$kept/password" \
    '{type: "login", name: $name, login: {username: "someone", password: $password}}' |
    api POST /vault/items --data @- | jq -er '.id | select(length > 0)')
  printf '%s' "$item" > "$kept/item"
  api POST "/vault/items/$item/attachments?name=notes.txt" -H 'Content-Type: application/octet-stream' \
    --data-binary "@$kept/file" | jq -er '.id | select(length > 0)' > "$kept/attachment"
  api POST /machines/target/run --data "{\"command\": \"echo made-$1\"}" |
    jq -er 'select(.exit_code == 0) | .session' > "$kept/session"
  recording "$1" > "$kept/recording"
  grep -Fq "made-$1" "$kept/recording"
  passed "Made: $1"
}
recording() { api GET "/sessions/$(cat "$work/$1/session")/recording"; }
there() { # there NAME: what add made, whole
  local kept=$work/$1
  api POST "/vault/items/$(cat "$kept/item")/reveal" --data '{"field": "password", "purpose": "view"}' |
    jq -e --rawfile password "$kept/password" '.login.password == $password' >/dev/null
  api POST "/vault/items/$(cat "$kept/item")/attachments/$(cat "$kept/attachment")/download" --data '{}' | cmp - "$kept/file"
  recording "$1" | cmp - "$kept/recording"
  api GET "/commands?session=$(cat "$kept/session")" | jq -e --arg command "echo made-$1" 'any(.commands[]; .command == $command)' >/dev/null
  passed "There, whole: $1"
}
gone() { # gone NAME: nothing of it is there
  local path
  for path in "/vault/items/$(cat "$work/$1/item")" "/sessions/$(cat "$work/$1/session")/recording"; do
    test "$(curl -sS -o /dev/null -w '%{http_code}' -b "$work/cookies" "$url/api/v1$path")" = 404
  done
  passed "Gone: $1"
}

# A certificate for a name that is its own authority, which Beacon trusts through SSL_CERT_FILE in .env. The server
# beacon-test-store, which has the name, stands for one on another machine.
certificate() {
  mkdir "$work/tls"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj "/CN=$1" -addext "subjectAltName=DNS:$1" \
    -keyout "$work/tls/key.pem" -out "$work/tls/cert.pem" 2>/dev/null
  chmod 0644 "$work/tls/cert.pem"
  docker compose cp "$work/tls/cert.pem" beacon:/var/lib/beacon/test-store.pem
  echo 'SSL_CERT_FILE=/var/lib/beacon/test-store.pem' >> .env
}

mkdir "$work/beacon"
install -m 0644 "$deploy/compose.yaml" "$work/beacon/compose.yaml"
cd "$work/beacon"
printf 'BEACON_PUBLIC_URL=%s\n' "$url" > .env

back_up() {
  run guide/backup.md <<'PAGE'
mkdir -p -m 700 backup && cp compose.yaml backup/
docker compose stop beacon
docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
  tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
docker compose start beacon
PAGE
}
restore() {
  run guide/backup.md <<'PAGE'
docker compose up --no-start && docker compose stop beacon
docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
  cd /var/lib/beacon && test -s /backup/master.key && tar -tzf /backup/beacon.tgz >/dev/null &&
  rm -rf ./* && tar -xzf /backup/beacon.tgz && cp /backup/master.key . && chown -R 65532:65532 .'
docker compose up -d
PAGE
}
new_folder() { # new_folder NAME: a folder with the four files a restore needs, and into it
  local from=$work/beacon
  mkdir "$work/$1"
  cp "$from/backup/compose.yaml" "$from/.env" "$from/master.key" "$work/$1/"
  cp "$from"/backup/beacon-*.tgz "$work/$1/beacon.tgz"
  cd "$work/$1"
}
check() {
  run guide/backup.md <<'PAGE'
docker compose exec beacon beacon storage check
PAGE
  sign_in
}

case $part in
backup)
  docker compose up -d --wait --wait-timeout 120
  first_account
  smoke_machine
  add before
  metrics() { # metrics: how many results of the monitor web are older than the file since
    docker compose exec -T victoriametrics wget -q -O - \
      "http://127.0.0.1:8428/api/v1/query?query=count_over_time(probe_success%7Bmonitor%3D%22web%22%7D%5B1h%5D)&time=$(cat "$work/since")" |
      jq -e '[.data.result[].value[1] | tonumber] | add > 0' >/dev/null
  }
  measured() { date +%s > "$work/since"; metrics; }
  api POST /monitors --data "{\"id\": \"web\", \"name\": \"Web\", \"type\": \"http\", \"locations\": [\"beacon\"], \"interval\": 20,
    \"timeout\": 5, \"target\": \"http://localhost:17001/healthz\"}" >/dev/null
  wait_for 'There is a monitoring history' 150 measured

  run guide/backup.md <<'PAGE'
docker compose cp beacon:/var/lib/beacon/master.key .
PAGE
  test "$(stat -c '%a %u' master.key)" = "600 $(id -u)"
  back_up
  tar -tzf backup/beacon-*.tgz > "$work/listed"
  grep -Fxq ./beacon.db "$work/listed"
  if grep -Fq master.key "$work/listed"; then
    echo 'The key file is in the backup.' >&2
    exit 1
  fi
  run guide/backup.md <<'PAGE'
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD/backup":/backup alpine \
  tar -czf /backup/metrics-$(date +%F).tgz -C /storage .
docker compose start victoriametrics
PAGE
  answers 'Beacon answers after the backup'
  there before
  add after

  # Over the data of this server, from another folder, while everything runs.
  new_folder over
  restore
  answers 'Beacon answers, restored over its data'
  check
  there before
  gone after

  # Without its key file nothing is replaced, and with a wrong one Beacon says so.
  add later
  mv master.key "$work/right.key"
  if restore; then
    echo 'It went on without a key file.' >&2
    exit 1
  fi
  docker compose up -d
  answers 'Beacon answers over the data it had'
  sign_in
  there later
  openssl rand -hex 32 > master.key
  restore
  says_so() { docker compose logs beacon 2>&1 | grep -Fq 'master key is invalid'; }
  wait_for 'With another key file the log says so' 60 says_so
  cp "$work/right.key" master.key
  restore
  answers 'Beacon answers, with the right key file put back'
  check
  there before
  gone later

  # On a server that has nothing: the history comes back with its own archive.
  docker compose down -v
  new_folder empty
  cp "$work/beacon"/backup/metrics-*.tgz metrics.tgz
  restore
  answers 'Beacon answers, restored on an empty server'
  check
  there before
  gone after
  docker compose stop victoriametrics
  docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD":/backup alpine \
    sh -c 'rm -rf /storage/* && tar -xzf /backup/metrics.tgz -C /storage'
  docker compose start victoriametrics
  wait_for 'The monitoring history is there' 60 metrics
  ready
  ;;

postgresql)
  docker compose up -d --wait --wait-timeout 120
  first_account
  smoke_machine
  add before
  certificate db.example.com
  sudo chown 999:999 "$work/tls/key.pem" # the server's own user, who alone may read it
  database_password=$(openssl rand -hex 20)
  docker run -d --name beacon-test-store --network beacon_default --network-alias db.example.com \
    -e POSTGRES_USER=beacon -e POSTGRES_PASSWORD="$database_password" -v "$work/tls:/tls:ro" postgres:16 \
    -c ssl=on -c ssl_cert_file=/tls/cert.pem -c ssl_key_file=/tls/key.pem >/dev/null
  database() { docker exec -i beacon-test-store "$@"; }
  wait_for 'PostgreSQL answers' 60 database pg_isready -q -h 127.0.0.1 -U beacon

  on_page reference/deployment.md > compose.override.yaml <<'PAGE'
services:
  beacon:
    environment:
      BEACON_STORAGE_DRIVER: postgres
      BEACON_POSTGRES_DSN_FILE: /run/secrets/postgres-dsn
    secrets: [postgres-dsn]
secrets:
  postgres-dsn:
    environment: POSTGRES_DSN
PAGE
  on_page reference/deployment.md <<'PAGE' | sed "s/PASSWORD/$database_password/" >> .env
POSTGRES_DSN=postgres://beacon:PASSWORD@db.example.com:5432/beacon?sslmode=verify-full
PAGE
  run reference/deployment.md <<'PAGE'
docker compose stop beacon
docker compose run --rm beacon storage migrate -to postgres -postgres-dsn-file /run/secrets/postgres-dsn
PAGE
  docker compose up -d
  answers 'Beacon answers on PostgreSQL'
  on_postgresql() { docker compose exec -T beacon beacon storage check | tee /dev/stderr | grep -i '^storage: .*postgres' >/dev/null; }
  on_postgresql
  sign_in
  there before
  add moved

  # The volume first, then the database: what changes in between is in the newer of the two, the database.
  docker compose cp beacon:/var/lib/beacon/master.key .
  dump() { database pg_dump -U beacon --clean --if-exists beacon > "$work/$1.sql"; }
  load() {
    docker compose stop beacon
    database psql -q -v ON_ERROR_STOP=1 -U beacon beacon < "$work/$1.sql" >/dev/null
  }
  dump too-early
  add meanwhile
  back_up
  answers
  add between
  dump database
  add after
  new_folder over
  cp "$work/beacon/compose.override.yaml" .
  load database
  restore
  answers 'Beacon answers, restored on PostgreSQL'
  check
  on_postgresql
  there before
  there moved
  there meanwhile
  gone after
  api POST "/vault/items/$(cat "$work/between/item")/reveal" --data '{"field": "password", "purpose": "view"}' |
    jq -e --rawfile password "$work/between/password" '.login.password == $password' >/dev/null
  passed 'The vault is open, with what was added between the two backups'
  ready
  # The other way round the database is older than the vault's anchor in the volume, as after a rollback.
  load too-early
  docker compose up -d
  answers 'Beacon answers over a database older than its volume'
  sign_in
  curl -sS -b "$work/cookies" "$url/api/v1/vault/items" | jq -e '.code == "vault.unavailable"' >/dev/null
  passed 'The vault stays shut'
  ;;

victoriametrics)
  on_page reference/deployment.md > compose.override.yaml <<'PAGE'
services:
  beacon:
    environment:
      BEACON_VM_URL: https://metrics.example.com
    depends_on: !reset []
  victoriametrics: !reset null
PAGE
  store_password=$(openssl rand -hex 20)
  printf 'BEACON_VM_USER=beacon\nBEACON_VM_PASSWORD=%s\n' "$store_password" >> .env
  docker compose up --no-start
  certificate metrics.example.com
  image=$(sed -n 's/^ *image: \(victoriametrics\/victoria-metrics:.*\)/\1/p' compose.yaml)
  docker run -d --name beacon-test-store --network beacon_default --network-alias metrics.example.com \
    -p 127.0.0.1:8443:443 -v "$work/tls:/tls:ro" "$image" -httpListenAddr=:443 -tls -tlsCertFile=/tls/cert.pem \
    -tlsKeyFile=/tls/key.pem -httpAuth.username=beacon -httpAuth.password="$store_password" >/dev/null
  docker compose up -d --wait --wait-timeout 120
  test "$(docker compose ps -a --services)" = beacon
  first_account
  ready
  api POST /monitors --data "{\"id\": \"web\", \"name\": \"Web\", \"type\": \"http\", \"locations\": [\"beacon\"], \"interval\": 20,
    \"timeout\": 5, \"target\": \"$url/healthz\"}" >/dev/null
  store() {
    curl -fsS --cacert "$work/tls/cert.pem" --resolve metrics.example.com:8443:127.0.0.1 "$@" \
      'https://metrics.example.com:8443/api/v1/query?query=probe_success'
  }
  if store >/dev/null 2>&1; then
    echo 'The store answers without the password: this test proves nothing.' >&2
    exit 1
  fi
  stored() {
    store -u "beacon:$store_password" | jq -e '[.data.result[] | select(.metric.monitor == "web")] | length > 0' >/dev/null
  }
  wait_for 'The results are in the VictoriaMetrics of our own' 150 stored
  ready
  ;;

vmalert)
  docker compose up -d --wait --wait-timeout 120
  first_account
  cp -R "$deploy/compose.vmalert.yaml" "$deploy/metrics" "$deploy/rules" .
  cat > rules/own.yml <<'YAML'
groups:
  - name: own
    rules:
      - alert: OurOwnRule
        expr: vector(1)
        labels: {severity: warning, service: own}
        annotations: {summary: A rule of our own}
YAML
  # The two files of someone who has an override too.
  printf 'services:\n  beacon:\n    labels: {example.override: "yes"}\n' > compose.override.yaml
  rules_token=$(docker compose exec beacon beacon config rules-token)
  printf '::add-mask::%s\n' "$rules_token"
  on_page reference/deployment.md <<'PAGE' | sed -e "s/=TOKEN\$/=$rules_token/" -e '/^COMPOSE_FILE=/s/$/:compose.override.yaml/' >> .env
BEACON_RULES_TOKEN=TOKEN
COMPOSE_FILE=compose.yaml:compose.vmalert.yaml
PAGE
  docker compose up -d
  answers 'Beacon answers beside vmalert'
  test "$(docker inspect -f '{{index .Config.Labels "example.override"}}' beacon)" = yes
  expected() { api GET /settings/storage | jq -e '.settings.rule_engine.expected == true' >/dev/null; }
  wait_for 'The Watchdog arrives, and Beacon expects it from now on' 180 expected
  own_alert() { api GET '/alerts?state=firing' | jq -e '[.alerts[] | select(.labels.alertname == "OurOwnRule")] | length == 1' >/dev/null; }
  wait_for 'A rule of our own has its alert' 180 own_alert
  test "$(docker inspect -f '{{.State.Health.Status}}' "$(docker compose ps -q vmalert)")" = healthy
  ready
  ;;

*)
  echo "No such part: $part" >&2
  exit 2
  ;;
esac
