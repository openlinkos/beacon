# Rehearse an outage

You need:

- At least one probe location reporting, or two for a drill that is [verified as an exercise](#recognise-a-verified-exercise).
- For the agent steps, an agent connected ([Let an agent handle alerts](on-call.md)), with its receiver running.
- For delivery checks, a test [Slack channel](../integrations/slack.md), [notification receiver](../integrations/notification-webhook.md) or [Feishu group](../integrations/feishu.md). With no destination configured, follow the alert in the console.

From nothing, follow [On a server](../self-hosting/install.md), steps 1 to 4, or [Try it on your laptop](quickstart.md). The commands run on the centre, as `docker exec beacon beacon …` in the reference deployment.

## The drill service {#the-drill-service}

A drill uses a service of Beacon's own: `/drill/healthz` answers 200, and 503 during a drill. Every location probes it as the critical monitor `drill`, which the reference deployment ships in `deploy/monitors/monitors.yaml` and imports on the first install. Keep `drill` out of the components on any page users can see.

## Start a drill {#break-it}

```bash
docker exec beacon beacon drill fail 15m
```

You will see `drill until …: /drill/healthz answers 503`.

- A drill lasts from 1 second to 2 hours.
- `beacon drill status` says where the drill stands.
- `beacon drill off` ends it.

`ServiceDown` shows in **Monitoring › Alerts**, `GET /api/v1/alerts` or MCP's `list_alerts` after three to four minutes. Phone notifications (Pushover or Bark) follow your configured delay. Starting a drill and ending it are both change events.

### Recognise a verified exercise {#recognise-a-verified-exercise}

To record an exercise in incident history, set `gateway.exercise_target` to the HTTPS URL of Beacon's own `/drill/healthz` used by the `drill` monitor. The console's settings form does not show it. An owner sets it with `PATCH /api/v1/settings/storage`, the `if_version` that `GET /api/v1/settings/storage` answers, and `{"settings": {"gateway": {"exercise_target": "https://status.example.com/drill/healthz"}}}`.

You also need:

- at least two probe locations that check it, each with a `beacon-probe` that sends exercise receipts;
- no `ServiceDown` alert for `drill` firing when the drill starts.

Once the drill is verified, the episode's outcome carries `origin: exercise` and the exercise run (`exercise_run`), in `GET /api/v1/alerts/{id}` and in the history of `GET /api/v1/alerts?state=resolved`. `beacon drill status` lists the locations whose deliberate responses were verified.

Ordinary failures of the endpoint, older probe versions, mismatched samples and missing data leave the origin unknown. The origin describes only the checks that first brought the service down. For later failures and what restored the service, read the alert's timeline.

## Have an agent work the alert {#walk-the-loop}

Without a healing rule that calls it, ask your agent yourself: *"Is anything failing right now? Look at the evidence, check the machine, and tell me what you would do."*

Then try each step:

- **`add_note`** records the agent's findings on the timeline and card. The reference agent leaves acknowledgement and silencing to people. A person's acknowledgement stops escalation while it is active. Use the console or the card to test taking charge yourself.
- **A command on a machine.** Ask the agent to run `hostname` on an [enrolled machine](machines.md) and replay it in **Bastion › Sessions**.
- **`probe_now`** has every location probe the target again at once. During the drill, the service is still 503.

## End the drill {#end-it-and-watch-it-recover}

```bash
docker exec beacon beacon drill off
```

The probes usually succeed within a minute, and the alert then resolves. Slack and the signed notification webhook send a separate recovery message. A Feishu app card updates in place. The alert stays in the console for 7 days, with its timeline and its sessions.

## Verify chat delivery {#verify-chat-delivery}

Use a test Slack channel, Feishu group or [notification receiver](../integrations/notification-webhook.md), as in [The first drill](../self-hosting/install.md#5-the-first-drill). Start with the probe locations reporting and the drill endpoint answering HTTP 200. Check the route first: **Monitoring › Notification rules** shows where critical alerts go (**Critical alerts go to**), `GET /api/v1/settings/alerting` answers the `escalation` in force, and **Send a test** in **Monitoring › Notification channels** tries a Slack or webhook channel.

1. Run `docker exec beacon beacon drill fail 15m`. Check that a `ServiceDown` notification for `drill` arrives in the intended test channel. For a signed webhook, verify the receiver accepts the event and, if it relays to chat, check that the message appears there.
2. Open the link in the message and sign in. Compare the alert's ID and start time with those in **Alerts**. The timeline records the provider's response. While a route is failing, the **Overview** says **Alerts may not reach people**, with the reason.
3. Run `docker exec beacon beacon drill off`. Check that the alert resolves and that the same test channel receives the recovery message or an update to the Feishu card.

For phone notifications and one person taking over from another, follow [A drill for two people](#verify-phone-delivery-and-handover).

## A drill for two people {#verify-phone-delivery-and-handover}

An owner prepares a separate Beacon test instance with two reporting locations and a `public_url` reachable from the test phone. Then:

- Use only test destinations and credentials.
- [Invite](people.md#invite-people) two people as **User** (`oncall`).
- Set `service: '^drill$'` on the test HTTP callback, so that only the drill's alerts go to it.
- For a phone-only drill, set **Critical alerts go to** to **Only the channels of the monitor** in **Monitoring › Notification rules** (`escalation.critical.channel: none`). Add Pushover or Bark in **Monitoring › Notification channels**, of the kind under **Notification rules**, and set its delay in **Notification rules**.

This example uses a test [Bark endpoint](../reference/config.md#pushover-bark-and-healthchecksio) as the **Device URL** of **Bark**, with **Send to Bark after** set to 1 minute. With the REST API, as an owner:

```bash
curl -X PATCH https://status.example.com/api/v1/settings/alerting \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "if_version": 12,
    "settings": {"escalation": {"critical": {"channel": "none", "bark": "1m"}}},
    "secrets": {"bark_url": "https://bark.example.com/test-device-key"}
  }'
```

`if_version` is the version `GET /api/v1/settings/alerting` answers. The change applies at once, with nothing to restart. Confirm the initial route and the phone delay in **Monitoring › Notification rules**, or in the `escalation` that `GET /api/v1/settings/alerting` answers.

1. **Find the alert.** Start with a healthy drill and a test webhook that accepts the request (for example, HTTP 202) without acting. Make the drill longer than the judgement and the longest phone delay: for a 15-minute delay, run `docker exec beacon beacon drill fail 30m`.

   Within three to four minutes, look for the critical `ServiceDown` for `drill` in **Alerts**, or open the notification if a test chat is also configured. Record the alert ID and start time, and check the timeline for the webhook's acceptance.

   To rehearse a programme that fails after the webhook accepts the request, turn on [execution reporting](../integrations/headless.md#report-programme-execution) and use a test programme that exits with a non-zero code. Check for both the acceptance and the failed execution result.
2. **Wait for the phone notification.** Leave the alert firing, without silencing or acknowledging it, until the expected notifications arrive. Record when the timeline says the provider accepted it and, when testing with a phone, when the notification appeared on the device.

   Sign in from the Pushover or Bark link and compare the alert ID and start time. A test receiver returning `2xx` verifies only that Beacon sent the notification and that the alert's link works. Phone delivery passes when the intended device displays the notification while the alert is still firing.
3. **Take over and verify recovery.** The first person acknowledges (**Acknowledge** on the alert's page, or **Acknowledge with note** on a Feishu card) and adds a note with what they saw and what still needs checking.

   The second person signs in separately and opens the same alert. They check the first person's note and the location failures, then choose **Take over alert** and leave a **Note**. The timeline should show both names and notes, and the second acknowledgement should name the first person as the one it took over from.

   Run `docker exec beacon beacon drill off`, choose **Check again**, and check that the probes and the alert show recovery. If you configured a chat route, check recovery there as well.

### Verify Feishu fallback {#verify-feishu-fallback}

Use a separate run with the test [Feishu app and custom group bot](../integrations/feishu.md) configured.

1. **Take the app out.** After recovery, remove the test app from the test group and keep its custom bot. Confirm the critical route is still `app` and repeat the drill.
2. **Check the fallback.** Look for the failed app submission in the timeline and the fallback message in the group. If the failure sends Pushover at once, that is fallback too, with its own entry in the timeline.
3. **Follow the bot's link**, sign in, and check that the alert's start time belongs to this run.
4. **End the drill** and restore the test app.

To check a webhook that rejects the request, run a separate drill with the test app in place and the test webhook returning HTTP 503. Check the failed attempt, and that people are notified.

## Check it

While it fires and after it recovers:

- **In VictoriaMetrics** on the centre (`http://127.0.0.1:8428/vmui`), `probe_success{service="drill"}` has a series for each location, all 0 while the drill runs.
- **The drill service** answers `503` to `curl -i https://status.example.com/drill/healthz`.
- **On the console**, the alert's page shows why it fails and from which locations, the notes and any silence. Replay a check made over SSH in **Bastion › Sessions** ([The console](console.md)).
- **If no alert fires after 6 minutes**, check that the locations report and that `/drill/healthz` answers 503. [An alert never arrives](../self-hosting/troubleshooting.md#an-alert-never-arrives) goes further.

## Next

- [Let an agent handle alerts](on-call.md)
- [Monitor a service](monitoring.md)
- [Publish a status page](status-pages.md)
