<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**自托管的监控、堡垒机和密码库。**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 · 文档：[beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)

Beacon 是给运维人员用的服务。人可以授权 Agent 接替自己的工作。

> **早期版本（0.3 候选版）。** 1.0 之前，小版本之间配置可能变化，见[更新日志](CHANGELOG.md)。

## 监控

- 支持 HTTP、TCP、Ping、DNS、证书、域名、推送、数据库、消息队列、邮件、gRPC、Docker、容器镜像仓库和 Git。
- 从多个拨测节点检测。有多个拨测节点上报时，至少两个、且不少于一半失败，才算故障。
- 记录可用率、响应时间和每次失败的原因。
- 58 种通知渠道，包括邮件、Slack、Telegram、飞书、钉钉、企业微信、PagerDuty 和 Webhook。
- 故障自愈：告警触发时执行作业、调用 HTTP 地址或启动 GitHub 工作流。
- 状态页、计划维护和徽章。

## 堡垒机

- 机器有分组、标签和多个登录账号，支持 NAT 后的机器。
- 授权规则适用于人、用户组和 Agent。
- 网页终端带文件管理，也可以用自己的 `ssh`、`scp`、`sftp` 和 `rsync`。
- 用 `kubectl` 访问 Kubernetes 集群，用自己的客户端访问 PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis。
- 在线会话、录像、命令记录、文件传输，以及在多台机器上执行作业。

## 密码库

- 保存登录、笔记、支付卡、身份、SSH 密钥和 API 凭据，支持附件、密码历史和 TOTP 验证码。
- 集合共享给人和用户组，分四种权限。
- 浏览器扩展、生成器、Send、紧急访问和安全报告。
- 可以从 Bitwarden、1Password、KeePass、浏览器等导入，按 Bitwarden 格式导出。

与 Uptime Kuma、夜莺、蓝鲸监控平台、JumpServer、Vaultwarden 的逐项对比见[与同类产品对比](docs/zh/about/compare.md)。

## Agent

获得授权的 Agent 可以处理告警、操作机器、使用密码库里的凭据。你决定它的角色、能用的机器和有效期。

| Agent | 连接方式 | 通知方式 |
|---|---|---|
| Claude Code | MCP、`ssh` | `beacon-oncall` 或 GitHub 工作流 |
| Codex CLI | MCP、`ssh` | `beacon-oncall` |
| 其他 MCP 客户端 | MCP | Webhook |
| 脚本 | REST、`ssh` | Webhook |

提供 [30 个 MCP 工具](docs/zh/reference/mcp.md)和一套 [REST API](docs/zh/reference/api.md)。见[授权 Agent 处理告警](docs/zh/guide/on-call.md#wake-an-agent)。

## 安装

在本机用 Docker 试用：

```bash
git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try
sh up.sh
```

完成后会打印建立第一个账号的一次性链接。见[在本机试一试](docs/zh/guide/quickstart.md)。

装在服务器上，需要一台 2 核 4 GB 的 Linux 机器、Docker 和 Compose v2，以及两个域名：

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh        # 会询问两个域名和申请证书用的邮箱
docker exec beacon beacon setup    # 打印建立第一个账号的一次性链接
```

见[装在服务器上](docs/zh/self-hosting/install.md)，或[不用 Docker](docs/zh/self-hosting/install.md#without-docker)。

接入 Claude Code 时执行下面的命令，再在 Claude Code 里输入 `/mcp` 登录：

```bash
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
```

## 文档

[beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)，或仓库里的 [`docs/zh/`](docs/zh/)：

- [使用 Beacon](docs/zh/guide/using-beacon.md)
- [接入](docs/zh/integrations/index.md)
- [自托管](docs/zh/self-hosting/index.md)
- [参考](docs/zh/reference/index.md)
- [架构](docs/zh/about/architecture.md)和[目标](docs/zh/about/goals.md)
- [更新日志](CHANGELOG.md)

## 安全

- 人用 Beacon 自己的账号登录，支持两步验证和通行密钥，每次登录都有记录。
- 密码存为 argon2id 哈希，令牌存为 SHA-256 哈希。令牌有作用域和有效期。
- 设置、凭据和密码库条目用 `master.key` 加密后存在数据库里。
- 登录机器用五分钟有效的证书。Beacon 不会删除机器账号原有的密钥和密码；只允许通过 Beacon 登录时，请自行删除。
- Agent 的权限不超过所有者的角色。它的操作有记录，并同步到告警群。

漏洞报告方式见 [SECURITY.md](SECURITY.md)。

## 参与贡献

欢迎提 issue 和 pull request；[CONTRIBUTING.md](CONTRIBUTING.md) 说明怎么构建、测试和提交改动，[AGENTS.md](AGENTS.md) 是给 AI Agent 的开发说明。

## 许可

[Apache License 2.0](LICENSE)。LinkOS 和 OpenLinkOS 的名称和标志不在此许可范围内。

Beacon 的名字来自长城的烽火台。
