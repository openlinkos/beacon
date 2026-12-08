---
sourceHash: sha256-7585a58c
---

# 配置

Beacon 将所有运行配置和加密密钥保存在自身数据库中，不再使用需要手工维护和重启生效的本地 `config.yaml` 文件：

- **系统设置与密钥**：公开访问地址、受信任代理、告警路由、VictoriaMetrics 地址、SSH 通道选项、飞书应用与群机器人、手机升级通知、升级策略与 Agent 唤醒钩子。统一由 `<data-dir>/master.key` 加密存储在数据库中，可在控制台**设置**（`/workspace/settings`，每个分区一页）、用 `GET` 与 `PATCH /api/v1/settings/{section}` 逐个分区，或用 `GET` 与 `PUT /api/v1/settings` 整体在线修改并热重载。
- **监控和目录**：检测什么、从哪里检测，以及通知渠道、维护和状态页。按版本保存在数据库中，可在**监控**（`/workspace/monitors`）、**状态页**（`/workspace/status-pages`）、REST、MCP 或 `beacon config` 中修改。详见[检测一个服务](../guide/monitoring.md)。

示例以[装在服务器上](install.md)里的参考部署为准。

## 启动参数与初始环境变量 {#startup-flags-and-seed-variables}

`beacon serve` 只需要：

- 数据目录（`-data-dir`，默认 `/var/lib/beacon`）；
- 监听端口参数（`-listen`、`-gateway-listen`、`-ssh-listen`）；
- 在 PostgreSQL 上，`-storage postgres -postgres-dsn-file FILE`（见[跑在 PostgreSQL 上](postgres.md)）。

每个参数都有对应的环境变量：`BEACON_DATA_DIR`、`BEACON_LISTEN`、`BEACON_GATEWAY_LISTEN`、`BEACON_SSH_LISTEN`、`BEACON_STORAGE_DRIVER`、`BEACON_POSTGRES_DSN_FILE`。

空数据库首次启动时，`compose.yaml` 通过环境变量（`BEACON_PUBLIC_URL`、`BEACON_SSH_PUBLIC_ADDRESS`、`BEACON_VM_URL`、`BEACON_TRUSTED_PROXIES`、`BEACON_LANGUAGE`、`BEACON_TIMEZONE`，以及 `BEACON_BUILTIN_PROBE: "off"`，因为它的检测程序在中心旁边运行）写入初始值，开箱即可在 Caddy 后工作。这些变量只用来初始化空数据库：之后的修改在设置里做，改 `compose.yaml` 不起作用。

[系统设置参考](../reference/config.md)逐项列出所有运行参数和密钥字段。

控制台**设置**的每个分区就是 API 的一个分区。表单只列出最常改的设置，同一分区里的其他设置通过 API 修改。

| 在控制台 | API 分区 | 决定什么 |
| --- | --- | --- |
| **设置 › 常规** | `general` | `public_url`、`trusted_proxies`、`language`（`zh` 或 `en`）、`timezone`、`branding`、`pages.link_ttl`；只能通过 API 改的有 `links` 和 `oauth.client_id_documents` |
| **设置 › 安全** | `security` | `security`（`require_two_factor`、`session_lifetime`、`recent_sign_in`） |
| **设置 › SSH 通道** | `ssh` | `ssh`（`public_address`、`source_addresses`、`keep`、`connectivity_check`、`connectivity_accounts`、`recordings`、`recordings_s3`），S3 密钥作为密钥字段 |
| **设置 › 存储** | `storage` | `storage.audit.retention`、`storage.incident_retention`、`victoriametrics`（密码作为密钥字段）；只能通过 API 改的有 `storage.audit.checkpoint_interval` 和 `gateway.exercise_target` |
| **设置 › 告警** | `alerting` | 飞书应用（`feishu.domain`、`feishu.chat_id`、应用 ID 和密钥、值班人员 `feishu.on_call`）与群机器人、`escalation.critical`、`ack_ttl`、Pushover、Bark、healthchecks.io 和唤醒 Agent 的 `agents` 钩子；只能通过 API 改的有 `routing`、`warning` 和 `info` 级别的 `escalation`、`feishu` 的其余字段（`callback`、`monthly_budget`、`webhook_keyword` 以及回调的密钥）、`changes.keep`，以及由[通知渠道](../guide/monitoring.md#channels)取代的旧设置 `notification_webhook` 和 `slack` |
| **密码库 › 工具**（所有者） | `vault` | `credentials`（`allowed_hosts`、`exposed_password_check`、附件上限） |
| **设置 › 邮箱** | `email` | `email`（`host`、`port`、`security`、`username`、`from`、`from_name`），邮件服务器的密码作为密钥（[邮件](../guide/people.md#email)） |

通知渠道不属于设置的分区：它有自己的页面（**通知渠道**，**设置**里也有入口）和自己的路由（`/api/v1/notification-channels`）。

## 数据库中的加密密钥 {#encrypted-secrets-in-the-database}

首次启动时，Beacon 自动生成 `<data-dir>/master.key`（权限 `0600`）、SSH 通道主机密钥、SSH CA 密钥以及规则引擎 bearer 令牌，并加密写入数据库。

- **`install.sh` 自动导出 `secrets/rules-token`**：通过 `beacon config rules-token` 写出（属主 `65532`、权限 `0400`），供 `vmalert` 向网关认证。
- **聊天与手机通知的凭据**：在控制台**设置 › 告警**录入，或通过 `PATCH /api/v1/settings/alerting` 的 `secrets` 对象提交。Agent 钩子和它们的密钥在同一页的 **Agent 钩子**下录入，或作为同一个 `PATCH` 的 `settings.agents` 和 `secrets.agent_secrets` 提交（见[叫醒 Agent](../guide/on-call.md#wake-an-agent)）。
- **通知渠道的密钥**：保存渠道时用同一把密钥封存（**通知渠道**，`/api/v1/notification-channels`），之后不再显示。
- **密钥只写不读**：Beacon 从不把密钥写进日志，也从不在 `GET /api/v1/settings`、分区的 `GET` 或错误信息中返回明文；`configured_secrets` 只说明每项是否已设置。传 `""` 清除一项密钥，不传则保持不变。

## 让改动生效 {#applying-a-change}

在**设置**、`PATCH /api/v1/settings/{section}` 或 `PUT /api/v1/settings` 中保存的修改立即热重载生效，无需重启容器：

1. **打开 `/workspace/settings` 下对应的分区**（以所有者账号登录），或先调用 `GET /api/v1/settings/{section}` 读取该分区和它的 `version`。
2. **修改设置**并保存，或发送 `PATCH /api/v1/settings/{section}`：带上 `if_version`，改动的键放在 `settings` 里（JSON merge patch），密钥放在 `secrets` 里。Beacon 校验全部字段；有人先保存了更新的版本时，以 `settings.conflict` 拒绝。`PUT /api/v1/settings` 会替换整个 `settings` 对象，所以要从 `GET /api/v1/settings` 返回的内容改起。
3. **核对生效状态**：审计日志记录 `settings.update`，告警群收到通知，飞书长连接与各通知发送器原地重载。

如果轮换了规则引擎的 bearer 令牌（`POST /api/v1/settings/rules-token` 或 `beacon config rules-token -rotate`），重新执行一次 `sudo ./install.sh` 即可让 `vmalert` 加载新的 `secrets/rules-token`。

## 配置文件的导入与导出 {#importing-and-exporting-configuration-files}

首次安装时，`install.sh` 先试运行，再将 `catalog/` 中的初始检测点、到期资源与状态页，以及 `monitors/monitors.yaml` 中的初始监控导入数据库（`beacon config import /etc/beacon`）。导入有监控之前的布局（`targets/*.yaml`、`targets/modules.yml`、目录里的心跳）时，会把它们变成监控。此后数据库是唯一事实来源：

- **`beacon config import DIR`** 将目录作为一次带版本的变更导入（可先加 `-dry-run` 预览）。
- **`beacon config export DIR`** 将当前生效的目录和监控导出为文件（`catalog/*.yaml`、`monitors/monitors.yaml`），便于存入 git。
- **`beacon config history`** 和 **`beacon config revert VERSION`** 查看与回退历史版本。

整目录导入对缺失条目的处理见[文件的导入与导出](../guide/monitoring.md#files-import-and-export)。
