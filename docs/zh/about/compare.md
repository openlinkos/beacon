---
sourceHash: sha256-fe335c21
---

# 与同类产品对比

Beacon 的三个部分各以一个开源产品为标准：监控对标 [Uptime Kuma](https://github.com/louislam/uptime-kuma)，跳板机对标 [JumpServer](https://github.com/jumpserver/jumpserver)，密码库对标 [Vaultwarden](https://github.com/dani-garcia/vaultwarden) 及 Bitwarden 的客户端（[目标](goals.md#product-goals-three-pillars)）。这一页列出它们的用户每天用到的功能，并说明 Beacon 做到了多少。

这里说的是 Beacon `v0.3.0-rc.63`，以及三者在 2026 年 12 月时的开源版本：Uptime Kuma 2、JumpServer 4（社区版），以及 Vaultwarden 配合 Bitwarden 的网页版、浏览器扩展和应用。只有 Beacon 的代码确实做到的功能才标**是**，计划中的不算。每一行都链接到讲这个功能的指南，可以照着试；[怎样核对](#how-to-check)说明代码和测试在哪里。

| 标记 | 含义 |
| --- | --- |
| **是** | Beacon 做到了，和对方大体一样 |
| **部分** | Beacon 做到了一部分；这一行写明缺什么 |
| **否** | Beacon 没有 |
| **有意不做** | Beacon 有意不做；这一行写明原因 |

## 一览 {#in-short}

| 对比对象 | 是 | 部分 | 否 | 有意不做 |
| --- | --- | --- | --- | --- |
| Uptime Kuma | 61 | 7 | 0 | 1 |
| JumpServer | 43 | 3 | 4 | 11 |
| Vaultwarden 和 Bitwarden | 48 | 6 | 5 | 2 |

三者与 Agent 需要的东西重合的地方，Beacon 最接近它们：HTTP 和常见服务的检测、SSH、每次会话的记录、共享的登录信息。差距在三者各自的边缘：不常用的监控类型和通知服务、SSH、Telnet、Kubernetes API 和五种数据库（PostgreSQL、MySQL、SQL Server、MongoDB、Redis）以外的协议、密码管理器周边的应用（桌面端、手机端、命令行）。[已知差距](#known-gaps)列出了全部不足。

## 监控告警：Uptime Kuma {#monitoring-and-alerts-uptime-kuma}

### 监控类型 {#monitor-types}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| HTTP(s)，可设允许的状态码 | 是 | [监控类型](../guide/monitoring.md#types) |
| 返回内容中有某个关键字，或没有 | 是 | 也可以是正则表达式（[监控类型](../guide/monitoring.md#types)） |
| JSON 查询加比较 | 部分 | 用点分路径，以 `==`、`!=`、`<`、`<=`、`>`、`>=` 或 `contains` 比较；不支持 JSONata 表达式（[监控类型](../guide/monitoring.md#types)） |
| TCP 端口 | 是 | 可走 TLS，可逐行发送和期待（[监控类型](../guide/monitoring.md#types)） |
| Ping | 是 | [监控类型](../guide/monitoring.md#types) |
| DNS 记录，可指定解析服务器 | 是 | A、AAAA、CNAME、MX、NS、TXT、SRV、PTR、CAA 和 SOA（[监控类型](../guide/monitoring.md#types)） |
| Push：任务主动上报 | 是 | [推送监控](../guide/heartbeats.md#make-a-push-monitor) |
| Docker 容器 | 是 | 问每个检测点自己主机上的 Engine，或者每个监控项从 Beacon 的列表里选一台 Docker 主机：在 TCP 上监听的 Engine，可用 TLS 和客户端证书，证书文件留在检测点上。套接字路径是检测点自己的设置，不在这份列表里（[Docker 容器](../guide/monitoring.md#docker)） |
| 监控项分组 | 是 | 在监控列表里，组内的监控列在分组下面，可以收起；分组这一行有它自己的心跳条，并列出组内正常和故障的监控数（[监控类型](../guide/monitoring.md#types)） |
| PostgreSQL、MySQL 和 MariaDB、Redis | 是 | 用各自的协议检测，可带查询和期望值（[监控类型](../guide/monitoring.md#types)） |
| MongoDB | 是 | 发 `hello`，可要求是主节点；用 SCRAM 登录，执行自定义命令，并用 JSON 查询检查它的应答（[监控类型](../guide/monitoring.md#types)） |
| SMTP | 是 | 问候、`EHLO`，可选 `STARTTLS`；不发邮件（[监控类型](../guide/monitoring.md#types)） |
| MQTT | 是 | 检查连接，或订阅主题、用关键字或 JSON 查询检查消息（[监控类型](../guide/monitoring.md#types)） |
| gRPC | 部分 | 只调用标准健康检查服务；Uptime Kuma 能调用任意方法并查找关键字（[监控类型](../guide/monitoring.md#types)） |
| 证书到期前提醒 | 是 | `cert_expiry_days`（[监控什么时候算故障](../guide/monitoring.md#evaluation)） |
| Microsoft SQL Server | 是 | 用 SQL Server 身份验证登录，按服务器的要求加密，执行查询，可带期望值；命名实例请写它的端口（[SQL Server](../guide/monitoring.md#more-services)） |
| Kafka 生产者 | 部分 | 向 Broker 询问主题的元数据，可向它写入一条消息，可走 TLS；用 SASL/PLAIN、SCRAM-SHA-256 或 SCRAM-SHA-512 登录，不能用 AWS IAM 登录（[Kafka](../guide/monitoring.md#more-services)） |
| RabbitMQ | 是 | 管理 API 的健康检查，依次询问各节点（[RabbitMQ](../guide/monitoring.md#more-services)） |
| RADIUS | 是 | 用 PAP 发送 Access-Request，带 NAS 标识和站点 ID（[RADIUS](../guide/monitoring.md#more-services)） |
| SNMP | 是 | 用 v1、v2c 或 v3 读取一个 OID（认证用 MD5、SHA-1 或 SHA-2，加密用 DES 或 AES-128），可对值设条件（[SNMP](../guide/monitoring.md#more-services)） |
| 游戏服务器（Steam、GameDig） | 部分 | 五种查询协议，显示在线人数：Minecraft（Java 版和基岩版）、Source 引擎的 A2S_INFO、id Tech 3 的 `getstatus`（Quake III、Call of Duty 1 到 4、Urban Terror、Wolfenstein: Enemy Territory），以及 FiveM 和 RedM；GameDig 支持数百种游戏及其各自的协议（[游戏服务器](../guide/monitoring.md#more-services)） |
| 真实浏览器（Chromium） | 是 | 每个检测地点配一个 Chromium，在检测点主机上或别处的浏览器服务里，用 DevTools 协议驱动：检测状态码、渲染后文字里的关键字和加载时间，并把浏览器所见的截图作为证据，显示在监控页面、告警证据和 `get_monitor` 里（[真实浏览器里的页面](../guide/monitoring.md#browser)） |
| Tailscale Ping | 是 | 从主机加入了 tailnet 的每个检测点，通过它自己的 Tailscale（`tailscaled` 的本地 API，或 `tailscale` 命令）发出，带延迟，并注明路径是直连还是经 DERP 中继（[Tailscale ping](../guide/monitoring.md#tailscale)） |

Beacon 另外还能检测容器镜像仓库、Git 仓库和域名注册的到期时间（[盯住会到期的东西](../guide/heartbeats.md#watch-things-that-expire)）。

### 检测选项 {#check-options}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在它所在的服务器上检测，不用再装别的 | 是 | Beacon 自身的检测点，新安装默认开启；别处的检测点再添更多检测位置（[Beacon 自身的检测点](../self-hosting/probes.md#beacons-own-location)） |
| 检测间隔、重试次数、重试间隔和超时 | 是 | [监控类型](../guide/monitoring.md#types) |
| 持续故障时重复提醒 | 是 | `resend_interval`（[监控什么时候算故障](../guide/monitoring.md#evaluation)） |
| 反转模式 | 是 | 分组拒绝这一设置：请在组里的监控上设置（[监控什么时候算故障](../guide/monitoring.md#evaluation)） |
| 请求方法、请求头、请求体、允许的状态码、重定向、忽略 TLS 错误 | 是 | [监控类型](../guide/monitoring.md#types) |
| Basic 认证和 Bearer 令牌 | 是 | 密钥是每个检测点上的一个文件，从不写在监控项里（[监控类型](../guide/monitoring.md#types)） |
| 带值和颜色的标签、描述、所属分组 | 是 | [监控类型](../guide/monitoring.md#types) |
| 只用 IPv4 或 IPv6 | 是 | `ip_version`，控制台表单里的 **IP 版本**（[监控类型](../guide/monitoring.md#types)） |
| NTLM、OAuth 2 客户端凭据、客户端证书（mTLS） | 是 | NTLMv2（可设域和工作站）、OAuth 2 客户端凭据，以及客户端证书和自定的 CA、服务器名称。密钥和私钥是每个检测点上的文件（[代理、客户端证书、OAuth 2 和 NTLM](../guide/monitoring.md#http-options)） |
| HTTP 或 SOCKS 代理 | 是 | HTTP、HTTPS 和 SOCKS 5，可带用户名和密码；在每个监控项上设置，而不是从共用的列表里选（[代理、客户端证书、OAuth 2 和 NTLM](../guide/monitoring.md#http-options)） |

### 通知 {#notifications}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 大量通知服务 | 部分 | 58 种：带签名的 webhook；Slack、Discord、Telegram、Microsoft Teams、Google Chat、Mattermost、Rocket.Chat、Zulip、Webex、Flock、Stackfield 和 Bitrix24；经 SMTP、Mailgun、SendGrid、Resend 和 Brevo 发送的邮件；飞书（以及 Lark）、钉钉、企业微信、KOOK、Server酱、PushPlus 和 PushDeer；Pushover、Pushbullet、Pushsafer、Bark、ntfy、Gotify、gorush、Techulus Push、Apprise API 和 Home Assistant；Matrix、Signal、Threema、LINE、OneBot（QQ）、Whapi.Cloud 和 WAHA（WhatsApp）；PagerDuty、Opsgenie、Splunk On-Call、Grafana OnCall、GoAlert、PagerTree、SIGNL4、Squadcast、Alerta 和 Keep，恢复时关闭触发时打开的事件；以及经 Twilio、seven.io、46elks、Octopush、SMSC 和 SMSEagle 发送的短信。Uptime Kuma 有约 90 种（[通知渠道](../guide/monitoring.md#channels)） |
| **测试**按钮 | 是 | 按表单当前的内容发送，不必先保存（[通知渠道](../guide/monitoring.md#channels)） |
| 默认渠道，以及把一个渠道加到所有监控项 | 是 | [通知渠道](../guide/monitoring.md#channels) |
| 自定义消息模板 | 是 | 每个渠道一个标题和一个正文，用占位符或 Go 模板，在渠道表单里预览；函数只有一小组安全的，不是 LiquidJS（[消息模板](../guide/monitoring.md#message-templates)） |

### 状态页 {#status-pages}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 多个公开状态页 | 是 | 每页都有 90 天历史和每个组件最近 30 分钟（相当于 Uptime Kuma 最近的心跳）、JSON 和 Atom 订阅（[定义你自己的页面](../guide/status-pages.md#define-your-own-page)） |
| 状态页使用独立域名 | 是 | [独立域名](../guide/status-pages.md#a-host-of-its-own) |
| 监控项放在分组标题下 | 是 | [管理组件](../guide/status-pages.md#manage-components) |
| logo、描述和页脚 | 是 | logo 是一个 `https` 地址，不能上传（[定义你自己的页面](../guide/status-pages.md#define-your-own-page)） |
| 置顶公告和事故 | 是 | 事故来自告警，以 `public:` 开头的备注作为进展（[事件与进展](../guide/status-pages.md#incidents-and-updates)） |
| 每个监控项旁显示证书到期时间 | 是 | `show_cert_expiry`（[定义你自己的页面](../guide/status-pages.md#define-your-own-page)） |
| 页面上显示维护 | 是 | [维护](../guide/status-pages.md#maintenance) |
| 自定义 CSS | 是 | 只作用于一个页面及其事故页；可以改变任何样式，但不能加载任何东西，所以不能用别处的字体或图片（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| 页面在浏览器里自动刷新 | 是 | 每 5 分钟，或按 `refresh_seconds`，不整页刷新（[在浏览器中](../guide/status-pages.md#in-the-browser)） |
| 统计分析，以及不让搜索引擎收录 | 是 | Plausible、Umami、Matomo 或 Google Analytics，页面的安全策略只放行这一个服务；`noindex` 让搜索引擎不收录（[在浏览器中](../guide/status-pages.md#in-the-browser)） |

### 维护和徽章 {#maintenance-and-badges}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 手动维护和一次性窗口 | 是 | [维护](../guide/monitoring.md#maintenance) |
| 按星期、按每月的日期或按 cron 重复，可设时区 | 是 | [维护](../guide/monitoring.md#maintenance) |
| 每隔若干天重复 | 是 | `interval`，1 到 365 天，在某个时区的某个时刻开始（[维护](../guide/monitoring.md#maintenance)） |
| 状态、可用率、响应时间和证书到期的徽章 | 是 | 可用率有 24 小时、7 天、30 天、一年，也可任选一年以内的时段；响应时间有最近一次的和平均的；还有证书和域名的剩余天数（[徽章](../guide/monitoring.md#badges)） |
| 在徽章地址里设样式、文字和颜色 | 是 | shields.io 的四种样式，以及 `label`、`labelColor` 和 `color`（[徽章](../guide/monitoring.md#badges)） |

### 控制台 {#the-console}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带心跳条和 24 小时可用率的监控项列表 | 是 | [监控与状态页](../guide/console.md#monitors-and-status-pages) |
| 搜索，按状态和标签筛选 | 是 | 也能按类型筛选；故障和部分故障的在前，已暂停的在后，和 Uptime Kuma 的排序一样（[监控与状态页](../guide/console.md#monitors-and-status-pages)） |
| 批量暂停、恢复和删除监控项 | 是 | [监控与状态页](../guide/console.md#monitors-and-status-pages) |
| 克隆监控项 | 是 | 得到一份暂停状态的副本（[添加监控](../guide/monitoring.md#add-an-http-monitor)） |
| 响应时间图，以及 24 小时、30 天和一年的可用率 | 是 | 响应时间按检测点分线（[监控与状态页](../guide/console.md#monitors-and-status-pages)） |
| 监控项的事件 | 是 | 状态变化及其原因（[监控与状态页](../guide/console.md#monitors-and-status-pages)） |
| 深色主题 | 是 | 浅色、深色或跟随系统（[运维控制台](../guide/console.md)） |
| 多种语言 | 部分 | 英文和中文 |
| 在手机上使用 | 是 | [页面](../guide/console.md#the-pages) |

### 登录、API 和数据 {#sign-in-api-and-data}

| Uptime Kuma 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带两步验证的登录 | 是 | 多人、分角色；Uptime Kuma 只有一个用户（[两步验证](../guide/people.md#two-factor-sign-in)） |
| API 密钥 | 是 | 带权限范围和有效期的令牌，可用完整的 REST API 和 MCP（[权限范围](../reference/api.md#scopes)） |
| Prometheus 指标 | 是 | 每个监控项的状态、响应时间、可用率和到期时间在 `/metrics` 上，各检测点的结果在 VictoriaMetrics 里，可用 PromQL 查询（[指标与告警规则](../reference/metrics.md)） |
| 把登录交给反向代理，或关闭登录 | 有意不做 | 人只用 Beacon 自己的账号登录（[邀请你的团队](../guide/people.md)） |
| SQLite，或数据库服务器 | 是 | SQLite，或 [PostgreSQL](../self-hosting/postgres.md)（不是 MariaDB） |
| 设置历史保留多久 | 部分 | 在 VictoriaMetrics 上设置（参考部署为 400 天），不在控制台里（[备份与恢复](../self-hosting/backup.md)） |
| 清除监控项的统计数据 | 是 | Beacon 保存的可用率、最近检测和状态变化；检测点写入 VictoriaMetrics 的结果保留（[添加监控](../guide/monitoring.md#add-an-http-monitor)） |
| 导出和导入监控项 | 是 | YAML 文件，可以先试运行（[文件的导入与导出](../guide/monitoring.md#files-import-and-export)） |

## 跳板机：JumpServer {#the-bastion-jumpserver}

Beacon 的跳板机做 SSH，另为网络设备提供 Telnet。它用五分钟有效的证书连机器，所以不保存机器密码；Telnet 设备自己的登录信息由它加密保存并用来登录，从不显示。它没有审批流程（[目标](goals.md#not-doing)），并且记录人和 Agent 做了什么，而不是拦下他们：没有命令过滤、会话锁定、剪贴板控制和水印，访问规则只说谁能用什么，不逐个动作授权。最大的差别是 JumpServer 的其他协议和工单。

### 机器 {#machines}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 嵌套的分组树 | 是 | [账号、分组和访问规则](../guide/machines.md#access-rules) |
| 标签 | 是 | [账号、分组和访问规则](../guide/machines.md#access-rules) |
| 一台机器多个账号 | 是 | [账号、分组和访问规则](../guide/machines.md#access-rules) |
| 连通性测试 | 是 | 在机器页面检测一台，或在表格里勾选多台一次检测，每个结果附一句说明；Beacon 还大约每五分钟检查每台机器，保存最近一次的结果和时间，显示在**连通性**列里，并可筛选（也能只看有账号失败的机器），就像 JumpServer 的资产列表那样。也按账号检查，就像 JumpServer 的账号那样：在机器页面检查一个账号或每个账号，设置后 Beacon 自己的检查也逐个检查每个账号，保存每个账号最近的结果和 30 天内的状态变化历史（[检查机器 SSH](../guide/machines.md#check-machine-ssh)） |
| 批量操作资产 | 是 | 在表格里勾选的机器可以一起放入或移出分组、添加或去掉标签或账号、设置或清空备注、移除，或各开一个终端标签页；一次调用完成，每台机器单独检查、单独记录（[账号、分组和访问规则](../guide/machines.md#access-rules)） |
| 跳板机直接连不到的网络里的机器 | 是 | 网关：Beacon 能连上的一台机器像 `ssh -J` 一样为同一网络中的其他机器转接 SSH，这一跳用 Beacon 自己的证书，只需要对目标机器的访问；只有一跳，不能串联（[经网关的机器](../guide/machines.md#machines-behind-a-gateway)）。或者每台机器各自用 `ssh -R` 连出来（[NAT 后面的机器](../guide/machines.md#machines-behind-nat)） |
| 从文件批量导入机器 | 是 | CSV 文件，添加之前先逐行检查；在控制台、用 `beacon machine import` 和通过 REST（[从文件导入机器](../guide/machines.md#import-machines)） |
| 组织：各有自己的机器和人员 | 否 | 一个 Beacon 只有一个团队 |
| 收藏机器 | 是 | 星标，**收藏**排在机器树和终端树的最前面（[页面](../guide/console.md#the-pages)） |

### 账号 {#accounts}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 为每个机器账号保存密码和密钥，推送和轮换 | 有意不做 | 机器信任 Beacon 的证书颁发机构，每次连接拿到一张五分钟有效的证书，所以没有要保存或轮换的东西（[目标](goals.md#design-goals)第 7 条） |
| 发现机器上的账号 | 是 | 机器页面上的**发现账号**列出机器上已有的用户，以它的默认账号在一个和任何命令一样留有记录的会话里读取（`getent passwd`，或 macOS 的目录服务，或 `/etc/passwd`）；系统自己的用户（低于机器在 `/etc/login.defs` 里的 `UID_MIN`）要求时才列出，已是账号的会标出来；勾选的用户在一次留有记录的修改里添加为它的账号。不收集任何密钥：Beacon 用自己的证书登录，由机器自己的 sshd 决定。REST 和 `list_machines` 也能做（[发现账号](../guide/machines.md#discover-accounts)） |
| 在机器上创建账号 | 是 | **替我设置**用 root 或能 sudo 的登录信息登录一次，核对已固定的主机密钥后执行这些命令；也可以由人自己执行（[添加机器](../guide/machines.md#add-a-machine)） |
| 账号模板 | 是 | 一个机器账号（名称和备注）只描述一次，一次性添加到勾选的机器、某个分组或某个标签的机器，每台机器单独检查、单独记录；模板列出有它这个账号的机器，移除模板不会去掉这些账号。模板里没有密钥：机器信任 Beacon 的证书颁发机构（[账号模板](../guide/machines.md#account-templates)） |
| 连接时临时指定账号，或用与本人同名的账号 | 否 | 只能用为这台机器列出的账号 |

### 授权 {#authorisation}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 从人和用户组到机器（按名字、分组或标签）的规则，带账号和有效期 | 是 | Agent 和令牌也可以是规则的对象；规则让它的对象以 Beacon 提供的各种方式使用它选中的机器（[访问规则](../reference/permissions.md#access-rules)） |
| 规则上的动作：连接、上传、下载、删除、分享 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |
| 用户组 | 是 | [用户组](../guide/console.md#groups) |
| 谁能到达一台机器 | 是 | `beacon machine who` 和机器页面；反过来，一个人、Agent 或令牌能访问什么，在**授权规则**页和 `beacon access reach` 里查看（[账号、分组和访问规则](../guide/machines.md#access-rules)） |
| 是否允许复制粘贴 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |
| 按地址或时段限制登录 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |

### 连接方式 {#connecting}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 网页终端 | 是 | [页面](../guide/console.md#the-pages) |
| SSH 登录跳板机，有机器菜单 | 是 | 用自己的名字登录就会出现菜单（[账号、分组和访问规则](../guide/machines.md#access-rules)） |
| 经跳板机用 SFTP、scp 和 rsync | 是 | [让 Agent 连上来](../guide/machines.md#let-the-agent-connect) |
| 端口转发 | 是 | `ssh -L`（[连数据库](../guide/machines.md#databases)） |
| 用自己的 SSH 客户端 | 是 | 用在 Beacon 登记过的密钥，或者用连接令牌：在控制台为一台机器的一个账号生成的密码，`ssh`、`sftp`、`scp`、`rsync` 和任何 SSH 客户端都能用它登录，可以只用一次或最多 100 次，最长 24 小时；它结束或被撤销时，它打开的连接随之关闭（[以自己的身份连接](../guide/machines.md#connect-as-yourself)、[用令牌连接](../guide/machines.md#connect-with-a-token)） |

### 网页终端和文件 {#web-terminal-and-files}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 多标签，旁边是机器树 | 是 | [页面](../guide/console.md#the-pages) |
| 文件管理：上传、下载、重命名、删除、新建文件夹 | 是 | 基于 SFTP，每个操作都是一条文件传输记录；一次上传多个文件（选择或拖入），各自显示进度；就地编辑文本文件，保留差异；目录可以下载为一个 `.tar.gz`，也可以在说明其中有多少项之后连同内容一起删除；可以修改权限；文件可以移到其他目录。一次打开文件管理是一个会话，和 JumpServer 一样（[页面](../guide/console.md#the-pages)） |
| 字号和终端主题 | 是 | 字号、字体（控制台的等宽字体或另外七种，需已安装）和六种主题（跟随控制台、深色、浅色、Solarized 深色和浅色、高对比度），保存在个人账号里，每个标签页和浏览器都一样（[各个页面](../guide/console.md#the-pages)） |
| 共享在线会话，让别人也能输入 | 是 | 共享给某个人，或做成任何已登录用户都能用的链接，用于观看或观看并输入，最长 24 小时；加入的人能看到还有谁在会话里，会话自己的使用者可以移除他们或结束共享。共享永远不会给任何人超出其自身权限的访问，录像会写明每段输入是谁打的（[会话、命令和传输](../guide/machines.md#sessions)） |
| 同时向多个会话输入 | 是 | **在所有标签页输入**，上方有横幅；每个会话各自检查、各自记录（[页面](../guide/console.md#the-pages)） |
| 分屏 | 是 | **并排**：同时显示两个会话（[页面](../guide/console.md#the-pages)） |
| 选中即复制、右键粘贴、快捷键和全屏 | 是 | 选中即复制和右键粘贴是保存在本人账号里的选项；Alt+Shift+方向键和数字键切换标签页；标签页可以复制和重命名；终端和它的标签页可以铺满屏幕（[页面](../guide/console.md#the-pages)） |
| 水印 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |

### 会话 {#sessions}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在线会话，可实时查看，可带理由断开 | 是 | [会话、命令和传输](../guide/machines.md#sessions) |
| 回放和下载录像 | 是 | asciicast v3，可按 0.5× 到 8× 播放，可按文字查找命令并从那里播放（[会话页面及其回放](../guide/console.md#the-sessions-page-and-its-replay)） |
| 录像存到 S3 兼容存储 | 是 | `ssh.recordings: s3`（[SSH 通道](../reference/config.md#the-ssh-channel)） |
| 设置会话保留多久 | 是 | `ssh.keep`，默认 180 天（[SSH 通道](../reference/config.md#the-ssh-channel)） |
| 锁定一个会话，之后再放行 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |

### 命令和文件 {#commands-and-files}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 带退出码和风险等级的命令记录，可跨会话搜索 | 部分 | `ssh host command`、工具和作业的记录是准确的。Beacon 保管登录凭据的数据库上的每条语句或命令也有记录，带着它的行数、文档数或回复类型，或者它的错误，以及耗时；经转发以明文发往机器上 PostgreSQL 或 MySQL 端口的 SQL 语句也有记录。没有风险等级：Beacon 不给任何命令打标记。在 shell 里，退出码要 bash 4.4 及以上；在 shell 启动的程序里输入的行（`sudo -i`、嵌套的 `ssh`）只在录像里。每条记录都能打开查看 Beacon 记下的输出（[会话、命令和传输](../guide/machines.md#sessions)） |
| 拒绝、告警或放行的命令过滤 | 有意不做 | Beacon 记录每条命令和每个会话，而不是拦下它们；能到达哪里，由谁能用什么决定（[目标](goals.md#design-goals)第 6 条） |
| 文件传输记录 | 是 | SFTP 操作、`scp` 和 `rsync` 拷贝、文件工具；用其他命令传的文件只在录像里（[会话、命令和传输](../guide/machines.md#sessions)）。写入的文件保留修改前后的 SHA-256，文本文件还有差异（[文件变成了什么](../guide/reconstruct.md#files)） |
| 命令等人审批后再执行 | 有意不做 | 没有审批流程（[目标](goals.md#not-doing)） |

### 作业 {#jobs}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 在多台机器上同时执行一条命令 | 是 | 每次 10 台，每台都是一次有记录的会话；`run_command` 可以在后台执行（[会话、命令和传输](../guide/machines.md#sessions)） |
| Ansible playbook | 部分 | 人和 Agent 经 SSH 通道运行自己的 `ansible` 和 `ansible-playbook`，用 Beacon 给出的清单，列出他们能到达的机器，按机器分组和标签分组（`GET /api/v1/machines?format=ansible`，或 `list_machines`）。每个任务都是一个记录在案的会话，每条命令一条记录，每个拷贝的文件一条传输记录，并关联到 `BEACON_RUN` 指明的运行。Beacon 自己不保存、也不运行 playbook：没有 playbook 库，也不能从控制台发起运行（[通过 Beacon 运行 Ansible](../guide/machines.md#ansible)） |
| 定时和周期作业 | 是 | 按时区的 cron，或每隔若干分钟；每次运行都是一个作业，以创建者的身份运行（[定时作业](../guide/machines.md#scheduled-jobs)） |
| 把一个文件分发到多台机器 | 是 | 经 SFTP，每台机器都按访问规则检查并留下记录（[向多台机器发送文件](../guide/machines.md#send-a-file)） |

### 日志、登录和审批 {#logs-sign-in-and-approvals}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| 登录日志，成功和失败的都有 | 是 | 控制台、OAuth 和 SSH（[会话与登录日志](../guide/people.md#sessions-and-the-sign-in-log)） |
| 谁改了什么的操作日志 | 是 | 哈希链（[审计日志记谁的名字](../guide/people.md#who-the-audit-log-names)） |
| 列出和结束人的登录会话 | 是 | [会话与登录日志](../guide/people.md#sessions-and-the-sign-in-log) |
| 把日志导出成文件 | 是 | 会话、命令记录、文件传输、登录日志和审计日志上的**导出 CSV**：筛选选中的内容，最多 10,000 行，并防范电子表格公式；脚本在同样的端点上加 `format=csv`（[CSV 导出](../reference/api.md#csv-exports)）。一段时间或一次 Agent 运行的时间线可以导出为一个事件包：录像、文字记录、命令输出、差异，以及带到签名检查点的哈希链的审计条目，每个文件附 SHA-256（[导出事件包](../guide/reconstruct.md#export)） |
| 两步验证（TOTP），管理员可以强制要求 | 是 | 发到邮箱的验证码也算（[两步验证](../guide/people.md#two-factor-sign-in)、[邮箱验证码](../guide/people.md#email-codes)） |
| 通行密钥 | 是 | 只用通行密钥即可登录，算作两步都已完成；通行密钥或安全密钥也可以作为第二步；浏览器可以记住 30 天（[通行密钥和安全密钥](../guide/people.md#passkeys)） |
| 短信和 RADIUS | 否 | |
| LDAP、Active Directory、OIDC、SAML、CAS，以及飞书、钉钉或企业微信登录 | 有意不做 | 人只用 Beacon 自己的账号登录（[邀请你的团队](../guide/people.md)） |
| 工单：申请权限、确认登录 | 有意不做 | 没有审批流程（[目标](goals.md#not-doing)） |

### 其他协议 {#other-protocols}

| JumpServer 有的 | Beacon | 说明 |
| --- | --- | --- |
| SSH 和 SFTP | 是 | [给 Agent 一台机器](../guide/machines.md) |
| 数据库 | 部分 | PostgreSQL、MySQL（也包括 MariaDB）、SQL Server、MongoDB 和 Redis，由 Beacon 密封保管登录凭据：人和 Agent 经 SSH 通道用自己的客户端（`ssh -L` 到数据库的名称：`psql`、`mysql`、`sqlcmd`、`mongosh`、`redis-cli`，不要密码）、用 `run_command`，或者在控制台的执行面板（**数据库**）使用它们，从不持有密码。Beacon 负责登录，服务器要求时到服务器走 TLS，从它自己的主机出发或经一台机器；每次连接记录成可以回放、实时观看和结束的会话，每条语句或命令连同它的行数、文档数或回复类型，或者它的错误，以及耗时都有记录，Beacon 执行的语句还保留结果；从不记录密码、语句绑定的参数和 Redis 命令写入的值。访问规则可以选中数据库和它们的账号。不支持 Oracle、ClickHouse 或其他引擎的协议；MongoDB 和 Redis 只作为单台服务器，不支持副本集、分片或 Redis Cluster（[数据库](../guide/databases.md)） |
| RDP 和 VNC | 有意不做 | 不做远程桌面（[目标](goals.md#not-doing)） |
| Kubernetes | 是 | Beacon 保管凭据的集群，人和 Agent 通过 Beacon 用 `kubectl` 使用，自己从不持有凭据；人也可以在控制台里使用：按类型列出它的对象，对象的 YAML 可以编辑、删除、伸缩或重启，Pod 的日志可以持续跟随和下载，还有 Pod 里的网页终端，以及 Pod 的文件：列目录、下载和上传（由 Beacon 在容器里运行命令完成，和 `kubectl cp` 一样；没有 shell 的容器不行）。无论来自哪里，每个请求都连同元数据写入审计，写操作的请求体也保留（Secret 的值被遮蔽）；exec 和 attach 记录成会话，可以回放、实时观看和结束；端口转发也有记录。访问规则像选中机器一样选中集群，可选模拟身份，让集群自己的 RBAC 生效；集群内部没有规则（那是它的 RBAC 的事）。`kubectl port-forward` 的端口不会被记录（[Kubernetes 集群](../guide/kubernetes.md#console)） |
| Telnet | 是 | 人和 Agent 都能用：浏览器终端、经通道的 `ssh`、`run_command` 和作业，通过地址或网关访问。Beacon 用它为账号保存的设备登录信息登录，谁都读不回来，任何记录里都没有，就像 JumpServer 填入保存的账号一样；没有保存时，由人在设备提示符处登录。和 SSH 会话一样录制、回放、实时观看、共享和结束，输入的每一行都是一条命令记录。设备不报告退出码，也没有文件（[Telnet 设备](../guide/machines.md#telnet-devices)） |
| Web 应用 | 否 | |

## 密码库：Vaultwarden 和 Bitwarden {#the-vault-vaultwarden-and-bitwarden}

Beacon 的密码库沿用 Bitwarden 的模型，有两处有意的不同：Beacon 的服务器能解密条目，这样 Agent 才能用密钥却看不到它；Beacon 没有策略，因为它保管凭据并记录它们的使用，而不管制这种使用（[安全](../guide/vault.md#security)）。最大的差距是 Bitwarden 周边的那些应用。

### 条目 {#items}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 登录：用户名、密码、TOTP 密钥和网址 | 是 | [存放什么](../guide/vault.md#items) |
| 把登录的网址与网页匹配 | 是 | 与 Bitwarden 相同的六种匹配方式，按公共后缀列表取基础域名，以及等效域名：Bitwarden 的知名分组（每个人都可以排除）和自己的分组（[地址如何匹配](../guide/vault.md#matching)） |
| 安全笔记、银行卡、身份和 SSH 密钥 | 是 | 另有 Bitwarden 没有的 API 凭据（[存放什么](../guide/vault.md#items)） |
| 自定义字段 | 是 | 文本、隐藏、是/否和关联字段，浏览器扩展会填写关联字段（[存放什么](../guide/vault.md#items)） |
| 密码历史 | 是 | 最近五个（[存放什么](../guide/vault.md#items)） |
| 打开条目时再次输入密码 | 是 | “重新验证”（[存放什么](../guide/vault.md#items)） |
| 克隆条目 | 是 | 复制你能看到的全部内容，密钥按查看密钥的规则复制；从不复制附件（[克隆条目](../guide/vault.md#clone)） |
| 在登录里保存通行密钥 | 是 | ES256 通行密钥，通过浏览器扩展代替浏览器自己的验证器创建和使用；私钥留在 Beacon 中由它签名，只随有密码保护的导出离开（[通行密钥](../guide/vault.md#passkeys)） |

### 整理 {#organising}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 文件夹 | 是 | 每人自己的，像 Bitwarden 那样按名称嵌套（`Work/Clients`）（[回收站、文件夹和收藏](../guide/vault.md#organise)） |
| 收藏 | 是 | 每人自己的，共享条目也可以收藏（[存放什么](../guide/vault.md#items)） |
| 回收站，30 天后清空，可以恢复 | 是 | [回收站、文件夹和收藏](../guide/vault.md#organise) |
| 归档：不出现在列表、搜索和自动填写里 | 是 | 每个人自己的，和收藏一样，共享条目也可以归档（[回收站、文件夹和收藏](../guide/vault.md#organise)） |
| 搜索 | 是 | 按名称、用户名、网址等摘要；不搜笔记（[在控制台里](../guide/vault.md#in-the-console)） |
| 按列排序列表 | 是 | 按名称、所在位置和最后修改时间，浏览器会记住选择（[在控制台里](../guide/vault.md#in-the-console)） |
| 一次处理多个条目 | 是 | 移到文件夹、分配到集合或移出集合、归档、移入回收站、恢复和永久删除，每个条目都按单独操作时的规则检查（[回收站、文件夹和收藏](../guide/vault.md#organise)） |

### 共享 {#sharing}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 集合 | 是 | [个人密码库和集合](../guide/vault.md#sharing) |
| 嵌套集合 | 是 | 和 Bitwarden 一样按名称嵌套（`Ops/Databases` 在 `Ops` 下面），每个集合保留自己的成员和权限（[个人密码库和集合](../guide/vault.md#sharing)） |
| 用户组 | 是 | [个人密码库和集合](../guide/vault.md#sharing) |
| 集合权限 | 是 | 只看不含密码、查看、编辑和管理（[个人密码库和集合](../guide/vault.md#sharing)） |
| 角色：所有者、管理员、经理、用户、自定义 | 部分 | Beacon 的所有者和密码库管理员（所有者指定的人或组）管理所有集合，集合上的 `manage` 大致相当于经理；没有自定义角色（[个人密码库和集合](../guide/vault.md#sharing)） |
| 策略，包括主密码要求 | 有意不做 | Beacon 保管凭据并记录它们的使用，不管制人们怎样使用它们（[安全](../guide/vault.md#security)） |
| 事件日志 | 是 | 每次查看、复制、使用、导出、授权和修改，都在审计日志和条目的历史里（[安全](../guide/vault.md#security)） |
| 管理员帮人恢复账号 | 是 | 所有者生成一个重置密码的链接；因为服务器持有密钥，密码库照样能读（[密码](../guide/people.md#passwords)） |
| 多个组织 | 否 | 一个 Beacon 只有一个团队 |

### 生成器和 TOTP {#generator-and-totp}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 密码和密码短语 | 是 | [生成器和 TOTP](../guide/vault.md#generator) |
| 倒计时的 TOTP 验证码，支持 SHA-1、SHA-256 或 SHA-512 和 `otpauth://` 地址 | 是 | [生成器和 TOTP](../guide/vault.md#generator) |
| 生成用户名：随机单词、加号邮箱地址或全收邮箱地址 | 是 | [生成器和 TOTP](../guide/vault.md#generator) |
| 来自转发服务（SimpleLogin、addy.io 等）的邮箱别名 | 部分 | SimpleLogin、addy.io、Firefox Relay、Fastmail 和 Forward Email；没有 DuckDuckGo（它没有公开的 API），也不支持自建服务器（[生成器和 TOTP](../guide/vault.md#generator)） |
| 生成过的密码的历史 | 是 | 最近复制或使用过的 20 个值，只保存在浏览器标签页里（[生成器和 TOTP](../guide/vault.md#generator)） |
| 从二维码读取 TOTP 密钥 | 是 | 在条目表单中粘贴、拖入或选择图片，或在浏览器扩展中扫描页面，都在浏览器中读取（[生成器和 TOTP](../guide/vault.md#generator)） |

### Send、紧急访问和附件 {#send-emergency-access-and-attachments}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 文本 Send：在浏览器里加密，可设密码、查看次数上限、过期和删除日期，可隐藏发送人、在点击显示前隐藏文本，并可加私人备注 | 是 | [Send](../guide/vault.md#send) |
| 文件 Send | 是 | 和文本一样在浏览器中加密，最大 100 MiB，所有者可以放宽（[Send](../guide/vault.md#send)） |
| 编辑 Send，再次复制它的链接 | 部分 | 设置可以修改而不动内容；链接只能在创建它的浏览器里再次复制，那个浏览器用自己的密钥包裹保存 Send 的密钥，因为 Beacon 没有一把属于此人、服务器又读不到的密钥（[Send](../guide/vault.md#send)） |
| 紧急访问：有等待期，可批准或拒绝 | 是 | 授权人通过告警群聊、密码库上方的提示和邮件得知（[紧急访问](../guide/vault.md#emergency-access)） |
| 紧急接管 | 部分 | 把授权人的个人条目移给联系人；不移交账号本身（[紧急访问](../guide/vault.md#emergency-access)） |
| 附件，有大小上限 | 是 | 在服务器上加密（[附件](../guide/vault.md#attachments)） |

### 导入和导出 {#import-and-export}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 从其他密码管理器导入 | 是 | 三十九种格式，每种都按 Bitwarden 的读法读取：Bitwarden 的 JSON（以及带附件的 zip）和 CSV；1Password 的 1PUX（导入到集合时，每个保险库成为一个集合）、1PIF 和 CSV；Dashlane 的整个 CSV 导出；Proton Pass 的 JSON 和 CSV；LastPass、Passbolt、NordPass、Keeper、RoboForm、Zoho Vault、mSecure、Avira、True Key、Myki、Buttercup、Padlock、Codebook、LogMeOnce、Delinea Secret Server 和 Netwrix Password Secure 的 CSV；Enpass、Psono、Password Boss 和 Passman 的 JSON；KeePass 2 和 1.x、SafeInCloud、Sticky Password、Password Depot 和 Password Safe 的 XML；KeePassXC 和 KeePassX 的 CSV；卡巴斯基的文本导出；以及 Chrome、Edge、Firefox、Safari 和 Apple 密码的 CSV。Bitwarden 还能直接读 KeePass 的 `.kdbx`、Keeper 的 JSON 和 Enpass 的 CSV（Beacon 读这几家的其他导出），以及十来个小众或已停止服务的密码管理器的文件（[导入和导出](../guide/vault.md#import-export)） |
| 导出 | 是 | Bitwarden 的 JSON 格式（明文或加密）和它的 CSV（[导入和导出](../guide/vault.md#import-export)） |
| 导出整个组织的条目 | 是 | 所有者一次导出全部集合，或导出单个集合（[导入和导出](../guide/vault.md#import-export)） |

### 安全报告 {#reports}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 通过 Have I Been Pwned 查泄露的密码 | 是 | 由所有者开启（[安全报告](../guide/vault.md#reports)） |
| 重复和弱密码，以及不安全的网站 | 是 | 另有一年没改过的密码（[安全报告](../guide/vault.md#reports)） |
| 没开两步登录的网站 | 是 | 名单取自 2fa.directory，由所有者开启（[安全报告](../guide/vault.md#reports)） |
| 某个邮箱地址的数据泄露报告 | 是 | 查询 Have I Been Pwned，需要所有者提供 API 密钥；列出最该修改的登录（[安全报告](../guide/vault.md#reports)） |

### 两步验证 {#two-factor-sign-in}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 验证器应用的验证码，带恢复码 | 是 | [两步验证](../guide/people.md#two-factor-sign-in) |
| 安全密钥（WebAuthn），包括经 FIDO2 使用的 YubiKey | 是 | 也支持通行密钥，它还能单独完成登录；不验证证明（attestation）（[通行密钥和安全密钥](../guide/people.md#passkeys)） |
| 邮箱验证码 | 是 | 六位数字发到已确认的地址，十分钟内有效，需要设置邮件服务器（[邮箱验证码](../guide/people.md#email-codes)） |
| YubiKey OTP 和 Duo | 否 | |
| 记住设备 | 是 | 30 天，仍要输入密码；在我的账号里列出并可忘记（[记住此设备](../guide/people.md#remember-this-device)） |

### 应用和填写 {#apps-and-filling}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 网页版密码库 | 是 | [在控制台里](../guide/vault.md#in-the-console) |
| 浏览器扩展 | 部分 | 支持 Chrome、Edge 和 Firefox，每个发布版都附带打包好的 zip；不在浏览器的应用商店里，也没有 Safari 版（[安装](../guide/vault.md#browser-install)） |
| 列出、复制和填写当前网页的登录，有快捷键和登录框里的图标 | 是 | [使用](../guide/vault.md#browser-use) |
| 提示保存新登录，或更新改过的密码 | 是 | 打开后在网页中显示提示条；登录时能否判断密码已更改，取决于你是否在 15 分钟内输入过 Beacon 密码（[使用](../guide/vault.md#browser-use)） |
| 网页加载时自动填写 | 是 | 默认关闭，附有 Bitwarden 的警告；只填写 `https` 网页唯一的那个登录，且它保存的正是该网页的主机（[使用](../guide/vault.md#browser-use)） |
| 一段时间后锁定密码库，用 PIN 或生物识别解锁 | 是 | 控制台闲置 1 分钟到 4 小时后锁定，或在浏览器重启时锁定，用密码和验证码解锁，也可以用通行密钥（指纹、面容或设备 PIN）解锁；扩展取密钥需要在 15 分钟内登录过（[锁定](../guide/vault.md#lock)） |
| 命令行 | 部分 | 只能在主机上：导入和导出集合，以及清理；Agent 改用 REST 和 MCP（[命令行](../guide/vault.md#cli)） |
| 桌面应用 | 否 | |
| 手机应用，在其他应用里填写 | 否 | |
| 离线使用密码库 | 否 | |

### 管理和加密 {#administration-and-encryption}

| Bitwarden 有的 | Beacon | 说明 |
| --- | --- | --- |
| 管理人员：邀请、停用、登出、重置两步验证 | 是 | [邀请成员](../guide/people.md#invite-people) |
| 邮件邀请和通知 | 是 | 经所有者设置的邮件服务器：邀请和重设密码链接发到邮箱地址；新的登录、密码和两步验证的变化、密钥和紧急访问的通知，只发到已确认的地址（[邮件](../guide/people.md#email)） |
| 端到端加密：服务器从不接触密钥 | 有意不做 | Beacon 的服务器能解密条目，这样它才能替不许看到密钥的 Agent 发出 API 凭据的请求（[安全](../guide/vault.md#security)）。Send 是例外 |

## 只有 Beacon 做的 {#what-only-beacon-does}

这三个产品都不做下面这些：

- **Agent 是用户。** Agent 有自己的身份，代表一个人行事，能做的从不超过那个人的角色允许的，每个请求都重新读取。它通过浏览器登录 MCP，或者持有带权限范围和有效期的令牌。它和人走同一条 SSH 通道上机器，不拿机器密钥，它做的每件事都记在 `人 / Agent` 名下（[Agent](../guide/people.md#agents)、[给 Agent 一台机器](../guide/machines.md)）。
- **多个检测点，还有原因。** 监控项从你选的检测点检测。至少两个检测点失败、且占正在上报的检测点的一半以上，或者唯一在上报的检测点失败时，它才算故障；所以多个检测点里有一个网络不好，不会吵醒任何人。每次失败的检测都留下原因：`dns`、`connect`、`tls`、`timeout`、`http_status`、`keyword` 等。Uptime Kuma 只从它运行的那一个地方检测（[监控什么时候算故障](../guide/monitoring.md#evaluation)、[检测为什么失败](../guide/monitoring.md#reasons)）。
- **能用密钥，看不到它。** 对 API 凭据有 `use` 授权的 Agent，经 Beacon 发出请求。Beacon 把密钥放进请求头，再从响应里去掉（[Agent：能用，看不到](../guide/vault.md#agents)）。
- **一条时间线。** 一次调用 `get_alert`，按时间顺序返回告警及各检测点的结果、它之前的变更、被叫醒的 Agent、它的机器上的会话和命令，以及人和 Agent 留下的备注（[证据](../guide/on-call.md#the-evidence)）。
- **在聊天里处理告警。** 值班人员用飞书、Telegram 或 Slack 里告警消息上的按钮认领和静默告警，Beacon 不需要公网地址就能收到，别人点了没用：每次点击都会核对是不是值班人员，并连同点击的人记入审计日志。Uptime Kuma 的通知只负责告知（[在聊天里处理告警](../guide/monitoring.md#chat-actions)）。

## 已知差距 {#known-gaps}

上面所有标为“部分”或“否”的行，集中在这里。

**监控，对比 Uptime Kuma：**

- 部分：JSON 查询（点分路径，不是 JSONata）；gRPC（只调用健康检查服务）；Kafka（不能用 AWS IAM 登录）；游戏服务器（五种协议：Minecraft Java 版和基岩版、Source、id Tech 3、FiveM）；通知服务（58 种，对方约 90 种）；语言（英文和中文）；历史保留多久（在 VictoriaMetrics 上设置）。

**跳板机，对比 JumpServer：**

- 部分：命令记录（退出码要 bash 4.4，程序里输入的行只在录像里，没有风险等级）；数据库（PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis，都只作为单台服务器；不支持 Oracle 和 ClickHouse）；Ansible（经通道运行你自己的 `ansible-playbook`；控制台不保存也不运行 playbook）。
- 否：组织；连接时指定账号；短信和 RADIUS；Web 应用。

**密码库，对比 Vaultwarden 和 Bitwarden：**

- 部分：角色（没有自定义角色）；转发服务的邮箱别名（没有 DuckDuckGo，不支持自建服务器）；紧急接管（移交条目，不是账号）；再次复制 Send 的链接（只能在创建它的浏览器里）；浏览器扩展（不在应用商店，没有 Safari 版）；命令行（只能在主机上）。
- 否：多个组织；YubiKey OTP 和 Duo；桌面和手机应用；离线使用密码库。

## 怎样核对 {#how-to-check}

每个部分的代码都在仓库里，测试就在旁边：

| 部分 | 代码 | 先读这些测试 |
| --- | --- | --- |
| 监控项及其判定 | `internal/monitor`、`internal/monitors`、`internal/probe` | `TestQuorumOfLocations`、`TestDownAfterRetriesUpOnFirstSuccess`、`TestUpsideDownPauseMaintenance`、`TestClearStats` |
| Docker 主机 | `internal/catalog`（`docker.go`）、`internal/monitor`（`docker.go`）、`internal/probe`（`docker.go`） | `TestDockerHost`（用 TLS 和客户端证书、通过 TCP 访问的假 Engine）、`TestDockerHosts` |
| Tailscale ping | `internal/probe`（`tailscale.go`）、`internal/monitor`（`tailscale.go`） | `TestTailscale`（Unix 套接字上的假 `tailscaled` 本地 API）、`TestTailscaleCommand`（假的 `tailscale` 命令）、`TestTailscaleMonitor`、`TestTailscalePathInBeats` |
| 游戏服务器 | `internal/probe`（`game.go`、`game_more.go`） | `TestGameMinecraft`、`TestGameSource`、`TestGameBedrock`、`TestGameQuake3`、`TestGameFiveM`（走 TCP、UDP 和 HTTP 的假服务器） |
| 真实浏览器里的页面 | `internal/probe`（`browser.go`、`cdp.go`）、`internal/wsconn`（`client.go`）、`internal/gateway`（`screenshots.go`）、`internal/bridge`（`screenshots.go`） | `TestBrowserChecks`、`TestBrowserWithChromium`（机器上有 Chromium 时）、`TestScreenshots`、`TestScreenshotEvidence`、`TestMonitorScreenshotTool` |
| 通知渠道 | `internal/channels`、`internal/telegram`、`internal/slack`、`internal/bridge`（`chat_actions.go`） | `TestChannelsDeliverAndRetry`、`TestTemplatesUsedForFiringAndRecovery`、`TestTelegramPressAcknowledgesForThePersonOnCall`、`TestTelegramWebhookIsReportedNotRemoved`、`TestSlackPressOverSocketMode`、`TestOnlyTheLeaderReceivesPresses`、`TestChatActionAcknowledgesForThePersonOnCall` |
| 邮件、邀请和通知 | `internal/mail`、`internal/api` | `TestQueueRetriesAndKeepsNoSecret`、`TestNoticesGoOnlyToConfirmedAddresses`、`TestInvitationByEmail`、`TestAddressesConfirmedBeforeNotices`、`TestSignInNotices` |
| 登录：邮箱验证码 | `internal/api`、`internal/store` | `TestEmailCodeSignIn`、`TestEmailCodeRefusals`、`TestEmailCodesWithoutAMailer`、`TestEmailCodes` |
| 状态页和徽章 | `internal/status`、`internal/web` | `TestIncidentsFromAlerts`、`TestStatusJSONFeedBadges`、`TestStatusPageLook`、`TestBadgeLooks` |
| 跳板机 | `internal/sshgate`、`internal/store`（访问规则、它们的一次性迁移和定时作业） | `TestAccessRules`、`TestAccountsAndUse`、`TestCriticalByLabel`、`TestRuleActionsBecomeUse`、`TestRuleConditionsDropped`、`TestCriticalGrantsBecomeRules`、`TestCommandRulesDropped`、`TestCommandRecords`、`TestLineLog`、`TestTerminateAndWatch`、`TestShareSession`、`TestJobs`、`TestScheduledJobs`、`TestSendFile`、`TestImportMachines`、`TestGatewayAddAndReach`、`TestGatewayHops`、`TestTelnetSession`、`TestTelnetRefused`、`TestTelnetKeptLogin`、`TestTelnetRun`、`TestTelnetAgentSSH`、`TestTelnetJob`、`TestConnectToken`、`TestConnectTokenEnds`、`TestAnsibleInventory`、`TestAnsibleLikeConnection`、`TestExitStatusBeforeTheEnd`、`TestFileManagerVisitIsOneSession`、`TestFileManagerTree`、`TestScheduledConnectivity`、`TestChangeMachines`、`TestChangeMachinesAccountsAndNote`、`TestAccountTemplates`、`TestParseUsers`、`TestMachineUsers`、`TestConnectivityByAccount`、`TestConnectivityHistoryBounds`、`TestSessionCommandsNameRecords` |
| Kubernetes 集群 | `internal/kube`、`internal/store`（集群及其规则和记录）、`internal/api`（控制台通往代理的路） | `TestProxyAuthentication`、`TestProxyHeaders`、`TestRequestRecord`、`TestWriteBodies`、`TestWatchAndPause`、`TestExecRecorded`、`TestRecheckAndTerminate`、`TestConsoleDoor`、`TestConsoleExec`、`TestClusterProxyRoute`、`TestPodFiles`、`TestPodFilesErrors`、`TestPodFilesRoute`、`TestKubeconfig`、`TestImportKubeconfig`、`TestClusterRules` |
| 数据库 | `internal/sshgate`（`databases.go`、`dbproxy.go`、`dbrun.go`、`dbsession.go`、`dbsqlserver.go`、`dbmongo.go`、`dbredis.go`）、`internal/sqlwire`、`internal/tds`、`internal/bson`、`internal/mongowire`、`internal/resp`、`internal/store`（数据库、它们的登录凭据和规则） | `TestDatabaseForwardPostgres`、`TestDatabaseForwardMySQL`、`TestDatabaseForwardSQLServer`、`TestDatabaseForwardMongo`、`TestDatabaseForwardRedis`、`TestDatabaseForwardRefusals`、`TestRunSQL`、`TestRunCommandEngines`、`TestCheckDatabaseEngines`、`TestDatabaseCancel`、`TestDatabases`、`TestDatabaseEngines`、`TestDatabaseRules`、`TestDatabaseRoutes`、`TestTimelineOfADatabase`、`TestDatabasesOverTheSocket` |
| 密码库 | `internal/vault`、`contrib/browser-extension` | `TestCollectionPermissions`、`TestMigrateEditExceptSecrets`、`TestPreferences`、`TestVaultLock`、`TestAgentGrants`、`TestSends`、`TestEmergencyAccessLifecycle`、`TestImportExportRoundTrip`、`TestMoreImportFormats`、`TestCSVImportFormats`、`TestXMLImportFormats`、`TestJSONAndTextImportFormats`、`TestTeamImportFormats`、`TestImportBitwardenZip`、`TestImportOnePasswordVaultsAsCollections`、`TestExportTheOrganisation`、`TestLinkedFields`、`TestForwardedEmailAliases`、`TestReports`、`TestPasskeysKept`、`TestPasskeysImportExport` |
| 时间线 | `internal/bridge` | `TestTimeline` |
| 控制台 | `frontend/src/areas`：monitoring、access、vault 和 platform | 自身没有单元测试；`internal/web` 测试提供它的部分 |

`go test ./...` 会全部运行。如果发现哪一行写错了，请[提交 issue](https://github.com/openlinkos/beacon/issues)。
