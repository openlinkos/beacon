<h1>
  <img alt="Beacon · 烽火" src="https://openlinkos.com/brand/beacon/github/readme.svg" height="56">
</h1>

**监控告警、跳板机和密码库合在一个自托管服务里，给人和受人委托的 AI Agent 一起用。**

[![CI](https://github.com/openlinkos/beacon/actions/workflows/ci.yml/badge.svg)](https://github.com/openlinkos/beacon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openlinkos/beacon?include_prereleases&sort=semver)](https://github.com/openlinkos/beacon/releases)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)

[English](README.md) | 简体中文 · 文档：[beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)

Beacon 是共用一套身份、一份记录的三个产品：

- **监控告警**，以 [Uptime Kuma](https://github.com/louislam/uptime-kuma) 为标准：常见的监控类型都有，从多个地方同时检测，有心跳条、可用率和响应时间历史、通知渠道、状态页和维护窗口。
- **管理机器的跳板机**，以 [JumpServer](https://github.com/jumpserver/jumpserver) 为标准：机器分组、授权规则、带多标签和文件管理的网页终端、可实时查看、共享和强制断开的在线会话、命令记录、文件传输和批量作业，每个 Shell 和命令会话都录像。
- **密码库**，以 [Vaultwarden](https://github.com/dani-garcia/vaultwarden) 为标准：登录、银行卡、身份、笔记、SSH 密钥和 API 凭据放在个人密码库和共享集合里，有 TOTP 验证码、生成器、Send 链接、导入导出和安全报告。

用惯了其中任何一个的人，在这里能做日常的那些工作；另外还有它们都没有的：**AI Agent 是一等用户**。故障发生时，Beacon 叫醒你的 Agent（Claude Code、Codex，或任何会用 MCP 或 HTTP 的 Agent），一次调用交给它全部证据；Agent 经 Beacon 用自己的 `ssh` 或 Beacon 的工具上机器，从不拿到任何密钥；它能在请求里用密码库里的 API 凭据却看不到；它做的每件事，人都看得到、能回放、能叫停。Agent 能做的从不超过它所代表的那个人。Beacon 眼下还有哪些地方不如这三个产品，[与同类产品对比](docs/zh/about/compare.md)逐项列出。

> **状态：早期（0.3，预发布版）。** 做它的人自己的服务器就由它管着。1.0 之前，小版本之间配置可能变化，[更新日志](CHANGELOG.md)会写清楚怎么改。

## 监控告警

- **常见的监控类型都有**：HTTP(s)（状态码、关键字、JSON 查询）、TCP 端口、Ping、DNS 记录、Push（心跳）、证书和域名到期、PostgreSQL、MySQL、MongoDB、Redis、MQTT、SMTP、gRPC 健康检查和 Docker 容器、容器镜像仓库和 Git，以及监控项分组。每项有自己的检测间隔、重试次数、重试间隔、提醒、标签、通知渠道、暂停和反转。
- **从用户所在的地方检测。** 不到 20 MB 的检测程序装在任何小机器上，从它所在的位置检测，并说清失败原因：解析、连接、TLS、超时、状态码、关键字。从多个检测点检测的监控项，要至少两个、且不少于有结果的检测点一半都失败才算故障，一个检测点网络不好不会吵醒任何人。
- **Uptime Kuma 式的控制台**：左边是带心跳条和 24 小时可用率的监控项列表，右边是选中项的响应时间、24 小时、30 天和一年的可用率、按检测点分线的响应时间图、各检测点的状态和事件；所有类型一张表单；可以克隆、批量暂停和恢复。
- **通知渠道**：webhook（带签名）、Slack、Discord、Telegram、Microsoft Teams、Google Chat、Mattermost、Rocket.Chat、Zulip、Webex、Flock、邮件、飞书（以及 Lark）、钉钉、企业微信、KOOK、Server酱、PushPlus、PushDeer、Pushover、Pushbullet、Pushsafer、Bark、ntfy、Gotify、gorush、Home Assistant、Matrix、Signal、Threema、LINE、PagerDuty、Opsgenie、Splunk On-Call、Grafana OnCall、GoAlert、PagerTree、SIGNL4、Squadcast、Alerta 和 Twilio 短信，每个都有**测试**按钮，发送队列重启不丢；飞书卡片可以认领和静默，没人响应时升级到手机。
- **状态页、维护和徽章**：公开状态页就地编辑，有分组、logo、置顶公告和 90 天历史；维护可以一次性、每周、每月或按 cron 安排，支持任意时区；状态、可用率、响应时间和证书的 SVG 徽章。

## 管理机器的跳板机

- **机器按分组树组织**，带标签，每台可有多个登录账号，NAT 后面的机器也行：用普通的 `ssh -R` 连出来，或者由它所在网络里的网关像 `ssh -J` 一样为它转接 SSH。机器信任 Beacon 签的五分钟证书，谁都不用交出密码或密钥。
- **授权规则**：面向人、用户组和 Agent，按名字、分组或标签选机器和 Kubernetes 集群，规定账号和有效期。规则让他们使用它选中的东西：Shell、命令、文件、端口转发和 `kubectl`。
- **网页终端**（xterm.js）：左边是机器树，右边多标签，还有基于 SFTP 的文件管理；也可以用自己的 `ssh`、`scp`、`sftp`、`rsync` 和 `ssh -L`，不指定机器时给出机器菜单。
- **审计**：在线会话可实时查看和强制断开，录像可回放，每个会话的命令（Shell 报告时带退出码）、SFTP、scp 和 rsync 传输、登录日志和审计日志都有记录。**作业**一次在多台机器上执行命令。

## 密码库

- **六类条目**，带自定义字段、附件、密码历史、收藏、文件夹和回收站；**TOTP 验证码**带倒计时；**生成器**生成密码和密码短语；**浏览器扩展**在当前网页上填入登录信息。
- **共享集合**面向人和用户组，分只看、看不到密码、编辑和管理四种权限；Agent 获得“使用”或“读取”授权，使用 API 凭据时看不到它。
- **Send** 链接在浏览器里加密；**紧急访问**让信任的同事在等待期满后接手；从 Bitwarden、1Password、浏览器和 KeePass **导入**，按 Bitwarden 格式**导出**；**安全报告**列出弱密码、重复密码、不安全的网址和很久没换的密码。

## 给 Agent 用

- **MCP 服务**在 `/mcp`，[28 个工具](docs/zh/reference/mcp.md)按 Agent 本来就会做的事命名：列出和查看告警、认领、备注、静默、立即检测；列出、查看和保存监控项、安排维护；列出机器、执行命令（可以多台、可以放到后台）、读写改和搜索文件；列出和查看会话；列出、使用和读取密钥。Claude Code 和 Codex 用 MCP 的 OAuth 2.1 在浏览器里登录。
- **一套 REST API** 在 `/api/v1`（[OpenAPI](internal/api/openapi.yaml)），覆盖所有功能，控制台自己也用它。
- **带着证据叫醒**：新告警通过带签名的 webhook 和 GitHub workflow 触发，`beacon-oncall` 这个小程序负责启动你指定的 Agent 程序。`get_alert` 返回每个检测点的结果、故障前的变更，以及人和 Agent 已经做过的事；`probe_now` 让所有检测点在一分钟内复查修复结果。

**小，而且是你自己的。** 一个 Go 服务加一个检测程序，跑在 VictoriaMetrics 上；2 核 4 GB 的机器绰绰有余。所有设置和密钥都加密存在 Beacon 的数据库里；登录支持两步验证。Apache-2.0。Beacon 不调用任何模型，也不需要云账号。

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

`install.sh` 生成密钥、校验所有文件，并启动 Beacon、VictoriaMetrics、vmalert 和 Caddy。按[装在服务器上](docs/zh/self-hosting/install.md)登记两个检测点和一台机器，回放个人 SSH 与 Agent 会话，再在团队测试群演练从告警到恢复。使用飞书或 Lark 时，请在演练前安排组织管理员审批应用。不用 Docker 时，按[不用 Docker](docs/zh/self-hosting/install.md#without-docker)直接运行二进制文件。

### 接入 Claude Code

```bash
docker exec beacon beacon setup    # 一次性链接：打开它，设置你的用户名和密码
claude mcp add --transport http --scope user beacon https://status.example.com/mcp
```

然后在 Claude Code 里执行 `/mcp`，在浏览器里登录：Beacon 会请你把 Claude Code 允许为你的一个 Agent，并选好它能做什么、有效多久，全程不用复制任何令牌。之后在任意会话里问：*「现在有什么在报错吗？看一下证据，上机器查一查，告诉我你打算怎么处理。」* Agent 会根据 `get_alert` 和机器上的实际情况回答，它执行过的一切都在控制台的「会话」里。没有浏览器的 Agent 改用令牌：`docker exec beacon beacon agent add oncall-bot -owner alice -preset oncall`。

## 文档

文档在 [`docs/`](docs/)，发布在 [beacon.openlinkos.com/zh/](https://beacon.openlinkos.com/zh/)：

- [在本机试一试](docs/zh/guide/quickstart.md)：十分钟，在你自己的机器上走完整个闭环
- [装在服务器上](docs/zh/self-hosting/install.md)：从一台空机器到第一个检测点、第一台机器、第一个 Agent 和第一次演练
- [成员和 Agent](docs/zh/guide/people.md)：账号和角色、Claude Code 和 Codex 通过浏览器接入、无界面 Agent 和它的令牌
- [让 Agent 值班](docs/zh/guide/on-call.md)：叫醒 Agent、证据、备注、时间线、按需重测、`beacon-oncall`
- [监控一个服务](docs/zh/guide/monitoring.md)：监控项及其类型、检测点、通知渠道、维护和徽章
- [机器和访问](docs/zh/guide/machines.md)：接入机器、授权规则、终端、会话、记录和作业、NAT 后面和经网关的机器
- [密码库](docs/zh/guide/vault.md)：条目、集合、与人和 Agent 共享、Send、导入导出和安全报告
- [状态页](docs/zh/guide/status-pages.md#create-a-public-page)：预览和发布用户可见的服务，以及相关事件、维护公告和徽章
- [控制台](docs/zh/guide/console.md)：人看到什么，以及卡片打开的链接
- [飞书](docs/zh/integrations/feishu.md)：应用、卡片、群机器人
- [API](docs/zh/reference/api.md) 和 [MCP 工具](docs/zh/reference/mcp.md)：每个接口和工具，以及作用域和错误码
- [架构](docs/zh/about/architecture.md)和[目标](docs/zh/about/goals.md)：各部分怎么拼在一起，为什么做、不做什么
- [更新日志](CHANGELOG.md)

## 工作原理

```
beacon-probe（各检测点）──结果──▶ 网关 ──▶ Beacon 判断监控项 ──▶ 告警
                                      └──▶ VictoriaMetrics ◀── vmalert（主机规则）──▶ 告警
人 ◀── 控制台、通知渠道、手机、状态页 ◀── beacon（路由、桥）──▶ Agent 的 webhook
人、Agent ──▶ 控制台、REST /api/v1、MCP /mcp ──▶ beacon（监控项、机器、密码库、审计）
人、Agent ──▶ 网页终端、ssh、scp、sftp、rsync（17002 端口）──▶ 跳板机 ──▶ 机器（五分钟证书，会话录像）
```

一个服务 `beacon` 包括给检测点和机器用的网关、判断监控项的部分、告警路由、通往人和 Agent 的桥、密码库、API 和 MCP、控制台和状态页，以及跳板机；状态存在一个 SQLite 数据库里，会话录像放在旁边。指标和规则交给 VictoriaMetrics 和 vmalert。各部分见[架构](docs/zh/about/architecture.md)。

## 安全

Agent 从不接触机器密码和主机私钥：SSH 通道每次连接签一张短期证书，由机器上的账号信任；Beacon 不会删掉这个账号原有的密钥和密码，只想让 Beacon 进来的话请自己关掉它们。人用 Beacon 自带的账号登录，密码只存 argon2id 哈希，支持所有者可以强制开启的两步验证；每次登录都有记录。Agent 代表某个人行事，能做的事绝不超出这个人的角色，每次请求都重新核对。令牌只存 SHA-256 哈希，有作用域、会过期；每个检测点和主机只能以自己的身份写入。Agent 做的每件事都记入审计，它的命令、改动和会话会回显到告警群。系统密钥和密码库条目由 `master.key` 静态加密保存，从不写进日志；每次查看都在放出密钥之前记录（十分钟内再次显示同一个 TOTP 验证码不重复记录），Send 链接在浏览器里加密。漏洞报告方式见 [SECURITY.md](SECURITY.md)。

## 参与贡献

欢迎提 issue 和 pull request；[CONTRIBUTING.md](CONTRIBUTING.md) 说明怎么构建、测试和提交改动，[AGENTS.md](AGENTS.md) 是给参与开发的 AI Agent 看的说明。

## 许可

[Apache License 2.0](LICENSE)。LinkOS 和 OpenLinkOS 的名称和标志不在此许可范围内。

Beacon 的名字来自长城的烽火台：边关哨所发现敌情就点起烽火，信号一台接一台传到都城，烽火的数量表示敌情的轻重。
