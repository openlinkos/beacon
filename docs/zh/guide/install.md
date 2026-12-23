---
sourceHash: sha256-00000000
---

# 安装

## 启动 {#start}

需要 Docker，Docker Compose 不低于 2.24。

1. 下载 `compose.yaml` 并启动：

   ```bash
   mkdir beacon && cd beacon
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose up -d
   ```

2. 生成创建账号的链接：

   ```bash
   docker compose exec beacon beacon setup
   ```

3. 用浏览器打开显示的链接，填写用户名和密码，点**初始化 Beacon**。

   ![初始化 Beacon 的页面，填写用户名、密码、语言和时区](/media/guide/first-account-zh.webp)

   链接 30 分钟内有效，只能用一次。失效后再运行一次第 2 步。

登录后，**概览**里列出可以先做的几件事。

![概览里的“开始使用”，列出七件事，已完成一件](/media/guide/first-steps-zh.webp)

## 装在服务器上 {#server}

在服务器上要用域名访问。先把域名解析到这台服务器，放行 80、443 和 17002 端口。

启动之前，在 `compose.yaml` 旁边新建文件 `.env`：

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

再运行 `docker compose up -d`。证书会自动申请和续期。

服务器上已有反向代理时，去掉第二行，按[域名和 HTTPS](https.md#own-proxy) 配置代理。

## 停止和删除 {#remove}

```bash
docker compose down      # 停止，数据保留
docker compose down -v   # 停止，并删除全部数据
```

数据存在 SQLite 里，也可以[改用已有的 PostgreSQL](../reference/deployment.md#postgresql)。

## 接下来 {#next}

- [前十分钟](start.md)
- [开启两步验证](people.md#two-step)
- [备份](backup.md)
