---
sourceHash: sha256-8604c3bf
---

# 授权 Agent

Claude Code、Codex 等 Agent 接入 Beacon 后，每个都有自己的身份。你为它设定权限、可以登录的机器和有效期，它在这个范围内接替你处理告警和登录机器。团队接入多个 Agent 时，各自的授权互不影响，操作也记录在各自名下。

接入后的 Agent 在你发出指令时工作。要让它在告警触发时自动开始，再添加一条[自愈规则](agent-alerts.md#start)，由规则启动它。

## 连接 Claude Code {#connect}

1. 点右上角的头像，打开**个人设置 › MCP**，复制 Claude Code 那一行命令，粘贴到终端里运行：

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. 接着登录：

   ```bash
   claude mcp login beacon
   ```

3. 浏览器会打开授权页面。**Agent 名称**已经按客户端填好了，比如 `claude-code`，可以修改。然后选择 Agent 的**权限**、可以使用的**机器**和**有效期**，点**允许**。

   ![授权页面，可以选择权限、机器和有效期](/media/guide/agent-consent-zh.webp)

4. 回到 Claude Code，交给它一件事，例如：“列出 Beacon 上的机器，看看 web-1 的磁盘还剩多少。”

其他客户端的步骤相同，登录时打开的是同一个授权页面：

| 客户端 | 添加 | 登录 |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | 在 `~/.cursor/mcp.json` 里写 `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` | 在 MCP 设置里登录 |
| 其他 | 地址 `https://beacon.example.com/mcp` | 按客户端的提示登录 |

无法打开网页的程序（例如运行在服务器上的脚本）需要使用令牌：在**用户管理 › Agent** 点**新建 Agent**，**连接方式**选**令牌**。

Agent 需要用 `kubectl` 访问 Kubernetes 集群时，同样为它创建一个令牌，浏览器登录的授权不包含集群。

## 授权 Agent 使用密码库 {#secrets}

Agent 需要密码库里的内容时，由你授权，每个 Agent 的授权分开设置。

在**密码库**里打开这个条目，展开**访问权限**，在 **Agent** 一栏填写 Agent 的名称（即授权页面上的名称，例如 `claude-code`），选择权限和有效期，点**授权**。

![条目的访问权限，正在授权给一个 Agent](/media/guide/agent-secret-zh.webp)

- **查看（不含密钥）**：调用 API、在机器上执行命令、写配置文件要用到密钥时，选这一项就够用。密钥[由 Beacon 填入](../reference/vault.md#use)，Agent 得到的是结果。
- **查看**：Agent 还可以读取密钥，每次读取都有记录。
- **编辑**和**管理**：Agent 可以替你[维护条目](../reference/vault.md#agents)。

要授权整个集合或**我的密码库**，点名称旁边的编辑按钮，在 **Agent** 一栏里授权。

## 替 Agent 填写密码等信息 {#inputs}

Agent 替你做配置时，可能需要一个密码或 Webhook 地址。它会发起填写请求，你在 Beacon 的页面上填写，这些内容不会出现在对话里。

1. 打开 Agent 给出的地址。请求也会列在概览的**待处理**里，Beacon 能发送邮件时还会发到你的邮箱。
2. 查看**请求**和**请求体**，核对每一栏下面标出的填入位置。请求保存到那里的内容，Agent 可能读得到。
3. 填好后点**提交**。不想填写就点**拒绝填写**，备注会转给 Agent。

提交后，请求以 Agent 的权限发出，它看到的结果里不含你填写的值。请求 7 天内有效，所有者也可以填写。

## 查看 Agent 的操作 {#review}

打开**用户管理 › Agent**，点开这个 Agent，在 **⋯** 菜单里点**时间线**。Agent 执行过的命令、修改过的文件和打开过的会话按时间顺序列出，会话可以回放。

![Agent 页面，显示角色和当前权限](/media/guide/agent-page-zh.webp)

## 收回授权 {#stop}

根据需要停止的范围，选择下面一种方式：

- **停止访问机器**：在 Agent 页面点**编辑**，**机器**选**无机器**。Agent 正在进行的会话会立即关闭。
- **完全断开**：在 Agent 页面的**凭据**里点**吊销**。之后 Agent 要重新登录、重新授权才能接入。
- **暂停所有访问**：在**堡垒机 › SSH 访问**点**暂停全部 SSH 访问**。成员的访问也会同时[暂停](access.md#stop)。

## 接下来 {#next}

- [让 Agent 处理告警](agent-alerts.md)
- [限制 Agent 可以访问的机器](access.md)
- [查看 MCP 工具](../reference/mcp.md)
