---
sourceHash: sha256-ba6d443b
---

# 配置 HTTPS

团队成员通过域名和 HTTPS 访问服务器上的 Beacon。先把域名（例如 `beacon.example.com`）解析到服务器，再根据服务器上是否已有反向代理，按对应的一节配置。

## 没有反向代理 {#built-in}

服务器上没有反向代理时，使用 Beacon 自带的 Caddy。

1. 放行服务器的 80 和 443 端口。

2. 在 `compose.yaml` 旁边的 `.env` 里写上这两行，域名换成你的：

   ```bash
   BEACON_PUBLIC_URL=https://beacon.example.com
   COMPOSE_PROFILES=https
   ```

3. 运行 `docker compose up -d`，等一会儿，打开 `https://beacon.example.com`。

证书由 Caddy 申请和续期。

## 已有反向代理 {#own-proxy}

服务器上已经运行 Caddy 或 Nginx 时，证书仍由这个代理管理，只需要把域名转发给 Beacon。

1. 在 `.env` 里只写 `BEACON_PUBLIC_URL=https://beacon.example.com` 这一行，运行 `docker compose up -d`。

2. 在代理里加上这个域名，转发到 Beacon：

   ::: code-group

   ```text [Caddy]
   beacon.example.com {
       reverse_proxy 127.0.0.1:17001
   }
   ```

   ```nginx [Nginx]
   server {
       listen 443 ssl;
       server_name beacon.example.com;
       ssl_certificate     /etc/ssl/beacon.example.com.pem;
       ssl_certificate_key /etc/ssl/beacon.example.com.key;
       client_max_body_size 0;

       location / {
           proxy_pass http://127.0.0.1:17001;
           proxy_http_version 1.1;
           proxy_set_header Host $host;
           proxy_set_header X-Forwarded-For $remote_addr;
           proxy_set_header Upgrade $http_upgrade;
           proxy_set_header Connection "upgrade";
           proxy_buffering off;
           proxy_read_timeout 1h;
       }
   }
   ```

   :::

3. 重新加载代理的配置，打开 `https://beacon.example.com`。可以登录，并且可以打开一台机器的终端，说明配置正确。使用 Nginx 时如果终端无法打开，先检查 `Upgrade` 和 `Connection` 两行是否已经添加。

## 代理在容器里 {#proxy-in-container}

运行在容器里的代理无法访问 `127.0.0.1:17001`，需要让 Beacon 加入代理所在的网络。在 `compose.yaml` 旁边新建 `compose.override.yaml`，网络名用 `docker network ls` 查看。

::: code-group

```yaml [Traefik]
services:
  beacon:
    networks: [default, traefik]
    labels:
      traefik.enable: "true"
      traefik.docker.network: traefik
      traefik.http.routers.beacon.rule: Host(`beacon.example.com`)
      traefik.http.routers.beacon.entrypoints: websecure
      traefik.http.routers.beacon.tls.certresolver: letsencrypt
      traefik.http.services.beacon.loadbalancer.server.port: 17001
networks:
  traefik:
    external: true
```

```yaml [Nginx Proxy Manager]
services:
  beacon:
    networks: [default, proxy]
networks:
  proxy:
    external: true
    name: npm_default
```

:::

保存后运行 `docker compose up -d`，再按所用的代理完成下面的配置：

- **Traefik**：`websecure` 和 `letsencrypt` 是例子，换成你自己的入口和证书解析器的名称。
- **Nginx Proxy Manager**：添加一个代理服务，转发到 `http`、`beacon`、`17001`，打开 **Websockets 支持**。再申请证书，打开**强制 SSL**，并在自定义 Nginx 配置里填 `proxy_buffering off;`。
- **容器里的 Caddy 或 Nginx**：用上面第二份文件，再把上一节配置里的 `127.0.0.1:17001` 换成 `beacon:17001`。

## 开放端口 {#ports}

防火墙和云厂商的安全组里，只需要放行下面的端口：

| 端口 | 用途 |
| --- | --- |
| 80、443 | 浏览器、拨测节点和 kubectl |
| 17002 | 用自己电脑上的 ssh 登录机器，不经过反向代理 |

17001 不需要放行，这个端口只供这台服务器上的反向代理使用。

如果域名接入了 CDN，17002 端口的连接无法到达服务器。这时需要另外准备一个直接解析到服务器的域名，写入 `.env`：

```bash
BEACON_SSH_PUBLIC_ADDRESS=ssh.example.com:17002
```

## 接下来 {#next}

- [为状态页配置单独的域名](status-pages.md#domain)
- [开启两步验证](people.md#two-step)
- [查看全部部署选项](../reference/deployment.md)
