<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**开源 Agent 原生运维基础设施（Agent SRE Infra）**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 | [文档](https://beacon.openlinkos.com/zh/)

团队成员和 Agent 共同维护同一套线上环境。Beacon 为每个成员、每个 Agent 授权可访问的机器和凭据，密钥无需在团队中流转，每一次操作都可以回放。

监控、告警、故障自愈、堡垒机和密码库共用一套账号，成员和 Agent 的操作记录在同一条时间线上。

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

## 功能

**监控和告警。** 网站、端口、数据库、容器、证书和域名的到期时间、定时任务都可以监控。一次检测失败会先重试，有多个拨测节点时，还要至少两个节点、并且至少一半节点失败才判定为故障，所以一次网络波动不会造成误报。告警可以发到团队在用的飞书、钉钉、企业微信等 58 种通知渠道。

**故障自愈。** 配置自愈规则后，告警触发时 Beacon 会执行一个保存好的作业，例如重启服务，或者启动你的 Agent 登录机器排查和修复。接收人仍会照常收到通知。见[让 Agent 处理告警](https://beacon.openlinkos.com/zh/guide/agent-alerts)。

**堡垒机。** 成员和 Agent 都通过 Beacon 登录机器、Kubernetes 集群和数据库，可以用浏览器，也可以继续用自己的 `ssh`、`kubectl`、`psql`。机器上不需要保存任何人的密钥，每个成员、每个 Agent 能登录哪台机器、使用哪个账号、到哪天为止，都由授权规则决定。每个会话都可以回放。

**密码库。** 团队的密码、验证码、SSH 密钥和 API 凭据集中保存在密码库里，按集合共享给需要的成员，浏览器扩展自动填写。授权给 Agent 的 API 凭据，请求由 Beacon 代为发出，Agent 收到响应，看不到密钥。

**接入 Agent。** Claude Code、Codex 等支持 MCP 的 Agent 用一条命令接入：

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

每个 Agent 拥有独立的授权范围和有效期，随时可以收回。Beacon 不会审批或拦截它的命令。见[授权 Agent](https://beacon.openlinkos.com/zh/guide/agents)。

## 说明

- 一台 2 核 4 GB、装有 Docker 的服务器即可运行，无需云账号。
- Beacon 不内置模型，接入的是你自己的 Agent。
- 设置和密钥加密后保存在 Beacon 的数据库里。[保存了什么、怎么保存](https://beacon.openlinkos.com/zh/reference/deployment)。
- 当前是 0.3 候选版，1.0 之前配置仍可能调整，升级前请先阅读[更新日志](CHANGELOG.zh-CN.md)。

[目标](GOALS.zh-CN.md) · [架构](ARCHITECTURE.zh-CN.md) · [参与贡献](CONTRIBUTING.md) · [报告漏洞](SECURITY.md) · [Apache 许可证 2.0](LICENSE)
