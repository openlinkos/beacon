---
sourceHash: sha256-d8dd0129
---

# 备份

## 备份 {#steps}

在 `compose.yaml` 所在的目录运行。

1. 取出密钥文件，只需一次：

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   ::: warning
   把 `master.key` 保存到别处，不要和备份放在一起。没有它，备份打不开。
   :::

2. 备份：

   ```bash
   mkdir -p -m 700 backup && cp compose.yaml backup/
   docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
     tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
   docker compose start beacon
   ```

3. 把 `backup` 目录和 `.env` 复制到另一台机器。

备份里有账号、设置、监控项、机器、密码库和录像。备份时 Beacon 停几秒，正在进行的登录会断开。

## 恢复 {#restore}

1. 新建目录，放入 `compose.yaml`、`.env`、`master.key` 和备份，把备份改名为 `beacon.tgz`。

2. 恢复并启动。服务器上现有的 Beacon 数据会被替换：

   ```bash
   docker compose up --no-start && docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD":/backup alpine sh -c '
     cd /var/lib/beacon && test -s /backup/master.key && tar -tzf /backup/beacon.tgz >/dev/null &&
     rm -rf ./* && tar -xzf /backup/beacon.tgz && cp /backup/master.key . && chown -R 65532:65532 .'
   docker compose up -d
   ```

启动不了，日志里有 `master key is invalid` 时，`master.key` 和这份备份不是一套。换成正确的文件，再做一次第 2 步。

## 检查 {#check}

```bash
docker compose exec beacon beacon storage check
```

再用原来的账号登录，打开密码库里的一个条目，回放一个会话。都正常，备份就可用。

在另一台机器上试恢复时，如果原来的 Beacon 还在运行，两边都会发告警。检查完就运行 `docker compose down`。

## 监控历史 {#metrics}

可用率和响应时间存在另一个卷里。不备份它，恢复后这两项从头开始。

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

- [监控每晚的备份](monitors.md#push)
- [升级](upgrade.md)
