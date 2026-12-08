---
sourceHash: sha256-b1e2c075
---
# 在本机试一试

十分钟，一台机器：你把一个服务弄坏，看着 Agent 经 Beacon 把它修好。事先什么都不用配。

你在 Docker 里把 Beacon 连同一个检测点和一台演示机器跑起来，建好自己的账号，接上 Claude Code，再把演示服务弄坏。然后 Agent 读告警的证据，经 Beacon 的 SSH 通道修好服务，复测确认，留下备注。它跑过的每条命令都有记录，可以回放。

试用环境在仓库的 [`deploy/try`](https://github.com/openlinkos/beacon/tree/main/deploy/try)。所有东西都在 `http://localhost:17001`，明文 http，不需要域名，也不需要证书。

**你需要：**

- 装了 Docker 和 Compose v2。
- `ssh-keygen`（OpenSSH 客户端）。
- 大约 2 GB 空余内存。

别的都不用：没有域名，没有证书，没有云账号。Beacon 不调用任何模型。

> [!TIP]
> **交给你的 Agent。** 把下面这段贴进 Claude Code，让它替你做：
>
> ```text
> Read https://beacon.openlinkos.com/guide/quickstart.md and set up a Beacon trial on this machine. Start at "Start the environment" and run every command as written; stop after "Ask what is alerting" and report the summary and the console address. Leave "Make your account" to me.
> ```

## 启动环境 {#start}

```bash
git clone https://github.com/openlinkos/beacon.git
cd beacon/deploy/try
sh up.sh
```

Windows 上请在 Git Bash 里运行。重复执行是安全的。`up.sh` 会：

- 生成演示机器的一次性主机密钥；
- 启动五个容器：Beacon、VictoriaMetrics、vmalert、检测点 `edge-1` 和演示机器；
- 从 Beacon 的数据库导出其他容器需要的东西，它们是 Beacon 首次启动时生成的：规则引擎的令牌和 SSH CA 的公钥；
- 导入初始检测点和监控，登记检测点，固定演示机器的主机密钥；
- 打印建立第一个账号的链接。

一两分钟的拉取和启动之后，你会看到：

```text
Beacon's try environment is up (…s):
  http://localhost:17001          the console (/workspace/), REST API (/api/v1) and MCP (/mcp)
  http://localhost:18080          the demo service this environment watches

Make the first account (an owner): open this one-time link within 30 minutes:
  http://localhost:17001/workspace/setup?code=…
```

出了问题，`docker compose logs beacon` 会说原因。[常见问题](../self-hosting/troubleshooting.md)里有各种常见情形。

## 建立账号 {#account}

打开那个链接，选一个用户名、显示名和密码。这个账号就是所有者。你已经登录进 `http://localhost:17001/workspace` 的控制台，总览、告警、机器、会话都在这里。

链接只生效一次。过期了，就用 `docker compose exec beacon beacon setup` 打印一个新的。

## 接上 Claude Code {#connect}

1. **把 Beacon 加进 Claude Code。**

   ```bash
   claude mcp add --transport http --scope user beacon http://localhost:17001/mcp
   ```

2. **登录。** 在 Claude Code 里输入 `/mcp`，选择 `beacon`。浏览器会打开 Beacon 的授权页：**Claude Code wants to use Beacon as you**。你已经登录了。
3. **允许它作为你的一个 Agent。** 用它建议的名字、operator 预设、所有机器、30 天，点 Allow。

回到 Claude Code，`beacon` 显示已连接。

localhost 上的明文 http 在这里没有问题。控制台的 cookie 是 `Secure` 的，浏览器允许 localhost 使用。Claude Code 也接受 localhost 上的令牌端点。

## 问它现在有什么在告警 {#ask}

在 Claude Code 里：

```text
Beacon 现在有什么在告警？
```

Agent 会调用 `list_monitors`，用它返回的结果回答。没有 firing 的告警：演示服务正常，检测点都在汇报。

这就是 Agent 平时的视角。凌晨三点问同一句话，答案就是你马上要制造的那条告警。

## 弄坏演示服务 {#break}

```bash
docker compose exec demo stop-web
```

你会看到 `the demo web server is stopped`。检测点每 20 秒检查一次 `demo-web` 监控。连续两次失败后，也就是停止服务后大约一分钟内，Beacon 判定它宕机。随后告警组出现，标题是 **demo-web is down**。

试用环境没有配置聊天，所以没有人被通知。告警在 Beacon 里，Agent 正是去那里看的。

在 Claude Code 里对 Agent 说：

```text
demo-web 宕了。用 Beacon：取证据，通过 SSH 通道在机器上修复服务，用 probe_now 验证，然后在告警上留一条备注。
```

你会看到 Agent 走完 Beacon 存在的那个闭环：

1. `get_alert` 返回告警和检测点的结果：位置 `edge-1` 和 `beacon`（Beacon 自身）、原因 `connect`、连接被拒。Agent 先留下第一条备注。
2. 在机器 `demo` 上 `run_command`，发现网页服务停了，用 `start-web` 把它拉起来。这次连接用的是一张五分钟有效的证书，Agent 从头到尾不持有密钥。
3. `probe_now` 让各检测点立刻复测目标。结果是成功。
4. `add_note` 留下哪里坏了、Agent 做了什么，以及没有人需要接着处理。

## 看它恢复，回放 Agent 做过的事 {#replay}

打开 `http://localhost:17001/workspace` 的控制台。第 2 步起你就已经登录了。

- **Alerts** → *demo-web is down* 告警组：修复后片刻就恢复了。时间线上是 Agent 留下的备注。
- **Sessions** → `demo` 上的会话：回放一条一条命令地展示整个过程。

![修复后的告警组：带 Agent 备注的时间线、恢复的检测、动过这台机器的会话](/media/console-alert-light.png)

![会话回放：Agent 跑了什么、返回了什么](/media/console-replay-light.png)

一段这样的修复录像在 `/media/agent-repairs-demo-web.cast`。它是 Agent 会话的 asciicast，控制台的回放逐条播放的正是这种录像。

## 清理 {#clean}

```bash
docker compose down -v
```

容器、卷（Beacon 的数据库、指标、录像）和网络都会删掉。演示机器的一次性主机密钥和导出的令牌留在 `deploy/try/secrets/` 里，想删就删。

## 检查一下 {#check}

- 建账号的链接打开的是 **Set Beacon up**。控制台总览显示两个检测点在汇报：`edge-1`，以及 Beacon 从自身检查用的 `beacon`。
- Claude Code 的 `/mcp` 里 `beacon` 是已连接。Agent 用 Beacon 自己的摘要回答了告警问题。
- `stop-web` 之后大约一分钟内出现告警。Agent 修复后，告警组经检测点确认恢复。

## 下一步 {#next}

- [装在服务器上](../self-hosting/install.md)：把 Beacon 装上服务器，配上 TLS 和真正的检测点。
- [让 Agent 值班](on-call.md)：让告警自动唤醒 Agent。
- [给 Agent 一台机器](machines.md)：看 Agent 在机器上能做与不能做什么。
- [接入](../integrations/index.md)：更多客户端，比如 Codex、Cursor、无头 Agent。
