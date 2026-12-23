---
sourceHash: sha256-317fd315
---

# Claude Code

1. **添加 Beacon**。在运行 Claude Code 的电脑上执行：

   ```bash
   claude mcp add --transport http --scope user beacon https://status.example.com/mcp
   ```

2. **登录**。在 Claude Code 里执行 `/mcp`，选择 `beacon` 完成认证；或在 shell 里执行 `claude mcp login beacon`。
3. **授权**。浏览器会打开 Beacon 的授权页面。填写下面几项，点**允许**。

## 授权页面 {#allow-it-on-beacons-consent-page}

还没登录控制台时，先登录。

- **Agent 名称**：默认是你以前为这个客户端创建的 Agent；没有时是一个新名字，例如 `claude-code`。要沿用手动创建的或为其他客户端创建的 Agent，请填写它的名字。别人的 Agent 已经用了的名字会被拒绝。
- **权限**：不能超出你的角色，默认选其中最高的一种，客户端申请得更低时以申请的为准。沿用已有的 Agent 时，不能超出它现在的角色。
- **机器**：全部，或只选其中几台。沿用已有的 Agent 时，只能在它已有的机器里选。
- **有效期**：1 天、30 天或 90 天，默认 30 天。

只允许你自己刚发起登录的客户端。客户端的名称是它自己报的，请核对页面顶部的来源：Claude Code 的元数据文档在 `claude.ai`；自行注册的客户端会显示注册时间。授权结果要发到网站而不是你电脑上的程序时，页面会给出警告。

允许后，`/mcp` 里 `beacon` 显示为已连接。允许和拒绝都记入操作日志（`oauth_allow`、`oauth_deny`），允许还会同步到告警群。

访问令牌有效一小时，由 Claude Code 自动刷新。授权到期后需要重新登录。

- **没有浏览器**（例如通过 ssh 使用）：在交互式终端里执行 `claude mcp login beacon --no-browser`，在别处打开它打印的地址，再把跳转后的地址粘贴回来。
- **退出登录**：执行 `claude mcp logout beacon`，或在 Agent 详情的 **OAuth 登录**下点**吊销**。只执行 `claude mcp remove beacon` 不会吊销令牌。
- **使用令牌**：添加时带上 `--header "Authorization: Bearer …"`，就用这个令牌，不走 OAuth（[后台运行 Agent](headless.md#make-an-agent-and-its-token)）。

Claude Code 的客户端 ID 元数据文档是 `https://claude.ai/oauth/claude-code-client-metadata`，回调地址是 `http://localhost:<port>/callback`。

权限每次请求时重新核对，见[OAuth 登录的权限](../guide/people.md#what-a-sign-in-may-do)。

## 用自己的 ssh、scp 和 rsync 连接 {#connect-with-your-own-ssh-scp-and-rsync}

1. **登记密钥**。在运行 Agent 的电脑上生成一把专用密钥。同一把密钥只能登记给一个身份。

   ```bash
   mkdir -p -m 700 ~/.ssh
   ssh-keygen -t ed25519 -f ~/.ssh/beacon-claude-code
   ```

   在控制台打开这个 Agent 的详情，在**凭据**里点**添加 SSH 公钥**，填入 `~/.ssh/beacon-claude-code.pub` 的内容，或用 `POST /api/v1/agents/{name}/ssh-keys`。私钥不要离开这台电脑。私钥设了口令时，先执行 `ssh-add ~/.ssh/beacon-claude-code`，在 `ssh-agent` 里解锁。
2. **取得机器列表**。`list_machines`（MCP）或 `GET /api/v1/machines` 返回机器、Agent 能否访问每台机器，以及 `ssh_config` 和 `known_hosts` 的内容。
3. **保存配置**。把 `ssh_config` 存到 `~/.ssh/beacon-claude-code.conf`，把 `known_hosts` 那一行加入 `~/.ssh/known_hosts`。在每台机器的 `Host` 段里加上 `IdentityFile` 和 `IdentitiesOnly`。以 `edge-1` 为例：

   ```ssh-config
   Host edge-1
     HostName status.example.com
     Port 17002
     User edge-1
     HostKeyAlias beacon
     SendEnv BEACON_RUN BEACON_REASON
     IdentityFile ~/.ssh/beacon-claude-code
     IdentitiesOnly yes
   ```

4. **连接**。让 Agent 执行 `ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname`。`scp`、`sftp` 和 `ssh -L` 也用 `-F`，rsync 用 `rsync -e 'ssh -F ~/.ssh/beacon-claude-code.conf'`。然后在控制台的**会话**里核对这条命令，记录会写明人和 Agent，例如 `alice / claude-code`。

用户名就是机器名，会话以授权规则允许的默认账号运行（没有改过机器的账号时是 `beacon`）。`HostKeyAlias beacon` 表示校验 Beacon 的主机密钥，所有机器都一样；每台机器自己的主机密钥由 Beacon 校验。`SendEnv` 传递 Agent 的运行 ID 和原因（[指明 Agent 运行](../guide/machines.md#run)）。

堡垒机拒绝连接时，ssh 会打印原因并以 1 退出，例如 `beacon: you may not reach the machine edge-2; machines you reach: edge-1`。处理办法见[常见问题](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine)。

另见[管理机器](../guide/machines.md)、[暂停访问](../guide/stop.md)、[安全模型](../self-hosting/security.md#the-ssh-channel)。
