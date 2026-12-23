---
sourceHash: sha256-093ad1af
---

# 装在服务器上

从一台空的 Linux 机器开始，装好中心、一个拨测节点和一台机器，再做一次演练。只想试用，见[在本机试一试](../guide/quickstart.md)。

中心上的命令在 `/opt/beacon` 下执行。当前用户没有权限访问 Docker 套接字时，在 `docker` 前加 `sudo`。工作站上的命令用自己的用户执行。

## 0. 需要准备什么 {#0-what-you-need}

- **中心**，运行 Beacon 的机器：Linux，2 核 CPU、4 GB 内存、40 GB 磁盘；装好 [Docker Engine](https://docs.docker.com/engine/install/) 和 Docker Compose v2，以及 OpenSSH 客户端（`ssh-keygen`）。
- **两个域名**，都解析到中心：
  - `status.example.com`，给人和 Agent 用：控制台、状态页、API、MCP，以及 17002 端口上的 SSH 服务。
  - `metrics.example.com`，给机器用：拨测节点上报数据的网关。
- **开放的端口**：80 和 443 要能从公网访问；17002 要能从成员和 Agent 所在的地方访问。
- **一个邮箱地址**，用于接收 Let's Encrypt 的证书通知。必须是真实地址，安装脚本不接受 `example.com` 的邮箱。
- **一台拨测节点**：带 systemd 的 Linux，x86_64 或 arm64，有 64 MB 空闲内存。最好是用户所在地区的 VPS。
- **一台要登录的机器**：中心能连到它的 SSH 端口。可以和拨测节点用同一台。
- **一个 Agent**：装在有浏览器的工作站上，登录时要用浏览器（[第 4 步](#4-the-first-agent)）。要让 Agent 收到告警通知，还要准备一个中心能访问的接收程序，并且 Agent 的命令行程序能以接收程序的 Linux 用户运行。装在中心上的示例使用 `curl`、`jq`、`sha256sum` 和 `openssl`。
- **一个接收测试告警的地方**，之后添加为[通知渠道](../guide/monitoring.md#channels)：Slack 传入 Webhook、Telegram 机器人，或能把带签名的 JSON Webhook 转发到测试群的程序。使用飞书或 Lark 应用时，要提前把机器人加进群，并让应用的版本和回调订阅通过审批。

## 1. 安装中心 {#1-install-the-centre}

**取得参考部署**，看一下它指定的版本：

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
grep BEACON_VERSION .env.example
```

初次安装请保留 `BEACON_VERSION` 指定的版本，它与随附的规则、监控项和拨测节点安装脚本配套。之后更换版本见[升级](upgrade.md)。

**运行安装脚本：**

```bash
sudo ./install.sh
```

脚本会询问两个域名和邮箱地址。要无人值守地安装，就用环境变量给出：`sudo env STATUS_HOST=… METRICS_HOST=… ACME_EMAIL=… ./install.sh`。

脚本把 `.env.example` 复制为 `.env`，启动 Beacon、VictoriaMetrics、vmalert 和 Caddy，导入初始目录和监控项，等四个容器都健康后结束。通常需要 1 到 2 分钟。成功时最后输出下面的内容和后续步骤：

```
Validating with the images of v0.3.0-rc.64 …
Waiting for Beacon …
Waiting for all containers to be healthy …

Beacon is up (69s).
  https://status.example.com          the console (/workspace/), REST API (/api/v1), MCP (/mcp) and status pages
  https://metrics.example.com         the gateway for machines
  status.example.com:17002            the SSH channel
```

**检查两个域名**，从任何地方执行：

```bash
curl https://status.example.com/healthz          # ok
curl https://metrics.example.com/api/v1/targets  # {"code":"auth.required",…}：没带令牌就被拒绝，这是对的
```

然后在浏览器里打开 `https://status.example.com/`，应该看到示例状态页。第一个拨测节点（[第 2 步](#2-the-first-probe)）上报之前，它显示**暂无数据**。

此时还没有通知渠道，告警只记录在控制台、API 和 MCP 里。

如果结果不一样：

- **输出 `install.sh: …` 后停下**：提示会写明缺了什么（root 权限、Docker、Compose v2、真实的邮箱、两个不同的域名），或者哪个文件没通过校验，并给出查看原因的命令。
- **`curl` 报 TLS 错误**：启动后第一张证书最多要等一分钟。如果还是失败，检查两个域名是否都解析到中心、80 和 443 端口是否开放。`docker compose logs caddy` 能看到 Let's Encrypt 的回复。

部署里每个文件放在哪里，见 [deploy/README.md](https://github.com/openlinkos/beacon/blob/main/deploy/README.md)。

## 2. 第一个拨测节点 {#2-the-first-probe}

有拨测节点上报之后才开始检测。第一个拨测节点装在用户所在的地方。Beacon 也能从中心自己检测，参考部署默认关闭（[Beacon 自身的拨测节点](probes.md#beacons-own-location)）。

**登记拨测节点**。初始目录里已有一个拨测节点 `edge-1`。在中心上登记它，把只显示一次的令牌保存到权限受限的临时文件：

```bash
edge_1_token=$(mktemp)
docker exec beacon beacon enroll probe edge-1 > "$edge_1_token"
```

应该看到 `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`。`$edge_1_token` 指向的临时文件里是一行以 `lbt_` 开头的令牌。

**安装拨测程序**。通过 SSH 把 `/opt/beacon/probe/` 目录和 `$edge_1_token` 指向的文件复制到拨测节点上只有你能访问的目录，令牌文件保存为 `edge-1.token`。在该目录下以 root 执行：

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

成功时最后输出：

```
edge-1: beacon-probe beacon …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

确认首次推送成功后，删除中心上的临时文件和拨测节点上的副本。拨测程序使用已安装在 `/etc/beacon-probe/token` 的令牌。

要添加更多拨测节点，先放进目录，再登记、安装拨测程序（[拨测节点](probes.md)）。Beacon 自身的拨测节点是一项设置，不在文件里，导入文件不会改动它。

**检查数据**。创建账号以后（[第 4 步](#4-the-first-agent)），控制台的**监控项**页显示每个监控项的状态和每个拨测节点最近的结果。也可以在工作站上执行 `ssh -N -L 8428:127.0.0.1:8428 centre`，再打开 VictoriaMetrics 的界面 `http://127.0.0.1:8428/vmui`：`probe_success` 每个拨测节点、每个监控项各有一条序列，成功为 1。

## 3. 第一台机器 {#3-the-first-machine}

**添加机器**。在中心上执行：

```bash
docker exec beacon beacon machine add edge-1 edge-1.example.net -note "the first probe machine"
```

Beacon 会连接这台机器一次，固定它的主机密钥，以后机器出示别的密钥时拒绝连接。然后打印机器上要做的配置：

```
added edge-1 at edge-1.example.net:22 as beacon; its host key is SHA256:…
On the machine, as root, if not done yet (Beacon's certificates are trusted for beacon alone):
  echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub
  printf 'Match User beacon\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n' > /etc/ssh/sshd_config.d/beacon.conf
  id beacon >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' beacon
  sshd -t && systemctl reload ssh
(see docs/guide/machines.md for sudo and for PerSourcePenaltyExemptList)
```

**在机器上以 root 身份**执行打印出来的前三行命令。它们让机器信任签发短期证书的 CA，并创建证书里指定的账号。确认 `sshd_config` 包含 `/etc/ssh/sshd_config.d/*.conf`，再运行 `sshd -t`。验证通过后，在 Debian 或 Ubuntu 上重新加载 `ssh`，RHEL 等发行版则重新加载 `sshd`。

如果 `machine add` 报 `the machine cannot be reached`，说明中心连不上这台机器的 SSH 端口，要在机器的防火墙里放行。机器在 NAT 后面时，改用 [NAT 后面的机器](../guide/machines.md#machines-behind-nat)里的做法。

还要做两项配置：

- **限制 `beacon` 账号的权限**。登录后能做什么，由这个账号在机器上的权限决定。只给它工作所需的权限，比如在 `/etc/sudoers.d/beacon` 里写：`beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart beacon-probe, /usr/bin/journalctl`。
- **让中心的地址免受 OpenSSH 的连接失败惩罚**，前提是机器支持 `PerSourcePenaltyExemptList`（9.8 引入）。在 `beacon.conf` 中添加 `PerSourcePenaltyExemptList 203.0.113.7`，把示例地址换成中心的来源地址，再验证配置并重新加载 sshd。

其余内容见[管理机器](../guide/machines.md)。

## 4. 第一个账号 {#4-the-first-agent}

在中心运行 `docker exec beacon beacon setup`，在工作站上打开它打印的一次性链接，创建所有者账号。中心已有所有者时，打开 `https://status.example.com/workspace`，用该账号登录。

### 选择对用户公开的服务 {#choose-what-users-see}

1. 在**监控项**中添加一个 HTTP 监控项。填写名字，以及拨测节点能访问的 HTTP 或 HTTPS 地址，从所有拨测节点检测，再保存。一个检测间隔之后，它的详情里会显示每个拨测节点的结果（[添加监控项](../guide/monitoring.md#add-an-http-monitor)）。
2. 在**状态页**中打开现有的 `status` 页面，点**添加监控项**加入刚添加的监控项，给组件写一个公开标题，如 `API`。核对将公开的事件进展和维护公告。
3. 点**发布**，然后在未登录的浏览器里打开 `https://status.example.com/status`，核对新组件。移除不需要的示例组件，至少保留一个组件，不要把 `drill` 加入页面。

需要单独的页面时，见[创建公开状态页](../guide/status-pages.md#create-a-public-page)。

### 连接第一台机器 {#connect-yourself-and-the-agent}

**从 Beacon 检查机器 SSH。** 打开**机器**，选中 `edge-1`，点**检测 SSH**（[检查机器 SSH](../guide/machines.md#check-machine-ssh)）。显示**机器 SSH 已就绪**，说明固定的主机密钥匹配，机器也接受了 Beacon 的证书。

**用自己的 SSH 连接。** 按[以自己的身份连接](../guide/machines.md#connect-as-yourself)登记个人公钥，再到 `edge-1` 执行 `hostname`。在**会话**中回放，确认操作人是你的用户名。

**接入 Agent 的 MCP 客户端。** 使用 Codex 时，在工作站按 [Codex 的 MCP 登录流程](../integrations/codex.md)操作。使用 Claude Code 时，在工作站上添加 Beacon，通过浏览器登录：

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
claude mcp login beacon
```

也可以在 Claude Code 里通过 `/mcp` 选择 `beacon` 完成登录。然后检查：

1. **在 Beacon 的授权页**选择**普通用户**角色，并选定 `edge-1`。
2. **请 Agent** 调用 Beacon 的 `whoami`，然后通过 `run_command` 在 `edge-1` 上执行 `hostname`。
3. **打开回放**：在**会话**中打开，确认操作人显示为 `人 / Agent`。

MCP 客户端不用登记 SSH 密钥。要让 Agent 直接使用 `ssh` 和 `scp`，请[登记独立的 Agent 密钥](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)。

- 角色和邀请，见[邀请成员](../guide/people.md)。
- Codex、其他客户端和用令牌在后台运行的 Agent，见[接入](../integrations/index.md)。

## 5. 第一次演练 {#5-the-first-drill}

用按本页新装的实例，或一个独立的测试实例。

1. **添加测试渠道。** 在控制台打开**监控 › 通知渠道**，添加 Slack、Telegram、转发到测试群的带签名 JSON Webhook，或 [Beacon 支持的其他种类](../guide/monitoring.md#channels)。
2. **勾选“新监控项默认使用”。** `drill` 监控项没有指定渠道，告警会发往默认渠道。
3. **测试渠道。** 点**发送测试**，确认收到消息。

使用[飞书或 Lark 应用](../integrations/feishu.md)时，在**监控 › 通知渠道**（或 `PATCH /api/v1/settings/alerting`）里配置它和测试群，再到**监控 › 通知规则**的**严重告警发往**里选**飞书应用**（`escalation.critical.channel: app`）。确保测试者能访问 `public_url`。

### 让 Agent 处理演练告警 {#prepare-a-first-wake-on-the-centre}

[安装与中心匹配的 `beacon-oncall` 版本](../integrations/headless.md#install-the-matching-linux-release)。以下示例使用私有 Docker 网桥和 Claude Code。也可以[使用自己的接收程序或 Agent](../guide/on-call.md#wake-an-agent)。

**准备账号和凭据。** 把 `alice` 换成第 4 步创建的 Beacon 用户名。`-machines edge-1` 只允许 Agent 访问测试机器 `edge-1`。接收程序和 Agent 的命令行程序以独立的 Linux 用户 `beacon-oncall` 运行。

```sh
(
  set -eu
  umask 077
  id beacon-oncall >/dev/null 2>&1 || sudo useradd --system --user-group --home-dir /var/lib/beacon-oncall --create-home --shell /usr/sbin/nologin beacon-oncall
  sudo install -d -m 0750 -o beacon-oncall -g beacon-oncall /var/lib/beacon-oncall/logs
  sudo install -d -m 0750 -o root -g beacon-oncall /etc/beacon-oncall
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  openssl rand -hex 32 > "$work/hook-secret"
  docker exec beacon beacon agent add reference-drill -owner alice -preset oncall -machines edge-1 -expires 1h > "$work/beacon-token"
  docker exec beacon beacon token create reference-drill-reporter -scopes alerts:report -expires 1h > "$work/run-report-token"
  sudo install -m 0640 -o root -g beacon-oncall "$work/hook-secret" "$work/beacon-token" "$work/run-report-token" /etc/beacon-oncall/
)
```

**登录模型提供方。** 以上面创建的 Linux 用户登录 Claude Code 或 Codex，步骤见[以接收程序的用户登录](../integrations/headless.md#sign-in-as-the-receiver-user)。

**检查凭据。** 需要带 `beacon-oncall check` 的匹配版本（rc.44 或更新版本）。地址填 Beacon 的 `public_url`，上报方名称填自愈规则的 `reporter` 中 `token:` 后面的部分。以运行接收程序的 Linux 用户执行：

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token
```

命令会确认 Agent 属于指定的人、有演练所需的作用域，并且只能访问已登记的测试机器。上报方必须是独立的令牌，只有 `alerts:report` 一个作用域。SSH 服务没有开启或机器离线时，命令也会指出。

**添加自愈规则。** 按[私有网桥地址和防火墙步骤](../guide/on-call.md#a-private-receiver-on-the-centre)设置 `beacon_gateway`，并在示例中使用打印出的 URL。可以在**监控 › 故障自愈**里添加，类型选 **HTTP 回调**；也可以像这里一样，用一个短期的设置令牌通过 `PUT /api/v1/settings` 添加（字段 `agents`，密钥放在 `agent_secrets`）。保存后立即生效。

```sh
(
  set -eu
  admin=$(docker exec beacon beacon token create reference-drill-settings -scopes accounts:write,config:write -expires 1h)
  secret=$(sudo cat /etc/beacon-oncall/hook-secret)
  current=$(curl -fsS -H "Authorization: Bearer $admin" https://status.example.com/api/v1/settings)
  jq -nc --argjson cur "$current" --arg secret "$secret" --arg url http://172.30.17.1:17007/beacon '
    {if_version: $cur.version,
     settings: ($cur.settings | .agents += [{name: "reference-drill", kind: "webhook", url: $url,
       severities: ["critical"], service: "^drill$", reporter: "token:reference-drill-reporter"}]),
     secrets: {agent_secrets: {"reference-drill": {secret: $secret}}}}' |
    curl -fsS -X PUT -H "Authorization: Bearer $admin" -H 'Content-Type: application/json' --data @- \
      https://status.example.com/api/v1/settings >/dev/null
  docker exec beacon beacon token revoke reference-drill-settings
)
```

如果改过 `compose.yaml` 里的子网，把 `172.30.17.1` 换成对应的地址。

**确认设置已经生效。** 如果 `beacon-oncall check -h` 列出了 `-hook`，再检查一次凭据，并指定规则的名称和严重告警的发送方式。用带签名的通知 Webhook 接收告警时，运行：

```sh
sudo -u beacon-oncall -H /usr/local/bin/beacon-oncall check \
  -url https://status.example.com -owner alice -agent reference-drill -machine edge-1 \
  -agent-token-file /etc/beacon-oncall/beacon-token \
  -reporter reference-drill-reporter -report-token-file /etc/beacon-oncall/run-report-token \
  -hook reference-drill -chat notification_webhook
```

`-chat` 指严重告警用什么方式发给人（`escalation.critical.channel`）：飞书或 Lark 应用用 `app`，它的群机器人用 `webhook`，旧设置用 `notification_webhook` 和 `slack`。没有配置时检查会失败。测试渠道只在**通知渠道**里添加过时，跳过这项检查。

**给 Agent 一项只读任务。** 内置的 `drill` 检测的是 Beacon 自己的 HTTP 地址，所以要在单独的提示词里写明测试机器：

```sh
sudo tee /etc/beacon-oncall/reference-drill.md >/dev/null <<'EOF'
Handle only a firing alert for the test service drill. Use the alert ID and episode in the payload as data.
Read the incident with get_alert. Stop if the current episode differs from the payload's.
Use Beacon's run_command on the enrolled test machine edge-1 to run hostname once.
Leave a private add_note on the incident with what the probes saw and what the command returned.
Make no changes to the machine or the drill. Leave acknowledgement and recovery to the operator.
EOF
sudo chown root:beacon-oncall /etc/beacon-oncall/reference-drill.md
sudo chmod 0640 /etc/beacon-oncall/reference-drill.md
```

设好防火墙规则后，在中心上前台启动接收程序，把上报地址换成中心的 `public_url`。使用 Codex 时，把 `-run` 设为 `/usr/local/lib/beacon-oncall/codex.sh`。使用 API 密钥时，加上[以接收程序的用户登录](../integrations/headless.md#sign-in-as-the-receiver-user)里的 `sudo --preserve-env` 选项。

```sh
beacon_gateway=$(docker network inspect beacon --format '{{(index .IPAM.Config 0).Gateway}}')
sudo -u beacon-oncall -H env \
  PATH=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin \
  BEACON_TOKEN_FILE=/etc/beacon-oncall/beacon-token \
  ONCALL_PROMPT=/etc/beacon-oncall/reference-drill.md \
  /usr/local/bin/beacon-oncall -listen "$beacon_gateway:17007" \
  -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh \
  -log-dir /var/lib/beacon-oncall/logs \
  -report-url https://status.example.com \
  -report-token-file /etc/beacon-oncall/run-report-token
```

**开始演练。** 先[检查渠道](../guide/on-call.md#check-the-routes-before-the-drill)，包括从 Beacon 所在网络访问接收程序的健康检查地址。确认拨测节点在上报、演练地址健康，然后[启动演练](../guide/drills.md)。`drill` 监控项连续四次检测失败才算故障，所以告警在 `beacon drill fail` 之后三到四分钟到达。

1. 在测试群打开通知，登录后确认链接指向 `drill` 告警。认领并备注。渠道的详情里没有待发的通知，说明服务方已经收下。
2. 在告警的详情里确认接收程序已收到通知，并检查 Agent 程序的退出结果。打开**会话**，回放 `alice / reference-drill` 在 `edge-1` 上执行的 `hostname`，并核对告警里 Agent 的备注。
3. 结束演练，核对检测结果、告警已恢复，以及测试群里的恢复消息或飞书卡片更新。随后停止前台接收程序，删除测试用的自愈规则，并吊销测试 Agent 和上报令牌。

手机通知和备用通知另行验收（[故障演练](../guide/drills.md#verify-phone-delivery-and-handover)）。

## 不用 Docker {#without-docker}

官方支持的方式是上面的参考部署。不用 Docker 时，要自己运行 VictoriaMetrics、Beacon 和规则引擎。

发布版附带 Linux 和 macOS（x86_64 和 arm64）上的 `beacon`、`beacon-probe` 和 `beacon-oncall`，[浏览器扩展](../guide/vault.md#browser-install)的 zip，以及由发布流程签名的 `SHA256SUMS`（`cosign verify-blob --bundle SHA256SUMS.sigstore.json`）。macOS 上的程序没有经过公证：用浏览器下载的，要先执行 `xattr -d com.apple.quarantine beacon` 才能运行（用 `curl` 下载的不需要）。在其他系统上，用 Go 和 Node.js 从代码仓库构建：先 `sh scripts/build-workspace.sh`，再 `go build ./cmd/beacon ./cmd/beacon-probe`（[CONTRIBUTING.md](https://github.com/openlinkos/beacon/blob/main/CONTRIBUTING.md#build-and-test)）。

1. **运行 VictoriaMetrics。** 从[它的发布页](https://github.com/VictoriaMetrics/VictoriaMetrics/releases)下载适合你系统的 `victoria-metrics`，版本取 `deploy/compose.yaml` 里写的那个，并用发布里的 `_checksums.txt` 核对。规则引擎从同一发布的 `vmutils` 里取。

   ```bash
   victoria-metrics-prod -httpListenAddr=127.0.0.1:8428 -storageDataPath=./vm-data -retentionPeriod=400d
   ```

2. **启动 Beacon。** 这些变量只在第一次启动、数据库为空时作为初始值，之后在控制台里修改（[配置](configuration.md)）。不设 `BEACON_LANGUAGE` 和 `BEACON_TIMEZONE` 时，使用第一个所有者创建账号（第 3 步）时浏览器的语言和时区。

   ```bash
   export BEACON_DATA_DIR="$PWD/beacon-data"
   BEACON_PUBLIC_URL=http://localhost:17001 BEACON_SSH_PUBLIC_ADDRESS=localhost:17002 \
   BEACON_VM_URL=http://127.0.0.1:8428 \
     beacon serve -listen 127.0.0.1:17001 -gateway-listen 127.0.0.1:17006 -ssh-listen :17002
   ```

   其他 `beacon` 命令通过 `BEACON_DATA_DIR` 找到正在运行的服务，所以在每个要用它们的终端里都要导出这个变量。

3. **创建所有者。** 运行 `beacon setup`，打开它打印的一次性链接，设置用户名和密码。
4. **启动规则引擎**，用 `deploy/rules` 里的规则和它的令牌。没有它，Beacon 的日志每分钟都会出现 `bridge not ready`，拨测节点停止上报时也不会告警。

   ```bash
   beacon config rules-token > rules-token && chmod 600 rules-token
   vmalert-prod -httpListenAddr=127.0.0.1:8880 -rule='deploy/rules/*.yml' \
     -datasource.url=http://127.0.0.1:8428 -remoteWrite.url=http://127.0.0.1:8428 -remoteRead.url=http://127.0.0.1:8428 \
     -notifier.url=http://127.0.0.1:17006 -notifier.bearerTokenFile=rules-token \
     -evaluationInterval=30s -rule.resendDelay=30s -disableAlertgroupLabel -external.url=http://localhost:17001
   ```

5. **增加拨测节点**（可选）：
   - 在控制台打开**监控 › 拨测节点**，选**添加节点**，再在它的表单里选**签发令牌**；
   - 在拨测节点上把令牌存进文件，用下面的命令启动拨测程序。`beacon serve` 要用 `-gateway-listen :17006` 启动，拨测节点才能连上。

   第一批结果到达时，拨测程序的日志里有 `the gateway accepted the results`。

   ```bash
   beacon-probe agent -gateway http://centre.example.com:17006 -token-file probe.token -state ./probe-state
   ```

之后从[第 4 步](#4-the-first-agent)接着做。

## 接下来 {#what-next}

- [使用 Beacon](../guide/using-beacon.md)
- [升级](upgrade.md)
- [备份恢复](backup.md)
- [安全模型](security.md)
- [常见问题](troubleshooting.md)
