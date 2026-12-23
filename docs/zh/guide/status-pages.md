---
sourceHash: sha256-61a828cf
---

# 发布状态页

公开状态页由 Beacon 提供，根据检测结果、告警和维护自动更新，读者不用登录。

- 每个页面都可以在 Beacon 主域名的 `/status/<name>` 访问。
- `/status` 显示默认页。默认页没有独立域名时，主域名的 `/` 也显示它；否则 `/` 显示入口页，列出各状态页和控制台的链接。
- 配有[独立域名](#a-host-of-its-own)的页面也可通过该域名的 `/` 访问。

**你需要：**

- 至少一个拨测节点在上报（[监控服务](monitoring.md)）。
- 在控制台发布需要所有者账号；通过[修改配置](#define-your-own-page)发布需要 `config:write`。

## 创建公开状态页 {#create-a-public-page}

1. **添加页面。** 在 Beacon 主域名的 `/workspace` 登录，打开**监控 › 状态页**，点**添加状态页**：名称用于地址，例如 `customer-status`；标题写用户熟悉的名称；再选要展示的监控项。每个监控项成为一个组件；监控项用的是内部名称时，给组件另起一个公开的标题。
2. 在**页面**里**就地编辑**：说明、组件分组、顶部的公告和页脚。Logo、语言和**显示证书剩余天数**在**设置**里。核对会公开哪些内容：页面展示这些监控项上的事件和维护公告，以 `public:` 开头的备注会作为进展发布。
3. 点**发布**，然后在未登录的浏览器里打开 `/status/customer-status`，核对标题、组件、事件和维护。浏览器可能缓存旧内容最多 30 秒。每次修改都是**日志审计 › 变更记录 › 监控配置**里的一个版本，可以在那里回滚。

`/` 和 `/status` 显示设置了 `default: true` 的状态页；都没设置时，显示名称排在最前的一个。要换默认页，在[页面定义](#define-your-own-page)里给另一页设置 `default: true`，并去掉原来那页的。

## 自带的状态页 {#the-page-you-already-have}

参考部署自带一个状态页 `status`，在 `deploy/catalog/status_pages.yaml` 里，标题是“Example Status”，有两个组件：

- **Website**：服务 `example.com`。
- **Status and alerts**：服务 `beacon`，即 Beacon 自身的状态页域名。

按[装在服务器上](../self-hosting/install.md)装好后，打开 `https://status.example.com/`。拨测节点上报之前显示**暂无数据**，第一批结果到达一两分钟后显示各组件的状态。

## 管理组件 {#manage-components}

在控制台的**监控 › 状态页**里打开页面，可以添加、修改、移除组件，把组件放到分组标题下并调整顺序。组件设置了标签选择器（`page`）时，带这个标签的监控项会自动加入。发布前，核对哪些监控项会公开、哪些会从页面移除。

## 自定义页面 {#define-your-own-page}

状态页定义在目录文件的 `status_pages` 下，首次安装和执行 `beacon config import` 时导入，也可以用 API 修改：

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
    css: |                           # 这个页面的样式表，不能加载外部资源
      :root { --ol-accent: #0b7285; }
    analytics:                       # 用 Plausible、Umami、Matomo 或 Google Analytics 统计访问
      provider: plausible
      site_id: status.example.com
    pinned:                          # 页面顶部的公告，直到被移除
      title: New sign-in page from Monday
      body: Sign-in moves to https://example.com/login.
      style: info                    # info、warning、danger 或 success
    default: true                    # / 和 /status 显示的默认页（都没设置时，取名称排在最前的）
    host: uptime.example.com         # 可选：在该域名的 / 显示这个页面（Beacon 主域名的 / 不再显示它）
    brand: beacon                    # 页面采用的品牌样式
    languages: [en, zh]              # 第一个是默认语言；不写是英文
    components:
      - name: website
        title: Website
        services: [example.com, www.example.com]   # 监控项的 id
      - name: mirrors
        title: {en: Container mirrors}
        page: mirrors                # 所有带 page: mirrors 标签的监控项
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

用 API 写入页面，令牌需要 `config:write`：

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  "https://status.example.com/api/v1/config/status_pages/public?note=the+public+page" \
  -d '{"title": "Example Status", "components": [{"name": "website", "title": "Website", "services": ["example.com"]}]}'
```

修改会同步到告警群。状态页由人修改；Agent 可以用 `GET /api/v1/status/<name>` 读取。

页面必须满足以下条件，否则会被拒绝：

- 名称格式正确，且不重复；
- 有标题，最多 120 个字符；描述最多 1000 个字符；页脚最多 500 个字符；
- logo 是 `https` 地址；
- 置顶公告的标题最多 200 个字符，正文最多 4000 个字符，样式是 `info`、`warning`、`danger` 或 `success`；
- 至少一个组件；
- 每个组件都设置了 `services` 或 `page` 标签；
- 分组只引用本页的组件，每个组件最多属于一个分组；
- 链接是 `https`、`http` 或 `mailto`；
- 域名不与其他页面重复；
- `refresh_seconds` 在 30 到 86400 之间，`css` 不加载外部资源（[在浏览器中](#in-the-browser)）；
- 最多一个默认页。

`menu` 设置页头菜单和页脚的各栏。所有字段见[目录文件](../reference/catalogue.md)。

### 组件包含的监控项 {#components-and-labels}

有两种方式指定组件包含哪些监控项：

- **`services`** 按 id 指定（[监控服务](monitoring.md#add-an-http-monitor)）。
- **`page`** 按标签指定。设置 `page: mirrors` 的组件包含所有 `labels` 里有 `page: mirrors` 的监控项。

带 `visibility: internal` 标签的监控项不会通过 `page` 加入组件。

组件指定的监控项不存在时，修改仍会生效，但响应的 `warnings` 里会有警告；`beacon config import` 也会显示这条警告，带 `-dry-run` 时也一样。

### 语言 {#languages}

每段文字（`title`、`description`、分组或链接的 `title`）可以只写一个字符串，也可以按语言分别写：`{en: Status, zh: …}`。有两种语言的页面在页头显示语言菜单，页面和链接支持 `?lang=zh`。

在控制台里，用状态页**设置**里的**语言**设置 `languages`。控制台使用中文时，新添加的页面也是中文。

没有 `?lang=` 时，页面使用读者浏览器请求的语言（`Accept-Language`）里它支持的第一个；都不支持时，使用页面的第一个语言。JSON、订阅和徽章默认使用第一个语言。

## 状态的判定 {#what-the-page-says-and-why}

组件的当前状态取以下几项里最差的；包含多个监控项时，取其中最差的：

- **维护中**：组件的某个服务正在计划维护。Agent 或令牌安排的维护不会掩盖中断，中断仍会显示；
- **正在告警的事件**：`ServiceDown` 算**中断**，其他告警算**部分中断**；
- 最近几分钟**各拨测节点的结果**。

拨测节点的结果按以下规则判定：

- 一个拨测节点连续失败 3 分钟，才算它判定失败。
- 至少两个拨测节点判定失败，且不少于上报数的一半，算**中断**。
- 至少两个判定失败但不到一半，算**部分中断**。

[推送监控](heartbeats.md)和分组不由拨测节点检测，页面显示 Beacon 判定的状态，即指标 `beacon_monitor_up`：1 为正常，0 为中断。已暂停、处于维护中或从未上报的监控项没有值，算无数据。

最近几分钟没有拨测节点上报组件的监控项时，显示**无数据**，处理办法见[状态页显示无数据](../self-hosting/troubleshooting.md#a-status-page-shows-no-data)。

页面显示最近 90 天的历史，每格是一天，按同样的规则逐分钟计算，再加上事件和计划维护。可用率是有结果的分钟里（不含维护）没有中断的比例。每天从 `timezone` 设置（**系统设置 › 常规**里的**时区**）的零点开始。

## 事件进展 {#incidents-and-updates}

页面监控项的告警每触发一次，就是一个独立的事件。只有级别为 critical 或 warning，并且列在页面 `alerts` 里的告警才算事件，默认是 `ServiceDown`、`ServiceDegraded` 和 `MainlandPathDegraded`。

事件标题由 Beacon 根据影响和涉及的组件生成，例如“服务中断：Website”。告警原文可能包含内部信息，不会显示在页面上。

事件保留 91 天。

事件的进展按时间倒序显示：

- **发现**：开始时间。
- **处理中**：有人认领的时间。
- 成员和 Agent 在告警上添加的**备注**。
- **已恢复**：告警恢复的时间。

默认只发布以 `public:` 开头的备注，发布时去掉前缀。设置 `notes: all` 后发布所有备注。

要向用户公布进展，在控制台添加这样的备注，或用 API 添加，令牌需要 `alerts:write`。Agent 用 `add_note`：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/alerts/0cdfbada62dd/notes \
  -d '{"text": "public: The site is back for most users; we are watching the last region."}'
```

## 计划维护 {#maintenance}

[计划维护](monitoring.md#maintenance)会提前在页面上公告，生效期间相关组件显示为维护中。重复维护的每次生效都计入 90 天历史，按当时的安排和监控项计算；**最近 30 天**列出最近十次。

| 要做的事 | REST | MCP 工具 |
| --- | --- | --- |
| 安排维护 | `POST /api/v1/maintenance` | `schedule_maintenance` |
| 修改 | `PUT /api/v1/maintenance/{id}` | 带 `id` 的 `schedule_maintenance` |
| 提前结束或整个取消 | `DELETE /api/v1/maintenance/{id}` | 带 `end` 的 `schedule_maintenance` |

都需要 `maintenance:write`。安排计划维护：

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://status.example.com/api/v1/maintenance \
  -d '{"services": ["example.com"], "starts_at": "2026-11-03T02:00:00Z", "ends_at": "2026-11-03T03:00:00Z",
       "title": "Database upgrade", "description": "The site is read-only for a few minutes."}'
```

一个窗口最长 7 天，最多提前 90 天安排。开始时间早于现在时，按现在算。人安排的维护生效期间，相关监控项不发告警；结束维护后恢复。

Agent 或独立令牌安排的维护不会屏蔽告警，期间出现的问题仍会通知人。组件会显示为维护，但发生中断时仍显示中断，并计入可用率。`GET /api/v1/maintenance` 用 `by_agent` 标明这类维护。

人用其他方式建的静默（`POST /api/v1/alerts/{id}/silence`、`beacon silence create`），备注以 `maintenance:` 开头时也会显示为维护。Agent 或令牌建的静默不会。

## 在浏览器中 {#in-the-browser}

打开的页面每 5 分钟自动刷新一次状态，间隔用 `refresh_seconds`（**设置**里的**刷新间隔（秒）**）设置，30 到 86400 秒。

**禁止搜索引擎收录。** 设置 `noindex: true`（状态页**设置**里的**禁止搜索引擎收录**）后，页面、事件页、JSON 和订阅都带 `X-Robots-Tag: noindex, nofollow`，HTML 里有 `robots` meta 标签。页面仍然公开，知道地址的人都能访问。

**自定义 CSS。** `css`（状态页**设置**里的**自定义 CSS**）只影响这个页面和它的事件页，优先于 Beacon 自己的样式。包含以下内容的样式表会被拒绝，返回 `config.invalid`：

- `url(`、`image(`、`image-set(`、`cross-fade(`、`element(` 或 `src(`，不分大小写；
- `@import`、`@font-face` 或 `@namespace`；
- 反斜杠或 `<`；
- `expression(` 或 `javascript:`；
- 控制字符，或超过 16 KiB。

样式表里可以使用设计系统的变量：

```yaml
    css: |
      :root { --ol-accent: #0b7285; }
      .bc-status-hero { border-radius: 0; }
```

不要用 CSS 隐藏组件状态等访客需要的内容。要去掉关于 Beacon 的那一行，用 `branding.powered_by`。发布前在深色和浅色主题下各检查一次。

**访问统计。** `analytics`（状态页**设置**里的**访问统计**）用一个网站统计服务统计状态页的访问：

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

页面会加载该服务的脚本，页面的 Content-Security-Policy 会加入该服务的地址。

该服务能看到状态页和事件页的每一次访问，请在你的隐私说明里写明。

## 独立域名 {#a-host-of-its-own}

设置了 `host`（**设置**里的**自定义域名**）的页面也可以在该域名的 `/` 访问。这个域名要与 `public_url` 的域名不同。该域名下的 JSON 在 `/status.json`，订阅在 `/feed.atom`，徽章在 `/badge.svg`。

这个域名只提供状态页，不提供控制台、API 和 MCP，页面上也没有**登录**。默认页设置独立域名后，Beacon 主域名的 `/` 改为显示入口页；`/status/<name>` 仍可访问，它的 JSON、订阅和徽章地址也不变。

在参考部署里：

1. **取消 `deploy/Caddyfile` 末尾那段的注释**，把 `uptime.example.com` 换成你的域名。Beacon 根据请求的 `Host` 头决定显示哪个页面，反向代理不能改写它：

   ```
   uptime.example.com {
   	import common
   	reverse_proxy beacon:17001 {
   		header_up Host {host}
   		header_up X-Forwarded-For {client_ip}
   	}
   }
   ```

2. **重启 Caddy**，重新读取配置：在 `/opt/beacon` 下执行 `docker compose restart caddy`。Caddy 会自动申请证书。

## 其他输出格式 {#json-feed-and-badges}

| 路径 | 内容 |
| --- | --- |
| `/status/<name>.json`（默认页是 `/status.json`） | 页面的状态：各组件的当前状态、90 天历史和最近 30 分钟（`recent`：每分钟的 `at` 和 `status`）、事件及其进展、计划维护、链接。格式保持稳定：只增加字段，不修改或删除 |
| `/status/<name>/feed.atom` | 事件和计划维护的 Atom 订阅 |
| `/status/<name>/badge.svg` 和 `/status/<name>/components/<component>/badge.svg` | 一枚徽章，页面或单个组件的状态，用状态对应的颜色，或按地址给出的 `style`、`label`、`labelColor` 和 `color` 显示（[徽章](monitoring.md#badges)） |
| `/status/<name>/monitors/<id>/badge.svg?kind=…` | 页面展示的某个监控项的徽章：状态、24 小时、7 天、30 天、一年或自定义时段的可用率、最近一次或平均响应时间、证书或域名剩余天数（[徽章](monitoring.md#badges)） |

它们也支持 `?lang=`。其他网站可以嵌入或读取它们（`Access-Control-Allow-Origin: *`）。

用 `GET /api/v1/status/<name>` 可以读取同一份 JSON，需要 `status:read`。JSON 里没有监控项 id 和令牌。

## 品牌标识 {#branding}

公开页面的页脚有一行**由开源的 Beacon 驱动**（英文页面上是 **Powered by Beacon, open source**）。要去掉它，由所有者在**系统设置 › 常规**的**公开页面**里取消勾选**显示“Powered by Beacon”**（`branding.powered_by`）。同一处的**名称**（`branding.title`）是没有状态页时 `/` 上那一页的名称，默认是 `Beacon`。

用 REST API 设置：

```bash
curl -X PATCH https://status.example.com/api/v1/settings/general \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"if_version": 12, "settings": {"branding": {"title": "Example Operations", "powered_by": false}}}'
```

`if_version` 是 `GET /api/v1/settings/general` 返回的版本号。修改立即生效，只影响公开页面。

页面的缓存：

- 每个页面最多每 30 秒计算一次。
- 响应可以公开缓存（`Cache-Control: public, max-age=30`，带 `ETag`）。
- 登录者看到的页面是 `private, max-age=30`，不会进入共享缓存。

## 检查一下 {#check-it}

1. **打开页面，查看组件的历史条形图。** 拨测节点开始上报后，最近的日期应显示为正常。
2. **添加一个测试用的状态页**，放一个 `services: [drill]` 的组件，不要公布它的地址。
3. **做一次[故障演练](drills.md)。** 演练告警触发期间，组件应显示**中断**，下面列出事件。
4. **在告警上添加一条以 `public:` 开头的备注**，确认它出现在事件的进展里。
5. **结束演练**，确认组件恢复正常、事件显示**已恢复**，然后删除这个状态页。

组件显示**无数据**时，见[状态页显示无数据](../self-hosting/troubleshooting.md#a-status-page-shows-no-data)。

## 下一步 {#next}

- [故障演练](drills.md)
- [邀请成员](people.md)
- [控制台](console.md)
