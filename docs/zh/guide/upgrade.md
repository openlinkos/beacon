---
sourceHash: sha256-33579027
---

# 升级

## 升级到新版本 {#new-version}

升级前先确认两件事：

- 如果 `.env` 里有 `BEACON_VERSION` 这一行，把它删除，否则升级后仍是原来的版本。
- 如果修改过 `compose.yaml`，新文件会覆盖这些修改。把自己的修改写在 `compose.override.yaml` 里。

1. 先看一遍[更新日志](../changelog.md)里的“升级前注意”，再做一次[备份](backup.md)。

2. 在 `compose.yaml` 所在的目录运行：

   ```bash
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose pull && docker compose up -d
   ```

3. 查看版本号，确认升级成功：

   ```bash
   docker compose exec beacon beacon version
   ```

升级时 Beacon 会重启几秒钟，正在进行的机器会话会断开。这几秒内的检测结果，拨测节点会在重启后补发。定时任务访问推送地址时加上 `curl --retry 5`，可以避免这次重启造成误报。

## 退回上一个版本 {#go-back}

1. 把升级前的 `compose.yaml` 换回去。备份时它已经复制到 `backup` 目录里了。

2. [恢复升级前的那份备份](backup.md#restore)。

::: warning
退回后，升级之后所做的修改都会丢失。
:::

## 升级拨测节点 {#probes}

Beacon 升级后，旧版本的拨测节点可以继续使用，不必同时升级。需要升级时：

1. 打开**监控 › 拨测节点**，点开这个节点，点**生成新令牌**，复制显示出来的命令。

2. 到节点所在的机器上，先删掉旧容器，再运行刚才复制的命令：

   ```bash
   docker rm -f beacon-probe
   ```

## 接下来 {#next}

- [备份数据](backup.md)
- [排查升级后的问题](troubleshooting.md)
