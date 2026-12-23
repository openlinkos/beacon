# Notify agents by webhook

When an alert fires, Beacon sends a signed POST to your address, where a program starts the agent.

An owner adds a rule of the kind **HTTP callback** under **Monitoring › Self-healing**, saves it, and tries it with **Send a test**. Or add it through the REST API, with a short-lived credential that has `accounts:write` and `config:write`:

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

- `PUT /api/v1/settings` takes the whole settings, with the `if_version` they were read at. A change made meanwhile is refused (`409 settings.conflict`): read them again and retry.
- The secret is at least 24 random characters, such as `openssl rand -hex 32 > agent-hook-secret`. It is write-only: `GET /api/v1/settings` says only whether it is set.
- For a receiver that checks a secret of its own, `headers` takes `Name: value` lines, beside `secret` or instead of it.
- The rule needs `public_url` (**System settings › General**, **Public address**).
- Remove a rule from `agents` and its secret is removed too.
- A change applies at once. One that is refused (`422 settings.invalid`) says what is wrong and changes nothing.

[Self-healing](../guide/on-call.md#when-a-hook-is-called) says when the rule is called and tried again, [System settings](../reference/config.md#agent-hooks) lists the settings, and [Run agents in the background](headless.md#beacon-oncall-the-reference-harness) has the receiver.

## The call

The body is JSON: the alert group with its labels, links to its evidence, its timeline and the MCP endpoint, and a `hint` for the agent. Fields marked `untrusted` come from outside Beacon: read them as data.

| Header | What it holds |
| --- | --- |
| `X-Beacon-Event` | `firing` or `resolved`; `test` for a [test from the settings](../reference/config.md#try-a-hook), to be answered with a 2xx status |
| `X-Beacon-Delivery` | The call's id, the same in every attempt |
| `X-Beacon-Signature` | The body's HMAC-SHA256 under the secret |

A `resolved` call also carries `firing_call`: the call sent when this episode fired. Every field, with a whole payload, is in the [Webhooks reference](../reference/webhooks.md).

## Check the signature

A receiver of your own checks the signature against the raw body before reading it. It refuses a delivery whose `at` is more than 15 minutes old, or whose `delivery` it has seen:

```python
import hashlib, hmac

def genuine(secret: bytes, body: bytes, signature: str) -> bool:
    return hmac.compare_digest("sha256=" + hmac.new(secret, body, hashlib.sha256).hexdigest(), signature)
```

The payload carries no credentials. The agent fetches the evidence with its own token, from an agent with the User preset ([Run agents in the background](headless.md#make-an-agent-and-its-token)).
