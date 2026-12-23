---
sourceHash: sha256-0283b670
---

# 域名和 HTTPS

把域名（例如 `beacon.example.com`）解析到服务器，再选一种做法。

## 没有反向代理 {#built-in}

1. 放行服务器的 80 和 443 端口。

2. 在 `compose.yaml` 旁边的 `.env` 里写：

   ```bash
   BEACON_PUBLIC_URL=https://beacon.example.com
   COMPOSE_PROFILES=https
   ```

3. 运行 `docker compose up -d`，打开 `https://beacon.example.com`。

证书会自动申请和续期。

## 已有反向代理 {#own-proxy}

1. 在 `.env` 里写 `BEACON_PUBLIC_URL=https://beacon.example.com`，运行 `docker compose up -d`。

2. 让代理把这个域名转发到 Beacon：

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

3. 重新加载代理的配置，打开 `https://beacon.example.com`。能登录，也能打开机器的终端，就配好了。

## 代理在容器里 {#proxy-in-container}

在 `compose.yaml` 旁边新建 `compose.override.yaml`，让 Beacon 加入代理的网络。网络名用 `docker network ls` 查看。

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

再运行 `docker compose up -d`。

- **Traefik**：把 `websecure` 和 `letsencrypt` 换成你配置的入口和证书解析器的名称。
- **Nginx Proxy Manager**：添加代理服务，转发到 `http`、`beacon`、`17001`，打开 **Websockets 支持**。申请证书，打开**强制 SSL**。在自定义 Nginx 配置里填 `proxy_buffering off;`。
- **容器里的 Caddy 或 Nginx**：用第二份文件，把上一节的 `127.0.0.1:17001` 换成 `beacon:17001`。

## 开放端口 {#ports}

| 端口 | 用途 |
| --- | --- |
| 80、443 | 浏览器、拨测节点和 kubectl |
| 17002 | 用本机的 ssh 登录机器，不经过反向代理 |

17001 不用开放。

域名经过 CDN 时，17002 到不了服务器。再准备一个直接解析到服务器的域名，写进 `.env`：

```bash
BEACON_SSH_PUBLIC_ADDRESS=ssh.example.com:17002
```

## 接下来 {#next}

- [状态页用单独的域名](status-pages.md#domain)
- [开启两步验证](people.md#two-step)
- [部署参考](../reference/deployment.md)
