#!/usr/bin/env bash
# Sourced by smoke.sh on the disposable reference runner. The phone receiver only records requests.

smoke_runner_reports_supported() {
  local help
  help=$("$1" -help 2>&1) || true
  grep -Eq '^[[:space:]]+-report-url([[:space:]]|$)' <<< "$help" &&
    grep -Eq '^[[:space:]]+-report-token-file([[:space:]]|$)' <<< "$help"
}

smoke_phone_receiver() {
  exec python3 - "$1" "$2" "$3" <<'PY'
from http.server import BaseHTTPRequestHandler, HTTPServer
from ipaddress import ip_address
import json
from pathlib import Path
import re
import sys
import time
from urllib.parse import parse_qs, urlsplit

host, port, receipt_dir = sys.argv[1:]
if not ip_address(host).is_private:
    sys.exit("Use a private test address for the receiver")

class Receiver(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/healthz":
            self.send_error(404)
            return
        self.send_response(204)
        self.end_headers()

    def do_POST(self):
        if self.path != "/bark":
            self.send_error(404)
            return
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= 4096 or self.headers.get_content_type() != "application/json":
                raise ValueError("invalid request")
            payload = json.loads(self.rfile.read(size))
            if payload["level"] != "critical" or not isinstance(payload["url"], str):
                raise ValueError("missing critical incident notification")
            targets = parse_qs(urlsplit(payload["url"]).query).get("next", [])
            match = re.fullmatch(r"/console/alerts/([0-9a-f]{12})(?:/episodes/[0-9a-f]{16})?", targets[0]) if len(targets) == 1 else None
            if not match:
                raise ValueError("missing alert group")
        except (ValueError, TypeError, KeyError):
            self.send_error(400)
            return
        # The test CA can also trigger a certificate alert. Keep each group's receipt separately.
        receipt = Path(receipt_dir) / f"phone-{match[1]}.json"
        tmp = receipt.with_suffix(".tmp")
        tmp.write_text(json.dumps({"received_at": time.time(), "payload": payload}), encoding="utf-8")
        tmp.replace(receipt)
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"code":200,"message":"success"}')

with HTTPServer((host, int(port)), Receiver) as server:
    server.serve_forever()
PY
}

# The person joins through the invitation and signs in through the received link, as the console's pages
# do over REST. Separate cookie jars for the invitation and the sign-in exercise the received link without
# a session. The sign-in's CSRF secret is kept beside its cookie jar for the person's changes.
smoke_shift_sign_in() {
  local person=$1 entry=$2 page=$3 invite code secret next
  secret=$(openssl rand -hex 20)
  invite=$(beacon user invite -role oncall -note "Reference drill: $person" 2>"$work/$person.invite.log")
  [[ "$invite" == "$status_url/workspace/join?code="* ]]
  code=${invite##*code=}
  curl -fsS "$status_url/api/v1/links/$code" |
    jq -e --arg note "Reference drill: $person" '.kind == "invite" and .role == "oncall" and .note == $note' >/dev/null
  curl -fsS -c "$work/$person.join" -H "Origin: $status_url" -H 'Content-Type: application/json' \
    --data "$(jq -nc --arg username "$person" --arg password "$secret" '{username: $username, password: $password}')" \
    "$status_url/api/v1/links/$code" |
    jq -e --arg person "$person" '.status == "signed_in" and .user.username == $person and .user.role == "oncall"' >/dev/null
  [[ "$entry" == "$status_url/workspace/sign-in?next="* ]]
  next=$(python3 -c 'import sys; from urllib.parse import parse_qs, urlsplit; print(*parse_qs(urlsplit(sys.argv[1]).query)["next"])' "$entry")
  test "$next" = "$page"
  curl -fsS -o /dev/null "$entry"
  curl -fsS -c "$work/$person.cookies" -H "Origin: $status_url" -H 'Content-Type: application/json' \
    --data "$(jq -nc --arg username "$person" --arg password "$secret" --arg next "$next" '{username: $username, password: $password, next: $next}')" \
    "$status_url/api/v1/sign-in" > "$work/$person.sign-in.json"
  jq -e --arg person "$person" --arg page "$page" '.status == "signed_in" and .user.username == $person and .next == $page' \
    "$work/$person.sign-in.json" >/dev/null
  jq -er '.csrf | select(length > 0)' "$work/$person.sign-in.json" > "$work/$person.csrf"
  rm "$work/$person.sign-in.json"
  printf '::add-mask::%s\n' "$(cat "$work/$person.csrf")"
}

# REST with the person's console session: the cookie, and the CSRF secret and origin the console's changes carry.
smoke_shift_api() {
  local person=$1 method=$2 path=$3
  shift 3
  curl -fsS --max-time 60 -X "$method" -b "$work/$person.cookies" -H "Origin: $status_url" \
    -H "X-CSRF-Token: $(cat "$work/$person.csrf")" -H 'Content-Type: application/json' "$@" "$status_url/api/v1$path"
}

# The person opens the incident the link named, still firing and held by holder (none: nobody yet), sees the
# hook's failed run, and acknowledges it with a note: a claim, or a takeover from the holder.
smoke_shift_claim() {
  local person=$1 page=$2 holder=$3 note=$4 group=${2#/console/alerts/}
  group=${group%%/*}
  smoke_shift_api "$person" GET "/alerts/$group" > "$work/$person.alert.json"
  jq -e --arg episode "${page##*/}" --arg holder "$holder" '.alert | .status == "firing" and .episode == $episode and
    (if $holder == "" then .ack == null else .ack.by == $holder and .ack.kind == "person" end)' "$work/$person.alert.json" >/dev/null
  smoke_failed_run_shown < "$work/$person.alert.json"
  smoke_shift_api "$person" POST "/alerts/$group/ack" --data "$(jq -nc --arg note "$note" '{note: $note}')" |
    jq -e --arg person "$person" --arg note "$note" --arg episode "${page##*/}" '.episode == $episode and
      (.ack | .by == $person and .via == "console" and .kind == "person" and .note == $note)' >/dev/null
}

# An alert's detail on stdin shows the hook's acceptance of the signed wake and its programme's exit 79,
# both for the same delivery.
smoke_failed_run_shown() {
  local delivery
  delivery=$(jq -er '.delivery' "$work/hook.json") || return 1
  jq -e --arg delivery "$delivery" '.timeline |
      any(.events[]; .kind == "agent" and .by == "smoke-oncall" and .event == "firing" and .id == $delivery and .result == "ok") and
      any(.events[]; .kind == "agent_run" and .event == "firing" and .id == $delivery and
        .by == "smoke-oncall" and .via == "api" and .result == "failed" and .exit == 79)' >/dev/null
}

smoke_failed_wake() {
  hook_firing || return 1
  local delivery
  delivery=$(jq -er '.delivery' "$work/hook.json") || return 1
  grep -Fq "delivery=$delivery event=firing alert=$alert exit=79" "$work/oncall.log" || return 1
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -er --arg delivery "$delivery" '
      [.timeline.events[] | select(.kind == "agent" and .event == "firing" and .id == $delivery and .result == "ok") | .at][0] // empty' \
      > "$work/wake-accepted-at"
}

smoke_failed_run_report() {
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" | smoke_failed_run_shown
}

smoke_phone_acceptance() {
  [[ -s "$work/phone-$alert.json" ]] &&
    curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -er '[.timeline.events[] | select(.kind == "notification" and .via == "bark" and .result == "ok") | .at][0] // empty' \
      > "$work/phone-accepted-at"
}

# Beacon judges the drill monitor itself: down, with the 503 as its reason, from both locations.
smoke_service_down() {
  curl -fsS --max-time 5 "$status_url/api/v1/monitors/drill" -H "Authorization: Bearer $token" |
    jq -e '.state | .status == "down" and .reason == "http_status" and (.failing | sort) == ["edge-1", "edge-2"]' >/dev/null
}

smoke_now() {
  python3 -c 'import time; print(time.time())'
}

smoke_failed_evidence() {
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e '.evidence.probes.results | length == 2 and all(.[]; .ok == false and .reason == "http_status" and .http_status == 503) and
      (map(.location) | unique | sort == ["edge-1", "edge-2"])' >/dev/null
}

smoke_failed_agent_drill() {
  local previous_alert=${1:-} previous='' previous_link='' alert drill_start page episode entry first second first_note second_note check
  local fault_requested fault_confirmed probes_observed rule_observed group_observed
  drill_start=$SECONDS
  first=smoke-first-shift
  second=smoke-next-shift
  first_note='The external Agent failed to run. I checked both failed locations.'
  second_note='I took over and am confirming the HTTP recovery.'
  if [[ -n "$previous_alert" ]]; then
    curl -fsS "$status_url/api/v1/alerts/$previous_alert" -H "Authorization: Bearer $token" | jq '.alert' > "$work/first-episode.json"
    previous=$(jq -er '.starts_at' "$work/first-episode.json")
    previous_link=$(jq -er '.page' "$work/first-episode.json")
  fi
  rm -f "$work/hook.json"
  touch "$work/fail-agent"
  fault_requested=$(smoke_now)
  beacon drill fail 15m
  test "$(curl -sS -o /dev/null -w '%{http_code}' "$status_url/drill/healthz")" = 503
  fault_confirmed=$(smoke_now)
  wait_for 'Both probes measured the second HTTP fault' 120 probes 0
  probes_observed=$(smoke_now)
  wait_for 'Beacon judged the drill monitor down' "$((drill_start + 300 - SECONDS))" smoke_service_down
  rule_observed=$(smoke_now)
  wait_for 'Beacon opened the failed-Agent drill alert' "$((drill_start + 300 - SECONDS))" firing > "$work/failed-agent-alert"
  group_observed=$(smoke_now)
  alert=$(head -1 "$work/failed-agent-alert")
  if [[ -n "$previous_alert" ]]; then
    test "$alert" = "$previous_alert"
  fi
  page="/console/alerts/$alert"
  wait_for 'The harness accepted the signed wake and its program exited 79' 30 smoke_failed_wake
  wait_for 'Beacon recorded the accepted wake and actual exit 79 for the same delivery' 30 smoke_failed_run_report
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
    jq -e 'all(.timeline.events[]; .kind != "note" and .kind != "acknowledged")' >/dev/null
  wait_for 'The alert evidence shows HTTP 503 at both locations' 30 smoke_failed_evidence
  wait_for 'The local receiver and Beacon recorded scheduled Bark acceptance' 60 smoke_phone_acceptance
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" | jq '.alert' > "$work/second-episode.json"
  jq -e --arg previous "$previous" '.status == "firing" and .ack == null and .starts_at != $previous' "$work/second-episode.json" >/dev/null
  episode=$(jq -er '.starts_at' "$work/second-episode.json")
  entry=$(jq -er '.payload.url' "$work/phone-$alert.json")
  python3 - "$entry" "$status_url" "$page" "$work/phone-$alert.json" "$work/hook.json" \
    "$fault_requested" "$fault_confirmed" "$probes_observed" "$rule_observed" "$group_observed" \
    "$work/wake-accepted-at" "$work/phone-accepted-at" "$work/received-incident" <<'PY'
from datetime import datetime
import json
from pathlib import Path
import re
import sys
from urllib.parse import parse_qs, urlsplit

entry, base, alert, receipt, wake = sys.argv[1:6]
requested, confirmed, probes, rule, group = map(float, sys.argv[6:11])
wake_accepted_at, phone_accepted_at = map(Path, sys.argv[11:13])
incident_path = Path(sys.argv[13])
entry, base = urlsplit(entry), urlsplit(base)
if (entry.scheme, entry.netloc, entry.path) != (base.scheme, base.netloc, "/workspace/sign-in"):
    sys.exit("The recorded phone notification links outside the test sign-in")
paths = parse_qs(entry.query).get("next", [])
if not (len(paths) == 1 and re.fullmatch(re.escape(alert) + r"/episodes/[0-9a-f]{16}", paths[0])):
    sys.exit("The recorded phone notification must link to the drill alert")
incident_path.write_text(paths[0], encoding="utf-8")
received = json.loads(Path(receipt).read_text())["received_at"]
wake_queued = json.loads(Path(wake).read_text())["at"]


def epoch(value):
    return datetime.fromisoformat(value.strip().replace("Z", "+00:00")).timestamp()


wake_accepted = epoch(wake_accepted_at.read_text())
phone_accepted = epoch(phone_accepted_at.read_text())
delay = received - epoch(wake_queued)
if not 19 <= delay <= 60:
    sys.exit(f"Expected the 20-second phone delay, observed {delay:.1f}s from wake to receiver")
if not confirmed <= wake_accepted <= received <= phone_accepted:
    sys.exit("Expected phone acceptance after the signed wake and HTTP fault")
print(f"Local phone provider accepted the critical push {delay:.1f}s after the signed wake.")
# The fault lies between the request and the first HTTP 503. Probe, judgement and group checks are
# polled, so their observations can be later than the actual transition.
print("Failed-Agent phase timing (seconds from fault request): " + json.dumps({
    "http_503_confirmed": round(confirmed - requested, 3),
    "both_probes_observed": round(probes - requested, 3),
    "monitor_down_observed": round(rule - requested, 3),
    "beacon_group_observed": round(group - requested, 3),
    "signed_wake_accepted": round(wake_accepted - requested, 3),
    "local_phone_request_received": round(received - requested, 3),
    "local_phone_accepted": round(phone_accepted - requested, 3),
    "phone_after_signed_wake": round(phone_accepted - wake_accepted, 3),
    "within_five_minutes": phone_accepted - requested <= 300,
}))
PY
  page=$(cat "$work/received-incident")
  smoke_shift_sign_in "$first" "$entry" "$page"
  smoke_shift_claim "$first" "$page" '' "$first_note"
  local latest_note='The first shift isolated the relay and left the recovery check to the incoming operator.'
  smoke_shift_api "$first" POST "/alerts/$alert/notes" --data "$(jq -nc --arg text "$latest_note" '{text: $text}')" |
    jq -e --arg first "$first" --arg text "$latest_note" --arg episode "${page##*/}" '.episode == $episode and
      (.notes[-1] | .by == $first and .via == "console" and .text == $text)' >/dev/null
  smoke_shift_sign_in "$second" "$entry" "$page"
  # What the next shift reads before taking over: who holds the incident and why, and the latest note.
  smoke_shift_api "$second" GET "/alerts/$alert" > "$work/previous-shift.json"
  jq -e --arg first "$first" --arg a "$first_note" --arg latest "$latest_note" '.alert |
    (.ack | .by == $first and .note == $a) and (.notes[-1] | .by == $first and .text == $latest)' "$work/previous-shift.json" >/dev/null
  printf 'The next shift saw the recent note in the response panel before taking over.\n'
  smoke_shift_claim "$second" "$page" "$first" "$second_note"
  printf 'Both on-call accounts claimed the same episode through the received link.\n'
  if [[ -n "$previous_alert" ]]; then
    local old_outcome old_episode request
    old_episode=$(jq -er '.episode' "$work/first-episode.json")
    [[ "$previous_link" == "$status_url/console/alerts/$previous_alert/episodes/$old_episode?"* ]]
    old_outcome=$(curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" |
      jq -er --arg previous "$previous" '.outcomes[] | select(.started_at == $previous) | .id')
    # The outcome retained for that episode is named after it.
    [[ "$old_outcome" == *"-$previous_alert-$old_episode" ]]
    # Signed in, the link opens the console's page of its own episode; signed out, it asks to sign in to
    # that episode rather than show the replacement.
    test "$(curl -sS -b "$work/$second.cookies" -o /dev/null -D "$work/old-incident.headers" -w '%{http_code}' "$previous_link")" = 302
    test "$(awk 'tolower($1) == "location:" {sub(/\r$/, ""); print $2}' "$work/old-incident.headers")" = \
      "/workspace/alerts/$previous_alert/episodes/$old_episode"
    test "$(curl -sS -o /dev/null -D "$work/old-incident.headers" -w '%{http_code}' "$previous_link")" = 303
    test "$(awk 'tolower($1) == "location:" {sub(/\r$/, ""); print $2}' "$work/old-incident.headers")" = \
      "/workspace/sign-in?next=$(jq -nr --arg page "/console/alerts/$previous_alert/episodes/$old_episode" '$page | @uri')"
    printf 'The first episode link opens its exact retained history after the same service fires again.\n'
    request=$(jq -nc --arg id "$alert" --arg episode "$old_episode" '{alert_id:$id,expected_episode:$episode,wait:1}')
    test "$(curl -sS -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -o "$work/stale-recheck.json" \
      -w '%{http_code}' --data "$request" "$status_url/api/v1/probe-now")" = 409
    jq -e '.code == "incident.changed"' "$work/stale-recheck.json" >/dev/null
    rpc "$(jq -nc --argjson input "$request" '{jsonrpc:"2.0",id:29,method:"tools/call",params:{name:"probe_now",arguments:$input}}')" |
      jq -e '.result.isError and any(.result.content[]; .text | contains("incident.changed"))' >/dev/null
    printf 'REST and MCP rejected the old episode before probing the replacement incident.\n'
  fi

  beacon drill off
  test "$(curl -fsS -o /dev/null -w '%{http_code}' "$status_url/drill/healthz")" = 200
  # The next shift checks the incident again from the console, for the episode the link named.
  check=$(smoke_shift_api "$second" POST /probe-now \
    --data "$(jq -nc --arg id "$alert" --arg episode "${page##*/}" '{alert_id: $id, expected_episode: $episode, wait: 45}')" |
    jq -er '.id | select(length > 0)')
  wait_for 'Both probes measured HTTP recovery after handover' 120 probes 1
  wait_for 'The handed-off alert resolved' 150 resolved
  smoke_shift_api "$second" GET "/alerts/$alert" > "$work/latest-incident-check.json"
  jq -e --arg id "$check" --arg second "$second" '[.timeline.events[] | select(.kind == "probe_now")] | last |
    .id == $id and .by == $second and .via == "console" and
    (.probes | length == 2 and all(.[]; .status == "ok"))' "$work/latest-incident-check.json" >/dev/null
  printf 'The incident response panel showed the latest on-demand check and its requesting operator.\n'
  smoke_failed_run_report
  local delivery
  delivery=$(jq -er '.delivery' "$work/hook.json")
  smoke_failed_run_shown < "$work/latest-incident-check.json"
  printf 'The recovered incident shows exit 79 in the original delivery row.\n'
  # The alert's one answer: its timeline, and the outcomes of its resolved episodes.
  curl -fsS "$status_url/api/v1/alerts/$alert" -H "Authorization: Bearer $token" > "$work/handover-history.json"
  jq -e --arg first "$first" --arg second "$second" --arg a "$first_note" --arg b "$second_note" '.timeline |
      [.events[] | select(.kind == "acknowledged" and .type == "person" and .via == "console") | [.by, .text]] ==
        [[$first, $a], [$second, $b]] and
      any(.events[]; .kind == "probe_now" and .by == $second and
        (.probes | length == 2 and all(.[]; .status == "ok") and (map(.location) | unique | sort == ["edge-1", "edge-2"]))) and
      any(.events[]; .kind == "resolved")' "$work/handover-history.json" >/dev/null
  jq -e --arg episode "$episode" --arg second "$second" '
      any(.outcomes[]; .started_at == $episode and
        any(.participation[]; .kind == "person" and .by == $second and .via == "console") and
        (.verification | .by == $second and .passed == 2 and .failed == 0 and .missing == 0))' "$work/handover-history.json" >/dev/null
  jq -e --arg episode "$episode" --arg second "$second" --arg probe "$check" '
    any(.outcomes[]; .started_at == $episode and (.passing_check |
      .id == $probe and .actor_kind == "person" and .by == $second and .via == "console" and
      .passed == 2 and .failed == 0 and .missing == 0))' "$work/handover-history.json" >/dev/null
  printf 'The resolved incident retains the same complete passing check and its signed-in operator.\n'
  local saved_outcome since
  saved_outcome=$(jq -er --arg episode "$episode" --arg delivery "$delivery" '
    .outcomes[] | select(.started_at == $episode and any(.agent_deliveries[];
      .id == $delivery and .event == "firing" and .status == "ok" and .started_at != null and
      .run.status == "failed" and .run.exit_code == 79)) | .id' "$work/handover-history.json")
  # The next shift's console reads the same retained outcome.
  smoke_shift_api "$second" GET "/alerts/$alert" |
    jq -e --arg outcome "$saved_outcome" --arg delivery "$delivery" 'any(.outcomes[]; .id == $outcome and
      any(.agent_deliveries[]; .id == $delivery and .hook == "smoke-oncall" and .status == "ok" and
        .run.status == "failed" and .run.exit_code == 79))' >/dev/null
  printf 'The retained outcome separates hook acceptance and exit 79 for the same firing delivery.\n'
  # The history of resolved incidents, filtered by severity and resolution time, as people and agents read it.
  since=$(python3 -c 'from datetime import datetime, timedelta, timezone; print((datetime.now(timezone.utc) - timedelta(days=7)).replace(microsecond=0).isoformat().replace("+00:00", "Z"))')
  curl -fsSG "$status_url/api/v1/alerts" -H "Authorization: Bearer $token" --data-urlencode state=resolved \
    --data-urlencode severity=critical --data-urlencode "since=$since" > "$work/filtered-history.json"
  jq -e --arg outcome "$saved_outcome" --arg second "$second" '.history |
    any(.outcomes[]; .id == $outcome and
      (.human_acknowledgement | .by == $second and .via == "console" and .at != null) and
      (.passing_check | .passed == 2 and .failed == 0 and .missing == 0))' "$work/filtered-history.json" >/dev/null
  smoke_shift_api "$second" GET /alerts -G --data-urlencode state=resolved --data-urlencode severity=critical \
    --data-urlencode "since=$since" |
    jq -e --arg outcome "$saved_outcome" --arg second "$second" '.history |
      any(.outcomes[]; .id == $outcome and (.human_acknowledgement | .by == $second and .via == "console"))' >/dev/null
  printf 'The retained incident was reachable through history filters with its named acknowledgement.\n'
  printf 'The failed-Agent drill preserved human handover and verified recovery in history (%ss).\n' "$((SECONDS - drill_start))"
}
