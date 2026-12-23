---
sourceHash: sha256-f19190c2
---


# 在本机试一试

需要 Docker 和 Compose v2、`ssh-keygen`，以及 2 GB 空闲内存。

## 启动环境 {#start}

```bash
git clone https://github.com/openlinkos/beacon.git
cd beacon/deploy/try
sh up.sh
```

Windows 上请在 Git Bash 里运行。可以重复执行。完成后会打印：

```text
Beacon's try environment is up (…s):
  http://localhost:17001          the console (/workspace/), REST API (/api/v1) and MCP (/mcp)
  http://localhost:18080          the demo service this environment watches

Make the first account (an owner): open this one-time link within 30 minutes:
  http://localhost:17001/workspace/setup?code=…
```

启动失败时，查看 `docker compose logs beacon` 和[常见问题](../self-hosting/troubleshooting.md)。

## 建立账号 {#account}

打开链接，填写用户名、显示名和密码。这个账号是所有者。链接只能用一次，用 `docker compose exec beacon beacon setup` 可以重新生成。

## 添加监控项 {#monitor}

在**监控 › 监控项**里点**添加监控项**，填写名称和你的网站地址，保存。检测在容器里进行，地址里的 `localhost` 不是这台电脑。

## 接收告警 {#notify}

1. 在**监控 › 通知渠道**里点**添加渠道**，选一种你有的，例如 Telegram、Slack、邮件或 Webhook。
2. 填写后勾选**新监控项默认使用**，点**发送测试**，收到消息后保存。

消息里的链接以 `http://localhost:17001` 开头，只能在这台电脑上打开。

## 停掉演示服务 {#break}

```bash
docker compose exec demo stop-web
```

监控项 `demo-web` 每 20 秒检测一次，连续两次失败算故障。大约一分钟内，控制台的**告警**里会出现 **demo-web 故障**，通知渠道也会收到消息。

## 修复 {#repair}

1. 在**堡垒机 › 机器**里点 `demo` 这一行的**连接**。
2. 执行 `start-web`。
3. 下一次检测成功后，告警恢复。这次会话在**会话**里，可以回放。

## 保存密码 {#vault}

在**密码库 › 条目**里点**新建条目**，填写名称、用户名和密码，再点**新增**。

## 授权 Agent {#connect}

1. 把 Beacon 加进 Claude Code：

   ```bash
   claude mcp add --transport http --scope user beacon http://localhost:17001/mcp
   ```

2. 在 Claude Code 里输入 `/mcp`，选择 `beacon`，在浏览器里登录。
3. 在授权页选择**操作员**、**全部机器，包括以后添加的**和 **30 天**，再点**允许**。

再执行一次 `stop-web`，然后对 Claude Code 说：

```text
demo-web 出故障了。用 Beacon 查明原因并修复，重新检测，然后在告警上留一条备注。
```

Agent 的备注在告警里，它的会话在**会话**里。

## 清理 {#clean}

```bash
docker compose down -v
```

这会删除容器、卷和网络。`deploy/try/secrets/` 会留下，不需要时自己删除。

## 下一步 {#next}

- [装在服务器上](../self-hosting/install.md)
- [监控服务](monitoring.md)
- [管理机器](machines.md)
- [密码库](vault.md)
- [授权 Agent 处理告警](on-call.md)
