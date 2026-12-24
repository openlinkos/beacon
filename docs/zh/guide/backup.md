---
sourceHash: sha256-bce53ad9
---

# 备份

要备份的有两样：Beacon 的数据，和解开这些数据的密钥文件 `master.key`。两样分开放。

## 做一次备份 {#steps}

下面的命令都在 `compose.yaml` 所在的目录运行。

1. 把密钥文件取出来，只用做一次：

   ```bash
   docker compose cp beacon:/var/lib/beacon/master.key .
   ```

   ::: warning
   把 `master.key` 存到别的地方，不要和备份放在一起。丢了它，所有备份都打不开。
   :::

2. 备份数据：

   ```bash
   mkdir -p -m 700 backup && cp compose.yaml backup/
   docker compose stop beacon
   docker run --rm --volumes-from beacon -v "$PWD/backup":/backup alpine \
     tar -czf /backup/beacon-$(date +%F).tgz --exclude=master.key -C /var/lib/beacon .
   docker compose start beacon
   ```

3. 把 `backup` 目录复制到另一台机器上。有 `.env` 的话，也一起带上。

账号、设置、监控项、机器、密码库和录像都在这份备份里。备份的时候 Beacon 会停几秒钟，连着机器的会话会断开，所以挑个没人用的时候做。

## 恢复 {#restore}

::: warning
恢复会把这台服务器上现有的 Beacon 数据全部换成备份里的。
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

如果启动不了，日志里写着 `master key is invalid`，说明这个 `master.key` 和这份备份不是一套。换成对的那个，再做一次第 2 步。

## 验证备份能用 {#check}

备份做了不等于能用，最好在另一台机器上恢复一次试试。恢复完先检查数据库：

```bash
docker compose exec beacon beacon storage check
```

再用原来的账号登录，打开密码库里的一个条目，回放一个会话。三样都正常，这份备份就是好的。

试的时候原来的 Beacon 还开着，两边会同时检测、同时发告警。所以验证完就在试的那台机器上运行 `docker compose down`。

## 监控历史 {#metrics}

可用率和响应时间的历史存在另一个卷里，上面的备份不包括它。不备份也不影响使用，只是恢复以后这两项从头算起。想留着，就再备份这个卷：

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD/backup":/backup alpine \
  tar -czf /backup/metrics-$(date +%F).tgz -C /storage .
docker compose start victoriametrics
```

恢复的时候，把这个文件改名为 `metrics.tgz`，放到 `compose.yaml` 所在的目录，再运行：

```bash
docker compose stop victoriametrics
docker run --rm -v beacon_victoriametrics-data:/storage -v "$PWD":/backup alpine \
  sh -c 'rm -rf /storage/* && tar -xzf /backup/metrics.tgz -C /storage'
docker compose start victoriametrics
```

## 接下来 {#next}

- [监控每晚的备份有没有跑](monitors.md#push)
- [升级到新版本](upgrade.md)
