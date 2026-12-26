# Install

Installing Beacon takes a single `compose.yaml` file. The steps below run it on your own computer, which is enough to try it. For your team to use it, [install it on a server](#server).

## Start Beacon {#start}

You need Docker, with Docker Compose 2.24 or later.

1. Download `compose.yaml` and start Beacon:

   ```bash
   mkdir beacon && cd beacon
   curl -fsSLO https://beacon.openlinkos.com/compose.yaml
   docker compose up -d
   ```

2. Create the link for setting up your account:

   ```bash
   docker compose exec beacon beacon setup
   ```

3. Open the link in a browser, choose a username and a password, and click **Set Beacon up**.

   ![The page Set Beacon up, with username, password, language and time zone](/media/guide/first-account-en.webp)

   The link works once and expires after 30 minutes. If it has expired, run step 2 again.

Once you are signed in, **Getting started** on the **Overview** lists what to do first. From now on, open `http://localhost:17001` on this computer to reach Beacon.

![Getting started on the overview: seven steps, the first of them to connect an agent](/media/guide/first-steps-en.webp)

## Install on a server {#server}

On a server, your team reaches Beacon at a domain name over HTTPS. An IP address and a port will not open it. Point your domain at the server and open ports 80, 443 and 17002.

Before you start Beacon, create `.env` beside `compose.yaml` with your own domain in it:

```bash
BEACON_PUBLIC_URL=https://beacon.example.com
COMPOSE_PROFILES=https
```

Run `docker compose up -d`, then follow steps 2 and 3 above. The certificate is requested and renewed automatically.

If the server already has a reverse proxy, write only the first line and [point the proxy at Beacon](https.md#own-proxy).

## Stop or remove Beacon {#remove}

```bash
docker compose down      # stop, keep the data
docker compose down -v   # stop, and delete all data
```

::: warning
`-v` deletes the accounts, monitors, vault and recordings, and they cannot be recovered.
:::

The data is kept in SQLite by default. If you already run PostgreSQL, you can [use that instead](../reference/deployment.md#postgresql).

## Next {#next}

- [Take the ten-minute quick start](start.md)
- [Turn on two-factor sign-in](people.md#two-step)
- [Back up your data](backup.md)
