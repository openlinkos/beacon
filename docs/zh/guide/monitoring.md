---
sourceHash: sha256-01b29259
---

# 检测一个服务

读完这一页，你的一个服务会由你选的每个检测点来检测，由 Beacon 判断它是否故障，每次失败都带着原因。

监控说明检测什么、多久一次、从哪里检测、什么时候算故障、通知谁。每次修改先校验再生效，立即到达检测点（不用重新部署检测点），也都能撤销。按时上报的任务和会到期的东西在下一页：[推送监控与到期资源](heartbeats.md)。

**你需要：**

- 一个至少有一个检测点在上报的中心。新安装会从自身检查（[Beacon 自身的检测点](../self-hosting/probes.md#beacons-own-location)）；要添加更多，见[检测点](../self-hosting/probes.md)。
- 一个有 `config:write` 的控制台账号或凭据。读取需要 `status:read`。

参考部署里命令都通过 `docker exec beacon beacon …` 执行。

## 添加监控 {#add-an-http-monitor}

1. **在控制台打开监控项**，选择**添加监控**。
2. **选择类型，填写目标和名字。** 名字留空时取 URL 的主机名，或者目标本身。
3. **选择从哪里、多久检测一次**：检测点、检测间隔，以及连续失败多少次算故障。表单还会显示该类型自己的设置。
4. **保存。** 立即生效：一个间隔之内，监控页面就会有检测结果。

通过 API，用有 `config:write` 的凭据：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/monitors?note=the+shop" \
  -d '{"name": "Shop", "type": "http", "target": "https://shop.example.com/healthz",
       "interval": 60, "retries": 2, "http": {"keyword": "ok"}}'
```

应答里有这个监控、新的版本号和这次修改，修改也会回显到告警群。Agent 用 MCP 工具 `save_monitor`。不写 `id` 时，Beacon 用名字生成一个（`shop`）。id 是这个监控的结果、告警、状态页组件和静默共用的 `service` 标签。

**监控页面**显示它的状态、最近检测的条形图、24 小时、30 天和一年的可用率、按检测点的响应时间（一小时到一周）、每个检测点的最新结果和原因，以及它的状态变化。

- **可用率按时间算。** 每次检测代表从同一检测点上一次检测（或上一次推送）以来的时间，最多一个间隔。推送更频繁、重试更快，所占分量也不会超过它覆盖的时间。
- **克隆**得到一个暂停状态的副本，方便从它改起。多个监控可以一起暂停、恢复或删除。
- **清除统计数据**（**…** 菜单，需要 `config:write`）让数字从零开始，比如在你改了监控检测的内容之后。它清除可用率、最近的检测和它们的响应时间，以及状态变化。

清除后，现在的状态、每个检测点的最新结果和告警都不变，所以不会叫醒谁，也不会让告警恢复。检测点写入 VictoriaMetrics 的结果也保留，所以响应时间图（能读到时从那里读）和状态页 90 天的历史都不变。清除无法撤销。

清除记入审计日志（`monitor_clear_stats`）并回显到告警群；审计日志写不进去时，以 `audit.not_recorded` 拒绝。对应的 API 是 `DELETE /api/v1/monitors/{id}/stats`。它没有 MCP 工具，所以 Agent 清不掉人要回看的数据。

**指定一台机器。** 如果中断时值班人员应该登录某一台机器，把监控指定的机器（`machine`）设为它的 SSH 登记；这需要能访问那台机器。之后新触发的 `ServiceDown` 告警会链接到它。SSH 仍要求值班人员自己的账号和密钥。

## 监控类型 {#types}

| 类型 | 目标 | 什么算通过 | 它的设置 |
| --- | --- | --- | --- |
| `http` | `http` 或 `https` URL | 状态码在接受范围内（默认 `200-299`），设置了关键字或 JSON 查询时也要满足 | `http`：`method`、`headers`、`body`、`accepted_status`（状态码和范围，如 `200-299`、`301`）、`keyword`（加 `keyword_absent` 表示不能出现，加 `keyword_regex` 表示是正则表达式）、`json_query`（`path`、`operator`（`==`、`!=`、`<`、`<=`、`>`、`>=` 或 `contains`）、`value`）、`basic_auth`、`bearer_token_file`、`max_redirects`（默认 10，0 表示不跟随）、`ignore_tls`、`require_tls`，以及 `proxy_url`、`proxy_auth`、`tls_config`、`oauth2` 和 `ntlm`（[代理、客户端证书、OAuth 2 和 NTLM](#http-options)） |
| `browser` | `http` 或 `https` URL | 页面在超时前于真实的 Chromium 中加载完成，主文档的状态码在接受范围内（默认 `200-299`），设置了关键字时，页面脚本运行后的文字里有这个关键字 | `browser`：`accepted_status`、`keyword`（加 `keyword_absent` 表示不能出现，加 `keyword_regex` 表示是正则表达式）、`ignore_tls`、`viewport_width` 和 `viewport_height`（默认 1280×720）；`locations` 或 `regions` 须是检测点配有浏览器的那些（[真实浏览器里的页面](#browser)） |
| `tcp` | `host:port` | 端口接受连接 | `tcp`：`tls`、`ignore_tls`、`query_response`（依次 `send` 的行和 `expect` 的正则表达式） |
| `ping` | 主机名或地址 | ICMP echo 有回应 | `ping`：`packets`（1 到 10） |
| `tailscale` | tailnet 里的节点：它的 Tailscale 地址、MagicDNS 名称或主机名 | 节点回应了像 `tailscale ping` 那样经 tailnet 发出的 ping；每次检测都显示延迟，以及路径是直连还是经 DERP 中继 | 没有自己的设置；`locations` 或 `regions` 写主机加入了 tailnet 的检测点（[Tailscale ping](#tailscale)） |
| `dns` | 要解析的名字 | 名字能解析；给了 `expected` 时解析结果要是其中之一。按写下的名字查询，不会附加检测点的搜索域 | `dns`：`record_type`（`A`、`AAAA`、`CNAME`、`MX`、`NS`、`TXT`、`SRV`、`PTR`、`CAA` 或 `SOA`；CAA 记录可以按 `0 issue "letsencrypt.org"`、`issue letsencrypt.org` 或 `letsencrypt.org` 与 `expected` 匹配，SOA 记录按主名称服务器或完整内容匹配）、`resolver`（默认用各检测点自己的）、`expected` |
| `push` | 无 | 任务至少每个间隔上报一次 | 一个令牌，只显示一次（[推送监控](heartbeats.md)） |
| `postgres` | 主机，或 `host:port`（默认 5432） | 没有 `username` 时，服务器应答启动消息即可，要求输入密码也算。有 `username` 时，检测点登录并执行查询，给了 `expected` 时结果要与它相同 | `postgres`：`tls`、`ignore_tls`、`username`、`database`、`password_file`、`query`（默认 `SELECT 1`）、`expected`（第一行的第一个值） |
| `mysql` | 主机，或 `host:port`（默认 3306） | 没有 `username` 时，服务器发来握手包即可。有 `username` 时，检测点登录，ping 或查询成功，给了 `expected` 时结果要与它相同 | `mysql`：同 `postgres`；没有 `query` 时做一次 ping |
| `sqlserver` | 主机，或 `host:port`（默认 1433） | 没有 `username` 时，Microsoft SQL Server 应答 `PRELOGIN` 即可。有 `username` 时，检测点用 SQL Server 身份验证登录；给了 `query` 时执行查询，给了 `expected` 时结果要与它相同 | `sqlserver`：同 `postgres`；没有 `query` 时登录成功即可（[SQL Server](#more-services)） |
| `mongodb` | 主机，或 `host:port`（默认 27017） | 服务器对 `hello` 应答 `ok: 1`；设置了 `require_primary` 时还要是可写主节点；给了 `command` 时，命令应答 `ok: 1`；设置了 `json_query` 时它要成立 | `mongodb`：`tls`、`ignore_tls`、`require_primary`，`username`、`password_file` 和 `auth_source`（默认 `admin`），`command`（一个 JSON 对象）和 `database`（默认 `admin`），`json_query`（同 `http`） |
| `redis` | 主机，或 `host:port`（默认 6379） | `PING` 得到 `PONG`；设置了 `password_file` 时先登录 | `redis`：`tls`、`ignore_tls`、`username`（ACL 用户，需配合 `password_file`）、`password_file` |
| `mqtt` | 主机，或 `host:port`（默认 1883，使用 TLS 时 8883） | Broker 接受 MQTT 3.1.1 连接；设了 `topic` 时，超时前该主题上要来一条消息（保留消息会立刻收到），设了 `keyword` 就要包含它，设了 `json_query` 就要满足它 | `mqtt`：`tls`、`ignore_tls`、`username`、`password_file`、`topic`、`keyword`、`json_query` |
| `rabbitmq` | 第一个节点的管理 URL，如 `https://rabbit.example.com:15672` | 有一个节点的管理 API 对健康检查回答 `ok`：集群和节点本身都没有告警 | `rabbitmq`：`nodes`（其他节点的管理 URL，依次询问）、`username`（带 `monitoring` 标签）、`password_file`、`ignore_tls`（[RabbitMQ](#more-services)） |
| `kafka` | 一个 Broker：主机，或 `host:port`（默认 9092） | 有 Broker 应答；给了 `topic` 时，主题存在且每个分区都有 Leader；设置了 `produce` 时，还要成功写入一条消息 | `kafka`：`brokers`（其他 Broker，依次询问）、`topic`、`tls`、`ignore_tls`、`username`、`password_file` 和 `mechanism`（默认 `plain`，或 `scram-sha-256`、`scram-sha-512`）、`produce`、`message`（[Kafka](#more-services)） |
| `smtp` | 主机，或 `host:port`（默认 25，`tls` 时 465） | 服务器以 220 问候，并以 2xx 应答 `EHLO`；要求时先完成 `STARTTLS` | `smtp`：`starttls`（服务器必须提供）、`tls`（一开始就用 TLS）、`ignore_tls` |
| `grpc` | `host:port` | 标准健康检查服务 `grpc.health.v1.Health/Check` 返回 `SERVING` | `grpc`：`service`（默认检查整个服务器）、`plaintext`（用明文 HTTP/2，即 h2c，而不是 TLS）、`ignore_tls`、`metadata`（作为请求头发送：键用小写，不能是 `grpc-…`） |
| `docker` | 容器的名称或 ID | 容器正在运行（在检测它的每个检测点自己的主机上，或在指定的 Docker 主机上）；容器配置了健康检查时，还要是健康的 | `docker`：`host`，一台 [Docker 主机](#docker-hosts)；不指定时，`locations` 写运行该容器的主机上的检测点（[Docker 容器](#docker)） |
| `snmp` | 主机，或 `host:port`（默认 UDP 161） | 代理给出该 OID 的值；设置了条件时，值要满足条件 | `snmp`：`version`（`1`，默认 `2c`，或 `3`）、`community_file`（v1 和 v2c；不给时用 `public`）、`oid`、`operator`（同 `json_query`）和 `expected`；v3 还有 `username`、`auth_protocol` 和 `auth_password_file`、`priv_protocol` 和 `priv_password_file`、`context_name`（[SNMP](#more-services)） |
| `radius` | 主机，或 `host:port`（默认 UDP 1812） | 服务器对 Access-Request 回答 Access-Accept | `radius`：`username`、`password_file`、`secret_file`（共享密钥）、`nas_identifier`（默认 `beacon-probe`）、`called_station_id`、`calling_station_id`（[RADIUS](#more-services)） |
| `game` | 主机，或 `host:port` | 游戏服务器应答状态查询；每次检测都显示在线人数和人数上限 | `game`：`protocol`：`minecraft`（Java 版，默认 TCP 25565 或该域名的 SRV 记录）、`bedrock`（Minecraft 基岩版，UDP 19132）、`source`（Source 引擎的 A2S_INFO，UDP 27015）、`quake3`（id Tech 3 的 `getstatus`，UDP 27960）或 `fivem`（FiveM 和 RedM，TCP 30120 上的 HTTP）（[游戏服务器](#more-services)） |
| `registry` | 镜像仓库的 `https` URL | 仓库能给出镜像的 manifest | `registry`：`repository`、`reference`、`username`、`password_file` |
| `git` | 仓库的 `https` URL | 仓库返回它的 refs | `git`：`username`、`password_file` |
| `rdap` | 域名 | 域名已注册；读出它的到期时间 | `rdap`：`server`（默认 `https://rdap.org`） |
| `group` | 无 | 组里（`parent`）的每个监控都正常 | 有一个成员故障或部分故障，组就算故障 |

每种类型都有：

- `name`、`description` 和 `tags`（名字加可选的值，如 `team: web`；每个标签的颜色统一设置一次）；
- `interval`（两次检测之间的秒数，默认 60，至少 20）、`timeout`（默认 20 秒，要短于间隔）、`retries` 和 `retry_interval`；
- `locations` 和 `regions`：[从哪里检测](#targets)；
- 告警用的 `severity`（默认 `critical`，或 `warning`、`info`）、`failure_domain` 和 `labels`；
- `channels`，即接收它通知的[通知渠道](#channels)，以及 `resend_interval`；
- `paused`、`upside_down`、`cert_expiry_days`、`ip_version`，以及它所属的分组 `parent`。

**IPv4 还是 IPv6**（`ip_version`；表单里是**检测位置**下的 **IP 版本**）。检测点连接目标的 IPv4 地址；目标没有 IPv4 地址时连接 IPv6 地址。`ip4` 或 `ip6` 只用这一类地址：目标没有这类地址时以 `dns` 失败。`dns`、`browser`、`tailscale`、`push` 和 `group` 监控没有这一项，问各检测点自己主机的 `docker` 监控也没有。

**密钥从不写进监控。** 密码、令牌、私钥、SNMP 团体名和 RADIUS 共享密钥都是各检测点密钥目录（默认 `/etc/beacon-probe/secrets`）里的文件。`password_file`、`bearer_token_file` 和其他 `*_file` 设置只写文件名。带路径的值以 `config.invalid` 拒绝，所以有 `config:write` 也无法让检测点读取别的文件。

**数据库、消息 Broker 和邮件服务器**用它们自己的协议检测，检测点上不装任何驱动。给检测点单独建一个账号，权限只够登录和执行查询。

- **TLS。** 设置 `tls` 后，PostgreSQL 和 MySQL 在协议里请求 TLS；服务器不提供时以 `tls` 失败。和 HTTPS 一样，`cert_expiry_days` 会提醒证书到期。
- **PostgreSQL** 用 SCRAM-SHA-256 或 MD5 登录。明文密码只在 TLS 上发送；服务器在明文连接上要明文密码时，以 `auth` 失败。
- **MySQL 和 MariaDB** 用 `mysql_native_password` 或 `caching_sha2_password` 登录。后者需要密码本身时，检测点通过 TLS 发送；没有 TLS 时，用服务器的 RSA 公钥加密后发送（和 `mysql --get-server-public-key` 一样）。线路上有人可能冒充服务器时，请使用 TLS。
- **MongoDB** 询问 `hello`，它不需要登录。给了 `username` 时，检测点接着用 SCRAM-SHA-256 登录 `auth_source`（默认 `admin`）；服务器只提供 SCRAM-SHA-1 时用它。登录被拒绝，或服务器证明不了自己也知道密码，以 `auth` 失败。密码按原样发送，不做 SASLprep。
  - `command` 是一个 JSON 对象，第一个键是命令名（`{"serverStatus": 1}`），在 `database`（默认 `admin`）上执行。应答不是 `ok: 1` 时以 `banner` 失败。键保持原有顺序；整数写成 `int32`，超出范围写成 `int64`，`{"$numberLong": "…"}` 也写成 `int64`。
  - `json_query` 和 HTTP 一样，检查命令应答（或 `hello` 应答）里的一个值。日期读作 RFC 3339（`2026-12-03T09:30:00Z`），ObjectId 读作十六进制，二进制数据读作 base64，decimal 读作文本。整个拿来比较的文档或数组写成 JSON，最多 1 MiB。应答最多读 16 MiB。
  - `username`、`command` 和 `json_query` 需要第五版检测协议（[从哪里检测](#targets)）。
- **SMTP** 读取问候语并发送 `EHLO`。不发邮件，也从不登录。
- **SQL Server、RabbitMQ、Kafka、SNMP、RADIUS 和游戏服务器**有[它们自己的一节](#more-services)。
- **监控页面**会说明检测方式：是否用 TLS、以哪个用户登录、执行的查询和预期的值。

**gRPC** 监控像 `grpc_health_probe` 那样调用标准健康检查服务。调用走 TLS，`cert_expiry_days` 会提醒证书到期；`plaintext` 改用明文 HTTP/2（h2c），服务器必须不经升级直接接受。

- 没有健康检查服务时以 `grpc_unimplemented` 失败；服务器不认识所问的 `service` 时以 `grpc_not_found` 失败。
- 其他不是 `OK` 的状态以 `grpc_` 加状态名失败；返回的不是 `SERVING` 时以 `not_serving` 失败。

**Ping** 不需要额外的软件。系统允许时用非特权 ICMP 套接字（Linux 上在 `net.ipv4.ping_group_range` 范围内的用户、macOS、BSD），否则用原始套接字，这需要 root 或 `CAP_NET_RAW`。两者都打不开时，检测以 `config` 失败并说明原因。

### 代理、客户端证书、OAuth 2 和 NTLM {#http-options}

`http` 监控可以经代理访问、出示客户端证书、信任自己的 CA，以及用 OAuth 2 或 NTLM 登录。这些设置沿用 Prometheus Blackbox Exporter 的名字。在控制台表单里，它们在**认证**和**代理**下面，CA 文件和服务器名称在 **HTTP 请求**下面。

```json
"http": {
  "proxy_url": "socks5h://proxy.example.com:1080",
  "proxy_auth": {"username": "probe", "password_file": "proxy-password"},
  "tls_config": {"ca_file": "internal-ca.pem", "cert_file": "probe.pem", "key_file": "probe-key.pem", "server_name": "api.example.com"},
  "oauth2": {"client_id": "beacon", "client_secret_file": "oauth-secret", "token_url": "https://auth.example.com/oauth/token",
             "scopes": ["health:read"], "endpoint_params": {"audience": "https://api.example.com"}}
}
```

- **`proxy_url`**：`http://`、`https://`、`socks5://` 或 `socks5h://` 代理；用 SOCKS 5 时两种写法都由代理解析名字。用户名和密码写在 `proxy_auth`（`username`、`password_file`）里，不写在 URL 里。
  - 连不上代理，或代理拒绝检测点，以 `proxy` 失败。代理连不上目标时以 `connect` 失败。
  - `https://` 代理的证书用检测点自己的根证书校验；监控的 TLS 设置只用于目标。
- **`tls_config`**：`cert_file` 和 `key_file` 是 PEM 格式的客户端证书和私钥，用于双向 TLS（两个都给，或者同一个文件写两次）。`ca_file` 代替系统自带的 CA。`server_name` 是证书上应有的名称（也作为 SNI 发送），用于 URL 写的是地址或另一个主机名的情况。任何一方 TLS 出错都以 `tls` 失败。
- **`oauth2`**：客户端凭据授权。检测点以 `client_id` 的身份、用 `client_secret_file` 里的密钥向 `token_url` 申请令牌，再作为 Bearer 令牌发送。
  - 先用 HTTP Basic 认证，不行再把 id 和密钥放进请求体。没有 `client_secret_file` 时只发送 id，用于凭证书识别客户端的服务器。`scopes` 和 `endpoint_params`（如 `audience`）随请求发送。
  - 令牌沿用到到期前 30 秒（应答没说何时到期时沿用 5 分钟）；目标返回 401 时重新申请一次。
  - 访问令牌端点也经过监控的代理、同样信任 `ca_file`，它要求时出示客户端证书。令牌端点没给出令牌时以 `oauth2` 失败，并且不会访问目标。
- **`ntlm`**：用 NTLMv2 登录，即 IIS、Exchange 或 SharePoint 的 Windows 身份验证，代替 `basic_auth`、`bearer_token_file` 和 `oauth2`：

  ```json
  "http": {"ntlm": {"username": "probe", "password_file": "ntlm-password", "domain": "EXAMPLE", "workstation": "PROBE-FRA"}}
  ```

  - 用户名写成 `EXAMPLE\probe` 时可以不写 `domain`；`workstation` 是检测点报给服务器的本机名称，也可以不写。
  - 检测点在同一个 HTTP/1.1 连接上应答服务器的质询；密码不会在网络上传输。重定向到同一主机时再次登录，到别的主机时照样跟随，但不登录。
  - 登录被拒绝、服务器不提供 NTLM（只有 Basic 或只有 Negotiate），或者握手中途关闭连接，都以 `auth` 失败；检测点的日志会说明是哪一种。不支持 NTLMv1、Kerberos 和扩展保护（通道绑定，IIS 默认不开启）。
- **这些文件**放在各检测点的密钥目录里，只写文件名。检测点每次检测都重新读取，所以续期后的证书从下一次检测起生效。

这些设置需要第五版检测协议（[从哪里检测](#targets)）。

### SQL Server、RabbitMQ、Kafka、SNMP、RADIUS 和游戏服务器 {#more-services}

这些类型需要第五版检测协议（[从哪里检测](#targets)），检测点上不多装任何东西。SNMP、RADIUS 和 Source 引擎的查询走 UDP：每秒重发一次请求，直到超时；端口关闭时以 `connect` 失败。

- **SQL Server** 说 TDS 7.4，用 SQL Server 身份验证登录。
  - 设置了 `tls` 时，整个连接加密，并检查证书（设置了 `ignore_tls` 时不检查）；证书到期时间也是结果之一。没有 `tls` 时，按服务器的要求加密（不加密、只加密登录或全部加密），不检查证书，和 SQL Server 自己的客户端一样。
  - 登录被拒绝时以 `auth` 失败；数据库打不开、查询失败时以 `banner` 失败。
  - 查询的第一个值支持整数、`bit`、`real`、`float`、`decimal` 和字符类型。其他类型在给了 `expected` 时以 `protocol` 失败：请转成文本再查（`CAST(created AS nvarchar(30))`）。给了 `expected` 而没有 `query` 时执行 `SELECT 1`。
  - 不支持 Windows 和 Microsoft Entra 登录、命名实例（请改写实例的端口）以及 TDS 8 的严格加密。
- **RabbitMQ** 和 Uptime Kuma 一样，通过管理插件的 HTTP API、用带 `monitoring` 标签的用户检测。
  - 检测点在目标所在节点上询问 `/api/health/checks/alarms` 和 `/api/health/checks/local-alarms`，前面的失败时再依次问 `nodes` 里的节点，每个节点平分剩下的时间。
  - 有内存或磁盘告警时以 `alarm` 失败；用户被拒绝或没有该标签时以 `auth` 失败；RabbitMQ 早于 3.8.10（没有健康检查）时以 `http_status` 失败。
- **Kafka**：先问目标，再依次问 `brokers` 要元数据，每个 Broker 平分剩下的时间。询问主题绝不会创建它。
  - 给了 `topic` 时，主题必须存在且每个分区都有 Leader，否则以 `topic` 失败。不给时有 Broker 应答即可。
  - 设置了 `produce` 时，检测点还会向 0 号分区写入一条内容为 `message`（默认 `beacon-probe`）的消息，它的 Leader 必须接收（需要 Kafka 0.11 或更新）。不该有人写入的主题，不要打开它。
  - `username` 按 `mechanism` 用 SASL 登录：`plain`（默认）、`scram-sha-256` 或 `scram-sha-512`。用 SCRAM 时密码不经过网络，Broker 必须证明自己也知道密码；被拒绝以 `auth` 失败。除非 Broker 在自己专用的网络里，`plain` 只和 `tls` 一起用。不支持 OAUTHBEARER、AWS IAM 和 Kerberos。
- **SNMP** 用 v1、v2c 或 v3 读取一个 OID。
  - v1 和 v2c 从 `community_file` 读团体名（不给时为 `public`）。代理会丢掉团体名不认识的请求，所以团体名错误表现为 `timeout`。
  - v3 以 `username` 登录。`auth_protocol`（`MD5`、`SHA`、`SHA224`、`SHA256`、`SHA384` 或 `SHA512`）加 `auth_password_file` 做认证（authNoPriv）；`priv_protocol`（`DES`，或表示 AES-128 的 `AES`）加 `priv_password_file` 还会加密（authPriv）；两者都不给为 noAuthNoPriv。`context_name` 指定非默认的上下文。密码至少 8 个字符；不支持 AES-192 和 AES-256。
  - 用户不存在、认证密码错误、用户不允许使用该安全级别，或应答通不过认证，以 `auth` 失败；上下文不存在以 `banner` 失败。加密密码错误通常表现为 `timeout`。
  - 设置了 `operator`，或只给了 `expected`（即 `==`）时，值必须满足条件（两边都是数字时按数字比较），否则以 `value` 失败。没有这个 OID 时以 `no_such_object` 失败。
  - 数字按数字显示（`TimeTicks` 以百分之一秒为单位），文本按文本显示，其他字节用十六进制显示。数字还会记为 `probe_snmp_value`，可以画图或写规则。
- **RADIUS** 发送 Access-Request，带上密码（PAP，按 RFC 2865 隐藏）、Message-Authenticator，以及设置了的 `called_station_id` 和 `calling_station_id`，要求返回 Access-Accept。服务器必须把每个检测点的地址登记为客户端，使用 `secret_file` 里的密钥。
  - Access-Reject，或用别的密钥签名的回答，以 `auth` 失败；Access-Challenge（服务器要的不止密码）以 `banner` 失败。密钥错误也可能表现为 `timeout`。
- **游戏服务器**按游戏自己的服务器列表那样查询：`minecraft`（Java 版的服务器列表查询）、`bedrock`（基岩版的 RakNet unconnected ping）、`source`（A2S_INFO，Counter-Strike、Team Fortress 2、Garry’s Mod、Rust 等众多游戏都会应答）、`quake3`（`getstatus`，Quake III Arena、OpenArena、Urban Terror、Wolfenstein: Enemy Territory、Call of Duty 1 到 4 等 id Tech 3 游戏都会应答）或 `fivem`（FiveM 或 RedM 服务器的 `/info.json` 和 `/players.json`）。每次检测都显示在线人数和人数上限，并记为 `probe_game_players` 和 `probe_game_max_players`；不公开玩家列表的 FiveM 服务器算正常，只是不显示人数。不支持其他游戏自己的协议。`bedrock`、`quake3` 和 `fivem` 需要探测协议 7（[从哪里检测](#targets)）。

### Docker 容器 {#docker}

`docker` 监控向 Docker Engine 询问某个容器是否在运行：问各检测点自己主机上的 Engine，或者问一台 [Docker 主机](#docker-hosts)，即 Beacon 列表里一个在 TCP 上监听的 Engine。两种情况下检测点都只发一个请求：`GET /containers/{name}/json`。

- **正常**：容器正在运行（没有暂停、也不在重启）；配置了健康检查时还要是健康的。
- **故障**：`not_found`（没有这个容器）、`not_running`（已退出、暂停或正在重启）或 `unhealthy`（健康检查显示 `starting` 或 `unhealthy`）。
- **从哪里检测**：问各检测点自己的主机时，只能写 `locations`，不能写 `regions`，因为没有运行这个容器的主机会认为它不存在。问 Docker 主机时，任何检测点或区域都可以，也可以不写（所有检测点）。

#### 在各检测点自己的主机上

检测点自己问哪个 Engine，由检测点自己设置，从不由中心决定：`beacon-probe -docker-host`，默认 `unix:///var/run/docker.sock`；Engine 或套接字代理在 TCP 上监听（不带 TLS）时用 `tcp://127.0.0.1:2375`。没有访问权限时，以 `connect`（这个地址上没有东西）或 `config`（检测点无权打开套接字）失败。

**把 Docker 套接字交给检测点之前**，先弄清楚这意味着什么：

- **能访问套接字就等于主机上的 root。** 能写这个套接字的人就能启动特权容器。把 `beacon-probe` 用户加进 `docker` 组，就把这个能力交给了检测点，以及任何接管了它的人。
- **检测点只读。** 它只发 `GET /containers/{name}/json`，并检查容器名（只能是字母、数字、点、短横线和下划线）。返回内容包括容器的环境变量；检测点只保留状态，不会把其他内容发给中心。
- **有 `config:write` 的人**仍然可以知道某个名字的容器在那台主机上是否存在、是否在运行。

所以给检测点一个**只允许查看容器的套接字代理**，并且只监听回环接口。比如用 nginx：

```nginx
server {
  listen 127.0.0.1:2375;
  location ~ ^(/v[0-9.]+)?/containers/[A-Za-z0-9][A-Za-z0-9_.-]*/json$ {
    limit_except GET { deny all; }
    proxy_pass http://unix:/var/run/docker.sock;
  }
  location / { return 403; }
}
```

然后用 `-docker-host tcp://127.0.0.1:2375` 启动检测点（用参考部署的 unit 时，在 `/etc/beacon-probe/agent.env` 里写 `BEACON_PROBE_DOCKER_HOST=tcp://127.0.0.1:2375`）并重启。允许 `/containers` 下所有 `GET` 的通用代理也会返回日志、从容器里拷出文件；请把它限制在 `/json`。如果改为直接读 Engine 自己的套接字，unit 还需要套接字所属的组（`systemctl edit beacon-probe`，`SupplementaryGroups=docker`）。

#### 在 Docker 主机上 {#docker-hosts}

Docker 主机是一个在 TCP 上监听的 Engine，写法同 `DOCKER_HOST=tcp://…`，通常带 TLS 和客户端证书（`dockerd --tlsverify`）。可以在控制台的 **Docker 主机** 里添加，也可以用 `PUT /api/v1/config/docker_hosts/{name}`，或者写进目录文件：

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem       # 各检测点密钥目录中的文件，写文件名
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

然后在监控项表单的 **Docker 主机** 里选择它（`docker: {host: build-1}`）。检测这个监控项的每个检测点都会去问这个 Engine。

- **TLS 的用法与 `docker --tlsverify` 相同。** 检测点用 `ca_file`（不填时用检测点自带的根证书）校验 Engine 的证书，证书上须带 `server_name`（不填时为地址中的主机名）；设了 `ignore_tls` 则不校验。检测点出示 `cert_file` 和 `key_file` 里的客户端证书。这些都是各检测点[密钥目录](../reference/catalogue.md#probe-results)中的文件名，和 HTTP 监控的客户端证书一样：把 Docker 客户端用的三个文件（`ca.pem`、`cert.pem`、`key.pem`）复制到检测这个监控项的每个检测点上。私钥留在检测点的机器上；Beacon 的数据库只保存文件名，任何应答和日志都不会显示文件内容。
- **Docker 主机从不是 Unix 套接字。** 检测点打开哪个套接字仍由检测点的运维人员决定，所以有 `config:write` 的人没法让检测点打开它所在机器上的套接字。
- **修改 Docker 主机**会立即改变所有指定它的监控项。有监控项指定它时，Beacon 拒绝删除它。
- **Engine 信任的客户端证书在 Engine 上什么都能做**，和套接字一样。条件允许时，改为在 Engine 前面放上文那个只允许查看容器的代理，用 TLS 和 `ssl_verify_client on` 监听，把这个代理作为 Docker 主机。

检测点问不到 Engine 时，检测会失败并说明原因：`dns` 或 `connect`（这个地址上没有 Engine，详情里写着地址）、`timeout`、`tls`（Engine 的证书校验不通过，或者 Engine 拒绝了检测点的证书）、`config`（密钥目录里缺文件，或者文件不是 PEM 格式的证书和私钥）、`http_status`（Engine 启用了 TLS，却没有用 TLS 去问）。Engine 证书的到期时间和 HTTPS 一样会记录下来，所以 `cert_expiry_days` 会在它到期前提醒。低于协议 7 的检测点拿不到这个监控项，也不会为它上报任何结果。

### Tailscale ping {#tailscale}

`tailscale` 监控像 `tailscale ping` 一样 ping 你 tailnet 里的一个节点，从它的每个检测点发出，这些检测点的主机都要加入了这个 tailnet。这是 Tailscale 自己的 ping，由节点上的 `tailscaled` 直接回应，所以不管节点的防火墙放行什么，它都能说明节点经 tailnet 是否可达。

- **目标**：节点的 Tailscale 地址（`100.101.102.103`）、MagicDNS 名称（`nas.tail1234.ts.net`）或主机名（`nas`），与 `tailscale status` 列出的一致。
- **正常**：在超时之内收到 pong。pong 的延迟就是响应时间，每次检测都会注明 pong 是**直连**来的还是**经中继**（DERP 或对等中继）来的；`probe_tailscale_direct` 为 1 或 0，可以写进告警规则，`probe_tailscale_latency_seconds` 是延迟。路径经中继时，检测点会像 `tailscale ping` 等待直连那样，每隔一秒再 ping 最多两次。
- **故障**：`no_reply`（超时之前没有 pong）、`dns`（没有这个名字的节点）、`connect`（没有这个地址的节点）或 `tailscale`（检测点所在主机没有 Tailscale、Tailscale 没有运行，或者拒绝了检测点）。
- **从哪里检测**：`locations` 或 `regions` 写主机加入了 tailnet 的检测点。中心所在主机加入了 tailnet 时，Beacon 自己的检测点也可以。

Beacon 里不用设置任何与 Tailscale 有关的东西：每个检测点问的都是自己主机上的 Tailscale。它通过 Unix 套接字访问 `tailscaled` 的本地 API：Linux 上是 `/var/run/tailscale/tailscaled.sock`，macOS 上开源版 `tailscaled` 是 `/var/run/tailscaled.socket`，或者是 `beacon-probe -tailscale-socket` 指定的套接字（用参考部署的 unit 时，在 `/etc/beacon-probe/agent.env` 里写 `BEACON_PROBE_TAILSCALE_SOCKET`）。`tailscaled` 允许任何本地用户 ping 和读取状态，所以检测点不需要 root、不需要加入什么组，也不需要自己的密钥；在容器里运行的检测点需要把这个套接字挂载进去。没有套接字时（例如 Windows，或者 macOS 上的应用版），检测点改为运行它在 PATH 里找到的 `tailscale` 命令，发同样的 ping。检测点只发 ping，不会改动 Tailscale 的任何东西。

### 真实浏览器里的页面 {#browser}

`browser` 监控在每个检测点的真实 Chromium 里加载页面，连同页面脚本一起运行，和 Uptime Kuma 的浏览器引擎监控一样。普通 HTTP 请求判断不了的页面用它：内容由脚本填充的页面，或者脚本运行之后才显示出错的页面。

```json
{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/", "locations": ["edge-1", "edge-2"],
 "timeout": 30, "browser": {"keyword": "Add to basket", "viewport_width": 390, "viewport_height": 844}}
```

- **怎样算通过。** 主文档的状态码在接受范围内（默认 `200-299`），页面在超时前触发 load 事件；设置了 `keyword` 时，脚本运行后的页面文字里要有它。`keyword_absent` 和 `keyword_regex` 与 `http` 相同。
- **什么时候读文字**：load 事件之后，页面网络安静半秒时（最多等五秒）读一次；必须出现的关键字还没出现时，每秒再读一次。
- **响应时间**就是加载时间：从请求页面到它的 load 事件。
- **每次检测**都打开一个新的浏览器上下文，不带 Cookie 和缓存，使用给定的视口（默认 1280×720，最大 1920×1080）。`ignore_tls` 接受任何证书。没有 `ip_version`，也没有自己的请求头、凭据或代理。
- **从哪里检测**：检测点配有浏览器的那些 `locations` 或 `regions`。需要第六版检测协议（[从哪里检测](#targets)）。

失败原因：`dns`、`connect`、`timeout`、`tls`、`redirects` 和 `proxy` 来自 Chromium 的网络错误，`timeout` 也表示页面没能按时加载完。`http_status` 是状态码不被接受；`body` 是关键字没出现；`keyword` 是不该出现的关键字出现了。`browser` 表示检测点没有浏览器，或者连不上、驱动不了它，所以浏览器坏了绝不会被当成网站坏了。

**浏览器所见。** 检测失败时，检测点把浏览器停下时视口的截图发给 Beacon（JPEG，最大 1 MiB）。持续失败期间每五分钟再发一张，恢复通过时发一张，通过期间每小时发一张。

对每个检测点，Beacon 保留最近一次失败和最近一次通过的截图，最多 30 天，前提是这个监控和检测点仍在用浏览器检测这个页面。网关收不下的截图不会留着以后再发。在这些地方查看：

- **控制台**：监控页面的**浏览器所见**；告警页面显示在告警时间窗口内拍下的截图。
- **API**：`GET /api/v1/monitors/{id}` 在 `screenshots` 下列出它们，每张带图片的 `url`：`GET /api/v1/monitors/{id}/screenshots/{location}/failure`（或 `success`），需要 `status:read`。
- **告警的证据**：`get_alert` 列出告警时间窗口内的截图，时间线里每张都有一条 `screenshot` 事件。
- **Agent**：MCP 工具 `get_monitor` 加 `screenshot: "failure"`（用 `location` 选哪个检测点的），回答里带着这张图片。

**给检测点配一个浏览器。** 检测点自己没有浏览器；它通过 DevTools 协议驱动配给它的浏览器。在检测点上设置，绝不由中心决定：`beacon-probe -browser`，用参考部署的 unit 时则在 `/etc/beacon-probe/agent.env` 里设 `BEACON_PROBE_BROWSER`。取值是下面两种之一：

- `http://127.0.0.1:9222`：用 `--remote-debugging-port=9222` 启动的 Chromium。每次检测前，检测点向它询问 DevTools 地址（`/json/version`）。Chromium 只回答用 IP 地址或 `localhost` 发来的询问，不回答用主机名发来的。
- `ws://…` 或 `wss://…`：浏览器的 DevTools WebSocket 本身，例如浏览器服务提供的地址。

浏览器需要几百 MB 内存，页面复杂时更多：把它放在内存充裕的主机上，和检测点在一起，或者放在检测点能访问的机器上。用 Docker 时，[browserless](https://github.com/browserless/browserless) 可以运行一个：

```bash
docker run -d --name chromium --restart unless-stopped -p 127.0.0.1:3000:3000 \
  -e TOKEN=a-long-random-token -e CONCURRENT=4 ghcr.io/browserless/chromium
```

检测点设 `BEACON_PROBE_BROWSER=ws://127.0.0.1:3000?token=a-long-random-token`。也可以直接运行无头的 Chromium：

```bash
chromium --headless=new --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 \
  --user-data-dir=/var/lib/beacon-chromium
```

检测点设 `BEACON_PROBE_BROWSER=http://127.0.0.1:9222`。然后重启检测点。

- **DevTools 端口只给检测点用。** 能连上它的人就能驱动浏览器，打开和读取浏览器能访问的一切。让它只监听回环接口或只有检测点能访问的网络；服务支持令牌时设上令牌，检测点的日志从不显示它。
- **一次两个页面。** 一个检测点的浏览器最多同时加载两个页面；轮到某次检测时才开始计时。
- **检测点占用的内存**：每个页面最多一张截图（1 MiB，发出后不再保留）和页面文字（一百万个字符）。

## 监控什么时候算故障 {#evaluation}

Beacon 根据检测点推送的结果，自己判断每个监控：

- **一个检测点判定失败**：它对这个监控连续失败的次数超过监控的 `retries`。失败后，这个检测点隔 `retry_interval`（默认同检测间隔）再检测一次。期间监控处于 **pending**。
- **监控算故障**：失败的检测点至少两个，并且不少于有数据的检测点的一半；或者它是唯一有数据的检测点。单个检测点的抖动不会叫醒任何人。
- **部分故障**：有检测点失败，但还不够算故障。
- **恢复**：第一次成功打破上面的条件，就算恢复。
- 连续三个间隔（且至少两分钟）没有任何上报的检测点不计入。
- **推送监控**：任务错过的间隔数超过 `retries`，或连续这么多次上报 `down`，就算故障。每错过一个间隔就是一次心跳，心跳条和可用率都会计入。
- **分组**取成员里最差的状态；成员部分故障时，分组算故障。它自己不做检测：每次状态变化时，以及每个间隔，它都按这个状态记一次心跳，心跳条和可用率按这些心跳计算。

状态有 `up`、`down`、`pending`、`degraded`、`maintenance`、`paused` 和 `unknown`（还没有结果）。

| 告警 | 何时 | 级别 |
| --- | --- | --- |
| `ServiceDown` | 监控故障 | 监控自己的级别 |
| `ServiceDegraded` | 至少两个检测点失败，但不到一半，持续 5 分钟 | `warning` |
| `MainlandPathDegraded` | 所有大陆检测点失败而海外的成功，持续 5 分钟：多半是线路问题，不是服务 | `warning` |
| `CertificateExpiring` | 证书在 `cert_expiry_days` 天内到期 | `warning`，7 天内转 `critical` |
| `DomainExpiring` | `rdap` 监控的域名在 `cert_expiry_days` 天内到期 | `warning`，7 天内转 `critical` |

这些告警发给值班的人、卡片、Agent 的钩子和[通知渠道](#channels)，监控恢复时随之恢复。每条都带原因和失败的检测点；[证据](on-call.md#the-evidence)里有每个检测点的结果。告警页面和通知渠道用读者的语言来说。

**分组的告警**列出组里失败的监控和原因（`Shop is down: Shop API (Connection failed), Shop web (Unexpected HTTP status).`）。注解 `members` 按 id 带原因代码列出它们（`shop-api: connect, shop-web: http_status`），它的 `reason` 取状态最差的那个监控的。它的时间线在自己的状态变化旁边还有成员的状态变化，每条用 `member_of` 标明所在的分组。

- **反向**（`upside_down: true`）把每次检测反过来：失败算正常，通过算故障。用于必须保持不可达的东西。
  - 告警页面（控制台里的，以及分享链接打开的）说明每个检测点发现了什么、这对监控意味着什么（*可达 · 反转：可达时视为故障*）。
  - 证据里保留检测本来的结果：Agent 读到的是 `ok: true` 加上 `upside_down: true`，旁边是告警的原因 `upside_down`。
  - 分组不能反向；请在组里的监控上设置。要求分组反向的修改以 `config.invalid` 拒绝，表单也不提供这一项。
- **暂停**的监控不检测，它的告警随之恢复。
- 人安排的**维护**期间，相关监控处于 `maintenance` 状态并保持安静（[维护](#maintenance)）。
- **提醒**：设置了 `resend_interval` 时，监控持续故障期间，每隔这么多次检测就再通知一次通知渠道。

规则引擎保留 `ProbeLocationDown`（检测点不再上报）和 `ResourceExpiring`（[到期资源](heartbeats.md#watch-things-that-expire)），以及你自己的规则。

## 从哪里检测 {#targets}

- **`locations`** 按 id 指定检测点。
- **`regions`** 指定地区，`overseas` 或 `mainland`：其中所有检测点。
- 两者都不写，所有检测点都检测这个监控。

推送和分组监控不由检测点检测。检测点在下一次拉取时（一分钟内）拿到修改，并按每个监控自己的间隔检测。

检测点会跳过它不能检测的监控，也不为它们上报任何结果。每一版检测协议都能检测上一版能检测的，并且增加：

| 检测协议 | 增加 |
| --- | --- |
| 1 | 它能描述的 `http`、`tcp`、`registry`、`git` 和 `rdap` 监控，按检测点自己的周期而不是监控的间隔检测 |
| 2 | `ping` 和 `dns`；关键字和 JSON 查询、请求体、认证和 TLS 选项 |
| 3 | `postgres`、`mysql`、`mongodb`、`redis`、`mqtt` 和 `smtp` |
| 4 | `grpc` 和 `docker` |
| 5 | 使用代理、客户端证书、`ca_file` 或 `server_name`、OAuth 2 或 NTLM 的 HTTP；`sqlserver`、`rabbitmq`、`kafka`、`snmp`、`radius` 和 `game`；设了 `topic` 的 MQTT；设了 `username`、`command` 或 `json_query` 的 MongoDB |
| 6 | `browser` |
| 7 | Docker 主机上的 `docker`；`tailscale`；`protocol` 为 `bedrock`、`quake3` 或 `fivem` 的 `game` |

升级某个检测点上的 `beacon-probe`，它就会全部检测。

## 添加检测点 {#locations}

一个检测点就是一台运行 `beacon-probe agent` 的机器。先把它加进目录，再到那台机器上安装检测程序；登记一个目录里没有的 id 会失败。Beacon 自身的检测点 `beacon` 在 Beacon 里运行，不用这样添加：由**设置 › 从 Beacon 自身检查**开关和命名（[Beacon 自身的检测点](../self-hosting/probes.md#beacons-own-location)）。

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/locations/edge-2?note=new+node" \
  -d '{"name": "Germany - Frankfurt", "region": "overseas", "network": "BGP", "probe": {"timeout": "30s"}}'
```

应答里有新的版本号和这个条目，修改也会回显到告警群。

控制台的**检测点**页面列出每个检测点，带地区、网络和现在有多少监控从它那里失败。**添加检测点**和上面的请求做同样的事，检测点的抽屉可以修改或删除它。同时有 `machines:write` 时，抽屉的**检测点令牌**一栏提供**签发令牌**；已有令牌时改为**生成新令牌**：确认之后，检测点立即无法再用旧令牌推送。密钥只显示一次。

网关给检测点写入的所有数据打上目录里的 `location`、`region`、`network` 和 `host` 标签，以及 `job="probe"`，覆盖检测点自报的同名标签。

- `region`（`overseas` 或 `mainland`）让 Beacon 能区分线路问题和服务中断。
- `name` 是公开的，显示在[状态页](status-pages.md)上。按地点和网络命名检测点，不要写服务商。

条目的每个字段见目录参考：[目录](../reference/catalogue.md)。

## 检测为什么失败 {#reasons}

每次失败的检测都保留原因。监控页面、`get_alert` 和 VictoriaMetrics 里的 `probe_failure_info{reason}` 都给出它：

| 原因 | 发生了什么 |
| --- | --- |
| `dns` | 名字解析不出来 |
| `dns_answer` | 名字解析出来了，但不是预期的结果 |
| `connect` | 连接被拒绝或被重置，或者检测点的 `-docker-host`、Docker 主机的地址上没有 Docker Engine 应答 |
| `proxy` | 连不上监控的代理，或代理拒绝了检测点（密码不对、规则不允许） |
| `timeout` | 没有按时应答 |
| `tls` | TLS 握手或证书出错 |
| `not_ssl` | 要求 HTTPS，却是明文 HTTP |
| `redirects` | 重定向次数超过允许值 |
| `http_status` | 监控不接受的状态码 |
| `body`、`keyword` | 缺少关键字，或者出现了必须不存在的关键字 |
| `json_query` | JSON 查询不成立 |
| `protocol` | 应答的类型不对：不是 JSON，不是该数据库、消息 Broker、邮件服务器、SNMP 代理、RADIUS 或游戏服务器的协议，或者不是基于 HTTP/2 的 gRPC |
| `banner` | 服务器没说出预期的内容：一行 TCP 回应、一个错误、一次拒绝，或者与 `expected` 不同的值 |
| `no_reply` | ping 没有收到 echo 回应，或者 Tailscale ping 没有收到 pong |
| `auth`、`manifest` | 凭据被拒绝（数据库、Redis、MQTT Broker、RabbitMQ、Kafka、RADIUS 服务器、镜像仓库、Docker 套接字代理、NTLM 登录）或服务器不提供 NTLM，或者镜像仓库没有这个 manifest |
| `alarm` | RabbitMQ 节点有内存或磁盘告警生效，在集群里或在节点本身 |
| `topic` | Kafka 主题不存在或出错，有分区没有 Leader，或者它的 Leader 拒绝了写入的消息 |
| `no_such_object`、`value` | SNMP 代理没有这个 OID；它的值不满足条件 |
| `oauth2` | OAuth 2 令牌端点没有给出令牌：拒绝了客户端、给的不是令牌，或者连不上。没有访问目标 |
| `grpc_…` | gRPC 调用以这个状态失败：`grpc_unimplemented`（没有健康检查服务）、`grpc_not_found`（服务器不认识这个服务）、`grpc_unavailable`、`grpc_unauthenticated` 等。代理返回的 HTTP 状态按 gRPC 客户端的方式换算：502、503 和 504 算 `grpc_unavailable` |
| `not_serving` | gRPC 健康检查服务应答了，但不是 `SERVING` |
| `not_found`、`not_running`、`unhealthy` | Docker Engine 没有这个容器；容器没有运行（检测点日志和 `probe_docker_container_state` 会说明是已退出、暂停还是正在重启）；容器的健康检查不是 `healthy` |
| `browser` | 检测点没有浏览器（`-browser`），或者连不上、驱动不了配给它的浏览器（[真实浏览器里的页面](#browser)） |
| `tailscale` | 检测点所在主机没有 Tailscale（没有本地 API 套接字，也没有 `tailscale` 命令）、Tailscale 没有运行，或者拒绝了检测点（[Tailscale ping](#tailscale)） |
| `config` | 监控或检测点无法执行这次检测 |
| `no_push` | 推送监控的任务没有按时上报 |
| `push_down` | 推送监控的任务上报了 `down` |
| `upside_down` | 检测通过，而监控项是反转的 |

**立即检测。** 不想等下一个间隔，可以在监控页面选择**立即检测**，发送 `POST /api/v1/probe-now` 并以监控的 id 作为 `service`（`{"service": "shop"}`，需要 `alerts:write`），或用 MCP 工具 `probe_now`。所有检测点立即检测，在等待时间内给出结果（默认 45 秒，最多 90 秒）。推送、分组和已暂停的监控不会被检测（`monitor.not_probed`）。

某个监控只在一个检测点总是失败时，[某个目标一直失败](../self-hosting/troubleshooting.md#a-target-always-fails)逐个讲解原因。

## 通知渠道 {#channels}

除了值班的人（卡片、事故群、电话升级），告警还可以发到通知渠道。在控制台打开**通知渠道**，选择**添加渠道**。**发送测试**按表单里填的内容立即发一条消息，不必先保存。已保存渠道的密钥只发往保存时的地址：改了它的 URL，或邮件服务器的主机、端口、加密方式后，测试或保存前要重新填入密钥（只用来签名的密钥不会发出去，保留不变）。渠道可以是：

| 类型 | 需要什么 |
| --- | --- |
| `webhook` | 一个 URL 和签名密钥：签名的 JSON，与[通知 Webhook](../integrations/notification-webhook.md) 的格式相同，`version` 为 2，并带 `title`、`text` 以及告警的 `monitor`、`service` 和 `reason` |
| `slack` | 传入 Webhook 的 URL；开启聊天内操作时，改为机器人令牌、频道 ID 和应用级令牌（[在聊天里处理告警](#chat-actions)） |
| `discord`、`teams`、`google_chat`、`rocket_chat`、`flock`、`wecom` | 传入 Webhook 的 URL |
| `stackfield` | 房间的 Chat Message Webhook 的 URL |
| `bitrix24` | 带 `im` 权限的入站 Webhook 的 URL，如 `https://example.bitrix24.com/rest/1/abc123/`，以及聊天：`chat` 加群聊编号，如 `chat42`；私聊则填用户编号 |
| `mattermost` | 传入 Webhook 的 URL；想发到 Webhook 自己以外的频道、用别的用户名发帖时，再填频道和用户名（用户名要服务器允许集成覆盖才生效） |
| `zulip` | Zulip 站点、机器人的邮箱地址和 API 密钥，再加上频道和话题（不填话题时每个监控项用自己的话题），或者私信的接收方：用户的邮箱地址，用逗号分隔 |
| `webex` | 机器人的访问令牌，以及机器人所在空间的 id |
| `feishu`、`dingtalk` | 群机器人的 Webhook URL，设置了签名时还有签名密钥。Lark 自定义机器人的 Webhook（`open.larksuite.com`）也可以用 `feishu` 发送 |
| `kook` | 机器人令牌，以及机器人可以发言的文字频道的 id |
| `telegram` | 机器人令牌和 chat id；开启聊天内操作时，消息带按钮（[在聊天里处理告警](#chat-actions)） |
| `email` | SMTP 主机、端口、加密方式（`starttls`、`tls` 或 `none`）、用户名、密码、发件人和收件人 |
| `mailgun` | API 密钥（或该域名的发信密钥）、发信域名、发件人、收件人（用逗号分隔）和区域（`us` 或 `eu`） |
| `sendgrid` | API 密钥、已验证的发件人、收件人和区域（`us`，或欧洲区子用户的 `eu`） |
| `resend` | API 密钥、已验证域名上的发件人，以及至多 50 个收件人 |
| `brevo` | API 密钥、已验证的发件人和收件人 |
| `serverchan` | Server酱 Turbo 版的 SendKey（`SCT…`）；不接受 Server酱³ 的 key（`sctp…`） |
| `pushplus` | PushPlus 推送加的 token |
| `pushdeer` | PushKey；自建服务器时还有服务器地址（默认 `https://api2.pushdeer.com`） |
| `pushover` | 用户 key、应用令牌和优先级 |
| `pushbullet` | 访问令牌；推送发到你的所有设备 |
| `pushsafer` | 私钥或别名密钥，以及设备：设备 id、设备组 id（`gs…`），或者 `a` 表示你的所有设备（默认） |
| `bark` | 设备 URL |
| `ntfy` | 服务器（默认 `https://ntfy.sh`）、主题、需要时的令牌和优先级 |
| `gotify` | 服务器、应用令牌和优先级 |
| `gorush` | 一台 [gorush](https://github.com/appleboy/gorush) 服务器、设备令牌（用逗号分隔）、平台（`ios` 或 `android`），以及 iOS 上服务器需要时应用的 Bundle ID |
| `techulus_push` | 账号或团队的 API 密钥；想发到 feed 以外的频道时再填频道 |
| `apprise_api` | 一台 [Apprise API](https://github.com/caronc/apprise-api) 服务器，以及其上已保存的配置的键，或者 Apprise URL；可以用标签从配置的 URL 中挑选，服务器要求登录时还要填用户名和密码 |
| `home_assistant` | Home Assistant 服务器、长期访问令牌和通知动作，如 `mobile_app_my_phone` |
| `matrix` | homeserver、房间 id 和访问令牌 |
| `signal` | 一台 [signal-cli-rest-api](https://github.com/bbernhard/signal-cli-rest-api) 服务器、发送用的号码和接收方：手机号或群组 id，用逗号分隔 |
| `threema` | 基本模式的 Threema Gateway ID（`*…`）、它的 API 密钥和接收方的 Threema ID |
| `line` | LINE Messaging API 的频道访问令牌，以及推送给哪个用户、群组或聊天室的 id |
| `onebot` | [OneBot v11](https://github.com/botuniverse/onebot-11) 服务器的 HTTP 地址、它设置了的访问令牌，以及 QQ 用户或群的号码（`message_type` 为 `private` 或 `group`） |
| `whapi` | [Whapi.Cloud](https://whapi.cloud) 通道的 API 令牌和接收方：不带 `+` 的手机号，或以 `@s.whatsapp.net` 或 `@g.us` 结尾的聊天 id |
| `waha` | 一台 [WAHA](https://waha.devlike.pro) 服务器、它的 API 密钥、会话（默认 `default`）和聊天 id，如 `15551234567@c.us`；群组的以 `@g.us` 结尾 |
| `pagerduty` | Events API v2 集成的集成密钥，以及区域（`us` 或 `eu`） |
| `opsgenie` | API 集成的密钥，以及区域（`us` 或 `eu`） |
| `splunk_oncall` | REST 端点 URL，末尾是路由键 |
| `grafana_oncall` | Grafana OnCall 或 Grafana IRM 中 Formatted Webhook 集成的 URL |
| `goalert` | Generic API 集成密钥的 URL，带着其中的 token |
| `pagertree` | Webhook 集成的 URL |
| `signl4` | 团队的 Webhook URL，末尾是团队密钥 |
| `squadcast` | Incident Webhook 告警源的 Webhook URL |
| `alerta` | API 的地址，如 `https://alerta.example.com/api`，API 密钥和环境（默认 `Production`） |
| `keep` | Keep 的 API（默认 `https://api.keephq.dev`，或你自己的 Keep 后端），以及带 `write:alert` 权限的 API 密钥 |
| `twilio` | 账户 SID、身份验证令牌、发送用的 Twilio 号码和接收号码：发一条短信 |
| `sevenio` | seven.io 的 API 密钥、接收方（用逗号分隔），想用账号以外的发送方时再填发送方名称或号码 |
| `46elks` | API 用户名和密码、发送方（3 到 11 个字母和数字的名称，或者号码）和接收号码 |
| `octopush` | 账号的邮箱地址和 API 密钥、接收方、运营商允许时的发送方名称，以及类型（`sms_premium` 或 `sms_low_cost`） |
| `smsc` | SMSC 的登录名和密码、接收方、需要时已登记的发送方名称，以及站点（默认 `https://smsc.ru`，或你所在国家的，如 `https://smsc.kz`） |
| `smseagle` | [SMSEagle](https://www.smseagle.eu) 设备的地址、允许发送短信的 API 访问令牌（API v2）和接收方 |

- **邮件服务**把标题作为主题，把消息连同链接作为纯文本（Brevo 必须有 HTML，所以也发一份 HTML），从发件人发给每个收件人。
- **短信网关**把标题、消息和链接作为一条短信发送。手机号用国际格式，如 `+15551234567`。Octopush 的短信作为事务性告警发送，不需要退订说明。

**事件管理工具**里，一条告警对应一个事件：触发时打开，提醒落在同一个事件上，恢复时关闭。事件的键是 `beacon-<告警>-<轮次>`，所以告警下一轮触发是新的事件：

| 工具 | 触发 | 恢复 | 事件的键，作为 |
| --- | --- | --- | --- |
| `pagerduty` | `trigger` | `resolve` | `dedup_key` |
| `opsgenie` | 新建告警 | 关闭告警 | `alias` |
| `splunk_oncall` | `CRITICAL` | `RECOVERY` | `entity_id` |
| `grafana_oncall` | `state` 为 `alerting` | `state` 为 `ok` | `alert_uid` |
| `goalert` | 新建告警 | `action` 为 `close` | `dedup` |
| `pagertree` | `create` | `resolve` | `Id` |
| `signl4` | `X-S4-Status` 为 `new` | `X-S4-Status` 为 `resolved` | `X-S4-ExternalID` |
| `squadcast` | `trigger` | `resolve` | `event_id` |
| `alerta` | 新建告警，监控作为它的 `resource` | 严重程度 `normal`，状态 `closed` | `event` |
| `keep` | `status` 为 `firing` | `status` 为 `resolved` | `fingerprint` |

- **提醒**：PagerTree、SIGNL4 和 Squadcast 不发提醒，因为在那边再创建一次会打开第二个事件。
- **严重程度**：严重告警对应 PagerDuty、Alerta 和 Keep 的 `critical`、Opsgenie 和 Squadcast 的 `P1`；警告对应 `warning` 和 `P3`。
- **测试**：**发送测试**会打开一个事件，需要你在工具里关闭：PagerDuty 和 Keep 的严重程度为 `info`，Opsgenie 和 Squadcast 的为 `P5`，Alerta 的为 `informational`。在 Splunk On-Call，测试是时间线上的一条 `INFO` 消息，不会打开事件。

所有渠道都是这样：

- **密钥**（带令牌的 URL、密码、机器人令牌）用主密钥封存，之后不再显示；控制台只显示哪些已设置。修改时没给出的密钥保持不变。
- **哪些渠道收到告警**：监控的 `channels`。没有指定渠道的监控的告警，以及不属于任何监控的告警，发到默认渠道，即勾选了**默认：新监控项使用此渠道**的渠道；新监控没有指定自己的渠道时也用它们。**现在加到所有监控项**在保存时把渠道加到所有监控上，**关闭：不发送**关掉一个渠道。
- **说什么**：触发、恢复，以及监控要求时的提醒，用配置的语言。每条都写明监控、用文字说明的原因和失败的检测点，并附事故链接（`严重 · HTTP 状态码不符 · 来自 Germany - Frankfurt, Japan - Tokyo`）。分组的消息按名称列出失败的监控和原因（`严重 · Shop API：连接失败、Shop web：HTTP 状态码不符`）。渠道可以用自己的措辞（[消息模板](#message-templates)）。
- **投递**：消息在数据库里的队列中等待，所以重启不会丢消息。失败的消息一分钟后重试，之后间隔翻倍，最长一小时，一天后放弃。列表显示每个渠道有多少消息在等待、最近一次投递是否失败；抽屉显示最近一次错误。

渠道由人或独立凭据用 `config:write` 修改。Agent 不行，因为渠道会把告警发出 Beacon。REST 接口见[通知渠道](../reference/api.md#notification-channels)。

**有渠道之前的设置。** 旧的通知 Webhook 和 Slack 设置在首次启动时变成了同类型的默认渠道，地址和密钥不变。旧设置还生效时，Beacon 继续通过它发送，对应的渠道保持安静。要让渠道接手，在它的抽屉里选择**清除旧设置**，或在**设置**的**告警**分区清除这项设置（或者 `PATCH /api/v1/settings/alerting`，把它的密钥设为 `""`）。

### 在聊天里处理告警 {#chat-actions}

`telegram` 和 `slack` 渠道可以带上飞书卡片上的按钮。在渠道表单里把**聊天内操作**设为 `on`（`settings` 里的 `"actions": "on"`；默认 `off`）。之后它发出的告警消息和提醒会带上**认领**、**静默 1 小时**、**静默 4 小时**和**静默 24 小时**，按消息发出时告警的状态给出，值班人员直接在聊天里点。

- **谁能操作**：只有**设置 › 告警**里**值班人员**（`feishu.on_call`）中的人。Telegram 按用户 ID（`telegram_id`）认人，Slack 按成员 ID（`slack_id`）认人。别人点了，会看到“只有值班的人可以处理告警”，什么也不会发生。
- **点了会怎样**：和卡片上的按钮一样，以这个人的身份操作。认领会停下升级通知并接手告警；静默会屏蔽这个告警组，直到静默结束。每次操作都记入审计日志，带上这个人和 `via` `telegram` 或 `slack`；告警有飞书卡片时卡片会同步显示，告警群里也会收到消息。
- **消息随后显示什么**：谁认领了、静默到什么时候。有人认领后**认领**消失，有人静默后各个静默按钮消失。较早一次触发的消息或已恢复的告警的消息上的按钮，点了不起作用。
- **按钮操作怎么传回来**：不需要公网地址，Telegram 用长轮询（`getUpdates`），Slack 用 Socket Mode。只有主实例接收，所以高可用部署不需要额外设置。Beacon 收不到时，抽屉会说明原因（`GET /api/v1/notification-channels/{id}` 里的 `actions_state` 和 `actions_error`），**发送测试**也会失败并说明。
- **没有的**：卡片上的**认领并备注**。备注请在控制台的告警页上添加。

聊天内操作关闭的渠道，发送方式和以前完全一样。

#### Telegram

1. **创建机器人**：用 [@BotFather](https://t.me/BotFather)（`/newbot`）创建，保存它的令牌。给 Beacon 单独用一个机器人：Telegram 只把机器人的更新交给一个读取方，而设置了 Webhook 的机器人不会把更新交给长轮询。Beacon 从不删除 Webhook：请自己删除（`deleteWebhook`），或者另建一个机器人。
2. **把机器人加进去**：加入接收告警的群组；如果是频道，就设为可以发消息的管理员。聊天 ID 是一个数字：群组的以 `-` 开头，超级群组和频道的以 `-100` 开头。公开的聊天也可以写成 `@name`。
3. **填写每位值班人员的 Telegram 用户 ID**：这是一个数字，@userinfobot 这类机器人可以告诉任何人自己的 ID。在**设置 › 告警**的**值班人员**里填上。
4. **添加渠道**：在**通知渠道**里添加 **Telegram** 类型的渠道，填入机器人令牌和聊天 ID，把**聊天内操作**设为 `on`。点**发送测试**；机器人设置了 Webhook 时，测试会失败并说明原因。
5. **做一次[演练](drills.md)。** 先用不在值班名单上的人点**认领**，再用值班人员点。

#### Slack

1. **在你的工作区里[从头创建一个 Slack 应用](https://api.slack.com/apps)。**
2. **在 Socket Mode 里**打开它，并创建一个带 `connections:write` 权限的应用级令牌（`xapp-…`）。
3. **在 Interactivity & Shortcuts 里**打开交互。开启了 Socket Mode 时，Slack 不会要求填请求 URL。
4. **在 OAuth & Permissions 里**添加机器人令牌权限 `chat:write`。把应用安装到工作区，复制它的 **Bot User OAuth Token**（`xoxb-…`）。
5. **把应用邀请进告警频道**（`/invite @your-app`），在频道详情里复制频道 ID（`C…`）。
6. **填写每位值班人员的成员 ID**（在 Slack 个人资料里点 **⋮** › **Copy member ID**，`U…`）：在**设置 › 告警**的**值班人员**里填为 **Slack 成员 ID**。
7. **添加渠道**：在**通知渠道**里添加 **Slack** 类型的渠道，把**聊天内操作**设为 `on`，填入机器人令牌、频道 ID 和应用级令牌。渠道以机器人身份发消息，所以不需要传入 Webhook。**发送测试**会发一条消息，并打开一次 Socket Mode 连接。
8. **做一次演练。** 先用不在值班名单上的人点**认领**（Slack 只让他自己看到“只有值班的人可以处理告警”），再用值班人员点。

Slack 应用也请给 Beacon 单独用一个：Slack 会把一个应用的按钮操作分摊到它的所有 Socket Mode 连接上，而 Beacon 只保持一个。

通过 REST API 添加同样的渠道：

```bash
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Telegram", "type": "telegram", "default": true,
       "settings": {"chat_id": "-1001234567890", "actions": "on"},
       "secrets": {"bot_token": "123456:…"}}'
curl -fsS -X POST https://status.example.com/api/v1/notification-channels \
  -H "Authorization: Bearer $BEACON_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name": "Ops in Slack", "type": "slack", "default": true,
       "settings": {"channel_id": "C0123ABCD", "actions": "on"},
       "secrets": {"bot_token": "xoxb-…", "app_token": "xapp-…"}}'
```

### 消息模板 {#message-templates}

渠道可以自己决定消息怎么写：一个**标题**和一个**消息正文**，在渠道表单的**自定义消息内容**里设置（API 中是 `title_template` 和 `body_template`）。它们用于触发、恢复和提醒；留空时，渠道照旧说它一直说的话。输入时，表单会预览一个示例监控的触发和恢复，不能用的模板无法保存。

花括号里的占位符会被替换成对应的值：

| 占位符 | 内容 |
| --- | --- |
| `{monitor}` | 监控的名称；不属于任何监控的告警，用告警的标题 |
| `{status}` | 触发中、已恢复或仍在告警，用配置的语言 |
| `{event}` | `firing`、`resolved` 或 `reminder`，用于条件判断 |
| `{reason}` | 失败原因，如 `http_status`（[检测为什么失败](#reasons)） |
| `{locations}` | 失败的检测点，用名称 |
| `{url}` | 事故页面 |
| `{time}` | 触发、恢复或提醒的时间，如 `2026-12-02 15:04 UTC` |
| `{severity}` | 严重、警告或提示 |
| `{title}` | Beacon 自己的标题，如 `【告警】Shop 故障` |

::: v-pre
两者都是 Go 模板（[`text/template`](https://pkg.go.dev/text/template)），所以 `{monitor}` 也可以写成 `{{.Monitor}}`（`{url}` 写成 `{{.URL}}`）。模板可以用 `if`、`else` 和 `with` 做选择，用 `eq`、`ne`、`lt`、`le`、`gt`、`ge`、`and`、`or`、`not` 和 `len` 做比较，用 `upper`、`lower`、`trim` 和 `default` 处理取值：
:::

```
{{if eq .Event "resolved"}}✅ {monitor} 已恢复{{else}}🔥 {monitor} 故障：{{default "原因不明" .Reason}}{{end}}
检测点：{locations}
{url}
```

- **除此之外都不允许**：没有 `range`，不能用别的模板，也不能用 `printf`、`call` 或其他函数。
- **长度**：标题只有一行，至多 300 字符，生成至多 250 字符；正文至多 4000 字符，生成至多 4000 字符。
- **链接**：在正文里想放链接的地方写 `{url}`；Beacon 不再给纯文本消息加自己的链接。正文以外的链接保持不变：Slack、Pushover、Pushbullet、Pushsafer、Bark、ntfy 和 Techulus Push 的链接，PagerDuty 的 `client_url`，Grafana OnCall 的 `link_to_upstream_details`，Keep 的 `url`，以及签名 webhook 的 JSON 字段（`alert.url` 等）。
- **模板出错**：渠道照旧用它平常的措辞，并记录这次失败。

## 维护 {#maintenance}

维护是对一些监控的计划内工作。在控制台打开**计划维护**，选择监控和策略：

| 策略 | 何时生效 |
| --- | --- |
| `once` | 一个窗口，最长 7 天，90 天内开始 |
| `manual` | 从开始起（控制台的表单里不填开始时间，就从现在开始），直到有人结束它 |
| `interval` | 每隔若干天（`interval_days`，1 到 365），从开始那天算起，从某个时刻起，持续若干分钟 |
| `weekly` | 在选定的星期几，从某个时刻起，持续若干分钟 |
| `monthly` | 在每月选定的日子（或最后一天），从某个时刻起，持续若干分钟 |
| `cron` | 在五个字段的 cron 表达式给出的时刻，持续若干分钟 |

周期性的维护有时区（默认 UTC）和结束日期（不写就是一年后）。通过 API：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["shop"], "title": "Weekly database backup", "description": "The shop is read-only for a few minutes.",
       "schedule": {"strategy": "weekly", "weekdays": [0], "start_time": "02:00", "minutes": 30, "timezone": "Europe/Berlin"}}'
```

- **维护生效期间**，它的监控处于 `maintenance` 状态，不发告警。[状态页](status-pages.md#maintenance)会提前公告并显示它。
- **结束维护**，或在开始前取消，告警就恢复。安排和结束都记入审计日志，并回显到告警群。
- **只有人安排的维护才让监控保持安静。** Agent 或独立令牌安排的维护会公告，但期间出的问题照样叫醒人。

## 徽章 {#badges}

公开状态页展示的监控有徽章，可以放进 README 或 wiki：

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime
```

- **`kind`**：`status`（默认）、`uptime`（24 小时）、`uptime-7d`、`uptime-30d`、`uptime-1y`、`response`（最近一次检测的毫秒数）、`avg-response`（24 小时平均）、`cert`（证书剩余天数）或 `domain`（域名剩余天数）。
- **`duration`** 给 `uptime` 和 `avg-response` 自定时段：按 Uptime Kuma 徽章的写法给小时数（`720`），或写成小时或天（`72h`、`14d`），最长一年。超过两天的时段按整天算，包括今天。
- **`lang=zh`** 用中文显示文字。

徽章说的不会比状态页多，所以没有公开状态页展示的监控没有徽章。在控制台里，状态页编辑器中组件的 **…** 菜单里有**徽章**：每一种徽章按你选的样式、文字和颜色显示现在的样子，并附可复制的 Markdown。

地址还可以设置徽章的外观，和 [shields.io](https://shields.io/badges) 的徽章以及 Uptime Kuma 的一样：

| 参数 | 设置什么 |
| --- | --- |
| `style` | `flat`（默认）、`flat-square`、`plastic` 或 `for-the-badge` |
| `label` | 左边的文字，代替监控的名称；留空（`label=`）就不要左边。最多 40 个字符 |
| `labelColor` | 左边的颜色 |
| `color` | 值的颜色，代替状态的颜色 |

颜色可以是十六进制（`dfb317`、`#dfb317` 或 `#abc`），也可以是 shields.io 的颜色名：`brightgreen`、`green`、`yellowgreen`、`yellow`、`orange`、`red`、`blue`、`grey`、`lightgrey`、`success`、`important`、`critical`、`informational` 和 `inactive`。上面的文字用深色或白色，取看得清的那个。读不懂的值会被忽略，所以徽章总能画出来：

```
https://status.example.com/status/public/monitors/shop/badge.svg?kind=uptime&style=for-the-badge&label=shop&color=blue
```

页面和组件的徽章（`/status/public/badge.svg`，见 [JSON、订阅和徽章](status-pages.md#json-feed-and-badges)）也接受同样的参数。

## 修改时不踩到别人 {#change-it-without-stepping-on-anyone}

每次修改，不管从哪个入口来，都和整份配置一起校验。通不过的修改以 `config.invalid` 拒绝，什么都不会改。修改需要 `config:write`：只把它给你愿意让他修改 Beacon 监控内容的人（[作用域](../reference/api.md#scopes)）。

1. **写明你改的是哪个版本。** 先读、再想、再写的 Agent 应该传 `if_version`，这样永远不会覆盖别人在此期间做的修改：

   ```bash
   curl -X PATCH -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
     "https://status.example.com/api/v1/monitors/shop?if_version=12" \
     -d '{"retries": 3}'
   ```

   如果已有更新的版本生效，修改以 `config.conflict` 拒绝。重新读一遍，再重新决定。

2. **看历史，撤销修改。** 每次修改都是一个版本，记下谁改的、经哪个入口、备注是什么。保留最近 10,000 个：

   ```bash
   docker exec beacon beacon config history
   docker exec beacon beacon config revert 12
   ```

   之后的修改动过其中某一项时，撤销以 `config.conflict` 拒绝。先撤销那一次。

## 文件的导入与导出 {#files-import-and-export}

配置也以文件的形式存在，用于导入和导出：`catalog/*.yaml`（检测点、到期资源和状态页）和 `monitors/*.yaml`（监控和标签，放在 `monitors` 和 `tags` 两个键下）。导出写到 `monitors/monitors.yaml`。

导入会把这些文件当作全部配置。**文件里没有的条目会被删除**，所以一定先看一眼：

```bash
docker exec beacon beacon config import /etc/beacon -dry-run
docker exec beacon beacon config import /etc/beacon -note "ops repository at 4f2c1e0"
```

`config export DIR` 把当前生效的配置写回一个目录。选一种工作方式，坚持下去：

- 要么文件是源头，每次修改都是一次导入；
- 要么 Beacon 是源头，文件是导出的结果。

**有监控之前的布局**也能导入：检测目标集（`targets/*.yaml`）、模块文件（`targets/modules.yml`）和目录里的心跳。

每个目标按模块变成对应类型的监控，从目标集名字指定的检测点检测；每个心跳变成推送监控。只有一个目标的服务用服务名做监控的 id，状态页、静默和告警历史都还能找到它；有多个目标的服务每个目标一个监控，状态页组件随之更新。这个版本首次启动时，把数据库里原有的内容这样转换了一次，作为历史里的一次修改。

Beacon 用空数据库启动时，会导入一次这些文件。之后，只有自上次导入以来没有通过 Beacon 做过任何修改，`SIGHUP` 才会重新导入（[配置](../self-hosting/configuration.md)）。

## 检查一下 {#check-it}

添加监控一分钟后，打开它的页面。你选的每个检测点都有结果，监控显示**正常**。或者问 API：

```bash
curl -H "Authorization: Bearer $TOKEN" "https://status.example.com/api/v1/monitors/shop?beats=5"
```

你会在 `state` 里看到 `"status": "up"`，`location_results` 里每个检测点一条。

要看告警这一侧，把一个监控指向返回 503 的 URL，或者[演练一次故障](drills.md)。重试次数用完后，所有检测点都判定失败，`ServiceDown` 触发，原因是 `http_status`，它的通知渠道也会收到。

不工作时：

- [某个检测点没有数据](../self-hosting/troubleshooting.md#a-probe-location-shows-no-data)
- [某个目标一直失败](../self-hosting/troubleshooting.md#a-target-always-fails)
- [导入或 SIGHUP 没有改变配置](../self-hosting/troubleshooting.md#an-import-or-sighup-did-not-change-the-configuration)
- [修改被拒绝，返回 config.conflict 或 config.invalid](../self-hosting/troubleshooting.md#a-change-is-refused-with-configconflict-or-configinvalid)

## 下一步 {#next}

- [推送监控与到期资源](heartbeats.md)：按时上报的任务，以及 Beacon 盯着的日期。
- [发布状态页](status-pages.md)：检测点的共识，公开出来。
- [让 Agent 值班](on-call.md)：这些告警会叫醒谁。
