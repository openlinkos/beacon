---
sourceHash: sha256-54d9324f
---

# Beacon 如何工作

## 组成 {#the-parts}

<div class="bd-wrap">
<svg class="bd" viewBox="0 0 960 400" role="img" aria-labelledby="bd-title">
  <title id="bd-title">拨测节点、CI 和 Flux 向 Beacon 上报数据，指标和规则存在 VictoriaMetrics 和 vmalert 里。人和 Agent 从 Beacon 收到告警，通过堡垒机登录机器。</title>
  <defs>
    <marker id="bd-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="10" markerHeight="10" markerUnits="userSpaceOnUse" orient="auto">
      <path class="bd-line" d="M2 1.5 L8 5 L2 8.5" />
    </marker>
  </defs>
  <rect class="bd-box" x="1" y="28" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="64" text-anchor="middle">拨测节点</text>
  <text class="bd-text" x="115" y="84" text-anchor="middle">各地的 beacon-probe</text>
  <rect class="bd-box" x="1" y="158" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="194" text-anchor="middle">CI、Flux</text>
  <text class="bd-text" x="115" y="214" text-anchor="middle">部署、同步</text>
  <rect class="bd-box" x="1" y="288" width="228" height="84" rx="12" />
  <text class="bd-title" x="115" y="324" text-anchor="middle">VictoriaMetrics、vmalert</text>
  <text class="bd-text" x="115" y="344" text-anchor="middle">指标、规则</text>
  <rect class="bd-core" x="350" y="4" width="260" height="392" rx="16" />
  <text class="bd-name" x="480" y="40" text-anchor="middle">Beacon</text>
  <text class="bd-mono" x="480" y="60" text-anchor="middle">beacon serve</text>
  <rect class="bd-part" x="370" y="80" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="101" text-anchor="middle">网关</text>
  <text class="bd-text" x="480" y="118" text-anchor="middle">给机器用 · 17006 端口</text>
  <rect class="bd-part" x="370" y="142" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="163" text-anchor="middle">告警路由</text>
  <text class="bd-text" x="480" y="180" text-anchor="middle">分组、抑制、静默</text>
  <rect class="bd-part" x="370" y="204" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="225" text-anchor="middle">告警通知</text>
  <text class="bd-text" x="480" y="242" text-anchor="middle">人、通知渠道、Agent</text>
  <rect class="bd-part" x="370" y="266" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="287" text-anchor="middle">API、MCP</text>
  <text class="bd-text" x="480" y="304" text-anchor="middle">给人和 Agent 用 · 17001 端口</text>
  <rect class="bd-part" x="370" y="328" width="220" height="50" rx="10" />
  <text class="bd-title" x="480" y="349" text-anchor="middle">堡垒机</text>
  <text class="bd-text" x="480" y="366" text-anchor="middle">SSH · 17002 端口</text>
  <rect class="bd-box" x="731" y="28" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="64" text-anchor="middle">人</text>
  <text class="bd-text" x="845" y="84" text-anchor="middle">聊天工具、手机</text>
  <rect class="bd-box" x="731" y="158" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="194" text-anchor="middle">Agent</text>
  <text class="bd-text" x="845" y="214" text-anchor="middle">Claude Code、Codex……</text>
  <rect class="bd-box" x="731" y="288" width="228" height="84" rx="12" />
  <text class="bd-title" x="845" y="324" text-anchor="middle">机器</text>
  <text class="bd-text" x="845" y="344" text-anchor="middle">直连，或在 NAT 后</text>
  <path class="bd-line" d="M238 62 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="54" text-anchor="middle">检测结果</text>
  <path class="bd-line" d="M342 78 H238" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="94" text-anchor="middle">检测目标</text>
  <path class="bd-line" d="M238 200 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="192" text-anchor="middle">变更事件</text>
  <path class="bd-line" d="M342 322 H238" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="314" text-anchor="middle">样本</text>
  <path class="bd-line" d="M238 338 H342" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="290" y="354" text-anchor="middle">告警</text>
  <path class="bd-line" d="M618 62 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="54" text-anchor="middle">告警通知</text>
  <path class="bd-line" d="M722 78 H618" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="94" text-anchor="middle">认领、静默</text>
  <path class="bd-line" d="M618 192 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="184" text-anchor="middle">Webhook</text>
  <path class="bd-line" d="M722 208 H618" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="224" text-anchor="middle">REST、MCP、ssh</text>
  <path class="bd-line" d="M618 330 H722" marker-end="url(#bd-arrow)" />
  <text class="bd-text" x="670" y="322" text-anchor="middle">ssh</text>
</svg>
</div>

各部分的职责见[架构](../about/architecture.md)。

## 术语 {#terms}

| 术语 | 含义 |
| --- | --- |
| 中心 | 运行 `beacon` 服务的机器。 |
| 拨测节点 | 运行 `beacon-probe` 的机器，从它所在的位置检测服务。 |
| 监控项 | 一项检测，包括类型、目标、拨测节点、间隔和故障条件。 |
| 推送监控 | 用于必须按时上报的任务，例如备份。 |
| 告警 | 监控项或规则发现问题时产生，相关的告警合成一组。 |
| 静默 | 在结束时间之前，不发送匹配告警的通知。 |
| 计划维护 | 期间相关监控项不发通知，状态页会显示公告。 |
| 状态页 | 公开服务状态、历史、事件和维护的页面。 |
| 故障演练 | 用 `beacon drill fail` 制造的测试故障。 |
| 机器 | 登记在 Beacon 里的服务器或网络设备，可以直连、经过网关，也可以在 NAT 后。 |
| 授权规则 | 规定谁能用哪些机器、集群和数据库，用哪个账号。 |
| 会话 | 通过堡垒机登录机器的一次访问，有录像。 |
| 条目 | 密码库里的登录、笔记、支付卡、身份、SSH 密钥或 API 凭据。 |
| 集合 | 共享给人和用户组的一组条目。 |
| 角色 | 一个人能做什么：只读、普通用户、操作员、所有者。 |
| Agent | 获得人的授权、接替其工作的程序，例如 Claude Code、Codex。 |
| Agent 角色 | Agent 能做什么：只读、普通用户、操作员，不超过所有者的角色。 |
| 操作日志 | 谁在什么时候改了什么。 |

## 告警处理流程 {#how-an-alert-is-handled}

1. 拨测节点按间隔检测监控项，上报结果和失败原因。
2. 有多个拨测节点时，至少两个、且不少于上报结果的一半失败，才算故障。
3. Beacon 把相关的告警合成一组，等待 30 秒后发出第一次通知，严重故障只等 5 秒。被静默或处于计划维护的告警不通知。
4. 通知接收人和通知渠道，同时执行自愈规则，调用你授权的 Agent。
5. 严重告警无人认领时，10 分钟后发送飞书加急，15 分钟后发送 Pushover 通知（配置了才发送）。时间在**监控 › 通知规则**里修改。
6. 检测恢复正常后，告警恢复。
