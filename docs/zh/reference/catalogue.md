---
sourceHash: sha256-29f639f5
---

# 目录文件 {#the-catalogue}

目录和监控项保存在 Beacon 的数据库里。文件用于导入、导出和首次安装（[监控服务](../guide/monitoring.md#files-import-and-export)）。

API 和 MCP 使用同样的字段，格式为 JSON。没有通过校验的修改会被拒绝，返回 `config.invalid` 和原因，不做任何改动。

| 文件 | 内容 |
| --- | --- |
| `catalog/*.yaml` | 目录：拨测节点、会到期的资源、状态页、Docker 主机 |
| `monitors/*.yaml` | 监控项和标签颜色，分别写在 `monitors` 和 `tags` 下 |
| `targets/*.yaml`、`targets/modules.yml` | 仅供导入：旧版的检测目标集合和模块，导入时转换成监控项（[旧版布局](#before-monitors)） |

- **不接受未知字段。** 出现下表没有列出的字段时，整个文件校验失败。通过 API 提交时同样拒绝未知字段。
- **一个目录可以有多个文件。** 读取目录下的每个 `*.yaml`，按文件名顺序合并列表。文件名没有要求，通常用 `catalog/locations.yaml` 和 `monitors/monitors.yaml`。
- **导入会替换全部配置。** 执行 `beacon config import DIR` 后，文件里没有的条目会被删除。先用 `-dry-run` 查看会改什么（[命令行](cli.md#beacon-config)）。

## 拨测节点 {#locations}

```yaml
locations:
  - id: edge-1                         # 内部使用：指标、卡片、配置；与机器同名
    name: United States - Los Angeles  # 公开，用于状态页：写地点和网络，不写服务商
    region: overseas                   # overseas 或 mainland
    network: CN2 GIA
    address: edge-1.example.net        # CDN 节点的地址（域名或 IP）
    rotation: cdn.example.com          # 所在集群的 DNS 名
    standby: false                     # true：只在其他节点故障时加入轮换
    probe:
      timeout: 30s                     # 每次检测至少等待这么久（最多 1m）
      retries: 1                       # 检测没有得到应答时立即重试的次数（最多 2）
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `id` | 字符串 | 小写字母、数字和连字符，最多 63 个字符，不能重复。资源里有同名的 `vps` 时，拨测节点在到期当天结束后停用，它的令牌不能再写入 |
| `name` | 字符串 | 必填，公开显示：写地点和网络，不写服务商 |
| `region` | `overseas` 或 `mainland` | 必填；告警规则会比较两个区域的结果 |
| `network` | 字符串 | 自由文本，与名称一起显示 |
| `address` | 字符串 | CDN 节点的地址；写了 `rotation` 时必填 |
| `rotation` | 字符串 | 集群的 DNS 名，每分钟解析一次（[指标](metrics.md)） |
| `standby` | 布尔 | 为 true 时是备用节点，只在其他节点故障时加入轮换；需要 `rotation` |
| `probe.timeout` | 时长 | 这个拨测节点每次检测的最短超时，0 到 `1m`（检测周期）；0 表示沿用各模块的超时 |
| `probe.retries` | 0、1 或 2 | 检测没有得到应答（`dns`、`connect`、`timeout`）时，立即重试的次数；得到应答的失败不重试 |

## 监控项 {#monitors}

```yaml
monitors:
  - id: shop                    # 小写字母、数字、点、下划线和连字符
    name: Shop
    type: http                  # http、browser、tcp、ping、tailscale、dns、push、postgres、mysql、sqlserver、mongodb、redis、mqtt、rabbitmq、kafka、smtp、grpc、docker、snmp、radius、game、registry、git、rdap 或 group
    target: https://shop.example.com/healthz
    interval: 60                # 两次检测之间的秒数
    retries: 2                  # 连续失败多少次后，一个拨测节点才判定失败
    regions: [overseas]         # 或 locations: [edge-1, edge-2]；都不写就是所有拨测节点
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
| `id` | 字符串 | 小写字母、数字、点、下划线和连字符，最多 63 个字符，以字母或数字开头，不能重复。不写时用名称生成。检测结果和告警的 `service` 标签就是它 |
| `name`、`description` | 字符串 | 名称和说明，最多 150 和 2000 个字符 |
| `type` | 字符串 | 必填：`http`、`browser`、`tcp`、`ping`、`tailscale`、`dns`、`push`、`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`rabbitmq`、`kafka`、`smtp`、`grpc`、`docker`、`snmp`、`radius`、`game`、`registry`、`git`、`rdap` 或 `group` |
| `target` | 字符串 | `http` 或 `https` URL（`http`、`browser`、`registry`、`git`；`rabbitmq` 为第一个节点的管理 URL）、`host:port`（`tcp`、`grpc`）、主机（`ping`）、tailnet 节点的地址、MagicDNS 名称或主机名（`tailscale`）、名字（`dns`）、主机或 `host:port`（`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`kafka`、`smtp`、`snmp`、`radius`、`game`；各有默认端口）、容器的名称或 ID（`docker`）或域名（`rdap`）；`push` 和 `group` 没有 |
| `parent` | 字符串 | 所属的 `group` 监控项；分组不能成环 |
| `interval` | 秒 | 默认 60；最少 20，最多一天（`push` 最多 31 天） |
| `timeout` | 秒 | 默认 20，间隔短于 25 秒时默认为间隔的五分之四；要短于间隔，最多 120 |
| `retries`、`retry_interval` | 整数、秒 | 最多重试 10 次；重试间隔默认与检测间隔相同，范围 20 到 86400 秒 |
| `resend_interval` | 整数 | 持续故障期间，过多少次检测再次发送通知，之后间隔翻倍，最长一天；最大 1000，0 表示不重复发送 |
| `locations`、`regions` | 列表 | 拨测节点 id，或 `overseas`、`mainland`；都不写表示所有拨测节点。没有指定 Docker 主机的 `docker` 监控项必须写 `locations`（运行该容器的主机上的拨测节点），不接受 `regions` |
| `tags` | 列表 | 最多 20 个，每个有 `name` 和可选的 `value` |
| `channels` | 列表 | 通知渠道的 id |
| `paused`、`upside_down` | 布尔 | 暂停检测；反转：检测失败算正常 |
| `cert_expiry_days` | 整数 | 证书（`rdap` 为域名）到期前多少天提醒，最多 365；0 表示不提醒。不写时 `rdap` 为 30，其他类型为 0 |
| `severity` | `critical`、`warning` 或 `info` | 告警的级别；默认 `critical` |
| `failure_domain`、`labels` | 字符串、映射 | 附加到结果和告警上的标签，例如 `page` 和 `visibility`；最多 20 个，不能与 Beacon 自己设置的标签重名 |
| `machine` | `name`、`registration` | 指定的机器；除 `push` 外都要写 `registration` |
| `ip_version` | `ip4` 或 `ip6` | 使用 IPv4 还是 IPv6 |
| `http`、`tcp`、`ping`、`dns`、`postgres`、`mysql`、`sqlserver`、`mongodb`、`redis`、`mqtt`、`rabbitmq`、`kafka`、`smtp`、`grpc`、`docker`、`snmp`、`radius`、`game`、`registry`、`git`、`rdap` | 映射 | 该类型的设置，见[监控项类型](monitors.md#types)；其他类型的设置会被忽略 |

标签的 `color` 写成 `#rrggbb`。每个监控项会编译成一个检测目标和一个模块 `monitor-<id>`，放在目标集合 `all-monitors`、`<region>-monitors` 或 `<location>-monitors` 里，供拨测节点读取。

## 资源 {#resources}

会到期的资源，只记录名称、类别和日期。

```yaml
resources:
  - {name: edge-1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
```

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `name` | 字符串 | 必填，不能重复 |
| `kind` | `vps`、`domain`、`cert`、`token` 或 `service` | 必填 |
| `expires` | 日期 | `YYYY-MM-DD` |
| `note` | 字符串 | 自由文本 |

导出为指标 `beacon_resource_expiry_timestamp_seconds{resource, kind}`。告警 `ResourceExpiring` 提前 30 天为 warning，提前 7 天转为 critical。

## 状态页 {#status-pages}

状态页写在 `status_pages` 下。页面内容和完整示例见[发布状态页](../guide/status-pages.md#define-your-own-page)。

| 字段 | 类型 | 规则 |
| --- | --- | --- |
| `name` | 字符串 | 小写字母、数字和连字符，不能重复；页面地址是 `/status/<name>` |
| `title`、`description`、`footer` | 文本 | 一个字符串，或每种语言一份（`{en: …, zh: …}`）；title 必填，最多 120 个字符；description 最多 1000；footer 最多 500 |
| `logo` | URL | 可选；页头图片的 `https` 地址 |
| `show_cert_expiry` | 布尔 | 可选；在每个组件上显示最先到期的证书还剩多少天 |
| `pinned` | 公告 | 可选；`title`（最多 200 个字符）、`body`（最多 4000）和 `style`：`info`（默认）、`warning`、`danger` 或 `success` |
| `refresh_seconds` | 整数 | 可选；打开的页面每隔多少秒更新一次内容，30 到 86400，默认 300 |
| `noindex` | 布尔 | 可选；要求搜索引擎不收录页面、事件页、JSON 和订阅（`X-Robots-Tag` 和 `robots` meta 标签） |
| `css` | 文本 | 可选；页面的自定义样式，最多 16 KiB，不能加载外部资源：不能有 `url(`、`image-set(`、`@import`、`@font-face`、反斜杠或 `<`（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| `host` | 主机名 | 可选；在这个主机名的 `/` 也提供页面；不带端口和协议，不能与其他页面重复 |
| `default` | 布尔 | 默认页面，最多一个 |
| `brand` | `beacon`、`linkos`、`linkos-status`、`linkos-mirrors`、`openlinkos` | 页面使用的品牌样式 |
| `languages` | 列表 | `en` 和 `zh`，不能重复，第一个是默认语言 |
| `components` | 列表 | 至少一个；每个要有 `name` 和 `title`，以及 `services`（监控项 id）或 `page`（监控项的 `page` 标签） |
| `groups` | 列表 | 可选；组件分组。只能列出本页的组件，每个组件最多归入一组 |
| `alerts` | 告警名列表 | 哪些告警显示为事件；默认是可用性告警 |
| `notes` | `public` 或 `all` | 哪些备注发布到页面：以 `public:` 开头的（默认），或全部 |
| `links`、`menu` | 链接 | 只接受 `https`、`http` 或 `mailto` 链接 |

## Docker 主机 {#docker-hosts}

通过 TCP 监听的 Docker Engine，供 `docker` 监控项指定（`docker: {host: build-1}`），代替拨测节点自己主机上的 Engine（[在 Docker 主机上](monitors.md#docker-hosts)）。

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
| `name` | 字符串 | 小写字母、数字和连字符，最多 63 个字符，不能重复 |
| `address` | `tcp://host:port` | 必填；不支持 Unix 套接字 |
| `tls` | 布尔 | 用 TLS 连接 Engine，与 `docker --tlsverify` 相同 |
| `ca_file`、`cert_file`、`key_file` | 文件名 | 启用 `tls` 时：PEM 格式的 CA、客户端证书和私钥，放在各拨测节点的密钥目录里；`cert_file` 和 `key_file` 要一起写 |
| `server_name` | 主机名 | 启用 `tls` 时：Engine 证书上的名称；默认是地址中的主机名 |
| `ignore_tls` | 布尔 | 启用 `tls` 时：不校验 Engine 的证书；此时不能写 `ca_file` |

指定了 Docker 主机的监控项需要支持检测协议 7 的拨测程序。

## 检测结果 {#probe-results}

检测结果使用 Blackbox Exporter 的指标名（`probe_success`、`probe_duration_seconds`、`probe_http_status_code`、`probe_ssl_earliest_cert_expiry`），另有失败原因 `probe_failure_info{reason}` 和尝试次数 `beacon_probe_attempts`。原因的含义见[失败原因](monitors.md#reasons)。

部分类型还有自己的指标：

- `grpc`：`probe_grpc_status_code` 和 `probe_grpc_healthcheck_response{serving_status}`；
- `docker`：`probe_docker_container_state{state}`；
- `snmp`：`probe_snmp_value`，值是数字时才有；
- `game`：`probe_game_players` 和 `probe_game_max_players`；
- `tailscale`：`probe_tailscale_latency_seconds` 和 `probe_tailscale_direct`（直连为 1，经 DERP 中继为 0）；
- `rdap`：`probe_domain_expiry_timestamp_seconds`；
- `dns`：`probe_dns_answer_rrs`，应答的记录数。

`password_file`、`bearer_token_file` 和其他 `*_file` 字段（HTTP 模块 `tls_config` 的 `ca_file`、`cert_file`、`key_file`，`oauth2` 的 `client_secret_file`，以及 Docker 主机的 `ca_file`、`cert_file`、`key_file`）填拨测节点密钥目录里的文件名，例如 `git-password`，不能填路径。目录是 `/etc/beacon-probe/secrets`，可以用 `beacon-probe` 的 `-secrets-dir` 修改。带路径分隔符或 `..`、绝对路径或控制字符的值会被拒绝（`config.invalid`）；拨测程序收到这样的模块时，也会拒绝执行检测。有 `config:write` 也不能让拨测程序读取这个目录以外的文件。

## 旧版布局 {#before-monitors}

引入监控项之前的版本使用检测目标集合（`targets/*.yaml`，Prometheus 文件服务发现格式，集合名决定由哪些拨测节点检测）、Blackbox Exporter 格式的模块文件（`targets/modules.yml`）和目录里的心跳。导入仍然支持这种布局；升级后首次启动时，也会把数据库里的旧配置转换一次：

- 每个目标转换成一个监控项，类型由模块决定（`http`、`tcp`、`registry`、`git` 或 `rdap`），拨测节点由集合名决定（`all-…`、区域或拨测节点 id）；
- 只有一个目标的服务，用服务名作为监控项 id；有多个目标的服务，每个目标转换成一个监控项，状态页组件会列出全部；
- 每个心跳转换成 `push` 监控项，名称作为 id，`max_age` 作为间隔，级别、描述和机器不变。

重复转换同样的文件不会产生改动。没能原样转换的内容写在这次修改的说明里。

## 校验 {#the-checks}

写入、删除、导入和回滚都要通过以下校验：

| 校验 | 结果 |
| --- | --- |
| 文件或请求体里有未知字段 | 拒绝，`config.invalid`，不做任何改动 |
| 拨测节点、监控项、资源、状态页或 Docker 主机重复 | 拒绝，`config.invalid` |
| 监控项的目标与类型不符，或设置超出范围 | 拒绝，`config.invalid`，并写明字段 |
| 监控项指定了不存在的拨测节点、分组或 Docker 主机，或者删除了仍有监控项使用的 Docker 主机 | 拒绝，`config.invalid` |
| `password_file`、`bearer_token_file` 或其他 `*_file` 字段不是纯文件名 | 拒绝，`config.invalid` |
| 代理的 URL 里带用户名或密码 | 拒绝，`config.invalid`，错误信息里不包含这个 URL |
| 指定的机器没有在堡垒机登记 | 写入时拒绝；导入或回滚时只给出警告 |

通过校验的修改立即生效，不需要重新部署拨测程序，并保存为**日志审计 › 变更记录 › 监控配置**里的一个版本，可以在那里回滚。

指定的机器没有登记，或状态页组件的监控项不存在时，只给出警告，不阻止修改。警告在应答的 `warnings` 里；`beacon config import DIR -dry-run` 也会打印警告，但不做修改。
