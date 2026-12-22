---
sourceHash: sha256-bacf4ec8
layout: home
title: 自托管的监控、堡垒机、密码库
---

<OlHero command="git clone https://github.com/openlinkos/beacon.git && cd beacon/deploy/try && sh up.sh">
  <template #title>自托管的监控、堡垒机、密码库</template>
  <template #actions>
    <a href="/zh/guide/quickstart">试用</a>
    <a class="ghost" href="/zh/self-hosting/install">安装</a>
    <a class="ghost" href="https://github.com/openlinkos/beacon">GitHub</a>
  </template>
</OlHero>

## 功能 {#functions}

### 监控 {#monitoring}

从多个拨测节点检测服务，出故障时通知相关人员，并发布状态页。[监控服务](/zh/guide/monitoring)。

### 堡垒机 {#bastion}

用浏览器或自己的客户端登录机器、Kubernetes 集群和数据库。按授权规则访问，会话都有录像。[管理机器](/zh/guide/machines)。

### 密码库 {#vault}

保存密码、密钥和 API 凭据，并共享给团队。[密码库](/zh/guide/vault)。

## 授权 Agent {#agents}

Agent 可以接替你的工作：处理告警、操作机器、使用密码库里的凭据。[授权 Agent 处理告警](/zh/guide/on-call)。

<OlLogos label="支持的 Agent 和工具" :items="[
  { name: 'Claude Code', href: '/zh/integrations/claude-code' },
  { name: 'Codex', href: '/zh/integrations/codex' },
  { name: 'Cursor', href: '/zh/integrations/cursor' },
  { name: '其他 MCP 客户端', href: '/zh/integrations/mcp-clients' },
  { name: 'Webhook', href: '/zh/integrations/webhooks' },
  { name: 'GitHub Actions', href: '/zh/integrations/github-actions' },
  { name: '飞书', href: '/zh/integrations/feishu' },
]" />

## 安装 {#install}

需要一台 2 核 4 GB 的 Linux 机器、Docker 和两个域名。[装在服务器上](/zh/self-hosting/install)。

```bash
git clone https://github.com/openlinkos/beacon.git
sudo cp -r beacon/deploy /opt/beacon && cd /opt/beacon
sudo ./install.sh
```
