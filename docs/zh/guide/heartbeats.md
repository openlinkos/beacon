---
sourceHash: sha256-ef0b0572
---

# 推送监控与到期资源

读完这一页，你的定时任务（备份、清理）必须按时上报，否则告警就触发。会到期的东西（域名、租的机器）在到期前提醒你。

这两样都不靠检测点去测。任务向推送监控上报，到期的东西由 Beacon 盯着日期。本页接着[检测一个服务](monitoring.md)，那里讲了监控和 Beacon 怎么判断它们。

**你需要：**

- 运行中的 Beacon。
- 一个要盯的任务。
- 一个有 `config:write` 的凭据：控制台，或者令牌。

## 建一个推送监控 {#make-a-push-monitor}

1. **添加一个 `push` 类型的监控。** 它的 `interval` 是任务至少多久上报一次，20 秒到 31 天。它的 `retries` 是最多可以错过几个间隔才算故障：

   ```bash
   curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     https://status.example.com/api/v1/monitors \
     -d '{"id": "nas-backup", "type": "push", "interval": 93600, "severity": "warning", "description": "Nightly backup of the NAS"}'
   ```

   应答里有 `push_token.secret`（只显示一次）和 `push_path`。把密钥保存在任务运行的地方。`POST /api/v1/monitors/nas-backup/push-token` 会重新签发一个，旧的随即失效。

2. **让任务上报。** 任务最后向网关发一个请求，令牌放在路径里：

   ```bash
   restic backup … && curl -fsS "https://metrics.example.com/api/v1/push/$PUSH_TOKEN?status=up&msg=OK"
   ```

   `status` 是 `up`（默认）或 `down`，`msg` 是监控页面上显示的一行文字，`ping` 是以毫秒计的耗时。`POST /api/v1/push` 改为把令牌作为 bearer 发送，适合不想把令牌放进 URL 的任务。失败的任务可以上报 `status=down`：重试次数用完后监控立即算故障，不用等间隔过去。

3. **写明它所在的机器**，如果任务跑在 [SSH 通道](machines.md)能到达的机器上。把监控的 `machine` 设为那台已登记的机器：

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/nas-backup?note=names+the+machine" \
     -d '{"machine": {"name": "nas-1"}}'
   ```

   这样，任务迟到就变成 Agent 能处理的事。它的告警的[证据](on-call.md#the-evidence)会写出这台机器，列出这台机器上的会话和变更，包括告警之前刚发生的：比如停掉任务定时器的那次会话。

任务错过一个间隔时，监控处于 pending。错过的间隔数超过 `retries` 时，它算故障，原因是 `no_push`，`ServiceDown` 触发。下一次上报就让它恢复。

每错过一个间隔，它的心跳条上就多一次心跳，先是 pending，然后是故障，和 Uptime Kuma 一样，这样它的可用率会把任务沉默的时间算进去。Beacon 自己停着的时候，任务没法向它上报：这段时间只算错过一个间隔，而不是很多个。

## 有监控之前的心跳 {#heartbeats}

这个版本首次启动时，目录里的心跳变成了推送监控：心跳的名字做监控的 id，`max_age` 做间隔，级别、描述和机器照搬。原来的上报方式照常可用：

- 心跳的令牌（`beacon enroll heartbeat nas-backup`）向同名的推送监控上报，可以用推送接口，也可以像以前一样导入样本：

  ```bash
  curl -fsS -H "Authorization: Bearer $TOKEN" --data-binary \
    "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas-backup\"} $(date +%s)" \
    https://metrics.example.com/api/v1/import/prometheus
  ```

- 在装了检测程序的机器上，参考部署装好的 `beacon-heartbeat` 脚本把样本写进检测程序读取的目录（`restic backup … && beacon-heartbeat nas-backup`）。只有推送监控的 `machine` 写的是这台检测程序的机器（检测点的位置，或主机的名字）时，它才算数。检测点或主机替别的机器、或替没写机器的监控发来的样本，网关会丢弃。

## 盯住会到期的东西 {#watch-things-that-expire}

只记名字、种类和日期，不记价格。`ResourceExpiring` 在到期前 30 天预警，7 天前转紧急：

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/config/resources/example.com \
  -d '{"kind": "domain", "expires": "2027-01-15", "note": "renews automatically"}'
```

`kind` 是 `vps`、`domain`、`cert`、`token` 或 `service`。

和检测点同名的 `vps` 同时决定这个检测点的期限。过了日期，它就不再算「应当上报」，令牌也写不进数据。改成新日期就恢复。

续租，或有意放弃。然后把新日期写进来，告警就结束。

域名和证书也可以读出来，而不是手写：`rdap` 监控读域名的到期时间，HTTPS 或 TLS 监控读证书的。设置了 `cert_expiry_days` 后，`DomainExpiring` 或 `CertificateExpiring` 会提前这么多天预警（[监控什么时候算故障](monitoring.md#evaluation)）。

## 检查一下 {#check-it}

任务跑过一次之后，打开推送监控的页面。它显示**正常**，带任务的消息和最近一次上报的时间。或者问 API：

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/nas-backup/heartbeats?limit=1"
```

你会看到一次检测，`ok: true`，带着那条消息。

不想等一整晚，也能看到告警这一侧：

1. **加一个 `interval: 60` 的推送监控**，配一个每分钟跑一次的任务。
2. **停掉任务。** 一分钟后监控处于 pending，重试用完后算故障，`ServiceDown` 触发，证据里有那台机器。

不工作时：

- **推送监控一直没有上报。** 任务连不到网关，或者用的是旧令牌。令牌不对的推送会被拒绝，返回 `auth.invalid`。
- **检测程序发的心跳一直没有上报。** 推送监控没写机器，或者写的是别的机器。把 `machine` 设成检测程序所在的检测点或主机；中心上的 `beacon_gateway_samples_dropped_total{reason="heartbeat"}` 统计被丢弃的样本。
- **修改被拒绝，返回 `config.invalid`。** 通常是写了 SSH 通道没有的机器：[修改被拒绝，返回 config.conflict 或 config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)。
- **告警根本没来。** 见[告警一直没来](../self-hosting/troubleshooting.md#an-alert-never-arrives)。

## 下一步 {#next}

- [让 Agent 值班](on-call.md)：任务迟到会叫醒一个已经知道该查哪台机器的 Agent。
- [检测一个服务](monitoring.md)：从用户所在的地方检测的监控。
