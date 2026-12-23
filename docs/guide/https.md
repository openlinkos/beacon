# Domain and HTTPS

Point a domain name, such as `beacon.example.com`, at the server. Then choose one of these.

## Without a reverse proxy {#built-in}

1. Open ports 80 and 443 on the server.

2. In `.env` beside `compose.yaml`, write:

   ```bash
   BEACON_PUBLIC_URL=https://beacon.example.com
   COMPOSE_PROFILES=https
   ```

3. Run `docker compose up -d` and open `https://beacon.example.com`.

The certificate is obtained and renewed for you.

## With your own reverse proxy {#own-proxy}

1. In `.env`, write `BEACON_PUBLIC_URL=https://beacon.example.com`, and run `docker compose up -d`.

2. Have the proxy send that domain to Beacon:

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

3. Reload the proxy and open `https://beacon.example.com`. It is right when you can sign in and open a machine's terminal.

## A proxy in a container {#proxy-in-container}

Beside `compose.yaml`, make a file called `compose.override.yaml` that puts Beacon on the proxy's network. `docker network ls` shows the network's name.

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

Then run `docker compose up -d`.

- **Traefik**: put your own names in place of the entry point `websecure` and the certificate resolver `letsencrypt`.
- **Nginx Proxy Manager**: add a proxy host that forwards to `http`, `beacon`, `17001`, and turn on **Websockets Support**. Request a certificate and turn on **Force SSL**. In the custom Nginx configuration, put `proxy_buffering off;`.
- **Caddy or Nginx in a container**: use the second file, and `beacon:17001` in place of `127.0.0.1:17001` in the section above.

## Ports to open {#ports}

| Port | For |
| --- | --- |
| 80, 443 | Browsers, probe locations and kubectl |
| 17002 | Logging in to machines with your own ssh, past the reverse proxy |

Leave 17001 closed.

Port 17002 does not pass through a CDN. If the domain is behind one, point a second name straight at the server and write it into `.env`:

```bash
BEACON_SSH_PUBLIC_ADDRESS=ssh.example.com:17002
```

## Next {#next}

- [A domain for a status page](status-pages.md#domain)
- [Turn on two-step sign-in](people.md#two-step)
- [Deployment reference](../reference/deployment.md)
