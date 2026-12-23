# Troubleshooting

Run the commands in the folder with `compose.yaml`.

## Opening and signing in {#sign-in}

### The page does not open {#cannot-open}

Run `docker compose ps`: both services should be running. If one is not, read `docker compose logs beacon`.
`http://SERVER-IP:17001` does not open from another computer. [Use a domain](https.md).

### The certificate is not valid {#certificate}

Check that the domain points at this server and that ports 80 and 443 are open. `docker compose logs caddy` says why a certificate was refused.

### A port is already in use {#port-in-use}

If it is 80 or 443, the server has a reverse proxy already. Delete `COMPOSE_PROFILES=https` from `.env` and [set up that proxy](https.md#own-proxy).

### The sign-in page comes back after signing in {#sign-in-again}

A browser keeps you signed in only at `https://` or, on the same computer, at `http://localhost:17001`. Open Beacon at its domain.

### The link for the first account has expired {#setup-link}

Run `docker compose exec beacon beacon setup` again.

### An owner forgot the password {#owner-password}

Run this, open the link it prints and choose a new password. Add your SSH keys again afterwards.

```bash
docker compose exec beacon beacon user reset USERNAME
```

`docker compose exec beacon beacon user list` shows the usernames.

### The phone with the two-step codes is lost {#lost-two-step}

Sign in with a recovery code. Without one, ask an owner to [reset it](people.md#recover). An owner runs:

```bash
docker compose exec beacon beacon user two-factor-reset USERNAME
```

## Machines {#machines}

### A machine is not ready {#machine-not-ready}

Open its page, press **Check SSH**, and go by the result:

| Result | What to do |
| --- | --- |
| **Unreachable** | Check the address and port, and let Beacon's address through the machine's firewall. For a machine in a private network, [let it connect to Beacon](../reference/ssh.md#behind-nat) |
| **Login failed** | Copy the script under **Setup** and run it again as root. An account other than `beacon` must exist on the machine |
| **Host key changed** | If the machine was reinstalled, choose **Remove** in the **⋯** menu and add it again. If it was not, find out why first |
| **Handshake failed** | Run `sshd -t` on the machine, then read sshd's log |
| **Timed out** | Check again a little later. If it stays, check the network |
| **No certificate used** | The machine's sshd lets anyone in unchecked. Look at its settings, such as `PermitEmptyPasswords` |
| **Connector offline** | Run `systemctl restart beacon-connector` on the machine |
| **Gateway unreachable** | Get the machine that is the gateway ready first |

### Your own ssh cannot connect {#ssh-port}

If it times out, open port 17002 on the server. Behind a CDN, [give SSH an address of its own](https.md#ports).
If it says `Permission denied`, [add your SSH key](login.md#own-client) under **My account**.

## Monitoring {#monitoring}

### A monitor stays Unknown {#monitor-unknown}

Open **Monitoring › Probe locations**: at least one must say **Reporting**. For one that is **Not reporting**, read `docker logs beacon-probe` on its machine.
A push monitor waits for the job's first call.

### A service on Beacon's own server shows Down {#localhost}

Inside a container, `localhost` is the container. Use the server's address on your network instead.

### No notification arrives {#no-notification}

Open the alert and read **Notification record**. It has each channel's result and the reason it failed.
If no channel is there, tick one on the monitor, then press **Send a test** under **Notification channels**.

## Next {#next}

- [Report a problem](https://github.com/openlinkos/beacon/issues)
