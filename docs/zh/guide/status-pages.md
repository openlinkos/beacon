---
sourceHash: sha256-e8bb3768
---

# 发布状态页

读完这一页，你的用户就有了一个页面，告诉他们你的服务状况如何。页面由 Beacon 用自己已有的数据生成，不需要人工更新。

页面上写着：

- 服务现在好不好用；
- 最近 90 天表现如何；
- 出了什么事，正在怎么处理；
- 计划做什么维护。

数据来自检测点的结果、告警组和维护窗口。检测点一致认为某服务中断，页面就写中断。告警恢复，事件也随之恢复。

页面由 Beacon 自己提供，读者无需登录。

- 每一页都可以通过 Beacon 主域名的 `/status/<name>` 访问。
- `/status` 显示默认页。默认页和 Beacon 共用域名时，主域名的 `/` 也显示该页。其他情况下，`/` 显示入口页，包含指向各状态页和控制台的链接。
- 配有[独立域名](#a-host-of-its-own)的页面也可通过该域名的 `/` 访问。

**你需要：**

- Beacon 已经运行，至少两个检测点在汇报（[检测一个服务](monitoring.md)）。页面呈现的是检测点的一致判断。
- 在控制台发布时使用所有者账号。通过[修改配置发布](#define-your-own-page)时需要 `config:write` 权限。

## 创建公开状态页 {#create-a-public-page}

1. **添加页面。** 在 Beacon 主域名的 `/workspace` 登录，打开**状态页**。点**添加状态页**：名字用于地址，例如 `customer-status`；标题要让用户认得出；再选要展示的监控。每个监控成为一个组件；监控的名字是内部名字时，给组件起一个公开的标题。
2. **就地编辑页面**：描述、logo、页脚、组件分组、置顶公告，以及组件是否显示证书剩余天数。核对页面会公开的事件进展和维护公告。它展示这些监控上的事件，以 `public:` 开头的备注作为进展。
3. 点**发布**，然后在未登录的浏览器中打开 `/status/customer-status`，核对标题、组件、事件和维护。浏览器可能缓存之前的响应最多 30 秒。这次修改是配置历史里的一个版本，可以回退。

此前没有状态页时，第一个页面就是 `/` 和 `/status` 的默认页。新增页面使用自己的 `/status/<name>`，原默认页保持不变；要换默认页，在[页面定义](#define-your-own-page)里给它设置 `default: true`。

## 你已经有了的状态页 {#the-page-you-already-have}

参考部署自带一页，`status`，在 `deploy/catalog/status_pages.yaml` 里。标题是「Example Status」，有两个组件：

- **Website**：服务 `example.com`。
- **Status and alerts**：`beacon`，Beacon 自己的状态主机。

按[装在服务器上](../self-hosting/install.md)装好后，打开 `https://status.example.com/`。第一个检测点汇报之前，页面显示**暂无数据**。第一批结果到达一两分钟后，各组件显示状态。两个都正常时，整页显示**所有服务运行正常**。

从上到下，一个状态页依次是：

- **整体状态**一行：所有服务运行正常、有组件中断或部分中断、正在维护、暂无数据。
- **进行中的事件**及其进展；**维护**，进行中和已计划的。
- **组件**：各自当前的状态，加一条最近 90 天的长条（手机上只显示最近 30 天）。一格一天：正常、部分中断、中断、维护或无数据。
  - 在任意屏幕展开**逐日记录**，即可读取最近 90 天每天的日期、状态和可用率。
  - 下面还有一行最近 30 分钟，一格一分钟，颜色相同，就像 Uptime Kuma 的状态页显示监控最近的心跳。刚结束的那一分钟不显示，检测点可能还没有上报。
- **最近 30 天**：已结束的事件和维护，各自链到自己的页面（`/status/<name>/incidents/<id>`）。
- **检测点**的公开名称，以及进入控制台的**登录**。

页面用的是家族的站点设计（`@openlinkos/ui`），可以只有英文、只有中文或两者都有。手机可读，深浅色跟随读者系统，不需要任何脚本。

## 管理组件 {#manage-components}

在控制台的**状态页**里打开要管理的页面。为一个监控添加组件，修改组件包含的监控，把组件放到分组标题下并调整顺序，或者移除组件。组件已有的标签选择器（`page`）会继续纳入带这个标签的监控。

发布前，核对哪些监控会公开、哪些会离开页面。发布后，在退出登录的浏览器中打开公开链接，查看访客看到的内容。浏览器缓存可能需要最多 30 秒刷新。此变更在配置历史里有自己的条目，可以在那里回退。

## 定义你自己的页面 {#define-your-own-page}

页面属于目录，放在 `status_pages` 下，与检测点、资源并列。一个页面：

- 首次启动和 `beacon config import` 时从目录文件导入；
- 可以在控制台、经 API 和命令行修改；
- 与整个配置一起检查；
- 是历史里的一个版本，可以回退。

```yaml
status_pages:
  - name: public                     # 小写字母、数字和连字符：/status/public
    title: Example Status            # 文本可以是一个字符串，也可以按语言各给一个：{en: …, zh: …}
    description: Whether Example's public services work, from where their users are.
    logo: https://example.com/logo.svg   # 页头的 https 图片
    footer: Questions? Write to support@example.com.
    show_cert_expiry: true           # 每个组件显示最先到期的证书还剩多少天
    refresh_seconds: 300             # 打开的页面每隔这么久重新读取一次（默认 300）
    noindex: false                   # true 时请搜索引擎不要收录
    css: |                           # 页面自己的样式表；不能加载任何东西
      :root { --ol-accent: #0b7285; }
    analytics:                       # 用 Plausible、Umami、Matomo 或 Google Analytics 统计访问
      provider: plausible
      site_id: status.example.com
    pinned:                          # 页面顶部的公告，直到被移除
      title: New sign-in page from Monday
      body: Sign-in moves to https://example.com/login.
      style: info                    # info、warning、danger 或 success
    default: true                    # 在 / 和 /status 上的那一页（否则按名字排第一的）
    host: uptime.example.com         # 可选：在该域名的 / 上提供这页（Beacon 自己的 / 就不再是它）
    brand: beacon                    # 页面采用的家族品牌
    languages: [en, zh]              # 第一个是默认语言；不写是英文
    components:
      - name: website
        title: Website
        services: [example.com, www.example.com]   # 监控的 id
      - name: mirrors
        title: {en: Container mirrors}
        page: mirrors                # 所有带 page: mirrors 标签的监控
    groups:                          # 可选：组件之上的小标题
      - title: Registries
        components: [mirrors]
    alerts: [ServiceDown, ServiceDegraded, MainlandPathDegraded]   # 算作事件的告警（默认就是这三条）
    notes: public                    # 哪些备注会发布：public（默认）或 all
    links:
      home: https://example.com/
      docs: https://docs.example.com/
      abuse: mailto:abuse@example.com
      privacy: https://example.com/privacy
```

也可以走 API，用一个带 `config:write` 的令牌写入页面：

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/status_pages/public?note=the+public+page" \
  -d '{"title": "Example Status", "components": [{"name": "website", "title": "Website", "services": ["example.com"]}]}'
```

你会看到新的版本号和这一页的条目，改动也会回显到告警群。状态页由人修改；Agent 用 `GET /api/v1/status/<name>` 读取页面。

一个页面要通过这些检查才会被接受：

- 名字形式正确，且不重复；
- 有标题，至多 120 字符；描述至多 1000 字符；页脚至多 500 字符；
- logo 是 `https` 地址；
- 置顶公告的标题至多 200 字符、正文至多 4000 字符，样式是 `info`、`warning`、`danger` 或 `success`；
- 至少一个组件；
- 每个组件由 `services` 或 `page` 标签支撑；
- 分组引用本页自己的组件，每个组件至多属于一组；
- 链接是 `https`、`http` 或 `mailto`；
- 域名不与其他页面重复；
- `refresh_seconds` 在 30 到 86400 之间，`css` 不加载任何东西（[在浏览器中](#in-the-browser)）；
- 默认页至多一个。

`menu` 给页面配上家族其他站点那种页头家族菜单，也是页脚的各栏。页面的每一个字段都在目录参考里：[目录](../reference/catalogue.md)。

### 组件与标签 {#components-and-labels}

组件由若干监控支撑。它有两种方式点名这些监控：

- **`services`** 按 id 点名（[检测一个服务](monitoring.md#add-an-http-monitor)）。
- **`page`** 按标签点名。`page: mirrors` 的组件，由所有 `labels` 里有 `page: mirrors` 的监控支撑。这样加一个镜像的监控，页面就多一个镜像。

带 `visibility: internal` 标签的监控，永远不会经 `page` 支撑组件。

组件点名的监控不存在时，这个组件照样被接受，但带一条警告，因为监控常常在页面之后才加上。警告在改动的 `warnings` 里，`beacon config import` 也会打印出来，带 `-dry-run` 时也一样。它是这样的：`status page "public": component "website" names monitor "www.example.com", which does not exist; it shows no data until it does`。

有监控之前的一个服务变成多个监控时，点名它的组件会点名所有这些监控。

### 语言 {#languages}

每段文本（`title`、`description`、分组的或链接的 `title`）可以是一个字符串，也可以按语言各给一个：`{en: Status, zh: …}`。两种语言的页面在页头有语言菜单，页面和链接接受 `?lang=zh`。

在控制台里，页面编辑器底部的**语言**设置 `languages`。在中文控制台里新建的页面从中文开始。

不带 `?lang=` 时，读者看到的页面语言是：

- 浏览器要的语言（`Accept-Language`）里，页面有的第一个；
- 浏览器两种都没要时（搜索引擎通常如此），页面的第一个语言。

JSON、订阅源和徽章是给程序读的。除非 `?lang=` 另有指定，它们都用第一个语言。

## 页面说什么，依据是什么 {#what-the-page-says-and-why}

组件当前的状态取以下几项里最坏的：

- **维护**：维护窗口正覆盖它的某个服务；Agent 或令牌安排的窗口不会掩盖中断，中断照样显示；
- 其服务上**正在告警的事件**：`ServiceDown` 算中断，其余告警算部分中断；
- 最近几分钟**检测点的一致判断**。

检测点的一致判断是这样算的：

- 一个检测点连续失败 3 分钟，才算它失败。
- 至少两个检测点失败，且不少于汇报数的一半，服务算**中断**。
- 至少两个失败但不到一半，算**部分中断**。
- 单个检测点的抖动永远不会显示。

所以只要关于某服务的告警还在，页面就不会说它正常。在监控的重试进行期间，检测点一致看到的故障可能略早于告警显示在页面上。多个监控的组件，取其中最坏的。

[推送监控](heartbeats.md)和分组没有检测点去检测。对它们，页面显示 Beacon 自己的判定：

- Beacon 每分钟把它们各自的状态写进 VictoriaMetrics，指标是 `beacon_monitor_up`：1 为正常，0 为中断。
- 页面用这个序列代替检测点的一致判断，既用于当前状态，也用于长条里的每一天。
- 已暂停、处于维护中或从未收到过汇报的监控没有值，这些分钟算暂无数据。

什么都没有汇报是**暂无数据**：最近几分钟没有任何检测点给该组件的监控发过结果。原因和处理见[状态页显示无数据](../self-hosting/troubleshooting.md#a-status-page-shows-no-data)。

长条里的每一天，是同样的一致判断逐分钟算出的，再叠上事件和维护窗口。可用率是有结果的分钟里（维护除外）不中断的占比。

按 `timezone` 设置（**设置 › 常规**里的**时区**）的零点分日。Beacon 计算：

- 最近 90 天，在启动时；
- 今天，每分钟重算一次；
- 过去的一天，每 10 分钟重算一次，直到其结束六小时后，以补上检测点断路期间排队的结果。

## 事件与进展 {#incidents-and-updates}

事件是页面监控上一个告警组的一次故障：告警组的告警每触发一次，就是一个独立的事件，所以一个监控再次故障时，它之前的故障仍然列着。它是 critical 或 warning，其告警在页面计入之列（`alerts`）。

默认计入 `ServiceDown`、`ServiceDegraded` 和 `MainlandPathDegraded`，即参考规则里的可用性告警。所以一张快过期的证书不会变成公开事件。

事件的标题由 Beacon 按页面语言、从影响和涉及的组件生成，例如「服务中断：Website」。告警自己的文字可能提到内部事物，永远不会显示。

每个事件 Beacon 保留一份副本 91 天，所以事件和它的页面比告警组活得久。已恢复的告警组只留 7 天。

事件的进展，最新的在前：

- **发现**：开始时间。
- **处理中**：有人确认（ack）时。
- 成员和 Agent 留在告警组上的**备注**。
- **已恢复**：告警恢复时。

「发现」和「已恢复」用页面语言说明是什么发现了这个事件：

- **探测的监控**由检测点发现。部分检测点或至少一半的检测点检测到失败，之后检测到已恢复正常。
- **推送监控**不从任何检测点检测。它的定时任务没有按时上报或上报了失败，之后恢复上报。
- **分组**跟随它的监控。它的组成部分中至少有一项出现故障，之后组成部分恢复正常。

备注是写给处理告警的人看的。所以默认只发布以 `public:` 开头的备注，去掉前缀之后发布。`notes: all` 的页面发布所有备注。

要告诉用户进展，从控制台、用 `add_note`，或用一个带 `alerts:write` 的令牌留这样一条备注：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/alerts/0cdfbada62dd/notes \
  -d '{"text": "public: The site is back for most users; we are watching the last region."}'
```

## 维护 {#maintenance}

维护是对一些监控的计划内工作（[维护](monitoring.md#maintenance)）：一次性的、直到手动结束的，或者每周、每月、按 cron 表达式周期进行的。页面会：

- 提前公告；
- 生效期间把相关组件显示为维护中，并把那些天标出来；
- 对周期性的维护显示下一次的时间；
- 对直到手动结束的维护写明持续到工作完成，不写结束时间。结束之后，按实际结束的时间列出。

| 要做的事 | REST | MCP 工具 |
| --- | --- | --- |
| 安排维护 | `POST /api/v1/maintenance` | `schedule_maintenance` |
| 提前结束或整个取消 | `DELETE /api/v1/maintenance/{id}` | 带 `end` 的 `schedule_maintenance` |

两者都需要作用域 `maintenance:write`。安排一个窗口：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["example.com"], "starts_at": "2026-11-03T02:00:00Z", "ends_at": "2026-11-03T03:00:00Z",
       "title": "Database upgrade", "description": "The site is read-only for a few minutes."}'
```

一个窗口至多 7 天，至多提前 90 天。开始时间在过去就按现在算，窗口不会覆盖已经发生的事。人安排的维护生效期间，相关监控不发告警，施工碰坏的东西不会吵醒任何人。结束维护，告警就恢复。

Agent 或独立令牌安排的维护属于 Agent，和它的静默一样（[接手告警](on-call.md#take-over-an-alert)）。它不让任何东西安静，施工碰坏的东西照样通知人。状态页照样公告它，施工期间组件显示为维护，但期间的中断照样显示为中断，也计入可用率。`GET /api/v1/maintenance` 给它标上 `by_agent`。

人用其他方式建的静默（`POST /api/v1/alerts/{id}/silence`、`beacon silence create`），只要备注以 `maintenance:` 开头，也会显示为维护。Agent 或令牌的静默不会。安排和结束都记入审计日志并回显到告警群。

## 在浏览器中 {#in-the-browser}

在浏览器里打开的页面每 5 分钟重新读取一次状态，不整页刷新，所以挂在大屏上或一直开着的标签页会保持最新。

- 它请求自己的地址，把新内容放到原处，保留读者滚动到的位置和展开的每日历史。
- 标签页隐藏时它会等待。
- `refresh_seconds` 设置间隔，30 到 86400 秒。
- 做这件事的脚本是 Beacon 自己的文件（`/static/status-refresh.js`）。没有脚本时页面一样，只是不会刷新。

**不让搜索引擎收录。** 设置 `noindex: true`（控制台编辑器里的**不让搜索引擎收录**）后，页面、它的事故页、JSON 和订阅都带 `X-Robots-Tag: noindex, nofollow`，HTML 里还有 `robots` meta 标签。

`robots.txt` 仍然允许爬虫读这个页面：不能读的爬虫看不到 `noindex`，反而可能凭别处的链接把地址列出来。页面仍然公开：知道地址的人都能读。

**自定义 CSS。** `css`（编辑器里的**自定义 CSS**）只改变这个页面及其事故页的样式，不影响别的页面。Beacon 把它作为单独的样式表提供，`/status/<name>/style.css`（页面独立域名下是 `/style.css`），放在 Beacon 自己的样式之后，所以它的规则优先。

状态页的 Content-Security-Policy 保持不变：样式、字体和脚本只来自 Beacon，没有内联的。为了不让页面加载任何东西，样式表里有以下内容时会被拒绝：

- `url(`、`image(`、`image-set(`、`cross-fade(`、`element(` 或 `src(`，不分大小写：来自别处的图片、字体和跟踪像素；
- `@import`、`@font-face` 或 `@namespace`；
- 反斜杠，因为转义可以拼出上面任何一个（`\75 rl(` 就是 `url(`），或 `<`；
- `expression(` 或 `javascript:`；
- 控制字符，或超过 16 KiB。

在这些限制之内，它可以改变页面画出的任何东西，包括设计系统的变量：

```yaml
    css: |
      :root { --ol-accent: #0b7285; }
      .bc-status-hero { border-radius: 0; }
```

它也可能藏起访客需要的东西，比如组件的状态，或者关于 Beacon 的那一行（要去掉它，请用 `branding.powered_by`）。尽量只改颜色和大小，并在两种主题下检查页面。会加载东西的样式表以 `config.invalid` 拒绝；万一它经别的途径进了数据库，也不会被提供。

**访问统计。** `analytics`（编辑器里的**访问统计**）用一个网站统计服务统计状态页的访问，Uptime Kuma 的状态页也能这样做：

| `provider` | `site_id` | `url` |
| --- | --- | --- |
| `plausible` | 网站在 Plausible 里的域名 | 脚本地址；不填就是 `https://plausible.io/js/script.js` |
| `umami` | 网站的 ID | 脚本地址，比如 `https://umami.example.com/script.js` |
| `matomo` | 站点 ID，是一个数字 | Matomo 服务器的地址；页面会加载它的 `matomo.js`，并向它的 `matomo.php` 上报 |
| `google` | 衡量 ID，`G-…` | 不填 |

```yaml
    analytics:
      provider: plausible
      site_id: status.example.com
```

页面会加载该服务的脚本。页面的 Content-Security-Policy 只把这一个服务的地址加进允许加载脚本和发请求的范围，不加别的。Google Analytics 和 Matomo 需要先初始化，这由 Beacon 自己的小脚本（`/static/status-analytics.js`）在页面上完成，所以仍然没有内联脚本。

该服务会看到状态页和事故页的每一位访客，请在你的网站说明收集哪些数据的地方写明这一点。

## 独立域名 {#a-host-of-its-own}

带 `host` 的页面也可通过该域名的 `/` 访问。请使用与 `public_url` 不同的域名。该域名下的 JSON 在 `/status.json`，订阅在 `/feed.atom`，徽章在 `/badge.svg`。

Beacon 的其他一切都不在这个域名上应答：控制台、API、MCP 都不是。所以页面在那里没有**登录**。

这一页从此住在它自己的域名上。它是默认页时，Beacon 自己的根路径不再是它，而是落地页。落地页通往 Beacon 提供的每一个状态页和控制台。于是 Beacon 的域名归控制台，页面的域名归页面。

在 Beacon 的域名上，`/status/<name>` 照样能打开这一页，页面声明的规范地址是它自己的域名。它的 JSON、订阅和徽章在那里也照常应答，已经发出去的链接不会失效。

在参考部署里：

1. **打开 `deploy/Caddyfile` 末尾那段注释**，把 `uptime.example.com` 换成你的域名。Beacon 按请求的 `Host` 头决定提供哪一页，所以反向代理不能改写它：

   ```
   uptime.example.com {
   	import common
   	reverse_proxy beacon:17001 {
   		header_up Host {host}
   		header_up X-Forwarded-For {client_ip}
   	}
   }
   ```

2. **重启 Caddy**，让它重读配置：在 `/opt/beacon` 下执行 `docker compose restart caddy`。Caddy 会像其他域名一样自动取得证书。

## JSON、订阅与徽章 {#json-feed-and-badges}

| 路径 | 内容 |
| --- | --- |
| `/status/<name>.json`（默认页是 `/status.json`） | 页面的状态：各组件的当前状态、90 天历史和最近 30 分钟（`recent`：每分钟的 `at` 和 `status`）、事件及其进展、维护窗口、链接。格式是稳定的：只加字段，不改不删 |
| `/status/<name>/feed.atom` | 事件和维护窗口的 Atom 订阅 |
| `/status/<name>/badge.svg` 和 `/status/<name>/components/<component>/badge.svg` | 一枚徽章，页面或单个组件的状态，用设计系统的配色，或按地址给出的 `style`、`label`、`labelColor` 和 `color` 显示（[徽章](monitoring.md#badges)） |
| `/status/<name>/monitors/<id>/badge.svg?kind=…` | 页面展示的某个监控的徽章：状态、24 小时、7 天、30 天、一年或自定时段的可用率、最近一次或平均响应时间、证书或域名剩余天数（[徽章](monitoring.md#badges)） |

它们与页面一样接受 `?lang=`。其他站点可以嵌入、取用它们（`Access-Control-Allow-Origin: *`）。

Agent 拿同一份 JSON，走 `GET /api/v1/status/<name>`（`status:read`）。里面没有监控 id，也没有令牌：公开的只有页面自己的文字。JSON 里也有页面的 `logo`、`footer` 和置顶公告 `pinned`。

## 品牌标识 {#branding}

每个公开页面都说明自己跑在什么上。页脚有一行 **由开源的 Beacon 驱动**（英文页面上是 **Powered by Beacon, open source**），链到 [beacon.openlinkos.com](https://beacon.openlinkos.com/) 和 [GitHub](https://github.com/openlinkos/beacon) 上的源码。

想让状态页只挂自己团队名字的，可以去掉这一行。所有者在**设置 › 常规**里取消勾选**在公开页面上显示 "Powered by Beacon"**（`branding.powered_by`）。同一处的**公开页面上的名称**（`branding.title`）是没有状态页时 `/` 上那一页的名字（不填是 `Beacon`）。

用 REST API：

```bash
curl -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"branding": {"title": "Example Operations", "powered_by": false}}}'
```

`if_version` 是 `GET /api/v1/settings/general` 回答的版本号。改动立即生效。

`powered_by` 只影响公开页面。控制台始终显示 Beacon 的版本和项目链接（[复查 Agent 做了什么](console.md)）。

页面这样提供：

- 一个页面至多每 30 秒计算一次。
- 每个应答都是公开可缓存的（`Cache-Control: public, max-age=30` 加 `ETag`），浏览器或边缘缓存可以便宜地再问一次，拿到 `304 Not Modified`。
- 登录者看到的页面是 `private, max-age=30`，不会进任何共享缓存。
- 与控制台页面不同，状态页不带 `noindex`，除非页面自己要求（[在浏览器中](#in-the-browser)）。

## 检查一下 {#check-it}

1. **读一个组件的长条。** 检测点开始汇报后，打开页面。最近这些天每格都应是正常，格子的提示里有当天的可用率。
2. **把演练服务加进你的页面**：一个 `services: [drill]` 的组件，自带的页面并没有它。
3. **[演练一次故障](drills.md)。** 演练告警触发期间，组件显示**中断**，下面挂着事件。
4. **给告警组留一条 `public:` 开头的备注。** 看它出现在事件的进展里。
5. **结束演练。** 看两者一起消失，再把这个组件删掉。

如果组件显示**暂无数据**，见[状态页显示无数据](../self-hosting/troubleshooting.md#a-status-page-shows-no-data)。

## 下一步 {#next}

- [演练一次故障](drills.md)：在 Beacon 自己的演练服务上，抢在用户之前看页面变化。
- [邀请你的团队](people.md)：页面进展背后的成员和角色。
- [复查 Agent 做了什么](console.md)：同样的事件，加上背后的会话和备注，给团队看。
