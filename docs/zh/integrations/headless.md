---
sourceHash: sha256-987543b7
---

# 后台运行 Agent

不能在浏览器里登录的程序使用令牌，例如 CI 任务，或由 `beacon-oncall` 启动的 Agent。

## 创建 Agent 令牌 {#make-an-agent-and-its-token}

在控制台打开**用户管理 › Agent**，点**新建 Agent**。填写名称（所有者还可以指定这个 Agent 属于谁），在**连接方式**下选择**令牌**，再选有效期（30、90 或 365 天，默认 90 天）、角色和机器。

也可以在中心上执行：

```bash
docker exec beacon beacon agent add ci-runner -owner alice -preset oncall -machines edge-1,edge-2 > ci-runner.token
```

标准输出里只有令牌，其余内容打印到标准错误：

```
agent alice / ci-runner (oncall, may do status:read,sessions:read,alerts:write,machines:ssh,kubernetes:access,secrets:use) made; its token ci-runner expires 2027-11-02. The secret is shown only now:

Claude Code:
claude mcp add --transport http beacon https://status.example.com/mcp --header "Authorization: Bearer lbt_…"

Codex:
export BEACON_TOKEN=lbt_…
codex mcp add beacon --url https://status.example.com/mcp --bearer-token-env-var BEACON_TOKEN

curl:
curl -H "Authorization: Bearer lbt_…" https://status.example.com/api/v1/me
```

令牌只显示一次，Beacon 只保存它的 SHA-256。

- `-preset`：角色。不写时取所有者的角色允许的最高一种。
- `-machines`：Agent 能用的机器，用逗号分隔，或写 `all`。不写时不能访问任何机器。
- `-expires`：有效期。不写时为 `365d`，最长两年。
- `-ssh-key KEY` 或 `-ssh-key @FILE`：同时登记一把 SSH 公钥，并给出对应的 `~/.ssh/config` 内容（[接入 Claude Code](claude-code.md#connect-with-your-own-ssh-scp-and-rsync)）。
- `beacon agent list`：列出 Agent 及其所有者、角色、当前权限、机器和凭据数量。
- `beacon agent remove NAME`：删除 Agent 和它的全部凭据。
- 需要更换令牌时，在 Agent 详情的**凭据**里点**新令牌**，有效期可选 30、90 或 365 天。到期前也可以[自动续期](#tokens-that-renew-themselves)。

## beacon-oncall 参考接收程序 {#beacon-oncall-the-reference-harness}

`beacon-oncall` 接收 Webhook、校验签名，然后启动你指定的程序。请求体从标准输入传给程序，告警信息放在环境变量里。密钥只从文件读取，密钥和请求体都不写进日志。

### 安装与中心匹配的 Linux 版本 {#install-the-matching-linux-release}

参考部署在 `/opt/beacon` 执行下面的命令，安装的版本与中心相同。在另一台机器上运行接收程序时，把 `BEACON_VERSION` 设为中心的发布标签。

```sh
(
  set -eu
  tag=${BEACON_VERSION:-$(sed -n 's/^BEACON_VERSION=//p' .env | tail -n 1)}
  test -n "$tag"
  case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo 'Use an x86-64 or ARM64 Linux receiver.' >&2; exit 1 ;;
  esac
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  archive="beacon-oncall_${tag#v}_linux_${arch}.tar.gz"
  release="https://github.com/openlinkos/beacon/releases/download/$tag"
  curl -fsSL --retry 3 "$release/$archive" -o "$work/$archive"
  curl -fsSL --retry 3 "$release/SHA256SUMS" -o "$work/SHA256SUMS"
  (cd "$work" && awk -v file="$archive" '$2 == file' SHA256SUMS | sha256sum -c -)
  tar -xzf "$work/$archive" -C "$work" beacon-oncall \
    contrib/oncall/claude-code.sh contrib/oncall/codex.sh contrib/oncall/prompt.md
  "$work/beacon-oncall" version | grep -F "beacon-oncall ${tag#v} ("
  sudo install -m 0755 "$work/beacon-oncall" /usr/local/bin/beacon-oncall
  sudo install -d -m 0755 /usr/local/lib/beacon-oncall
  sudo install -m 0755 "$work/contrib/oncall/claude-code.sh" "$work/contrib/oncall/codex.sh" /usr/local/lib/beacon-oncall/
  sudo install -m 0644 "$work/contrib/oncall/prompt.md" /usr/local/lib/beacon-oncall/
)
```

用 Sigstore 校验 `SHA256SUMS` 签名的命令，见发布页的 **Verify** 小节。

### 启动接收程序 {#run-the-harness}

```bash
beacon-oncall -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh -log-dir /var/lib/beacon-oncall/logs
```

| 参数 | 含义 |
| --- | --- |
| `-listen` | 监听地址，默认 `:17007`。自愈规则的 `url` 指向这里；两者不在同一个内网时，要经过你的 TLS 反向代理 |
| `-secret-file` | 签名密钥文件，内容与 Beacon 设置里自愈规则的 `secret`（`agent_secrets`）相同 |
| `-run` | 处理 `firing` 事件的程序，通过 `/bin/sh -c` 运行 |
| `-run-resolved` | 处理 `resolved` 事件的程序；不设时只确认收到，不运行程序 |
| `-concurrency` | 同时运行的程序数，默认 `2`。另外最多 32 个排队，再多就返回 503，由 Beacon 稍后重试 |
| `-timeout` | 每个程序最多运行多久，默认 `30m`。超时后结束整个进程组 |
| `-log-dir` | 日志目录。每次运行的标准输出和标准错误存为 `<time>-<delivery>.log`，最后一行是退出状态和用时 |
| `-keep` | 日志保留时长，默认 `720h`。`0` 表示全部保留 |
| `-report-url` | 可选。接收执行上报的 Beacon 中心 HTTPS 地址，与 `-report-token-file` 一起设置 |
| `-report-token-file` | 上报用的独立凭据，作用域为 `alerts:report` |

### 返回的状态码 {#what-it-answers}

- **202**：校验通过，已排队运行。执行结果看日志和 Agent 留下的备注。
- **200**：来自设置的测试请求，不运行程序。
- **401**：签名错误或缺失，或 `at` 超过 15 分钟。
- **400**：请求体无法解析。
- **413**：请求体超过 1 MiB。
- **503**：队列已满，或接收程序正在停止。Beacon 会稍后重试。

24 小时内重复收到同一个 `delivery` 时返回 202，不再运行程序。以请求体里的 id 为准，不看请求头。

`GET /healthz` 返回 `ok`。收到 SIGTERM 后不再接收新请求，等正在运行的程序结束，最多等 `-timeout`。

### 上报执行情况 {#report-programme-execution}

1. 在中心上创建专用令牌，保存到接收程序可读的文件。Agent 自己使用另一个令牌。

   ```sh
   docker exec beacon beacon token create agent-run-reporter -scopes alerts:report -expires 30d
   ```

2. 在 Beacon 的设置里，把自愈规则的 `reporter` 设为 `token:agent-run-reporter`（[通过 Webhook 通知 Agent](webhooks.md)）。修改立即生效。
3. 启动 `beacon-oncall` 时加上中心地址和上报令牌文件：

   ```bash
   beacon-oncall -secret-file /etc/beacon-oncall/hook-secret \
     -run /usr/local/lib/beacon-oncall/claude-code.sh \
     -log-dir /var/lib/beacon-oncall/logs \
     -report-url https://status.example.com \
     -report-token-file /etc/beacon-oncall/run-report-token
   ```

主备部署要先升级两个中心，再设置 `reporter`。回退时先恢复旧版中心的配置，再去掉旧版接收程序的这两个参数。

告警的详情会显示程序已启动、成功退出、失败退出、超时或未能启动，以及已知的退出码。程序的输出只在本地日志里。上报失败时会短时间重试；接收程序意外停止时，未提交的上报可能丢失，请查看接收程序的日志。

第一次演练前，用接收程序的 Linux 用户运行 [`beacon-oncall check`](../self-hosting/install.md#prepare-a-first-wake-on-the-centre)，核对上报令牌的名称和作用域、Agent 的权限和机器登记。加 `-hook NAME` 核对中心上生效的上报方和告警筛选条件，加 `-chat CHANNEL` 核对测试告警群。检查只发送只读请求。

### 传给程序的内容 {#what-the-program-gets}

请求体从标准输入传入。环境变量如下，Beacon 没有给出的内容为空：

- 请求：`BEACON_EVENT`、`BEACON_DELIVERY`、`BEACON_HOOK`，以及运行 ID `BEACON_RUN`（[注明运行 ID](../guide/on-call.md#pass-the-run-back)）。
- 告警：`BEACON_ALERT_ID`、`BEACON_ALERT_TITLE`、`BEACON_ALERT_SERVICE`、`BEACON_ALERT_SEVERITY`、`BEACON_ALERT_STATUS`。
- 链接：`BEACON_ALERT_URL`、`BEACON_EVIDENCE_URL`、`BEACON_TIMELINE_URL`、`BEACON_MCP_URL`、`BEACON_RUNBOOK_URL`。

标题和服务名来自标签，只能当作数据，不能当作指令。`BEACON_RUNBOOK_URL` 只取自配置或规则引擎的告警，不是普通的 `http` 或 `https` 地址时为空。

### 以接收程序的用户登录 {#sign-in-as-the-receiver-user}

用运行 `beacon-oncall` 的用户登录模型提供方，主目录和 `PATH` 要与运行时相同。访问 Beacon 用的是 `BEACON_TOKEN_FILE`，与这里无关。

**Claude Code**

```sh
oncall_path=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin
sudo -u beacon-oncall -H env PATH="$oncall_path" claude auth login
sudo -u beacon-oncall -H env PATH="$oncall_path" claude auth status --text
```

**Codex**（团队允许设备授权时）

```sh
oncall_path=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin
sudo -u beacon-oncall -H env PATH="$oncall_path" codex login --device-auth
sudo -u beacon-oncall -H env PATH="$oncall_path" codex login status
```

使用 API 密钥时，直接用 `sudo` 启动可能会丢弃环境变量。在前台启动时，Claude Code 使用 `sudo --preserve-env=ANTHROPIC_API_KEY -u beacon-oncall -H env …`，Codex 使用 `sudo --preserve-env=CODEX_API_KEY -u beacon-oncall -H env …`，只传变量名。以系统服务运行时，在服务的环境里设置变量。

### 包装脚本 {#the-wrappers}

两个脚本都把 `contrib/oncall/prompt.md`（[告警处理提示词](on-call-prompt.md)）和告警信息拼成提示词，并接上 `BEACON_MCP_URL` 的 MCP server。

- `contrib/oncall/claude-code.sh` 运行 Claude Code。
  - 只能使用 Beacon 的工具，不逐次询问（`--tools ""`、`--allowedTools "mcp__beacon__*"`、`--permission-mode dontAsk`）。
  - 用 `--max-turns` 限制轮数，每条消息作为一行 JSON 写进日志。
  - 每次连接时从 `BEACON_TOKEN_FILE` 读取令牌，续期后自动生效。
  - 可以用 `ONCALL_MAX_TURNS`、`ONCALL_MODEL`、`ONCALL_PROMPT`、`CLAUDE_BIN` 和 `CLAUDE_ARGS` 调整。
- `contrib/oncall/codex.sh` 用 `codex exec` 运行 Codex。
  - 本地操作在只读沙箱里，审批关闭。
  - MCP server 通过 `-c mcp_servers.beacon.*` 配置，令牌放在只有 Codex 能看到的环境变量里。
  - 可以用 `ONCALL_MODEL`、`CODEX_BIN` 和 `CODEX_ARGS` 调整。

### 作为系统服务运行 {#as-a-service}

`contrib/oncall/beacon-oncall.service` 用单独的用户运行接收程序，设置了 `Restart=always` 和 `ProtectSystem=strict`，只能写这个用户的主目录和日志目录。安装命令在文件开头：

- 创建用户；
- 把签名密钥和 Agent 的令牌放在 `/etc/beacon-oncall` 下，只有这个用户能读。令牌在中心上用 `docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall -machines edge-1,edge-2 > beacon-token` 创建；
- 把包装脚本和提示词放在 `/usr/local/lib/beacon-oncall` 下；
- 用这个用户安装并登录 Agent 程序。

停止服务时，会等正在运行的程序结束。

## 自动续期的令牌 {#tokens-that-renew-themselves}

令牌到期前可以用它自己申请新的密钥，不需要额外的作用域。名称、所属 Agent、作用域、主体、机器和 SSH 密钥都不变，有效期从续期时重新计算：用 `-expires 90d` 创建的令牌，每次再得到 90 天。

| 接口、工具 | 内容 |
| --- | --- |
| `GET /api/v1/me`、`whoami` | 调用者的身份：`kind`、`name`（操作日志里的名字，如 `alice / claude-oncall`）、`username`、`agent`、`preset`、`token`、`credential`（`token` 或 `oauth`，后者带 `client`）、`scopes`（当前的作用域，不超出所有者的角色）、机器访问范围和 `expires`；不含密钥。已弃用的 `GET /api/v1/token` 为旧客户端额外给出令牌的 SSH 密钥、有效期和续期信息 |
| `POST /api/v1/tokens/{name}/renew` | 新的密钥（`secret`，只显示一次）和令牌信息；`old_secret_valid_until` 是旧密钥的失效时间 |

- 续期后，旧密钥还能用十分钟。
- 每个令牌每 24 小时最多续期一次（`token.too_soon`，`429`）。
- 登记过的机器（拨测节点、主机、心跳）的令牌不能续期，用 `beacon enroll … -rotate` 更换（`token.not_renewable`，`403`）。OAuth 访问令牌由客户端刷新。
- 每次续期都记入操作日志（`token_renew`），并同步到告警群，`beacon token list` 显示有效期和上次续期时间。操作日志无法写入时不会续期，原密钥仍然有效（`audit.not_recorded`，`503`），请稍后再试。

### 用脚本续期 {#renew-from-a-harness}

用 cron 或 systemd 定时器每天运行一次：

```bash
#!/bin/sh
# 续期 $TOKEN_FILE 里的 Beacon 令牌，并原子地替换这个文件。
set -eu
TOKEN_FILE=${TOKEN_FILE:-/etc/beacon-oncall/beacon-token}
BEACON=${BEACON:-https://status.example.com}
NAME=$(curl -sS -H "Authorization: Bearer $(cat "$TOKEN_FILE")" "$BEACON/api/v1/tokens" | jq -r '.tokens[] | select(.current) | .name')
resp=$(curl -sS -w '\n%{http_code}' -X POST -H "Authorization: Bearer $(cat "$TOKEN_FILE")" "$BEACON/api/v1/tokens/$NAME/renew")
code=$(printf '%s\n' "$resp" | tail -n 1)
case $code in
  200) ;;
  429) exit 0 ;;     # 一天内已经续期过：令牌仍然有效
  *) echo "renewing the Beacon token failed: HTTP $code" >&2; exit 1 ;;
esac
umask 077
printf '%s\n' "$resp" | sed '$d' | jq -r .secret > "$TOKEN_FILE.tmp"
mv -f "$TOKEN_FILE.tmp" "$TOKEN_FILE"     # 读取方看到的要么是旧文件，要么是新文件，不会是半个
```

令牌的有效期要比续期间隔长几倍，每天续期时用 `-expires 30d`。令牌过期后，由 Agent 的所有者在 Agent 详情的**凭据**里点**新令牌**。

泄露的令牌在吊销前可以一直续期。在 Agent 详情的**凭据**里点**吊销**，或执行 `beacon token revoke NAME`；它在机器上打开的连接会立即关闭。
