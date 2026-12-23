---
sourceHash: sha256-1457c0c3
---

# 推送监控

定时任务向推送监控上报，没有按时上报就触发告警。登记了到期日期的资源，Beacon 会在到期前提醒。

**你需要：**

- 一个有 `config:write` 的控制台账号或令牌；要指定任务所在的机器，还需要 `machines:write` 和这台机器的访问权限。

## 添加推送监控 {#make-a-push-monitor}

1. **添加一个 `push` 类型的监控项。** `interval` 是任务最长多久上报一次，20 秒到 31 天。`retries` 是最多可以错过几个间隔，超过就算故障，默认为 0。

   在控制台打开**监控 › 监控项**，点**添加监控项**，类型选**推送**，然后保存。随后的对话框显示**推送地址**，只显示一次：`/api/v1/push/` 加令牌，在网关上（端口 17006）。要换新地址，在监控项的 **…** 菜单里选**新的推送令牌**，旧地址立即失效。

   用 API 添加：

   ```bash
   curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     https://status.example.com/api/v1/monitors \
     -d '{"id": "nas-backup", "type": "push", "interval": 93600, "severity": "warning", "description": "Nightly backup of the NAS"}'
   ```

   响应里有 `push_token.secret`（只显示一次）和 `push_path`。请把密钥保存在运行任务的地方。`POST /api/v1/monitors/nas-backup/push-token` 会重新签发一个，旧的随即失效。

2. **让任务上报。** 在任务最后向网关发一个请求，令牌放在路径里：

   ```bash
   restic backup … && curl -fsS "https://metrics.example.com/api/v1/push/$PUSH_TOKEN?status=up&msg=OK"
   ```

   `status` 是 `up`（默认）或 `down`，`msg` 是在监控项详情里显示的一行文字（最多 200 字节），`ping` 是以毫秒计的耗时。不想把令牌放进 URL 时，用 `POST /api/v1/push`，令牌作为 Bearer 令牌发送。任务失败时可以上报 `status=down`：连续上报 `down` 的次数超过 `retries` 时，监控项算故障，不用等间隔过去。

3. **指定运行任务的机器**，前提是它已在[堡垒机](machines.md)登记：在监控项的表单里选择**机器**，或用 API 设置 `machine`：

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/nas-backup?note=names+the+machine" \
     -d '{"machine": {"name": "nas-1"}}'
   ```

   任务没有按时上报时，[告警](on-call.md#the-evidence)里会写明这台机器，并列出这台机器上的会话和变更，包括告警之前刚发生的。

任务错过一个间隔时，监控项变为**等待中**。错过的间隔数超过 `retries` 时算故障，原因是 `no_push`，触发 `ServiceDown`。下一次上报后恢复。

Beacon 停止运行期间，任务无法上报。停止时间超过允许错过的间隔时，监控项算故障，下一次上报后恢复；心跳条和可用率只把这段时间计为错过一个间隔。

## 旧版本的心跳 {#heartbeats}

升级后首次启动时，目录里的心跳会变成推送监控：心跳的名称作为监控项的 id，`max_age` 作为间隔，级别、描述和机器不变。原来的上报方式仍然可用：

- 心跳的令牌（`beacon enroll heartbeat nas-backup`）向同名的推送监控上报，可以用推送接口，也可以继续导入样本：

  ```bash
  curl -fsS -H "Authorization: Bearer $TOKEN" --data-binary \
    "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas-backup\"} $(date +%s)" \
    https://metrics.example.com/api/v1/import/prometheus
  ```

- 在装了拨测程序的机器上，用参考部署安装的 `beacon-heartbeat` 脚本，把样本写进拨测程序读取的目录（`restic backup … && beacon-heartbeat nas-backup`）。推送监控的 `machine` 必须是这台机器（拨测节点的 id，或主机的名称），否则网关会丢弃样本。

## 到期提醒 {#watch-things-that-expire}

填写名称、种类和到期日期，不要填价格。`ResourceExpiring` 在到期前 30 天发出警告，前 7 天转为严重：

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/config/resources/example.com \
  -d '{"kind": "domain", "expires": "2027-01-15", "note": "renews automatically"}'
```

`kind` 是 `vps`、`domain`、`cert`、`token` 或 `service`。

与拨测节点同名的 `vps` 到期后，这个拨测节点不再计入应当上报的拨测节点，它的令牌也不能再写入数据，**监控 › 拨测节点**里显示**机器已到期**。填入新日期后恢复。

续期后填入新日期，不再使用的资源则删除：在告警的详情页点**修改日期**（拨测节点的机器也可以在节点的表单里修改），或再发送一次 `PUT`（`DELETE` 为删除）。告警会在几分钟内结束。修改日期需要 `config:write` 权限。

域名和证书的到期时间可以自动读取：`rdap` 监控项读取域名的到期时间，HTTPS 或 TLS 监控项读取证书的到期时间。`DomainExpiring` 默认提前 30 天提醒，`CertificateExpiring` 默认提前 14 天，天数在监控项表单的**告警**里改（`cert_expiry_days`，[监控项什么时候算故障](monitoring.md#evaluation)）。

## 检查一下 {#check-it}

任务运行一次之后，打开推送监控的详情，确认它显示**正常**。也可以用 API 查询：

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/nas-backup/heartbeats?limit=1"
```

响应里应有一次检测，带 `ok: true`。

验证告警：

1. **添加一个 `interval: 60` 的推送监控**，配一个每分钟运行一次的任务。
2. **停掉任务。** 一分钟后监控项变为**等待中**，错过的间隔数超过 `retries` 后算故障，触发 `ServiceDown`。

遇到问题时：

- **推送监控一直没有上报。** 任务连不上网关，或者用的是旧令牌。令牌不对的推送会被拒绝，返回 `auth.invalid`。
- **拨测程序发的心跳没有上报。** 推送监控没有指定机器，或者指定了别的机器。把 `machine` 设为拨测程序所在的拨测节点或主机；中心上的指标 `beacon_gateway_samples_dropped_total{reason="heartbeat"}` 统计被丢弃的样本。
- **修改被拒绝，返回 `config.invalid`。** 通常是指定的机器没有在堡垒机登记，见[配置修改被拒绝](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)。
- **没有收到告警。** 见[一直没有告警](../self-hosting/troubleshooting.md#an-alert-never-arrives)。

## 下一步 {#next}

- [授权 Agent 处理告警](on-call.md)
- [监控服务](monitoring.md)
