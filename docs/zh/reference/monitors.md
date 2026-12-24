---
sourceHash: sha256-ba7ce323
description: "每种监控项的字段、默认值和取值范围，以及检测失败的原因。"
outline: [2, 3]
pageClass: rf-page rf-fields-page
---

<script setup>
import "../../.vitepress/reference/ref.css"
</script>

# 监控项类型

字段名与 API 和 `beacon config export` 相同。每种类型自己的字段，写在以类型命名的键下面：`"http": {"keyword": "ok"}`。

## 通用字段 {#common}

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  | 最多 150 个字符 |  |
| `id` | 由名称生成 | 最多 63 个 `a-z0-9._-` | 指标和告警中的 `service` 标签，不能修改 |
| `description` |  | 最多 2000 个字符 |  |
| `type` |  | [类型](#types)之一 |  |
| `target` |  |  | 见各类型 |
| `interval` | 60 | 20–86400，推送最多 2678400 | 两次检测间隔的秒数 |
| `timeout` | 20 | 1–120，小于 `interval` | 秒。间隔小于 25 时，默认是间隔的五分之四 |
| `retries` | 0 | 0–10 | 连续失败超过这个次数才算故障 |
| `retry_interval` | `interval` | 20–86400 | 失败后到下一次检测的秒数 |
| `resend_interval` | 0 | 0–1000 | 故障持续时，每隔多少次检测再通知一次，之后间隔逐次加倍，最长一天。`0` 表示不再通知 |
| `locations` | 全部 | 节点 ID | 从哪些拨测节点检测 |
| `regions` |  | `overseas`、`mainland` | 整个区域的拨测节点 |
| `ip_version` | 先 IPv4，后 IPv6 | `ip4`、`ip6` | 不适用于 `dns`、`browser`、`tailscale`、`push`、`group` |
| `cert_expiry_days` | 0 | 0–365 | 证书或域名到期前多少天告警。`0` 表示不告警 |
| `channels` |  | 渠道 ID | 要通知的渠道 |
| `severity` | `critical` | `critical`、`warning`、`info` |  |
| `tags` |  | 最多 20 个；名称 40、值 100 个字符 |  |
| `labels` |  | 最多 20 个；值 128 个字符 | 附加到指标和告警的标签 |
| `failure_domain` |  | 最多 128 个字符 | 会一起出故障的监控项，例如 `fra-dc1` |
| `machine` |  | `name`、`registration` | 故障时要登录的机器 |
| `parent` |  | 分组的 ID | 所属的分组 |
| `paused` | `false` |  | 不检测 |
| `upside_down` | `false` |  | 检测失败才算正常 |

## 类型 {#types}

### HTTP(s) {#http}

`http` · 目标：URL · 正常的条件：状态码可接受，关键词或 JSON 查询也符合。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `method` | `GET` | `GET`、`HEAD`、`POST`、`PUT`、`PATCH`、`DELETE`、`OPTIONS` |  |
| `headers` |  | 最多 30 个 |  |
| `body` |  | 最多 16 KiB |  |
| `accepted_status` | `200-299` | 状态码或范围 | 例如 `["200-299", "401"]` |
| `keyword` |  | 最多 1000 个字符 | 应答中必须包含 |
| `keyword_absent` | `false` |  | 应答中不能出现关键词 |
| `keyword_regex` | `false` |  | 关键词是正则表达式 |
| `json_query.path` |  |  | JSON 应答中的路径，例如 `data.status` |
| `json_query.operator` | `==` | `==`、`!=`、`<`、`<=`、`>`、`>=`、`contains` |  |
| `json_query.value` |  |  |  |
| `max_redirects` | 10 | 0–30 |  |
| `require_tls` | `false` |  | 没有使用 HTTPS 就算失败 |
| `ignore_tls` | `false` |  | 不验证证书 |

#### 高级字段 {#http-options}

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `basic_auth.username` |  |  |  |
| `basic_auth.password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `bearer_token_file` |  |  | [密钥目录](#secrets)里的文件 |
| `ntlm.username` |  |  | NTLMv2，用于 IIS、Exchange 和 SharePoint |
| `ntlm.password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `ntlm.domain` |  |  | 也可以写在用户名里：`EXAMPLE\probe` |
| `ntlm.workstation` |  |  |  |
| `oauth2.token_url` |  |  | 客户端凭据模式。令牌在到期前重复使用 |
| `oauth2.client_id` |  |  |  |
| `oauth2.client_secret_file` |  |  | [密钥目录](#secrets)里的文件 |
| `oauth2.scopes` |  | 最多 20 个 |  |
| `oauth2.endpoint_params` |  | 最多 20 个 | 例如 `audience` |
| `proxy_url` |  | `http://`、`https://`、`socks5://`、`socks5h://` | 其中不能带用户名 |
| `proxy_auth.username` |  |  |  |
| `proxy_auth.password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `tls_config.ca_file` | 系统证书 |  | 信任的 CA，PEM 格式 |
| `tls_config.cert_file` |  |  | 客户端证书，PEM 格式 |
| `tls_config.key_file` |  |  | 证书的私钥 |
| `tls_config.server_name` | URL 的主机名 |  | 证书上应有的名称 |

### 浏览器（Chromium） {#browser}

`browser` · 目标：URL · 正常的条件：页面在真实的 Chromium 中打开，状态码可接受，并且包含关键词。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `accepted_status` | `200-299` | 状态码或范围 |  |
| `keyword` |  | 最多 1000 个字符 | 脚本执行后，页面文字中必须包含 |
| `keyword_absent` | `false` |  |  |
| `keyword_regex` | `false` |  |  |
| `viewport_width` | 1280 | 200–1920 | 宽和高要一起填写 |
| `viewport_height` | 720 | 200–1080 |  |
| `ignore_tls` | `false` |  | 不验证证书 |

这种监控项要指定装有浏览器的拨测节点或区域。拨测程序用 `-browser`（`BEACON_PROBE_BROWSER`）连接浏览器：

```bash
docker run -d --name chromium --restart unless-stopped -p 127.0.0.1:3000:3000 \
  -e TOKEN=a-long-random-token -e CONCURRENT=4 ghcr.io/browserless/chromium
beacon-probe agent -browser 'ws://127.0.0.1:3000?token=a-long-random-token' …
```

用 `--remote-debugging-port=9222` 启动的 Chromium 也可以，写作 `http://127.0.0.1:9222`。这个端口只对拨测程序开放，因为能连接它就能操作浏览器。

一个拨测程序同时最多打开两个页面。拨测程序会上传截图（最大 1 MiB）：第一次失败时、失败期间每五分钟、恢复时各一张，正常期间每小时一张。每个拨测节点只保留最近一张失败和最近一张正常的截图，最长 30 天。

### TCP 端口 {#tcp}

`tcp` · 目标：`host:port` · 正常的条件：端口接受连接。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `query_response.send` |  |  | 发送的一行 |
| `query_response.expect` |  | 正则表达式 | 应答的一行必须匹配。各步骤依次执行 |

### Ping {#ping}

`ping` · 目标：主机 · 正常的条件：有 ICMP 应答。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `packets` | 1 | 1–10 |  |

Linux 上，拨测程序的用户组要在 `net.ipv4.ping_group_range` 范围内，或者有 `CAP_NET_RAW`，否则检测以 `config` 失败。

### Tailscale ping {#tailscale}

`tailscale` · 目标：节点的 Tailscale 地址、MagicDNS 名称或主机名 · 正常的条件：节点在 tailnet 内有应答。

这种监控项要指定主机已加入 tailnet 的拨测节点或区域。拨测程序通过 `/var/run/tailscale/tailscaled.sock` 访问主机上的 `tailscaled`，`-tailscale-socket`（`BEACON_PROBE_TAILSCALE_SOCKET`）可以指定其他路径；拨测程序运行在容器里时要挂载这个 socket。每次检测会显示是直连还是中继。

### DNS {#dns}

`dns` · 目标：域名；`PTR` 填地址 · 正常的条件：能解析，并且结果符合预期。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `record_type` | `A` | `A`、`AAAA`、`CNAME`、`MX`、`NS`、`TXT`、`SRV`、`PTR`、`CAA`、`SOA` |  |
| `resolver` | 拨测程序的 | `host`、`host:port` |  |
| `expected` |  |  | 解析结果中至少要有其中一个 |

### 推送 {#push}

`push` · 目标：无 · 正常的条件：任务在 `interval` 内上报。

任务用 `GET` 或 `POST` 请求它的**推送地址**：

```bash
curl -fsS "PUSH_ADDRESS?status=up&msg=done&ping=120"
```

`status` 是 `up`（默认）或 `down`，`msg` 是一段简短的文字，`ping` 是任务用时的毫秒数。地址只显示一次。地址丢失时，在监控项的菜单里点**新的推送令牌**重新生成。

### PostgreSQL {#postgres}

`postgres` · 目标：`host[:5432]` · 正常的条件：服务器有应答；填写用户时，查询返回预期的值。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 | 留空时只确认服务器有应答 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `database` |  | 最多 128 个字符 |  |
| `query` | `SELECT 1` | 最多 4096 个字符 |  |
| `expected` |  | 最多 1024 个字符 | 第一行第一列应当是这个值 |

为拨测单独建一个没有其他权限的账号。不使用 TLS 时，密码也不会以明文发送。

### MySQL / MariaDB {#mysql}

`mysql` · 目标：`host[:3306]` · 正常的条件：与 PostgreSQL 相同。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 | 留空时只确认服务器有应答 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `database` |  | 最多 128 个字符 |  |
| `query` | ping | 最多 4096 个字符 |  |
| `expected` |  | 最多 1024 个字符 | 第一行第一列应当是这个值 |

### Microsoft SQL Server {#sqlserver}

`sqlserver` · 目标：`host[:1433]` · 正常的条件：与 PostgreSQL 相同。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 | 留空时只确认服务器有应答 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `database` |  | 最多 128 个字符 |  |
| `query` | 只登录 | 最多 4096 个字符 |  |
| `expected` |  | 最多 1024 个字符 | 第一行第一列应当是这个值 |

只支持 SQL Server 身份验证。命名实例请填写它的端口。`expected` 支持数字、`bit` 和文本，其他类型要先转换。

### MongoDB {#mongodb}

`mongodb` · 目标：`host[:27017]` · 正常的条件：`hello` 或命令返回 `ok: 1`。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 | `hello` 不需要登录 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `auth_source` | `admin` |  | 用户所在的数据库 |
| `require_primary` | `false` |  | 只有可写的主节点才算正常 |
| `command` |  | JSON 对象 | 例如 `{"serverStatus": 1}` |
| `database` | `admin` |  | 执行命令的数据库 |
| `json_query.path` |  |  | 应答中的路径 |
| `json_query.operator` | `==` | `==`、`!=`、`<`、`<=`、`>`、`>=`、`contains` |  |
| `json_query.value` |  |  |  |

### Redis {#redis}

`redis` · 目标：`host[:6379]` · 正常的条件：`PING` 返回 `PONG`。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 | ACL 用户，要同时填写密码 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |

### MQTT {#mqtt}

`mqtt` · 目标：`host[:1883]`，使用 TLS 时为 `8883` · 正常的条件：服务器接受连接，并且主题上收到消息。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  | 最多 128 个字符 |  |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `topic` |  |  | 可以用通配符。保留消息也算 |
| `keyword` |  | 最多 500 个字符 | 消息中必须包含 |
| `json_query.path` |  |  | 消息中的路径 |
| `json_query.operator` | `==` | `==`、`!=`、`<`、`<=`、`>`、`>=`、`contains` |  |
| `json_query.value` |  |  |  |

### RabbitMQ {#rabbitmq}

`rabbitmq` · 目标：管理地址，例如 `https://rabbit.example.com:15672` · 正常的条件：有一个节点的健康检查没有告警。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `nodes` |  | 最多 20 个 URL | 其他节点，依次请求 |
| `username` |  |  | 必填，需要 `monitoring` 标签 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `ignore_tls` | `false` |  | 不验证证书 |

需要 RabbitMQ 3.8.10 或更高版本。

### Kafka {#kafka}

`kafka` · 目标：`host[:9092]` · 正常的条件：有 broker 应答，并且主题的每个分区都有 leader。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `brokers` |  | 最多 20 个 | 其他 broker，依次请求 |
| `topic` |  |  | 检测不会创建主题 |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `username` |  |  | SASL |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `mechanism` | `plain` | `plain`、`scram-sha-256`、`scram-sha-512` |  |
| `produce` | `false` |  | 同时向分区 0 写入一条消息 |
| `message` | `beacon-probe` |  |  |

### SMTP {#smtp}

`smtp` · 目标：`host[:25]`，使用 TLS 时为 `465` · 正常的条件：服务器返回问候并应答 `EHLO`。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `starttls` | `false` |  | 用 STARTTLS 升级，不能与 `tls` 同时使用 |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ignore_tls` | `false` |  | 不验证证书 |

### gRPC 健康检查 {#grpc}

`grpc` · 目标：`host:port` · 正常的条件：`grpc.health.v1.Health/Check` 返回 `SERVING`。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `service` | 整个服务器 |  |  |
| `plaintext` | `false` |  | 不使用 TLS 的 HTTP/2 |
| `ignore_tls` | `false` |  | 不验证证书 |
| `metadata` |  | 最多 30 个 | 键用小写字母，不能是 `grpc-…` |

### Docker 容器 {#docker}

`docker` · 目标：容器的名称或 ID · 正常的条件：容器在运行，并且健康检查通过。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `host` |  | [Docker 主机](#docker-hosts) | 留空时检查拨测节点所在机器上的 Docker |

没有 `host` 时要指定拨测节点。拨测程序读取 `/var/run/docker.sock`，或 `-docker-host`（`BEACON_PROBE_DOCKER_HOST`）指定的地址。

能访问这个 socket 就等于拥有机器的 root 权限。可以在拨测程序和 Docker 之间放一个只放行这一种请求的代理，并用 `-docker-host tcp://127.0.0.1:2375` 启动：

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

#### Docker 主机 {#docker-hosts}

**监控 › Docker 主机**里登记的是监听 TCP 端口的 Docker。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `name` |  | 最多 63 个 `a-z0-9-` |  |
| `address` |  | `tcp://host:port` | 不能是 Unix socket |
| `tls` | `false` |  | 使用 TLS 连接 |
| `ca_file` | 系统证书 |  | [密钥目录](#secrets)里的文件 |
| `cert_file` |  |  | 与 `key_file` 一起填写 |
| `key_file` |  |  |  |
| `server_name` | 地址的主机名 |  |  |
| `ignore_tls` | `false` |  | 不验证证书 |

### SNMP {#snmp}

`snmp` · 目标：`host[:161]`，UDP · 正常的条件：返回该 OID 的值，并且符合条件。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `version` | `2c` | `1`、`2c`、`3` |  |
| `community_file` | `public` |  | [密钥目录](#secrets)里的文件，用于 1 和 2c |
| `oid` |  |  | 必填 |
| `operator` | `==` | `==`、`!=`、`<`、`<=`、`>`、`>=`、`contains` |  |
| `expected` |  |  |  |
| `username` |  | 最多 32 个字符 | 以下均用于版本 3 |
| `auth_protocol` |  | `MD5`、`SHA`、`SHA224`、`SHA256`、`SHA384`、`SHA512` |  |
| `auth_password_file` |  | 至少 8 个字符 |  |
| `priv_protocol` |  | `DES`、`AES` | AES 即 AES-128，需要 `auth_protocol` |
| `priv_password_file` |  | 至少 8 个字符 |  |
| `context_name` |  | 最多 32 个字符 |  |

community 或加密密码错误时，显示为 `timeout`。

### RADIUS {#radius}

`radius` · 目标：`host[:1812]`，UDP · 正常的条件：服务器返回 Access-Accept。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `username` |  |  | 必填 |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |
| `secret_file` |  |  | 共享密钥，必填 |
| `nas_identifier` | `beacon-probe` |  |  |
| `called_station_id` |  |  |  |
| `calling_station_id` |  |  |  |

要在 RADIUS 服务器上把每个拨测节点的地址加为客户端。共享密钥错误时显示为 `auth` 或 `timeout`。

### 游戏服务器 {#game}

`game` · 目标：`host[:port]` · 正常的条件：服务器应答状态查询。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `protocol` |  | `minecraft`、`bedrock`、`source`、`quake3`、`fivem` | 必填。端口依次为 25565（或 SRV 记录）、19132、27015、27960、30120 |

### 容器镜像仓库 {#registry}

`registry` · 目标：镜像仓库的 `https` 地址 · 正常的条件：镜像仓库返回镜像的 manifest。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `repository` |  |  | 必填，例如 `library/busybox` |
| `reference` | `latest` |  | 标签或摘要 |
| `username` |  |  |  |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |

### Git 仓库 {#git}

`git` · 目标：仓库的 `https` 地址 · 正常的条件：仓库返回它的引用。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `username` |  |  |  |
| `password_file` |  |  | [密钥目录](#secrets)里的文件 |

### 域名到期 {#rdap}

`rdap` · 目标：域名 · 正常的条件：域名已注册，并读到到期日。

| 字段 | 默认 | 取值 | 说明 |
| --- | --- | --- | --- |
| `server` | `https://rdap.org` |  |  |

### 分组 {#group}

`group` · 目标：无 · 正常的条件：组内的监控项全部正常。

## 密钥 {#secrets}

监控项里不保存密码。以 `_file` 结尾的字段填写文件名，例如 `db-password`，文件放在每个相关拨测节点的 `/etc/beacon-probe/secrets`（`-secrets-dir`）里。填路径会被拒绝（`config.invalid`）。每次检测都会重新读取文件。

## 失败原因 {#reasons}

| 原因 | 控制台显示 | 说明 |
| --- | --- | --- |
| `dns` | DNS 解析失败 | 域名无法解析 |
| `dns_answer` | DNS 解析结果不符 | 能解析，但不是 `expected` |
| `connect` | 连接失败 | 连接被拒绝或重置，或该地址上没有 Docker |
| `timeout` | 已超时 | 超时没有应答 |
| `tls` | TLS 握手失败 | 握手失败或证书无效 |
| `not_ssl` | 未使用 TLS | 设置了 `require_tls`，却没有使用 HTTPS |
| `proxy` | 代理出错 | 代理无法连接，或拒绝了拨测程序 |
| `redirects` | 重定向次数过多 | 超过 `max_redirects` |
| `http_status` | HTTP 状态码不符 | 不在 `accepted_status` 中 |
| `body` | 未找到关键词 | HTTP、浏览器：没有出现关键词 |
| `keyword` | 关键词检查失败 | HTTP、浏览器：设置了 `keyword_absent`，关键词却出现了。MQTT：消息里没有关键词 |
| `json_query` | JSON 查询不符 |  |
| `auth` | 认证失败 | 凭据被拒绝，或服务器不支持 NTLM |
| `oauth2` | 未取得 OAuth 2 令牌 | 没有从令牌地址拿到令牌 |
| `banner` | 应答不符 | 返回错误，或值不是 `expected` |
| `protocol` | 协议错误 | 应答不是这种类型的协议 |
| `no_reply` | 无回显应答 | Ping、Tailscale |
| `manifest` | 找不到镜像清单 | 镜像仓库里没有这个镜像 |
| `alarm` | 资源告警生效中 | RabbitMQ：内存或磁盘 |
| `topic` | 主题不可用 | Kafka：主题不存在、没有 leader 或无法写入 |
| `no_such_object` | 没有这个 OID | SNMP |
| `value` | 值不符合条件 | SNMP |
| `not_serving` | 未在提供服务 | gRPC |
| `grpc_unavailable` | gRPC 状态 UNAVAILABLE | 以及其他 gRPC 状态。`grpc_unimplemented` 表示没有健康检查服务 |
| `not_found` | 找不到容器 |  |
| `not_running` | 容器未运行 |  |
| `unhealthy` | 容器不健康 |  |
| `browser` | 拨测节点没有浏览器 | 没有设置 `-browser`，或无法连接 |
| `tailscale` | 拨测节点没有 Tailscale | 没有 `tailscaled`，或没有运行 |
| `config` | 检测配置有误 | 缺少密钥文件，或拨测程序没有权限 |
| `no_push` | 未收到推送 |  |
| `push_down` | 任务报告了失败 | `status=down` |
| `upside_down` | 反转：检测通过 |  |
