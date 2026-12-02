# GitHub Actions

A hook of `kind: github` wakes a GitHub workflow. Beacon dispatches it with two inputs, `alert` (the group's id) and `event` (`firing` or `resolved`). The workflow must declare them:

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

Pass the inputs through `env` as above, never into the script itself. Anyone who may dispatch the workflow chooses them. A complete workflow that runs Claude Code is in [Run Claude Code in the workflow](#run-claude-code-in-the-workflow) below.

For [execution reporting](../reference/webhooks.md#report-execution), declare an additional `delivery` input in the workflow before setting `reporter` on its hook. Beacon supplies the delivery ID once reporting is configured. Give that workflow a separate `alerts:report` credential bound to its hook.

## The hook in Beacon

The hook is an entry of the `agents` list in Beacon's settings. Add it under **Agent hooks** in **Settings › Alerting** (kind **GitHub workflow**, with the token as its secret; **Send a test** checks that the token can read the workflow), or through the REST API as in [Agents woken by a webhook](webhooks.md): read `GET /api/v1/settings`, add the entry, and `PUT /api/v1/settings` it back with its `if_version`. The dispatch token goes in the same request's secrets:

```json
{
  "if_version": 12,
  "settings": {"agents": [{"name": "ops-workflow", "kind": "github",
    "repository": "example/ops", "workflow": "oncall.yml", "ref": "main"}]},
  "secrets": {"agent_secrets": {"ops-workflow": {"secret": "github_pat_…"}}}
}
```

`settings` is the whole of the settings that `GET /api/v1/settings` answered, with the hook added to `agents`; only that part is shown here.

| Key | What |
| --- | --- |
| `repository` | `owner/name` |
| `workflow` | The workflow's file name or id |
| `ref` | The branch; `main` by default |
| `api` | GitHub's API; `https://api.github.com` by default. GitHub Enterprise sets its own |
| `agent_secrets.<name>.secret` | A token that may dispatch the workflow: a fine-grained token with Actions: read and write on that repository. Write-only, encrypted in Beacon's database |

The change applies at once, without a restart.

[Put an agent on call](../guide/on-call.md#wake-an-agent) says when the hook is called, the retries, and where each call's outcome shows.

## Run Claude Code in the workflow

For a hook of `kind: github`, `contrib/github/oncall.yml` is a workflow that takes the inputs `alert` and `event`. It builds the prompt from the same `prompt.md`, copied to `.github/oncall/prompt.md`. Then it runs Claude Code through its GitHub Action, with Beacon's MCP server:

- the token from the repository secret `BEACON_TOKEN`;
- the endpoint from the variable `BEACON_MCP_URL`;
- the same restriction to Beacon's tools.

The secret is an agent's token, made for the workflow with `beacon agent add ops-workflow -owner alice -preset oncall` ([Headless agents and CI](headless.md#make-an-agent-and-its-token)). The agent fetches everything else from Beacon with its token. The inputs pass through the environment, never into a script.
