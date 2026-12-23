<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**夜里坏了，早上看回放。**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 | [文档](https://beacon.openlinkos.com/zh/)

烽火 Beacon 是自托管的监控、堡垒机和密码库，三样合在一起。几个地方一起看着你的服务。出了故障，你、同事或你授权的 Agent 上去处理，敲过的每条命令都能回放。

![会话回放，左边是终端画面，右边是命令列表](docs/public/media/guide/replay-zh.webp)

## 安装

在装有 Docker 的机器上：

```bash
mkdir beacon && cd beacon
curl -fsSLO https://beacon.openlinkos.com/compose.yaml
docker compose up -d
docker compose exec beacon beacon setup    # 打印创建账号的链接
```

[使用自己的域名和 HTTPS](https://beacon.openlinkos.com/zh/guide/https) · [前十分钟](https://beacon.openlinkos.com/zh/guide/start)

## 能做什么

**监控。** 网站、端口、数据库、容器、证书、域名和每晚的定时任务。一处失败不算，几处都说坏了才算坏。告警可以发到飞书、钉钉、企业微信、Telegram、邮件等 58 种渠道，也可以自动执行作业，把服务拉起来。

**堡垒机。** 机器、Kubernetes 和数据库，在浏览器里用，或者用自己的 `ssh`、`kubectl` 和 `psql`。谁手里都没有钥匙，谁能上哪台机器、用到什么时候，由你定。

**密码库。** 密码、验证码和 API 凭据，放进集合里共享，有浏览器扩展。Agent 可以使用一条凭据，但看不到它。

**Agent。** 连接 Claude Code、Codex 或其他 MCP 客户端：

```bash
claude mcp add --transport http --scope user beacon https://beacon.example.com/mcp
```

不审批，只录像。一个开关可以全部停下。

## 须知

- 2 核 4 GB 的服务器就能运行，不需要云账号，也不调用任何模型。
- 设置和密钥加密保存在 Beacon 的数据库里。[保存了什么、怎么保存](https://beacon.openlinkos.com/zh/reference/deployment)。
- 目前是 0.3 候选版，1.0 之前配置仍可能变化。升级前请看[更新日志](CHANGELOG.zh-CN.md)。

[目标](GOALS.zh-CN.md) · [架构](ARCHITECTURE.zh-CN.md) · [参与贡献](CONTRIBUTING.md) · [报告漏洞](SECURITY.md) · [Apache 许可证 2.0](LICENSE)
