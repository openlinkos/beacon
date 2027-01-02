---
sourceHash: sha256-457a04a0
description: "beacon config export 写出、beacon config import 读入的 YAML 文件：拨测节点、监控项、资源、状态页和 Docker 主机。"
pageClass: rf-page rf-fields-page
---

<script setup>
import "../../.vitepress/reference/ref.css"
</script>

# 配置文件

`beacon config export` 把监控配置写成 YAML，`beacon config import` 再读回来。[通知渠道](channels.md)和[系统设置](config.md)不在其中。

```bash
docker compose exec beacon beacon config export /tmp/config
docker compose cp beacon:/tmp/config config

chmod -R a+rX config
docker compose cp config/. beacon:/tmp/import
docker compose exec beacon beacon config import /tmp/import -dry-run
docker compose exec beacon beacon config import /tmp/import
```

导入会替换全部配置，文件里没有的项目会被删除。`-dry-run` 只显示将要发生的变更。文件里有未知的字段、重复的 ID 或超出范围的值，整个导入会被拒绝（`config.invalid`）。每次导入都是**日志审计 › 变更记录**里的一个版本，可以在那里恢复。

| 文件 | 内容 |
| --- | --- |
| `catalog/*.yaml` | [拨测节点](#locations)、[资源](#resources)、[状态页](#status-pages)和 [Docker 主机](#docker-hosts) |
| `monitors/*.yaml` | [监控项](#monitors)、标签的颜色，以及新增和修改过的[告警规则](alert-rules.md)（`monitors/alert_rules.yaml`） |

API 使用相同的字段，格式是 JSON。

## 拨测节点 {#locations}

```yaml
locations:
  - id: edge-1
    name: United States - Los Angeles
    region: overseas
    network: CN2
    address: edge-1.example.net
    rotation: cdn.example.com
    probe:
      timeout: 30s
      retries: 1
```

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `id` |  | 最多 63 个 `a-z0-9-` | 必填 |
| `name` |  |  | 必填，公开显示：地点和网络 |
| `region` |  | `overseas`、`mainland` | 必填。中国大陆以外，或中国大陆 |
| `network` |  |  | 与名称一起显示 |
| `address` |  |  | CDN 节点的地址 |
| `rotation` |  |  | CDN 的域名。Beacon 对比它的解析结果和各节点的状态 |
| `standby` | `false` |  | 仅在其他节点故障时加入解析 |
| `probe.timeout` | `0s` | 至多 `1m` | 在这个节点上，每次检测的超时时间不低于这个值 |
| `probe.retries` | 0 | 0–2 | 没有应答时立即重试 |

## 监控项 {#monitors}

```yaml
monitors:
  - id: shop
    name: Shop
    type: http
    target: https://shop.example.com/healthz
    retries: 2
    locations: [edge-1]
    tags: [{name: team, value: web}]
    cert_expiry_days: 14
    http:
      keyword: ok
  - id: backup
    name: Nightly backup
    type: push
    interval: 90000
  - id: web-container
    name: Web container
    type: docker
    target: web
    locations: [edge-1]
    docker: {host: build-1}
tags:
  - {name: team, color: "#2563eb"}
```

字段见[监控项类型](monitors.md)。推送监控项的令牌不会导出。

### 标签 {#tags}

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  | 最多 40 个字符 |  |
| `color` |  | `#rrggbb` |  |

## 资源 {#resources}

```yaml
resources:
  - {name: edge-1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
```

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  |  | 必填 |
| `kind` |  | `vps`、`domain`、`cert`、`token`、`service` | 必填 |
| `expires` |  | `YYYY-MM-DD` | 必填 |
| `note` |  |  |  |

资源到期前 30 天发警告，到期前 7 天起升为严重告警。

## 状态页 {#status-pages}

```yaml
status_pages:
  - name: public
    title: {en: Example status, zh: 示例状态}
    default: true
    languages: [en, zh]
    components:
      - {name: shop, title: Shop, services: [shop]}
      - {name: backup, title: Backup, services: [backup]}
    groups:
      - {title: Services, components: [shop, backup]}
```

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  | `a-z0-9-` | 必填，页面地址是 `/status/NAME` |
| `title` |  | 最多 120 个字符 | 必填。一段文字，或每种语言一段：`{en: …, zh: …}`。其他文字字段也可以这样写 |
| `description` |  | 最多 1000 个字符 |  |
| `footer` |  | 最多 500 个字符 |  |
| `host` |  |  | 自定义域名，页面在 `/` |
| `default` | `false` |  | 显示在 Beacon 的 `/`，最多一个页面 |
| `languages` |  | `en`、`zh` | 默认语言在前 |
| `logo` |  | `https` 地址 |  |
| `components[].name` |  | `a-z0-9-` | 必填 |
| `components[].title` |  |  | 必填 |
| `components[].description` |  |  |  |
| `components[].services` |  | 监控项 ID | 与 `page` 二选一 |
| `components[].page` |  |  | 标签 `page` 是这个值的监控项 |
| `groups[].title` |  |  |  |
| `groups[].description` |  |  |  |
| `groups[].components` |  | 组件名称 | 每个组件最多在一个分组里 |
| `alerts` | 可用性告警 | 告警名称 | 哪些告警算作事件 |
| `notes` | `public` | `public`、`all` | 公开哪些备注：以 `public:` 开头的，或全部 |
| `pinned.title` |  | 最多 200 个字符 | 公告 |
| `pinned.body` |  | 最多 4000 个字符 |  |
| `pinned.style` | `info` | `info`、`warning`、`danger`、`success` |  |
| `show_cert_expiry` | `false` |  | 显示每个组件的证书剩余天数 |
| `refresh_seconds` | 300 | 30–86400 |  |
| `noindex` | `false` |  | 要求搜索引擎不收录 |
| `css` |  | 最多 16 KiB | 不能加载资源：不能有 `url(`、`@import` 和 `@font-face` |
| `links.home` |  | `https`、`http`、`mailto` | 还有 `links.docs`、`links.abuse`、`links.privacy` |
| `menu.title` |  |  | 页眉的菜单 |
| `menu.groups[].title` |  |  |  |
| `menu.groups[].links` |  | `{title, url}` |  |
| `analytics.provider` |  | `plausible`、`umami`、`matomo`、`google` |  |
| `analytics.site_id` |  |  | 网站在该服务中的标识 |
| `analytics.url` |  | `https` 地址 | 脚本地址（Plausible、Umami）或服务器地址（Matomo） |
| `brand` | `beacon` | `beacon`、`linkos`、`linkos-status`、`linkos-mirrors`、`openlinkos` |  |

## Docker 主机 {#docker-hosts}

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  | 最多 63 个 `a-z0-9-` | 必填 |
| `address` |  | `tcp://host:port` | 必填 |
| `tls` | `false` |  |  |
| `ca_file` |  |  | 在拨测节点的[密钥目录](monitors.md#secrets)里 |
| `cert_file` |  |  | 在拨测节点的[密钥目录](monitors.md#secrets)里 |
| `key_file` |  |  | 在拨测节点的[密钥目录](monitors.md#secrets)里 |
| `server_name` | 地址的主机名 |  |  |
| `ignore_tls` | `false` |  |  |
