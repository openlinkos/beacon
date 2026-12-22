---
sourceHash: sha256-e5916a73
---

# GitHub Actions

告警触发时，`kind: github` 的自愈规则触发一个 GitHub 工作流，传入 `alert`（告警组 id）和 `event`（`firing` 或 `resolved`）。工作流必须声明这两个输入：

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

能触发这个工作流的人都能决定输入的内容。请像上面这样通过 `env` 传入，不要直接写进脚本。

要[上报执行情况](../reference/webhooks.md#report-execution)，先在工作流里声明 `delivery` 输入，再设置 `reporter`，并为这个工作流使用单独的 `alerts:report` 凭据。

## 在 Beacon 里添加 {#the-hook-in-beacon}

在**监控 › 故障自愈**里添加规则，类型选 **GitHub 工作流**，令牌填在 **GitHub 令牌**里。**发送测试**会检查令牌能否读取这个工作流。

也可以[通过 REST API 添加](webhooks.md)，在 `agents` 里加上一项：

```json
{
  "if_version": 12,
  "settings": {"agents": [{"name": "ops-workflow", "kind": "github",
    "repository": "example/ops", "workflow": "oncall.yml", "ref": "main"}]},
  "secrets": {"agent_secrets": {"ops-workflow": {"secret": "github_pat_…"}}}
}
```

这里只列出新增的部分。`PUT /api/v1/settings` 要发送 `GET /api/v1/settings` 返回的完整设置和 `if_version`。

| 配置项 | 含义 |
| --- | --- |
| `repository` | `owner/name` |
| `workflow` | 工作流的文件名或 id |
| `ref` | 分支；默认 `main` |
| `api` | GitHub 的 API；默认 `https://api.github.com`。GitHub Enterprise 填自己的 |
| `agent_secrets.<name>.secret` | 能触发这个工作流的令牌：对这个仓库有 Actions 读写权限的细粒度令牌。保存后不能再读取，加密存放在 Beacon 的数据库里 |

修改立即生效。触发条件和重试见[故障自愈](../guide/on-call.md#when-a-hook-is-called)。

## 在工作流里运行 Claude Code {#run-claude-code-in-the-workflow}

使用现成的 `contrib/github/oncall.yml`，并把 `prompt.md` 复制到 `.github/oncall/prompt.md`。在仓库里设置：

- secret `BEACON_TOKEN`：Agent 的令牌，用 `beacon agent add ops-workflow -owner alice -preset oncall -machines edge-1,edge-2` 创建（[后台运行 Agent](headless.md#make-an-agent-and-its-token)）；
- 变量 `BEACON_MCP_URL`：Beacon 的 MCP 地址。

Claude Code 在这个工作流里只能使用 Beacon 的工具。
