---
sourceHash: sha256-bb359f63
---

# 使用团队凭据

将密码、API 密钥、服务令牌、SSH 密钥、数据库凭据和安全备忘加密保存在 Beacon 中，供所有者在同一审计保险库中统一管理，并按策略向 Agent 授予受控权限。每次明文查看、HTTPS 代发和 Agent 读取都会先写入审计日志，再返回或发出凭据。

## 内置加密与受信主机 {#enable-the-store}

单中心部署默认启用凭据托管库，使用 `<data-dir>/master.key` 静态加密，并在 `<data-dir>/team-credentials/epochs` 维护独立的防回滚锚点。正式依赖前请按[备份与恢复](../self-hosting/backup.md#restore)同时备份数据库与防回滚记录。

对于需要发出固定 HTTPS 请求（`use_team_credential`）的凭据，请在**系统设置**（`/workspace/settings`）的 `credentials.allowed_hosts` 中填入精确目标主机名（端点显式写了端口时需一并包含端口）。

## 录入、查看与测试凭据 {#store-and-use-a-token}

1. 用所有者账号登录，打开**凭据托管**（`/workspace/credentials`）。
2. 新建凭据，选择所属保险库、凭据类型（`password`、`api`、`token`、`ssh`、`database` 或 `note`）、Agent 策略（`never`、`use` 或 `read`）并填写敏感字段。需要代发 HTTPS 请求的条目同时填写不含查询参数、片段或内嵌账号的固定 HTTPS 端点。
3. 所有者需要在浏览器核对或复制明文时，点击**查看密钥**，Beacon 会在你名下记录审计事件。配置了受信 HTTPS 端点的条目可点击**测试**，以本人身份发送认证请求并返回上游状态码。
4. 随时原地轮换或更新密钥字段；凭据版本号递增，已有授权继续受所设策略约束。

## 授权和撤销 {#delegate-and-revoke}

1. 为所有者名下的 Agent 授予 `secrets:use` 作用域并签发凭据。
2. 在凭据条目的**授权**弹窗中选择 Agent、授权模式（`use` 仅代发固定 HTTPS 请求，`read` 允许读取密钥字段，须受条目策略允许）和有效时长；同一位置可随时缩短或撤销授权。
3. Agent 调用 `list_team_credentials`（`GET /api/v1/team-credentials`）、`use_team_credential`（`POST /api/v1/team-credentials/{id}/use`）或 `read_team_credential`（`POST /api/v1/team-credentials/{id}/read`）。授权到期、撤销、收紧条目策略或所有者角色变更都会立即阻止后续访问。
