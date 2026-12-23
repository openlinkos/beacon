---
sourceHash: sha256-edc8771e
---

# 部署事件

把部署、配置修改和 Flux 的同步发给 Beacon，告警里会列出故障前的变更。

1. 在中心上创建令牌，作用域为 `changes:write`：

   ```bash
   docker exec beacon beacon token create ci-deploy -scopes changes:write -expires 365d
   ```

2. 把事件发到网关（17006 端口）：

   ```bash
   curl -fsS -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
     -d '{"source": "github-actions", "kind": "deploy", "service": "hub-example-com", "summary": "hub v2.1",
          "url": "https://github.com/example/hub/actions/runs/1"}' \
     https://metrics.example.com/api/v1/changes
   ```

| 字段 | 含义 |
| --- | --- |
| `source` | 必填：发送方，比如 `github-actions` 或 `deploy-script`；不能是 `beacon` |
| `kind` | `deploy`、`config`、`rollback` 或其他词；默认 `change` |
| `summary` | 必填：改了什么 |
| `service`、`machine` | 相关的服务和机器，写法与告警的 `service` 标签、机器名一致 |
| `url`、`revision` | 详情链接；提交号或版本号 |
| `time` | RFC 3339；默认为当前时间；与 Beacon 的时钟最多相差一小时 |

不认识的字段会被拒绝。每个变更都会记下令牌的名字。

Beacon 自己记录的变更，`source` 为 `beacon`：

- `deploy`：启动时的版本与上次运行的不同；
- `drill`，服务是 `drill`：[演练](../guide/drills.md)开始或提前结束。

## Flux {#flux}

让 Flux 的 notification-controller 把事件发到 `/api/v1/changes/flux`：

```yaml
apiVersion: v1
kind: Secret
metadata: {name: beacon-changes, namespace: flux-system}
stringData:
  address: https://metrics.example.com/api/v1/changes/flux
  headers: |
    Authorization: Bearer lbt_…
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Provider
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  type: generic
  secretRef: {name: beacon-changes}
---
apiVersion: notification.toolkit.fluxcd.io/v1beta3
kind: Alert
metadata: {name: beacon-changes, namespace: flux-system}
spec:
  providerRef: {name: beacon-changes}
  eventSeverity: info
  eventSources:
    - {kind: Kustomization, name: "*"}
    - {kind: HelmRelease, name: "*"}
  eventMetadata:
    service: hub-example-com    # 这些对象运行的是什么服务
```

| Flux 事件 | 变更事件 |
| --- | --- |
| `reason` | `kind`，比如 `ReconciliationSucceeded` 或 `UpgradeFailed` |
| `involvedObject` | `object`：`Kustomization/flux-system/apps` |
| `message`（有 Alert 的 `summary` 时接在它后面） | `summary` |
| `metadata`：`…/revision` | `revision` |
| `severity`、`timestamp` | `severity`、`time` |
| `metadata`：`service`、`machine`（Alert 的 `eventMetadata`），或地址里的 `?service=…&machine=…` | `service`、`machine` |

`source` 为 `flux`。变更事件不会通知人，也不会同步到告警群；需要通知人的 Flux 告警，请发到 `POST /api/v2/alerts`。

**保留**。默认保留 30 天（`changes.keep`，`720h`），最多 50,000 条。控制台里没有这一项，用 `PATCH /api/v1/settings/alerting` 发送 `{"settings": {"changes": {"keep": "2160h"}}}` 修改，并带上 `GET /api/v1/settings/alerting` 返回的 `if_version`。

**查询**。控制台的**日志审计 › 变更记录 › 部署**里列出全部变更。`GET /api/v1/changes`（作用域 `status:read`）按从新到旧列出，可以按 `service`、`machine`、`source` 和 `since`（`2h`、`7d` 或一个时间点；默认最近一天）筛选。

**频率限制**。每个令牌每分钟最多发 60 个变更事件，超出时返回 `429` 和 `changes.too_many`，并计入 `beacon_gateway_changes_limited_total{token}`。
