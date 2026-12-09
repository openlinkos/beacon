---
sourceHash: sha256-b924783b
---

# 目录文件格式 {#the-catalogue}

目录文件和监控文件的格式，逐个字段列出，以及每一处修改无论从哪里进来都要通过的校验。

Beacon 监控什么放在它的数据库里，在控制台、经 API、MCP 和命令行修改。文件用于导入导出，也用于首次启动（[检测一个服务](../guide/monitoring.md#files-import-and-export)）。

API 和 MCP 收发的也是同样的形状，只是用 JSON。通不过的修改以 `config.invalid` 和原因拒绝，什么都不会变。

| 文件 | 放什么 |
| --- | --- |
| `catalog/*.yaml` | 目录：检测点位置、到期资源、状态页、Docker 主机 |
| `monitors/*.yaml` | 监控和标签颜色，放在 `monitors` 和 `tags` 下 |
| `targets/*.yaml`、`targets/modules.yml` | 只有导入会读：有监控之前的检测目标集合和模块，转换成监控（[有监控之前](#before-monitors)） |

三条规则贯穿所有文件：

- **不认未知字段。** 文件按严格模式读取：下表没有列出的字段会让整个文件校验失败，写错一个键不会悄悄溜过去。走 API 时，同样的检查拒绝 JSON 请求体里的未知字段。
- **一个目录可以有多个文件。** 目录下的每个 `*.yaml` 都会被读取，列表按文件名顺序合并。`catalog/locations.yaml`、`monitors/monitors.yaml` 是惯例，不是要求。
- **导入是全量的。** `beacon config import DIR` 让目录里的文件成为全部配置，文件里没有的条目会被删掉。先跑 `-dry-run` 看会改什么（[命令行](cli.md#beacon-config)）。

## 位置 {#locations}

```yaml
locations:
  - id: edge-1                         # internal: metrics, cards, configuration; the machine's name
    name: United States - Los Angeles  # public, for the status page: where and on which network, never which vendor
    region: overseas                   # overseas or mainland
    network: CN2 GIA
    address: edge-1.example.net        # CDN nodes: the node's address (a name or an IP) ...
    rotation: cdn.example.com          # ... and its cluster's DNS name
    standby: false                     # true: the node joins the rotation only when another fails
    probe:
      timeout: 30s                     # every probe here gets at least this long (at most 1m)
      retries: 1                       # a probe that fails without an answer is tried again at once (at most 2)
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `id` | 字符串 | 小写字母、数字和连字符，至多 63 个字符；不得重复。资源里若有同名的 `vps`，该位置只被期望报告到那天为止，到期当天整天仍算数。过了这一天，它的令牌不能再写入 |
| `name` | 字符串 | 必填，对外：在哪里、走什么网络，永远不写哪家厂商 |
| `region` | `overseas` 或 `mainland` | 必填；规则会比较两者 |
| `network` | 字符串 | 自由文本，与名字一起展示 |
| `address` | 字符串 | CDN 节点用；有 `rotation` 就必须有它 |
| `rotation` | 字符串 | 集群的 DNS 名，每分钟解析一次（[指标与告警规则](metrics.md)） |
| `standby` | 布尔 | 为 true：节点只在另一个节点故障时才加入轮换；需要 `rotation` |
| `probe.timeout` | 时长 | 该位置任何一次检测至少有这么多时间，0 到 `1m`（agent 的周期）；零表示沿用各模块的超时 |
| `probe.retries` | 0、1 或 2 | 没有得到应答的失败（`dns`、`connect`、`timeout`）立刻再试这么多次；有应答的失败从不重试 |

## 监控 {#monitors}

```yaml
monitors:
  - id: shop                    # 小写字母、数字、点、下划线和连字符
    name: Shop
    type: http                  # http、browser、tcp、ping、tailscale、dns、push、postgres、mysql、sqlserver、mongodb、redis、mqtt、rabbitmq、kafka、smtp、grpc、docker、snmp、radius、game、registry、git、rdap 或 group
    target: https://shop.example.com/healthz
    interval: 60                # 两次检测之间的秒数
    retries: 2                  # 连续失败多少次后，一个检测点才判定失败
    regions: [overseas]         # 或 locations: [edge-1, edge-2]；都不写就是所有检测点
    severity: critical
    tags: [{name: team, value: web}]
    channels: [ops-slack]
    cert_expiry_days: 14
    http:
      accepted_status: ["200-299"]
      keyword: ok
tags:
  - {name: team, color: "#2563eb"}
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `id` | 字符串 | 小写字母、数字、点、下划线和连字符，至多 63 字符；不得重复。不写时用名字生成。是监控的结果和告警的 `service` 标签 |
| `name`、`description` | 字符串 | 给人读的；至多 150 和 2000 字符 |
| `type` | 字符串 | 必填：`http`、`browser`、`tcp`、`ping`、`tailscale`、`dns`、`push`、`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`rabbitmq`、`kafka`、`smtp`、`grpc`、`docker`、`snmp`、`radius`、`game`、`registry`、`git`、`rdap` 或 `group` |
| `target` | 字符串 | `http` 或 `https` URL（`http`、`browser`、`registry`、`git`；`rabbitmq` 为第一个节点的管理 URL）、`host:port`（`tcp`、`grpc`）、主机（`ping`）、tailnet 节点的地址、MagicDNS 名称或主机名（`tailscale`）、名字（`dns`）、主机或 `host:port`（`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`kafka`、`smtp`、`snmp`、`radius`、`game`；各有默认端口）、容器的名称或 ID（`docker`）或域名（`rdap`）；`push` 和 `group` 没有 |
| `parent` | 字符串 | 它所属的 `group` 监控；分组不能成环 |
| `interval` | 秒 | 默认 60；至少 20，至多一天（`push` 监控至多 31 天） |
| `timeout` | 秒 | 默认 20，短于间隔，至多 120 |
| `retries`、`retry_interval` | 整数、秒 | 重试至多 10 次；重试间隔默认同检测间隔 |
| `resend_interval` | 整数 | 持续故障期间，每隔这么多次检测再提醒一次通知渠道；0 表示不提醒 |
| `locations`、`regions` | 列表 | 检测点 id，以及 `overseas` 或 `mainland`；都不写就是所有检测点。不指定 Docker 主机的 `docker` 监控必须写 `locations`（运行该容器的主机上的检测点），不接受 `regions` |
| `tags` | 列表 | 至多 20 个，每个是 `name` 加可选的 `value` |
| `channels` | 列表 | 通知渠道的 id |
| `paused`、`upside_down` | 布尔 | 不检测；失败算正常 |
| `cert_expiry_days` | 整数 | 证书（`rdap`：域名）到期前这么多天预警，至多 365；0 表示不预警 |
| `severity` | `critical`、`warning` 或 `info` | 告警的级别；默认 `critical` |
| `failure_domain`、`labels` | 字符串、映射 | 结果和告警上的更多标签，比如 `page` 和 `visibility`；至多 20 个，不能是 Beacon 自己设的 |
| `machine` | `name`、`registration` | 指定的机器；除 `push` 外都要写 `registration` |
| `ip_version` | `ip4` 或 `ip6` | 使用哪种地址 |
| `http`、`tcp`、`ping`、`dns`、`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`rabbitmq`、`kafka`、`smtp`、`grpc`、`docker`、`snmp`、`radius`、`game`、`registry`、`git`、`rdap` | 映射 | 该类型的设置，见[监控类型](../guide/monitoring.md#types)；其他类型的设置会被丢掉 |

标签的 `color` 是 `#rrggbb`。每个监控都编译成检测点读取的内容：一个检测目标和一个模块 `monitor-<id>`，放在目标集合 `all-monitors`、`<region>-monitors` 或 `<location>-monitors` 里。

## 资源 {#resources}

会到期的东西。只有名字、类别和日期；没有价格。

```yaml
resources:
  - {name: edge-1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `name` | 字符串 | 必填，不得重复 |
| `kind` | `vps`、`domain`、`cert`、`token` 或 `service` | 必填 |
| `expires` | 日期 | `YYYY-MM-DD` |
| `note` | 字符串 | 自由文本 |

导出为 `beacon_resource_expiry_timestamp_seconds{resource, kind}`。`ResourceExpiring` 提前 30 天警告、提前 7 天转紧急。与位置同名的 `vps` 同时约束那个位置（[位置](#locations)）。

## 状态页 {#status-pages}

状态页是目录的一部分，放在 `status_pages` 下，和其他条目一样被修改、版本化和导入。这里是字段。页面展示什么、完整示例，见[发布状态页](../guide/status-pages.md#define-your-own-page)。

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `name` | 字符串 | 小写字母、数字和连字符；不得重复；页面地址 `/status/<name>` |
| `title`、`description`、`footer` | 文本 | 一个字符串，或按语言各一份（`{en: …, zh: …}`）；title 必填，至多 120 字符；description 至多 1000；footer 至多 500 |
| `logo` | URL | 可选；页头图片的 `https` 地址 |
| `show_cert_expiry` | 布尔 | 可选；每个组件显示它的监控中最先到期的证书还剩多少天 |
| `pinned` | 公告 | 可选；`title`（至多 200 字符）、`body`（至多 4000）和 `style`：`info`（默认）、`warning`、`danger` 或 `success` |
| `refresh_seconds` | 整数 | 可选；在浏览器里打开的页面每隔多久重新读取一次，不整页刷新：30 到 86400，默认 300 |
| `noindex` | 布尔 | 可选；请搜索引擎不要收录页面、它的事故页、JSON 和订阅（`X-Robots-Tag` 和 `robots` meta 标签） |
| `css` | 文本 | 可选；页面自己的样式表，至多 16 KiB，不加载任何东西：不能有 `url(`、`image-set(`、`@import`、`@font-face`、反斜杠或 `<`（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| `host` | 主机名 | 可选；也以这个主机在 `/` 提供页面；不带端口、不带协议、不得与其他页重复 |
| `default` | 布尔 | 至多一页是 `default` |
| `brand` | `beacon`、`linkos`、`linkos-status`、`linkos-mirrors`、`openlinkos` | 穿哪套设计系统的品牌 |
| `languages` | 列表 | `en` 和 `zh`，各一次，第一个是默认 |
| `components` | 列表 | 至少一个；每个要有 `name` 和 `title`，以及 `services`（监控 id）或 `page`（监控上的 `page` 标签） |
| `groups` | 列表 | 可选的分组标题；每组只能列页面自己的组件，每个组件至多归入一组 |
| `alerts` | 告警名列表 | 哪些告警算事件；默认是可用性告警 |
| `notes` | `public` 或 `all` | 哪些备注作为更新发布：以 `public:` 开头的（默认）或全部 |
| `links`、`menu` | 链接 | 只接受 `https`、`http` 或 `mailto` 链接 |

## Docker 主机 {#docker-hosts}

`docker` 监控可以指定的、在 TCP 上监听的 Docker Engine（`docker: {host: build-1}`），用来代替各检测点自己主机上的 Engine（[在 Docker 主机上](../guide/monitoring.md#docker-hosts)）。

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `name` | 字符串 | 小写字母、数字和短横线，最多 63 个字符；不能重复 |
| `address` | `tcp://host:port` | 必填；从不是 Unix 套接字 |
| `tls` | 布尔 | 与 `docker --tlsverify` 一样，用 TLS 连接 Engine |
| `ca_file`、`cert_file`、`key_file` | 文件名 | 配合 `tls`：PEM 格式的 CA、客户端证书和私钥，放在各检测点的密钥目录里；`cert_file` 和 `key_file` 要一起写 |
| `server_name` | 主机名 | 配合 `tls`：Engine 证书上必须带的名称；默认是地址中的主机名 |
| `ignore_tls` | 布尔 | 配合 `tls`：不校验 Engine 的证书；此时不接受 `ca_file` |

指定了 Docker 主机的监控项会编译成探测协议 7 的模块，带上这台主机的地址和文件名。

## 检测结果 {#probe-results}

结果沿用 Blackbox Exporter 的指标名（`probe_success`、`probe_duration_seconds`、`probe_http_status_code`、`probe_ssl_earliest_cert_expiry`）。另有两个说明检测为什么失败（`probe_failure_info{reason}`）和试了几次（`beacon_probe_attempts`）。原因见[检测为什么失败](../guide/monitoring.md#reasons)。

`grpc` 检测还给出 `probe_grpc_status_code` 和 `probe_grpc_healthcheck_response{serving_status}`，和 Blackbox Exporter 一样；`docker` 检测给出 `probe_docker_container_state{state}`。`snmp` 检测的值是数字时给出 `probe_snmp_value`；`game` 检测给出 `probe_game_players` 和 `probe_game_max_players`；`tailscale` 检测给出 `probe_tailscale_latency_seconds` 和 `probe_tailscale_direct`（直连为 1，经 DERP 中继为 0）。

`password_file`、`bearer_token_file` 和其他 `*_file` 字段（HTTP 模块 `tls_config` 的 `ca_file`、`cert_file`、`key_file`，`oauth2` 的 `client_secret_file`，以及 Docker 主机的 `ca_file`、`cert_file`、`key_file`）写的是检测程序密钥目录里的文件名，比如 `git-password`，绝不是路径。目录是 `/etc/beacon-probe/secrets`，除非 `beacon-probe` 启动时带了 `-secrets-dir`。带路径分隔符或 `..`、绝对路径、控制字符的值会被拒绝（`config.invalid`）。所以有 `config:write` 也无法让检测点读取它机器上的任意文件。旧版 Beacon 交给检测点这样的模块时，检测点拒绝每一次要读它的检测，什么都不读。

## 有监控之前 {#before-monitors}

有监控之前，Beacon 读取检测目标集合（`targets/*.yaml`，Prometheus 文件服务发现格式的分组，集合名决定由哪些检测点检测）、Blackbox Exporter 格式的模块文件（`targets/modules.yml`）和目录里的心跳。导入仍然读这种布局；有监控的版本首次启动时，也会把数据库里原有的内容转换一次：

- 每个目标变成模块所说类型（`http`、`tcp`、`registry`、`git` 或 `rdap`）的监控，带上它的设置，从集合名指定的检测点检测（`all-…`、地区或检测点 id）；
- 只有一个目标的服务，用服务名做监控的 id；有多个目标的服务，每个目标一个监控，状态页组件会点名所有这些监控；
- 每个心跳变成 `push` 监控，名字做 id，`max_age` 做间隔，级别、描述和机器照搬。

再次转换同样的文件不会改动任何东西。修改里的一条说明会写出哪些没能原样转换。

## 校验 {#the-checks}

每一处修改无论从哪里进来，都要通过这些校验：写入、删除、导入或回退都一样。

| 校验 | 结果 |
| --- | --- |
| 文件或请求体里有未知字段 | 拒绝，`config.invalid`，什么都不会变 |
| 检测点、监控、资源或状态页列出两次 | 拒绝，`config.invalid` |
| 监控的目标与类型不符，或设置超出范围 | 拒绝，`config.invalid`，并写明字段 |
| 监控写了不存在的检测点、分组或 Docker 主机，或者删除了仍有监控指定的 Docker 主机 | 拒绝，`config.invalid` |
| `password_file`、`bearer_token_file` 或其他 `*_file` 字段不是纯文件名 | 拒绝，`config.invalid` |
| 代理的 URL 里带用户名或密码 | 拒绝，`config.invalid`，且不复述这个 URL |
| 指定了 SSH 通道没有的机器（写入；导入和回退接受） | 写入被拒绝，导入或回退附一条警告 |

通过的修改立即生效，不用重载，也不用重新部署检测程序。它成为历史里的一个版本，记着谁、什么时候、通过什么、为什么改的。这个版本可以回退。

警告不会拦住修改：指定的机器没有登记、状态页组件的监控不存在。改动的回答在 `warnings` 里列出这两类警告；`beacon config import DIR -dry-run` 也会打印它们，什么也不改。
