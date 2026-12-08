# Give agents a machine

By the end of this page an agent reaches a server through Beacon's SSH channel, without ever holding a key or a password for the machine. How a connection goes:

- the agent signs in to Beacon with its own key;
- Beacon checks that it may reach the machine;
- Beacon connects with a certificate for that one connection, valid for five minutes;
- every session leaves a record of who connected, to what and when.

Taking the agent's access away closes what it has open at once.

You need:

- Beacon running.
- An agent whose preset is On call or Operator (they give `machines:ssh`), and whose owner's role allows it ([Invite your team](people.md)).

The commands run on the centre. The reference deployment has them as `docker exec beacon beacon …`.

## Turn it on {#turn-it-on}

On its first start, Beacon makes the channel's host key and the certificate authority (CA) that signs its certificates, and keeps both encrypted in its database. `beacon serve` opens the channel on `-ssh-listen` (`:17002` in the reference deployment); `-ssh-listen off` leaves it closed.

1. **Say where it is reached.** In **Settings › SSH channel** (or `PATCH /api/v1/settings/ssh`), set the public address people and agents connect to (`ssh.example.com:17002`) and how long sessions are kept (180 days by default). When Beacon's addresses are fixed, also set the source addresses certificates are limited to ([System settings](../reference/config.md#the-ssh-channel)).
2. **Publish the port and check it.** The channel is plain SSH on its own port: publish it directly, not through the HTTP proxy. `beacon ssh status` then says:

   ```
   agents reach machines; the channel's host key is ssh-ed25519 AAAA…
   ```

**Guard the CA.** Its private key lets whoever holds it into every machine that trusts it. It never leaves the database, sealed under `<data-dir>/master.key`, so whoever has both has the CA. Back them up and keep them as you keep the machines' own keys ([Backup and restore](../self-hosting/backup.md)). The [security model](../self-hosting/security.md) says what the channel guarantees.

## Add a machine {#add-a-machine}

1. **On the centre**, name the machine and its address. Beacon connects to port 22 (or `HOST:PORT`) once for each kind of host key (Ed25519, ECDSA, RSA), pins the Ed25519 key when there is one, keeps the others on record, and prints what the machine needs:

   ```bash
   docker exec beacon beacon machine add edge-1 edge-1.example.net -note "Los Angeles edge node"
   ```

   You will see:

   ```
   added edge-1 at edge-1.example.net:22 as beacon; its host key is SHA256:…
   On the machine, as root, if not done yet (Beacon's certificates are trusted for beacon alone):
     echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub
     ...
   ```

2. **On the machine, as root**, run the lines it printed:

   ```bash
   echo 'ssh-ed25519 AAAA… beacon-ca' > /etc/ssh/beacon_ca.pub   # the line machine add printed; beacon machine ca prints it again
   printf 'Match User beacon\n  TrustedUserCAKeys /etc/ssh/beacon_ca.pub\nMatch all\n' > /etc/ssh/sshd_config.d/beacon.conf
   id beacon >/dev/null 2>&1 || useradd -m -s /bin/bash -p '*' beacon   # the account Beacon's certificates name
   systemctl reload ssh
   ```

   The `Match User` block trusts Beacon's CA for that one account: the machine itself refuses certificates for any other, `root` included. A machine added with `-user` names that account here; after changing the account in Beacon, run this line again. Check that `sshd_config` includes `/etc/ssh/sshd_config.d/*.conf`, and run `sshd -t` before reloading. The service is `ssh` on Debian and Ubuntu, `sshd` on RHEL and the like.

   **Or let Beacon do it**: **Set it up for me**, under **What the machine needs** in the machine's drawer, is for someone who may change the machine (a person; an owner for a core machine).

   - Give once a login that may act as root: `root`, or a sudo account, with its password or private key (and the sudo password if sudo asks for another).
   - Beacon signs in, checks the pinned host key (sending nothing otherwise), runs these lines as root, reloads `ssh` or `sshd` and checks machine SSH.
   - It keeps nothing of the login. The audit records only who set the machine up, as which account.
   - REST: `POST /api/v1/machines/{name}/setup`; `machine.setup_failed` says what the machine said.

3. **Give the account only the rights its work needs.** What the account may do is the real boundary. For example, in `/etc/sudoers.d/beacon`:

   ```
   beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart relay, /usr/bin/journalctl
   ```

**On a Mac**, turn on **Remote Login** under **System Settings › General › Sharing** and write the first two lines as they are. Make the account with **Users & Groups** (or `sysadminctl -addUser`), and restart sshd with `launchctl kickstart -k system/com.openssh.sshd`.

**OpenSSH 9.8 or later**: add `PerSourcePenaltyExemptList 203.0.113.7`, with the centre's source address, at the top of `beacon.conf` before the `Match` line. Every connection from Beacon comes from that address. Validate and reload sshd.

Other options and commands:

- `-user` names another account than `beacon`. Only a person or `beacon` on the host sets or changes it, and only `beacon` on the host may name `root`.
- `-critical` marks the machine as critical (*core* in the console). Only an owner or `beacon` on the host marks, changes or removes a critical machine. Rules and credentials reach it as any other ([Machine access](../reference/permissions.md#machine-access)).
- `machine list` shows every machine; `machine add … -replace` pins a new host key after a reinstall.
- `machine remove NAME` forgets a machine and keeps its sessions on record. On the machine, also remove `/etc/ssh/beacon_ca.pub` and the `Match User` block, so that nobody can add it again and reach it.

**One machine, one record.** Beacon refuses a machine at another machine's address, or with a host key another machine is known by (`machine.alias`), whoever adds it.

- A machine is known by every host key it offered when added. One added before Beacon asked for them all is known by its pinned key alone, until added again with `-replace`.
- A clone of another machine's image shares its host keys until it makes its own: `rm /etc/ssh/ssh_host_*; ssh-keygen -A`, then reload sshd.
- A machine on Beacon's own host (loopback, link-local, `localhost`) is added only with `beacon machine add` on the host.
- At start, Beacon logs any machine recorded twice before this check; remove the record that should not be there.

**In the console**, **Machines** does the same for someone with `machines:write` and access to all machines; a credential that names its machines changes none ([Changing machines](../reference/permissions.md#changing-machines)).

- **Add machine** takes the name; how Beacon reaches it, **At an address** (`host` or `host:port`, with a **Gateway** if needed) or **Behind NAT: it connects out** (with its key); the accounts (`beacon` first by default), **Machine groups**, labels, operating system and note; and, for an owner, the core flag.
- **What the machine needs**, in the drawer with `machines:write`, shows the lines the command prints.
- **Edit** changes the note, gateway, accounts, groups, labels and operating system, and, for an owner, the core flag. A new host key or connector key takes `beacon machine add … -replace` or `beacon machine connector` on the host.
- **Remove** asks first: the machine is forgotten, what is open on it closes, its sessions stay on record.

A machine Beacon cannot reach either connects out ([Machines behind NAT](#machines-behind-nat)) or is reached through one it can ([Machines behind a gateway](#machines-behind-a-gateway)).

### Import machines from a file {#import-machines}

Put many machines in a CSV file, one per row, under a header row: `name` and `address`, and optionally `accounts`, `groups`, `labels` and `note`. Separate several values in a cell with semicolons; an account may carry a note after a colon. Give a group by its ID, its path or a unique name. A machine behind NAT has the address `connector`.

```csv
name,address,accounts,groups,labels,note
web-1,192.0.2.10,beacon;deploy:Deploys the site,Production / Web,env=prod;role=web,Serves www.example.com
nat-1,connector,beacon,Staging,env=staging,Behind NAT
```

```bash
docker cp machines.csv beacon:/tmp/machines.csv
docker exec beacon beacon machine import /tmp/machines.csv            # check every row
docker exec beacon beacon machine import /tmp/machines.csv -commit    # add the rows without problems
```

- **Every row is checked first**, as adding it would, without reaching any machine: name, address, accounts, groups, labels, clashes with other machines or rows, and whether you may add it.
- **`-commit` adds the rows without problems**, twenty at a time, each as `machine add` does (host key pinned within 15 seconds, audited). Rows with problems are left out; an unreachable machine fails alone.
- **Each machine added says what remains**: the root setup (printed once for machines that share it), or its connector key and setup. The chat hears one line for the file.

In the console: **Machines › … › Import machines from a CSV file**, which shows the rows with problems first. REST: `POST /api/v1/machines/import` (`?commit=true` to add).

## Check machine SSH {#check-machine-ssh}

After reloading sshd, choose **Check SSH** at the foot of the machine's drawer (`POST /api/v1/machines/{name}/check`). It takes `machines:ssh` (On call or above) and access to the machine. Beacon checks the route, the pinned host key and its certificate, without opening a shell. The drawer says where it stopped and what to look at, with the outcome's code (`connector_disconnected`, `host_key_mismatch`, `authentication_incomplete`, …). It is audited as `machine_ssh_check`, with the account.

- **Check SSH** checks the default account (or the first you may use); **Check** beside an account under **Accounts** checks that one (`?account=deploy`); **Check SSH as each** checks each you may use (`?all=true`).
- For many machines, choose them on **Machines** and **Check SSH** in the bar: five at a time.

**Beacon checks every machine on its own** too, as `ssh.connectivity_check` in **Settings › SSH channel** says: `5m` (the default), `15m`, `1h` or `off`. It checks the default account, or every account with `ssh.connectivity_accounts` set to `all`. It runs eight at a time, not while access is paused, opens no session and is not audited. Each check is a sign-in in the machine's sshd log (key ID `for beacon via schedule`), which is why it can be slowed or turned off.

The outcome shows in the **Connectivity** column on **Machines** (**Ready**, the code where it stopped, or **Not checked**), which can filter the list, including **An account failing**. The drawer shows each account's outcome with a bar of its history (up to 50 runs over 30 days). `GET /api/v1/machines` and `list_machines` give it as `connectivity` and filter by it ([REST API](../reference/api.md#machines-and-sessions)). Your own **Check SSH** updates it too; a machine added again starts unchecked.

**Machine SSH is ready** confirms the handshake from Beacon; then [connect as yourself](#connect-as-yourself) to check your own key. Otherwise:

- **Certificate login did not complete**: check the machine account, `TrustedUserCAKeys` and sshd's logs.
- **Host key mismatch**: verify the machine's fingerprint before updating the pin.
- **Behind NAT**: check that the connector forwards to the right sshd port.
- **Behind a gateway**: the check names the hop that failed ([Machines behind a gateway](#machines-behind-a-gateway)).
- **A Telnet device** has **Check connection** instead ([Telnet devices](#telnet-devices)).

Using another account, `machine.auth_refused` means the machine refused Beacon's certificate for it: the account is missing, or sshd does not trust Beacon's CA for it ([Add a machine](#add-a-machine)). `machine.unreachable` means Beacon could not connect; behind a gateway, it says which hop failed.

## Connect as yourself {#connect-as-yourself}

**In the browser**, **Open terminal** at the foot of the machine's drawer opens **Terminal** on it, as the first account you may use, with no key of your own. Without a key, [connect with a token](#connect-with-a-token). With a key, for your own `ssh`, `scp` and `rsync`:

1. **Register a key** (On call or above): **My account › SSH keys › Add SSH key**. To make one:

   ```bash
   mkdir -p -m 700 ~/.ssh
   ssh-keygen -t ed25519 -f ~/.ssh/beacon-personal
   ```

   Register only `~/.ssh/beacon-personal.pub`. A key belongs to one identity, so your agent needs another key, even on the same workstation.

2. **Copy the `Host` block.** Open `edge-1` on **Machines**. With the channel's public address set (`ssh.public_address`), its drawer shows **Your own ssh**:

   ```
   Host edge-1
     HostName ssh.example.com
     Port 17002
     User edge-1
     HostKeyAlias beacon
     SendEnv BEACON_RUN BEACON_REASON
   ```

   Put it in `~/.ssh/beacon-personal.conf`, with the lines that select your key:

   ```
     IdentityFile ~/.ssh/beacon-personal
     IdentitiesOnly yes
   ```

3. **Trust the channel's host key.** Add `beacon` and the key `beacon ssh status` prints to `~/.ssh/known_hosts` (`beacon ssh-ed25519 AAAA…`). `GET /api/v1/machines/edge-1` returns the line as `known_hosts`.
4. **Connect**: `ssh -F ~/.ssh/beacon-personal.conf edge-1 hostname`.
5. **Find it on record.** On **Sessions**, open the command to replay it. The actor is your username; an agent's sessions show `person / agent`.

Removing a key under **My account › SSH keys** closes its connections and stops it signing in.

## Connect with a token {#connect-with-a-token}

Without a key of your own, or with a client that has none (FileZilla, WinSCP, a database tool's SSH tunnel), make a **connection token**: a password for one machine as one account, for any SSH client.

1. **Make it.** **Connect with your own client**, at the foot of the machine's drawer (or in **Terminal**'s **…** menu), takes On call or above and a rule that gives you the machine. Choose the account, how long it lasts (15 minutes, an hour, 8 hours or 24 hours) and how many sign-ins (once, up to 10 or up to 100), then **Make connection token**. Beacon asks for your password again if you have not signed in recently.
2. **Copy it.** The console shows, once, the user name (`deploy@edge-1`), the password (`lbc_…`) and lines to copy:

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   scp -P 17002 -o PubkeyAuthentication=no FILE deploy@edge-1@ssh.example.com:/tmp/
   ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@edge-1@ssh.example.com
   ```

   `-o PubkeyAuthentication=no` keeps the client from offering your keys first. The lines need the channel's public address; without it, you get the user name and password alone. A client with a form takes host, port, user name and password.
3. **Sign in.** Paste the password when asked (OpenSSH asks `Connection token:`). To trust the channel the first time, compare the host key fingerprint the console shows, or add its `known_hosts` line.

How it holds together:

- **One user name.** The token signs in only as `ACCOUNT@MACHINE`: not the machine alone, another account or the menu.
- **Your own session.** Rules are checked at sign-in and while it is open; a change that takes the machine away closes it. Sessions are recorded under your name, naming the token (`connect:ID`).
- **Short life.** The first sign-in must come within five minutes. Then it signs in as often as you chose (clients open several connections) until it ends (an hour by default); what it opened then closes.
- **Revocable.** **My account › Sessions** lists your tokens under **Connection tokens**; **Revoke** ends one and closes what it opened. Signing out everywhere else, a new password or a disabled account end them too.
- **Hashed.** Beacon keeps only its SHA-256.
- **Guessing fails.** A wrong token gets the answer a wrong key gets and counts as a failed sign-in: 20 in 10 minutes turn the address away, right tokens included. The sign-in log has every attempt, with **Connection token** as the method; a refusal is logged under the token's owner when the password was one of their tokens.
- **On record.** Audited as `connection_token_create`, `connection_token_use` and `connection_token_revoke`, on the machine's [timeline](reconstruct.md), and told to the chat when made or revoked.
- **People only.** Agents and tokens get `auth.person_required`.

REST: `POST`, `GET` and `DELETE` on `/api/v1/connection-tokens` ([REST API](../reference/api.md#machines-and-sessions)).

## Give an agent access {#give-an-agent-access}

An interactive agent signed in with OAuth uses `run_command` without an SSH key. For its own OpenSSH client, it registers a key of its own: [Connect with your own ssh, scp and rsync](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync).

A headless agent is made with its key:

```bash
docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall \
  -machines edge-1,edge-2 -ssh-key "ssh-ed25519 AAAA… agent@workstation"
```

`-machines` gives it a rule of its own: the machines named, each with an optional end (`edge-1@72h`, `edge-1@2026-12-31`), or `all`, including machines added later. Without it, the agent reaches none. `beacon agent machines NAME …` changes it. The same credentials work for MCP and REST. A standalone token keeps its keys and machines on the token (`token ssh-key`, `token machines`). See [Machine access](../reference/permissions.md#machine-access), and [access rules](#access-rules) for more by group, label or account.

## Let the agent connect

Either way, with the same credentials:

- **Its own ssh.** `list_machines` returns an `ssh_config` block and a `known_hosts` line, for its `ssh`, `scp`, `sftp`, `rsync` and `ssh -L` ([Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)).
- **Beacon's tools.** `run_command`, `read_file`, `write_file` and `edit_file` behave as an agent's own tools; `list_machines` lists the machines and accounts it may use ([MCP tools](../reference/mcp.md)). Each tool call is a session of its own.

Every command, shell, transfer, forwarded port and tool call is a session, kept for `ssh.keep` (180 days):

- **The recording**: terminal input and output as they passed, an asciicast v3 file under `data_dir/recordings/` to replay on the session's page.
- **The transcript**: a command's or tool's input and output, or a shell's commands and exit statuses.
- **SFTP and port forwards**: connection metadata. The console shows when a capture is incomplete or failed.
- **The alert chat**: one line per agent and machine, with a **Replay** link for signed-in readers.

**No session goes unrecorded.** A recording holds at most 16 MiB of input and output (binary, escaped, takes up to six times the room). When the next bytes would not fit, Beacon closes the session and says why on stderr; a tool call returns `ssh.recording_limit`.

- The limit covers whatever runs as a command, `rsync`, `scp -O`, `tar` over `ssh` and `git push` included.
- Copy large files with `scp` or `sftp`: SFTP keeps metadata, not bytes. Cut long output with `head` or `grep`.
- A recording that cannot be written closes its session too (`recording_failed`; `ssh.evidence_unavailable` for a tool call).

A shell's commands are split by the shell-integration marks in its output. Any program can print such marks, so the list is a guide (`commands_advisory`); the recording keeps the raw output. Lines without a terminal end in a bare `\n`, which the replay shows as `\r\n`; the file keeps what was sent.

## Accounts, groups and access rules {#access-rules}

A machine has:

- **Accounts** Beacon's certificates sign in as, each with a note (`deploy`: deploys the site). The first is the default. Set them with `-accounts deploy:deploys` on `beacon machine add` or `set`; the printed setup trusts Beacon's CA for them alone.
- **Labels**, such as `env=prod`.
- **Machine groups**, a tree (`Production / Databases`); a machine may sit in several.

**Change many machines at once**: choose them on **Machines** and use the bar:

- **Machine groups**, **Labels** and **Note**: add, remove or set them.
- **Accounts**: add one with its note, or take one away. A machine that has it keeps it as it is, and each keeps at least one. An account added must exist on each machine, trusted for Beacon's CA (**What the machine needs**).
- **Remove**, after a confirmation; **Open in the terminal**, a tab on each.

It is one call (`POST /api/v1/machines/bulk`; MCP `save_machine` with `machines`, `remove_machine` with `names`), but each machine is checked, versioned and audited on its own. A core machine changes only by an owner, accounts only by a person, and one changed meanwhile is left for you to review. A toast says what changed and what did not, and why; the chat hears once.

**Access rules** say who may use which machines, as which accounts. A rule names people, groups, everyone, agents or tokens; selects machines by name, group, label or all (core ones included); and may name accounts, have a time limit (`-from`, `-until`) or be switched off.

A rule gives every way in: a shell, commands (`ssh host command`, `run_command`, jobs), files (SFTP, `scp`, `rsync`, the file tools and manager), forwarded ports, and `kubectl` on the [Kubernetes clusters](kubernetes.md) it selects. What a subject reaches is the sum of its rules ([Access rules](../reference/permissions.md#access-rules)).

```bash
docker exec beacon beacon machine group add Production
docker exec beacon beacon machine group put production edge-1 edge-2
docker exec beacon beacon access add -name "Ops deploy" -subjects group:ops,agent:claude-oncall \
  -machines group:production -accounts deploy
docker exec beacon beacon access reach agent:claude-oncall
```

- **An agent** reaches only what its own rules and its owner's both allow.
- **Who reaches a machine**: `beacon machine who edge-1`, or **Who can reach it** in its drawer.
- **What someone reaches**: `beacon access reach`, or **What someone reaches** on **Access rules** (`GET /api/v1/access?subject=user:bob`), by machine, account and rule. Without `machines:write`, **What I reach** shows your own.
- **A machine behind a gateway** takes access to it alone, not to the gateway.

Signing in through the channel:

- `ssh -p 17002 deploy@edge-1@beacon.example.com` (or `-l deploy@edge-1`) signs in as `deploy`; the machine's name alone, as the default account the rules allow.
- `ssh -p 17002 alice@beacon.example.com`, your own name, opens a **menu** of your machines: type to search, pick with the arrows or a number, press Enter, and choose an account if several. When the shell ends, the menu is back; `q` (with nothing typed) or Ctrl-D leaves. With `list` and no terminal, it prints the machines and how to reach each.

### Account templates {#account-templates}

An **account template** describes a machine account once: its name (`deploy`) and a note. It keeps no secret: machines trust Beacon's CA.

- **Add to machines**, on **Account templates**, gives the account to the machines you choose, a group's (with its subgroups) or a label's, each checked and recorded as in a bulk change (`POST /api/v1/account-templates/{name}/apply`; MCP `save_machine` with `machines` and `template`). A machine that has it keeps it as it is.
- The account must exist on each machine, trusted for Beacon's CA (**What the machine needs**).
- A template lists the machines with its account. Changing or removing it changes no machine; take an account away with **Accounts** on **Machines**.

### Discover accounts {#discover-accounts}

**Discover accounts**, under **Accounts** on a machine's page, lists the users on the machine and changes nothing.

- **How**: it runs `getent passwd || dscacheutil -q user || cat /etc/passwd` (after reading `UID_MIN` from `/etc/login.defs` on Linux) as the default account you may use. It is a recorded session like any command.
- **What**: each user's UID, shell and home. System users are hidden until **Show system users**: a UID below `UID_MIN` (else 1000, or 500 on macOS), root aside; `nobody`; a shell such as `nologin`. Existing accounts are marked.
- **Adding**: a person who may change the machine ticks users and chooses **Add the accounts chosen**: one audited change (`machine_update`), echoed to the chat. `root` cannot be ticked; only `beacon machine` on the host adds it. No password is needed, but the setup must trust Beacon's CA for each new account.

API: `GET /api/v1/machines/{name}/users` (`machines:ssh` and access); MCP `list_machines` with `users` and the machine's name. Accounts are then added with `POST /api/v1/machines/bulk` and `add_accounts`. A Telnet device has none (`machine.telnet`).

## Sessions, commands and transfers {#sessions}

**Watch and end.** Every session can be watched live (in the console, or `GET /api/v1/sessions/{id}/live`). A person with `machines:write` who may see it can end it with a reason (`beacon ssh terminate SESSION -reason TEXT`), recorded with who and why. A shell's commands link to where each starts in the replay.

**Share** a session that has a terminal, as JumpServer does: someone joins from their browser to watch, or to watch and type.

1. **Share it**: **Share** in the terminal's toolbar, by the session's own person; or from the live view, by a person with `machines:write` who may see it.
2. **Choose** one person, or a link for anyone signed in to Beacon (shown once, kept as SHA-256); **Watch** or **Watch and type**; and 10 minutes to 24 hours, never past the session.
3. **Join** from **Shared with me** on **Sessions**, at the terminal's current screen. Only people join, never agents or tokens.

REST: `POST /api/v1/sessions/{id}/shares` with `person` or `link`, `mode` (`watch` or `type`) and `minutes`.

A share never gives more than the person's own access. To join, they must be able to see the session; to type, their rules must give them the machine as the session's account, or they only watch. Their place closes when that access ends. Everyone sees a line when someone joins or leaves. The toolbar lists who is in, with **Remove** (no share lets them back) and **End share** (whoever joined through it leaves); ending the session ends every place.

On record, the recording marks each join and leave and each change of typist (`beacon: input from NAME`), and commands name who entered them (`by`). The session lists who joined, how and when. The audit log has `ssh_share`, `ssh_share_join`, `ssh_share_leave`, `ssh_share_remove` and `ssh_share_end`, and the chat hears of them.

**Command records.** Every command is a record (time, who, machine, account, command, exit status), searchable across sessions; so is each SQL statement sent in the clear through a forward ([Reach a database](#databases)).

In bash 4.4 or later, Beacon's shell integration reports each command. In other shells (an older bash such as RHEL 7's 4.2, or one started another way) and on Telnet devices, each line entered is a record, as the keys typed it, so tab completion, history and aliases show as keys.

**File transfers.** Every file moved (SFTP operations, `scp`, `rsync`, the file tools) is a record with direction, path, size and result (`denied` when Beacon refused it). Records and transfers are kept as long as sessions.

A file written through the tools or uploaded over SFTP or `scp` keeps the SHA-256 of before and after, and a text file up to 256 KiB a diff, sealed beside the recording. A file named like a secret (`.env`, `id_rsa`, `*.key`, `*.pem`, …) keeps hashes only ([What a file became](reconstruct.md#files)). Each command's output is readable on its own ([A command's output](reconstruct.md#output)).

**Export CSV** on **Sessions**, **Command records** and **File transfers** downloads what the filters select, newest first, up to 10,000 rows (narrow the filters for more). Scripts add `format=csv` to the list's endpoint. A cell starting with `=`, `+`, `-` or `@` gets a leading single quote.

A **job** runs one command on several machines, or a group's, ten at a time, each a recorded session: the console's batch commands, or `run_command` with `machines`. With `background` it answers at once; `get_job` returns each machine's output or stops it. **Run again** on a finished job refills **Run a command**.

### Send a file to many machines {#send-a-file}

**Jobs › Send a file to machines** uploads a file once (at most 64 MiB). Beacon writes it over SFTP to the same path on each machine chosen, or a group's, ten at a time.

- A path ending in `/` is a directory, where the file keeps its name; missing directories are made.
- Each machine is checked against the rules as the account chosen (or its default); one the sender may not use fails alone.
- Each write is an SFTP session with its transfer. The whole is a job with each result, the file's size and SHA-256, and the path.

REST: `POST /api/v1/jobs/files?path=/etc/app/&machines=web-1,web-2` with the file as the body.

### Scheduled jobs {#scheduled-jobs}

A person can run a job every so many minutes, or by a five-field cron expression in a time zone (`30 3 * * *` with `Asia/Shanghai` is 03:30 there daily). **Jobs › Scheduled jobs** adds, switches, runs and lists them; each run is a normal job.

- It runs as its maker, only on machines they still reach, checked at saving and again at each run. A maker who may no longer run jobs gets the run refused, on record and in the chat.
- A run due while the last still goes is skipped; runs missed while Beacon was stopped are not made up.
- Only the maker changes what it runs; a person with `machines:write` sees all and may switch off or remove any.

Agents schedule their own work and use `run_command`. REST: `/api/v1/job-schedules`.

### Name the agent run {#run}

An agent's own `ssh`, `scp`, `sftp` or `rsync` can say which agent run its work is for, and why, so its sessions, commands and transfers are tied to that run:

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" web-1 'systemctl restart relay'
```

- **`BEACON_RUN`** is `ALERT/DELIVERY` from the hook that woke the agent (`beacon-oncall` sets it), or an id of its own: letters, digits, `-`, `_` and `.`. A malformed one is not recorded, and `ssh` says why.
- **`BEACON_REASON`** is one line, cleaned and cut at 500 characters.
- The `SendEnv` line in Beacon's `ssh_config` block sends both from the environment; with another configuration, add `-o SendEnv="BEACON_RUN BEACON_REASON"`. A forwarded port takes the values its connection's sessions gave last. The machine never sees them.

[Reconstruct what happened](reconstruct.md) reads a run back.

## Run Ansible through Beacon {#ansible}

People and agents run their own `ansible-playbook` through the channel, with their own key. Beacon runs no playbooks: it gives the inventory, reaches the machines and records every task.

1. **Get the inventory.** `GET /api/v1/machines?format=ansible` lists the machines you may open a session on, as YAML:

   ```bash
   curl -fsS -H "Authorization: Bearer $BEACON_TOKEN" -o beacon.yml "https://beacon.example.com/api/v1/machines?format=ansible"
   ```

   ```yaml
   all:
     vars:
       ansible_host: ssh.example.com
       ansible_port: 17002
       ansible_remote_tmp: $HOME/.ansible/tmp
       ansible_ssh_common_args: -o HostKeyAlias=beacon -o SendEnv="BEACON_RUN BEACON_REASON"
     hosts:
       db-1:
         ansible_user: db-1
         beacon_accounts: [beacon]
         beacon_critical: true
       web-1:
         ansible_user: web-1
         beacon_accounts: [beacon, deploy]
     children:
       label_env_prod:
         hosts:
           db-1: {}
           web-1: {}
       production:
         hosts:
           web-1: {}
         children:
           databases:
             hosts:
               db-1: {}
   ```

   - Every machine is at the channel's public address (`ssh.no_public_address` without one). `ansible_user` is the machine's name, the default account your rules allow; `account=deploy` signs in as `deploy@web-1`.
   - Groups are the machine groups (by ID, `-` as `_`) and labels (`label_KEY_VALUE`); `beacon_accounts` and `beacon_critical` describe each machine.
   - The list's filters apply: `?format=ansible&group=production` gives one group.
   - `ansible_remote_tmp` keeps temporary files in the account's home; without it, Ansible leaves a `~web-1` directory there.
   - Telnet devices are left out. Over MCP, `list_machines` with `ansible: true` answers `ansible_inventory`.

2. **Trust the channel's host key** once: add the line in the inventory's comment, `beacon ssh-ed25519 AAAA…`, to `~/.ssh/known_hosts`.

3. **Set up `ansible.cfg`** with your key and pipelining:

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/beacon-agent

   [ssh_connection]
   pipelining = True
   ```

   With pipelining a task is usually one session rather than four or five, and the module with its arguments is in the transcript as `stdin`. Leave `ControlMaster` and `ControlPersist` as they are: one connection per machine carries all its sessions.

4. **Run it**, naming the run:

   ```bash
   BEACON_RUN=deploy-20261206 BEACON_REASON="roll out the new motd" ansible-playbook site.yml
   ```

What the record shows:

- **Each command** is an `exec` session and a command record with its exit status: the `python3` that runs a module and, without pipelining, the `mkdir`, `chmod` and `rm` of its temporary directory.
- **Each file copied** is an SFTP session with a file transfer: the module without pipelining (`AnsiballZ_copy.py`), and what `copy` and `template` send, with hashes and, for text, a diff ([What a file became](reconstruct.md#files)).
- **The run**: the inventory's `SendEnv` sends `BEACON_RUN` and `BEACON_REASON` with every session ([Name the agent run](#run)), as `-o SetEnv=BEACON_RUN=…` in `ansible_ssh_extra_args` would. On the timeline, `run=deploy-20261206` lists the play in order ([Reconstruct what happened](reconstruct.md#run)).
- **The brakes apply as for any `ssh`**: a machine the rules no longer give, a paused channel or an ended session fails its task as unreachable.

`become` runs `sudo` like any command: the machine's `sudoers` says what the account may do.

## Reach a database {#databases}

To use a database without holding its password, with every statement recorded even over TLS, let Beacon keep its login: [Databases](databases.md). This section is the other way, for any database: a forward through a machine to its port, the client holding the login.

```bash
ssh -p 17002 -N -L 5433:127.0.0.1:5432 db-1@beacon.example.com
psql "host=127.0.0.1 port=5433 user=app dbname=appdb sslmode=disable"   # or point DBeaver, DataGrip or any client at 127.0.0.1:5433
```

The forward takes access to the machine, and is a session (who, through which machine, to where, when, how long, how many bytes). Pausing, ending it or a rule change closes it.

**SQL statements.** Beacon reads the PostgreSQL or MySQL (and MariaDB) protocol on a copy of what passes, never holding up or changing a byte. Each statement the client sends is a command record of kind `sql`, with the database and user the client gave.

See them on the session's page (latest 1,000) and under **Command records** › **SQL statements** (`GET /api/v1/commands?kind=sql`), searched and exported like any command. The forward's record says which protocol it was read as, the user and database it signed in to, and how many statements it recorded.

- **Ports read**: those the machine declares, on whatever host the forward goes to (**Database ports** in **Edit**, `databases` in `PATCH /api/v1/machines/{name}` and `save_machine`, or `beacon machine set db-1 -databases 5432=postgres,6432=postgres`). While none are declared, 5432 is read as PostgreSQL and 3306 as MySQL. Others are relayed unread.
- **Recorded**: simple queries and prepared statements as sent (a prepared one once, marked as such). In MySQL, `USE` changes the database recorded, whether or not the server accepted it. Over 16 KiB, a statement is cut, with a marker.
- **Never recorded**: the sign-in, values bound to parameters, MySQL query attributes, `COPY` and `LOAD DATA LOCAL INFILE` data. A password literal (`PASSWORD '…'`, `IDENTIFIED BY '…'`) is recorded as `'***'` where it can be told; a secret elsewhere in a statement is recorded as sent.

Beacon stops reading, and goes on relaying, when the connection is encrypted (TLS or GSSAPI), compressed (MySQL), not the expected protocol, carries a message over 1 MiB, or Beacon falls behind. The session's page says why.

Most clients use TLS whenever the server offers it, as MySQL 8 does: through Beacon, use `sslmode=disable` (PostgreSQL) or `--ssl-mode=DISABLED` (MySQL). The SSH channel encrypts only as far as the machine, so do this where the network beyond is trusted, or with the database on the machine itself.

A statement is recorded, never refused. Where every statement must be on record, keep the database's own audit log (`log_statement`, MySQL's audit plugin), and give agents accounts with only the rights they need. Web database clients and RDP are not part of Beacon ([Goals](../about/goals.md#not-doing)).

## Pause, or stop one agent

`beacon ssh pause` closes every session at once and refuses new ones until `beacon ssh resume`; `ssh status` says which. Anyone with `machines:write` may pause; only a person, or `beacon ssh resume` on the host, resumes.

To stop one agent, revoke its credentials or delete it on its page, or run `beacon token revoke NAME`; what it has open closes at once ([Stop an agent, pause everything](stop.md)).

A connection stays bound to the machine as it was when opened. Removing or re-adding the machine, taking away its account, or a rule change that no longer gives it closes what is open on it; a multiplexed connection opens no new session on the changed machine.

## Machines behind NAT {#machines-behind-nat}

A machine Beacon cannot reach (behind NAT, an outbound-only firewall, a box at home) connects out to the channel with its own OpenSSH client, and Beacon reaches its sshd through that connection. Nothing is installed.

1. **On the machine, as root**, make the key it connects out with:

   ```bash
   ssh-keygen -t ed25519 -N '' -C 'beacon connector edge-9' -f /etc/ssh/beacon_connect_key
   ```

2. **On the centre**, register the key from `/etc/ssh/beacon_connect_key.pub`:

   ```bash
   docker exec beacon beacon machine add edge-9 connector -key "ssh-ed25519 AAAA… beacon connector edge-9" -note "office NAS"
   ```

   You will see `added edge-9 as a connector machine (user beacon): it connects out to Beacon with ssh -R; …` and a script that sets up the CA and the `beacon` account, a `beacon-connector` user and a systemd unit with `Restart=always`.

   The host key is pinned: give it with `-host-key`, or Beacon learns its Ed25519 key at the first connection (audited, and told to the chat). A machine without an Ed25519 key needs its key given, by a person or `beacon machine` on the host. Before the first session, Beacon records the machine's other host keys (`machine_host_key`), and refuses it if one belongs to another machine or the given key is not among them (`machine_host_key_refused`).

   Each machine needs a key of its own: make a new one on a clone. Re-adding the machine, changing its key or making Beacon dial it closes the connection; the unit reconnects.

From then on it is like any other machine. `machine list` shows `connector: true` and `connected`; while the connector is down, use fails with `machine.disconnected`; after a Beacon restart, units reconnect within seconds. A connector key signs in only as its own machine and opens no session ([security model](../self-hosting/security.md)).

## Machines behind a gateway {#machines-behind-a-gateway}

When a network has one machine Beacon can reach and many it cannot, name that machine the others' **gateway**, as JumpServer does. Beacon reaches them as `ssh -J` does: it asks the gateway's sshd for a TCP forward to the machine, then runs the machine's own SSH handshake over it, with its pinned host key and certificate. Nothing is installed on the gateway.

1. **Add the gateway** like any machine, at its address or behind NAT. One hop only: a gateway has no gateway of its own.

2. **Let the gateway's account forward.** Beacon signs in to the gateway as its default account, which sshd must let forward TCP (`AllowTcpForwarding yes`, the default, or `local`). To limit it, add `PermitOpen` to the `Match User` block in the gateway's `beacon.conf`, then `sshd -t` and reload:

   ```
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     AllowTcpForwarding local
     PermitOpen 10.0.0.12:22 10.0.0.13:22
   Match all
   ```

   `PermitOpen` also limits forwards people open on the gateway with `ssh -L`. The gateway's drawer lists its machines under **Gateway for**, and **What the machine needs** gives their addresses.

3. **Add each machine behind it**, at its address in the gateway's network (a private address, or a name the gateway resolves):

   ```bash
   docker exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-gw -note "orders database"
   ```

   You will see `added db-1 at 10.0.0.12:22 through the gateway edge-gw as beacon; its host key is …` and its setup. Set it up as any machine, by hand or with **Set it up for me** ([Add a machine](#add-a-machine)). In the console, **Gateway** is under **At an address**; REST and MCP take `gateway`.

From then on it works like any machine, and **Machines**, the terminal and `machine list` show it `via edge-gw`.

- **Access is the machine's.** Reaching db-1 takes access to db-1 alone. The gateway hop uses Beacon's own five-minute certificate for the gateway's default account, never the person's or agent's, good for port forwarding only. Its key ID in the gateway's sshd log names the machine and whom it is for (`beacon 20261203-101500-3fa2c1 to db-1 (10.0.0.12:22) for alice via console`).
- **The record is the machine's.** Sessions on db-1 name the gateway (`gateway`), and nothing is recorded on the gateway: what passes is db-1's SSH, encrypted from Beacon to db-1.
- **The route is a setting**: `beacon machine set db-1 -gateway edge-gw2` (`-` for none), **Gateway** in **Edit**, or `gateway` in the API. It takes what changing the machine takes (an owner for a critical gateway), is versioned (an earlier version restores it) and audited, and what was open on the old route closes. The pinned host key stays, so a wrong route fails at the handshake.
- **One record still.** No two machines share an address behind a gateway, or a host key anywhere, so the gateway's own sshd at `127.0.0.1:22` is refused. A gateway on Beacon's own host is named only with `beacon machine` on the host.
- **In use, it stays.** Removing a gateway others use is refused (`machine.gateway_in_use`).
- **A connection each.** Each connection to db-1 has its own connection to the gateway, closed with it; an agent's one `ssh` connection carries all its sessions and forwards.
- **Source addresses** (`ssh.source_addresses`) go on the gateway's certificates, not db-1's ([The SSH channel](../reference/config.md#the-ssh-channel)).

When something fails, the error and **Check SSH** name the hop:

| Check SSH | The error says | What to look at |
| --- | --- | --- |
| `gateway_unreachable` | `the gateway edge-gw is unreachable` | The gateway's address, firewall and sshd, or its connector |
| `gateway_host_key_mismatch` | `the gateway edge-gw did not show the host key pinned for it` | The gateway's fingerprint, before you pin it again |
| `gateway_refused` | `the gateway edge-gw did not accept Beacon's certificate for beacon` | The gateway's account and its `TrustedUserCAKeys` |
| `gateway_forward_failed` | `the gateway edge-gw could not reach 10.0.0.12:22` | `AllowTcpForwarding` and `PermitOpen` on the gateway, and the address in its network |
| `host_key_mismatch`, `authentication_incomplete` | `db-1 (through the gateway edge-gw) …` | db-1 itself, as for any machine |

## Telnet devices {#telnet-devices}

Switches, routers and older appliances often speak only Telnet. Add one with protocol `telnet` and give Beacon its login. People and agents then use its shell in the console's terminal, through `ssh` to the channel, and with `run_command` and jobs. Beacon signs in for them, so nobody holds the password, and every session is recorded.

**Telnet is not encrypted**, and a device has no host key. Anyone on the path can read what passes, the password included, and Beacon cannot tell the device from anything else at its address. Use it only on trusted networks, or through a gateway in the device's network.

1. **Add the device**, best behind a gateway in its network ([Machines behind a gateway](#machines-behind-a-gateway)):

   ```bash
   docker exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-gw -note "core switch"
   ```

   You will see `added the Telnet device core-sw1 at 10.0.0.2:23 through the gateway edge-gw; …`. The port is 23 by default. Beacon does not connect, pins no key and prints no setup; the gateway's sshd must let its default account forward to `10.0.0.2:23`. In the console, choose **Protocol: Telnet, for a network device** in **Add machine**; REST and MCP take `protocol: telnet`. Only re-adding with `-replace` changes the protocol, and forgets the kept login.

2. **Give Beacon its login.** In the device's drawer, **Device login** › **Set login** takes the user name and password for one of its accounts in Beacon (`beacon` by default). On the command line, pass the password on standard input or in a file, never as an argument:

   ```bash
   printf '%s\n' 'the-device-password' | docker exec -i beacon beacon machine login core-sw1 -username admin -password-file -
   ```

   - **Who**: only a person who may change the device (access to all machines; an owner for a critical device). Agents use the login but never hold it. REST: `PUT /api/v1/machines/{name}/accounts/{account}/login`.
   - **Kept sealed** under the master key and never shown again (the API says `login_set`). A field left out keeps what is kept; a device that asks for a password alone needs no user name.
   - **Forget login** (`beacon machine login NAME -clear`, or `DELETE`) removes it. Both are audited (`machine_login_set`, `machine_login_clear`) and told to the chat, never with the login.

3. **Check it.** **Check connection** (`POST /api/v1/machines/{name}/check`) connects, reads the first bytes and closes, sending nothing: `ready`, `telnet_silent` (nothing within 5 seconds), `telnet_closed`, `unreachable`, or a gateway's outcome. It cannot verify which device answered.

4. **Use it.** Open it in **Terminal**; an agent runs `ssh core-sw1` or `run_command` with `machine: core-sw1`. Beacon signs in, then hands over the prompt.

**How Beacon signs in.** It waits for the device to pause, then matches its last line against three regular expressions, which you can change with the login (**Device prompts**; `-login-prompt`, `-password-prompt`, `-shell-prompt`; `login_prompt`, `password_prompt`, `shell_prompt`):

- the login prompt (`(?i)(login|username|user name)\s*:\s*$`): it types the user name;
- the password prompt (`(?i)password\s*:\s*$`): it types the password;
- the shell prompt (`[>#$%]\s*$`): it is signed in.

What you type meanwhile waits. When Beacon cannot sign in, `machine.telnet_sign_in` says why: the device did not ask for a login, refused it, or showed no shell prompt within 20 seconds; or it asks for one and Beacon keeps none. Without a kept login, people type it themselves, and agents reach only devices that ask for none.

How it holds together:

- **Access is as for any machine.** A rule that gives the device gives its shell, `run_command` and jobs. Its accounts hold logins, not users on the device, and let rules that name accounts select it.
- **A shell, no files.** A command over `ssh`, `scp`, `sftp`, forwards, the file tools, the file manager, sending a file and **Set it up for me** are refused with `machine.telnet`.
- **Commands at its prompt.** `run_command` (and `POST /api/v1/machines/{name}/run`) types each line, waits for the prompt and returns the output without echo or prompt, answering pagers (`--More--`) with a space. Turn paging off where you can (`terminal length 0` first). There is no exit status: `exit_code` is null, and a job's run is `done`. A line without a prompt before the timeout ends the run (`timed_out`). `cwd` and `stdin` are refused.
- **Recorded as an SSH session is**: asciicast v3, live watching, sharing, ending, the pause switch. The recording shows `signed in by Beacon as admin` and where Beacon typed the password, without it. The record says `protocol: telnet` and `signed_in_as`; the audit log `telnet_shell` or `telnet_exec`. Each line entered is a command record, with its output and no exit status.
- **The kept password never shows.** It goes to the device alone. If the device prints it back, Beacon replaces it with `********` before anything sees or records it.
- **Passwords people type are not recorded.** Without a kept login, the recording says only `beacon: NAME typed at a password prompt; not recorded`. Beacon takes a line as a password after a password prompt (`Password:`, `PIN:`, `Enable secret:`, their Chinese words…), straight after a login prompt (a name and password pasted together), or when the device hides the echo.
- **The terminal** is `xterm-256color`, with its window size; `run_command` uses 500 by 200 so that devices wrap and page little. Beacon echoes for a device that does not, except passwords.

**The limits.** Beacon reads prompts, not minds:

- A password typed before its prompt appears (except straight after the login name), or at a prompt that names no password on a device that does not hide it, is recorded.
- A fake password prompt (one ending in `Password:`) hides the lines typed at it, though not what the device prints back. A hidden line ends at Enter, and is no longer hidden after 1 KiB.
- A kept password under four characters is not masked, and output ending like a prompt can cut a command short.

Use a gateway, and change a device password that may have been recorded or crossed an untrusted network.

A device is reached at its address or through a gateway (which may be behind NAT); it runs no connector and is nobody's gateway. One whose name resolves to Beacon's own host is refused unless added with `beacon machine` there. Its login lives with the device, not in the vault, governed by the access rules, and nobody reads it back.

## Check it

1. **Ask the agent to run one command:**

   ```
   ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname
   ```

2. **Read the session back.** Open **Sessions** in the console (`/workspace/sessions`), or ask for `list_sessions`. The session has a recording and shows `person / agent` as the actor. With an alert chat, it also gets a replay link.

When the channel refuses, it says why: [The agent cannot reach a machine](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine) lists every message. The audit log records refusals as `ssh_refused`, once a minute per identity, machine and reason.

## Next

- [Put an agent on call](on-call.md): the evidence that sends the agent to the machine, and the loop around it.
- [Review what agents did](console.md): the sessions, the transcripts and the replay.
- [Stop an agent, pause everything](stop.md): the brakes, and what each closes.
