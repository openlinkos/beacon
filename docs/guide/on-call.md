# Put an agent on call

With a hook in place, a service that breaks wakes the agent you choose. The agent then:

- reads the evidence in one call;
- works the machines through the SSH channel;
- has every probe location check its fix;
- leaves a note that people read on the card and in the console.

Beacon calls no model and asks nobody for approval. The harness that runs the agent decides what it does, and everything the agent does is on record.

You need:

- Beacon running ([On a server](../self-hosting/install.md), steps 1 to 4).
- An agent connected over MCP: [Claude Code](../integrations/claude-code.md), [Codex](../integrations/codex.md) or [a token](../integrations/headless.md).
- An address the hook can reach: a server running `beacon-oncall`, a receiver of your own, or a GitHub workflow.

## Try the loop by hand

Before wiring the hook, walk the same loop yourself, in the hook's place:

- [Rehearse an outage](drills.md) starts a drill and says when `ServiceDown` fires.
- [Walk the loop](drills.md#walk-the-loop) has the question to ask your agent, and what it does with it.

A woken agent works the same way. The hook only takes the place of the person who asks.

## Wake an agent {#wake-an-agent}

1. **Add the hook to the settings.** Hooks are the `agents` list of Beacon's settings, with their signing secrets encrypted beside them ([System settings](../reference/config.md#agent-hooks)). Keep your deployment's `public_url` (**Public address** in **Settings › General**) so the hook can find the evidence. As an owner, open **Settings › Alerting** and choose **Add hook** under **Agent hooks**:

   - **Name**, such as `claude-oncall`, and the receiver's **URL**.
   - **Signing secret**: **Generate** makes one and shows it once. Put it in the receiver's secret file (`/etc/beacon-oncall/hook-secret` below) before you save. Beacon never shows it again.
   - **Services** `^drill$` for the first drill, and **Also call it when the alert resolves**.

   Save it, then choose **Send a test** once the receiver is running (step 3). The test is a signed call about no alert. The receiver should answer HTTP 200, as `beacon-oncall` does without running anything. HTTP 401 means the two secrets differ ([Try a hook](../reference/config.md#try-a-hook)).

   Through the API, send the hook and its secret together with `PATCH /api/v1/settings/alerting`. `agents` is a list, so send all of it back:

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" https://status.example.com/api/v1/settings/alerting |
   jq --arg secret "$HOOK_SECRET" '{
     if_version: .version,
     settings: {agents: ((.settings.agents // []) + [{name: "claude-oncall", kind: "webhook",
       url: "https://agents.example.com/hooks/beacon", service: "^drill$", resolved: true}])},
     secrets: {agent_secrets: {"claude-oncall": {secret: $secret}}}
   }' |
   curl -fsS -X PATCH -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
     --data-binary @- https://status.example.com/api/v1/settings/alerting
   ```

   `HOOK_SECRET` is at least 24 random characters, the same secret the receiver checks. `if_version` makes the save fail with `409 settings.conflict` when someone changed the settings meanwhile: read them again and repeat. Later changes to the hook's other fields keep its secret. `severities` says which alert groups wake it (`[critical]` by default). An optional `service` regular expression narrows them further. A hook of `kind: github` dispatches a workflow instead. [GitHub Actions](../integrations/github-actions.md) has that block and what each field means.

2. **Nothing to restart.** Beacon checks the change and applies it at once. It refuses, changing nothing (`422 settings.invalid`):

   - a hook without `public_url`;
   - a webhook without a signing secret (or custom headers, for a receiver that checks a secret of its own);
   - a secret shorter than 24 characters.

3. **Stand up the other end.** A webhook needs something that runs the agent. `beacon-oncall` is the reference harness. It checks the signature and starts the program you name, with the payload on its standard input ([Headless agents and CI](../integrations/headless.md)). The headers and the payload are in [Agents woken by a webhook](../integrations/webhooks.md).

4. **Check the routes, then run the drill.** Use the [private receiver setup](#a-private-receiver-on-the-centre) when the harness runs on the Linux centre, then [check your routes](#check-the-routes-before-the-drill). Start a drill (`beacon drill fail 15m` on the centre) and open its alert in the console. Look for the hook acceptance in the timeline:

   ```
   Alert delivered to hook claude-oncall at 10:02
   ```

   Each call's outcome is also in the audit log (`wake_agent`) and in the alert chat.

   Delivery means the hook returned a successful HTTP response. For example, the reference receiver can return 202 as soon as it queues the alert. Set up [execution reports](../integrations/headless.md#report-programme-execution) to see programme starts and exits on the alert page. Use probe results and rule status to verify recovery.

### A private receiver on the centre {#a-private-receiver-on-the-centre}

On the reference Linux deployment, `beacon` runs on its Docker bridge. For a first drill with `beacon-oncall` on the same host, use the bridge gateway as the private address. A request to the stock public `/hooks/beacon` on `status.example.com` returns HTTP 404.

From `/opt/beacon`, find the gateway address and its interface. Apply an inbound firewall rule for TCP 17007 that drops traffic to that address from outside the bridge. The commands below use `iptables`. If you use a firewall manager, put the equivalent rule before broad accept rules.

```sh
beacon_gateway=$(docker network inspect beacon --format '{{(index .IPAM.Config 0).Gateway}}')
beacon_bridge=$(ip -o -4 address show | awk -v gateway="$beacon_gateway" '{split($4, address, "/"); if (address[1] == gateway) print $2}')
test -n "$beacon_bridge" && {
  sudo iptables -C INPUT ! -i "$beacon_bridge" -d "$beacon_gateway/32" -p tcp --dport 17007 -j DROP ||
    sudo iptables -I INPUT 1 ! -i "$beacon_bridge" -d "$beacon_gateway/32" -p tcp --dport 17007 -j DROP
} && printf 'http://%s:17007/beacon\n' "$beacon_gateway"
```

Use the printed URL in the hook's `url` field, and set `service: '^drill$'` for the first test. The hook takes effect as soon as the settings are saved. Keep the firewall rule in place while the harness listens there.

After [installing the harness, wrapper and agent account](../integrations/headless.md#as-a-service), leave the systemd unit stopped for the first foreground run. In a separate terminal, set `beacon_gateway` to the address you found above and run the following. This example uses the Claude Code wrapper and the same signing secret on both sides.

```sh
sudo -u beacon-oncall -H env \
  PATH=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin \
  BEACON_TOKEN_FILE=/etc/beacon-oncall/beacon-token \
  /usr/local/bin/beacon-oncall -listen "$beacon_gateway:17007" \
  -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh \
  -log-dir /var/lib/beacon-oncall/logs
```

Back in `/opt/beacon`, check health from the same Docker network as Beacon. You should see `ok`.

```sh
docker compose exec -T caddy wget -q -O - "http://$beacon_gateway:17007/healthz"
```

For a notification receiver on the same host, use the same bridge address and an ingress rule for its own port. Use the receiver's health path when it has one. For receivers on a different machine, use the private network shared by the two hosts or an HTTPS endpoint that Beacon can reach.

### Check the routes before the drill {#check-the-routes-before-the-drill}

- **Configuration.** Beacon validates every settings change before it applies it. **Settings › Alerting** shows the selected route; with no chat route, the default notification channels carry critical alerts. Both can be correct before either receiver has heard from Beacon.
- **Reachability.** Check the harness and any receiver health endpoint from the centre's network. If the network check fails, fix the bind address or firewall before starting the drill.
- **Delivery.** During the drill, check the timeline and receiver together. HTTP 401 from a signed receiver calls for checking the shared secret and the signature on the request. HTTP 202 from `beacon-oncall` confirms the queue accepted the wake. Check the programme's result separately. For a chat or phone notification, check that it actually appears in the intended test channel or device.

### When a hook is called

- **Once per alert group**, when a new group is first notified. It is not called again while the group keeps firing.
- **Once more when the group resolves**, if `resolved` is set: `resolved_after` (a minute by default) after it resolves.
- **Again after a failure.** A call that gets no answer, a timeout, a 429 or a 5xx is tried again after 5 seconds, 20 seconds, 1 minute and 3 minutes.

Delivery of the alert itself never waits for the hook.

## Take over an alert

The alert page's **Timeline** shows the hook and notification results. A hook can accept an alert even if the Agent cannot start or has left no work to review.

The configured human escalation continues while nobody has acknowledged the alert as a person. Only a person stops it:

- someone signed in to the console with their account;
- an on-call person on a card, on a button in Telegram or Slack, or on the phone;
- the command line on the host.

An acknowledgement, silence or maintenance window made with an Agent's credential leaves that escalation in effect. So does one made with a standalone token, whether through REST, MCP or the console. A silence by a person still pauses it.

An Agent's or a token's silence is recorded and shown on the card as an Agent's, but it mutes no alert and does not cancel a Pushover emergency. A person can silence the alert or end that silence.

An earlier Pushover emergency can repeat while cancellation is pending. The alert's `pushover_cancellation` in `get_alert` (`GET /api/v1/alerts/{id}`) says whether the cancellation is `pending`, `confirmed` by Pushover, past its retry window (`expired`) or `unconfirmed`. Beacon requests cancellation for the original [emergency receipt](https://pushover.net/api/receipts). A separate emergency on a later incident has its own receipt. An older receipt with an unverified provider route appears as unconfirmed.

As the person on call, open the alert page and select **Acknowledge**, then add a brief note about the next action with **Add note**. Where **Acknowledge** is offered:

- on the console, while nobody has acknowledged the alert;
- on a Feishu card, with **Acknowledge with note**, until a person has acknowledged it;
- likewise on the messages of a Telegram or Slack channel whose actions from the chat are on ([Act on alerts from the chat](monitoring.md#chat-actions)).

There, as on a card, only the people on call may press it. Each is known to Telegram by their user ID and to Slack by their member ID, under **People on call** in **Settings › Alerting**; anyone else is told so. A press is audited with `via` `telegram` or `slack`, and the message then says who acknowledged.

When an Agent, a token, a phone or another person holds the alert, the console offers a person **Take over the alert** instead. It names the current owner, shows their note and asks for a **Handover note**.

- Only a person can take over: an Agent's or a token's acknowledgement is recorded beside a person's and never replaces it. A person's acknowledgement on a card, or on a button in Telegram or Slack, replaces an Agent's in the same way.
- Each takeover names the previous owner in the timeline (`from`), is audited as `takeover` and is posted to the alert chat.
- Someone may acknowledge the alert after you open the dialog. The console then refuses the takeover (`409 alert.ack_changed`), and you read the alert again.
- Through REST, send `{"takeover": true, "expected_ack": "<ack_version>", "note": "…"}` to `POST /api/v1/alerts/{id}/ack`. An Agent or a token gets `403 alert.takeover_denied`.

The timeline keeps up to 20 previous acknowledgements and their notes, and the audit log records each acknowledgement. Check the probes and the alert state to verify recovery.

Use a drill to [verify real phone delivery and a two-person handover](drills.md#verify-phone-delivery-and-handover) before putting the routes on call.

## The evidence {#the-evidence}

One call gathers what an agent needs to judge an alert: `GET /api/v1/alerts/{id}`, or the MCP tool `get_alert` (scope `status:read`). It answers with the alert, its evidence, its timeline, the silences on it and the outcomes of its resolved episodes.

Here is the evidence, trimmed. Two locations cannot connect to `git.example.com`. A deployment went out four minutes before. Just before that, a deploy script's reload on the service's machine failed.

```jsonc
{
  "alert": {"id": "0cdfbada62dd", "status": "firing", "severity": "critical", "title": "git.example.com is down",
            "service": "git.example.com", "labels": {"alertname": "ServiceDown", "failure_domain": "origin-1"}},
  "window": {"from": "2026-11-02T01:28:00Z", "to": "2026-11-02T02:03:10Z"},
  "probes": {"services": ["git.example.com"], "locations": 2, "failing": ["edge-1", "edge-2"],
             "results": [{"location": "edge-1", "instance": "https://git.example.com/", "module": "http_head",
                          "ok": false, "failing_since": "2026-11-02T01:54:30Z", "reason": "connect"}]},
  "related": [{"id": "7a01c2e9f3b4", "title": "registry.example.com is down", "why": "failure_domain=origin-1"}],
  "changes": [{"time": "2026-11-02T01:53:40Z", "kind": "deploy", "service": "git.example.com", "summary": "git v2.4.1"}],
  "done": {"machines": ["origin-1"],
           "sessions": [{"id": "20261102-015312-3fa9c1", "machine": "origin-1", "command": "sudo systemctl reload nginx",
                         "exit": 1, "phase": "before"}]},
  "links": {"runbook": "https://github.com/example/ops/blob/main/runbooks/ServiceDown.md"}
}
```

- **probes** is one result per location for the group's service: whether it works, since when it fails, and why (`dns`, `connect`, `timeout`, `tls`, …). For a push monitor's alert it adds the job's monitor and the machine to reach ([Push monitors](heartbeats.md)). An [upside-down](monitoring.md#evaluation) monitor's results say `upside_down: true`: `ok` stays the check as it was made, and a passing check is what makes that monitor down.
- **screenshots**, for a page checked in a browser, are what each location's browser saw within the window, each with the `url` of its image ([Pages in a real browser](monitoring.md#browser)).
- **designated_machines** lists the service machines selected when the episode opened. Beacon includes each machine while its original enrolment still matches and the caller’s SSH scope includes it. The designation identifies the machine chosen for triage.
- **related** are the other groups firing in the same failure domain.
- **changes** are the [change events](#change-events) in the window.
- **done** is what people and agents have already done, the sessions on the alert's machines included. Each is marked `before`, `during` or `after` the alert.
- **The window** opens 30 minutes before the group started (`?before=2h`, at most 24 hours), so the session that caused the alert is in the answer.

The same story in time order is the answer's `timeline`. It gives the events of the alert, the hooks, the changes, the sessions and the notes, one line each. The console's alert page shows the evidence and, below it, the timeline.

How Beacon cleans the outside text these answers carry is in the security model ([Text from outside Beacon](../self-hosting/security.md#text-from-outside-beacon)).

## Probe again, now {#probe-again-now}

After a fix, the agent need not wait for the next cycle. `POST /api/v1/probe-now`, or the MCP tool `probe_now` (scope `alerts:write`), has every location that probes a target probe it again at once. It returns each answer:

```bash
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alert_id": "0cdfbada62dd", "wait": 45}' https://status.example.com/api/v1/probe-now
```

You will see one result per target and location, failing first, and a `summary` such as `7 OK, 2 failing (dns)`. `missing` names locations with at least one expected result missing. Use **Check again** on the alert page for the same check.

- Checks made with an alert ID appear in its timeline and audit log.
- Beacon uses the alert members' instance, module, service and failure-domain labels when available. If any member with a known scope has no eligible configured targets, Beacon reports that the check cannot run for the full incident.
- The probes push the same samples as in their cycle, so the alert resolves when the rule engine finds its recovery conditions met.

The limits:

- A target is probed on demand at most once every 15 seconds.
- A token keeps three requests in flight.
- One request covers at most 20 targets and waits at most 90 seconds.

When `probe_now` names locations as `missing`, see [probe_now names locations as missing](../self-hosting/troubleshooting.md#probe_now-names-locations-as-missing).

## Pass the run back {#pass-the-run-back}

Every wake names its run: the alert group's id and the delivery (`alert.id` and `delivery` in the payload; `beacon-oncall` also sets `BEACON_RUN=ALERT/DELIVERY` in the agent program's environment). The agent passes it back on what it does, with a one-line reason, and the record ties all of it to the wake that caused it:

- **MCP**: `run` and `reason` on the tools that act, or the headers `X-Beacon-Run` and `X-Beacon-Reason` on every request ([Naming the agent run](../reference/mcp.md#run)). `contrib/oncall/claude-code.sh` sets the header for the run it starts.
- **REST**: the same headers ([Requests and answers](../reference/api.md#requests-and-answers)).
- **Its own ssh**: `-o SetEnv=BEACON_RUN=… -o SetEnv="BEACON_REASON=…"` ([Name the agent run](machines.md#run)).
- **kubectl**: the `X-Beacon-Run` header, or `/run/ALERT/DELIVERY` in the server's address ([Kubernetes clusters](kubernetes.md#kubectl)).

Beacon keeps the run and the reason as given, on the sessions, command records, file transfers, Kubernetes requests, notes, acknowledgements and audit entries the calls produced, and checks neither. `GET /api/v1/timeline?run=ALERT/DELIVERY`, or `get_timeline` with `run`, then lists everything that run did and why, over its alert's window ([Reconstruct what happened](reconstruct.md)).
## Notes

A note tells everyone what was wrong, what was done and what remains. Send it with `POST /api/v1/alerts/{id}/notes` and `{"text": "…"}`, or with the MCP tool `add_note` (scope `alerts:write`).

- The card shows the latest three.
- The chat hears each one.
- The audit log keeps them all. A note is at most 2000 characters, and a group keeps its latest 100.

The reference Agent uses notes and leaves acknowledgement and silencing to the person on call. An Agent's `ack_alert` call records its response, and so does one made with a standalone token. A person's acknowledgement pauses escalation for `ack_ttl`. Stored acknowledgements from before Beacon recorded who made them keep their earlier behaviour and pause escalation. A note that begins with `public:` also appears as an incident update on the [status pages](status-pages.md).

## Change events {#change-events}

Deployments and Flux reconciliations that reach Beacon as change events put "what changed just before" into the evidence. [Deployments and Flux](../integrations/change-events.md) says how to send them.

## Tokens that renew themselves {#tokens-that-renew-themselves}

A headless agent's token renews itself before it expires, so nobody has to hand it a new one. See [Headless agents and CI](../integrations/headless.md#tokens-that-renew-themselves).

## Check it

1. **Ask the agent** *"what did you do with the last alert?"* after the drill in step 4.
2. **Read the timeline from `get_alert` next to the console's alert page.** The hook's call, the session on the machine, the `probe_now` result and the note should all be there.
3. **Check the hook's calls** in what `get_alert` answers (`agents`): every call should have status 202 and no retries.

When it does not work:

- [The agent is not woken](../self-hosting/troubleshooting.md#the-agent-is-not-woken): a hook that never fires.
- [An alert never arrives](../self-hosting/troubleshooting.md#an-alert-never-arrives): an alert that never fires at all.

## Next

- [Give agents a machine](machines.md): the SSH channel the evidence sends the agent to.
- [Rehearse an outage](drills.md): the same loop, exercised on purpose.
- [Review what agents did](console.md): the timeline, the sessions and the replay, for people.
