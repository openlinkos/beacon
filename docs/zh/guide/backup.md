---
sourceHash: sha256-ca08f305
---

# 备份

需要备份的有两项：Beacon 的数据，还有解密这些数据要用的密钥文件 `master.key`。两项分开存放，只拿到备份的人无法读取其中的密码和凭据。

## 做一次备份 {#steps}

下面的命令都在 `compose.yaml` 所在的目录运行。

1. 导出密钥文件，这一步只需要做一次：

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   ::: warning
   把 `master.key` 保存在备份以外的地方。一旦丢失，所有备份都无法解密。
   :::

2. 备份数据：

   ```bash
   mkdir -p -m 700 backup && cp compose.yaml backup/
   docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
     tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
   docker compose start beacon
   ```

3. 把 `backup` 目录复制到另一台机器上。如果有 `.env`，也一并复制。

这份备份包含账号、设置、监控项、机器、密码库和录像。备份时 Beacon 会停止几秒钟，正在进行的机器会话会断开，建议选无人使用的时候备份。

## 恢复 {#restore}

::: warning
恢复会用备份里的数据替换这台服务器上现有的全部 Beacon 数据。
:::

1. 新建一个目录，把 `compose.yaml`、`.env`、`master.key` 和备份文件放进去，备份文件改名为 `beacon.tgz`。

2. 恢复并启动：

   ```bash
   docker compose up --no-start && docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
     cd /var/lib/beacon && test -s /backup/master.key && tar -tzf /backup/beacon.tgz >/dev/null &&
     rm -rf ./* && tar -xzf /backup/beacon.tgz && cp /backup/master.key . && chown -R 65532:65532 .'
   docker compose up -d
   ```

如果无法启动，并且日志里出现 `master key is invalid`，说明这个 `master.key` 与这份备份不匹配。换成正确的密钥文件，重新执行第 2 步。

## 验证备份能用 {#check}

要确认一份备份可用，需要在另一台机器上实际恢复一次。恢复后先检查数据库：

```bash
docker compose exec beacon beacon storage check
```

再用原来的账号登录，打开密码库里的一个条目，回放一个会话。三项都正常，说明这份备份可用。

验证期间原来的 Beacon 仍在运行，两边会同时检测、同时发送告警。验证完成后，立即在测试的机器上运行 `docker compose down`。

## 监控历史 {#metrics}

可用率和响应时间的历史保存在另一个卷里，不包含在上面的备份中。不备份这个卷不影响使用，但恢复后这两项会从头开始计算。需要保留历史时，再备份这个卷：

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD/backup":/backup alpine \
  tar -czf /backup/metrics-$(date +%F).tgz -C /storage .
docker compose start victoriametrics
```

恢复时，把这个文件改名为 `metrics.tgz`，放到 `compose.yaml` 所在的目录，再运行：

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD":/backup alpine \
  sh -c 'rm -rf /storage/* && tar -xzf /backup/metrics.tgz -C /storage'
docker compose start victoriametrics
```

## 接下来 {#next}

- [监控每晚的备份是否执行](monitors.md#push)
- [升级到新版本](upgrade.md)
