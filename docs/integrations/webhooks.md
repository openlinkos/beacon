# Agents woken by a webhook

A hook of `kind: webhook` is a signed POST to an address of yours. Something at the other end runs the agent. Hooks are settings: the `agents` list in the alerting section, with each hook's secret encrypted in `agent_secrets` ([System settings](../reference/config.md#agent-hooks)). An owner adds one under **Agent hooks** in **Settings › Alerting**, where **Send a test** then tries it, or through the REST API, here with a short-lived credential that has `accounts:write` and `config:write`:

```sh
(
  set -eu
  admin=$(docker exec beacon beacon token create hook-settings -scopes accounts:write,config:write -expires 1h)
  current=$(curl -fsS -H "Authorization: Bearer $admin" https://status.example.com/api/v1/settings)
  jq -nc --argjson cur "$current" --arg secret "$(cat agent-hook-secret)" '
    {if_version: $cur.version,
     settings: ($cur.settings | .agents += [{name: "claude-oncall", kind: "webhook",
       url: "https://agents.example.com/hooks/beacon"}]),
     secrets: {agent_secrets: {"claude-oncall": {secret: $secret}}}}' |
    curl -fsS -X PUT -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' --data @- \
      https://status.example.com/api/v1/settings >/dev/null
  docker exec beacon beacon token revoke hook-settings
)
```

- `PUT /api/v1/settings` takes the whole settings, so the example reads them, adds the hook and writes them back with their `if_version`. A change made meanwhile is refused (`409 settings.conflict`).
- The secret is at least 24 random characters, such as `openssl rand -hex 32 > agent-hook-secret`. It is write-only: `GET /api/v1/settings` says only whether it is set. For a receiver that checks a secret of its own, `headers` takes `Name: value` lines, beside `secret` or instead of it.
- A hook needs `public_url` (**Settings › General**, **Public address**): the call tells the agent where the evidence is.
- A secret goes with its hook. Remove the hook from `agents` and its secret is removed too.

Beacon checks the change and applies it at once, without a restart. A change it refuses (`422 settings.invalid`) says what is wrong and changes nothing.

[Put an agent on call](../guide/on-call.md#wake-an-agent) says when the hook is called, what the fields mean, the retries, and where each call's outcome shows. For the other end, `beacon-oncall` takes the webhook, checks the signature and starts the agent ([Headless agents and CI](headless.md#beacon-oncall-the-reference-harness)).

## The call

Beacon POSTs JSON to the hook's `url`. The body holds:

- the alert group with its labels;
- links to its evidence, its timeline and the MCP endpoint;
- a `hint` that says how to start.

Three headers come with it:

| Header | What it holds |
| --- | --- |
| `X-Beacon-Event` | `firing` or `resolved`; `test` for a [test from the settings](../reference/config.md#try-a-hook), about no alert, which a receiver answers with a 2xx status and acts on no further |
| `X-Beacon-Delivery` | The call's id, the same in every attempt |
| `X-Beacon-Signature` | The body's HMAC-SHA256 under the secret |

A `resolved` call also carries `firing_call`: the call that woke the agent for this episode. With it, a run still finishing its notes can be told apart. Every header and field, with a whole payload, is in the [Webhooks reference](../reference/webhooks.md).

## Check the signature

A receiver of your own checks the signature against the raw body before reading it. It refuses a delivery whose `at` is more than 15 minutes old, or whose `delivery` it has seen:

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

The payload carries no credentials. The agent fetches the evidence with its own token: an agent's with the On call preset, which reads the evidence, acknowledges and leaves notes ([Headless agents and CI](headless.md#make-an-agent-and-its-token)).

## Trust

The harness checks the signature and starts the program. That is all it decides.

- **Bounded.** What the agent then does is bounded by its preset, its owner's role and the machines it may reach.
- **On record.** Every call, command and session goes through Beacon. Beacon records it and shows it to people on the card and in the chat, and the pause switch stops it.
- **No credentials in the payload.** The harness and the wrappers read secrets only from files, and log neither them nor the payload.
- **Outside text is data.** The prompt tells the agent to read what comes from outside Beacon as data, and Beacon marks those fields `untrusted`.
