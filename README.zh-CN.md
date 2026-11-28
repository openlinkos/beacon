<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**人和 AI Agent 共用的自托管运维基础设施。**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 · 文档：[beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)

Beacon 从多个地方同时检测你的网站和服务，走的是用户访问时的那条路，并说清每次检测失败的原因：解析、连接、TLS、超时还是状态码。服务出问题时，它叫醒你的 AI Agent（Claude Code、Codex，或任何会用 MCP 或 HTTP 的 Agent），一次调用就把证据交给它：每个检测点看到了什么、故障前刚改过什么、已经有谁做过什么。Agent 经 Beacon 用自己的 `ssh` 登上服务器，或者用 Beacon 提供的执行命令、改文件的工具，把能修的修好，让各检测点立刻重测，再在告警上留一条备注。机器凭据由 Beacon 保管，经 Beacon 建立的 SSH 会话可以在浏览器中回放。用户看状态页；值班的人在飞书里收到卡片，没人响应时手机会响。

人可以在同一个控制台接手告警、接入服务、安排维护、修改系统设置并管理 Agent 权限，也能直接在浏览器 Web SSH 终端或本地终端连接机器，每次会话都记在自己的账号下并完整录像。内置[凭据托管库](docs/zh/guide/team-credentials.md)统一加密托管密码、API 密钥、SSH 密钥、数据库凭据与安全备忘，支持所有者审计查看以及对 Agent 按需授予固定 HTTPS 代发或密钥读取权限。

> **状态：早期（0.3，预发布版）。** 检测、告警路由、飞书卡片和手机升级、带录像的 SSH 通道、唤醒 Agent、证据、按需重测、控制台和公开状态页都已打通，做它的人自己的服务器就由它管着。1.0 之前，小版本之间配置可能变化，[更新日志](CHANGELOG.md)会写清楚怎么改。

## 为什么

AI 编程 Agent 已经很会做运维活：读日志、找出配置里错的那一行、重启该重启的服务。让人不敢放手的，是活儿以外的那些事：

- **Agent 不知道出事了**。监控工具给人发告警、画面板。Agent 要等有人把告警贴进对话框才知道出了事，还得去猜检测点看到了什么。
- **要碰服务器，就得给它你的密钥**。通常的做法是把 SSH 私钥或 root 密码交给 Agent。从此它能从任何地方进这些密钥能开的每一台机器，执行了什么没有任何记录。
- **事后说不清发生了什么**。Agent 的命令在一个没人看的终端里滚过去了。想复盘只能问 Agent，而它在会话之间什么都不记得。

人和 Agent 共用同一套运维能力：

- **从用户所在的地方检测**。一个不到 20 MB 的检测程序，装在任何小机器上，检测 HTTP、TLS、TCP、镜像仓库、Git 和域名到期，并记下每次失败的原因。只有多个检测点都说坏了才算故障，单个检测点网络不好不会吵醒任何人。
- **叫醒 Agent 时证据一并给齐**。签名的 webhook 或 GitHub workflow 叫醒你指定的 Agent。一次 `get_evidence` 调用返回每个检测点的结果、同一故障域里的其他告警、故障前刚做的部署，以及人和 Agent 已经做过的事。
- **上服务器不用交出密钥**。Agent 经 Beacon 用自己的 `ssh`、`scp`、`rsync`，或者用 MCP 工具。每次连接 Beacon 签一张五分钟有效的证书，服务器只信任 Beacon。可以单独吊销一个 Agent，也可以一个开关停下所有 Agent。
- **复查处置过程**。SSH 会话可在浏览器中回放。受支持的 Shell 集成会标记交互会话中的命令和退出码。告警保留处理备注、已启用的执行回报和恢复检查。
- **修好要再测一遍**。修完 Agent 让所有检测点立刻重测（`probe_now`），一分钟内看到各自的结果。
- **人一直在场**。给用户看的公开状态页，给团队用的控制台，能在飞书卡片上直接认领和静默的告警，没人响应时经 Pushover 升级到手机。
- **小，而且是你自己的**。一个 Go 服务、一个检测程序，跑在 VictoriaMetrics 上；2 核 4 GB 的机器绰绰有余。Apache-2.0 许可。Beacon 不调用任何模型，也不需要任何云账号。

## 功能

- **MCP 服务器**（`/mcp`）按六大运维域（`incidents`、`monitoring`、`machines`、`status`、`identity`、`governance`）组织，提供实时能力发现（`describe_capabilities`、`GET /api/v1/capabilities`）、工具 `_meta` 元数据、只读 `beacon://` MCP 资源与模板、运维剧本提示词（`triage_alert`、`verify_recovery`、`fleet_health`、`shift_handover`、`onboard_monitor`）以及 [60+ 运维工具](docs/zh/reference/mcp.md)，覆盖告警、证据、按需重测、SSH 主机与文件编辑、状态页、配置、成员、Agent 与令牌。Claude Code 和 Codex 通过浏览器用 MCP 的 OAuth 2.1 登录，每个工具在 `/api/v1` 下都有对应的 REST 接口和带域标签的 OpenAPI 规范。
- **SSH 通道**（17002 端口）：`ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L` 到任何登记过的机器，用户名就是机器名；NAT 后面的机器用普通的 `ssh -R` 自己连出来。
- **检测程序**（`beacon-probe`）：和 Blackbox Exporter 兼容的检测并给出失败原因，主机指标和心跳，断网时先存进磁盘队列；检测目标和模块由中心下发，改检测内容不用重新部署。
- **告警路由**，不需要 Alertmanager：分组、抑制、静默和死信开关都在服务里；vmalert 像发给 Alertmanager 一样把告警发给 Beacon。
- **飞书卡片**原地更新：什么坏了、从什么时候、哪些检测点失败及原因、Agent 的备注；卡片上的按钮可以认领和静默；没人响应时升级到飞书加急和 Pushover 紧急通知。
- **唤醒 Agent**：新告警组触发签名 webhook 或 GitHub workflow；还有 `beacon-oncall`，一个小的接收程序，验证 webhook 后启动你指定的 Agent 程序（附 Claude Code 和 Codex 的包装脚本）。
- **公开状态页**由 Beacon 自己提供：组件来自检测目标，90 天历史，事件来自告警，维护窗口，JSON、Atom 订阅和徽章。
- **控制台**（`/workspace/`、`/console`）：按概览、运维监控（告警、服务监控、状态页与计划维护）、机器与跳板（机器与浏览器终端、会话录像、SSH 密钥）、身份与凭据（成员与 Agent、令牌、MCP 与 API 中心、凭据托管）及系统管理（审计与变更、配置版本、系统设置）统一组织，支持中英文实时切换。站点根路径对外公开。
- **零本地配置文件**：运行参数、通知密钥、SSH 通道密钥、检测点、检测目标、模块和状态页全部存储在 Beacon 数据库中，通过控制台、REST API、MCP 或命令行在线修改并热重载生效。

## 支持哪些 Agent

| Agent | 接入方式 | Beacon 能否叫醒它 |
|---|---|---|
| Claude Code | HTTP 上的 MCP，它自己的 `ssh` | 可以，用 `beacon-oncall`（无界面模式）或 GitHub workflow |
| Codex CLI | HTTP 上的 MCP，它自己的 `ssh` | 可以，用 `beacon-oncall` |
| 任何 MCP 客户端 | HTTP 上的 MCP | 可以，用 webhook |
| Bot 和脚本 | REST 和 `ssh` | 可以，用 webhook |

Beacon 不调用模型：告警该怎么处理由 Agent 决定，哪个 Agent 都可以用。见[让 Agent 值班](https://beacon.openlinkos.com/zh/guide/on-call)。

## 快速开始

**先在眼前这台机器上试，十分钟**：装了 Docker，一条命令，不需要域名和证书。

```bash
git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try
sh up.sh
```

`up.sh` 启动五个容器——Beacon、VictoriaMetrics、vmalert、一个检测点和一台演示机器——并打印建第一个账号的一次性链接。[在本机试一试](https://beacon.openlinkos.com/zh/guide/quickstart)带你走完剩下的：接入 Claude Code，弄坏演示服务，看 Agent 经 SSH 通道把它修好，它执行的每一条都有记录。

**上生产**：一台 Linux 机器（2 核、4 GB 内存），装好 Docker 和 Compose v2，两个指向它的域名。

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh        # 会问两个域名和一个用于申请证书的邮箱
```

`install.sh` 生成密钥、校验所有文件，并启动 Beacon、VictoriaMetrics、vmalert 和 Caddy。按[装在服务器上](docs/zh/self-hosting/install.md)登记两个检测点和一台机器，回放个人 SSH 与 Agent 会话，再在团队测试群演练从告警到恢复。使用飞书或 Lark 时，请在演练前安排组织管理员审批应用。

### 接入 Claude Code

```bash
docker exec beacon beacon setup    # 一次性链接：打开它，设置你的用户名和密码
claude mcp add --scope user --transport http beacon https://status.example.com/mcp
```

然后在 Claude Code 里执行 `/mcp`，在浏览器里登录：Beacon 会请你把 Claude Code 允许为你的一个 Agent，并选好它能做什么、有效多久，全程不用复制任何令牌。之后在任意会话里问：*「现在有什么在报错吗？看一下证据，上机器查一查，告诉我你打算怎么处理。」* Agent 会根据 `get_evidence` 和机器上的实际情况回答，它执行过的一切都在控制台的「会话」里。没有浏览器的 Agent 改用令牌：`docker exec beacon beacon agent add oncall-bot -owner alice -preset oncall`。

## 文档

文档在 [`docs/`](docs/)，发布在 [beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)：

- [在本机试一试](docs/zh/guide/quickstart.md)：十分钟，在你自己的机器上走完整个闭环
- [装在服务器上](docs/zh/self-hosting/install.md)：从一台空机器到第一个检测点、第一台机器、第一个 Agent 和第一次演练
- [成员和 Agent](docs/zh/guide/people.md)：账号和角色、Claude Code 和 Codex 通过浏览器接入、无界面 Agent 和它的令牌
- [让 Agent 值班](docs/zh/guide/on-call.md)：叫醒 Agent、证据、备注、时间线、按需重测、`beacon-oncall`
- [SSH 通道](docs/zh/guide/machines.md)：Agent 不拿密钥怎么上机器、录像、NAT 后面的机器
- [目录、检测目标和模块](docs/zh/guide/monitoring.md)：检测什么、从哪里检测、怎么配置
- [状态页](docs/zh/guide/status-pages.md#create-a-public-page)：预览和发布用户可见的服务，以及相关事件、维护公告和徽章
- [控制台](docs/zh/guide/console.md)：人看到什么，以及卡片打开的链接
- [飞书](docs/zh/integrations/feishu.md)：应用、卡片、群机器人
- [API](docs/zh/reference/api.md) 和 [MCP 工具](docs/zh/reference/mcp.md)：每个接口和工具，以及作用域和错误码
- [架构](docs/zh/about/architecture.md)和[目标](docs/zh/about/goals.md)：各部分怎么拼在一起，为什么做、不做什么
- [更新日志](CHANGELOG.md)

## 工作原理

```
beacon-probe（各检测点）──结果──▶ 网关 ──▶ VictoriaMetrics ◀── vmalert（规则）
CI、Flux ──变更事件──▶ 网关                                        │ 告警
                                                                   ▼
人 ◀── 飞书卡片、手机、状态页 ◀── beacon（路由、桥）──▶ Agent 的 webhook
Agent ──▶ MCP 和 REST（证据、备注、probe_now）──▶ beacon
Agent ──▶ ssh、scp、rsync（17002 端口）──▶ SSH 通道 ──▶ 你的服务器（五分钟证书，每次会话都录像）
```

一个服务 `beacon` 包括给机器用的网关、告警路由、通往人和 Agent 的桥、API 和 MCP、控制台和状态页，以及 SSH 通道；状态存在一个 SQLite 数据库里，会话录像放在旁边。指标和规则交给 VictoriaMetrics 和 vmalert。各部分见[架构](docs/zh/about/architecture.md)。

## 安全

Agent 从不接触机器密码和主机私钥：SSH 通道每次连接签一张短期证书，机器只信任它的 CA。人用 Beacon 自带的账号登录，密码只存 argon2id 哈希，不接外部登录。Agent 代表某个人行事，能做的事绝不超出这个人的角色，每次请求都重新核对。令牌只存 SHA-256 哈希，有作用域、会过期；每个检测点和主机只能以自己的身份写入。Agent 做的每件事都记入审计并回显到告警群。系统密钥与托管凭据由 `master.key` 静态加密保存，从不写进日志。漏洞报告方式见 [SECURITY.md](SECURITY.md)。

## 参与贡献

欢迎提 issue 和 pull request；[CONTRIBUTING.md](CONTRIBUTING.md) 说明怎么构建、测试和提交改动，[AGENTS.md](AGENTS.md) 是给参与开发的 AI Agent 看的说明。

## 许可

[Apache License 2.0](LICENSE)。LinkOS 和 OpenLinkOS 的名称和标志不在此许可范围内。

Beacon 的名字来自长城的烽火台：边关哨所发现敌情就点起烽火，信号一台接一台传到都城，烽火的数量表示敌情的轻重。
