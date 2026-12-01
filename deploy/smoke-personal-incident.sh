#!/usr/bin/env bash
# Sourced by smoke.sh on the disposable reference runner, after its failed-Agent drill.
# shellcheck disable=SC2154 # smoke.sh supplies the URLs, its work directory and read token.

smoke_personal_group() {
  curl -fsS --max-time 8 "$status_url/api/v1/alerts?state=all" -H "Authorization: Bearer $token" |
    jq -er --arg state "$1" '
      first(.alerts[] | select(.labels.alertname == "ReferencePersonalSSH" and
        .service == "reference-personal-ssh" and .severity == "info" and .status == $state and
        .channel == "none" and ([.agents[]?] | length == 0))) | [.id, .episode] | @tsv'
}

smoke_personal_session() {
  curl -fsS --max-time 8 "$status_url/api/v1/sessions?machine=target&agent=$1" -H "Authorization: Bearer $token" |
    jq -er --arg person "$1" 'first(.sessions[] | select(.agent == $person and
      .principal == ("user:" + $person) and .machine == "target" and .via == "ssh" and
      .kind == "exec" and .command == "id -un" and .exit == 0 and .recording_state == "complete")) | .id'
}

# An on-call person opens the incident from its link, adds their own SSH key, reaches the incident's machine
# with their own ssh, and finds the recorded session on the same incident: all as the console does, through
# REST with their session.
smoke_personal_incident() (
  local port=${1:-17002} person=smoke-personal-duty publisher=smoke-personal-publisher
  local send_token fixture group episode page entry pinned remote_user session replay
  local personal_dir="$work/personal-incident" fixture_open=true
  mkdir -m 700 "$personal_dir"
  send_token=$(beacon token create "$publisher" -scopes alerts:send -expires 1h)
  printf '::add-mask::%s\n' "$send_token"
  fixture=$(jq -nc '[{labels:{alertname:"ReferencePersonalSSH",service:"reference-personal-ssh",severity:"info",machine:"target"},
    annotations:{summary:"Reference personal SSH exercise"}, startsAt:(now | todate), endsAt:(now+240 | todate)}]')
  post_fixture() {
    curl -fsS --max-time 8 -o /dev/null -H "Authorization: Bearer $send_token" -H 'Content-Type: application/json' \
      --data "$1" "$metrics_url/api/v2/alerts"
  }
  resolve_fixture() {
    post_fixture "$(jq -c '.[0].endsAt=(now-1 | todate)' <<< "$fixture")"
  }
  # shellcheck disable=SC2329 # called by the EXIT trap in the test subshell
  close_fixture() {
    if [[ "$fixture_open" == true ]]; then
      resolve_fixture || true
    fi
    beacon token revoke "$publisher" >/dev/null || true
    rm -f "$personal_dir/key"
  }
  trap close_fixture EXIT
  post_fixture "$fixture"
  wait_for 'The isolated info incident is firing' 50 smoke_personal_group firing > "$personal_dir/group"
  IFS=$'\t' read -r group episode < "$personal_dir/group"
  [[ "$group" =~ ^[0-9a-f]{12}$ && "$episode" =~ ^[0-9a-f]{16}$ ]]
  page="/console/alerts/$group/episodes/$episode"
  entry="$status_url/workspace/sign-in?next=$(jq -nr --arg page "$page" '$page | @uri')"

  smoke_shift_sign_in "$person" "$entry" "$page"
  person_api() { smoke_shift_api "$person" "$@"; }
  # The incident names its machine, which the person reaches, but they have no SSH key of their own yet.
  person_api GET "/alerts/$group" |
    jq -e --arg episode "$episode" '.alert.episode == $episode and .alert.status == "firing" and
      (.evidence.done.machines | index("target") != null)' >/dev/null
  person_api GET /machines |
    jq -e 'any(.machines[]; .name == "target" and .reachable and any(.access[]; .account == "beacon"))' >/dev/null
  person_api GET /ssh-keys | jq -e '.keys | length == 0' >/dev/null
  # The console adds the key through REST with the person's session and its CSRF secret.
  ssh-keygen -q -t ed25519 -N '' -f "$personal_dir/key"
  test "$(curl -sS --max-time 10 -b "$work/$person.cookies" -H 'Content-Type: application/json' \
    --data "$(jq -nc --rawfile key "$personal_dir/key.pub" '{key: $key}')" -o /dev/null -w '%{http_code}' \
    "$status_url/api/v1/ssh-keys")" = 403
  person_api POST /ssh-keys --data "$(jq -nc --rawfile key "$personal_dir/key.pub" '{key: $key}')" >/dev/null
  person_api GET /ssh-keys |
    jq -e --arg fingerprint "$(ssh-keygen -l -E sha256 -f "$personal_dir/key.pub" | awk '{print $2}')" \
      'tostring | contains($fingerprint)' >/dev/null

  # The person's own ssh needs the channel's address and its host key, which it pins under the alias beacon.
  pinned=$(curl -fsS -H "Authorization: Bearer $token" "$status_url/api/v1/ssh" | jq -er '.host_key' | awk '{print $1, $2}')
  test -n "$pinned"
  person_api GET /ssh | jq -e --arg address "$status_host:$port" --arg key "$pinned" \
    '.address == $address and (.host_key | startswith($key))' >/dev/null
  printf 'beacon %s\n' "$pinned" > "$personal_dir/known_hosts"
  cat > "$personal_dir/ssh-config" <<CONFIG
Host beacon-target
  HostName $status_host
  Port $port
  User target
  HostKeyAlias beacon
  IdentityFile "$personal_dir/key"
  IdentitiesOnly yes
  ControlPath none
  UserKnownHostsFile "$personal_dir/known_hosts"
  GlobalKnownHostsFile /dev/null
  StrictHostKeyChecking yes
  BatchMode yes
  ConnectTimeout 5
CONFIG
  remote_user=$(timeout 25s ssh -F "$personal_dir/ssh-config" -nT beacon-target id -un)
  test "$remote_user" = beacon

  wait_for 'The direct SSH session was recorded under the on-call account' 18 smoke_personal_session "$person" > "$personal_dir/session"
  session=$(head -1 "$personal_dir/session")
  [[ "$session" =~ ^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}-[0-9]+$ ]]
  # Back on the incident, the person finds their own session there and replays it.
  replay="$status_url/workspace/sign-in?next=$(jq -nr --arg page "/console/sessions/$session" '$page | @uri')"
  person_api GET "/alerts/$group" |
    jq -e --arg id "$session" --arg person "$person" --arg replay "$replay" \
      'any(.evidence.done.sessions[]; .id == $id and .agent == $person and .page == $replay)' >/dev/null
  person_api GET "/sessions/$session" | jq -e --arg person "$person" '.agent == $person and .recording_available' >/dev/null
  person_api GET "/sessions/$session/recording" > "$personal_dir/recording"
  test -s "$personal_dir/recording"

  resolve_fixture
  fixture_open=false
  wait_for 'The isolated info incident resolved' 15 smoke_personal_group resolved > "$personal_dir/resolved"
  test "$(head -1 "$personal_dir/group")" = "$(head -1 "$personal_dir/resolved")"
  printf 'Personal SSH first-use passed: the on-call account returned to the same incident and replayed its own command.\n'
)
