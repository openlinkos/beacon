---
sourceHash: sha256-d362a246
---

# 安装

一个 `compose.yaml` 就能装好。照下面做，Beacon 先在你自己的电脑上跑起来；要给团队用，再看[装在服务器上](#server)。

## 启动 {#start}

电脑上要有 Docker，Docker Compose 不低于 2.24。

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

   这个链接只能用一次，30 分钟内有效。过期了就再运行一次第 2 步。

登录进去以后，**概览**里的“开始使用”列出了可以先做的几件事。以后在这台电脑上打开 `http://localhost:17001` 就能回到 Beacon。

![概览里的“开始使用”，列出七件事，已完成一件](/media/guide/first-steps-zh.webp)

## 装在服务器上 {#server}

装在服务器上，要用域名和 HTTPS 访问，只用 IP 和端口是打不开的。先把域名解析到这台服务器，放行 80、443 和 17002 端口。

然后在启动之前，在 `compose.yaml` 旁边新建一个 `.env` 文件，把域名换成你的：

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

再运行 `docker compose up -d`，接着做上面的第 2、3 步。证书会自动申请，到期自动续。

如果服务器上已经有反向代理，就不要写第二行，改为按[配置 HTTPS](https.md#own-proxy) 把代理指向 Beacon。

## 停止和删除 {#remove}

```bash
docker compose down      # 停止，数据保留
docker compose down -v   # 停止，并删除全部数据
```

::: warning
加了 `-v` 会把账号、监控项、密码库和录像全部删掉，找不回来。
:::

数据默认存在 SQLite 里。已经有 PostgreSQL 的话，也可以[改用它](../reference/deployment.md#postgresql)。

## 接下来 {#next}

- [花十分钟上手](start.md)
- [开启两步验证](people.md#two-step)
- [给数据做备份](backup.md)
