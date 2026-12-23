---
sourceHash: sha256-876e2970
---

# 监控项类型

添加方法见[监控服务](../guide/monitoring.md)。

## 类型 {#types}

| 类型 | 目标 | 什么算通过 | 它的设置 |
| --- | --- | --- | --- |
| `http` | `http` 或 `https` URL | 状态码在接受范围内（默认 `200-299`），设置了关键词或 JSON 查询时还要满足它们 | `http`：`method`、`headers`、`body`、`accepted_status`（状态码和范围，如 `200-299`、`301`）、`keyword`（加 `keyword_absent` 表示不能出现，加 `keyword_regex` 表示是正则表达式）、`json_query`（`path`、`operator`（`==`、`!=`、`<`、`<=`、`>`、`>=` 或 `contains`）、`value`）、`basic_auth`、`bearer_token_file`、`max_redirects`（默认 10，0 表示不跟随）、`ignore_tls`、`require_tls`，以及 `proxy_url`、`proxy_auth`、`tls_config`、`oauth2` 和 `ntlm`（[HTTP 高级选项](#http-options)） |
| `browser` | `http` 或 `https` URL | 页面在超时前于真实的 Chromium 里加载完成，主文档的状态码在接受范围内（默认 `200-299`），设置了关键词时，页面脚本运行后的文字里有这个关键词 | `browser`：`accepted_status`、`keyword`（加 `keyword_absent` 表示不能出现，加 `keyword_regex` 表示是正则表达式）、`ignore_tls`、`viewport_width` 和 `viewport_height`（默认 1280×720）；`locations` 或 `regions` 要写配有浏览器的拨测节点（[真实浏览器里的页面](#browser)） |
| `tcp` | `host:port` | 端口接受连接 | `tcp`：`tls`、`ignore_tls`、`query_response`（依次 `send` 的行和 `expect` 的正则表达式） |
| `ping` | 主机名或地址 | ICMP echo 有回应 | `ping`：`packets`（1 到 10，默认 1） |
| `tailscale` | tailnet 里的节点：它的 Tailscale 地址、MagicDNS 名称或主机名 | 节点回应了像 `tailscale ping` 那样经 tailnet 发出的 ping；每次检测都显示延迟，以及路径是直连还是经 DERP 中继 | 没有单独的设置；`locations` 或 `regions` 要写所在主机已加入 tailnet 的拨测节点（[Tailscale ping](#tailscale)） |
| `dns` | 要解析的名字 | 名字能解析；给了 `expected` 时，解析结果必须是其中之一。按填写的名字原样查询，不附加拨测节点的搜索域 | `dns`：`record_type`（`A`、`AAAA`、`CNAME`、`MX`、`NS`、`TXT`、`SRV`、`PTR`、`CAA` 或 `SOA`；CAA 记录可以按 `0 issue "letsencrypt.org"`、`issue letsencrypt.org` 或 `letsencrypt.org` 与 `expected` 匹配，SOA 记录按主名称服务器或完整内容匹配）、`resolver`（默认用各拨测节点自己的）、`expected` |
| `push` | 无 | 任务至少每个间隔上报一次 | 一个令牌，只显示一次（[推送监控](../guide/heartbeats.md)） |
| `postgres` | 主机，或 `host:port`（默认 5432） | 没有 `username` 时，服务器应答启动消息即可，要求输入密码也算。有 `username` 时，拨测程序登录并执行查询，给了 `expected` 时结果要与它相同 | `postgres`：`tls`、`ignore_tls`、`username`、`database`、`password_file`、`query`（默认 `SELECT 1`）、`expected`（第一行的第一个值） |
| `mysql` | 主机，或 `host:port`（默认 3306） | 没有 `username` 时，服务器发来握手包即可。有 `username` 时，拨测程序登录，ping 或查询成功，给了 `expected` 时结果要与它相同 | `mysql`：同 `postgres`；没有 `query` 时做一次 ping |
| `sqlserver` | 主机，或 `host:port`（默认 1433） | 没有 `username` 时，Microsoft SQL Server 应答 `PRELOGIN` 即可。有 `username` 时，拨测程序用 SQL Server 身份验证登录；给了 `query` 时执行查询，给了 `expected` 时结果要与它相同 | `sqlserver`：同 `postgres`；没有 `query` 时登录成功即可（[SQL Server](#more-services)） |
| `mongodb` | 主机，或 `host:port`（默认 27017） | 服务器对 `hello` 应答 `ok: 1`；设置了 `require_primary` 时还要是可写主节点；给了 `command` 时，命令应答 `ok: 1`；设置了 `json_query` 时还要满足它 | `mongodb`：`tls`、`ignore_tls`、`require_primary`，`username`、`password_file` 和 `auth_source`（默认 `admin`），`command`（一个 JSON 对象）和 `database`（默认 `admin`），`json_query`（同 `http`） |
| `redis` | 主机，或 `host:port`（默认 6379） | `PING` 得到 `PONG`；设置了 `password_file` 时先登录 | `redis`：`tls`、`ignore_tls`、`username`（ACL 用户，需配合 `password_file`）、`password_file` |
| `mqtt` | 主机，或 `host:port`（默认 1883，使用 TLS 时 8883） | Broker 接受 MQTT 3.1.1 连接；设置了 `topic` 时，超时前要在该主题上收到一条消息（保留消息会立刻收到）；设置了 `keyword` 或 `json_query` 时，消息还要满足它们 | `mqtt`：`tls`、`ignore_tls`、`username`、`password_file`、`topic`、`keyword`、`json_query` |
| `rabbitmq` | 第一个节点的管理 URL，如 `https://rabbit.example.com:15672` | 有一个节点的管理 API 对健康检查返回 `ok`，即集群和该节点都没有告警 | `rabbitmq`：`nodes`（其他节点的管理 URL，依次请求）、`username`（带 `monitoring` 标签）、`password_file`、`ignore_tls`（[RabbitMQ](#more-services)） |
| `kafka` | 一个 Broker：主机，或 `host:port`（默认 9092） | 有 Broker 应答；设置了 `topic` 时，主题存在且每个分区都有 Leader；设置了 `produce` 时，还要成功写入一条消息 | `kafka`：`brokers`（其他 Broker，依次请求）、`topic`、`tls`、`ignore_tls`、`username`、`password_file` 和 `mechanism`（默认 `plain`，或 `scram-sha-256`、`scram-sha-512`）、`produce`、`message`（[Kafka](#more-services)） |
| `smtp` | 主机，或 `host:port`（默认 25，`tls` 时 465） | 服务器的问候语是 220，对 `EHLO` 返回 2xx；设置了 `starttls` 时要先完成 `STARTTLS` | `smtp`：`starttls`（服务器必须提供）、`tls`（一开始就用 TLS）、`ignore_tls` |
| `grpc` | `host:port` | 标准健康检查服务 `grpc.health.v1.Health/Check` 返回 `SERVING` | `grpc`：`service`（默认检查整个服务器）、`plaintext`（用明文 HTTP/2，即 h2c，而不是 TLS）、`ignore_tls`、`metadata`（作为请求头发送：键用小写，不能是 `grpc-…`） |
| `docker` | 容器的名称或 ID | 容器正在运行（在检测它的每个拨测节点自己的主机上，或在指定的 Docker 主机上）；容器配置了健康检查时，还要是健康的 | `docker`：`host`，一台 [Docker 主机](#docker-hosts)；不指定时，`locations` 写运行该容器的主机上的拨测节点（[Docker 容器](#docker)） |
| `snmp` | 主机，或 `host:port`（默认 UDP 161） | SNMP 代理返回该 OID 的值；设置了条件时，值还要满足条件 | `snmp`：`version`（`1`，默认 `2c`，或 `3`）、`community_file`（v1 和 v2c；不给时用 `public`）、`oid`、`operator`（同 `json_query`）和 `expected`；v3 还有 `username`、`auth_protocol` 和 `auth_password_file`、`priv_protocol` 和 `priv_password_file`、`context_name`（[SNMP](#more-services)） |
| `radius` | 主机，或 `host:port`（默认 UDP 1812） | 服务器对 Access-Request 返回 Access-Accept | `radius`：`username`、`password_file`、`secret_file`（共享密钥）、`nas_identifier`（默认 `beacon-probe`）、`called_station_id`、`calling_station_id`（[RADIUS](#more-services)） |
| `game` | 主机，或 `host:port` | 游戏服务器应答状态查询；每次检测都显示在线人数和人数上限 | `game`：`protocol`：`minecraft`（Java 版，默认 TCP 25565 或该域名的 SRV 记录）、`bedrock`（Minecraft 基岩版，UDP 19132）、`source`（Source 引擎的 A2S_INFO，UDP 27015）、`quake3`（id Tech 3 的 `getstatus`，UDP 27960）或 `fivem`（FiveM 和 RedM，TCP 30120 上的 HTTP）（[游戏服务器](#more-services)） |
| `registry` | 镜像仓库的 `https` URL | 仓库返回镜像的 manifest | `registry`：`repository`、`reference`、`username`、`password_file` |
| `git` | 仓库的 `https` URL | 仓库返回它的 refs | `git`：`username`、`password_file` |
| `rdap` | 域名 | 域名已注册；读出它的到期时间 | `rdap`：`server`（默认 `https://rdap.org`） |
| `group` | 无 | 组里（`parent`）的每个监控项都正常 | 有一个成员故障或部分故障，组就算故障 |

所有类型共有的设置：

- `name`、`description` 和 `tags`（名称加可选的值，如 `team: web`；标签的颜色只需设置一次）；
- `interval`（两次检测之间的秒数，默认 60，域名默认 3,600，可设 20 到 86,400；推送监控最长 31 天）、`timeout`（默认 20 秒，间隔短于 25 秒时为间隔的五分之四；最多 120 秒，并且要短于间隔）、`retries`（0 到 10，默认 0）和 `retry_interval`（20 到 86,400，默认等于间隔）；
- `locations` 和 `regions`：[从哪里检测](../guide/monitoring.md#targets)；
- 告警用的 `severity`（默认 `critical`，或 `warning`、`info`）、`failure_domain` 和 `labels`；
- `channels`，即接收它的告警的[通知渠道](../guide/monitoring.md#channels)；`resend_interval`，持续故障时过多少次检测再通知一次，之后间隔翻倍，最长一天（默认 0，不提醒）；
- `cert_expiry_days`，证书或域名到期前多少天开始提醒（最多 365，0 表示不提醒）。新建时不填，检测走 TLS 的监控项为 14，`rdap` 监控项为 30。配置文件里没写，或者已有的监控项没有设置时，`rdap` 为 30，其他类型不提醒；
- `paused`、`upside_down`、`ip_version` 和所属的分组 `parent`；
- `machine`，故障时要登录的[指定机器](../guide/monitoring.md#add-an-http-monitor)。

**IPv4 还是 IPv6**（`ip_version`；表单里是**检测位置**下的 **IP 版本**）。拨测程序默认连接目标的 IPv4 地址，目标没有 IPv4 地址时连接 IPv6 地址。设为 `ip4` 或 `ip6` 时只用这一类地址，目标没有这类地址时以 `dns` 失败。`dns`、`browser`、`tailscale`、`push` 和 `group` 监控项没有这一项，检测各拨测节点自己主机的 `docker` 监控项也没有。

**密钥不写在监控项里。** 密码、令牌、私钥、SNMP 团体名和 RADIUS 共享密钥都存成文件，放在各拨测节点的密钥目录（默认 `/etc/beacon-probe/secrets`）里。`password_file`、`bearer_token_file` 和其他 `*_file` 设置只写文件名，带路径的值会被拒绝，返回 `config.invalid`。

**数据库、消息 Broker 和邮件服务器**用各自的协议检测。请给拨测程序单独建一个账号，权限只够登录和执行查询。

- **TLS。** 设置 `tls` 后，PostgreSQL 和 MySQL 在协议里请求 TLS；服务器不提供时以 `tls` 失败。`cert_expiry_days` 会在证书到期前提醒。
- **PostgreSQL** 用 SCRAM-SHA-256 或 MD5 登录。只在 TLS 连接上发送明文密码；服务器在非 TLS 连接上要求明文密码时，以 `auth` 失败。
- **MySQL 和 MariaDB** 用 `mysql_native_password` 或 `caching_sha2_password` 登录。后者需要密码本身时，拨测程序通过 TLS 发送；没有 TLS 时，用服务器的 RSA 公钥加密后发送。网络上有人可能冒充服务器时，请使用 TLS。
- **MongoDB** 发送 `hello` 命令，不需要登录。给了 `username` 时，拨测程序接着用 SCRAM-SHA-256 登录 `auth_source`（默认 `admin`）；服务器只支持 SCRAM-SHA-1 时用 SCRAM-SHA-1。登录被拒绝，或服务器证明不了自己也知道密码，以 `auth` 失败。密码按原样发送，不做 SASLprep。
  - `command` 是一个 JSON 对象，第一个键是命令名（`{"serverStatus": 1}`），在 `database`（默认 `admin`）上执行。返回的不是 `ok: 1` 时以 `banner` 失败。键保持原有顺序；整数写成 `int32`，超出范围写成 `int64`，`{"$numberLong": "…"}` 也写成 `int64`。
  - `json_query` 检查命令（或 `hello`）返回结果里的一个值，和 HTTP 一样。日期按 RFC 3339 读取（`2026-12-03T09:30:00Z`），ObjectId 按十六进制，二进制数据按 base64，decimal 按文本。比较整个文档或数组时写成 JSON，最多 1 MiB。返回结果最多读取 16 MiB。
- **SMTP** 读取问候语并发送 `EHLO`，不发邮件，也不登录。

**gRPC** 监控项调用标准健康检查服务，走 TLS，`cert_expiry_days` 会在证书到期前提醒；设置 `plaintext` 后改用明文 HTTP/2（h2c），服务器必须不经升级直接接受。

**Ping** 在系统允许时用非特权 ICMP 套接字（Linux 上在 `net.ipv4.ping_group_range` 范围内的用户、macOS、BSD），否则用原始套接字，这需要 root 或 `CAP_NET_RAW`。两种都打不开时，检测以 `config` 失败。

## HTTP 高级选项 {#http-options}

`http` 监控项可以通过代理访问目标、出示客户端证书、信任指定的 CA，也可以用 OAuth 2 或 NTLM 登录。在控制台表单里，它们在**认证**和**代理**下面，CA 文件和服务器名称在 **HTTP 请求**下面。

```json
"http": {
  "proxy_url": "socks5h://proxy.example.com:1080",
  "proxy_auth": {"username": "probe", "password_file": "proxy-password"},
  "tls_config": {"ca_file": "internal-ca.pem", "cert_file": "probe.pem", "key_file": "probe-key.pem", "server_name": "api.example.com"},
  "oauth2": {"client_id": "beacon", "client_secret_file": "oauth-secret", "token_url": "https://auth.example.com/oauth/token",
             "scopes": ["health:read"], "endpoint_params": {"audience": "https://api.example.com"}}
}
```

- **`proxy_url`**：`http://`、`https://`、`socks5://` 或 `socks5h://` 代理；两种 SOCKS 5 写法都由代理解析名字。用户名和密码写在 `proxy_auth`（`username`、`password_file`）里，不写在 URL 里。
  - 连不上代理，或代理拒绝拨测节点，以 `proxy` 失败。代理连不上目标时以 `connect` 失败。
  - `https://` 代理的证书用拨测程序自带的根证书校验；监控项的 TLS 设置只用于目标。
- **`tls_config`**：`cert_file` 和 `key_file` 是 PEM 格式的客户端证书和私钥，用于双向 TLS（两个都要写；证书和私钥在同一个文件里时，写两次文件名）。`ca_file` 会代替系统自带的 CA。`server_name` 是证书上应有的名称（也作为 SNI 发送），用于 URL 里写的是地址或另一个主机名的情况。任何一方的 TLS 出错都以 `tls` 失败。
- **`oauth2`**：客户端凭据授权。拨测程序以 `client_id` 的身份、用 `client_secret_file` 里的密钥向 `token_url` 申请令牌，再作为 Bearer 令牌发送。
  - 先用 HTTP Basic 认证，失败后再把 id 和密钥放进请求体。没有 `client_secret_file` 时只发送 id，适用于靠证书识别客户端的服务器。`scopes` 和 `endpoint_params`（如 `audience`）随请求发送。
  - 令牌一直用到到期前 30 秒（响应没写到期时间时用 5 分钟）；目标返回 401 时重新申请一次。
  - 访问令牌端点时也使用监控项的代理和 `ca_file`，对方要求时出示客户端证书。没有拿到令牌时以 `oauth2` 失败。
- **`ntlm`**：用 NTLMv2 登录，即 IIS、Exchange 或 SharePoint 的 Windows 身份验证，用它代替 `basic_auth`、`bearer_token_file` 和 `oauth2`：

  ```json
  "http": {"ntlm": {"username": "probe", "password_file": "ntlm-password", "domain": "EXAMPLE", "workstation": "PROBE-FRA"}}
  ```

  - 用户名写成 `EXAMPLE\probe` 时可以不写 `domain`；`workstation` 是拨测程序向服务器提供的本机名称，也可以不写。
  - 拨测程序在同一个 HTTP/1.1 连接上应答服务器的质询；密码不会在网络上传输。重定向到同一主机时再次登录；重定向到其他主机时会跟随，但不登录。
  - 登录被拒绝、服务器不提供 NTLM（只有 Basic 或只有 Negotiate），或者握手中途关闭连接，都以 `auth` 失败，具体原因见拨测程序的日志。不支持 NTLMv1、Kerberos 和扩展保护（通道绑定，IIS 默认不开启）。
- **这些文件**放在各拨测节点的密钥目录里，设置里只写文件名。拨测程序每次检测都重新读取，证书续期后，下一次检测就会用新证书。

## 其他服务的检测方式 {#more-services}

SNMP、RADIUS 和 Source 引擎的查询走 UDP：每秒重发一次请求，直到超时；端口关闭时以 `connect` 失败。

- **SQL Server** 使用 TDS 7.4 协议，用 SQL Server 身份验证登录。
  - 设置了 `tls` 时，整个连接加密，并检查证书（设置了 `ignore_tls` 时不检查）；结果里也有证书到期时间。没有 `tls` 时，按服务器的要求加密（不加密、只加密登录或全部加密），不检查证书。
  - 登录被拒绝时以 `auth` 失败；数据库打不开、查询失败时以 `banner` 失败。
  - 查询的第一个值支持整数、`bit`、`real`、`float`、`decimal` 和字符类型。其他类型在给了 `expected` 时以 `protocol` 失败：请在查询里转成文本（`CAST(created AS nvarchar(30))`）。给了 `expected` 而没有 `query` 时执行 `SELECT 1`。
  - 不支持 Windows 和 Microsoft Entra 登录、命名实例（请直接写实例的端口）以及 TDS 8 的严格加密。
- **RabbitMQ** 通过管理插件的 HTTP API 检测，使用带 `monitoring` 标签的用户。
  - 拨测程序先在目标节点上请求 `/api/health/checks/alarms` 和 `/api/health/checks/local-alarms`，失败时再依次请求 `nodes` 里的节点，每个节点平分剩余时间。
  - 有内存或磁盘告警时以 `alarm` 失败；用户被拒绝或没有该标签时以 `auth` 失败；RabbitMQ 早于 3.8.10（没有健康检查）时以 `http_status` 失败。
- **Kafka**：先向目标请求元数据，失败时再依次请求 `brokers`，每个 Broker 平分剩余时间。查询主题不会创建主题。
  - 设置了 `topic` 时，主题必须存在且每个分区都有 Leader，否则以 `topic` 失败。没有设置时，有 Broker 应答即可。
  - 设置了 `produce` 时，拨测程序还会向 0 号分区写入一条内容为 `message`（默认 `beacon-probe`）的消息，该分区的 Leader 必须接收（需要 Kafka 0.11 或更新版本）。主题不应被写入时，不要开启 `produce`。
  - `username` 按 `mechanism` 用 SASL 登录：`plain`（默认）、`scram-sha-256` 或 `scram-sha-512`。用 SCRAM 时密码不经过网络，Broker 必须证明自己也知道密码；登录被拒绝时以 `auth` 失败。`plain` 要和 `tls` 一起用，除非 Broker 在专用网络里。不支持 OAUTHBEARER、AWS IAM 和 Kerberos。
- **SNMP** 用 v1、v2c 或 v3 读取一个 OID。
  - v1 和 v2c 从 `community_file` 读取团体名（没有设置时为 `public`）。SNMP 代理会丢弃团体名不对的请求，所以团体名错误时表现为 `timeout`。
  - v3 以 `username` 登录。`auth_protocol`（`MD5`、`SHA`、`SHA224`、`SHA256`、`SHA384` 或 `SHA512`）加 `auth_password_file` 做认证（authNoPriv）；`priv_protocol`（`DES`，或表示 AES-128 的 `AES`）加 `priv_password_file` 还会加密（authPriv）；两者都不写时为 noAuthNoPriv。`context_name` 指定非默认的上下文。密码至少 8 个字符；不支持 AES-192 和 AES-256。
  - 用户不存在、认证密码错误、用户不允许使用该安全级别，或返回的数据未通过认证时，以 `auth` 失败；上下文不存在时以 `banner` 失败。加密密码错误通常表现为 `timeout`。
  - 设置了 `operator`，或只设置了 `expected`（即 `==`）时，值必须满足条件（两边都是数字时按数字比较），否则以 `value` 失败。没有这个 OID 时以 `no_such_object` 失败。
  - 数字按数字显示（`TimeTicks` 以百分之一秒为单位），文本按文本显示，其他字节用十六进制显示。数字还会写入指标 `probe_snmp_value`，可以用来画图或写规则。
- **RADIUS** 发送 Access-Request，带上密码（PAP，按 RFC 2865 隐藏）、Message-Authenticator，设置了 `called_station_id` 和 `calling_station_id` 时也一并发送，服务器返回 Access-Accept 才算通过。服务器必须把每个拨测节点的地址登记为客户端，使用 `secret_file` 里的密钥。
  - 服务器返回 Access-Reject，或响应用了别的密钥签名时，以 `auth` 失败；返回 Access-Challenge（除密码外还要其他信息）时，以 `banner` 失败。密钥错误也可能表现为 `timeout`。
- **游戏服务器**的查询方式与游戏自己的服务器列表相同：`minecraft`（Java 版的服务器列表查询）、`bedrock`（基岩版的 RakNet unconnected ping）、`source`（A2S_INFO，Counter-Strike、Team Fortress 2、Garry’s Mod、Rust 等许多游戏都支持）、`quake3`（`getstatus`，Quake III Arena、OpenArena、Urban Terror、Wolfenstein: Enemy Territory、Call of Duty 1 到 4 等 id Tech 3 游戏都支持）或 `fivem`（FiveM 或 RedM 服务器的 `/info.json` 和 `/players.json`）。每次检测都显示在线人数和人数上限，并写入指标 `probe_game_players` 和 `probe_game_max_players`；不公开玩家列表的 FiveM 服务器算正常，只是不显示人数。不支持其他游戏自己的协议。

## Docker 容器 {#docker}

`docker` 监控项向 Docker Engine 查询某个容器是否在运行。可以查各拨测节点自己主机上的 Engine，也可以查一台 [Docker 主机](#docker-hosts)，即 Beacon 列表里一个在 TCP 上监听的 Engine。

查各拨测节点自己的主机时，只能写 `locations`，不能写 `regions`。查 Docker 主机时，可以写任意拨测节点或区域，也可以都不写，由所有拨测节点检测。

#### 在各拨测节点自己的主机上 {#on-each-locations-own-host}

查哪个 Engine 在拨测节点上设置，中心不能指定：`beacon-probe -docker-host`，默认 `unix:///var/run/docker.sock`；Engine 或套接字代理在 TCP 上监听（不带 TLS）时用 `tcp://127.0.0.1:2375`。没有访问权限时，以 `connect`（该地址上没有服务）或 `config`（拨测程序无权打开套接字）失败。

**把 Docker 套接字交给拨测程序之前**，先了解以下风险：

- **能访问套接字就等于有主机的 root 权限。** 能写这个套接字的人可以启动特权容器。把 `beacon-probe` 用户加进 `docker` 组后，拨测程序和控制了它的人都有这个权限。
- **拨测程序只读。** 它只发 `GET /containers/{name}/json`。返回内容包括容器的环境变量；拨测程序只保留容器状态，不会把其他内容发给中心。
- **有 `config:write` 的人**仍然可以查出某个名称的容器在那台主机上是否存在、是否在运行。

所以请给拨测程序配一个**只允许查看容器的套接字代理**，并且只监听回环接口。比如用 nginx：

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

然后用 `-docker-host tcp://127.0.0.1:2375` 启动拨测程序（用参考部署的 unit 时，在 `/etc/beacon-probe/agent.env` 里写 `BEACON_PROBE_DOCKER_HOST=tcp://127.0.0.1:2375`）并重启。通用代理如果允许 `/containers` 下的所有 `GET` 请求，也就能读取日志、从容器里复制文件，请把它限制为只允许 `/json`。如果改为直接读 Engine 自己的套接字，unit 还需要套接字所属的组（`systemctl edit beacon-probe`，`SupplementaryGroups=docker`）。

#### 在 Docker 主机上 {#docker-hosts}

Docker 主机是在 TCP 上监听的 Engine，写法同 `DOCKER_HOST=tcp://…`，通常带 TLS 和客户端证书（`dockerd --tlsverify`）。可以在控制台的**监控 › Docker 主机**里添加，也可以用 `PUT /api/v1/config/docker_hosts/{name}`，或者写进目录文件：

```yaml
docker_hosts:
  - name: build-1
    address: tcp://docker-1.example.com:2376
    tls: true
    ca_file: docker-ca.pem       # 各拨测节点密钥目录中的文件，写文件名
    cert_file: docker-cert.pem
    key_file: docker-key.pem
```

然后在监控项表单的 **Docker 主机**里选择它（`docker: {host: build-1}`）。检测这个监控项的每个拨测节点都会向这个 Engine 查询。

- **TLS 的用法与 `docker --tlsverify` 相同。** 拨测程序用 `ca_file`（不填时用它自带的根证书）校验 Engine 的证书，证书上要有 `server_name`（不填时为地址中的主机名）；设置了 `ignore_tls` 时不校验。拨测程序出示 `cert_file` 和 `key_file` 里的客户端证书。这些都是各拨测节点[密钥目录](catalogue.md#probe-results)中的文件名。把 Docker 客户端用的三个文件（`ca.pem`、`cert.pem`、`key.pem`）复制到检测这个监控项的每个拨测节点上。私钥留在拨测节点上，Beacon 只保存文件名。
- **Docker 主机不能是 Unix 套接字。**
- **修改 Docker 主机**会立即影响所有使用它的监控项。还有监控项使用它时，不能删除。
- **Engine 信任的客户端证书拥有 Engine 的全部权限**，和套接字一样。条件允许时，在 Engine 前面放上文那个只允许查看容器的代理，用 TLS 和 `ssl_verify_client on` 监听，把这个代理作为 Docker 主机。

拨测节点连不上 Engine 时，检测会失败并说明原因：`dns` 或 `connect`（这个地址上没有 Engine，详情里写着地址）、`timeout`、`tls`（Engine 的证书校验不通过，或者 Engine 拒绝了拨测程序的证书）、`config`（密钥目录里缺文件，或者文件不是 PEM 格式的证书和私钥）、`http_status`（Engine 启用了 TLS，但检测时没有用 TLS）。`cert_expiry_days` 会在 Engine 的证书到期前提醒。检测协议低于第七版的拨测程序不会收到这个监控项，也不会上报它的结果。

## Tailscale ping {#tailscale}

`tailscale` 监控项从每个拨测节点 ping 你的 tailnet 里的一个节点，和 `tailscale ping` 一样，不受节点防火墙规则影响。拨测节点所在的主机都要已加入这个 tailnet。

- **正常**：在超时之内收到 pong。pong 的延迟就是响应时间。每次检测都会注明 pong 是**直连**还是**经中继**到达（经 DERP 或对等中继）；`probe_tailscale_direct` 为 1 或 0，可以写进告警规则，`probe_tailscale_latency_seconds` 是延迟。走中继时，拨测程序每隔一秒再 ping 一次，最多两次。
- **故障**：`no_reply`（超时之前没有 pong）、`dns`（没有这个名字的节点）、`connect`（没有这个地址的节点）或 `tailscale`（拨测节点所在主机没有 Tailscale、Tailscale 没有运行，或者拒绝了拨测程序）。
- **从哪里检测**：`locations` 或 `regions` 要写所在主机已加入 tailnet 的拨测节点。中心所在的主机已加入 tailnet 时，也可以用 Beacon 自身的拨测节点。

拨测程序通过 Unix 套接字访问所在主机上 `tailscaled` 的本地 API：Linux 上是 `/var/run/tailscale/tailscaled.sock`，macOS 上开源版 `tailscaled` 是 `/var/run/tailscaled.socket`，或者是 `beacon-probe -tailscale-socket` 指定的套接字（使用参考部署的 unit 时，在 `/etc/beacon-probe/agent.env` 里设置 `BEACON_PROBE_TAILSCALE_SOCKET`）。拨测程序不需要 root、用户组或密钥；在容器里运行时，需要把这个套接字挂载进去。没有套接字时（例如 Windows，或者 macOS 上的应用版），拨测程序改为运行 PATH 里的 `tailscale` 命令。

## 真实浏览器里的页面 {#browser}

`browser` 监控项在每个拨测节点用真实的 Chromium 加载页面并运行页面脚本。普通 HTTP 请求判断不了的页面用它检测。

```json
{"id": "shop", "name": "Shop", "type": "browser", "target": "https://shop.example.com/", "locations": ["edge-1", "edge-2"],
 "timeout": 30, "browser": {"keyword": "Add to basket", "viewport_width": 390, "viewport_height": 844}}
```

- **读取文字的时间**：load 事件之后，等页面网络空闲半秒（最多等五秒）时读取一次；必须出现的关键词还没出现时，每秒再读一次。
- **响应时间**就是加载时间，从请求页面算到 load 事件。
- **每次检测**都打开一个新的浏览器上下文，不带 Cookie 和缓存，使用给定的视口（默认 1280×720，最大 1920×1080）。设置 `ignore_tls` 后接受任何证书。不支持 `ip_version`，也不支持单独设置请求头、凭据或代理。
- **从哪里检测**：`locations` 或 `regions` 要写配有浏览器的拨测节点。

**浏览器所见。** 检测失败时，拨测程序把当时视口的截图发给 Beacon（JPEG，最大 1 MiB）。持续失败期间每五分钟再发一张，恢复时发一张，正常期间每小时发一张。

Beacon 为每个拨测节点保留最近一次失败和最近一次通过的截图，最多 30 天，前提是这个监控项和拨测节点仍在用浏览器检测这个页面。网关没有收到的截图不会补发。可以在这些地方查看：

- **控制台**：监控项详情的**浏览器所见**；告警详情显示告警期间拍下的截图。
- **API**：`GET /api/v1/monitors/{id}` 在 `screenshots` 里列出截图，每张都有图片的 `url`：`GET /api/v1/monitors/{id}/screenshots/{location}/failure`（或 `success`），需要 `status:read`。
- **告警**：`get_alert` 列出告警期间的截图，时间线里每张截图都有一条 `screenshot` 事件。
- **Agent**：MCP 工具 `get_monitor` 加 `screenshot: "failure"`（用 `location` 选择拨测节点），返回结果里有这张图片。

**给拨测节点配置浏览器。** 拨测程序不带浏览器，它通过 DevTools 协议控制你提供的浏览器。浏览器只能在拨测节点上设置，中心不能指定：用 `beacon-probe -browser`；使用参考部署的 unit 时，在 `/etc/beacon-probe/agent.env` 里设置 `BEACON_PROBE_BROWSER`。取值是下面两种之一：

- `http://127.0.0.1:9222`：用 `--remote-debugging-port=9222` 启动的 Chromium。每次检测前，拨测程序从它获取 DevTools 地址（`/json/version`）。Chromium 只响应用 IP 地址或 `localhost` 发来的请求，不响应用主机名发来的。
- `ws://…` 或 `wss://…`：浏览器的 DevTools WebSocket 地址，例如浏览器服务提供的地址。

浏览器需要几百 MB 内存，页面复杂时更多。请把它放在内存充裕的主机上，可以和拨测节点在同一台，也可以是拨测节点能访问的另一台机器。用 Docker 时可以运行 [browserless](https://github.com/browserless/browserless)：

```bash
docker run -d --name chromium --restart unless-stopped -p 127.0.0.1:3000:3000 \
  -e TOKEN=a-long-random-token -e CONCURRENT=4 ghcr.io/browserless/chromium
```

拨测节点上设置 `BEACON_PROBE_BROWSER=ws://127.0.0.1:3000?token=a-long-random-token`。也可以直接以无界面模式运行 Chromium：

```bash
chromium --headless=new --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 \
  --user-data-dir=/var/lib/beacon-chromium
```

拨测节点上设置 `BEACON_PROBE_BROWSER=http://127.0.0.1:9222`。然后重启拨测程序。

- **DevTools 端口只允许拨测程序访问。** 能连上它的人可以控制浏览器，打开并读取浏览器能访问的所有内容。让它只监听回环接口，或只监听拨测节点能访问的网络；服务支持令牌时请设置令牌，拨测程序的日志不会显示令牌。
- **同时最多加载两个页面。** 其余检测排队，轮到时才开始计时。
- **拨测程序的内存占用**：每个页面最多一张截图（1 MiB，发出后不再保留）和页面文字（一百万个字符）。

## 失败原因 {#reasons}

每次检测失败都会记录原因，可以在监控项的详情、`get_alert` 和 VictoriaMetrics 的 `probe_failure_info{reason}` 里看到。`http_status`、`body`、`keyword`、`dns_answer`、`json_query`、`value` 和证书过期时，旁边的 `seen` 和 `expected` 给出检测到的内容和应有的内容（`502`、`2xx`），监控项的状态和状态变化、告警的注解以及通知里都有：

| 原因 | 发生了什么 |
| --- | --- |
| `dns` | 域名无法解析 |
| `dns_answer` | 域名能解析，但不是预期的结果 |
| `connect` | 连接被拒绝或被重置，或者拨测程序的 `-docker-host`、Docker 主机的地址上没有 Docker Engine 应答 |
| `proxy` | 连不上监控项的代理，或代理拒绝了拨测节点（密码不对、规则不允许） |
| `timeout` | 没有按时应答 |
| `tls` | TLS 握手或证书出错 |
| `not_ssl` | 要求 HTTPS，但对方是明文 HTTP |
| `redirects` | 重定向次数超过允许值 |
| `http_status` | 状态码不在监控项接受的范围内 |
| `body`、`keyword` | 缺少关键词，或者出现了不应出现的关键词 |
| `json_query` | 不满足 JSON 查询的条件 |
| `protocol` | 返回的内容类型不对：不是 JSON，不是该数据库、消息 Broker、邮件服务器、SNMP 代理、RADIUS 或游戏服务器的协议，或者不是基于 HTTP/2 的 gRPC |
| `banner` | 服务器返回的内容与预期不符：TCP 返回的行不对、返回了错误、拒绝了请求，或者值与 `expected` 不同 |
| `no_reply` | ping 没有收到 ICMP 应答，或者 Tailscale ping 没有收到 pong |
| `auth`、`manifest` | 凭据被拒绝（数据库、Redis、MQTT Broker、RabbitMQ、Kafka、RADIUS 服务器、镜像仓库、Docker 套接字代理、NTLM 登录）或服务器不提供 NTLM，或者镜像仓库没有这个 manifest |
| `alarm` | RabbitMQ 集群或所查节点有内存或磁盘告警 |
| `topic` | Kafka 主题不存在或出错，有分区没有 Leader，或者 Leader 拒绝了写入的消息 |
| `no_such_object`、`value` | SNMP 代理没有这个 OID；它的值不满足条件 |
| `oauth2` | 没有从 OAuth 2 令牌端点拿到令牌：客户端被拒绝、返回的不是令牌，或者连不上。这时不会访问目标 |
| `grpc_…` | gRPC 调用以这个状态失败：`grpc_unimplemented`（没有健康检查服务）、`grpc_not_found`（服务器没有这个服务）、`grpc_unavailable`、`grpc_unauthenticated` 等。代理返回的 HTTP 状态按 gRPC 客户端的方式换算：502、503 和 504 算 `grpc_unavailable` |
| `not_serving` | gRPC 健康检查服务返回的不是 `SERVING` |
| `not_found`、`not_running`、`unhealthy` | Docker Engine 没有这个容器；容器没有运行（拨测程序的日志和 `probe_docker_container_state` 会说明是已退出、暂停还是正在重启）；容器的健康检查不是 `healthy` |
| `browser` | 拨测节点没有浏览器（`-browser`），或者连不上、控制不了浏览器（[真实浏览器里的页面](#browser)） |
| `tailscale` | 拨测节点所在主机没有 Tailscale（没有本地 API 套接字，也没有 `tailscale` 命令）、Tailscale 没有运行，或者拒绝了拨测程序（[Tailscale ping](#tailscale)） |
| `config` | 监控项的设置或拨测节点的条件不允许执行这次检测 |
| `no_push` | 推送监控的任务没有按时上报 |
| `push_down` | 推送监控的任务上报了 `down` |
| `upside_down` | 检测通过，但监控项设置了反转 |

**立即检测。** 在监控项的详情里点**立即检测**。也可以发送 `POST /api/v1/probe-now`，把监控项的 id 填在 `service` 里（`{"service": "shop"}`，需要 `alerts:write`），或者用 MCP 工具 `probe_now`。所有拨测节点立即检测，并在等待时间内返回结果（默认 45 秒，最多 90 秒）。推送、分组和已暂停的监控项不能立即检测（`monitor.not_probed`）。

某个监控项只在一个拨测节点总是失败时，见[某个目标一直失败](../self-hosting/troubleshooting.md#a-target-always-fails)。
