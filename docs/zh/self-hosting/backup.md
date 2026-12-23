---
sourceHash: sha256-ddfbcf85
---

# 备份恢复

示例以[装在服务器上](install.md)的参考部署为准，在中心的 `/opt/beacon` 下以 root 执行。

## 需要备份的内容 {#what-lives-where}

| 内容 | 位置 | 丢失的影响 |
| --- | --- | --- |
| Beacon 的数据 | `beacon-data` 卷，`beacon` 容器内的 `/var/lib/beacon`：`master.key`（32 字节的主密钥，用于加密系统设置、SSH 密钥和密码库）、`beacon.db`（SQLite 数据库，运行时旁边有 `-wal` 和 `-shm` 文件）、`recordings/`（会话的 asciicast v3 录像和文字记录，按天一个目录）和 `vault-attachments/`（密码库条目的附件，已加密，每个条目一个目录） | 账号、Agent 和令牌；系统设置和 SSH 密钥；目录和监控项；通知渠道；授权规则；密码库和它的附件；告警组和备注；操作日志；会话索引和录像 |
| 指标 | `victoriametrics-data` 卷，`beacon-victoriametrics` 容器内的 `/storage`；保留 400 天 | 状态页的 90 天历史，以及告警里的历史检测结果 |
| 证书 | `caddy-data` 卷 | 没有影响，Caddy 会重新申请 |
| 部署文件 | `/opt/beacon`：`.env`、`secrets/`、`catalog/`、`monitors/`、`rules/` | `.env` 里的域名、规则引擎令牌的副本和本地规则 |
| 密码库的访问权限 | 数据库中的加密记录，以及 Beacon 数据目录的 `team-credentials/epochs` | 防回滚记录，用来核对谁能访问哪些条目。最新的一份要另外单独保存，并保护好 |

`ssh.recordings` 设为 `s3` 时，除了共享存储桶，还要备份每个中心的本地数据。已封存、等待上传的会话记录在原中心的 `recordings/` 目录里，重启后 Beacon 会继续上传。旧版本留下的没有封存标记的文件，在会话保留期内仍可在原中心读取。

关于密钥，注意两点：

- 备份里同时有 `master.key` 和 `beacon.db`，所以要保护好备份：只允许 root 读取，离开机器前先加密。
- `master.key` 和 `beacon.db` 丢失任何一个，SSH 服务的 CA 密钥也就丢失，成员和 Agent 都无法登录机器。要在每台机器上换上新 CA 的公钥：运行 `beacon machine add NAME HOST -replace`，再在机器上执行它打印的四行命令（[装在服务器上](install.md#3-the-first-machine)）。

## 备份 {#back-up}

备份时要停掉 Beacon：运行中的 `beacon.db` 复制出来不保证完整。停机几秒钟，期间拨测节点把结果暂存在磁盘上，恢复后补发；正在进行的 SSH 会话会结束。

1. **备份 Beacon 的数据和录像：**

   ```bash
   sudo install -d -m 0700 /opt/beacon-backups
   cd /opt/beacon
   docker compose stop beacon &&
   sudo docker run --rm --volumes-from beacon -v /opt/beacon-backups:/backup alpine \
     sh -c 'cd /var/lib/beacon || exit 1
       set -- master.key beacon.db*
       if [ -d recordings ]; then set -- "$@" recordings; fi
       if [ -d vault-attachments ]; then set -- "$@" vault-attachments; fi
       if [ -f team-credentials/epochs ]; then set -- "$@" team-credentials/epochs; fi
       tar -czf /backup/beacon-$(date +%F).tgz "$@"'
   ```

   [密码库](../guide/vault.md)里有条目时，还要把最新且已验证的 `team-credentials/epochs` 单独保存在受保护的地方。每次修改访问权限（包括撤销授权）并核对之后，都要更新这份副本，不要等到下次备份数据库。

   没有 `master.key` 就无法读取数据库。它要和数据库备份一起保护好。

   `vault-attachments/` 和 `beacon.db` 要在同一次停机中备份，如上面的命令。附件的密钥在数据库里：数据库里没有的附件，会被每小时一次的清理删除；附件文件缺失时，下载会提示。

2. **备份指标**。所需时间取决于数据量：

   ```bash
   docker compose stop victoriametrics
   sudo docker run --rm --volumes-from beacon-victoriametrics -v /opt/beacon-backups:/backup alpine \
     tar -C /storage -czf /backup/victoriametrics-$(date +%F).tgz .
   ```

3. **备份部署目录**，包括其中的密钥：

   ```bash
   sudo tar -C /opt -czf /opt/beacon-backups/deployment-$(date +%F).tgz beacon
   ```

4. **恢复运行：**

   ```bash
   docker compose up -d
   docker compose ps        # beacon、beacon-victoriametrics、beacon-vmalert、beacon-caddy：healthy
   ```

备份频率：

- **数据**：每天一次，用 cron 执行上面的命令。
- **部署目录**：修改后备份。
- **指标**：按需要的历史长度决定。没有指标备份也能恢复中心，但状态页的历史会重新开始。

## 恢复 {#restore}

可以恢复到同一台机器（卷已清空），也可以恢复到一台新机器。

1. **安装中心**：做到[装在服务器上](install.md)第 1 步的克隆和复制到 `/opt/beacon`。然后解开部署目录的备份，再运行安装脚本：

   ```bash
   sudo tar -C /opt -xzf /opt/beacon-backups/deployment-YYYY-MM-DD.tgz
   cd /opt/beacon && sudo ./install.sh
   ```

   恢复全部完成后，再运行一次 `sudo ./install.sh`，让 `vmalert` 读取恢复后的规则令牌。

2. **恢复数据和录像。** 密码库里有条目时，先从单独保存的地方取出最新且可靠的防回滚记录，再选用与它匹配或更新的数据库备份，因为备份可能早于后来的授权撤销。解包时跳过备份里自带的防回滚记录。

   ```bash
   docker compose stop beacon &&
   sudo docker run --rm --volumes-from beacon -v /opt/beacon-backups:/backup:ro alpine \
     tar -C /var/lib/beacon --exclude=team-credentials/epochs -xzf /backup/beacon-YYYY-MM-DD.tgz
   ```

   先不要启动 Beacon：它运行时会锁住数据库。管理套接字 `ctl.sock` 不用恢复。

   **密码库里有条目时**，把单独保存的防回滚记录放到 `/opt/beacon-backups/team-credential-epochs`，只允许 root 访问。启动 Beacon 之前，用下面的命令把它恢复到数据卷，并让容器内的服务用户能读取和更新它。

   ```bash
   sudo docker run --rm --volumes-from beacon -v /opt/beacon-backups:/backup:ro alpine \
     sh -ec 'test -s /backup/team-credential-epochs
       install -d -m 0700 -o 65532 -g 65532 /var/lib/beacon/team-credentials
       install -m 0600 -o 65532 -g 65532 /backup/team-credential-epochs /var/lib/beacon/team-credentials/epochs
       sync'
   ```

   没有最新且可靠的防回滚记录，或没有匹配的数据库时，Beacon 会停用密码库（返回 `503 vault.unavailable`），监控和 SSH 照常运行。先恢复上游服务的访问令牌，再重新授权给 Agent。使用 PostgreSQL 的单中心部署，除了数据库备份，也要保存 `master.key` 和单独留存的防回滚记录。

   `master.key`、防回滚记录和匹配的数据都恢复后，**启动 Beacon**：

   ```bash
   docker compose up -d
   ```

3. **恢复指标**：做法相同，用 `--volumes-from beacon-victoriametrics` 和 `tar -C /storage -xzf /backup/victoriametrics-YYYY-MM-DD.tgz`。

4. **检查：**

   - 用原来的账号登录控制台，确认告警、静默和自愈规则都在。
   - 用 `docker exec beacon beacon config history` 确认历史版本都在。
   - 在**会话**里打开一次以前的会话，确认能回放。
   - 恢复了密码库时，查看一个你能看到的条目的密钥，用一个 API 凭据向已批准的服务发出请求，核对授权列表，并确认已撤销授权的 Agent 不能使用该凭据。
   - 拨测节点不用处理，令牌没有变。一分钟内，监控项的详情里会重新计入它们。

## 导出配置文件 {#the-configuration-as-files}

目录和监控项在 `beacon.db` 里，会随数据一起备份。要另外导出成文件，用于 git 或迁到另一个中心：

```bash
docker exec beacon beacon config export /var/lib/beacon/export
sudo docker cp beacon:/var/lib/beacon/export /opt/beacon/export-$(date +%F)
```

容器里的 `/etc/beacon` 是只读挂载，所以要先导出到数据目录，再复制出来。

导入用 `beacon config import DIR`，先加 `-dry-run` 预览（[配置](configuration.md#importing-and-exporting-configuration-files)）。

## 接下来 {#what-next}

- [升级](upgrade.md)
- [安全模型](security.md)
