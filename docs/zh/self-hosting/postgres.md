---
sourceHash: sha256-99512a23
---

# 跑在 PostgreSQL 上

Beacon 默认用 SQLite 保存数据。以下情况改用 PostgreSQL：

- 已经在用 PostgreSQL，想把 Beacon 的数据放在一起；
- 想用托管数据库，或按时间点恢复；
- 要做[主备部署](#a-primary-and-a-standby)。

`master.key` 和录像仍保存在数据目录里。

示例以[装在服务器上](install.md)的参考部署为准，在 `/opt/beacon` 下以 root 执行。

## 准备数据库 {#prepare-the-database}

需要 PostgreSQL 14 或更新的版本，以及 Beacon 专用的数据库和用户。表由 Beacon 首次启动时创建。

```sql
CREATE ROLE beacon LOGIN PASSWORD 'a long random password';
CREATE DATABASE beacon OWNER beacon;
```

**还没有 PostgreSQL 时**，在同一个 compose 文件里加一个。端口只在 compose 网络里开放，数据用单独的卷：

```yaml
services:
  postgres:
    container_name: beacon-postgres
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: beacon
      POSTGRES_DB: beacon
      POSTGRES_PASSWORD_FILE: /run/secrets/postgres-password
    volumes:
      - postgres-data:/var/lib/postgresql/data
      - ./secrets/postgres-password:/run/secrets/postgres-password:ro
    healthcheck:
      test: [CMD, pg_isready, -U, beacon, -d, beacon]
      interval: 10s
    mem_limit: 512m

volumes:
  postgres-data:
```

把它的密码写进文件，然后启动：

```bash
cd /opt/beacon
PASSWORD=$(openssl rand -hex 32)
(umask 077 && printf '%s' "$PASSWORD" > secrets/postgres-password)
docker compose up -d postgres
```

**把连接串写进文件**。Beacon 只从文件读取连接串，不会把它写进日志或错误信息。文件放在密钥目录里，只允许 Beacon 的用户（uid 65532）读取。`$PASSWORD` 是数据库用户的密码：

```bash
cd /opt/beacon
printf 'postgres://beacon:%s@postgres:5432/beacon?sslmode=disable\n' "$PASSWORD" > secrets/postgres-dsn
chown 65532:65532 secrets/postgres-dsn && chmod 0400 secrets/postgres-dsn
```

`sslmode=disable` 只用于同一个 compose 网络里的数据库。数据库在别处时，用 `sslmode=verify-full`。

## 迁移数据 {#move-the-state}

迁移会在一个事务里把 SQLite 数据库复制到空的 PostgreSQL 数据库，提交前核对条数，并在操作日志的哈希链上加一条导入记录。原来的 SQLite 文件不变。

迁移时要停掉 Beacon。停机期间，拨测节点把结果暂存在本地磁盘上，网关恢复后再补发。

1. **挂载连接串文件**。在 `compose.yaml` 的 `beacon` 服务里，加在数据卷旁边：

   ```yaml
       volumes:
         - ./secrets/postgres-dsn:/run/secrets/postgres-dsn:ro
   ```

2. **停掉 Beacon，开始迁移：**

   ```bash
   docker compose stop beacon
   docker compose run --rm --no-deps beacon storage migrate -to postgres -postgres-dsn-file /run/secrets/postgres-dsn
   ```

   成功时输出 `moved /var/lib/beacon/beacon.db into postgres postgres:5432/beacon: N entries across the buckets, the audit log newest …`。PostgreSQL 数据库里已经有数据时会拒绝执行。

3. **切换驱动**：在 `compose.yaml` 里 `beacon` 服务的 `environment` 加两行，然后启动 Beacon：

   ```yaml
         BEACON_STORAGE_DRIVER: postgres
         BEACON_POSTGRES_DSN_FILE: /run/secrets/postgres-dsn
   ```

   ```bash
   docker compose up -d beacon
   ```

## 检查 {#check-it}

```bash
docker exec beacon beacon storage check
docker exec beacon beacon audit verify
```

前一条命令读取每张表，并校验操作日志的哈希链；后一条从头校验哈希链。两条都应该报告完整，最新一条是导入记录。

## 回退 {#roll-back}

从 `compose.yaml` 里去掉那两个变量，执行 `docker compose up -d beacon`。Beacon 会用回迁移时的 SQLite 文件，迁移之后写进 PostgreSQL 的数据不在里面。

## 备份 {#back-up}

用 `pg_dump` 导出数据库，代替[备份恢复](backup.md)里对 SQLite 文件的备份。不用停 Beacon：

```bash
docker compose exec -T postgres pg_dump -U beacon -Fc beacon > /opt/beacon-backups/beacon-$(date +%F).dump
```

`beacon-data` 卷也要照旧备份：`master.key` 在里面，会话录像也在，除非录像放在对象存储里（`ssh.recordings: s3`）。

恢复时：

1. 启动一个空的 PostgreSQL。
2. 用 `pg_restore -U beacon -d beacon` 导入备份。
3. 启动 Beacon。

## 主备部署 {#a-primary-and-a-standby}

用 PostgreSQL 时，两台机器上的两个 Beacon 实例可以共用数据。在数据库里持有租约的是主实例。主实例停止续约约 15 秒后租约过期，备用实例接手。失去租约的实例会关闭它上面所有的 SSH 会话和工具调用，需要重新连接。实例崩溃时仍打开的会话，等它再次成为主实例时补上结束时间。

两个实例都要有：

- 同样的 `master.key`，用于解密共用数据库里的设置；
- 同样的连接串；
- 同一个对象存储桶，用于存放录像。

两台都以 `-ha`（或 `BEACON_HA=true`）和各自的 `-ha-id` 运行 `beacon serve`。对象存储只设置一次：在**堡垒机 › SSH 访问**把**录像存放位置**设为 S3 兼容存储，或用 `PATCH /api/v1/settings/ssh` 设置 `ssh.recordings: s3`（[系统设置](../reference/config.md#the-ssh-channel)）。

负载均衡把流量发给 `/healthz` 返回 200 的那台。在主实例上吊销或修改的令牌，在备用实例上也立即生效。

启用 `-ha` 后不能使用[密码库](../guide/vault.md)，请先导出里面的内容。

## 接下来 {#what-next}

- [备份恢复](backup.md)
- [升级](upgrade.md)
