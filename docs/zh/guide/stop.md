---
sourceHash: sha256-307fef93
---

# 暂停访问

停用某一个 Agent，或暂停人和 Agent 通过堡垒机的全部访问。

每个人都可以停用自己的 Agent。停用别人的 Agent，或停用成员，需要所有者账号。暂停访问需要角色带有 `machines:write`（[邀请成员](people.md)）。命令在中心上执行，参考部署里写作 `docker exec beacon beacon …`。

## 停用一个 Agent {#stop-one-agent}

| 操作 | 怎么做 | 会关闭什么 |
| --- | --- | --- |
| 吊销令牌 | Agent 详情的**凭据**里的**吊销**，或 `beacon token revoke NAME`。能访问机器的令牌，也可以由有 `machines:write` 并持有该令牌全部权限的人，在**令牌**页的 **…** 菜单里点**吊销**（[删除令牌](../reference/permissions.md#deleting-tokens)） | 令牌从下一个请求起被拒绝。用它打开的连接、转发端口和工具调用立即关闭，Agent 用它登记的密钥一并删除 |
| 吊销 OAuth 登录 | Agent 详情的**凭据 › OAuth 登录**下的**吊销**，或在客户端退出登录（`claude mcp logout beacon`） | 这次登录打开的连接、转发端口和工具调用。客户端需要重新登录 |
| 删除 SSH 密钥 | Agent 详情的**凭据 › SSH 密钥**下的**移除**，或 `DELETE /api/v1/agents/{name}/ssh-keys` | 用这把密钥登录的连接 |
| 删除 Agent | Agent 详情里的 **… › 删除 Agent**，或 `beacon agent remove NAME` | 它的全部凭据（令牌、登录、密钥）和用这些凭据打开的连接。操作记录保留 |
| 缩小 Agent 的权限 | 在它的详情里点**编辑**，移除一台机器（或在中心上用 `beacon agent machines`），或选一个没有 `machines:ssh` 的**角色**。写明这个 Agent 的授权规则，在**授权规则**页或用 `beacon access` 修改、停用或删除 | 它在不能再使用的机器上打开的连接。其余不受影响 |
| 停用个人 SSH 密钥 | 在**我的账号**的 **SSH 密钥**下点**移除** | 用这把密钥登录的连接 |
| 停用所有者 | 在**成员**页打开此人的详情，点 **… › 停用**，或点**编辑**降低**角色**；或用 `beacon user disable NAME`、`beacon user role NAME viewer`（[邀请成员](people.md#change-a-role-disable-someone)） | 本人和其 Agent 的 SSH 连接。停用账号还会结束此人的控制台登录 |

吊销令牌也会结束用它登录的控制台会话。

只结束一个会话时，在会话详情里点**结束会话**，或运行 `beacon ssh terminate SESSION -reason TEXT`（[会话](machines.md#sessions)）。

停用 Agent 不会删除它的会话、录像和备注，这些记录保留 `ssh.keep`（180 天）。以上操作记入操作日志（`revoke_token`、`ssh_pause`、`user_disable` 等）。

Beacon 每分钟检查一次过期的凭据，用过期凭据打开的连接会关闭。

## 暂停全部访问 {#pause-the-whole-channel}

暂停会关闭人和 Agent 正在进行的会话，并拒绝新会话，直到恢复。暂停用**堡垒机 › SSH 访问**里的**暂停全部 SSH 访问**、命令行或 API。操作员在这一页看到状态和按钮，所有者还能修改下面的设置。只有人（用这一页或**机器**页的**恢复 SSH 访问**，或 API）或主机上的 `beacon ssh resume` 能恢复；Agent 或令牌恢复会被拒绝，返回 `ssh.resume_forbidden`。

```bash
docker exec beacon beacon ssh pause     # 恢复是 ssh resume
```

你会看到 `access to machines is paused since …`。用 `ssh status` 查看当前状态。

暂停期间：

- 通过 ssh 登录会收到 `beacon: access to machines is paused since …; a person resumes it with beacon ssh resume`；
- MCP 工具和 API 会以同样的消息被拒绝；
- 通过 Beacon 使用 `kubectl` 会以 `kube.paused` 被拒绝；由 Beacon 保存登录信息的数据库也不能使用，消息同上；
- 监控不受影响。

API 是 `POST /api/v1/ssh/pause` 和 `/resume`。两者都需要 `machines:write`，都记入操作日志并同步到告警群。

## 检查一下 {#check-it}

1. **暂停访问，再让 Agent 运行一条命令。** 命令应被拒绝，并返回上面的消息。
2. **恢复访问，再吊销某个 Agent 的一个令牌。** 它打开着的会话应在**会话**页上标记为已结束。

Agent 因为其他原因连不上机器时，见[Agent 连不上机器](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine)。

## 下一步 {#next}

- [邀请成员](people.md)
- [管理机器](machines.md)
- [控制台](console.md)
