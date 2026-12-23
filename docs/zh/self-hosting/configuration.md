---
sourceHash: sha256-c6b2fa59
---

# 配置

Beacon 的配置都保存在自己的数据库里，没有 `config.yaml` 文件。配置分两类：

- **系统设置和密钥**：公开访问地址、受信任的代理、告警路由、VictoriaMetrics 地址、SSH 服务、飞书应用、群机器人、手机通知、升级通知和自愈规则。用 `<data-dir>/master.key` 加密。在控制台里修改；也可以用 `GET` 和 `PATCH /api/v1/settings/{section}` 改一个分区，用 `GET` 和 `PUT /api/v1/settings` 改全部。
- **监控项和目录**：检测什么、从哪里检测，以及状态页。每次修改都保留版本。在**监控项**（`/workspace/monitors`）、**状态页**（`/workspace/status-pages`）和**监控 › 拨测节点**里修改，也可以用 REST、MCP 或 `beacon config`，见[监控服务](../guide/monitoring.md)。

示例以[装在服务器上](install.md)里的参考部署为准。

## 启动参数 {#startup-flags-and-seed-variables}

`beacon serve` 只需要：

- 数据目录（`-data-dir`，默认 `/var/lib/beacon`）；
- 监听地址（`-listen`、`-gateway-listen`、`-ssh-listen`）；
- 使用 PostgreSQL 时，`-storage postgres -postgres-dsn-file FILE`（[跑在 PostgreSQL 上](postgres.md)）。

每个参数都有对应的环境变量：`BEACON_DATA_DIR`、`BEACON_LISTEN`、`BEACON_GATEWAY_LISTEN`、`BEACON_SSH_LISTEN`、`BEACON_STORAGE_DRIVER`、`BEACON_POSTGRES_DSN_FILE`；[主备部署](postgres.md#a-primary-and-a-standby)用 `BEACON_HA`、`BEACON_HA_NAME` 和 `BEACON_HA_ID`。

数据库为空时，首次启动从环境变量取初始值。`compose.yaml` 给出的有 `BEACON_PUBLIC_URL`、`BEACON_SSH_PUBLIC_ADDRESS`、`BEACON_VM_URL`、`BEACON_TRUSTED_PROXIES`、`BEACON_LANGUAGE`、`BEACON_TIMEZONE`，以及 `BEACON_BUILTIN_PROBE: "off"`（关闭 [Beacon 自身的拨测节点](probes.md#beacons-own-location)）。之后要在设置里修改，再改 `compose.yaml` 不起作用。

API 的每个分区在控制台里都有对应的页面。表单只列出常用的设置，其他设置通过 API 修改。所有字段见[系统设置](../reference/config.md)。

| 在控制台 | API 分区 | 包含的设置 |
| --- | --- | --- |
| **系统设置 › 常规** | `general` | `public_url`、`trusted_proxies`、`language`（`zh` 或 `en`）、`timezone`、`branding`、`pages.link_ttl`；只能通过 API 改的有 `links` 和 `oauth.client_id_documents` |
| **系统设置 › 安全** | `security` | `security`（`require_two_factor`、`session_lifetime`、`recent_sign_in`） |
| **堡垒机 › SSH 访问** | `ssh` | `ssh`（`public_address`、`source_addresses`、`keep`、`connectivity_check`、`connectivity_accounts`、`recordings`、`recordings_s3`），S3 的访问密钥在 `secrets` 里提交 |
| **系统设置 › 存储** | `storage` | `storage.audit.retention`、`storage.incident_retention`、`victoriametrics`（密码在 `secrets` 里提交）；只能通过 API 改的有 `storage.audit.checkpoint_interval` 和 `gateway.exercise_target` |
| **监控 › 拨测节点**里的 `beacon` | `probe` | `builtin_probe` |
| **监控**里的**通知规则**、**通知渠道**和**故障自愈**；healthchecks.io 在**系统设置 › 常规** | `alerting` | 接收人（`feishu.on_call`）、`escalation.critical`、`ack_ttl`；飞书应用（`feishu.domain`、`feishu.chat_id`、应用 ID 和密钥）、群机器人、Pushover、Bark；自愈规则（`agents`）；healthchecks.io；只能通过 API 改的有 `routing`、`warning` 和 `info` 级别的 `escalation`、`feishu` 的其余字段（`callback`、`monthly_budget`、`webhook_keyword` 以及回调的密钥）、`changes.keep`，以及已由[通知渠道](../guide/monitoring.md#channels)取代的旧设置 `notification_webhook` 和 `slack` |
| **密码库 › 设置**（所有者） | `vault` | `credentials`（`allowed_hosts`、`exposed_password_check`、`two_factor_directory_check`、`admins`、`attachment_max_mib`、`attachment_vault_max_mib`、`send_file_max_mib`），Have I Been Pwned 的 API 密钥在 `secrets` 里提交 |
| **系统设置 › 邮箱** | `email` | `email`（`host`、`port`、`security`、`username`、`from`、`from_name`），邮件服务器的密码在 `secrets` 里提交（[邮件](../guide/people.md#email)） |

其他通知渠道和计划维护不在这些分区里：在**监控 › 通知渠道**和**监控 › 计划维护**里管理，或通过 `/api/v1/notification-channels` 和 `/api/v1/maintenance` 管理。

## 加密保存的密钥 {#encrypted-secrets-in-the-database}

首次启动时，Beacon 生成 `<data-dir>/master.key`（权限 `0600`）、SSH 服务的主机密钥、SSH CA 密钥和规则引擎的 bearer 令牌。后三项加密后存入数据库。

- **规则引擎的令牌**：`install.sh` 用 `beacon config rules-token` 导出到 `secrets/rules-token`（属主 `65532`、权限 `0400`），供 `vmalert` 向网关认证。
- **聊天和手机通知的凭据**：在**监控 › 通知渠道**里填写，或放在 `PATCH /api/v1/settings/alerting` 的 `secrets` 对象里提交。自愈规则和它们的密钥在**监控 › 故障自愈**里填写，或在同一个 `PATCH` 里用 `settings.agents` 和 `secrets.agent_secrets` 提交（[故障自愈](../guide/on-call.md)）。
- **其他通知渠道的密钥**：保存渠道时加密，之后不再显示。

密钥只能写入，不能读出：日志、错误信息、`GET /api/v1/settings` 和各分区的 `GET` 都不会返回密钥的值，`configured_secrets` 只说明每项是否已设置。传 `""` 清除一项密钥，不传则保持不变。

## 修改设置 {#applying-a-change}

保存后立即生效，不用重启容器。

1. **读取**：以所有者身份打开这个分区的页面，或调用 `GET /api/v1/settings/{section}`，取得该分区和它的 `version`。
2. **修改并保存**，或发送 `PATCH /api/v1/settings/{section}`：带上 `if_version`，改动的键放在 `settings` 里（JSON merge patch），密钥放在 `secrets` 里。Beacon 会检查每个字段；有人先保存了更新的版本时，返回 `settings.conflict`。`PUT /api/v1/settings` 会替换整个 `settings` 对象，所以要在 `GET /api/v1/settings` 返回的内容上修改。
3. **核对**：操作日志里有 `settings.update`，告警群收到通知。

用 `POST /api/v1/settings/rules-token` 或 `beacon config rules-token -rotate` 轮换规则引擎的令牌后，再执行一次 `sudo ./install.sh`，让 `vmalert` 读取新的 `secrets/rules-token`。

## 配置文件 {#importing-and-exporting-configuration-files}

首次安装时，`install.sh` 把 `catalog/` 里的初始拨测节点、到期资源和状态页，以及 `monitors/monitors.yaml` 里的初始监控项导入数据库（`beacon config import /etc/beacon`，先预览改动）。导入旧格式的文件（`targets/*.yaml`、`targets/modules.yml`、目录里的心跳）时，会把它们转换成监控项。此后以数据库为准：

- **`beacon config import DIR`**：把目录作为一次修改导入，加 `-dry-run` 只预览改动。
- **`beacon config export DIR`**：把当前的目录和监控项导出为文件（`catalog/*.yaml`、`monitors/monitors.yaml`），可以存入 git。
- **`beacon config history`** 和 **`beacon config revert VERSION`**：查看历史版本，撤销修改。

导入整个目录时怎样处理文件里没有的条目，见[监控服务](../guide/monitoring.md#files-import-and-export)。
