# Troubleshooting

Find the heading closest to what you see. Run all of the commands in the folder that holds `compose.yaml`.

## Opening and signing in {#sign-in}

### The page does not open {#cannot-open}

Run `docker compose ps` first. `beacon` and `victoriametrics` should both be running, and `caddy` too if you use the built-in HTTPS. If one is not, look for the error in `docker compose logs beacon`.

If the services are fine but `http://SERVER-IP:17001` does not open, that is expected: the port is only open to the server itself. On a server, [use a domain](https.md).

### The certificate is not valid {#certificate}

When a certificate cannot be issued, it is usually because the domain does not point at this server, or because ports 80 and 443 are not open. Check both. `docker compose logs caddy` gives the exact reason.

### A port is already in use {#port-in-use}

If the port is 80 or 443, the server already has a reverse proxy. Delete `COMPOSE_PROFILES=https` from `.env` and [have that proxy forward to Beacon](https.md#own-proxy) instead.

### The sign-in page comes back after signing in {#sign-in-again}

You have most likely opened Beacon at `http://` with an IP address or a domain. A browser only keeps you signed in at an `https://` address. The one exception is `http://localhost:17001` on the computer Beacon is installed on. Open Beacon at its `https://` domain and sign in again.

### The link for the first account has expired {#setup-link}

The link expires after 30 minutes, and after it has been used once. Run `docker compose exec beacon beacon setup` again to get a new one.

### An owner forgot the password {#owner-password}

On the server, run the command below, open the link it prints and choose a new password.

::: warning
Resetting a password this way also removes the account's SSH keys and passkeys. Add them again afterwards.
:::

```bash
docker compose exec beacon beacon user reset USERNAME
```

If you have forgotten the username as well, `docker compose exec beacon beacon user list` shows them.

### The phone with the two-step codes is lost {#lost-two-step}

Try signing in with a recovery code first. If you have none, ask an owner to [reset two-factor sign-in](people.md#recover) for you. If the phone belonged to the only owner, run this on the server:

```bash
docker compose exec beacon beacon user two-factor-reset USERNAME
```

## Machines {#machines}

### A machine is not ready {#machine-not-ready}

Open the machine's page, click **Check SSH**, and see which result it reports:

| Result | What to do |
| --- | --- |
| **Unreachable** | Check the address and port, and let Beacon's address through the machine's firewall. For a machine in a private network, [let it connect to Beacon](../reference/ssh.md#behind-nat) |
| **Login failed** | Copy the script under **Setup** and run it again on the machine as root. If you use an account other than `beacon`, make sure it exists on the machine |
| **Host key changed** | If the machine was reinstalled, choose **Remove** in the **⋯** menu and add it again. If it was not, do not connect until you know why the key changed |
| **Handshake failed** | Run `sshd -t` on the machine, then read sshd's log |
| **Timed out** | Check again a little later. If it still times out, check the network between Beacon and the machine |
| **No certificate used** | The machine's sshd lets people in without checking who they are. Look at its authentication settings, such as `PermitEmptyPasswords` |
| **Connector offline** | Run `systemctl restart beacon-connector` on the machine |
| **Gateway unreachable** | Get the machine that is the gateway ready first |

### ssh on your own computer cannot connect {#ssh-port}

- It times out: port 17002 is not open on the server. If the domain is behind a CDN, you also need to [give SSH its own address](https.md#ports).
- It says `Permission denied`: Beacon does not have your public key yet. [Add your SSH key](login.md#own-client) under **My account**.

## Monitoring {#monitoring}

### A monitor stays Unknown {#monitor-unknown}

A monitor has no state until a probe location checks it. Open **Monitoring › Probe locations** and see whether at least one location says **Reporting**. For a location that says **Not reporting**, read `docker logs beacon-probe` on its machine.

A push monitor is different: it waits for your job to call the push address for the first time.

### A service on Beacon's own server shows Down {#localhost}

Beacon runs in a container, and inside a container `localhost` is the container, not the server. Change the address in the monitor to the server's address on your private network.

### No notification arrives {#no-notification}

Open the alert and look at the **Notification record**. It shows whether each channel sent its message, and why one failed.

If the record lists no channel at all, the monitor has no notification channel. Tick one on the monitor, then click **Send a test** under **Notification channels** to confirm that it arrives.

## Next {#next}

- [Not here? Report the problem on GitHub](https://github.com/openlinkos/beacon/issues)
