---
sourceHash: sha256-efd1af42
---

# 常见问题

下面的命令都在 `compose.yaml` 所在的目录运行。

## 打开和登录 {#sign-in}

### 打不开页面 {#cannot-open}

先运行 `docker compose ps`，`beacon` 和 `victoriametrics` 都应该在运行，用了自带 HTTPS 的还有 `caddy`。如果有服务没有运行，查看 `docker compose logs beacon` 里的报错。

服务都在运行，但 `http://服务器IP:17001` 无法打开，属于正常情况，因为这个端口只对服务器本机开放。服务器上的 Beacon 需要[通过域名访问](https.md)。

### 证书无效 {#certificate}

证书申请失败，通常是因为域名没有解析到这台服务器，或者 80、443 端口没有放行。检查这两项，具体原因见 `docker compose logs caddy`。

### 提示端口被占用 {#port-in-use}

如果被占用的是 80 或 443 端口，说明服务器上已有反向代理。把 `.env` 里的 `COMPOSE_PROFILES=https` 删掉，改为[让这个代理转发到 Beacon](https.md#own-proxy)。

### 登录后又回到登录页 {#sign-in-again}

这通常是因为打开 Beacon 时用的是 `http://` 的地址。浏览器只在 `https://` 的地址上保持登录，唯一的例外是在安装 Beacon 的电脑上打开 `http://localhost:17001`。改用 `https://` 的域名重新登录。

### 创建账号的链接失效 {#setup-link}

链接 30 分钟后失效，用过一次也会失效。重新运行 `docker compose exec beacon beacon setup`，可以生成新的链接。

### 忘记所有者的密码 {#owner-password}

在服务器上运行下面的命令，打开它输出的链接，设一个新密码。

::: warning
用这种方式重设密码，会同时移除这个账号的 SSH 公钥和通行密钥，之后需要重新添加。
:::

```bash
docker compose exec beacon beacon user reset 用户名
```

如果用户名也忘记了，运行 `docker compose exec beacon beacon user list` 查看。

### 丢失两步验证的手机 {#lost-two-step}

先尝试用恢复码登录。没有恢复码时，请所有者为你[重置两步验证](people.md#recover)。如果你是唯一的所有者，在服务器上运行：

```bash
docker compose exec beacon beacon user two-factor-reset 用户名
```

## 机器 {#machines}

### 机器没有就绪 {#machine-not-ready}

打开这台机器的页面，点**检测 SSH**，看它报的是哪一种结果：

| 结果 | 怎么做 |
| --- | --- |
| **不可达** | 检查地址和端口，在机器的防火墙里放行 Beacon 的地址。机器在内网时，[让它主动连接](../reference/ssh.md#behind-nat) |
| **登录失败** | 在**接入**里复制脚本，到机器上以 root 重新运行一次。如果使用的账号不是 `beacon`，先确认机器上有这个账号 |
| **主机密钥已变** | 如果这台机器重装过系统，在 **⋯** 菜单里点**移除**，再重新添加。如果没有重装过，先不要连接，查清密钥变化的原因 |
| **握手失败** | 在机器上运行 `sshd -t`，再看 sshd 的日志 |
| **已超时** | 稍后再检测一次。如果仍然超时，检查 Beacon 到这台机器的网络 |
| **未使用证书** | 这台机器的 sshd 没有验证身份就允许登录。检查 `PermitEmptyPasswords` 等认证设置 |
| **机器离线** | 在机器上运行 `systemctl restart beacon-connector` |
| **网关不可达** | 先让作为网关的那台机器就绪 |

### 自己电脑上的 ssh 连不上 {#ssh-port}

- 连接超时：服务器的 17002 端口没有放行。如果域名接入了 CDN，还需要[单独设置 SSH 地址](https.md#ports)。
- 提示 `Permission denied`：你的公钥还没有添加到 Beacon，在**我的账号**里[添加 SSH 公钥](login.md#own-client)。

## 监控 {#monitoring}

### 监控项一直是“未知” {#monitor-unknown}

监控项经拨测节点检测后才有状态。打开**监控 › 拨测节点**，确认至少有一个节点显示**上报正常**。对显示**未上报**的节点，到节点所在的机器上查看 `docker logs beacon-probe`。

推送类型的监控项，要等定时任务第一次访问推送地址后才有状态。

### 监控本机服务时显示“故障” {#localhost}

Beacon 运行在容器里，容器里的 `localhost` 指向容器本身，而不是这台服务器。把监控项里的地址换成服务器的内网地址。

### 没有收到通知 {#no-notification}

打开这条告警，看**通知记录**。其中记录了每个渠道是否发送成功，以及失败的原因。

如果记录里没有任何渠道，说明这个监控项没有选择通知渠道。在监控项里勾选一个渠道，再到**通知渠道**里点**发送测试**，确认可以收到。

## 接下来 {#next}

- [在 GitHub 上报告其他问题](https://github.com/openlinkos/beacon/issues)
