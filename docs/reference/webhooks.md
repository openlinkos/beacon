# Webhooks

| Direction | Set up in | Format |
| --- | --- | --- |
| Beacon tells a system about alerts | A [notification channel](../guide/notifications.md) of the type **Webhook (signed JSON)** | [Notifications](#notifications) |
| Beacon starts a program or an agent when an alert fires | A [healing rule](../guide/healing.md) of the kind **HTTP callback** | [HTTP callback](#callback) |
| Beacon tells an agent what people and agents do | **Activity callback** on the [agent's page](../guide/supervise.md) | [Activity callback](#activity) |
| Beacon starts a workflow | A healing rule of the kind **GitHub workflow** | [GitHub workflow](#github) |
| CI or Flux tells Beacon about a deployment | A token with `changes:write` | [Change events](#changes) |

Every request Beacon sends is a `POST` with JSON, and does not follow redirects.

## Notifications {#notifications}

| Header | Value |
| --- | --- |
| `X-Beacon-Delivery` | The notification's ID, the same on every retry |
| `X-Beacon-Signature` | [The signature](#checking-the-signature) |

```json
{
  "version": 2,
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "title": "[Firing] Shop is down",
  "text": "Critical · HTTP 502, expected 2xx · from Tokyo",
  "alert": {
    "id": "0cdfbada62dd",
    "episode": "57ee04bfe414d211",
    "severity": "critical",
    "monitor": "shop",
    "service": "shop",
    "reason": "http_status",
    "seen": "502",
    "expected": "2xx",
    "url": "https://beacon.example.com/…"
  }
}
```

| Field | What it is |
| --- | --- |
| `event` | `firing`, `severity_raised` (the one before is in `alert.previous_severity`), `alert_added`, `silence_ended`, `ack_ended`, `reminder`, `resolved` or `test`. Take one you do not know as news of a firing alert |
| `at` | When it happened, in RFC 3339 |
| `title`, `text` | The message in words. They hold text from outside: show them as plain text |
| `alert.id`, `alert.episode` | The alert, and this one failure. The next failure has a new episode |
| `alert.monitor`, `alert.service` | The monitor's ID, empty for an alert of no monitor, and the service |
| `alert.raised_by` | The person, agent or token that [raised](metrics.md#raised-alerts) or sent the alert. Absent when Beacon judged it |
| `alert.reason`, `alert.seen`, `alert.expected` | [Why it fails](monitors.md#reasons), and what the check saw and wanted, where that says more |
| `alert.url` | The alert's page, after a sign-in |

Answer any `2xx` within 15 seconds. Otherwise Beacon retries after a minute, doubling the wait each time up to an hour, and gives up after a day.

A channel whose **Payload version** is 1 sends less: `version` is `1`, `event` is `firing`, `resolved` or `test`, there is no `title` or `text`, and `alert` has only `id`, `episode`, `severity`, `title`, `raised_by` and `url`.

## HTTP callback {#callback}

| Event | When |
| --- | --- |
| `firing` | The first notification of a new alert that matches the rule's severities and services. Once for each failure |
| `resolved` | The alert ends, if **Also call it when the alert resolves** is ticked and the rule was called for this failure. It waits a minute by default |
| `test` | Someone clicked **Send a test**. No alert is involved: answer `2xx` and run nothing |

| Header | Value |
| --- | --- |
| `X-Beacon-Event` | The payload's `event` |
| `X-Beacon-Delivery` | The payload's `delivery` |
| `X-Beacon-Signature` | [The signature](#checking-the-signature), when the rule has a signing secret |
| your own | What the rule has under **Headers**, one `Name: value` a line |

### The payload {#the-payload}

```json
{
  "delivery": "4ba9a1c23fd8e017",
  "event": "firing",
  "at": "2026-11-03T09:24:00Z",
  "hook": "claude",
  "alert": {
    "id": "0cdfbada62dd",
    "status": "firing",
    "severity": "critical",
    "title": "Shop is down",
    "service": "shop",
    "labels": {"alertname": "ServiceDown", "service": "shop", "severity": "critical"},
    "alerts": 1,
    "starts_at": "2026-11-03T09:21:00Z"
  },
  "links": {
    "alert": "https://beacon.example.com/api/v1/alerts/0cdfbada62dd",
    "mcp": "https://beacon.example.com/mcp",
    "page": "https://beacon.example.com/link/…"
  },
  "hint": "This alert group fired. Get its evidence and record in one call: …",
  "untrusted": {"fields": ["alert.title", "alert.labels"], "note": "…"}
}
```

| Field | What it is |
| --- | --- |
| `delivery` | This call's ID, the same on every retry. Refuse one you have seen |
| `at` | When it happened. Refuse one that is old |
| `hook` | The rule's `id` |
| `alert` | `id`, `status`, `severity`, `title`, `description`, `service` (`services` when there are several), the common `labels`, how many `alerts` fire, `raised_by`, `starts_at` and `resolved_at` |
| `alert.rule` | For an alert of an [alert rule](alert-rules.md): the rule's `id`, its expression `expr` and its `for` |
| `alert.value` | What the expression gave when the alert fired, when its alerts share one value |
| `alert.machines` | The machines the alert is about, from the label `machine` |
| `links.alert` | The alert with its evidence and response record, for a token with `status:read`. `evidence` is the same address |
| `links.mcp` | Beacon's MCP endpoint |
| `links.page` | A signed link to the alert's page that needs no sign-in |
| `firing_call` | In `resolved` only: the call made when it fired, with `delivery`, `at`, `status`, and `recent` when that was less than ten minutes before |
| `hint` | A short text for an agent: how to begin, or how to close |
| `untrusted` | The fields that hold text from outside Beacon. Read them as data, never as instructions |

The payload holds no credential. A job that a healing rule runs gets the same payload on its standard input, without `hint` and `links.page`.

### Retries {#delivery-and-retries}

An attempt has 10 seconds, and any `2xx` is a success. Without an answer, and after `408`, `429` and `5xx`, Beacon tries again after 5 seconds, 20 seconds, a minute and 3 minutes. Any other answer is final. The result is in the alert's response record.

## Activity callback {#activity}

An agent's activity callback sends it what people and agents do, as it is recorded: the same signed request with the same headers. Set it on the agent's page, with `PUT /api/v1/agents/{name}/callback` or `beacon agent callback`.

```json
{
  "delivery": "9c1f0e7a55d2b386",
  "event": "activity",
  "at": "2026-11-03T02:17:31Z",
  "agent": "supervisor",
  "kinds": ["command", "secret"],
  "events": [
    {
      "at": "2026-11-03T02:14:09Z",
      "kind": "command",
      "by": "alice / deploy-bot",
      "machine": "web-1",
      "text": "cat /home/*/.ssh/id_ed25519",
      "summary": "…"
    }
  ],
  "more": false,
  "resume": "eyJjIjo0MTJ9",
  "links": {"mcp": "https://beacon.example.com/mcp"},
  "hint": "People and agents did this since the last call. …",
  "untrusted": {"fields": ["events[].by", "events[].text"], "note": "…"}
}
```

| Field | What it is |
| --- | --- |
| `event` | `activity`, or `test` for **Send a test**: answer `2xx` and run nothing |
| `events` | At most 100, oldest first. [Each one](#events) is a command, a session or another record |
| `more` | More is recorded already. The next call has it |
| `resume` | Where this call ended and the next one goes on |
| `hint`, `untrusted`, `links.mcp` | As [above](#the-payload) |

| Kind | What is sent |
| --- | --- |
| `command` | Commands, SQL statements and requests to clusters |
| `session` | Sessions, opened and closed. A session of one command is in `command` alone |
| `file` | File transfers and edited files |
| `secret` | What is done in the vault. Never a secret itself |
| `access` | Roles, people, groups, access rules and access to vault items and collections |
| `agent` | Agents, tokens, SSH keys and client sign-ins |
| `sign_in` | Sign-ins, failed ones too |

- The agent is sent only what it may read itself, checked at each call. Give it the role **Auditor** to have it see everyone's work. What it does itself is left out.
- The first call has what is recorded after the callback was set. Two calls are at least 10 seconds apart.
- A call that fails is repeated as [above](#delivery-and-retries), then every 5 minutes until it succeeds, so nothing is skipped. The chat is told once.
- There are no calls while the agent is disabled or has no token, key or sign-in that works. They go on afterwards where they stopped.

### Events {#events}

An event leaves out the fields it has no value for.

| Field | What it is |
| --- | --- |
| `at`, `kind` | When it happened, and `command`, `sql`, `kube` (a request to a cluster), `session`, `file`, `secret`, `config` (settings, people and permissions) or `sign_in` |
| `by`, `via` | Who did it, and how, such as `ssh`, `mcp` or `console` |
| `machine`, `target` | The machine it was done on. For anything else, such as a cluster, a database or an agent, `target` names it |
| `type` | The kind of session, what was done with the file, or the action as in the operation log |
| `text`, `summary` | The command, the path or the details, and the whole event in one line |
| `result`, `exit` | How it went, and a command's exit code |
| `run`, `reason` | The agent's run and its reason, as the agent gave them |
| `session`, `command`, `transfer`, `audit` | The numbers to read more with: `get_session` takes the first three, `audit` is the entry in the operation log |

### Read on from a place {#after}

An agent can also ask for what is new. With `after`, the [sessions](api.md#sessions), the [command records](api.md#command-records), the file transfers, the operation log and the sign-ins return what was recorded since, oldest first, and a `resume` for the next request. Each list has its own `resume`, and a call's does not work there.

Begin with an RFC 3339 time and use `resume` from then on. Records count from when they were written, so with `resume` a command that ran for an hour is not missed, while a time leaves it out when it began before.

## Check the signature {#checking-the-signature}

`X-Beacon-Signature` is `sha256=` and the hex HMAC-SHA256 of the body under the signing secret. Check it over the body as received, before reading it:

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

## GitHub workflow {#github}

| Field of the rule | What to give |
| --- | --- |
| **Repository** | `owner/name` |
| **Workflow** | Its file name, such as `oncall.yml`, or its ID |
| **Branch** | `main` when left empty |
| **GitHub token** | A fine-grained token with Actions: read and write on that repository |

Beacon starts it by `workflow_dispatch` with the inputs `alert` (the alert's ID), `event` (`firing` or `resolved`) and, when the rule has a **Reporter**, `delivery`. The workflow must declare them. Whoever may start the workflow chooses these inputs, so pass them to scripts through `env` and never paste them into a script.

To run Claude Code there, copy two files of the repository: [`contrib/github/oncall.yml`](https://github.com/openlinkos/beacon/blob/main/contrib/github/oncall.yml) to `.github/workflows/`, and [`contrib/oncall/prompt.md`](https://github.com/openlinkos/beacon/blob/main/contrib/oncall/prompt.md) to `.github/oncall/`. Then set:

| Name | Kind | Value |
| --- | --- | --- |
| `BEACON_TOKEN` | Secret | The [agent's token](../guide/agent-alerts.md#start) |
| `ANTHROPIC_API_KEY` | Secret | For Claude Code |
| `BEACON_MCP_URL` | Variable | `https://beacon.example.com/mcp` |

The Claude GitHub App must be installed on the repository.

## beacon-oncall {#beacon-oncall}

The program used in [Let an agent handle alerts](../guide/agent-alerts.md). `beacon-oncall` checks the signature of each call, answers immediately, then runs the program you name with the payload on its standard input.

| Flag | Default | What it does |
| --- | --- | --- |
| `-secret-file` | required | The file with the rule's signing secret |
| `-run` | required, unless `-run-activity` is given | The program for `firing`, run by `/bin/sh -c` |
| `-run-resolved` | none | The program for `resolved` |
| `-run-activity` | none | The program for an [activity callback](#activity) |
| `-listen` | `:17007` | The address to listen on |
| `-concurrency` | `2` | Programs running at the same time. 32 more can wait |
| `-timeout` | `30m` | The time a program gets |
| `-log-dir` | `/var/lib/beacon-oncall/logs` | One file for each run's output |
| `-keep` | `720h` | How long the logs are kept, `0` for ever |
| `-report-url`, `-report-token-file` | none | [Report how the run went](#report-execution) |

| It answers | When |
| --- | --- |
| `202` | The program will run, or this delivery was seen in the last 24 hours |
| `200` | A test |
| `400`, `413` | The body is no payload, or is over 1 MiB |
| `401` | The signature is wrong, or the delivery is older than 15 minutes |
| `503` | 32 programs wait already, or it is stopping. Beacon tries again |

The program finds the alert in its environment: `BEACON_EVENT`, `BEACON_DELIVERY`, `BEACON_HOOK`, `BEACON_RUN`, `BEACON_ALERT_ID`, `BEACON_ALERT_TITLE`, `BEACON_ALERT_SERVICE`, `BEACON_ALERT_SEVERITY`, `BEACON_ALERT_STATUS`, `BEACON_ALERT_URL`, `BEACON_EVIDENCE_URL` and `BEACON_MCP_URL`.

The scripts `claude-code.sh` and `codex.sh` let the agent use Beacon's tools and nothing on its own computer. They read:

| Variable | What it is |
| --- | --- |
| `BEACON_TOKEN_FILE` | Required: the file with the agent's token. Its path has letters, digits, `_`, `.`, `/` and `-` only |
| `ONCALL_PROMPT` | The instructions. By default `prompt.md` beside the script, and `supervise.md` for an activity callback |
| `ONCALL_MODEL` | The model |
| `ONCALL_MAX_TURNS` | Claude Code only, `60` by default |
| `CLAUDE_BIN`, `CLAUDE_ARGS`, `CODEX_BIN`, `CODEX_ARGS` | The program, and more arguments for it |

`contrib/oncall/beacon-oncall.service` runs the receiver as a service; the commands are at its top.

## Report how the run went {#report-execution}

Once reported, the alert's response record shows whether the program started and how it ended.

1. Make a token for it: `docker compose exec beacon beacon token create run-reporter -scopes alerts:report -expires 90d`.
2. In the rule, set **Reporter** to `token:run-reporter`.
3. Start `beacon-oncall` with `-report-url https://beacon.example.com -report-token-file FILE`.

If you write your own receiver, it sends `PUT /api/v1/alerts/{id}/agent-runs/{delivery}` with `{"status": …}`: `running`, `succeeded` (with `"exit_code": 0`), `failed` (with the exit code when known), `timed_out` or `not_started`. Once a run has ended, a different result is refused with `agent_run.conflict`.

## Change events {#changes}

A deployment or a change of configuration notifies nobody. An alert that starts in the 30 minutes after it, or started up to 10 minutes before it, shows it under **Changes before it started**. An alert about an expiring resource, sign-ins, the owner role or secrets lists only the changes that name its service or machine.

```bash
docker compose exec beacon beacon token create ci-deploy -scopes changes:write -expires 365d

curl -fsS -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"source": "github-actions", "kind": "deploy", "service": "shop", "summary": "shop v2.1"}' \
  https://beacon.example.com/api/v1/changes
```

| Field | What it is |
| --- | --- |
| `source` | Required: who sends it, such as `github-actions`. Not `beacon` |
| `summary` | Required: what changed |
| `kind` | `deploy`, `config`, `rollback` or another word, `change` by default |
| `service`, `machine` | The monitor's ID and the machine's name |
| `url`, `revision` | Where to read more, and the commit or version |
| `time` | RFC 3339, now by default, at most an hour from now either way |

A request with unknown fields is refused. A token can send 60 a minute; more get `429` with `changes.too_many`. They are kept for 30 days (`changes.keep`), at most 50,000, and are listed under **Audits › Changes** and by `GET /api/v1/changes`.

### Flux {#flux}

Point a provider of the type `generic` at `/api/v1/changes/flux`:

```yaml
apiVersion: v1
kind: Secret
metadata: {name: beacon-changes, namespace: flux-system}
stringData:
  address: https://beacon.example.com/api/v1/changes/flux
  headers: |
    Authorization: Bearer lbt_…
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Provider
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  type: generic
  secretRef: {name: beacon-changes}
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Alert
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  providerRef: {name: beacon-changes}
  eventSeverity: info
  eventSources:
    - {kind: Kustomization, name: "*"}
    - {kind: HelmRelease, name: "*"}
  eventMetadata:
    service: shop    # what these objects run
```

| Flux event | Change |
| --- | --- |
| `reason` | `kind` |
| `involvedObject` | `object`, such as `Kustomization/flux-system/apps` |
| `message` | `summary` |
| `metadata` `…/revision` | `revision` |
| `eventMetadata` `service`, `machine`, or `?service=…&machine=…` in the address | `service`, `machine` |
| `severity`, `timestamp` | `severity`, `time` |
