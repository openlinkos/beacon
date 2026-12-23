---
sourceHash: sha256-cf17ee82
---

# 拨测节点

拨测节点是一台运行 `beacon-probe` 的小机器，放在用户所在的地方。检测什么、怎么检测，见[监控服务](../guide/monitoring.md)。

示例以[装在服务器上](install.md)里的参考部署为准，中心上的命令都通过 `docker exec beacon beacon …` 执行。

## 放在哪里 {#why-two-and-why-apart}

至少用两个拨测节点。有多个拨测节点时，单个拨测节点失败不算故障（[监控项什么时候算故障](../guide/monitoring.md#evaluation)）。

把拨测节点放在用户所在的地方，用他们使用的网络，并分散到不同网络上；用户分布在多个国家时，也分散到不同国家。同一网络上的两个拨测节点会受同一个网络故障影响。

目录给每个拨测节点一个 `region`：`overseas`（海外）或 `mainland`（大陆）。服务只在大陆访问不通时，按线路问题告警，不算故障。

拨测节点按地点和网络命名，不要用厂商名字，比如 `Germany - Frankfurt`、网络 `BGP`。名字是公开的，会显示在状态页和卡片上。

## Beacon 自身的拨测节点 {#beacons-own-location}

新安装自带一个拨测节点 `beacon`，从中心的网络检测每个监控项，不用安装，也不用令牌。它也在拨测节点列表里，默认名称是 **Beacon**。参考部署和试用部署默认关闭它（`compose.yaml` 里的 `BEACON_BUILTIN_PROBE: "off"`）。

在**监控 › 拨测节点**里打开 `beacon`，可以关闭它，或修改它的公开名称和地区（[系统设置](../reference/config.md#beacons-own-probe-location)）。关闭后，在这一页的 **…** 菜单里点 **Beacon 自身检测**重新开启。从没有它的旧版本升级后，它保持关闭。中心的主机上已经装了拨测程序时，两者只用一个，以免同一个地方算两次。

它能访问中心网络能访问的一切。中心宕机时它也停止工作，所以其他拨测节点要放在别处。

## 机器需要什么 {#what-the-machine-needs}

- **系统**：带 systemd 的 Linux，x86_64 或 arm64。
- **内存**：64 MB 空闲。拨测程序常驻内存约 15 到 20 MB，systemd 单元给它的软上限是 40 MB，硬上限是 64 MB。内存不足时，内核会先结束它。
- **网络**：能向网关发起 HTTPS 连接。拨测程序不开放端口，自身状态在 `127.0.0.1:17009/metrics` 上。
- **时钟同步**（chrony 或 systemd-timesyncd）。检测结果带时间戳，NTP 没开时安装脚本会警告。

## 安装一个拨测节点 {#install-a-location}

**先把拨测节点加进目录**。目录自带一个拨测节点 `edge-1`。要增加，在**监控 › 拨测节点**里点**添加节点**，或通过 API 添加，也可以修改 `catalog/locations.yaml` 再导入（[监控服务](../guide/monitoring.md#locations)）。目录里没有的 id 登记时会失败，提示 `location edge-2 is not in the catalogue`。

**登记拨测节点**，在中心上执行。令牌只显示这一次：

```bash
docker exec beacon beacon enroll probe edge-1 > edge-1.token
```

应该看到 `enrolled probe-edge-1 (probe:write, expires …); the token above is not shown again`。`edge-1.token` 里是一行以 `lbt_` 开头的令牌。

**安装拨测程序**。把 `/opt/beacon/probe/` 目录和 `edge-1.token` 复制到拨测节点上，以 root 执行：

```bash
sh probe/install.sh -gateway https://metrics.example.com -token-file edge-1.token
```

脚本安装与这份参考部署相配的 `beacon-probe` 版本。可以用两个参数改变：

- `-version` 指定别的版本；
- `-binary FILE` 安装自己下载的文件，用于访问不了 GitHub 的机器。

脚本会创建 `beacon-probe` 用户，下载拨测程序并用 `SHA256SUMS` 核对，安装令牌、systemd 单元 `beacon-probe` 和 `beacon-heartbeat` 小工具，启动后等网关收下第一次推送。成功时最后输出：

```
edge-1: beacon-probe beacon …; installed: token agent.env beacon-probe beacon-probe.service beacon-heartbeat; 13 MB resident
the gateway at https://metrics.example.com accepted the first push; the location's results arrive every minute
```

### 安装没有成功 {#when-it-does-not-end-like-that}

如果脚本以 `no push accepted by … within 150 seconds` 结束，在拨测节点上运行 `journalctl -u beacon-probe -n 50`：

- **`401`**：令牌文件不是 `enroll` 打印的那个。重新登记一次，复制新文件过去。
- **`403` 加 `location.inactive`**：目录里没有这个拨测节点，或者同名的 `vps` 资源已经过期。补上目录并导入。
- **连接错误**：这台机器连不上网关域名的 443 端口。

## 安装之后 {#after-the-install}

- **修改检测内容**：在中心修改监控项。拨测程序每分钟拉取一次，不用改动拨测节点。
- **更新拨测程序**：复制一份新的 `probe/` 目录，再执行一遍同样的命令，用 `-version vX.Y.Z` 指定版本。可以重复执行，只替换有变化的部分。
- **需要在拨测节点上另外设置的监控项**：[Docker 容器](../reference/monitors.md#docker)、[Docker 主机上的容器](../reference/monitors.md#docker-hosts)、[Tailscale ping](../reference/monitors.md#tailscale)、[真实浏览器里的页面](../reference/monitors.md#browser)。能访问 Docker 套接字就等于有主机的 root 权限，要用只允许查看容器的套接字代理。
- **线路慢或易断**：在目录里设置这个拨测节点的 `probe.timeout`，放宽它对所有监控项的超时；`probe.retries` 让没收到应答的检测立刻重试（[拨测节点](../guide/monitoring.md#locations)）。
- **机器上要上报的任务**，比如备份：结束时执行 `beacon-heartbeat <name>`，对应一个 `machine` 为本拨测节点的推送监控（[推送监控](../guide/heartbeats.md)）。
- **查看拨测程序的状态**：拨测节点的 `127.0.0.1:17009/metrics`，有最近一次推送、失败次数，以及网关连不上时暂存结果的磁盘队列。
