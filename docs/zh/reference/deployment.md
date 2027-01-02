---
sourceHash: sha256-56a7064a
---

# 部署

## 环境要求 {#requirements}

| | |
| --- | --- |
| 系统 | Linux 上的 Docker Engine，或 Docker Desktop |
| Docker Compose | 2.24 或更高，用 `docker compose version` 查看 |
| 处理器和内存 | 2 核、4 GB。容器的内存上限：Beacon 512 MB，VictoriaMetrics 1 GB，Caddy 128 MB |

`compose.yaml` 也附在每个[版本](https://github.com/openlinkos/beacon/releases)里，`SHA256SUMS` 中有它的校验值。

## 变量 {#variables}

写在 `compose.yaml` 旁边的 `.env` 里，改完运行 `docker compose up -d`。

| 变量 | 默认值 | 用途 |
| --- | --- | --- |
| `BEACON_PUBLIC_URL` | `http://localhost:17001` | 打开 Beacon 的地址 |
| `BEACON_SSH_PUBLIC_ADDRESS` | `BEACON_PUBLIC_URL` 的主机名，端口 17002 | 自己电脑上的 ssh 要连的地址 |
| `BEACON_TRUSTED_PROXIES` | `docker` | [受信任的代理](#trusted-proxies)，用逗号分隔 |
| `BEACON_BIND` | `127.0.0.1` | 17001 端口监听的地址 |
| `BEACON_VERSION` | `compose.yaml` 对应的版本 | Beacon 的镜像版本 |
| `COMPOSE_PROFILES` | 无 | `https` 启动自带的 Caddy |
| `CADDY_SITES` | `BEACON_PUBLIC_URL` | Caddy 服务的全部地址，用逗号分隔，例如 `https://beacon.example.com, https://status.example.com` |
| `BEACON_STORAGE_DRIVER` | `sqlite` | `sqlite` 或 `postgres` |
| `BEACON_POSTGRES_DSN_FILE` | 无 | 存放 PostgreSQL 连接串的文件 |
| `BEACON_HA`、`BEACON_HA_ID`、`BEACON_HA_NAME` | 关闭 | [主备](#standby) |

前三个变量改了值，下次启动时会写进系统设置。在控制台里改过的设置会一直保留，直到变量的值再变。

下面这些只在第一次启动时读取，之后在控制台里修改：

| 变量 | 用途 |
| --- | --- |
| `BEACON_LANGUAGE`、`BEACON_TIMEZONE` | 告警和消息的语言（`zh` 或 `en`）和时区。不填时，在创建第一个账号时选择 |
| `BEACON_BUILTIN_PROBE` | `off`：Beacon 自己不检测监控项 |
| `BEACON_VM_URL`、`BEACON_VM_USER`、`BEACON_VM_PASSWORD` | [VictoriaMetrics](#victoriametrics) 的地址、用户名和密码 |
| `BEACON_SSH_HOST_KEY`、`BEACON_SSH_CA_KEY` | 沿用已有的 SSH 主机密钥和证书签发密钥，两个要一起给 |
| `BEACON_RULES_TOKEN` | 沿用已有的规则引擎令牌 |

密码、密钥和令牌的变量名加上 `_FILE`，就从文件读取。

## 端口 {#ports}

| 端口 | 监听 | 用途 |
| --- | --- | --- |
| 17001 | `127.0.0.1` | 控制台、API、MCP、kubectl、状态页、拨测节点和推送监控 |
| 17002 | 所有地址 | SSH |
| 80、443、443/udp | 所有地址，启用 `https` 时 | Caddy |
| 17006 | 不开放 | 用 `metrics:read` 令牌查询指标 |
| 8428 | 不开放 | VictoriaMetrics |

经过反向代理访问时，`/metrics` 返回 404，`/readyz` 不显示原因。在服务器上直接访问 `http://127.0.0.1:17001`，两个地址都能看到完整内容。

## 受信任的代理 {#trusted-proxies}

Beacon 从代理转发的请求里读取访问者的真实地址，并且只信任这里列出的代理。`docker` 表示 Beacon 容器所在的网络，包括同一台服务器上的代理。

代理在另一台机器上时：

```bash
BEACON_BIND=10.0.0.5
BEACON_TRUSTED_PROXIES=docker, 10.0.0.9
```

`10.0.0.5` 是这台服务器的内网地址，`10.0.0.9` 是代理的地址。Docker Desktop 和 rootless Docker 不要这样开放 17001，否则访问者可以伪造地址。

代理要原样传递 `Host`，用 `X-Forwarded-For` 传递访问者的地址，允许 WebSocket 和 32 MB 的请求体。

## 卷 {#volumes}

| 卷 | 内容 |
| --- | --- |
| `beacon_beacon-data` | 数据库 `beacon.db`、密钥文件 `master.key`、录像 `recordings/`、密码库附件 `vault-attachments/`。[要备份](../guide/backup.md) |
| `beacon_victoriametrics-data` | 400 天的监控历史 |
| `beacon_caddy-data` | 证书，丢失后自动重新申请 |

## PostgreSQL {#postgresql}

需要 PostgreSQL 14 或更高，一个单独的数据库和它的所有者账号。

1. 新建 `compose.override.yaml`：

   ```yaml
   services:
     beacon:
       environment:
         BEACON_STORAGE_DRIVER: postgres
         BEACON_POSTGRES_DSN_FILE: /run/secrets/postgres-dsn
       secrets: [postgres-dsn]
   secrets:
     postgres-dsn:
       environment: POSTGRES_DSN
   ```

2. 在 `.env` 里写连接串：

   ```bash
   POSTGRES_DSN=postgres://beacon:密码@db.example.com:5432/beacon?sslmode=verify-full
   ```

3. 已经在用 SQLite 时，先迁移数据。PostgreSQL 里的数据库必须为空：

   ```bash
   docker compose stop beacon
   docker compose run --rm beacon storage migrate -to postgres -postgres-dsn-file /run/secrets/postgres-dsn
   ```

4. 运行 `docker compose up -d`。

备份时先照常[备份](../guide/backup.md)数据卷，里面有密钥文件和录像，再用 `pg_dump` 备份数据库。数据库比数据卷旧时，密码库无法打开。恢复时先停止 Beacon，恢复数据库，再恢复数据卷。

## 主备 {#standby}

两台服务器共用一个 PostgreSQL。主机停止约 15 秒后，备机接替。

| 两台都要有 | |
| --- | --- |
| 同一个 `master.key` | 复制到备机的数据卷 |
| 同一个连接串 | 见上一节 |
| 同一个录像存储桶 | 在**堡垒机 › SSH 访问**里，把录像存到 S3 兼容存储 |
| `BEACON_HA=true` | 写在 `.env` 里 |
| 各自的 `BEACON_HA_ID` | 例如 `a` 和 `b` |

让前面的负载均衡把请求发给 `/healthz` 返回 200 的那台。切换时，正在进行的会话和工具调用会断开，要重新连接。启用主备后不能使用密码库。

## 外部 VictoriaMetrics {#victoriametrics}

第一次启动之前，新建 `compose.override.yaml`：

```yaml
services:
  beacon:
    environment:
      BEACON_VM_URL: https://metrics.example.com
    depends_on: !reset []
  victoriametrics: !reset null
```

用户名和密码写在 `.env` 的 `BEACON_VM_USER` 和 `BEACON_VM_PASSWORD` 里。启动过之后，在**系统设置 › 存储**里修改。

## vmalert {#vmalert}

[告警规则](alert-rules.md)由 Beacon 自己计算，安装时无需 vmalert。要运行 `deploy/rules/` 里的规则，或继续使用已有的规则文件，再加上它：

1. 从 [deploy 目录](https://github.com/openlinkos/beacon/tree/main/deploy)取 `compose.vmalert.yaml`、`metrics/` 和 `rules/`，放在 `compose.yaml` 旁边。规则写在 `rules/` 里。

2. 运行 `docker compose exec beacon beacon config rules-token`，把显示的令牌写进 `.env`：

   ```bash
   BEACON_RULES_TOKEN=令牌
   COMPOSE_FILE=compose.yaml:compose.vmalert.yaml
   ```

3. 运行 `docker compose up -d`。

如果已有 `compose.override.yaml`，把它也加进 `COMPOSE_FILE`。停用 vmalert 后，在**系统设置 › 存储**里关闭**Watchdog 中断时提醒**。

## 二进制部署 {#without-containers}

1. 从[版本页](https://github.com/openlinkos/beacon/releases)下载 `beacon`，有 Linux 和 macOS 的 x86_64 和 arm64 版。再下载 [VictoriaMetrics](https://github.com/VictoriaMetrics/VictoriaMetrics/releases)。

2. 启动 VictoriaMetrics：

   ```bash
   victoria-metrics-prod -httpListenAddr=127.0.0.1:8428 -storageDataPath=./metrics -retentionPeriod=400d
   ```

3. 启动 Beacon：

   ```bash
   export BEACON_DATA_DIR="$PWD/data"
   BEACON_PUBLIC_URL=http://localhost:17001 BEACON_VM_URL=http://127.0.0.1:8428 beacon serve
   ```

4. 在另一个终端里设置同样的 `BEACON_DATA_DIR`，运行 `beacon setup`。

代理在同一台机器上时，把 `BEACON_TRUSTED_PROXIES` 设为 `127.0.0.1`。全部参数见[命令行](cli.md)。

## 从 install.sh 迁移 {#from-install-sh}

旧的文件可以继续使用：在 `.env` 里改 `BEACON_VERSION`，再运行 `docker compose pull && docker compose up -d`。

要改用单个 `compose.yaml`，先[备份](../guide/backup.md)，再在原目录里操作：

1. 把旧文件移开：

   ```bash
   cd /opt/beacon
   mkdir old && mv .env compose.yaml Caddyfile install.sh rules metrics secrets catalog monitors old/
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   ```

2. 新建 `.env`，写上原来的两个域名：

   ```bash
   BEACON_PUBLIC_URL=https://status.example.com
   COMPOSE_PROFILES=https
   CADDY_SITES=https://status.example.com, https://metrics.example.com
   ```

3. 启动，再删除旧的网络：

   ```bash
   docker compose up -d --remove-orphans
   docker network rm beacon
   ```

4. 在**系统设置 › 存储**里关闭**Watchdog 中断时提醒**。

账号、机器、拨测节点和正在进行的告警都会保留。

## 密钥存储 {#secrets}

| 内容 | 保存方式 |
| --- | --- |
| 账号的密码 | argon2id 哈希 |
| 令牌、会话、一次性链接、连接令牌 | SHA-256 哈希，只在生成时显示一次 |
| 通知渠道、邮箱和对象存储的密钥 | 用 `master.key` 加密，保存后不再显示 |
| SSH 主机密钥和证书签发密钥 | 用 `master.key` 加密 |
| 集群的凭据，数据库和 Telnet 设备的用户名和密码 | 用 `master.key` 加密，保存后不再显示 |
| 密码库的条目和附件 | AES-256-GCM，密钥由 `master.key` 派生 |
| Send 的内容 | 在浏览器里加密，密钥只在链接里 |
| 会话的录像 | 不加密，只有 Beacon 的系统账号能读 |

同时拿到 `master.key` 和数据库就能读出全部密钥，所以两者要分开保存。发现安全问题，请按[安全政策](https://github.com/openlinkos/beacon/blob/main/SECURITY.md)私下报告。
