---
sourceHash: sha256-317e314c
---

# 升级

把一个运行中的中心从一个版本挪到下一个，再挪回来，就是 `.env` 里的一行加一次 `install.sh`。

脚本拉取新镜像，用各自的镜像校验部署里的文件。然后重建 Beacon 容器，等它健康。状态、设置、密钥和配置都留在原地，也就是 Beacon 的数据库里。

示例以[装在服务器上](install.md)的参考部署为准，在中心的 `/opt/beacon` 下执行。

## 升级改什么，留什么 {#what-an-upgrade-touches-what-it-keeps}

| 改变 | 不变 |
| --- | --- |
| `beacon` 容器，按 `.env` 里 `BEACON_VERSION` 指名的镜像（`ghcr.io/openlinkos/beacon:vX.Y.Z`）重建 | `beacon-data` 卷里的 `master.key`、`beacon.db` 和 `recordings/`：账号、Agent 和令牌，设置和它的密钥，目录和监控（它们就在那个数据库里），告警组，密码库，审计日志 |
| VictoriaMetrics、vmalert 和 Caddy，只在你换用新的 `compose.yaml` 时：它们的镜像按摘要钉住，跟仓库一起走 | `/opt/beacon`：`.env`、`secrets/`、`catalog/`、`monitors/` 是你的；升级不写它们 |
| | `victoriametrics-data` 和 `caddy-data` 两个卷 |

Beacon 没有要你手工执行的迁移。它打开同一个 `beacon.db`，把缺的部分补上。

升级期间：

- **中断只是容器重建**。几秒钟，开着的 SSH 会话会结束。到这里为止做过的事都有记录（见[通道保证什么，不保证什么](security.md#the-ssh-channel)）。
- **不丢检测结果**。网关停着的时间里，每个检测点把结果暂存在磁盘上，最多 64 MB，恢复了就补发。
- **告警组在重启后仍在**。触发中的告警之后还在 `list_alerts` 里。

### 从还没有 SQL 数据库的版本升级 {#from-a-version-before-the-sql-database}

0.3.0-rc.16 及更早的版本把状态存在 bbolt 文件 `status.db` 里。新版本首次启动时，会在一个事务里把这个文件迁进 `beacon.db`。提交前它核对每个桶的条数，并把旧文件改名为 `status.db.pre-sql`。参考部署那样的状态，用时以毫秒计。

要退回：

1. 停掉 Beacon。
2. 把 `status.db.pre-sql` 改回 `status.db`。
3. 删掉 `beacon.db` 及其 `-wal`、`-shm` 文件。
4. 启动旧版本。

旧版本有升级前的一切，没有升级之后的。

### 换成子网固定的 compose 文件 {#to-a-compose-file-with-a-fixed-subnet}

参考部署的 `compose.yaml` 给网络固定了子网，好让 Caddy 一直用 Beacon 信任的那个地址发 `X-Forwarded-For`。用这个文件第一次运行 `install.sh` 时，它发现旧网络没有固定子网，就重建网络。四个容器会停一下，数据卷保留。同时把设置项 `trusted_proxies` 改成 `172.30.17.10`（**设置 › 常规**里的**受信任的代理**，或 `PATCH /api/v1/settings/general`）；还信任 `172.16.0.0/12` 的中心，会信任网络里的每个容器。

### 从 0.3.0-rc.51 或更早的版本升级：设置放进数据库 {#to-database-settings}

从 0.3.0-rc.52 起，Beacon 不再读 `config.yaml`、`*_file` 密钥文件和 `-config` 参数：设置和密钥都在它的数据库里。旧文件没有谁再读，所以它里面的设置不会自己搬过来。启动时数据库里还没有设置，Beacon 就从 `BEACON_*` 环境变量取初始值（见[启动参数与初始环境变量](configuration.md#startup-flags-and-seed-variables)），没给的自己生成，SSH 通道的密钥和规则令牌也在其中。

你要做的：

1. **保留 SSH 通道的密钥和规则令牌。** 否则 Beacon 会生成新的，每台机器都得改为信任新的证书颁发机构。新版本第一次启动之前，在新的 `compose.yaml` 里给 `beacon` 服务挂上旧的密钥文件，并写明位置：

   ```yaml
       environment:
         BEACON_SSH_HOST_KEY_FILE: /etc/beacon/secrets/ssh-host-key
         BEACON_SSH_CA_KEY_FILE: /etc/beacon/secrets/ssh-ca-key
         BEACON_RULES_TOKEN_FILE: /etc/beacon/secrets/rules-token
       volumes:
         - ./secrets:/etc/beacon/secrets:ro
   ```

   用你的 `config.yaml` 在 `ssh.host_key_file`、`ssh.ca_key_file` 和 `rules.token_file` 里写的文件。两把 SSH 密钥要一起给才会被采用。VictoriaMetrics 设了密码时，再加上 `BEACON_VM_USER` 和 `BEACON_VM_PASSWORD_FILE`。这些只在那次首次启动时读取。
2. **按[下面](#upgrade-the-centre)的步骤升级。** 之后 `beacon ssh status` 显示的主机密钥，应当就是机器已经固定的那一把。
3. **把 `config.yaml` 里其余的内容录入设置**：
   - 飞书应用与群机器人、升级、Pushover、Bark 和 healthchecks.io 在**设置 › 告警**，Agent 的钩子在同一页的 **Agent 钩子**下录入；
   - 链接和品牌在**设置 › 常规**；
   - SSH 通道的保留时长和录像在**设置 › SSH 通道**。

   表单里没有的键，比如 `routing` 和 `feishu` 的其余字段，用 `PATCH /api/v1/settings/{section}` 或 `PUT /api/v1/settings` 写入（[系统设置](../reference/config.md)列出每个键和它所在的分区）。原来的通知 Webhook 和 Slack 目的地，改为添加成[通知渠道](../guide/monitoring.md#channels)。
4. **收尾**：设置录完之后，从 `beacon` 服务里去掉这三个变量和 `secrets` 挂载；`config.yaml` 和旧的密钥文件只在还需要时留着。密钥现在在数据库里，由 `master.key` 封存（见[备份与恢复](backup.md)）；vmalert 继续读 `install.sh` 写出的 `secrets/rules-token`。

### 从 0.3.0-rc.53 或更早的版本升级：监控、通知渠道、密码库和访问规则 {#to-monitors}

带监控的版本第一次启动时，会在最先拿到主节点租约的实例上把配置改一次。再次启动不会再改。会自动迁移的有：

- **目标集、模块文件和心跳变成监控**，在 `beacon config history` 里是一次修改（`heartbeats, target sets and modules became monitors`）。只有一个目标的服务保留原名作为监控的 id，所以状态页、静默和告警历史都还能找到它。心跳变成同名的推送监控（见[推送监控](../guide/heartbeats.md#heartbeats)）。
- **通知 Webhook 和 Slack 两个设置变成默认的[通知渠道](../guide/monitoring.md#channels)**，地址和密钥不变。旧设置还在的时候，Beacon 继续通过它发送，对应的渠道保持安静。

  清掉旧设置（在**通知渠道**里这个渠道上点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 把它的密钥设为 `""`），渠道就接手。带签名 Webhook 的接收端之后收到的是渠道的载荷，`version` 2：`delivery`、`event`、`at`、`title`、`text` 和 `alert`（`id`、`episode`、`severity`、`monitor`、`service`、`reason`、`url`）。清掉旧设置之前，先更新接收端。
- **团队凭据变成密码库条目**，保留原来的 id 和 Agent 的授权，每个都放进以原来的库命名的集合（见[密码库](../guide/vault.md)）。防回滚记录仍在数据目录的 `team-credentials/epochs`。
- **每个令牌、Agent 和人自己的机器列表，变成各自的一条访问规则**（见[访问规则](../reference/permissions.md#access-rules)）。`beacon agent add` 和 `beacon token create` 的 `-machines` 仍然设置它。

你要做的：

1. **换上新的部署文件，尤其是 `rules/`**（见下面第 2 步）。`ServiceDown`、`ServiceDegraded`、`MainlandPathDegraded`、`CertificateExpiring` 和 `DomainExpiring` 现在由 Beacon 自己产生，所以参考规则去掉了可用性、证书和心跳的规则。留在 `rules/` 里的旧规则会把同样的告警再发一遍。新的 `compose.yaml` 在原来挂载 `targets/` 的地方挂载 `monitors/`。
2. **把配置留成文件**，如果你用 git 管理它：升级完成后导出一次，用导出的结果替换 `catalog/` 和 `targets/`。

   ```bash
   docker exec beacon beacon config export /var/lib/beacon/export
   sudo docker cp beacon:/var/lib/beacon/export/. /opt/beacon/
   sudo mv /opt/beacon/targets /opt/beacon/targets.pre-monitors
   ```

3. **方便的时候，让任务改用推送监控的令牌**（`POST /api/v1/monitors/{id}/push-token`）。在此之前，心跳令牌和 `beacon-heartbeat` 照常可用。

要退回到这个版本之前，[恢复升级前做的备份](backup.md#restore)：更早的版本不读监控、通知渠道、密码库条目和访问规则。

### 换成显式的机器访问 {#to-explicit-machine-access}

带显式机器访问的版本第一次启动时，会把每个凭据迁过去，只迁一次：每个凭据保留什么，见[机器访问](../reference/permissions.md#machine-access)。凭据点名的机器存在旧版本不读的键下。旧版本读的那个键里只有一个任何机器都不可能用的名字，所以更早的版本在这个数据库上启动，用任何令牌、Agent 或 OAuth 登录都到不了任何机器。人在那里仍按角色访问机器，和以前一样。

开了高可用时，主备两个实例要跑同一个版本，一起升级。迁移在最先拿到 leader 租约的那个实例上执行。之后拿到租约的旧版本实例，用任何凭据都到不了任何机器。

## 选一个版本 {#pick-a-version}

- [更新日志](../changelog.md)写明每个版本改了什么。[发布页](https://github.com/openlinkos/beacon/releases)列出各个标签。预发布版带 `-rc.N`。
- 只有最新的小版本及其候选版本有修复，[安全政策](https://github.com/openlinkos/beacon/blob/main/SECURITY.md)是这么定的。请挪到最新的标签，而不是更旧的小版本。

## 升级中心 {#upgrade-the-centre}

1. **先备份状态**：[备份与恢复](backup.md#back-up)里的四步，一分钟的活。升级之所以是个安全的时刻，正因为你退得回去。

2. **取该版本的部署文件**。推荐这样做：钉住的镜像摘要、规则和操作手册都跟仓库一起走。留一份 `/opt/beacon` 作退路。然后在当初安装用的克隆里：

   ```bash
   sudo cp -a /opt/beacon /opt/beacon.bak
   cd beacon/deploy
   git fetch --tags && git checkout vX.Y.Z        # 或者 git pull，跟着 main 走
   sudo cp -a install.sh compose.yaml Caddyfile .env.example /opt/beacon/
   sudo cp -a metrics rules runbooks probe /opt/beacon/
   ```

   `catalog/` 和 `monitors/` 是你的，不会被覆盖：首次启动之后，配置在 Beacon 的数据库里。`git diff vOLD..vX.Y.Z -- catalog monitors` 能看出初始文件改了什么，需要的话手工并进你的那份。设置也在数据库里，所以没有文件需要合并。

3. **在 `.env` 里抬高版本**：

   ```bash
   cd /opt/beacon
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vX.Y.Z/' .env
   ```

4. **运行安装脚本**，任何时候运行都安全：

   ```bash
   sudo ./install.sh
   ```

   带着新标签，它会：

   - 拉取新镜像；
   - 用各自的镜像校验 compose 文件、Caddyfile 和规则；
   - 用 `docker compose up -d` 重建 Beacon 容器；
   - 等全部四个容器健康、规则引擎的第一条告警到达网关。

   哪个文件校验不过，升级就在碰运行中的服务之前停下。结尾应该和初次安装一样，看到 `Beacon is up (…s)`。

5. **检查**版本、容器和状态：

   ```bash
   docker exec beacon beacon version   # beacon vX.Y.Z (…)
   docker compose ps                   # 四个容器，healthy
   docker exec beacon beacon config history
   ```

   `config history` 列出你记得的那些版本，这正是数据库在说话。想完整走一遍链路，可以来一次演练：`docker exec beacon beacon drill fail 15m`，见[演练一次故障](../guide/drills.md)。

## 先中心，后检测点 {#centre-first-then-the-probes}

检测协议在两个方向上都被各版本共享：

- 旧的 `beacon-probe` 对新的中心照常工作；
- 新的检测点对旧的中心，没听说过的功能就不用，照常跑。

所以先升级中心，检测点什么时候方便什么时候升。命令在[检测点位置](probes.md)：`sh probe/install.sh -gateway … -version vX.Y.Z`。它可重复运行，只在二进制变了时重启服务。

## 回退 {#roll-back}

1. **把上一个标签放回去**，再跑一次安装脚本：

   ```bash
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vOLD/' .env
   sudo ./install.sh
   ```

2. **数据库不是障碍**。新版本写下的记录带着旧版本不读的字段，旧版本只是不读它们。回去的路上什么都不改写。有两个例外：
   - 退回到有监控之前的版本（[从 0.3.0-rc.53 或更早的版本升级](#to-monitors)）需要备份；
   - 退回到显式机器访问之前的版本，每个令牌、Agent 和 OAuth 登录都没有 SSH 机器可用，直到再次升级（[换成显式的机器访问](#to-explicit-machine-access)）。那个版本新建或修改的凭据，下次升级之后到不了任何机器，直到重新给它访问。
3. **把部署文件放回去**，如果第 2 步还换了部署文件。用当时留的那份恢复：`sudo cp -a /opt/beacon.bak/. /opt/beacon/`。
4. **再往后**，就[从备份恢复](backup.md#restore)。

## 接下来 {#what-next}

- [备份与恢复](backup.md)：拷什么、多久拷一次、怎么倒回去。
- 升级没有以 `Beacon is up` 收尾时，见[常见问题](troubleshooting.md)。
