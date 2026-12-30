# SSH

The daily steps are in the guide: [Machines](../guide/machines.md), [Log in to a machine](../guide/login.md) and [Access rules](../guide/access.md).

Run the command line in the folder of `compose.yaml`. In the examples, Beacon's public address is `beacon.example.com:17002`.

## User names {#user-names}

| Command | Logs in to |
| --- | --- |
| `ssh -p 17002 web-1@beacon.example.com` | The default account on `web-1` |
| `ssh -p 17002 deploy@web-1@beacon.example.com` | The account `deploy` on `web-1` |
| `ssh -p 17002 alice@beacon.example.com` | A menu of machines, chosen by number or name |

`scp`, `sftp`, `rsync` and port forwarding take the same user names.

## Settings {#settings}

Change them under **Bastion › SSH access**. Their keys are in [System settings](config.md#the-ssh-channel).

| Setting | Meaning |
| --- | --- |
| **Public address** | Where people's `ssh` connects, such as `beacon.example.com:17002`. Publish the port directly, not through an HTTP reverse proxy |
| **Addresses machines see** | Beacon's address as machines see it. Once set, certificates work from these addresses only |
| **Interval** | How often each machine's SSH is checked, 5 minutes by default |
| **Accounts to check** | The default account only, or every account |
| **Keep sessions for** | How long sessions, recordings, command records and file transfers stay, 180 days by default |
| **Recordings go to** | This machine, or S3-compatible storage |

## Machines behind NAT {#behind-nat}

For a machine Beacon cannot connect to directly. The machine must be able to reach Beacon's public address.

1. On the machine, as root, make a key and copy the public key it prints:

   ```bash
   ssh-keygen -t ed25519 -N '' -f /etc/ssh/beacon_connect_key
   cat /etc/ssh/beacon_connect_key.pub
   ```

2. In Beacon, click **Add machine**, set **Route** to **Behind NAT**, paste the public key into **Connector key**, and save.

3. On the machine's page, under **Setup**, copy the script and run it on the machine as root.

::: warning OpenSSH before 9.8
See the version first with `ssh -V`. Before 9.8, delete the line with `PerSourcePenaltyExemptList` from the script. Otherwise sshd does not start, and you are locked out of the machine.
:::

The script installs the service `beacon-connector`, which reconnects automatically. The list of machines shows whether it is connected.

To add the public key later, or change it:

```bash
docker compose exec beacon beacon machine connector nas-1 -key "ssh-ed25519 AAAA…"
```

Give each machine a key of its own.

## Through a gateway {#gateway}

For a network with one machine that can be reached from outside. That machine serves as the gateway, with nothing installed on it.

1. [Add the gateway](../guide/machines.md#add-a-machine) as any machine, for example `edge-1`.

2. Add the machine behind it: enter its inner address, such as `10.0.0.12`, and choose `edge-1` under **Gateway**. Or:

   ```bash
   docker compose exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-1
   ```

3. On the machine's page, click **Run setup**.

The gateway's sshd must allow TCP forwarding, as it does by default. To allow it to certain machines only, write `/etc/ssh/sshd_config.d/beacon-gateway.conf` on the gateway:

```
Match User beacon
  AllowTcpForwarding local
  PermitOpen 10.0.0.12:22 10.0.0.13:22
Match all
```

Then run `sshd -t && systemctl reload ssh`.

A gateway cannot go through another gateway, and cannot be removed while machines go through it.

## Connection tokens {#connection-tokens}

For clients where a password is easier to set up than a key, such as FileZilla and WinSCP. A token is a temporary password for one account on one machine.

1. On the machine's page, click **Get connection token**, choose the account, how long it lasts and how many sign-ins, and click **Make connection token**.

2. Copy the user name and the password. The password is shown only once.

3. Enter them in the client:

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@web-1@beacon.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@web-1@beacon.example.com
   ```

| Item | Limit |
| --- | --- |
| Lasts | 15 minutes, 1 hour, 8 hours or 24 hours |
| Sign-ins | Once, up to 10 times or up to 100 times |
| First sign-in | Within 5 minutes of making it |
| Who | People only, not agents |

To end one sooner, click **Revoke** beside it in **Connection tokens**, under **Personal settings › My account**.

## Port forwarding {#port-forwarding}

Reach a port that a machine can reach:

```bash
ssh -N -L 8080:127.0.0.1:80 -p 17002 web-1@beacon.example.com
```

For a database reached this way, your client gives the password. To have Beacon keep it, see [Databases](../guide/databases.md).

Statements of PostgreSQL and MySQL are recorded too when the connection is not encrypted. For a port other than 5432 or 3306, fill in **Database ports** in the machine's **Edit**.

## Telnet devices {#telnet}

For switches and routers that speak only Telnet. Telnet is not encrypted: go through a [gateway](#gateway) in the device's own network where you can.

1. Click **Add machine**, set **Protocol** to **Telnet, for a network device**, enter the address, and choose a **Gateway**.

2. On the device's page, under **Accounts**, click **Set login** and enter the device's user name and password.

3. Click **Check connection**, then **Connect**.

Or on the command line:

```bash
docker compose exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-1
printf '%s\n' 'PASSWORD' | docker compose exec -T beacon beacon machine login core-sw1 -username admin -password-file -
```

- It has a terminal and commands only: no files, no port forwarding, no setup script.
- Commands have no exit code.
- After changing the gateway, set the login again.
- If the login is in the vault, click **Use vault item** in place of entering it. Beacon then [follows the item](vault.md#links) when its password changes.
- When the device's prompts differ from these, or Beacon fails to sign in, change **Device prompts** in the login. They are regular expressions:

| Device prompt | Default |
| --- | --- |
| **Login prompt** | `(?i)(login\|username\|user name)\s*:\s*$` |
| **Password prompt** | `(?i)password\s*:\s*$` |
| **Shell prompt** | `[>#$%]\s*$` |

## Ansible {#ansible}

Beacon gives the inventory, and `ansible-playbook` runs on your computer with an agent's token and its SSH key.

1. Download the inventory. It has only the machines this agent may use:

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" -o beacon.yml \
     "https://beacon.example.com/api/v1/machines?format=ansible"
   ```

   Add `&group=web` for one machine group, or `&account=deploy` to log in as that account.

2. Add the line `beacon ssh-ed25519 …` from the comment at its top to `~/.ssh/known_hosts`.

3. Write `ansible.cfg`:

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/id_ed25519

   [ssh_connection]
   pipelining = True
   ```

4. Run it:

   ```bash
   ansible-playbook site.yml
   ```

Telnet devices are not in the inventory. `become` uses `sudo` on the machine, and `sudoers` there says what it may do.

## Agent runs {#run}

An agent using `ssh` can say which run a connection belongs to, and why. Its sessions, commands, file transfers and entries in the audit log can then be filtered by that run, or by the alert that started it:

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" \
  web-1 'systemctl restart relay'
```

`BEACON_RUN` is the `ALERT/DELIVERY` Beacon gave when it notified the agent, or an id of the agent's own. `BEACON_REASON` is one line. With Beacon's **SSH config**, setting environment variables of these names is enough.

## CSV import format {#import}

| Column | Content |
| --- | --- |
| `name` | The name, required |
| `address` | `host` or `host:port`, required. `connector` for a machine behind NAT |
| `accounts` | The accounts, the first being the default. `beacon` when empty |
| `groups` | Names, paths or ids of machine groups that exist |
| `labels` | Labels, such as `env=prod` |
| `note` | A note |

Separate several values in one cell with semicolons. A file has at most 500 rows and 1 MiB, in UTF-8.

## macOS machines {#macos}

1. Turn on **Remote Login** in **System Settings › General › Sharing**, and make an account called `beacon`.

2. As an administrator, write these two files. The first holds the key from the line `echo` of the setup script, under **Setup** on the machine's page:

   ```bash
   sudo tee /etc/ssh/beacon_ca.pub <<'EOF'
   ssh-ed25519 AAAA… beacon-ca
   EOF
   sudo tee /etc/ssh/sshd_config.d/beacon.conf <<'EOF'
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
   Match all
   EOF
   ```

3. Restart sshd:

   ```bash
   sudo launchctl kickstart -k system/com.openssh.sshd
   ```

## sshd refuses Beacon for a while {#penalties}

From OpenSSH 9.8, sshd refuses an address for a while after failed logins from it. Put Beacon's address in `/etc/ssh/sshd_config.d/beacon-address.conf`, then run `sshd -t && systemctl reload ssh`:

```
PerSourcePenaltyExemptList 203.0.113.7
```

Earlier versions do not support this line. Do not add it there.

## Pause access from the command line {#pause}

These commands do the same as **Pause all SSH access** under **Bastion › SSH access**, and **End** on a session's page:

```bash
docker compose exec beacon beacon ssh pause
docker compose exec beacon beacon ssh status
docker compose exec beacon beacon ssh resume
docker compose exec beacon beacon ssh terminate SESSION -reason "wrong machine"
```

## Remove a machine {#remove}

Click **Remove** in the **⋯** menu of the machine's page. Its sessions and recordings are kept. Then, on the machine as root, delete the files Beacon wrote:

```bash
rm -f /etc/ssh/beacon_ca.pub /etc/ssh/sshd_config.d/beacon*.conf
sshd -t && systemctl reload ssh
```

On a machine behind NAT, remove the service as well:

```bash
systemctl disable --now beacon-connector
rm -f /etc/systemd/system/beacon-connector.service /etc/ssh/beacon_connect_key* /etc/ssh/beacon_known_hosts
```
