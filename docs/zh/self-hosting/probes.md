---
sourceHash: sha256-ef5318fe
---

# 检测点位置

检测点是运行 `beacon-probe` 的一台小机器，放在用户所在的地方。本页说明检测点放在哪里值得、机器需要什么、怎样安装和更新检测程序。

检测程序每分钟向中心询问要检测什么，检测完把结果推送回去。检测点检测什么、怎么检测，是另一个问题：见[检测一个服务](../guide/monitoring.md)。

示例以[装在服务器上](install.md)里的参考部署为准，中心上的命令都通过 `docker exec beacon beacon …` 执行。

## 为什么是两个，为什么要分开 {#why-two-and-why-apart}

Beacon 靠多个检测点的一致判断，来区分真正的故障和偶尔的抖动。每个监控由 Beacon 自己判断（见[监控什么时候算故障](../guide/monitoring.md#evaluation)）：

- 一个检测点连续失败的次数超过监控的 `retries`，才算它判定这个监控失败；
- 至少两个检测点失败，并且至少占上报检测点的一半，才算监控宕机。

单个检测点说坏了，永远不算故障。所以第一个检测点带来数据，第二个才带来告警。此后每加一个，结论更难被质疑，覆盖也更宽。

把检测点放在用户所在的地方，用他们使用的网络。同一网络上的两个检测点会共享这个网络的故障，也会一起看错。所以把检测点分散到不同网络上；如果用户分布在多个国家，也分散到不同国家。

目录给每个检测点一个 `region`：`overseas`（海外）或 `mainland`（大陆）。Beacon 会比较两者。只有大陆访问不通的服务是路径问题，不是故障，告警也按路径问题发。

检测点按地点和网络命名，永远不要用厂商名字，比如 `Germany - Frankfurt`、网络 `BGP`。名字是公开的，显示在状态页和卡片上。

## Beacon 自身的检测点 {#beacons-own-location}

中心从自身检查，什么都不用装。新安装自带一个检测点 `beacon`：检测程序自己的代码在 Beacon 的进程里运行，从中心的网络检查每个监控项，结果经网关自己的路由推送。网关像对待任何检测点一样给它打标签、过滤和判断，这个检测点也不用令牌。它出现在检测点列表里，标着 **Beacon 自身**。

**设置 › 从 Beacon 自身检查**可以开关它，并给它公开名称和地区（[系统设置](../reference/config.md#beacons-own-probe-location)）。在它之前的安装默认关闭，因为中心的主机上可能已经有检测程序作为独立的检测点在运行：两者关掉一个，免得同一个地方被算两次。从这里检查时，监控项能访问中心网络能访问的一切。

它是个合格的第二个检测点，却不适合做唯一的一个：中心挂了，它也一起挂。其他检测点放到别处。

## 机器需要什么 {#what-the-machine-needs}

- **系统**：任何带 systemd 的 Linux，x86_64 或 arm64。
- **内存**：有 64 MB 空闲。检测程序常驻内存约 15 到 20 MB。systemd 单元给它的软上限是 40 MB，硬上限是 64 MB。单元还告诉内核，内存紧张时先牺牲它，因为检测点常常和它所服务的程序挤在同一台小机器上。
- **网络**：向网关发起 HTTPS 连接。检测程序不监听端口。自身状态在 `127.0.0.1:17009/metrics` 上，供类似 `journalctl` 的排查用。
- **同步的时钟**（chrony 或 systemd-timesyncd）。检测结果带时间戳，安装脚本发现 NTP 没开时会警告。

## 安装一个检测点 {#install-a-location}

**先把检测点放进目录**。登记一个目录里没有的 id 会失败，提示 `location edge-2 is not in the catalogue`。目录自带一个检测点 `edge-1`。增加更多，要么改 `catalog/locations.yaml` 再导入，要么走 API 和 MCP。两种做法都在[检测一个服务](../guide/monitoring.md#locations)里。

**登记检测点**，在中心上执行。令牌只打印这一次，之后只有网关收到的内容算数：

```bash
docker exec beacon beacon enroll probe edge-1 > edge-1.token
```

应该看到 `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`。`edge-1.token` 里是一行以 `lbt_` 开头的令牌。

**安装检测程序**。把 `/opt/beacon/probe/` 目录和 `edge-1.token` 复制到检测点机器上，以 root 执行：

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

脚本安装与这份参考部署相配的 `beacon-probe` 版本。检测程序和服务一起发布。有两个参数可以改变这一点：

- `-version` 指定别的版本；
- `-binary FILE` 安装你自己下载的文件，用于访问不了 GitHub 的机器。

然后脚本会：

1. 创建 `beacon-probe` 用户；
2. 按机器架构下载检测程序，用发布页的 `SHA256SUMS` 核对；
3. 安装令牌，只有这个用户能读；
4. 装好 systemd 单元 `beacon-probe` 和 `beacon-heartbeat` 小工具；
5. 启动检测程序，然后等网关收下第一次推送。

大约 10 秒。最后输出：

```
edge-1: beacon-probe beacon 0.3.0-rc.23 …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

### 结果不是这样的时候 {#when-it-does-not-end-like-that}

如果脚本以 `no push accepted by … within 150 seconds` 结束，在检测点机器上运行 `journalctl -u beacon-probe -n 50`：

- **`401`**：令牌文件不是 `enroll` 打印的那个。重新登记一次，复制新文件过去。
- **`403` 加 `location.inactive`**：目录里没有这个检测点，或者它受一个 `vps` 资源约束，而资源的日期已过。补上目录并导入。
- **连接错误**：这台机器连不上网关域名的 443 端口。

关于时钟的警告也要处理，原因如上。

## 装好之后 {#after-the-install}

- **监控来自中心**。检测程序每分钟拉取网关交给它的内容，按每个监控自己的间隔检测。改检测内容或方式，都不用再动检测点。
- **更新检测程序**：复制一份新的 `probe/` 目录，再执行一遍同样的命令，用 `-version vX.Y.Z` 指定版本。脚本是幂等的，只替换有变化的部分。检测程序和服务一起发布，所以新取的 `deploy/` 里的版本与中心相配。
- **检测点自己主机上的容器**由 `docker` 监控检测，前提是检测点能问到主机上的 Docker Engine（`-docker-host`）。这个访问权限等于主机上的 root，所以请给检测点一个只允许查看容器的套接字代理：[Docker 容器](../guide/monitoring.md#docker)。
- **Docker 主机上的容器**（`docker` 监控指定的、在 TCP 上监听的 Engine）在检测点上什么都不用装；Engine 要求 TLS 时，只需把客户端证书、私钥和 CA 放进检测点的密钥目录：[在 Docker 主机上](../guide/monitoring.md#docker-hosts)。
- **tailnet 里的节点**由 `tailscale` 监控通过检测点所在主机上的 Tailscale 去 ping：用它的 `tailscaled` 套接字，任何本地用户都可以用（在容器里要挂载进去），或者用 `-tailscale-socket` 指定：[Tailscale ping](../guide/monitoring.md#tailscale)。
- **真实浏览器里的页面**由 `browser` 监控检测，前提是给检测点配一个可驱动的 Chromium（`-browser`，或 `/etc/beacon-probe/agent.env` 里的 `BEACON_PROBE_BROWSER`）：同一主机上的，或者别处的浏览器服务。检测点自己不运行浏览器，所以仍然很小；浏览器本身另需几百 MB 内存：[真实浏览器里的页面](../guide/monitoring.md#browser)。
- **慢路径或易断的连接**是检测点自己的属性，不是每个监控的。目录里的 `probe.timeout` 只为这一个检测点放宽所有监控的超时。`probe.retries` 让没收到应答的检测立刻重试一次（[检测点](../guide/monitoring.md#locations)）。
- **机器上要报到的任务**，比如备份，结束时执行 `beacon-heartbeat <name>`，对应一个 `machine` 为本检测点的推送监控。安装脚本已经把它装在检测程序旁边。其余见[推送监控与到期资源](../guide/heartbeats.md)。
- **检测程序自己的状态**在检测点机器的 `127.0.0.1:17009/metrics` 上：最近一次推送、失败，以及网关连不上时暂存结果的磁盘队列。
