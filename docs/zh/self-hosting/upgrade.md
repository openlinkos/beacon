---
sourceHash: sha256-e985f9af
---

# 升级

升级和回退都是修改 `.env` 里的版本，再运行一次 `install.sh`。

示例以[装在服务器上](install.md)的参考部署为准，在中心的 `/opt/beacon` 下执行。

## 升级的影响范围 {#what-an-upgrade-touches-what-it-keeps}

| 改变 | 不变 |
| --- | --- |
| `beacon` 容器，按 `.env` 里 `BEACON_VERSION` 指定的镜像（`ghcr.io/openlinkos/beacon:vX.Y.Z`）重建 | `beacon-data` 卷里的 `master.key`、`beacon.db`、`recordings/` 和 `vault-attachments/`：账号、Agent 和令牌，设置和密钥，目录和监控项，告警组，密码库，操作日志 |
| VictoriaMetrics、vmalert 和 Caddy，只在换用新的 `compose.yaml` 时改变：它们的镜像按摘要固定在这个文件里 | `/opt/beacon`：升级不会改动 `.env`、`secrets/`、`catalog/`、`monitors/` |
| | `victoriametrics-data` 和 `caddy-data` 两个卷 |

数据库会在新版本首次启动时自动迁移，不用手工执行。

升级期间：

- **服务中断几秒钟**。正在进行的 SSH 会话会结束，已执行的内容都有记录。
- **检测结果不会丢**。网关停止时，每个拨测节点把结果暂存在磁盘上，最多 64 MB，恢复后补发。
- **告警组会保留**。触发中的告警在升级后仍在 `list_alerts` 里。

### 从 0.3.0-rc.16 及以前的版本升级 {#from-a-version-before-the-sql-database}

这些版本把数据存在 bbolt 文件 `status.db` 里。新版本首次启动时，会把它迁移到 `beacon.db`，核对条数后把旧文件改名为 `status.db.pre-sql`。

要退回：

1. 停掉 Beacon。
2. 把 `status.db.pre-sql` 改回 `status.db`。
3. 删掉 `beacon.db` 及其 `-wal`、`-shm` 文件。
4. 启动旧版本。

升级之后产生的数据不会保留。

### 换用固定子网的 compose 文件 {#to-a-compose-file-with-a-fixed-subnet}

参考部署的 `compose.yaml` 给网络固定了子网。用这个文件第一次运行 `install.sh` 时，旧网络会被重建，四个容器会短暂停止，数据卷保留。

同时要把设置项 `trusted_proxies` 改成 `172.30.17.10`（**系统设置 › 常规**里的**受信任的代理**，或 `PATCH /api/v1/settings/general`）。如果仍然信任 `172.16.0.0/12`，网络里的每个容器都会被信任。

### 从 0.3.0-rc.51 及以前的版本升级 {#to-database-settings}

从 0.3.0-rc.52 起，设置和密钥都保存在数据库里，Beacon 不再读取 `config.yaml`、`*_file` 密钥文件和 `-config` 参数，旧文件里的设置不会自动导入。首次启动时，Beacon 从 `BEACON_*` 环境变量取初始值（[配置](configuration.md#startup-flags-and-seed-variables)），没给的自己生成，包括 SSH 服务的密钥和规则令牌。

1. **保留 SSH 服务的密钥和规则令牌。** 否则 Beacon 会生成新的，每台机器都要改为信任新的 CA。新版本第一次启动之前，在新的 `compose.yaml` 里给 `beacon` 服务挂载旧的密钥文件，并写明位置：

   ```yaml
       environment:
         BEACON_SSH_HOST_KEY_FILE: /etc/beacon/secrets/ssh-host-key
         BEACON_SSH_CA_KEY_FILE: /etc/beacon/secrets/ssh-ca-key
         BEACON_RULES_TOKEN_FILE: /etc/beacon/secrets/rules-token
       volumes:
         - ./secrets:/etc/beacon/secrets:ro
   ```

   文件用你的 `config.yaml` 里 `ssh.host_key_file`、`ssh.ca_key_file` 和 `rules.token_file` 写的那几个。两把 SSH 密钥要一起给才会被采用。VictoriaMetrics 设了密码时，再加上 `BEACON_VM_USER` 和 `BEACON_VM_PASSWORD_FILE`。这些只在首次启动时读取。
2. **按[下面](#upgrade-the-centre)的步骤升级。** 之后用 `beacon ssh status` 核对主机密钥，应当和原来的一致。
3. **把 `config.yaml` 里其余的内容填进设置**：
   - **监控 › 通知规则**：接收人（原来的 `feishu.on_call`）和升级通知；
   - **监控 › 通知渠道**：飞书应用、群机器人、Pushover 和 Bark；
   - **监控 › 故障自愈**：原来的 `agents`；
   - **系统设置 › 常规**：品牌和 healthchecks.io；
   - **堡垒机 › SSH 访问**：会话保留时长和录像。

   表单里没有的键，比如 `links`、`routing` 和 `feishu` 的其余字段，用 `PATCH /api/v1/settings/{section}` 或 `PUT /api/v1/settings` 写入（[系统设置](../reference/config.md)）。原来的通知 Webhook 和 Slack 目的地，改为添加成[通知渠道](../guide/monitoring.md#channels)。
4. **收尾**：从 `beacon` 服务里去掉这三个变量和 `secrets` 挂载。`config.yaml` 和旧的密钥文件不再需要时可以删除，但要保留 `secrets/rules-token`：`install.sh` 写出它，vmalert 要读取。

### 从 0.3.0-rc.53 及以前的版本升级 {#to-monitors}

新版本第一次启动时，会把旧配置迁移一次：

- **目标集、模块文件和心跳变成监控项**，在 `beacon config history` 里是一次修改（`heartbeats, target sets and modules became monitors`）。只有一个目标的服务用原名作为监控项的 id，状态页、静默和告警历史仍然有效。心跳变成同名的推送监控（[推送监控](../guide/heartbeats.md#heartbeats)）。
- **通知 Webhook 和 Slack 两个设置变成默认的[通知渠道](../guide/monitoring.md#channels)**，地址和密钥不变。旧设置还在时，Beacon 继续通过它发送，对应的渠道不发送。

  要改用渠道，先更新带签名 Webhook 的接收端，再清掉旧设置（在**监控 › 通知渠道**里打开这个渠道，点**清除旧设置**，或用 `PATCH /api/v1/settings/alerting` 把它的密钥设为 `""`）。接收端之后收到的是渠道的载荷，`version` 2：`delivery`、`event`、`at`、`title`、`text` 和 `alert`（`id`、`episode`、`severity`、`monitor`、`service`、`reason`、`url`）。
- **团队凭据变成密码库条目**，保留原来的 id 和 Agent 的授权，放进以原来的库命名的集合（[密码库](../guide/vault.md)）。防回滚记录仍在数据目录的 `team-credentials/epochs`。
- **每个令牌、Agent 和人的机器列表，变成各自的一条授权规则**（[权限](../reference/permissions.md#access-rules)）。`beacon agent add` 和 `beacon token create` 的 `-machines` 仍然设置它。

你要做的：

1. **换上新的部署文件，尤其是 `rules/`**（见下面第 2 步）。`ServiceDown`、`ServiceDegraded`、`MainlandPathDegraded`、`CertificateExpiring` 和 `DomainExpiring` 现在由 Beacon 自己产生，留在 `rules/` 里的旧规则会重复告警。新的 `compose.yaml` 挂载 `monitors/`，不再挂载 `targets/`。
2. **用 git 管理配置时**，升级完成后导出一次，替换 `catalog/` 和 `targets/`：

   ```bash
   docker exec beacon beacon config export /var/lib/beacon/export
   sudo docker cp beacon:/var/lib/beacon/export/. /opt/beacon/
   sudo mv /opt/beacon/targets /opt/beacon/targets.pre-monitors
   ```

3. **让任务改用推送监控的令牌**（`POST /api/v1/monitors/{id}/push-token`）。在此之前，心跳令牌和 `beacon-heartbeat` 照常可用。

要退回到这个版本之前，必须[恢复升级前做的备份](backup.md#restore)：更早的版本不读取监控项、通知渠道、密码库条目和授权规则。

### 换用新的机器访问方式 {#to-explicit-machine-access}

新版本第一次启动时，会把每个令牌、Agent 和 OAuth 登录能访问的机器迁移到新的格式，只迁移一次（[权限](../reference/permissions.md#machine-access)）。迁移之后再启动更早的版本，这些凭据都不能访问任何机器；人仍按角色访问机器。

开了高可用时，主备两个实例要运行同一个版本，一起升级。迁移后由旧版本的实例接手时，任何凭据都不能访问机器。

## 选择版本 {#pick-a-version}

- 每个版本的改动见[更新日志](../changelog.md)，标签见[发布页](https://github.com/openlinkos/beacon/releases)。预发布版带 `-rc.N`。
- 只有最新的小版本及其候选版本有修复（[安全政策](https://github.com/openlinkos/beacon/blob/main/SECURITY.md)），请升级到最新的标签。

## 升级中心 {#upgrade-the-centre}

1. **先备份**：按[备份恢复](backup.md#back-up)操作。

2. **取该版本的部署文件**（推荐）。先留一份 `/opt/beacon` 用于回退，然后在安装时用的克隆里执行：

   ```bash
   sudo cp -a /opt/beacon /opt/beacon.bak
   cd beacon/deploy
   git fetch --tags && git checkout vX.Y.Z        # 或者 git pull，跟着 main 走
   sudo cp -a install.sh compose.yaml Caddyfile .env.example /opt/beacon/
   sudo cp -a metrics rules runbooks probe /opt/beacon/
   ```

   `catalog/` 和 `monitors/` 不会被覆盖。`git diff vOLD..vX.Y.Z -- catalog monitors` 能看出初始文件改了什么，需要时手工合并。

3. **修改 `.env` 里的版本**：

   ```bash
   cd /opt/beacon
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vX.Y.Z/' .env
   ```

4. **运行安装脚本**，可以重复运行：

   ```bash
   sudo ./install.sh
   ```

   它拉取新镜像，校验 compose 文件、Caddyfile 和规则，再重建 Beacon 容器。校验不通过时，升级会在改动运行中的服务之前停止。成功时最后显示 `Beacon is up (…s)`。

5. **检查**版本、容器和数据：

   ```bash
   docker exec beacon beacon version   # beacon X.Y.Z (…)
   docker compose ps                   # 四个容器，healthy
   docker exec beacon beacon config history
   ```

   `config history` 应该列出升级前的历史版本。要检查告警能否送达，运行一次演练：`docker exec beacon beacon drill fail 15m`（[故障演练](../guide/drills.md)）。

## 升级拨测节点 {#centre-first-then-the-probes}

先升级中心，再升级拨测节点。旧的 `beacon-probe` 可以配合新的中心工作，所以拨测节点不用马上升级。

在拨测节点上运行 `sh probe/install.sh -gateway … -version vX.Y.Z`（[拨测节点](probes.md)）。可以重复运行，只在二进制有变化时重启服务。

## 回退 {#roll-back}

1. **改回上一个标签**，再运行一次安装脚本：

   ```bash
   sudo sed -i 's/^BEACON_VERSION=.*/BEACON_VERSION=vOLD/' .env
   sudo ./install.sh
   ```

2. **检查数据库能否直接使用**。旧版本会忽略新版本写入的字段，一般不用处理。有两个例外：
   - 退回到有监控项之前的版本，必须恢复备份（[从 0.3.0-rc.53 及以前的版本升级](#to-monitors)）；
   - 退回到[换用新的机器访问方式](#to-explicit-machine-access)之前的版本，令牌、Agent 和 OAuth 登录都不能访问机器，直到再次升级。在旧版本里新建或修改的凭据，再次升级后要重新授权才能访问机器。
3. **恢复部署文件**。如果在[升级中心](#upgrade-the-centre)的第 2 步换过，执行 `sudo cp -a /opt/beacon.bak/. /opt/beacon/`，再运行一次 `sudo ./install.sh`。
4. **仍有问题时**，[从备份恢复](backup.md#restore)。

## 接下来 {#what-next}

- [备份恢复](backup.md)
- [常见问题](troubleshooting.md)
