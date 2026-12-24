<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**开源 Agent 原生运维基础设施（Agent SRE Infra）**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 | [文档](https://beacon.openlinkos.com/zh/)

团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 单独授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。

烽火 Beacon 把这件事需要的几样做在一个系统里：监控和告警、故障自愈、堡垒机、密码库，部署在你自己的服务器上。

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

**监控和告警。** 网站、端口、数据库、容器、证书和域名的到期时间、每晚的定时任务都可以监控。检测失败后会先重试。有多个拨测节点时，至少两个节点、并且至少一半节点失败才判定为故障，一次网络波动不会造成误报。告警可以发到飞书、钉钉、企业微信、Telegram、邮件等 58 种通知渠道。

**故障自愈。** 告警触发后，Beacon 可以自动执行一个保存好的作业，例如重启服务，也可以启动你的 Agent 去排查和修复。告警仍会照常通知到人。见[让 Agent 处理告警](https://beacon.openlinkos.com/zh/guide/agent-alerts)。

**堡垒机。** 同事和 Agent 都通过 Beacon 登录机器、Kubernetes 集群和数据库，可以用浏览器，也可以继续用自己的 `ssh`、`kubectl`、`psql`。机器只信任 Beacon 签发的临时证书，所以密钥不需要发给任何人。谁能登录哪台机器、使用哪个账号、到哪天为止，都由授权规则决定，每个会话都可以回放。

**密码库。** 团队的登录密码、验证码、SSH 密钥和 API 凭据集中保存在密码库里，按集合共享给成员，浏览器扩展自动填写。授权给 Agent 的 API 凭据由 Beacon 代为发出请求，Agent 拿到的是结果，看不到密钥。

**接入 Agent。** Claude Code、Codex 等支持 MCP 的 Agent 用一条命令接入：

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

Agent 能访问哪些机器、授权多久由你决定，随时可以收回。Beacon 不会审批或拦截它的命令。

## 说明

- 一台 2 核 4 GB、装有 Docker 的服务器就可以运行，不需要云账号。Beacon 不内置模型，接入的是你自己的 Agent。
- 设置和密钥加密后保存在 Beacon 自己的数据库里。[保存了什么、怎么保存](https://beacon.openlinkos.com/zh/reference/deployment)。
- 当前是 0.3 候选版，1.0 之前配置仍可能调整，升级前请先阅读[更新日志](CHANGELOG.zh-CN.md)。

[目标](GOALS.zh-CN.md) · [架构](ARCHITECTURE.zh-CN.md) · [参与贡献](CONTRIBUTING.md) · [报告漏洞](SECURITY.md) · [Apache 许可证 2.0](LICENSE)
