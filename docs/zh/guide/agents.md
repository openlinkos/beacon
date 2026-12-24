---
sourceHash: sha256-9d207278
---

# 授权 Agent

Claude Code、Codex 等 Agent 接入 Beacon 后，可以在你授权的范围内替你查看告警、登录机器、执行命令。Agent 的每一步操作都有记录，授权可以随时收回。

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

4. 回到 Claude Code 试一下，比如对它说：“列出 Beacon 上的机器，看看 web-1 的磁盘还剩多少。”

其他客户端的步骤相同，登录时打开的是同一个授权页面：

| 客户端 | 添加 | 登录 |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | 在 `~/.cursor/mcp.json` 里写 `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` | 在 MCP 设置里登录 |
| 其他 | 地址 `https://beacon.example.com/mcp` | 按客户端的提示登录 |

无法打开网页的程序（例如运行在服务器上的脚本）需要使用令牌：在**用户管理 › Agent** 点**新建 Agent**，**连接方式**选**令牌**。

通过浏览器登录的 Agent 不能访问 Kubernetes 集群。需要 Agent 使用 `kubectl` 时，同样为它创建一个令牌。

## 让它使用密码库里的条目 {#secrets}

Agent 只能使用你明确授权的条目。

在**密码库**里打开这个条目，展开**访问权限**，在 **Agent** 一栏填写 Agent 的名称（即授权页面上的名称，例如 `claude-code`），选择方式和有效期，点**授权**。

![条目的访问权限，正在授权给一个 Agent](/media/guide/agent-secret-zh.webp)

方式有两种：

- **使用但看不到**：用于 API 凭据。请求由 Beacon 附上密钥发出，Agent 只得到结果，看不到密钥。
- **读取密钥**：用于其他类型的条目。Agent 可以读取内容，每次读取都有记录。

## 查看它做了什么 {#review}

打开**用户管理 › Agent**，点开这个 Agent，在 **⋯** 菜单里点**时间线**。Agent 执行过的命令、修改过的文件和打开过的会话按时间顺序列出，会话可以回放。

![Agent 页面，显示角色和当前权限](/media/guide/agent-page-zh.webp)

## 暂停或收回 {#stop}

根据需要停止的范围，选择下面一种方式：

- **停止访问机器**：在 Agent 页面点**编辑**，**机器**选**无机器**。Agent 正在进行的会话会立即关闭。
- **完全断开**：在 Agent 页面的**凭据**里点**吊销**。此后 Agent 需要重新登录并重新授权才能接入。
- **暂停所有访问**：在**堡垒机 › SSH 访问**点**暂停全部 SSH 访问**。成员的访问也会同时[暂停](access.md#stop)。

## 接下来 {#next}

- [让 Agent 处理告警](agent-alerts.md)
- [限制 Agent 可以访问的机器](access.md)
- [查看 MCP 工具](../reference/mcp.md)
