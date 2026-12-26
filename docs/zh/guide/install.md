---
sourceHash: sha256-e1c7a86c
---

# 安装

安装 Beacon 只需要一个 `compose.yaml` 文件。可以先按下面的步骤在自己的电脑上试用，团队一起使用时再[装在服务器上](#server)。

## 启动 {#start}

需要 Docker，其中 Docker Compose 不低于 2.24。

1. 下载 `compose.yaml` 并启动：

   ```bash
   mkdir beacon && cd beacon
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose up -d
   ```

2. 生成一个创建账号的链接：

   ```bash
   docker compose exec beacon beacon setup
   ```

3. 用浏览器打开命令输出的链接，填好用户名和密码，点**初始化 Beacon**。

   ![初始化 Beacon 的页面，填写用户名、密码、语言和时区](/media/guide/first-account-zh.webp)

   这个链接只能使用一次，30 分钟内有效。过期后重新运行第 2 步。

登录后，**概览**里的“开始使用”列出了建议先完成的几件事。以后在这台电脑上打开 `http://localhost:17001`，就可以访问 Beacon。

![概览里的“开始使用”，列出七个步骤，第一步是连接 Agent](/media/guide/first-steps-zh.webp)

## 装在服务器上 {#server}

团队成员通过域名和 HTTPS 访问服务器上的 Beacon，IP 加端口的地址无法打开。先把域名解析到这台服务器，并放行 80、443 和 17002 端口。

启动之前，在 `compose.yaml` 旁边新建一个 `.env` 文件，域名换成你的：

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

再运行 `docker compose up -d`，接着做上面的第 2、3 步。证书会自动申请和续期。

如果服务器上已有反向代理，只写第一行，再按[配置 HTTPS](https.md#own-proxy) 让代理转发到 Beacon。

## 停止和删除 {#remove}

```bash
docker compose down      # 停止，数据保留
docker compose down -v   # 停止，并删除全部数据
```

::: warning
加上 `-v` 会删除全部账号、监控项、密码库和录像，无法恢复。
:::

数据默认保存在 SQLite 里。如果已有 PostgreSQL，也可以[改用 PostgreSQL](../reference/deployment.md#postgresql)。

## 接下来 {#next}

- [十分钟上手](start.md)
- [开启两步验证](people.md#two-step)
- [备份数据](backup.md)
