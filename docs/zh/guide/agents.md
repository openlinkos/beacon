---
sourceHash: sha256-00000000
---

# 授权 Agent

## 连接 Claude Code {#connect}

1. 点右上角的头像，打开**个人设置 › MCP**，复制命令，在终端里运行：

   ```bash
   claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
   ```

2. 登录：

   ```bash
   claude mcp login beacon
   ```

3. 在打开的网页里选择**权限**、**机器**和**有效期**，点**允许**。

   ![授权页面，可以选择权限、机器和有效期](/media/guide/agent-consent-zh.webp)

4. 在 Claude Code 里说：“列出 Beacon 上的机器，看看 web-1 的磁盘还剩多少。”

其他客户端这样添加，登录后打开的是同一个页面：

| 客户端 | 添加 | 登录 |
| --- | --- | --- |
| Codex | `codex mcp add beacon --url https://beacon.example.com/mcp` | `codex mcp login beacon` |
| Cursor | 在 `~/.cursor/mcp.json` 里写 `{"mcpServers": {"beacon": {"url": "https://beacon.example.com/mcp"}}}` | 在 MCP 设置里登录 |
| 其他 | 地址 `https://beacon.example.com/mcp` | 按客户端的提示登录 |

不能打开网页的程序使用令牌：在**用户管理 › Agent** 点**新建 Agent**，**连接方式**选**令牌**。

## 授权密码 {#secrets}

在**密码库**里打开条目，展开**访问权限**，填写 Agent 的名称，选择方式和有效期，点**授权**。

![条目的访问权限，正在授权给一个 Agent](/media/guide/agent-secret-zh.webp)

- **使用但看不到**：用于 API 凭据。请求由 Beacon 发出，Agent 看不到密钥。
- **读取密钥**：用于其他条目，每次读取都有记录。

## 查看它做了什么 {#review}

打开**用户管理 › Agent**，点开它，在 **⋯** 菜单里点**时间线**。它执行的命令、改过的文件和打开的会话都在这里，会话可以回放。

![Agent 页面，显示角色和当前权限](/media/guide/agent-page-zh.webp)

## 暂停或收回 {#stop}

- **不让它用机器**：在 Agent 页面点**编辑**，**机器**选**无机器**。打开的会话立即关闭。
- **断开它**：在**凭据**里点**吊销**。
- **全部停下**：在**堡垒机 › SSH 访问**点**暂停全部 SSH 访问**，成员的访问也会暂停。

## 接下来 {#next}

- [让 Agent 处理告警](agent-alerts.md)
- [限制能使用的机器](access.md)
- [MCP 工具](../reference/mcp.md)
