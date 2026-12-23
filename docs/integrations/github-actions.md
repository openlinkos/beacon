# GitHub Actions

When an alert fires, a healing rule of `kind: github` starts a GitHub workflow with two inputs, `alert` (the group's id) and `event` (`firing` or `resolved`). The workflow must declare them:

```yaml
on:
  workflow_dispatch:
    inputs:
      alert: {description: Beacon alert group id, required: true}
      event: {description: firing or resolved, required: false, default: firing}

jobs:
  oncall:
    if: inputs.event == 'firing'
    runs-on: ubuntu-latest
    steps:
      - name: Evidence
        env:
          ALERT: ${{ inputs.alert }}
          BEACON_TOKEN: ${{ secrets.BEACON_TOKEN }}
        run: |
          curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" \
            "https://status.example.com/api/v1/alerts/$ALERT" > evidence.json
      # then the agent's own step, with Beacon's MCP server and its own token
```

Anyone who may dispatch the workflow chooses the inputs. Pass them through `env` as above, never into the script itself.

For [execution reporting](../reference/webhooks.md#report-execution), declare a `delivery` input in the workflow before setting `reporter` on the healing rule, and give the workflow a separate `alerts:report` credential.

## The rule in Beacon {#the-hook-in-beacon}

Add it under **Monitoring › Self-healing**, with the kind **GitHub workflow** and the token under **GitHub token**. **Send a test** checks that the token can read the workflow.

Or add an entry to `agents` [through the REST API](webhooks.md):

```json
{
  "if_version": 12,
  "settings": {"agents": [{"name": "ops-workflow", "kind": "github",
    "repository": "example/ops", "workflow": "oncall.yml", "ref": "main"}]},
  "secrets": {"agent_secrets": {"ops-workflow": {"secret": "github_pat_…"}}}
}
```

Only the new part is shown. `PUT /api/v1/settings` takes the whole settings that `GET /api/v1/settings` answered, with their `if_version`.

| Key | What |
| --- | --- |
| `repository` | `owner/name` |
| `workflow` | The workflow's file name or id |
| `ref` | The branch; `main` by default |
| `api` | GitHub's API; `https://api.github.com` by default. GitHub Enterprise sets its own |
| `agent_secrets.<name>.secret` | A token that may dispatch the workflow: a fine-grained token with Actions: read and write on that repository. Write-only, encrypted in Beacon's database |

The change applies at once. [Self-healing](../guide/on-call.md#when-a-hook-is-called) says when the rule is called and tried again.

## Run Claude Code in the workflow

Use the workflow `contrib/github/oncall.yml`, with `prompt.md` copied to `.github/oncall/prompt.md`. Set in the repository:

- the secret `BEACON_TOKEN`: an agent's token, made with `beacon agent add ops-workflow -owner alice -preset oncall -machines edge-1,edge-2` ([Run agents in the background](headless.md#make-an-agent-and-its-token));
- the variable `BEACON_MCP_URL`: Beacon's MCP endpoint.

In this workflow, Claude Code may use only Beacon's tools.
