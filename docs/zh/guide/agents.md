---
sourceHash: sha256-a7e1a7ee
---

# 授权 Agent

Claude Code、Codex 这类 Agent 连上 Beacon 以后，可以在你允许的范围内替你查告警、登录机器、执行命令。它做的每一步都有记录，授权随时可以收回。

## 连接 Claude Code {#connect}

1. 点右上角的头像，打开**个人设置 › MCP**，复制 Claude Code 那一行命令，粘贴到终端里运行：

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. 接着登录：

   ```bash
   claude mcp login beacon
   ```

3. 浏览器会打开授权页面。**Agent 名称**已经按客户端填好了，比如 `claude-code`，想改可以改。再选好给它的**权限**、能用的**机器**和**有效期**，点**允许**。

   ![授权页面，可以选择权限、机器和有效期](/media/guide/agent-consent-zh.webp)

4. 回到 Claude Code 试一下，比如对它说：“列出 Beacon 上的机器，看看 web-1 的磁盘还剩多少。”

其他客户端也一样，登录时打开的是同一个授权页面：

| 客户端 | 添加 | 登录 |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | 在 `~/.cursor/mcp.json` 里写 `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` | 在 MCP 设置里登录 |
| 其他 | 地址 `https://beacon.example.com/mcp` | 按客户端的提示登录 |

有的程序打不开网页，比如跑在服务器上的脚本，就给它一个令牌：在**用户管理 › Agent** 点**新建 Agent**，**连接方式**选**令牌**。

通过浏览器登录的 Agent 用不了 Kubernetes 集群。要让 Agent 用 `kubectl`，也给它一个令牌。

## 让它使用密码库里的条目 {#secrets}

Agent 只能用你明确授权给它的条目。

在**密码库**里打开这个条目，展开**访问权限**，在 **Agent** 一栏填它的名称，也就是授权页面上的那个，比如 `claude-code`，选好方式和有效期，点**授权**。

![条目的访问权限，正在授权给一个 Agent](/media/guide/agent-secret-zh.webp)

方式有两种：

- **使用但看不到**：给 API 凭据用。请求由 Beacon 带上密钥发出去，Agent 只拿到结果，始终看不到密钥。
- **读取密钥**：给其他类型的条目用。Agent 能读到内容，每读一次都有记录。

## 查看它做了什么 {#review}

打开**用户管理 › Agent**，点开这个 Agent，在 **⋯** 菜单里点**时间线**。它执行过的命令、改过的文件、打开过的会话都按时间列在这里，会话还可以回放。

![Agent 页面，显示角色和当前权限](/media/guide/agent-page-zh.webp)

## 暂停或收回 {#stop}

想停到什么程度，就用哪一种：

- **只是不让它再碰机器**：在 Agent 页面点**编辑**，**机器**选**无机器**。它正开着的会话会立刻关闭。
- **彻底断开**：在 Agent 页面的**凭据**里点**吊销**。之后它要重新登录、重新授权才能连上。
- **所有人都停下**：在**堡垒机 › SSH 访问**点**暂停全部 SSH 访问**。注意，成员的访问也会一起[暂停](access.md#stop)。

## 接下来 {#next}

- [让 Agent 处理告警](agent-alerts.md)
- [限制它能用的机器](access.md)
- [MCP 工具](../reference/mcp.md)
