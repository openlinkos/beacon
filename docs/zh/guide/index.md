---
sourceHash: sha256-f6aa1bf8
---


# Beacon 是什么

Beacon 是自托管的运维服务，有监控、堡垒机、密码库三项功能。人可以授权 Agent 接替自己的工作。

## 监控 {#monitoring}

从多个拨测节点检测服务，出故障时通知相关人员，并发布状态页。见[监控服务](monitoring.md)。

## 堡垒机 {#bastion}

用浏览器或自己的客户端登录机器、Kubernetes 集群和数据库。授权规则规定谁能用什么，会话都有录像。见[管理机器](machines.md)。

## 密码库 {#vault}

保存密码、密钥和 API 凭据，并共享给团队。见[密码库](vault.md)。

## 授权 Agent {#agents}

Claude Code、Codex 等 Agent 可以接替你处理告警、操作机器。你决定它的角色、能用的机器和有效期，随时可以吊销。见[授权 Agent 处理告警](on-call.md)。

## 开始使用 {#get-started}

- [在本机试一试](quickstart.md)
- [装在服务器上](../self-hosting/install.md)
- [使用 Beacon](using-beacon.md)
