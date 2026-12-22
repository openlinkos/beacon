---
sourceHash: sha256-df02045c
---

# 部署方式

一套部署包括三部分：

- **中心**：运行 Beacon，成员、Agent 和机器都连接它。
- **拨测节点**：放在用户所在的地方。
- **机器**：成员和 Agent 通过 Beacon 登录的服务器。

| 方式 | 用途 | 做法 |
| --- | --- | --- |
| [在本机试一试](../guide/quickstart.md) | 试用 | `deploy/try/`：一个 compose 文件，含 Beacon、VictoriaMetrics、vmalert、一个拨测节点和一台演示机器。不需要域名和证书，地址是 `http://localhost:17001` |
| [装在服务器上](install.md) | 正式使用 | `deploy/`：用 `install.sh` 启动 Beacon、VictoriaMetrics、vmalert 和 Caddy。需要两个域名，证书由 Let's Encrypt 签发 |
| [拨测节点](probes.md) | 扩展 | 在用户所在地区的小型 Linux 机器上运行 `deploy/probe/install.sh` |

中心也可以[不用 Docker](install.md#without-docker)，直接运行二进制文件。

## 每个部分需要什么 {#what-each-part-needs}

| 部分 | 需要 |
| --- | --- |
| 中心 | Linux，2 核 CPU、4 GB 内存、40 GB 磁盘。Docker Engine 和 Compose v2。OpenSSH 客户端（`ssh-keygen`） |
| 拨测节点 | 带 systemd 的 Linux，x86_64 或 arm64，有 64 MB 空闲内存 |
| 机器 | 中心能连到它的 SSH 端口；连不到时见 [NAT 后面的机器](../guide/machines.md#machines-behind-nat) |
| 试用 | 一台装了 Docker 的笔记本电脑 |

中心空闲时约占 200 MB 内存。参考 compose 文件给四个容器的内存上限是 256 MB（Beacon）、1 GB（VictoriaMetrics）、256 MB（vmalert）、128 MB（Caddy）。

## 端口 {#ports}

| 端口 | 用途 | 从哪里访问 | 参考部署中的状态 |
| --- | --- | --- | --- |
| 80 和 443，TCP（443 还有 UDP，用于 HTTP/3） | Caddy：申请证书，为两个域名提供 HTTPS | 公网 | 发布 |
| 17001 | Beacon：公开状态页、`/workspace` 控制台、API `/api/v1`、MCP `/mcp`、`kubectl` 访问集群的 `/k8s/CLUSTER`、`/healthz` | 成员和 Agent，通过 Caddy 上给人用的域名 | 只绑定 127.0.0.1 |
| 17002 | SSH 服务：`ssh`、`scp`、`sftp`、`rsync` | 成员和 Agent 所在的地方 | 直接发布，不经过代理 |
| 17006 | 网关：拨测节点拉取检测内容、推送结果，任务向推送监控上报，规则引擎和 Flux 发送告警和变更事件 | 机器，通过 Caddy 上给机器用的域名；装在中心上的拨测节点用 `127.0.0.1:17006` | 只绑定 127.0.0.1 |
| 8428 | VictoriaMetrics，界面在 `/vmui` | 仅中心 | 只绑定 127.0.0.1 |
| 8880 | vmalert 的界面 | 仅中心 | 只绑定 127.0.0.1 |

Beacon 的三个监听地址由 `beacon serve` 的参数 `-listen`、`-gateway-listen` 和 `-ssh-listen` 指定（[配置](configuration.md#startup-flags-and-seed-variables)）。

Beacon 只在 Caddy 发来请求时才从 `X-Forwarded-For` 取客户端地址。compose 网络的子网固定为 `172.30.17.0/24`，Caddy 的地址固定为 `172.30.17.10`，设置项 `trusted_proxies` 只写这一个地址（初始值由 `compose.yaml` 里的 `BEACON_TRUSTED_PROXIES` 给出）。这样，其他容器和这台机器上的进程都不能冒充客户端地址。子网已被占用时，`compose.yaml` 和设置项 `trusted_proxies` 要一起改。

## 接下来 {#where-to-go-from-here}

- [在本机试一试](../guide/quickstart.md)
- [装在服务器上](install.md)
- [拨测节点](probes.md)
- [配置](configuration.md)
- [升级](upgrade.md)
- [跑在 PostgreSQL 上](postgres.md)
- [备份恢复](backup.md)
- [安全模型](security.md)
- [常见问题](troubleshooting.md)
