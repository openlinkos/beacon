---
sourceHash: sha256-706a6979
---

# GitHub Actions

`kind: github` 的钩子唤醒一个 GitHub workflow。Beacon 触发它时带两个输入：`alert`（告警组 id）和 `event`（`firing` 或 `resolved`）。workflow 必须声明它们：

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
      # 接下来是 Agent 自己的步骤，带上 Beacon 的 MCP server 和它自己的令牌
```

像上面这样通过 `env` 传入输入值，不要直接写进脚本。能触发这个 workflow 的人都能决定输入的内容。运行 Claude Code 的完整 workflow 见下文[在 workflow 里运行 Claude Code](#run-claude-code-in-the-workflow)。

启用[执行回报](../reference/webhooks.md#report-execution)时，先在 workflow 声明额外的 `delivery` 输入，再设置钩子的 `reporter`。配置好回报方后，Beacon 会传入投递 ID。让这个 workflow 使用独立的 `alerts:report` 凭据，并将此凭据的身份绑定到钩子。

## Beacon 里的钩子 {#the-hook-in-beacon}

钩子是 Beacon 设置里 `agents` 列表的一项。可以在**设置 › 告警**的 **Agent 钩子**下添加（类型选 **GitHub workflow**，令牌作为它的密钥；**发送测试**会检查令牌能否读取这个 workflow），也可以按[被 webhook 唤醒的 Agent](webhooks.md)里的方式通过 REST API 添加：读出 `GET /api/v1/settings`，加上这一项，再连同 `if_version` 用 `PUT /api/v1/settings` 写回。触发 workflow 的令牌放在同一个请求的密钥里：

```json
{
  "if_version": 12,
  "settings": {"agents": [{"name": "ops-workflow", "kind": "github",
    "repository": "example/ops", "workflow": "oncall.yml", "ref": "main"}]},
  "secrets": {"agent_secrets": {"ops-workflow": {"secret": "github_pat_…"}}}
}
```

`settings` 是 `GET /api/v1/settings` 返回的完整设置，在 `agents` 里加上了这个钩子；这里只列出这一部分。

| 配置项 | 含义 |
| --- | --- |
| `repository` | `owner/name` |
| `workflow` | workflow 的文件名或 id |
| `ref` | 分支；默认 `main` |
| `api` | GitHub 的 API；默认 `https://api.github.com`。GitHub Enterprise 填自己的 |
| `agent_secrets.<name>.secret` | 一个能触发这个 workflow 的令牌：对这个仓库有 Actions 读写权限的细粒度令牌。只写不读，加密保存在 Beacon 的数据库中 |

修改立即生效，无需重启。

钩子什么时候被调用、怎样重试、每次调用的结果记在哪里，见[让 Agent 值班](../guide/on-call.md#wake-an-agent)。

## 在 workflow 里运行 Claude Code {#run-claude-code-in-the-workflow}

对 `kind: github` 的钩子，`contrib/github/oncall.yml` 是现成的 workflow，接收 `alert` 和 `event` 两个输入。它用同一份 `prompt.md`（复制到 `.github/oncall/prompt.md`）拼出提示词。然后通过 Claude Code 的 GitHub Action 运行 Claude Code，并接上 Beacon 的 MCP server：

- 令牌取自仓库 secret `BEACON_TOKEN`；
- 地址取自变量 `BEACON_MCP_URL`；
- 同样只允许使用 Beacon 的工具。

这个 secret 是专为这个 workflow 创建的 Agent 的令牌：`beacon agent add ops-workflow -owner alice -preset oncall`（[无头 Agent 与 CI](headless.md#make-an-agent-and-its-token)）。其余信息都由 Agent 用自己的令牌向 Beacon 查询。输入值通过环境变量传递，从不写进脚本。
