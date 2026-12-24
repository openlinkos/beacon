---
sourceHash: sha256-e736d156
---

# 升级

## 升级到新版本 {#new-version}

1. 先看一遍[更新日志](../changelog.md)里的“升级前注意”，再做一次[备份](backup.md)。

2. 在 `compose.yaml` 所在的目录运行：

   ```bash
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose pull && docker compose up -d
   ```

3. 看一下版本号，确认升上去了：

   ```bash
   docker compose exec beacon beacon version
   ```

有两种情况要先处理一下：

- `.env` 里写过 `BEACON_VERSION` 的，先删掉那一行，不然还是原来的版本。
- 改过 `compose.yaml` 的，新文件会把它盖掉。自己的改动请写在 `compose.override.yaml` 里。

升级时 Beacon 会重启几秒钟，正在进行的登录会断开。这几秒的检测结果，拨测节点之后会补发。定时任务访问推送地址时带上 `curl --retry 5`，就不会因为这次重启误报。

## 退回上一个版本 {#go-back}

1. 把升级前的 `compose.yaml` 换回去。备份时它已经复制到 `backup` 目录里了。

2. [恢复升级前的那份备份](backup.md#restore)。

::: warning
退回以后，升级之后做的改动都没有了。
:::

## 升级拨测节点 {#probes}

Beacon 升级后，旧的拨测节点还能接着用，不急着动。想升级的时候：

1. 打开**监控 › 拨测节点**，点开这个节点，点**生成新令牌**，复制显示出来的命令。

2. 到节点所在的机器上，先删掉旧容器，再运行刚才复制的命令：

   ```bash
   docker rm -f beacon-probe
   ```

## 接下来 {#next}

- [给数据做备份](backup.md)
- [升级后出了问题](troubleshooting.md)
