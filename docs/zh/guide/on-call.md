---
sourceHash: sha256-b8d880c8
---

# 故障自愈

告警触发时，自愈规则可以在机器上执行作业、调用一个 HTTP 地址，或触发一个 GitHub 工作流。告警通知照常发出，不等它的结果。

你需要：

- Beacon 已经运行（[装在服务器上](../self-hosting/install.md)的第 1 到 4 步）。
- 执行作业：一个自己保存的[作业](machines.md#scheduled-jobs)，并有权访问它的机器。
- 通知 Agent：一个已通过 MCP 接入的 Agent，例如 [Claude Code](../integrations/claude-code.md)、[Codex](../integrations/codex.md)或[用令牌的 Agent](../integrations/headless.md)。

## 告警触发时执行作业 {#run-a-job}

1. 以所有者身份打开**监控 › 故障自愈**，点**添加规则**。
2. 填写**名称**，选择适用告警的**严重级别**（默认严重）。在**服务**里勾选要处理的监控项和服务，都不勾选则处理全部。也可以改用**正则表达式**，例如 `pay-.*`，须匹配完整的 `service` 标签（监控项的告警为其 ID）。
3. **类型**选**作业**，再选择作业。作业以你的身份执行。
4. 选择机器：
   - **作业自带的机器**：随作业保存的机器。
   - **告警对应的机器**：告警的 `machine` 标签或主机指标指明的机器；没有时，用监控项里指定的机器。
5. 保存。[开始一次演练](drills.md#break-it)或等告警触发，再展开列表里的规则，查看执行记录。

告警以 JSON 形式从标准输入传给命令，结构与[回调的载荷](../integrations/webhooks.md)相同，但没有 `hint` 和 `links.page`。告警内容不会拼进命令。这些文本来自外部，使用前先与预期的值比对：

```bash
service=$(jq -r .alert.service)
case "$service" in
  git|registry) sudo systemctl restart "$service" ;;
  *) echo "unexpected service: $service" >&2; exit 1 ;;
esac
```

Telnet 设备没有标准输入，只收到命令。

限制：

- 每次故障，一条规则只执行一次。选**告警对应的机器**时，在这次故障涉及的每台机器上各执行一次，包括后来加入的机器。
- 只在告警触发时执行，恢复时不执行。添加规则之前已经触发的告警不会执行。
- 同一规则在某台机器上的上一次执行还没结束时，不在这台机器上再次执行。
- 同一规则在一台机器上每小时最多执行三次。
- 每次执行都会重新检查：保存规则的人是否仍能执行这个作业、使用这台机器。
- Beacon 停止前没来得及开始的执行，十分钟内恢复运行时会补上，超过则不再执行。
- 演练的告警与其他告警一样，会触发规则。
- 用 `alerts:send` 令牌发来的告警（例如 CI 流水线发送的）不会触发作业。勾选**外部发来的告警也执行**后才会触发：何时执行由持有令牌的一方决定，选**告警对应的机器**时，在哪台机器上执行也由其决定。回调不受此限制。

只有作业的所有者能修改规则执行的内容，其他人修改时要改用自己的作业。所有者角色可以在规则的 **…** 菜单里启用、停用或删除任何规则。

### 查看执行记录 {#healing-runs}

- 告警的详情和时间线里有这次执行、它的结果，以及到执行历史的链接。
- **堡垒机 › 执行历史**里有每次执行和它的输出，可以按**自愈规则**筛选。
- 没有执行时，原因同样显示在告警里，并记入操作日志（`healing_not_run`）。告警群也会收到通知，告警没有对应的机器或由外部发来时除外。
- 添加、改名、修改、启停和删除规则都会记入操作日志，并注明规则名称（`settings.update`）。

最近一次执行失败的规则在列表里显示**上次执行失败**，连续两次以上显示**连续执行失败**，并列在概览的**待处理**里，直到执行成功或规则停用。展开规则可以看到原因，回调会显示 HTTP 状态码和接收端返回的内容。跳过、被停止或不适用于该规则的执行不计入。HTTP 回调未被接收时，**发送测试**成功后也会清除。

不能再执行的规则在列表里显示**无法执行**，也会列在概览的**待处理**里。展开规则可以看到原因。

| 原因 | 处理方法 |
| --- | --- |
| 告警没有对应的机器 | 在监控项里填写**机器**，或改选**作业自带的机器** |
| 外部发来的告警 | 信任持有令牌的一方时，在规则里勾选**外部发来的告警也执行** |
| 堡垒机中没有这台机器 | 按告警里的名称添加机器 |
| 机器已重新添加 | 在监控项里重新选择机器 |
| 上次执行尚未结束 | 等它结束，或在执行历史里停止它 |
| 一小时内已执行 3 次 | 查明告警反复触发的原因 |
| 作业已删除 | 在规则里另选作业 |
| 账号无权执行作业、无权访问该机器 | 给保存规则的人相应的角色或[授权规则](machines.md#access-rules)，或改用自己的作业保存规则 |
| 机器访问已暂停 | 在**堡垒机 › SSH 访问**里恢复 |

### 手动执行作业 {#run-by-hand}

在告警的详情里点**执行作业**，选择一个自己保存的作业。知道告警对应的机器时，会预先勾选它。作业同样从标准输入收到告警，执行记录以你的名字显示在告警里。

- 需要 `machines:ssh` 和 `status:read`，并有权访问机器。
- 没有每小时次数的限制。作业还在某台机器上执行时，这台机器会被拒绝（`409 job.running`）。
- REST：`POST /api/v1/alerts/{id}/jobs`，请求体 `{"job": "…", "machines": ["…"]}`。MCP：带 `alert_id` 的 `run_job`。Agent 执行的是所有者保存的作业，只能在 Agent 自己有权使用的机器上执行。

## 授权 Agent 处理告警 {#wake-an-agent}

你可以授权 Agent 接替自己处理告警。自愈规则通过 HTTP 通知它，接收方可以是运行 `beacon-oncall` 的服务器、你自己写的接收程序，或一个 GitHub 工作流。

1. **添加规则。** 先确认**系统设置 › 常规**里已填写**公开地址**（`public_url`），Agent 要用它读取故障信息。再以所有者身份打开**监控 › 故障自愈**，点**添加规则**（对应设置项 `agents`，见[系统设置](../reference/config.md#agent-hooks)）：

   - 填写**名称**，**类型**选 **HTTP 回调**，再填接收程序的 **URL**。载荷里的 `hook` 是规则的 ID，改名后不变：名称只含小写字母、数字、点、连字符和下划线时（例如 `claude-oncall`），ID 就是名称，否则由 Beacon 生成。展开规则可以复制 ID。
   - **签名密钥**：点**生成**得到一个，只显示一次。保存之前，先把它写进接收程序的密钥文件（下文的 `/etc/beacon-oncall/hook-secret`）。
   - 第一次演练时，**服务**只勾选 `drill`，并勾选**告警恢复时也调用**。

   保存后，等接收程序运行起来（第 3 步），在规则的 **…** 菜单里点**编辑**，再点**发送测试**。测试请求带签名，不涉及任何告警。接收程序应返回 HTTP 200；`beacon-oncall` 收到测试时不会运行程序。返回 HTTP 401 说明两边的密钥不一致（[测试回调](../reference/config.md#try-a-hook)）。

   也可以通过 API 设置：用 `PATCH /api/v1/settings/alerting` 同时发送规则和它的密钥。`agents` 是列表，要整个发回去：

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" https://status.example.com/api/v1/settings/alerting |
   jq --arg secret "$HOOK_SECRET" '{
     if_version: .version,
     settings: {agents: ((.settings.agents // []) + [{name: "claude-oncall", kind: "webhook",
       url: "https://agents.example.com/hooks/beacon", service: "^drill$", resolved: true}])},
     secrets: {agent_secrets: {"claude-oncall": {secret: $secret}}}
   }' |
   curl -fsS -X PATCH -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
     --data-binary @- https://status.example.com/api/v1/settings/alerting
   ```

   `HOOK_SECRET` 至少 24 个随机字符，与接收程序校验的是同一份密钥。有人在此期间改了设置时，`if_version` 让这次保存失败，返回 `409 settings.conflict`：重新读取后再做一次。`agent_secrets` 里可以写规则的 ID 或名称。以后修改规则，密钥保持不变；但 `url` 或 `api` 换了主机或端口，或不再使用 TLS 时，要重新提交请求头或 GitHub 令牌（否则返回 `422 settings.invalid`）。只改路径不需要。`severities` 决定哪些级别的告警组会通知 Agent（默认 `[critical]`），可选的 `service` 正则可以进一步缩小范围。`kind: github` 改为触发一个 GitHub 工作流，见 [GitHub Actions](../integrations/github-actions.md)。

2. **不用重启。** 保存后立即生效。以下情况会拒绝保存，原设置不变（`422 settings.invalid`）：

   - 规则要调用地址或触发工作流，却没有设置 `public_url`；
   - Webhook 既没有签名密钥，也没有自定义请求头（供校验自有密钥的接收程序使用）；
   - 密钥不足 24 个字符。

3. **运行接收程序。** `beacon-oncall` 是参考接收程序：校验签名后启动你指定的程序，载荷从标准输入传入（[后台运行 Agent](../integrations/headless.md)）。请求头和载荷见[通过 Webhook 通知 Agent](../integrations/webhooks.md)。

4. **先检查渠道，再演练。** 接收程序运行在 Linux 中心上时，先按[在中心上运行接收程序](#a-private-receiver-on-the-centre)设置，再[检查渠道](#check-the-routes-before-the-drill)。在中心上用 `beacon drill fail 15m` 开始演练，然后在控制台打开该告警，**时间线**里有这次通知的记录。聊天里的告警卡片也会显示：

   ```
   告警已于 10:02 发送给 claude-oncall
   ```

   每次通知的结果也记入操作日志（`wake_agent`），并发到告警群。

   送达只表示接收程序返回了成功的 HTTP 响应。配置[程序执行上报](../integrations/headless.md#report-programme-execution)后，可以在告警的详情里查看程序何时启动、如何退出。服务是否恢复，以监控项的状态为准。

### 在中心上运行接收程序 {#a-private-receiver-on-the-centre}

在 Linux 参考部署中，`beacon` 容器接入 Docker 网桥。首次演练时，如果 `beacon-oncall` 与中心在同一台机器上，用网桥的网关地址作为内网地址。请求公开域名 `status.example.com` 的 `/hooks/beacon` 会返回 HTTP 404。

在 `/opt/beacon` 下找到网关地址和对应的网卡，为这个地址的 TCP 17007 端口设置入站规则，丢弃来自网桥以外的流量。下面使用 `iptables`；使用防火墙管理工具时，把等价规则放在宽泛的放行规则之前。

```sh
beacon_gateway=$(docker network inspect beacon --format '{{(index .IPAM.Config 0).Gateway}}')
beacon_bridge=$(ip -o -4 address show | awk -v gateway="$beacon_gateway" '{split($4, address, "/"); if (address[1] == gateway) print $2}')
test -n "$beacon_bridge" && {
  sudo iptables -C INPUT ! -i "$beacon_bridge" -d "$beacon_gateway/32" -p tcp --dport 17007 -j DROP ||
    sudo iptables -I INPUT 1 ! -i "$beacon_bridge" -d "$beacon_gateway/32" -p tcp --dport 17007 -j DROP
} && printf 'http://%s:17007/beacon\n' "$beacon_gateway"
```

把打印出的 URL 填入规则的 `url`，首次测试时设置 `service: '^drill$'`。接收程序监听这个地址期间，请保留防火墙规则。

[装好接收程序、包装脚本和 Agent 账户](../integrations/headless.md#as-a-service)后，首次演练在前台运行，让 systemd 服务保持停止。在另一个终端把 `beacon_gateway` 设为前面找到的地址，再运行：

```sh
sudo -u beacon-oncall -H env \
  PATH=/var/lib/beacon-oncall/.local/bin:/usr/local/bin:/usr/bin:/bin \
  BEACON_TOKEN_FILE=/etc/beacon-oncall/beacon-token \
  /usr/local/bin/beacon-oncall -listen "$beacon_gateway:17007" \
  -secret-file /etc/beacon-oncall/hook-secret \
  -run /usr/local/lib/beacon-oncall/claude-code.sh \
  -log-dir /var/lib/beacon-oncall/logs
```

回到 `/opt/beacon`，从 Beacon 所在的 Docker 网络检查接收程序，应返回 `ok`：

```sh
docker compose exec -T caddy wget -q -O - "http://$beacon_gateway:17007/healthz"
```

告警通知的接收端也在这台机器上时，同样使用网桥地址，并为它的端口设置入站规则。接收端在另一台机器上时，使用两台机器共用的内网，或 Beacon 能访问的 HTTPS 端点。

### 演练前检查渠道 {#check-the-routes-before-the-drill}

- **配置。** **监控 › 通知规则**显示所选渠道；选**仅监控项的通知渠道**时，严重告警发到监控项指定的通知渠道；没有指定时，发到默认渠道。
- **网络可达性。** 从中心所在的网络访问接收程序和通知接收端的健康检查路径。访问失败时，先修正监听地址或防火墙规则，再开始演练。
- **送达。** 演练时同时查看时间线和接收程序。接收程序返回 HTTP 401 时，检查双方的密钥和请求签名。`beacon-oncall` 返回 HTTP 202 只表示通知已进入队列，程序的执行结果要另外查看。测试聊天或手机通知时，确认目标测试群或设备上确实显示了通知。

### 什么时候通知 Agent {#when-a-hook-is-called}

- **每个告警组一次**：新告警组第一次发出通知时。告警持续期间不再通知。
- **恢复时再一次**：设了 `resolved` 时，在告警组恢复 `resolved_after`（默认一分钟）之后。
- **失败后重试**：没有应答，或返回 408、429、5xx 时，分别在 5 秒、20 秒、1 分钟、3 分钟后重试。

## 接手告警 {#take-over-an-alert}

告警详情里的**时间线**显示自愈规则和告警通知的结果。

没有人认领之前，升级通知按配置继续发送。只有人能让它停止：

- 用自己的账号登录控制台的人；
- 在卡片上、在 Telegram 或 Slack 的按钮上，或在手机上操作的接收人；
- 主机上的命令行。

用 Agent 的凭据或独立令牌认领、静默或安排维护，都不会停止升级通知，不论通过 REST、MCP 还是控制台。由人设置的静默会暂停升级通知。

Agent 或令牌设置的静默只做记录，在卡片上标为 Agent 的静默。它不屏蔽告警，也不取消 Pushover 紧急通知。人可以再静默这条告警，或结束这条静默。

取消生效之前，已发出的 Pushover 紧急通知可能继续在手机上重复提醒。`get_alert`（`GET /api/v1/alerts/{id}`）里告警的 `pushover_cancellation` 显示取消状态：等待中（`pending`）、Pushover 已确认（`confirmed`）、已过重试期限（`expired`）或未确认（`unconfirmed`）。取消请求针对原紧急通知的[回执](https://pushover.net/api/receipts)；旧回执对应的渠道无法核实时，显示为未确认。

打开告警，点**认领**，再用**添加备注**写明下一步。以下地方可以认领：

- 控制台上，没有人认领时；
- 飞书卡片上，也可以**认领并备注**，直到有人认领；
- 开启了聊天内操作的 Telegram 或 Slack 渠道的消息上，直到有人认领（[在聊天里处理告警](monitoring.md#chat-actions)）。

在卡片和聊天里，只有接收人能操作。Telegram 按用户 ID、Slack 按成员 ID 认人，填在**监控 › 通知规则**里。其他人点击会提示不能操作。每次点击都记入操作日志，`via` 为 `telegram` 或 `slack`。

告警已由 Agent、令牌、手机或另一个人认领时，控制台改为提供**接手告警**，并请你填写**备注**。

- 只有人才能接手：Agent 或令牌的认领只记在人的认领旁边，不会取代它。人在卡片、Telegram 或 Slack 上认领，也会取代 Agent 的认领。
- 每次接手都在时间线里写明上一位负责人（`from`），在操作日志里记为 `takeover`，并发到告警群。
- 打开对话框之后如果别人先认领了，控制台会拒绝接手（`409 alert.ack_changed`）。请重新查看告警。
- 通过 REST 接手，向 `POST /api/v1/alerts/{id}/ack` 发送 `{"takeover": true, "expected_ack": "<ack_version>", "note": "…"}`。Agent 或令牌会得到 `403 alert.takeover_denied`。

时间线保留最近 20 次历史认领及其备注，操作日志记录每次认领。

正式启用通知渠道前，先做一次[两人演练](drills.md#verify-phone-delivery-and-handover)，确认手机能收到通知，并且另一个人能接手告警。

## 故障信息 {#the-evidence}

判断告警所需的信息，用 `GET /api/v1/alerts/{id}` 或 MCP 工具 `get_alert`（作用域 `status:read`）一次读取。应答包括告警本身、故障信息、时间线、覆盖它的静默，以及以往各次故障的结果。

删减后的示例：

```jsonc
{
  "alert": {"id": "0cdfbada62dd", "status": "firing", "severity": "critical", "title": "git.example.com is down",
            "service": "git.example.com", "labels": {"alertname": "ServiceDown", "failure_domain": "origin-1"}},
  "window": {"from": "2026-11-02T01:28:00Z", "to": "2026-11-02T02:03:10Z"},
  "probes": {"services": ["git.example.com"], "locations": 2, "failing": ["edge-1", "edge-2"],
             "results": [{"location": "edge-1", "instance": "https://git.example.com/", "module": "http_head",
                          "ok": false, "failing_since": "2026-11-02T01:54:30Z", "reason": "connect"}]},
  "related": [{"id": "7a01c2e9f3b4", "title": "registry.example.com is down", "why": "failure_domain=origin-1",
               "acknowledged_by": "chen", "acknowledged_kind": "person"}],
  "changes": [{"time": "2026-11-02T01:53:40Z", "kind": "deploy", "service": "git.example.com", "summary": "git v2.4.1"}],
  "done": {"machines": ["origin-1"],
           "sessions": [{"id": "20261102-015312-3fa9c1", "machine": "origin-1", "command": "sudo systemctl reload nginx",
                         "exit": 1, "phase": "before"}]},
  "links": {"runbook": "https://github.com/example/ops/blob/main/runbooks/ServiceDown.md"}
}
```

- **probes**：告警组的服务在每个拨测节点的一条结果，包括是否正常、从什么时候开始失败、为什么失败（`dns`、`connect`、`timeout`、`tls` 等）。推送监控的告警还会加上任务对应的监控项和要登录的机器（[推送监控](heartbeats.md)）。设置了[反转](monitoring.md#evaluation)的监控项，结果带 `upside_down: true`：`ok` 仍是检测本来的结果，检测通过时这个监控项算作故障。
- **screenshots**：在浏览器里检测的页面，时间窗口内每个拨测节点的截图，每张带图片的 `url`（[真实浏览器里的页面](../reference/monitors.md#browser)）。
- **designated_machines**：故障开始时为服务指定的机器。原登记仍有效、且调用方有该机器的 SSH 权限时才会返回。
- **related**：同一机器（`machine=NAME`）、同一服务或同一故障域里其他正在触发的告警组，以及各自的认领人。
- **changes**：窗口内的[变更事件](#change-events)。
- **done**：人和 Agent 已经做过的操作，包括告警所在机器上的会话。每条标有 `before`、`during` 或 `after`，表示在告警之前、期间还是之后。
- **时间窗口**从告警组开始前 30 分钟起，可以用 `?before=2h` 加长，最多 24 小时。

应答里的 `timeline` 按时间列出告警、自愈规则的执行、变更、会话和备注，每个事件一行。

来自外部的文本会先清理，见[外部文字](../self-hosting/security.md#text-from-outside-beacon)。

## 立即复测 {#probe-again-now}

处理完之后，告警还在触发时，在告警的详情里点**重新检测**，检测这个目标的所有拨测节点会立即重测。推送监控、分组和已暂停的监控项没有这个按钮。也可以用 `POST /api/v1/probe-now` 或 MCP 工具 `probe_now`（作用域 `alerts:write`）：

```bash
curl -fsS -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"alert_id": "0cdfbada62dd", "wait": 45}' https://status.example.com/api/v1/probe-now
```

每个目标在每个拨测节点各有一条结果，失败的排在前面，另有一行 `summary`，例如 `7 OK, 2 failing (dns)`。`missing` 列出缺少结果的拨测节点。

- 按告警 ID 发起的复测会记入该告警的时间线和操作日志。
- Beacon 按告警已有的实例、检测模块、服务和故障域选择目标。其中某条告警的范围已知、但当前配置里没有可复测的目标时，会提示无法对整个故障复测。
- 复测结果与日常检测一样上报，监控项恢复正常后，告警随之恢复。

限制：

- 同一个目标最多每 15 秒按需复测一次。
- 一个令牌同时最多三个请求。
- 一次请求最多 20 个目标，最多等 90 秒。

`probe_now` 返回 `missing` 时，见[probe_now 报告有拨测节点缺席](../self-hosting/troubleshooting.md#probe_now-names-locations-as-missing)。

## 注明运行 ID {#pass-the-run-back}

每次通知都带有运行 ID：告警组的 ID 和投递 ID（载荷里的 `alert.id` 和 `delivery`；`beacon-oncall` 还会在 Agent 程序的环境里设置 `BEACON_RUN=ALERT/DELIVERY`）。Agent 操作时带上它和一行原因：

- **MCP**：在执行操作的工具上传 `run` 和 `reason`，或在每个请求上带 `X-Beacon-Run` 和 `X-Beacon-Reason` 请求头（[标注 Agent 运行](../reference/mcp.md#run)）。`contrib/oncall/claude-code.sh` 会为它启动的运行设置这个请求头。
- **REST**：同样的请求头（[调用约定](../reference/api.md#requests-and-answers)）。
- **ssh**：`-o SetEnv=BEACON_RUN=… -o SetEnv="BEACON_REASON=…"`（[指明 Agent 运行](machines.md#run)）。
- **kubectl**：`X-Beacon-Run` 请求头，或在服务器地址里加 `/run/ALERT/DELIVERY`（[Kubernetes 集群](kubernetes.md#kubectl)）。

Beacon 把运行 ID 和原因原样记在这些调用产生的会话、命令记录、文件传输、Kubernetes 请求、备注、认领和操作日志条目上，不做核实。用 `GET /api/v1/timeline?run=ALERT/DELIVERY`，或带 `run` 的 `get_timeline`，可以列出这次运行在告警期间的全部操作和原因（[还原事件经过](reconstruct.md)）。

## 备注 {#notes}

在告警的详情里点**添加备注**，或用 `POST /api/v1/alerts/{id}/notes`（请求体 `{"text": "…"}`）、MCP 工具 `add_note` 发送。作用域为 `alerts:write`。

- 卡片显示最新的三条。
- 每条备注都会发到告警群。
- 操作日志保留全部备注。每条最多 2000 个字符，每个告警组保留最新的 100 条。

人认领后，升级通知暂停 `ack_ttl` 设定的时长；严重级别升到认领时之上，或告警组里又有别的告警触发，认领随即失效，再次通知渠道和接收人，并重新开始升级，每个 `group_interval`（2 分钟）最多通知一次。没人认领的告警组新增告警时同样通知，升级从原来的进度继续。静默覆盖告警组里所有正在触发的告警时，才对整组生效。静默带来的认领随静默一起结束：告警仍在触发、又没有人另行认领时，再通知一次，并重新开始升级。早期版本留下的认领没有记录认领者身份，仍会暂停升级通知。以 `public:` 开头的备注会作为事件进展显示在[状态页](status-pages.md)上。

## 变更事件 {#change-events}

把部署和 Flux 的同步作为变更事件发给 Beacon，故障信息就会列出故障前的改动，见[部署事件](../integrations/change-events.md)。

## 检查一下 {#check-it}

看 `get_alert` 应答里的 `agents`：每次通知的 `status` 应为 `ok`，`code` 为 202，`attempts` 为 1。

出现问题时：

- [Agent 没有收到通知](../self-hosting/troubleshooting.md#the-agent-is-not-woken)
- [一直没有告警](../self-hosting/troubleshooting.md#an-alert-never-arrives)

## 下一步 {#next}

- [管理机器](machines.md)
- [故障演练](drills.md)
- [控制台](console.md)
