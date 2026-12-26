---
sourceHash: sha256-eebe551b
---

# 授权 Agent

Claude Code、聊天机器人等 Agent 接入 Beacon 后，每个都有自己的身份。你为它选择角色、可以使用的机器和密码，以及有效期，它在这个范围内接替你处理告警和登录机器，操作记录在它自己名下。

## 连接 Agent {#connect}

1. 在**用户管理 › Agent** 点**连接 Agent**。

2. 选择**客户端**、Agent 的**角色**和**机器**。需要用到密码库时，在**密码库**里选择授权的集合，再选**有效期**。

   ![连接 Agent 的窗口，已选择客户端、角色、机器和集合](/media/guide/agent-connect-zh.webp)

3. 点**连接 Agent**，按客户端使用下一个窗口里的内容：

   | 客户端 | 操作 |
   | --- | --- |
   | Claude Code、Codex | 在终端里运行命令，浏览器会打开授权页面 |
   | Cursor | 写入 `~/.cursor/mcp.json` |
   | 其他 MCP 客户端 | 在客户端的 MCP 设置里填写地址和请求头 |
   | 命令行 | 脚本和 [kubectl](kubernetes.md) 使用令牌，`ssh` 使用窗口里的 SSH 配置 |

   ::: warning
   令牌只显示这一次，关闭窗口之前请先复制。
   :::

4. 使用 Claude Code 或 Codex 时，授权页面已经选中刚才的 Agent，点**允许**。

   ![浏览器里的授权页面，已选中要登录的 Agent](/media/guide/agent-consent-zh.webp)

5. 交给 Agent 一件事，例如：“列出 Beacon 上的机器，看看 web-1 的磁盘还剩多少。”

Agent 要使用集群和数据库时，还需要为它添加[授权规则](access.md)。

接入后的 Agent 在你发出指令时工作。要让它在告警触发时自动开始，再添加一条[自愈规则](agent-alerts.md#start)。

## 连接托管的聊天机器人 {#hosted}

运行在服务商那边的聊天机器人要通过互联网访问 Beacon，因此先为 Beacon 配置[公网 HTTPS 地址](https.md)。

**客户端**选**其他 MCP 客户端**。然后在机器人的设置里添加 MCP 服务器，URL 填 **MCP 地址**，请求头填**请求头**一栏的内容。只要求填写令牌时，填**令牌**。

## 修改授权 {#change}

在**用户管理 › Agent** 打开这个 Agent，**基本**里列出它的角色、机器、密码库授权和失效时间，都可以直接修改。修改从 Agent 的下一次请求起生效，无需重新登录。

![Agent 页面，显示角色、机器和密码库授权](/media/guide/agent-page-zh.webp)

## 授权使用密码库 {#secrets}

在 Agent 页面的**密码库**旁边点**授权**，选择集合或**我的密码库**。只授权一个条目时，在**密码库**里打开它，在**访问权限**里授权。

API 凭据选**查看（不含密钥）**就够用：请求由 Beacon 附上密钥发出，Agent 得到的是请求的结果。使用[其他权限](../reference/vault.md#agents)时，Agent 可以读取密钥，或者替你维护条目。

## 查看操作记录 {#review}

在 Agent 页面的 **⋯** 菜单里点**时间线**，可以看到 Agent 执行过的命令、修改过的文件和打开过的会话，会话可以回放。

## 收回授权 {#stop}

- **停止访问机器**：点**机器**旁边的**编辑**，选**无机器**。Agent 正在进行的会话会立即关闭。
- **完全断开**：在 **⋯** 菜单里点**删除 Agent**。
- **暂停所有访问**：在**堡垒机 › SSH 访问**点**暂停全部 SSH 访问**。成员的访问也会同时[暂停](access.md#stop)。

## 接下来 {#next}

- [让 Agent 处理告警](agent-alerts.md)
- [查看 MCP 工具](../reference/mcp.md)
