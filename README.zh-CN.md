<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**半夜告警，让 AI 先起床。**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 | [文档](https://beacon.openlinkos.com/zh/)

烽火 Beacon 是开源的监控、堡垒机和密码库，装在自己的服务器上，三样共用一套账号、一份记录。告警发出后，你授权的 Agent 先登上机器处理，通知照常发给你。它和同事敲过的每条命令都能回放。

![会话回放，左边是终端画面，右边是命令列表](docs/public/media/guide/replay-zh.webp)

## 安装

在装有 Docker 的机器上运行：

```bash
mkdir beacon && cd beacon
curl -fsSLO https://beacon.openlinkos.com/compose.yaml
docker compose up -d
docker compose exec beacon beacon setup    # 打印创建账号的链接
```

[使用自己的域名和 HTTPS](https://beacon.openlinkos.com/zh/guide/https) · [十分钟上手](https://beacon.openlinkos.com/zh/guide/start)

## 能做什么

**监控。** 网站、端口、数据库、容器、证书到期、域名到期，还有每晚的定时任务。失败了先重试，拨测节点不止一个时，要至少两个、至少一半失败才算故障。告警发到飞书、钉钉、企业微信、Telegram、邮件等 58 种通知渠道，也可以自动执行一个作业，把服务重启。

**堡垒机。** 机器、Kubernetes 集群和数据库，在浏览器里用，或者照旧用自己的 `ssh`、`kubectl`、`psql`。机器只认 Beacon 临时签发的证书，密钥不用发给任何人。谁能上哪台机器、用哪个账号、到哪天为止，写在授权规则里。每个会话都能回放。

**密码库。** 登录密码、验证码、SSH 密钥和 API 凭据，按集合共享给成员，有浏览器扩展。API 凭据可以授权 Agent 使用，但不让它看到。

**Agent。** Claude Code、Codex 或其他 MCP 客户端，用一条命令连上：

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

Beacon 不审批命令，也不过滤命令。Agent 能上哪些机器、用到哪天，你来定，随时可以收回。告警时让它自己启动，见[让 Agent 处理告警](https://beacon.openlinkos.com/zh/guide/agent-alerts)。

## 说明

- 2 核 4 GB 的服务器就够，不需要云账号。Beacon 自己不调用任何模型。
- 设置和密钥加密后保存在 Beacon 的数据库里。[保存了什么、怎么保存](https://beacon.openlinkos.com/zh/reference/deployment)。
- 现在是 0.3 候选版，1.0 之前配置还可能变。升级前先看[更新日志](CHANGELOG.zh-CN.md)。

[目标](GOALS.zh-CN.md) · [架构](ARCHITECTURE.zh-CN.md) · [参与贡献](CONTRIBUTING.md) · [报告漏洞](SECURITY.md) · [Apache 许可证 2.0](LICENSE)
