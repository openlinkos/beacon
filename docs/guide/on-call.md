# Self-healing

When an alert fires, a healing rule runs a saved job on machines, calls an HTTP address or starts a GitHub workflow. Notifications go out as usual and never wait for it.

You need:

- Beacon running ([On a server](../self-hosting/install.md), steps 1 to 4).
- For a job, one of your own [saved jobs](machines.md#scheduled-jobs), and access to its machines.
- For an agent, an agent connected over MCP: [Claude Code](../integrations/claude-code.md), [Codex](../integrations/codex.md) or [a token](../integrations/headless.md).

## Run a job when an alert fires {#run-a-job}

1. As an owner, open **Monitoring › Self-healing** and choose **Add rule**.
2. Give it a **Name** and choose the **Severity** of the alerts it takes (critical by default). Under **Services**, tick the monitors and services it is for; with none ticked it takes them all. **Regular expression** takes a pattern instead, such as `pay-.*`, matched against the whole `service` label (a monitor's ID).
3. Set **Kind** to **Job** and choose the job. It runs with your rights.
4. Choose the machines:
   - **The job's machines** are the ones saved with it.
   - **The alert's machine** is the machine the alert is about: the one its `machine` label or its host metrics name, else the one set in its monitor.
5. Save it. [Start a drill](drills.md#break-it), or wait for an alert, and unfold the rule in the list to see its runs.

The alert reaches the command as JSON on its standard input, in the shape of the [callback's payload](../integrations/webhooks.md) without `hint` and `links.page`. It is never put into the command. Its text comes from outside, so compare it with what you expect before you use it:

```bash
service=$(jq -r .alert.service)
case "$service" in
  git|registry) sudo systemctl restart "$service" ;;
  *) echo "unexpected service: $service" >&2; exit 1 ;;
esac
```

A Telnet device has no standard input and gets the command alone.

The limits:

- A rule runs once per incident. With **The alert's machine** it runs once on each machine of the incident, on those that join later too.
- It runs when an alert fires, not when it resolves. An alert already firing when the rule is added does not start it.
- It does not start on a machine where its run before still goes on.
- It runs at most three times an hour on one machine.
- Beacon checks at each run that whoever saved the rule may still run the job and use the machine.
- A run that could not start before Beacon stopped is started within ten minutes, or not at all.
- A drill's alert runs rules as any other alert does.
- An alert sent with an `alerts:send` token, such as a CI pipeline's, starts no job. **Also run for external alerts** lets it: whoever holds the token then decides when the job runs and, with **The alert's machine**, where. Callbacks are called for such alerts either way.

Only the person whose job it is can change what the rule does. Anyone else who changes it chooses a job of their own. Owners can switch any rule on or off, or remove it, in its **…** menu.

### See what ran {#healing-runs}

- The alert's page has the run with its result, and a link to it in the execution history. So has the alert's timeline.
- **Bastion › Execution history** has every run with its output, narrowed by **Healing rule**.
- A run that did not start is on the alert too and in the audit log (`healing_not_run`), with the reason. The alert chat is told, unless the alert names no machine or came from outside.
- A rule added, renamed, changed, switched or removed is in the audit log by its name (`settings.update`).

A rule whose last run failed says **Last run failed** in the list, and **Runs keep failing** from two in a row. It is then under **To handle** on the overview as well, until a run succeeds or the rule is switched off. Unfold it for the reason: for a callback, the HTTP status and what the receiver answered. Runs that were skipped, stopped or not meant for the rule do not count. For an HTTP callback that was not accepted, a successful **Send a test** clears it too.

A rule that can no longer run says **Cannot run** in the list, and is under **To handle** on the overview. Unfold it for the reason.

| Reason | What to do |
| --- | --- |
| The alert names no machine | Set **Machine** in the monitor, or choose **The job's machines** |
| The alert came from outside | Tick **Also run for external alerts** in the rule, if you trust whoever holds the token |
| The machine is not enrolled | Add the machine under the name the alert gives |
| The machine was added again | Choose the machine again in the monitor |
| The run before is still going | Wait for it, or stop it in the execution history |
| It ran 3 times within an hour | Find out why the alert keeps coming back |
| The job is gone | Choose another job in the rule |
| The account may not run jobs, No access to the machine | Give whoever saved the rule the role or the [access rule](machines.md#access-rules), or save the rule with a job of your own |
| Access to machines is paused | Resume it under **Bastion › SSH access** |

### Run a job by hand {#run-by-hand}

Choose **Run job** on the alert's page, then one of your saved jobs. The alert's machine is ticked when it is known. The job gets the alert on its standard input, as with a rule, and the run is on the alert under your name.

- It takes `machines:ssh` and `status:read`, and access to the machines.
- There is no limit an hour. A machine where the job still runs is refused (`409 job.running`).
- REST: `POST /api/v1/alerts/{id}/jobs` with `{"job": "…", "machines": ["…"]}`. MCP: `run_job` with `alert_id`. An agent runs its owner's saved jobs, on the machines the agent itself may use.

## Let an agent handle alerts {#wake-an-agent}

You can authorise an agent to take over your work on alerts. A healing rule notifies it over HTTP: a server running `beacon-oncall`, a receiver of your own, or a GitHub workflow.

1. **Add the rule.** First check that **Public address** (`public_url`) is set in **System settings › General**: the agent reads the evidence there. Then, as an owner, open **Monitoring › Self-healing** and choose **Add rule** (the `agents` list of the settings, see [System settings](../reference/config.md#agent-hooks)):

   - **Name**, **Kind** **HTTP callback**, and the receiver's **URL**. The payload's `hook` is the rule's ID, which a new name does not change: the name itself when it is of lower case letters, digits, dots, dashes and underscores, such as `claude-oncall`, else one Beacon makes. Unfold the rule to copy it.
   - **Signing secret**: **Generate** makes one and shows it once. Put it in the receiver's secret file (`/etc/beacon-oncall/hook-secret` below) before you save.
   - **Services**: only `drill` for the first drill, and **Also call it when the alert resolves**.

   Save it. Once the receiver is running (step 3), choose **Edit** in the rule's **…** menu, then **Send a test**. The test is a signed call about no alert. The receiver should answer HTTP 200, as `beacon-oncall` does without running anything. HTTP 401 means the two secrets differ ([Try a callback](../reference/config.md#try-a-hook)).

   Through the API, send the rule and its secret together with `PATCH /api/v1/settings/alerting`. `agents` is a list, so send all of it back:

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

   `HOOK_SECRET` is at least 24 random characters, the same secret the receiver checks. `if_version` makes the save fail with `409 settings.conflict` when someone changed the settings meanwhile: read them again and repeat. `agent_secrets` takes the rule's ID or its name. Later changes to the rule keep its secret, but a `url` or `api` on another host or port, or without TLS, needs the headers or the GitHub token again (`422 settings.invalid`). A new path does not. `severities` says which alert groups notify the agent (`[critical]` by default). An optional `service` regular expression narrows them further. A rule of `kind: github` dispatches a workflow instead. See [GitHub Actions](../integrations/github-actions.md).

2. **Nothing to restart.** Beacon checks the change and applies it at once. It refuses, changing nothing (`422 settings.invalid`):

   - a rule that calls or dispatches, without `public_url`;
   - a webhook without a signing secret (or custom headers, for a receiver that checks a secret of its own);
   - a secret shorter than 24 characters.

3. **Run the receiver.** `beacon-oncall` is the reference receiver. It checks the signature and starts the program you name, with the payload on its standard input ([Run agents in the background](../integrations/headless.md)). The headers and the payload are in [Notify agents by webhook](../integrations/webhooks.md).

4. **Check the routes, then run the drill.** Use the [private receiver setup](#a-private-receiver-on-the-centre) when the receiver runs on the Linux centre, then [check your routes](#check-the-routes-before-the-drill). Start a drill (`beacon drill fail 15m` on the centre) and open its alert in the console: the call is in the **Timeline**. The alert's card in the chat shows the delivery as well:

   ```
   Alert delivered to callback claude-oncall at 10:02
   ```

   Each call's outcome is also in the audit log (`wake_agent`) and in the alert chat.

   Delivery means the callback returned a successful HTTP response. Set up [execution reports](../integrations/headless.md#report-programme-execution) to see programme starts and exits on the alert page. Whether the service recovered is on the monitor's page.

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

Use the printed URL in the rule's `url` field, and set `service: '^drill$'` for the first test. Keep the firewall rule in place while the receiver listens there.

After [installing the receiver, wrapper and agent account](../integrations/headless.md#as-a-service), leave the systemd unit stopped for the first foreground run. In a separate terminal, set `beacon_gateway` to the address you found above and run the following.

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

For a notification receiver on the same host, use the same bridge address and an ingress rule for its own port. For receivers on a different machine, use the private network shared by the two hosts or an HTTPS endpoint that Beacon can reach.

### Check the routes before the drill {#check-the-routes-before-the-drill}

- **Configuration.** **Monitoring › Notification rules** shows the selected route; with **Only the channels of the monitor**, critical alerts go to the monitor's notification channels, or to the default ones when it names none.
- **Reachability.** Check the receiver and any receiver health endpoint from the centre's network. If the network check fails, fix the bind address or firewall before starting the drill.
- **Delivery.** During the drill, check the timeline and receiver together. HTTP 401 from a signed receiver calls for checking the shared secret and the signature on the request. HTTP 202 from `beacon-oncall` only confirms that the call is in the queue. Check the programme's result separately. For a chat or phone notification, check that it actually appears in the intended test channel or device.

### When a callback is called {#when-a-hook-is-called}

- **Once per alert group**, when a new group is first notified. It is not called again while the group keeps firing.
- **Once more when the group resolves**, if `resolved` is set: `resolved_after` (a minute by default) after it resolves.
- **Again after a failure.** A call that gets no answer, a 408, a 429 or a 5xx is tried again after 5 seconds, 20 seconds, 1 minute and 3 minutes.

## Take over an alert

The alert page's **Timeline** shows what the rules did and the notification results.

The configured human escalation continues while nobody has acknowledged the alert as a person. Only a person stops it:

- someone signed in to the console with their account;
- a recipient on a card, on a button in Telegram or Slack, or on the phone;
- the command line on the host.

An acknowledgement, silence or maintenance window made with an agent's credential leaves that escalation in effect. So does one made with a standalone token, whether through REST, MCP or the console. A silence by a person still pauses it.

An agent's or a token's silence is recorded and shown on the card as an agent's, but it mutes no alert and does not cancel a Pushover emergency. A person can silence the alert or end that silence.

An earlier Pushover emergency can repeat while cancellation is pending. The alert's `pushover_cancellation` in `get_alert` (`GET /api/v1/alerts/{id}`) says whether the cancellation is `pending`, `confirmed` by Pushover, past its retry window (`expired`) or `unconfirmed`. Beacon requests cancellation for the original [emergency receipt](https://pushover.net/api/receipts). An older receipt with an unverified provider route appears as unconfirmed.

Open the alert page and select **Acknowledge**, then add a brief note about the next action with **Add note**. Where **Acknowledge** is offered:

- on the console, while nobody has acknowledged the alert;
- on a Feishu card, with **Acknowledge with note**, until a person has acknowledged it;
- likewise on the messages of a Telegram or Slack channel whose actions from the chat are on ([Act on alerts from the chat](monitoring.md#chat-actions)).

There, as on a card, only the recipients may press it. Each is known to Telegram by their user ID and to Slack by their member ID, in **Monitoring › Notification rules**; anyone else is told so. A press is audited with `via` `telegram` or `slack`.

When an agent, a token, a phone or another person holds the alert, the console offers a person **Take over alert** instead. It asks for a **Note**.

- Only a person can take over: an agent's or a token's acknowledgement is recorded beside a person's and never replaces it. A person's acknowledgement on a card, or on a button in Telegram or Slack, replaces an agent's in the same way.
- Each takeover names the previous owner in the timeline (`from`), is audited as `takeover` and is posted to the alert chat.
- Someone may acknowledge the alert after you open the dialog. The console then refuses the takeover (`409 alert.ack_changed`), and you read the alert again.
- Through REST, send `{"takeover": true, "expected_ack": "<ack_version>", "note": "…"}` to `POST /api/v1/alerts/{id}/ack`. An agent or a token gets `403 alert.takeover_denied`.

The timeline keeps up to 20 previous acknowledgements and their notes, and the audit log records each acknowledgement.

Before you rely on the routes, do [a drill for two people](drills.md#verify-phone-delivery-and-handover): it checks that the phone rings, and that one person can take the alert over from another.

## The evidence {#the-evidence}

One call gathers what an agent needs to judge an alert: `GET /api/v1/alerts/{id}`, or the MCP tool `get_alert` (scope `status:read`). It answers with the alert, its evidence, its timeline, the silences on it and the outcomes of its resolved episodes.

An example, trimmed:

```jsonc
{
  "alert": {"id": "0cdfbada62dd", "status": "firing", "severity": "critical", "title": "git.example.com is down",
            "service": "git.example.com", "labels": {"alertname": "ServiceDown", "failure_domain": "origin-1"}},
  "window": {"from": "2026-11-02T01:28:00Z", "to": "2026-11-02T02:03:10Z"},
  "probes": {"services": ["git.example.com"], "locations": 2, "failing": ["edge-1", "edge-2"],
             "results": [{"location": "edge-1", "instance": "https://git.example.com/", "module": "http_head",
                          "ok": false, "failing_since": "2026-11-02T01:54:30Z", "reason": "connect"}]},
  "related": [{"id": "7a01c2e9f3b4", "title": "registry.example.com is down", "why": "failure_domain=origin-1",
               "acknowledged_by": "chen", "acknowledged_kind": "person"}],
  "changes": [{"time": "2026-11-02T01:53:40Z", "kind": "deploy", "service": "git.example.com", "summary": "git v2.4.1"}],
  "done": {"machines": ["origin-1"],
           "sessions": [{"id": "20261102-015312-3fa9c1", "machine": "origin-1", "command": "sudo systemctl reload nginx",
                         "exit": 1, "phase": "before"}]},
  "links": {"runbook": "https://github.com/example/ops/blob/main/runbooks/ServiceDown.md"}
}
```

- **probes** is one result per location for the group's service: whether it works, since when it fails, and why (`dns`, `connect`, `timeout`, `tls`, …). For a push monitor's alert it adds the job's monitor and the machine to reach ([Push monitors](heartbeats.md)). An [upside-down](monitoring.md#evaluation) monitor's results say `upside_down: true`: `ok` stays the check as it was made, and a passing check is what makes that monitor down.
- **screenshots**, for a page checked in a browser, are what each location's browser saw within the window, each with the `url` of its image ([Pages in a real browser](../reference/monitors.md#browser)).
- **designated_machines** lists the service machines selected when the episode opened. Beacon includes each machine while its original enrolment still matches and the caller's SSH scope includes it.
- **related** are the other groups firing on the same machine (`machine=NAME`), of the same service or in the same failure domain, with who acknowledged each.
- **changes** are the [change events](#change-events) in the window.
- **done** is what people and agents have already done, the sessions on the alert's machines included. Each is marked `before`, `during` or `after` the alert.
- **The window** opens 30 minutes before the group started (`?before=2h`, at most 24 hours).

The answer's `timeline` lists the alert, what the rules did, the changes, the sessions and the notes in time order, one line for each event.

How Beacon cleans the outside text these answers carry is in the security model ([Text from outside Beacon](../self-hosting/security.md#text-from-outside-beacon)).

## Probe again, now {#probe-again-now}

`POST /api/v1/probe-now`, or the MCP tool `probe_now` (scope `alerts:write`), has every location that probes a target probe it again at once. It returns each answer:

```bash
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alert_id": "0cdfbada62dd", "wait": 45}' https://status.example.com/api/v1/probe-now
```

The answer has one result per target and location, failing first, and a `summary` such as `7 OK, 2 failing (dns)`. `missing` names locations with at least one expected result missing. While the alert fires, **Check again** on its page does the same. It is not there for push monitors, groups and paused monitors.

- Checks made with an alert ID appear in its timeline and audit log.
- Beacon uses the alert members' instance, module, service and failure-domain labels when available. If any member with a known scope has no eligible configured targets, Beacon reports that the check cannot run for the full incident.
- The probes push the results as in their cycle, and the alert resolves once Beacon judges the monitor up.

The limits:

- A target is probed on demand at most once every 15 seconds.
- A token keeps three requests in flight.
- One request covers at most 20 targets and waits at most 90 seconds.

When `probe_now` names locations as `missing`, see [probe_now names locations as missing](../self-hosting/troubleshooting.md#probe_now-names-locations-as-missing).

## Pass the run back {#pass-the-run-back}

Every call names its run: the alert group's id and the delivery (`alert.id` and `delivery` in the payload; `beacon-oncall` also sets `BEACON_RUN=ALERT/DELIVERY` in the agent program's environment). The agent passes it back on what it does, with a one-line reason:

- **MCP**: `run` and `reason` on the tools that act, or the headers `X-Beacon-Run` and `X-Beacon-Reason` on every request ([Naming the agent run](../reference/mcp.md#run)). `contrib/oncall/claude-code.sh` sets the header for the run it starts.
- **REST**: the same headers ([Requests](../reference/api.md#requests-and-answers)).
- **Its own ssh**: `-o SetEnv=BEACON_RUN=… -o SetEnv="BEACON_REASON=…"` ([Name the agent run](machines.md#run)).
- **kubectl**: the `X-Beacon-Run` header, or `/run/ALERT/DELIVERY` in the server's address ([Kubernetes clusters](kubernetes.md#kubectl)).

Beacon keeps the run and the reason as given, on the sessions, command records, file transfers, Kubernetes requests, notes, acknowledgements and audit entries the calls produced, and checks neither. `GET /api/v1/timeline?run=ALERT/DELIVERY`, or `get_timeline` with `run`, then lists everything that run did and why, over its alert's window ([Reconstruct what happened](reconstruct.md)).

## Notes

Write it on the alert's page and choose **Add note**, or send it with `POST /api/v1/alerts/{id}/notes` and `{"text": "…"}` or the MCP tool `add_note` (scope `alerts:write`).

- The card shows the latest three.
- The chat hears each one.
- The audit log keeps them all. A note is at most 2000 characters, and a group keeps its latest 100.

A person's acknowledgement pauses escalation for `ack_ttl`, or until the severity rises above the one acknowledged or another alert begins to fire in the group. The channels and recipients are then told again, at most once every `group_interval` (2 minutes), and escalation starts over. An alert that joins a group nobody has acknowledged is told as well, and escalation goes on from where it was. A silence holds a group back while it covers every alert that fires in it. An acknowledgement made by a silence ends with the silence: if the alert still fires and nobody has acknowledged it apart from the silence, people are told once more, and escalation starts over. Stored acknowledgements from before Beacon recorded who made them keep their earlier behaviour and pause escalation. A note that begins with `public:` also appears as an incident update on the [status pages](status-pages.md).

## Change events {#change-events}

Send deployments and Flux reconciliations to Beacon as change events, and the evidence lists what changed before the alert. See [Deployment events](../integrations/change-events.md).

## Check it

Check the callback in what `get_alert` answers (`agents`): every call should have `status` `ok`, `code` 202 and `attempts` 1.

When it does not work:

- [The agent is not notified](../self-hosting/troubleshooting.md#the-agent-is-not-woken)
- [An alert never arrives](../self-hosting/troubleshooting.md#an-alert-never-arrives)

## Next

- [Manage machines](machines.md)
- [Rehearse an outage](drills.md)
- [The console](console.md)
