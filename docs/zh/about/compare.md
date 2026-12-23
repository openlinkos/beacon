---
sourceHash: sha256-190866e2
---

# 与同类产品对比

监控对比 [Uptime Kuma](https://github.com/louislam/uptime-kuma)，故障自愈对比[夜莺](https://github.com/ccfos/nightingale)和[蓝鲸监控平台](https://github.com/TencentBlueKing/bk-monitor)，堡垒机对比 [JumpServer](https://github.com/jumpserver/jumpserver)，密码库对比 [Vaultwarden](https://github.com/dani-garcia/vaultwarden) 及 Bitwarden 的客户端。

版本：Beacon `v0.3.0-rc.65`；对方为 2026 年 12 月的开源版本，即 Uptime Kuma 2、夜莺 9.4、蓝鲸监控平台（`master` 分支）、JumpServer 4（社区版），以及 Vaultwarden 配合 Bitwarden 的网页版、浏览器扩展和应用。计划中的功能不标**是**。代码和测试的位置见[怎样核对](#how-to-check)。

| 标记 | 含义 |
| --- | --- |
| **是** | Beacon 有，和对方大体一样 |
| **部分** | Beacon 有一部分，说明里写明缺什么 |
| **否** | Beacon 没有 |
| **有意不做** | Beacon 决定不做，说明里写明原因 |

## 一览 {#in-short}

| 对比对象 | 是 | 部分 | 否 | 有意不做 |
| --- | --- | --- | --- | --- |
| Uptime Kuma | 61 | 7 | 0 | 1 |
| 夜莺和蓝鲸的故障自愈 | 6 | 2 | 1 | 1 |
| JumpServer | 42 | 3 | 4 | 12 |
| Vaultwarden 和 Bitwarden | 47 | 6 | 6 | 2 |

最接近的部分：HTTP 和常见服务的检测、SSH、会话记录、共享的登录信息。主要差距：不常用的监控类型和通知服务；SSH、Telnet、Kubernetes API 和五种数据库（PostgreSQL、MySQL、SQL Server、MongoDB、Redis）以外的协议；密码库的桌面端、手机端和命令行。全部差距见[已知差距](#known-gaps)。

## 监控：Uptime Kuma {#monitoring-and-alerts-uptime-kuma}

### 监控类型 {#monitor-types}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| HTTP(s)，可设允许的状态码 | 是 | [监控项类型](../reference/monitors.md#types) |
| 返回内容中有某个关键词，或没有 | 是 | 也可以是正则表达式（[监控项类型](../reference/monitors.md#types)） |
| JSON 查询加比较 | 部分 | 用点分路径，以 `==`、`!=`、`<`、`<=`、`>`、`>=` 或 `contains` 比较；不支持 JSONata 表达式（[监控项类型](../reference/monitors.md#types)） |
| TCP 端口 | 是 | 可走 TLS，可逐行发送和期待（[监控项类型](../reference/monitors.md#types)） |
| Ping | 是 | [监控项类型](../reference/monitors.md#types) |
| DNS 记录，可指定解析服务器 | 是 | A、AAAA、CNAME、MX、NS、TXT、SRV、PTR、CAA 和 SOA（[监控项类型](../reference/monitors.md#types)） |
| Push：任务主动上报 | 是 | [推送监控](../guide/heartbeats.md#make-a-push-monitor) |
| Docker 容器 | 是 | 检测每个拨测节点自己主机上的 Engine，或在监控项里从 Beacon 的列表选一台 Docker 主机（在 TCP 上监听的 Engine，可用 TLS 和客户端证书，证书文件留在拨测节点上）。套接字路径在拨测节点上设置，不在这份列表里（[Docker 容器](../reference/monitors.md#docker)） |
| 监控项分组 | 是 | 组内的监控项列在分组下面，可以收起；分组有自己的心跳条，并显示组内正常和故障的监控项数（[监控项类型](../reference/monitors.md#types)） |
| PostgreSQL、MySQL 和 MariaDB、Redis | 是 | 用各自的协议检测，可带查询和期望值（[监控项类型](../reference/monitors.md#types)） |
| MongoDB | 是 | 发 `hello`，可要求是主节点；用 SCRAM 登录，执行自定义命令，并用 JSON 查询检查它的应答（[监控项类型](../reference/monitors.md#types)） |
| SMTP | 是 | 问候、`EHLO`，可选 `STARTTLS`；不发邮件（[监控项类型](../reference/monitors.md#types)） |
| MQTT | 是 | 检查连接，或订阅主题、用关键词或 JSON 查询检查消息（[监控项类型](../reference/monitors.md#types)） |
| gRPC | 部分 | 只调用标准健康检查服务；Uptime Kuma 能调用任意方法并查找关键词（[监控项类型](../reference/monitors.md#types)） |
| 证书到期前提醒 | 是 | `cert_expiry_days`（[监控项什么时候算故障](../guide/monitoring.md#evaluation)） |
| Microsoft SQL Server | 是 | 用 SQL Server 身份验证登录，按服务器的要求加密，执行查询，可带期望值；命名实例要填端口（[SQL Server](../reference/monitors.md#more-services)） |
| Kafka 生产者 | 部分 | 向 Broker 询问主题的元数据，可向它写入一条消息，可走 TLS；用 SASL/PLAIN、SCRAM-SHA-256 或 SCRAM-SHA-512 登录，不能用 AWS IAM 登录（[Kafka](../reference/monitors.md#more-services)） |
| RabbitMQ | 是 | 管理 API 的健康检查，依次询问各节点（[RabbitMQ](../reference/monitors.md#more-services)） |
| RADIUS | 是 | 用 PAP 发送 Access-Request，带 NAS 标识和站点 ID（[RADIUS](../reference/monitors.md#more-services)） |
| SNMP | 是 | 用 v1、v2c 或 v3 读取一个 OID（认证用 MD5、SHA-1 或 SHA-2，加密用 DES 或 AES-128），可对值设条件（[SNMP](../reference/monitors.md#more-services)） |
| 游戏服务器（Steam、GameDig） | 部分 | 五种查询协议，显示在线人数：Minecraft（Java 版和基岩版）、Source 引擎的 A2S_INFO、id Tech 3 的 `getstatus`（Quake III、Call of Duty 1 到 4、Urban Terror、Wolfenstein: Enemy Territory），以及 FiveM 和 RedM；GameDig 支持数百种游戏及其各自的协议（[游戏服务器](../reference/monitors.md#more-services)） |
| 真实浏览器（Chromium） | 是 | 每个拨测节点配一个 Chromium，在拨测节点主机上或别处的浏览器服务里，用 DevTools 协议控制：检测状态码、渲染后文字里的关键词和加载时间，并保存截图，显示在监控项的详情、告警的检测结果和 `get_monitor` 里（[真实浏览器里的页面](../reference/monitors.md#browser)） |
| Tailscale Ping | 是 | 从主机已加入 tailnet 的每个拨测节点发出，使用它自己的 Tailscale（`tailscaled` 的本地 API，或 `tailscale` 命令），显示延迟，以及路径是直连还是经 DERP 中继（[Tailscale ping](../reference/monitors.md#tailscale)） |

Beacon 另外还能检测容器镜像仓库、Git 仓库和域名注册的到期时间（[到期提醒](../guide/heartbeats.md#watch-things-that-expire)）。

### 检测选项 {#check-options}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在它所在的服务器上检测，不用再装别的 | 是 | Beacon 自身的拨测节点：新安装默认开启，参考部署里关闭；也可以在别处添加拨测节点（[Beacon 自身的拨测节点](../self-hosting/probes.md#beacons-own-location)） |
| 检测间隔、重试次数、重试间隔和超时 | 是 | [监控项类型](../reference/monitors.md#types) |
| 持续故障时重复提醒 | 是 | `resend_interval`（[监控项什么时候算故障](../guide/monitoring.md#evaluation)） |
| 反转模式 | 是 | 分组不能设置，要在组内的监控项上设置（[监控项什么时候算故障](../guide/monitoring.md#evaluation)） |
| 请求方法、请求头、请求体、允许的状态码、重定向、忽略 TLS 错误 | 是 | [监控项类型](../reference/monitors.md#types) |
| Basic 认证和 Bearer 令牌 | 是 | 密钥是每个拨测节点上的一个文件，不写在监控项里（[监控项类型](../reference/monitors.md#types)） |
| 带值和颜色的标签、描述、所属分组 | 是 | [监控项类型](../reference/monitors.md#types) |
| 只用 IPv4 或 IPv6 | 是 | `ip_version`，控制台表单里的 **IP 版本**（[监控项类型](../reference/monitors.md#types)） |
| NTLM、OAuth 2 客户端凭据、客户端证书（mTLS） | 是 | NTLMv2（可设域和工作站）、OAuth 2 客户端凭据，以及客户端证书、自定义 CA 和服务器名称。密钥和私钥是每个拨测节点上的文件（[HTTP 高级选项](../reference/monitors.md#http-options)） |
| HTTP 或 SOCKS 代理 | 是 | HTTP、HTTPS 和 SOCKS 5，可带用户名和密码；在每个监控项上单独设置，没有共用的列表（[HTTP 高级选项](../reference/monitors.md#http-options)） |

### 通知 {#notifications}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 大量通知服务 | 部分 | 58 种：带签名的 Webhook；Slack、Discord、Telegram、Microsoft Teams、Google Chat、Mattermost、Rocket.Chat、Zulip、Webex、Flock、Stackfield 和 Bitrix24；通过 SMTP、Mailgun、SendGrid、Resend 和 Brevo 发送的邮件；飞书（以及 Lark）、钉钉、企业微信、KOOK、Server酱、PushPlus 和 PushDeer；Pushover、Pushbullet、Pushsafer、Bark、ntfy、Gotify、gorush、Techulus Push、Apprise API 和 Home Assistant；Matrix、Signal、Threema、LINE、OneBot（QQ）、Whapi.Cloud 和 WAHA（WhatsApp）；PagerDuty、Opsgenie、Splunk On-Call、Grafana OnCall、GoAlert、PagerTree、SIGNL4、Squadcast、Alerta 和 Keep，恢复时关闭触发时打开的事件；以及通过 Twilio、seven.io、46elks、Octopush、SMSC 和 SMSEagle 发送的短信。Uptime Kuma 有约 90 种（[通知渠道](../guide/monitoring.md#channels)） |
| **发送测试**按钮 | 是 | 按表单当前的内容发送，不用先保存（[通知渠道](../guide/monitoring.md#channels)） |
| 默认渠道，以及把一个渠道加到所有监控项 | 是 | [通知渠道](../guide/monitoring.md#channels) |
| 自定义消息模板 | 是 | 每个渠道一个标题和一个正文，用占位符或 Go 模板，可在渠道表单里预览；只提供一小组安全的函数，不支持 LiquidJS（[消息模板](../reference/channels.md#message-templates)） |

### 状态页 {#status-pages}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 多个公开状态页 | 是 | 每页都有 90 天历史、每个组件最近 30 分钟的状态、JSON 和 Atom 订阅（[自定义页面](../guide/status-pages.md#define-your-own-page)） |
| 状态页使用独立域名 | 是 | [独立域名](../guide/status-pages.md#a-host-of-its-own) |
| 监控项放在分组标题下 | 是 | [管理组件](../guide/status-pages.md#manage-components) |
| logo、描述和页脚 | 是 | logo 是一个 `https` 地址，不能上传（[自定义页面](../guide/status-pages.md#define-your-own-page)） |
| 置顶公告和事件 | 是 | 事件来自告警，以 `public:` 开头的备注作为进展（[事件进展](../guide/status-pages.md#incidents-and-updates)） |
| 每个监控项旁显示证书到期时间 | 是 | `show_cert_expiry`（[自定义页面](../guide/status-pages.md#define-your-own-page)） |
| 页面上显示维护 | 是 | [计划维护](../guide/status-pages.md#maintenance) |
| 自定义 CSS | 是 | 只作用于一个页面及其事件页；可以修改任何样式，但不能加载外部的字体或图片（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| 页面在浏览器里自动刷新 | 是 | 每 5 分钟，或按 `refresh_seconds`，不整页刷新（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| 统计分析，以及不让搜索引擎收录 | 是 | Plausible、Umami、Matomo 或 Google Analytics，页面的安全策略只允许所选的服务；`noindex` 让搜索引擎不收录（[在浏览器中](../guide/status-pages.md#in-the-browser)） |

### 计划维护 {#maintenance-and-badges}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 手动维护和一次性窗口 | 是 | [计划维护](../guide/monitoring.md#maintenance) |
| 按星期、按每月的日期或按 cron 重复，可设时区 | 是 | [计划维护](../guide/monitoring.md#maintenance) |
| 每隔若干天重复 | 是 | `interval`，1 到 365 天，可设时区和开始时刻（[计划维护](../guide/monitoring.md#maintenance)） |

### 徽章 {#badges}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 状态、可用率、响应时间和证书到期的徽章 | 是 | 可用率可选 24 小时、7 天、30 天、一年或一年以内的任意时段；响应时间可选最近一次或平均值；另有证书和域名的剩余天数（[徽章](../guide/monitoring.md#badges)） |
| 在徽章地址里设样式、文字和颜色 | 是 | shields.io 的四种样式，以及 `label`、`labelColor` 和 `color`（[徽章](../guide/monitoring.md#badges)） |

### 控制台 {#the-console}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带心跳条和 24 小时可用率的监控项列表 | 是 | [监控项](../guide/console.md#monitors-and-status-pages) |
| 搜索，按状态和标签筛选 | 是 | 也能按类型筛选；故障和部分故障的在前，已暂停的在后（[监控项](../guide/console.md#monitors-and-status-pages)） |
| 批量暂停、恢复和删除监控项 | 是 | [监控项](../guide/console.md#monitors-and-status-pages) |
| 克隆监控项 | 是 | 得到一份暂停状态的副本（[添加监控项](../guide/monitoring.md#add-an-http-monitor)） |
| 响应时间图，以及 24 小时、30 天和一年的可用率 | 是 | 响应时间按拨测节点分线（[监控项](../guide/console.md#monitors-and-status-pages)） |
| 监控项的事件 | 是 | 状态变化及其原因（[监控项](../guide/console.md#monitors-and-status-pages)） |
| 深色主题 | 是 | 浅色、深色或跟随系统（[控制台](../guide/console.md)） |
| 多种语言 | 部分 | 英文和中文 |
| 在手机上使用 | 是 | [各个页面](../guide/console.md#the-pages) |

### 管理 {#sign-in-api-and-data}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带两步验证的登录 | 是 | 支持多人和角色；Uptime Kuma 只有一个用户（[两步验证](../guide/people.md#two-factor-sign-in)） |
| API 密钥 | 是 | 带作用域和有效期的令牌，可用于全部 REST API 和 MCP（[作用域](../reference/api.md#scopes)） |
| Prometheus 指标 | 是 | 每个监控项的状态、响应时间、可用率和到期时间在 `/metrics` 上，各拨测节点的结果在 VictoriaMetrics 里，可用 PromQL 查询（[指标](../reference/metrics.md)） |
| 把登录交给反向代理，或关闭登录 | 有意不做 | 只能用 Beacon 自己的账号登录（[邀请成员](../guide/people.md)） |
| SQLite，或数据库服务器 | 是 | SQLite，或 [PostgreSQL](../self-hosting/postgres.md)（不是 MariaDB） |
| 设置历史保留多久 | 部分 | 在 VictoriaMetrics 上设置（参考部署为 400 天），控制台里不能设置（[备份恢复](../self-hosting/backup.md)） |
| 清除监控项的统计数据 | 是 | 清除 Beacon 保存的可用率、最近检测和状态变化；VictoriaMetrics 里的检测结果保留（[添加监控项](../guide/monitoring.md#add-an-http-monitor)） |
| 导出和导入监控项 | 是 | YAML 文件，可以先预览改动（[导入导出](../guide/monitoring.md#files-import-and-export)） |

## 故障自愈：夜莺和蓝鲸 {#self-healing}

| 对方有的 | Beacon | 说明 |
| --- | --- | --- |
| 在告警对应的机器或指定的机器上执行脚本（夜莺） | 是 | 执行保存的作业，机器用告警对应的，或作业自带的（[告警触发时执行作业](../guide/on-call.md#run-a-job)） |
| 告警以 JSON 从标准输入传给脚本（夜莺） | 是 | [告警触发时执行作业](../guide/on-call.md#run-a-job) |
| 每次执行时检查最后保存脚本的人的权限（夜莺） | 是 | 检查保存规则的人的权限（[告警触发时执行作业](../guide/on-call.md#run-a-job)） |
| HTTP 回调，失败后重试（蓝鲸） | 是 | 带签名，最多再试四次（[什么时候通知 Agent](../guide/on-call.md#when-a-hook-is-called)） |
| 在告警里手动处理（蓝鲸） | 是 | 告警详情里的**执行作业**（[手动执行作业](../guide/on-call.md#run-by-hand)） |
| 告警里列出处理记录和结果（蓝鲸） | 是 | 执行历史里也有，附带输出（[查看执行记录](../guide/on-call.md#healing-runs)） |
| 告警恢复时处理（蓝鲸） | 部分 | 可以调用 Webhook 或 GitHub 工作流；作业只在告警触发时执行（[什么时候通知 Agent](../guide/on-call.md#when-a-hook-is-called)） |
| 上次执行尚未结束或超出次数时，跳过、等待或汇总（蓝鲸） | 部分 | 上次执行尚未结束，或同一台机器一小时内已执行 3 次时跳过；不能修改（[告警触发时执行作业](../guide/on-call.md#run-a-job)） |
| 多步骤的流程和工单（蓝鲸的标准运维和流程服务） | 否 | |
| 告警过多时，处理前先审批（蓝鲸） | 有意不做 | 没有审批（[目标](goals.md#design-goals)第 6 条） |

## 堡垒机：JumpServer {#the-bastion-jumpserver}

Beacon 的堡垒机用 SSH 登录机器，用 Telnet 登录网络设备，还支持 Kubernetes 集群和五种数据库。登录机器用五分钟有效的证书，不保存机器密码；Telnet 设备和数据库的登录信息、集群的凭据都加密保存，不会显示。最大的差别是 JumpServer 的其他协议和工单。Beacon 没有审批流程（[目标](goals.md#not-doing)），也没有命令过滤、会话锁定、剪贴板控制和水印；授权规则只决定谁能用什么，不逐个动作授权。

### 机器 {#machines}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 嵌套的分组树 | 是 | [授权规则](../guide/machines.md#access-rules) |
| 标签 | 是 | [授权规则](../guide/machines.md#access-rules) |
| 一台机器多个账号 | 是 | [授权规则](../guide/machines.md#access-rules) |
| 连通性测试 | 是 | 在机器的详情里检测一台，或在表格里勾选多台一起检测。Beacon 还会定期检测每台机器，默认每五分钟一次，结果和时间显示在**最近检测**列里，可以筛选，也能只看有账号失败的机器。可以按账号检测，保存每个账号最近的结果和 30 天内的状态变化（[检查机器 SSH](../guide/machines.md#check-machine-ssh)） |
| 批量操作资产 | 是 | 在表格里勾选多台机器，一起修改分组、标签、账号或备注，移除，或各开一个终端标签页；一次调用完成，每台机器单独检查、单独记录（[授权规则](../guide/machines.md#access-rules)） |
| 堡垒机直接连不到的网络里的机器 | 是 | 网关：一台 Beacon 能连上的机器，像 `ssh -J` 一样为同一网络中的其他机器转接 SSH。这一跳用 Beacon 自己的证书，使用者只需要目标机器的权限；只支持一跳（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。或者每台机器各自用 `ssh -R` 连出来（[NAT 后面的机器](../guide/machines.md#machines-behind-nat)） |
| 从文件批量导入机器 | 是 | CSV 文件，添加前逐行检查；可以用控制台、`beacon machine import` 或 REST（[从文件导入机器](../guide/machines.md#import-machines)） |
| 组织：各有自己的机器和人员 | 否 | 一个 Beacon 只有一个团队 |
| 收藏机器 | 是 | **收藏**排在机器树的最前面（[各个页面](../guide/console.md#the-pages)） |

### 账号 {#accounts}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 为每个机器账号保存密码和密钥，推送和轮换 | 有意不做 | 机器信任 Beacon 的证书颁发机构，每次连接使用一张五分钟有效的证书，没有要保存或轮换的密码和密钥（[目标](goals.md#design-goals)第 7 条） |
| 发现机器上的账号 | 是 | 机器详情里的**发现账号**用默认账号登录，列出机器上已有的用户（`getent passwd`、macOS 的目录服务或 `/etc/passwd`），勾选后添加为账号。系统用户（低于 `/etc/login.defs` 里的 `UID_MIN`）默认不列出。读取和添加都有记录，不收集密钥。REST 和 `list_machines` 也能做（[发现账号](../guide/machines.md#discover-accounts)） |
| 在机器上创建账号 | 是 | **运行安装脚本**用 root 或能 sudo 的登录信息登录一次，核对已固定的主机密钥后执行；也可以自己执行这些命令（[添加机器](../guide/machines.md#add-a-machine)） |
| 把一个账号连同密码或密钥保存一次，用到多台机器 | 有意不做 | Beacon 不保存机器账号的密码或密钥，账号只有名称和备注；在**机器**页用**账号**，可以一次添加到选中的多台机器（[授权规则](../guide/machines.md#access-rules)） |
| 连接时临时指定账号，或用与本人同名的账号 | 否 | 只能用这台机器已添加的账号 |

### 授权 {#authorisation}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 从人和用户组到机器（按名字、分组或标签）的规则，带账号和有效期 | 是 | 也可以授权给 Agent 和令牌；得到授权后，可以用 Beacon 提供的各种方式使用规则选中的机器（[授权规则](../reference/permissions.md#access-rules)） |
| 规则上的动作：连接、上传、下载、删除、分享 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |
| 用户组 | 是 | [用户组](../guide/console.md#groups) |
| 谁能访问一台机器 | 是 | `beacon machine who` 和机器的详情；一个人、Agent 或令牌能访问什么，在**授权规则**页和 `beacon access reach` 里查看（[授权规则](../guide/machines.md#access-rules)） |
| 是否允许复制粘贴 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |
| 按地址或时段限制登录 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |

### 连接方式 {#connecting}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 网页终端 | 是 | [各个页面](../guide/console.md#the-pages) |
| SSH 登录堡垒机，有机器菜单 | 是 | 用自己的用户名登录后显示菜单（[授权规则](../guide/machines.md#access-rules)） |
| 通过堡垒机用 SFTP、scp 和 rsync | 是 | [让 Agent 连接](../guide/machines.md#let-the-agent-connect) |
| 端口转发 | 是 | `ssh -L`（[连接数据库](../guide/machines.md#databases)） |
| 用自己的 SSH 客户端 | 是 | 用在 Beacon 登记过的密钥，或连接令牌。连接令牌是在控制台为一台机器的一个账号生成的密码，`ssh`、`sftp`、`scp`、`rsync` 和任何 SSH 客户端都能用它登录，最多 100 次，最长 24 小时；到期或吊销时，它打开的连接随之关闭（[以自己的身份连接](../guide/machines.md#connect-as-yourself)、[用令牌连接](../guide/machines.md#connect-with-a-token)） |

### 网页终端 {#web-terminal-and-files}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 多标签，旁边是机器树 | 是 | [各个页面](../guide/console.md#the-pages) |
| 文件管理：上传、下载、重命名、删除、新建文件夹 | 是 | 基于 SFTP，每个操作都有文件传输记录。可以一次上传多个文件，编辑文本文件并保留差异，把目录下载为 `.tar.gz`，删除整个目录，修改权限，移动文件。打开一次文件管理是一个会话（[各个页面](../guide/console.md#the-pages)） |
| 字号和终端主题 | 是 | 字号、八种字体（需已安装）和五种主题，保存在个人账号里（[各个页面](../guide/console.md#the-pages)） |
| 共享在线会话，让别人也能输入 | 是 | 共享给某个人，或生成任何已登录用户都能用的链接，可以只观看，也可以输入，最长 24 小时；会话的使用者可以移除加入的人或结束共享。加入的人不会得到超出自己权限的访问，录像写明每段输入是谁打的（[会话记录](../guide/machines.md#sessions)） |
| 同时向多个会话输入 | 是 | **广播输入**；每个会话各自检查、各自记录（[各个页面](../guide/console.md#the-pages)） |
| 分屏 | 是 | **并排**：同时显示两个会话（[各个页面](../guide/console.md#the-pages)） |
| 选中即复制、右键粘贴、快捷键和全屏 | 是 | 选中即复制和右键粘贴是保存在个人账号里的选项；Alt+Shift+方向键和数字键切换标签页；标签页可以复制和重命名；终端可以全屏（[各个页面](../guide/console.md#the-pages)） |
| 水印 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |

### 会话 {#sessions}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在线会话，可实时查看，可带理由断开 | 是 | [会话记录](../guide/machines.md#sessions) |
| 回放和下载录像 | 是 | asciicast v3，可按 0.5× 到 8× 播放，可查找命令并从那里播放（[会话回放](../guide/console.md#the-sessions-page-and-its-replay)） |
| 录像存到 S3 兼容存储 | 是 | `ssh.recordings: s3`（[SSH](../reference/config.md#the-ssh-channel)） |
| 设置会话保留多久 | 是 | `ssh.keep`，默认 180 天（[SSH](../reference/config.md#the-ssh-channel)） |
| 锁定一个会话，之后再放行 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |

### 记录 {#commands-and-files}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带退出码和风险等级的命令记录，可跨会话搜索 | 部分 | `ssh host command`、工具和作业的记录是准确的。由 Beacon 保管登录信息的数据库，每条语句或命令也有记录，包括行数、文档数、回复类型或错误，以及耗时；通过端口转发以明文发往机器上 PostgreSQL 或 MySQL 端口的 SQL 语句也有记录。没有风险等级。在 shell 里，退出码要 bash 4.4 及以上；在 shell 启动的程序里输入的行（`sudo -i`、嵌套的 `ssh`）各有一条记录，没有退出码。每条记录都能查看输出（[会话记录](../guide/machines.md#sessions)） |
| 拒绝、告警或放行的命令过滤 | 有意不做 | Beacon 记录每条命令和每个会话，不做拦截；能访问什么由授权规则决定（[目标](goals.md#design-goals)第 6 条） |
| 文件传输记录 | 是 | SFTP、`scp`、`rsync` 和文件工具；用其他命令传的文件只在录像里（[会话记录](../guide/machines.md#sessions)）。写入的文件保留修改前后的 SHA-256，文本文件还有差异（[文件变更](../guide/reconstruct.md#files)） |
| 命令等人审批后再执行 | 有意不做 | 没有审批流程（[目标](goals.md#not-doing)） |

### 作业 {#jobs}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在多台机器上同时执行一条命令 | 是 | 同时执行 10 台，每台都是一次有记录的会话；`run_command` 可以在后台执行（[会话记录](../guide/machines.md#sessions)） |
| Ansible playbook | 部分 | 用自己的 `ansible` 和 `ansible-playbook` 通过堡垒机运行。Beacon 提供清单（`GET /api/v1/machines?format=ansible`，或 `list_machines`），列出你能访问的机器，按分组和标签归类。每个任务是一个有记录的会话，命令和拷贝的文件各有记录，并关联到 `BEACON_RUN` 指明的运行。Beacon 不保存 playbook，也不能从控制台运行（[通过 Beacon 运行 Ansible](../guide/machines.md#ansible)） |
| 定时和周期作业 | 是 | cron（可设时区），或每隔若干分钟；以创建者的身份运行，每次运行都在执行历史里（[作业管理](../guide/machines.md#scheduled-jobs)） |
| 把一个文件分发到多台机器 | 是 | 通过 SFTP，每台机器都按授权规则检查并留下记录（[向多台机器发送文件](../guide/machines.md#send-a-file)） |

### 管理 {#logs-sign-in-and-approvals}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 登录日志，成功和失败的都有 | 是 | 控制台、OAuth 和 SSH（[登录日志](../guide/people.md#sessions-and-the-sign-in-log)） |
| 谁改了什么的操作日志 | 是 | 哈希链（[操作日志里的名字](../guide/people.md#who-the-audit-log-names)） |
| 列出和结束人的登录会话 | 是 | [登录日志](../guide/people.md#sessions-and-the-sign-in-log) |
| 把日志导出成文件 | 是 | 会话、命令记录、文件传输、登录日志和操作日志都有**导出 CSV**：按筛选条件导出，最多 10,000 行，并防范电子表格公式；脚本在同样的端点上加 `format=csv`（[CSV 导出](../reference/api.md#csv-exports)）。一段时间或一次 Agent 运行的时间线可以导出为事件包，包含录像、文字记录、命令输出、差异，以及操作日志条目和到签名检查点的哈希链，每个文件附 SHA-256（[导出事件包](../guide/reconstruct.md#export)） |
| 两步验证（TOTP），管理员可以强制要求 | 是 | 发到邮箱的验证码也算（[两步验证](../guide/people.md#two-factor-sign-in)、[邮箱验证码](../guide/people.md#email-codes)） |
| 通行密钥 | 是 | 可以只用通行密钥登录；通行密钥或安全密钥也可以作为第二步；浏览器可以记住 30 天（[通行密钥](../guide/people.md#passkeys)） |
| 短信和 RADIUS | 否 | |
| LDAP、Active Directory、OIDC、SAML、CAS，以及飞书、钉钉或企业微信登录 | 有意不做 | 只能用 Beacon 自己的账号登录（[邀请成员](../guide/people.md)） |
| 工单：申请权限、确认登录 | 有意不做 | 没有审批流程（[目标](goals.md#not-doing)） |

### 其他协议 {#other-protocols}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| SSH 和 SFTP | 是 | [管理机器](../guide/machines.md) |
| 数据库 | 部分 | 支持 PostgreSQL、MySQL（也包括 MariaDB）、SQL Server、MongoDB 和 Redis，登录信息由 Beacon 加密保管，使用者不需要密码。可以在控制台的**数据库**页执行语句，用自己的客户端连接（`ssh -L` 到数据库的名称，再用 `psql`、`mysql`、`sqlcmd`、`mongosh` 或 `redis-cli`），或用 `run_command`。Beacon 从自己的主机或经一台机器登录，服务器要求时使用 TLS。每次连接是一个会话，可以回放、实时观看和结束；每条语句或命令都有记录，包括行数、文档数、回复类型或错误，以及耗时，由 Beacon 执行的语句还保留结果。不记录密码、语句绑定的参数和 Redis 命令写入的值。授权规则可以选择数据库和账号。不支持 Oracle、ClickHouse 或其他引擎的协议；MongoDB 和 Redis 只支持单台服务器，不支持副本集、分片或 Redis Cluster（[数据库](../guide/databases.md)） |
| RDP 和 VNC | 有意不做 | 不做远程桌面（[目标](goals.md#not-doing)） |
| Kubernetes | 是 | 集群凭据由 Beacon 保管，使用者不会拿到。在控制台里可以按类型查看对象，编辑 YAML、删除、伸缩和重启，查看和下载 Pod 日志，打开 Pod 的网页终端，浏览、下载和上传 Pod 里的文件（没有 shell 的容器不行）；也可以用 `kubectl`，Agent 同样如此。每个请求都记入操作日志，写操作保留请求体（Secret 的值被遮蔽）；exec 和 attach 记录成会话，可以回放、实时观看和结束；端口转发也有记录，但不包括 `kubectl port-forward` 的端口。授权规则可以选择集群；集群内部的权限由集群的 RBAC 控制，可以开启模拟身份（[Kubernetes 集群](../guide/kubernetes.md#console)） |
| Telnet | 是 | 可以用网页终端、`ssh`、`run_command` 和作业，直接连接或经网关连接，Agent 也能用。Beacon 用保存的设备登录信息登录，保存后不能再读取，也不出现在任何记录里；没有保存时，由人在设备提示符处登录。会话和 SSH 一样录制、回放、实时观看、共享和结束，输入的每一行都是一条命令记录。设备不报告退出码，也没有文件（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| Web 应用 | 否 | |

## 密码库：Vaultwarden 和 Bitwarden {#the-vault-vaultwarden-and-bitwarden}

和 Bitwarden 有两处有意的不同（[安全](../guide/vault.md#security)）：Beacon 的服务器能解密条目，所以 Agent 可以在看不到密钥的情况下使用它；Beacon 没有密码库策略。最大的差距是桌面、手机和命令行应用。

### 条目 {#items}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 登录：用户名、密码、TOTP 密钥和网址 | 是 | [条目](../guide/vault.md#items) |
| 把登录的网址与网页匹配 | 是 | 与 Bitwarden 相同的六种匹配方式，按公共后缀列表取基础域名；等效域名包括 Bitwarden 的内置分组（可以排除）和自己的分组（[网址匹配](../guide/vault.md#matching)） |
| 安全笔记、支付卡、身份和 SSH 密钥 | 是 | 另有 Bitwarden 没有的 API 凭据（[条目](../guide/vault.md#items)） |
| 自定义字段 | 是 | 文本、隐藏、复选框和关联字段，浏览器扩展会填写关联字段（[条目](../guide/vault.md#items)） |
| 密码历史 | 是 | 最近五个（[条目](../guide/vault.md#items)） |
| 打开条目时再次输入密码 | 是 | **每次都要求输入密码**（[条目](../guide/vault.md#items)） |
| 克隆条目 | 是 | 复制你能看到的全部内容，密钥按查看密钥的规则复制；不复制附件（[克隆条目](../guide/vault.md#clone)） |
| 在登录里保存通行密钥 | 是 | ES256 通行密钥，通过浏览器扩展创建和使用；私钥保存在 Beacon 中，由 Beacon 签名，只有带密码保护的导出里才包含（[通行密钥](../guide/vault.md#passkeys)） |

### 整理 {#organising}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 文件夹 | 是 | 每人自己的，像 Bitwarden 那样按名称嵌套（`Work/Clients`）（[整理条目](../guide/vault.md#organise)） |
| 收藏 | 是 | 每人自己的，共享条目也可以收藏（[条目](../guide/vault.md#items)） |
| 回收站，30 天后清空，可以恢复 | 是 | [整理条目](../guide/vault.md#organise) |
| 归档：不出现在列表、搜索和自动填写里 | 是 | 每个人自己的，和收藏一样，共享条目也可以归档（[整理条目](../guide/vault.md#organise)） |
| 搜索 | 是 | 按名称、用户名、网址等摘要；不搜笔记（[控制台](../guide/vault.md#in-the-console)） |
| 按列排序列表 | 是 | 按名称、所在位置和最后修改时间，浏览器会记住选择（[控制台](../guide/vault.md#in-the-console)） |
| 一次处理多个条目 | 是 | 移到文件夹、分配到集合或移出集合、归档、移入回收站、恢复和永久删除，每个条目都按单独操作时的规则检查（[整理条目](../guide/vault.md#organise)） |

### 共享 {#sharing}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 集合 | 是 | [共享](../guide/vault.md#sharing) |
| 嵌套集合 | 是 | 和 Bitwarden 一样按名称嵌套（`Ops/Databases` 在 `Ops` 下面），每个集合保留自己的成员和权限（[共享](../guide/vault.md#sharing)） |
| 用户组 | 是 | [共享](../guide/vault.md#sharing) |
| 集合权限 | 是 | 只看不含密码、查看、编辑和管理（[共享](../guide/vault.md#sharing)） |
| 角色：所有者、管理员、经理、用户、自定义 | 部分 | 所有者和密码库管理员（所有者指定的人或组）管理所有集合，集合上的 `manage` 大致相当于经理；没有自定义角色（[共享](../guide/vault.md#sharing)） |
| 策略，包括主密码要求 | 有意不做 | Beacon 只保管凭据并记录使用情况，不限制使用方式（[安全](../guide/vault.md#security)） |
| 事件日志 | 是 | 每次查看、复制、使用、导出、授权和修改，都在操作日志和条目的历史里（[安全](../guide/vault.md#security)） |
| 管理员帮人恢复账号 | 是 | 所有者生成重置密码的链接；重置后仍能读取密码库，因为密钥在服务器上（[密码](../guide/people.md#passwords)） |
| 多个组织 | 否 | 一个 Beacon 只有一个团队 |

### 生成器 {#generator-and-totp}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 密码和密码短语 | 是 | [生成器](../guide/vault.md#generator) |
| 倒计时的 TOTP 验证码，支持 SHA-1、SHA-256 或 SHA-512 和 `otpauth://` 地址 | 是 | [生成器](../guide/vault.md#generator) |
| 生成用户名：随机单词、加号邮箱地址或全收邮箱地址 | 是 | [生成器](../guide/vault.md#generator) |
| 来自转发服务（SimpleLogin、addy.io 等）的邮箱别名 | 部分 | SimpleLogin、addy.io、Firefox Relay、Fastmail 和 Forward Email；没有 DuckDuckGo（它没有公开的 API），也不支持自建服务器（[生成器](../guide/vault.md#generator)） |
| 生成过的密码的历史 | 是 | 最近复制或使用过的 20 个值，只保存在浏览器标签页里（[生成器](../guide/vault.md#generator)） |
| 从二维码读取 TOTP 密钥 | 是 | 在条目表单中粘贴、拖入或选择图片，或在浏览器扩展中扫描页面，都在浏览器中读取（[生成器](../guide/vault.md#generator)） |

### Send {#send-emergency-access-and-attachments}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 文本 Send：在浏览器里加密，可设密码、查看次数上限、过期和删除日期，可隐藏发送人、在点击显示前隐藏文本，并可加私人备注 | 是 | [Send](../guide/vault.md#send) |
| 文件 Send | 是 | 和文本一样在浏览器中加密，最大 100 MiB，所有者可以放宽（[Send](../guide/vault.md#send)） |
| 编辑 Send，再次复制它的链接 | 部分 | 设置可以修改而不动内容；链接只能在创建它的浏览器里再次复制，因为 Send 的密钥只保存在那个浏览器里（[Send](../guide/vault.md#send)） |

### 紧急访问 {#emergency-access}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 紧急访问：有等待期，可批准或拒绝 | 是 | 授权人通过告警群、密码库上方的提示和邮件收到通知（[紧急访问](../guide/vault.md#emergency-access)） |
| 紧急接管 | 部分 | 把授权人的个人条目移给联系人；不移交账号本身（[紧急访问](../guide/vault.md#emergency-access)） |

### 附件 {#attachments}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 附件，有大小上限 | 是 | 在服务器上加密（[附件](../guide/vault.md#attachments)） |

### 导入导出 {#import-and-export}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 从其他密码管理器导入 | 是 | 三十九种格式，读取方式和 Bitwarden 一致：Bitwarden 的 JSON（以及带附件的 zip）和 CSV；1Password 的 1PUX（导入到集合时，每个密码库成为一个集合）、1PIF 和 CSV；Dashlane 的整个 CSV 导出；Proton Pass 的 JSON 和 CSV；LastPass、Passbolt、NordPass、Keeper、RoboForm、Zoho Vault、mSecure、Avira、True Key、Myki、Buttercup、Padlock、Codebook、LogMeOnce、Delinea Secret Server 和 Netwrix Password Secure 的 CSV；Enpass、Psono、Password Boss 和 Passman 的 JSON；KeePass 2 和 1.x、SafeInCloud、Sticky Password、Password Depot 和 Password Safe 的 XML；KeePassXC 和 KeePassX 的 CSV；卡巴斯基的文本导出；以及 Chrome、Edge、Firefox、Safari 和 Apple 密码的 CSV。Bitwarden 还能直接读 KeePass 的 `.kdbx`、Keeper 的 JSON 和 Enpass 的 CSV（Beacon 读这几家的其他导出），以及十来个小众或已停止服务的密码管理器的文件（[导入导出](../guide/vault.md#import-export)） |
| 导出 | 是 | Bitwarden 的 JSON 格式（明文或加密）和它的 CSV（[导入导出](../guide/vault.md#import-export)） |
| 导出整个组织的条目 | 是 | 所有者一次导出全部集合，或导出单个集合（[导入导出](../guide/vault.md#import-export)） |

### 安全报告 {#reports}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 通过 Have I Been Pwned 查泄露的密码 | 是 | 由所有者开启（[安全报告](../guide/vault.md#reports)） |
| 重复和弱密码，以及不安全的网站 | 是 | 另外列出一年没改过的密码（[安全报告](../guide/vault.md#reports)） |
| 没开两步登录的网站 | 是 | 名单来自 2fa.directory，由所有者开启（[安全报告](../guide/vault.md#reports)） |
| 某个邮箱地址的数据泄露报告 | 是 | 查询 Have I Been Pwned，需要所有者提供 API 密钥；列出最该修改的登录（[安全报告](../guide/vault.md#reports)） |

### 两步验证 {#two-factor-sign-in}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 验证器应用的验证码，带恢复码 | 是 | [两步验证](../guide/people.md#two-factor-sign-in) |
| 安全密钥（WebAuthn），包括经 FIDO2 使用的 YubiKey | 是 | 也支持通行密钥，可以单独完成登录；不验证 attestation（[通行密钥](../guide/people.md#passkeys)） |
| 邮箱验证码 | 是 | 六位数字发到已确认的地址，十分钟内有效，需要设置邮件服务器（[邮箱验证码](../guide/people.md#email-codes)） |
| YubiKey OTP 和 Duo | 否 | |
| 记住设备 | 是 | 30 天，仍要输入密码；在**个人设置 › 我的账号**里查看和清除（[记住此设备](../guide/people.md#remember-this-device)） |

### 应用 {#apps-and-filling}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 网页版密码库 | 是 | [控制台](../guide/vault.md#in-the-console) |
| 浏览器扩展 | 部分 | 支持 Chrome、Edge 和 Firefox，每个发布版都附带打包好的 zip；不在浏览器的应用商店里，也没有 Safari 版（[安装](../guide/vault.md#browser-install)） |
| 列出、复制和填写当前网页的登录，有快捷键和登录框里的图标 | 是 | [使用](../guide/vault.md#browser-use) |
| 提示保存新登录，或更新改过的密码 | 是 | 开启后在网页中显示提示条；要识别密码已更改，需要在 15 分钟内输入过 Beacon 密码（[使用](../guide/vault.md#browser-use)） |
| 网页加载时自动填写 | 是 | 默认关闭，附有 Bitwarden 的警告；只在 `https` 网页上填写，而且只有一个登录匹配、保存的主机与网页相同（[使用](../guide/vault.md#browser-use)） |
| 一段时间后锁定密码库，用 PIN 或生物识别解锁 | 否 | 登录控制台后，密码库一直可用；在扩展里取密钥，需要 15 分钟内登录过或输入过密码；设置了每次都要求输入密码的条目，每次都要输入 |
| 命令行 | 部分 | 只能在 Beacon 主机上使用，用来导入和导出集合，以及清理（[命令行](../guide/vault.md#cli)） |
| 桌面应用 | 否 | |
| 手机应用，在其他应用里填写 | 否 | |
| 离线使用密码库 | 否 | |

### 管理 {#administration-and-encryption}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 管理人员：邀请、停用、登出、重置两步验证 | 是 | [邀请成员](../guide/people.md#invite-people) |
| 邮件邀请和通知 | 是 | 用所有者设置的邮件服务器发送。邀请和重设密码链接发到邮箱地址；新的登录、密码和两步验证的变化、密钥和紧急访问的通知，只发到已确认的地址（[邮件](../guide/people.md#email)） |
| 端到端加密：服务器不接触密钥 | 有意不做 | 服务器能解密条目，所以能替看不到密钥的 Agent 发送使用 API 凭据的请求（[安全](../guide/vault.md#security)）。Send 是端到端加密的 |

## 只有 Beacon 有的功能 {#what-only-beacon-does}

- **多个拨测节点**：至少两个拨测节点失败、并且不少于正在上报的节点的一半，或者唯一在上报的节点失败时，监控项才算故障。单个拨测节点的网络问题不会触发告警。每次失败都记录原因，如 `dns`、`connect`、`tls`、`timeout`、`http_status`、`keyword`（[监控项什么时候算故障](../guide/monitoring.md#evaluation)、[失败原因](../reference/monitors.md#reasons)）。
- **在聊天里处理告警**：接收人在飞书、Telegram 或 Slack 的告警消息上认领和静默，不需要公网地址，操作记入操作日志（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）。
- **一条时间线**：告警、各拨测节点的结果、之前的变更、机器上的会话和命令，以及人和 Agent 的备注按时间排列，`get_alert` 一次返回（[故障信息](../guide/on-call.md#the-evidence)）。
- **授权 Agent**：人可以授权 Agent 接替自己的工作。Agent 的权限不超出授权人的角色，和人一样通过堡垒机登录机器，不会拿到机器密钥，操作记在 `人 / Agent` 名下（[Agent](../guide/people.md#agents)、[管理机器](../guide/machines.md)）。
- **不显示密钥的使用授权**：有 `use` 授权的 Agent 通过 Beacon 发送请求，由 Beacon 填入 API 凭据，并从响应里去掉（[Agent 使用密钥](../guide/vault.md#agents)）。

## 已知差距 {#known-gaps}

**监控（Uptime Kuma）**

- 部分：JSON 查询（点分路径，不是 JSONata）；gRPC（只调用健康检查服务）；Kafka（不能用 AWS IAM 登录）；游戏服务器（五种协议：Minecraft Java 版和基岩版、Source、id Tech 3、FiveM）；通知服务（58 种，对方约 90 种）；语言（英文和中文）；历史保留多久（在 VictoriaMetrics 上设置）。

**故障自愈（夜莺和蓝鲸）**

- 部分：告警恢复时的处理（可以调用 Webhook 或工作流，不能执行作业）；上次执行尚未结束时（跳过，不等待；次数限制不能修改）。
- 否：多步骤的流程和工单。

**堡垒机（JumpServer）**

- 部分：命令记录（退出码要 bash 4.4，没有风险等级）；数据库（PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis，都只作为单台服务器；不支持 Oracle 和 ClickHouse）；Ansible（通过堡垒机运行自己的 `ansible-playbook`；控制台不保存也不运行 playbook）。
- 否：组织；连接时指定账号；短信和 RADIUS；Web 应用。

**密码库（Vaultwarden 和 Bitwarden）**

- 部分：角色（没有自定义角色）；转发服务的邮箱别名（没有 DuckDuckGo，不支持自建服务器）；紧急接管（移交条目，不是账号）；再次复制 Send 的链接（只能在创建它的浏览器里）；浏览器扩展（不在应用商店，没有 Safari 版）；命令行（只能在主机上）。
- 否：多个组织；YubiKey OTP 和 Duo；一段时间后锁定密码库；桌面和手机应用；离线使用密码库。

## 怎样核对 {#how-to-check}

| 部分 | 代码 | 测试 |
| --- | --- | --- |
| 监控项及其判定 | `internal/monitor`、`internal/monitors`、`internal/probe` | `TestQuorumOfLocations`、`TestDownAfterRetriesUpOnFirstSuccess`、`TestUpsideDownPauseMaintenance`、`TestClearStats` |
| Docker 主机 | `internal/catalog`（`docker.go`）、`internal/monitor`（`docker.go`）、`internal/probe`（`docker.go`） | `TestDockerHost`（用 TLS 和客户端证书、通过 TCP 访问的假 Engine）、`TestDockerHosts` |
| Tailscale ping | `internal/probe`（`tailscale.go`）、`internal/monitor`（`tailscale.go`） | `TestTailscale`（Unix 套接字上的假 `tailscaled` 本地 API）、`TestTailscaleCommand`（假的 `tailscale` 命令）、`TestTailscaleMonitor`、`TestTailscalePathInBeats` |
| 游戏服务器 | `internal/probe`（`game.go`、`game_more.go`） | `TestGameMinecraft`、`TestGameSource`、`TestGameBedrock`、`TestGameQuake3`、`TestGameFiveM`（走 TCP、UDP 和 HTTP 的假服务器） |
| 真实浏览器里的页面 | `internal/probe`（`browser.go`、`cdp.go`）、`internal/wsconn`（`client.go`）、`internal/gateway`（`screenshots.go`）、`internal/bridge`（`screenshots.go`） | `TestBrowserChecks`、`TestBrowserWithChromium`（机器上有 Chromium 时）、`TestScreenshots`、`TestScreenshotEvidence`、`TestMonitorScreenshotTool` |
| 通知渠道 | `internal/channels`、`internal/telegram`、`internal/slack`、`internal/bridge`（`chat_actions.go`） | `TestChannelsDeliverAndRetry`、`TestTemplatesUsedForFiringAndRecovery`、`TestTelegramPressAcknowledgesForThePersonOnCall`、`TestTelegramWebhookIsReportedNotRemoved`、`TestSlackPressOverSocketMode`、`TestOnlyTheLeaderReceivesPresses`、`TestChatActionAcknowledgesForThePersonOnCall` |
| 故障自愈 | `internal/bridge`（`healing.go`、`agents.go`）、`internal/sshgate`（`alertjobs.go`）、`internal/config`（`agents.go`） | `TestRuleRunsAJobOnce`、`TestRuleOnTheAlertsMachines`、`TestRunsThatDoNotRun`、`TestRunsAcrossARestart`、`TestRunAJobByHand`、`TestAlertJobs`、`TestJobRules`、`TestSelfHealing` |
| 邮件、邀请和通知 | `internal/mail`、`internal/api` | `TestQueueRetriesAndKeepsNoSecret`、`TestNoticesGoOnlyToConfirmedAddresses`、`TestInvitationByEmail`、`TestAddressesConfirmedBeforeNotices`、`TestSignInNotices` |
| 登录：邮箱验证码 | `internal/api`、`internal/store` | `TestEmailCodeSignIn`、`TestEmailCodeRefusals`、`TestEmailCodesWithoutAMailer`、`TestEmailCodes` |
| 状态页和徽章 | `internal/status`、`internal/web` | `TestIncidentsFromAlerts`、`TestStatusJSONFeedBadges`、`TestStatusPageLook`、`TestBadgeLooks` |
| 堡垒机 | `internal/sshgate`、`internal/store`（授权规则及其一次性迁移、定时作业） | `TestAccessRules`、`TestAccountsAndUse`、`TestCriticalByLabel`、`TestRuleActionsBecomeUse`、`TestRuleConditionsDropped`、`TestCriticalGrantsBecomeRules`、`TestCommandRulesDropped`、`TestCommandRecords`、`TestCommandSessionsHaveRecords`、`TestLineRecords`、`TestTerminateAndWatch`、`TestShareSession`、`TestJobs`、`TestScheduledJobs`、`TestSendFile`、`TestImportMachines`、`TestGatewayAddAndReach`、`TestGatewayHops`、`TestTelnetSession`、`TestTelnetRefused`、`TestTelnetKeptLogin`、`TestTelnetRun`、`TestTelnetAgentSSH`、`TestTelnetJob`、`TestConnectToken`、`TestConnectTokenEnds`、`TestAnsibleInventory`、`TestAnsibleLikeConnection`、`TestExitStatusBeforeTheEnd`、`TestFileManagerVisitIsOneSession`、`TestFileManagerTree`、`TestScheduledConnectivity`、`TestChangeMachines`、`TestChangeMachinesAccountsAndNote`、`TestParseUsers`、`TestMachineUsers`、`TestConnectivityByAccount`、`TestConnectivityHistoryBounds`、`TestSessionCommandsNameRecords` |
| Kubernetes 集群 | `internal/kube`、`internal/store`（集群及其规则和记录）、`internal/api`（控制台访问代理的接口） | `TestProxyAuthentication`、`TestProxyHeaders`、`TestRequestRecord`、`TestWriteBodies`、`TestWatchAndPause`、`TestExecRecorded`、`TestRecheckAndTerminate`、`TestConsoleDoor`、`TestConsoleExec`、`TestClusterProxyRoute`、`TestPodFiles`、`TestPodFilesErrors`、`TestPodFilesRoute`、`TestKubeconfig`、`TestImportKubeconfig`、`TestClusterRules` |
| 数据库 | `internal/sshgate`（`databases.go`、`dbproxy.go`、`dbrun.go`、`dbsession.go`、`dbsqlserver.go`、`dbmongo.go`、`dbredis.go`）、`internal/sqlwire`、`internal/tds`、`internal/bson`、`internal/mongowire`、`internal/resp`、`internal/store`（数据库及其登录信息和规则） | `TestDatabaseForwardPostgres`、`TestDatabaseForwardMySQL`、`TestDatabaseForwardSQLServer`、`TestDatabaseForwardMongo`、`TestDatabaseForwardRedis`、`TestDatabaseForwardRefusals`、`TestRunSQL`、`TestRunCommandEngines`、`TestCheckDatabaseEngines`、`TestDatabaseCancel`、`TestDatabases`、`TestDatabaseEngines`、`TestDatabaseRules`、`TestDatabaseRoutes`、`TestTimelineOfADatabase`、`TestDatabasesOverTheSocket` |
| 密码库 | `internal/vault`、`contrib/browser-extension` | `TestCollectionPermissions`、`TestMigrateEditExceptSecrets`、`TestPreferences`、`TestAgentGrants`、`TestSends`、`TestEmergencyAccessLifecycle`、`TestImportExportRoundTrip`、`TestMoreImportFormats`、`TestCSVImportFormats`、`TestXMLImportFormats`、`TestJSONAndTextImportFormats`、`TestTeamImportFormats`、`TestImportBitwardenZip`、`TestImportOnePasswordVaultsAsCollections`、`TestExportTheOrganisation`、`TestLinkedFields`、`TestForwardedEmailAliases`、`TestReports`、`TestPasskeysKept`、`TestPasskeysImportExport` |
| 时间线 | `internal/bridge` | `TestTimeline` |
| 控制台 | `frontend/src/areas`：monitoring、access、vault 和 platform | 没有单元测试；`internal/web` 测试提供控制台的部分 |

用 `go test ./...` 运行全部测试。发现错误请[提交 issue](https://github.com/openlinkos/beacon/issues)。
