---
sourceHash: sha256-00000000
---

# 升级

## 升级到新版本 {#new-version}

1. 看一遍[更新日志](../changelog.md)，再[备份](backup.md)。

2. 在 `compose.yaml` 所在的目录运行：

   ```bash
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose pull && docker compose up -d
   ```

3. 查看版本：

   ```bash
   docker compose exec beacon beacon version
   ```

`.env` 里写过 `BEACON_VERSION` 的，先删掉那一行。自己的改动写在 `compose.override.yaml` 里，`compose.yaml` 会被新文件替换。

重启只要几秒，正在进行的登录会断开。拨测节点会补发这段时间的结果。定时任务用 `curl --retry 5` 访问推送地址，就不会因为重启误报。

## 退回上一个版本 {#go-back}

1. 把升级前的 `compose.yaml` 放回来。它和备份放在一起。

2. [恢复升级前的备份](backup.md#restore)。升级之后的改动不会保留。

## 升级拨测节点 {#probes}

旧的拨测节点可以继续使用。要升级时：

1. 打开**监控 › 拨测节点**，点开节点，点**生成新令牌**，复制显示的命令。

2. 在节点的机器上，先移除旧容器，再运行复制的命令：

   ```bash
   docker rm -f beacon-probe
   ```

## 接下来 {#next}

- [备份](backup.md)
- [常见问题](troubleshooting.md)
