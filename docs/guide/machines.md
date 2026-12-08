# Give agents a machine

By the end of this page an agent reaches a server through Beacon's SSH channel. It never holds a key or a password for the machine. How a connection goes:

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

Beacon makes the channel's own host key and the certificate authority that signs the certificates on its first start, and keeps them encrypted in its database with its other secrets. `beacon serve` opens the channel on `-ssh-listen` (`:17002` in the reference deployment); `-ssh-listen off` leaves it closed.

1. **Say where it is reached.** In **Settings › SSH channel** (or `PATCH /api/v1/settings/ssh`), set the public address people and agents connect to, such as `ssh.example.com:17002`, how long sessions are kept (180 days unless you say otherwise), and, when Beacon's addresses are fixed, the source addresses certificates are limited to ([System settings](../reference/config.md#the-ssh-channel)).
2. **Publish the port and check it.** The channel is plain SSH on its own port, so publish it directly, not through the HTTP proxy. `beacon ssh status` then says:

   ```
   agents reach machines; the channel's host key is ssh-ed25519 AAAA…
   ```

The CA's private key lets whoever holds it into every machine that trusts it. It never leaves the database, sealed under `<data-dir>/master.key`: whoever has both has the CA, so back them up and keep them as you keep the machines' own keys ([Backup and restore](../self-hosting/backup.md)). Set the source addresses when Beacon's addresses are fixed. What the channel guarantees, and what it does not, is in the [security model](../self-hosting/security.md).

## Add a machine {#add-a-machine}

1. **On the centre**, name the machine and its address. Beacon connects to port 22 (or `HOST:PORT`) once for each kind of host key (Ed25519, ECDSA, RSA), pins the machine's Ed25519 key when it has one, keeps the others on record and prints what the machine needs:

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

   The `Match User` block trusts Beacon's certificate authority for that one account. Certificates for any other account, `root` included, are refused by the machine itself, whatever Beacon signs. A machine added with `-user` names that account here instead; after the account is changed in Beacon, run this line again with the new one.

   **Or let Beacon do it.** In the console, the machine's drawer has **Set it up for me** under **What the machine needs**, for someone who may change the machine (a person; an owner for a core machine). Give a login on the machine that may act as root, once: `root`, or an account that may use sudo, with its password or a private key (and the sudo password when sudo asks for another). Beacon signs in with it, checks that the machine shows the host key Beacon pinned (it sends nothing otherwise), runs these lines as root (reloading `ssh` or `sshd`, whichever the machine has), then checks machine SSH. Beacon keeps nothing of the login: it is in no log, audit entry or chat message, and the audit records only who set the machine up and as which account (`POST /api/v1/machines/{name}/setup`; `machine.setup_failed` says what the machine said). As JumpServer pushes accounts, but with a login you give for the occasion rather than one Beacon keeps.

3. **Give the account only the rights its work needs.** What the account may do is the real boundary. For example, in `/etc/sudoers.d/beacon`:

   ```
   beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart relay, /usr/bin/journalctl
   ```

Check that `sshd_config` includes `/etc/ssh/sshd_config.d/*.conf`. Run `sshd -t` before reloading. The service is `ssh` on Debian and Ubuntu and `sshd` on distributions such as RHEL.

The lines are for Linux. On a Mac, turn on **Remote Login** under **System Settings › General › Sharing**, write the first two lines as they are, make the account with **Users & Groups** (or `sysadminctl -addUser`) instead of `useradd`, and restart sshd with `launchctl kickstart -k system/com.openssh.sshd` instead of `systemctl`.

If the machine's OpenSSH supports `PerSourcePenaltyExemptList` (introduced in 9.8), add `PerSourcePenaltyExemptList 203.0.113.7` at the top of `beacon.conf`, before the `Match` line, using the centre's source address. All connections from Beacon arrive from that address. Validate and reload sshd after the change.

Other options and commands:

- `-user` names another account than `beacon`. Only a person or `beacon` on the host adds a machine with another account or changes it later, and `root` only `beacon` on the host.
- `-critical` marks the machine as critical (shown as *core* in the console). Only an owner or `beacon` on the host marks a machine critical, or changes or removes a critical one. Rules and credentials reach it as any other machine ([Machine access](../reference/permissions.md#machine-access)).
- `machine list` shows every machine.
- `machine add … -replace` pins a new host key after a reinstall.
- `machine remove NAME` forgets a machine, and keeps its sessions on record. On the machine, remove `/etc/ssh/beacon_ca.pub` and the `Match User` block as well, so that nobody can add it again and reach it.

One machine has one record: Beacon refuses a machine at another machine's address or with any host key another machine is known by (`machine.alias`), whoever adds it. A machine is known by every host key it offered when it was added, whichever one is pinned; a machine added before Beacon asked for them all is known by its pinned key alone until it is added again with `-replace`. A machine cloned from another's image shares that machine's host keys until it gets its own (`rm /etc/ssh/ssh_host_*; ssh-keygen -A`, then reload sshd). A machine on Beacon's own host, at a loopback or link-local address or `localhost`, is added only with `beacon machine add` on the host. When Beacon starts, it logs any machine recorded twice before this was refused; remove the record that should not be there.

The console does the same for someone with `machines:write` and access to all machines, on **Machines**: a credential that names its machines adds, changes and removes none ([Changing machines](../reference/permissions.md#changing-machines)). **Add machine** takes the name, how Beacon reaches it (**At an address**, `host` or `host:port`, with a **Gateway** for a machine Beacon reaches through another, or **Behind NAT: it connects out**, with the key it connects out with), its accounts (`beacon` first unless you change it), **Machine groups**, labels, operating system, a note, and, for an owner, whether it is a core machine. The drawer then shows what the machine needs: the same lines the command prints. A machine's drawer shows them again, with `machines:write`, under **What the machine needs**. Its **Edit** changes the note, the gateway, the accounts, machine groups, labels and operating system, and, for an owner, the core flag. Pin a new host key, or change a connector's key, with `beacon machine add … -replace` and `beacon machine connector` on the host. **Remove** asks first and says what follows: the machine is forgotten, what is open on it closes, and its sessions stay on record.

A machine Beacon cannot reach is added the other way round, [Machines behind NAT](#machines-behind-nat), or through a machine in its network that Beacon does reach, [Machines behind a gateway](#machines-behind-a-gateway).

### Import machines from a file {#import-machines}

Many machines come in a CSV file, one a row, under a header row that names the columns: `name` and `address`, and `accounts`, `groups`, `labels` and `note` when you want them. Several accounts, groups or labels in a cell are separated by semicolons; an account may carry a note after a colon; a group is given by its ID, its path or a name no other group has; `connector` is the address of a machine behind NAT.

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

First every row is checked as adding the machine would check it, without reaching any machine: its name and address, its accounts, groups and labels, a name or address another machine has or another row repeats, and whether you may add it. Then the rows without problems are added, twenty at a time, each as `machine add` adds one: Beacon pins its host key (waiting at most 15 seconds for it), and the audit log records the machine and the import. Rows with problems are left out, and a machine that cannot be reached fails alone. Each machine added says what remains: the setup to run on it as root, printed once for the machines that need the same, or, behind NAT, its connector key and setup. The chat hears one line for the whole file. In the console, **Machines › … › Import machines from a CSV file** shows the rows with problems first and imports the others; REST takes the file at `POST /api/v1/machines/import` (`?commit=true` to add).

## Check machine SSH {#check-machine-ssh}

After configuring and reloading sshd, open the machine on **Machines** and choose **Check SSH** at the foot of its drawer (`POST /api/v1/machines/{name}/check`). You need `machines:ssh` (the On call role or above) and access to that machine; the button is there only when you have both. Beacon checks the registered route, verifies the pinned host key and tries its short-lived certificate without opening a shell or running a command. The drawer says in a sentence where the check stopped and what to look at, such as that the connector is offline or that certificate login did not complete, with the outcome's code (`connector_disconnected`, `host_key_mismatch`, `authentication_incomplete`, …) and the time beneath it. The audit log records the attempt as `machine_ssh_check`, with the account it signed in as. **Check SSH** checks the machine's default account (or the first you may use); under **Accounts** in the drawer, **Check** beside an account checks that one (`?account=deploy`), and **Check SSH as each** checks each account you may use, one after another (`?all=true`, the answer's `accounts` holding each one's check). Many at once: choose them in the table on **Machines** and **Check SSH** in the bar above it checks each one you may use, five at a time, as JumpServer tests the connectivity of the assets chosen.

Beacon also checks every machine this way on its own, every five minutes or so (`ssh.connectivity_check` in **Settings › SSH channel**: every 5 or 15 minutes, every hour, or never; from the instance that holds the channel, eight at a time, and not while access is paused), as its default account unless `ssh.connectivity_accounts` beside it says each of its accounts (`all`: a sign-in for each account in its sshd log at every check, so four accounts make four times the lines; the default keeps one), and keeps each account's last outcome and its time, as JumpServer's connectivity column does: the **Connectivity** column on **Machines** shows it (**Ready**, the code where it stopped, or **Not checked**), with its sentence and time on hover, and the filter beside the label narrows the list to the machines ready, failing or not checked, or to those where an account failed its last check, the default or another (**An account failing**); the drawer shows it until you check again. A **Check SSH** of yours updates it too. The column is the machine's default account's (its latest of any account until the default is checked); under **Accounts** in the drawer, each account shows its own, with a bar of its history: a mark for each run of checks with the same outcome, its times and count on hover, and since when it has been as it is (at most 50 runs, over 30 days). `GET /api/v1/machines` and MCP's `list_machines` give it as `connectivity` (`status`, `checked_at`, `account`), each account's as `accounts[].connectivity`, and filter by it (`connectivity=ok`, `failed` or `unchecked`, by the machine's own; `account_failed`, by any of its accounts'); `GET /api/v1/machines/{name}` adds each account's history as `accounts[].connectivity_history` (`status`, `from`, `to`, `checks`). Like **Check SSH**, Beacon's own check opens no session; it is not in the audit log, and the machine's sshd log names it, its certificate's key ID saying `for beacon via schedule`: a sign-in there each time, which is why it can be made less frequent or turned off. A machine added again starts unchecked.

**Machine SSH is ready** confirms the handshake from Beacon to the machine. Continue with the personal connection below to verify your workstation's key and reachability. If certificate login did not complete, check the machine account, `TrustedUserCAKeys`, and sshd's logs. For a host key mismatch, verify the machine's fingerprint before updating the pin. For a machine behind NAT, verify that its connector has registered the forward to the correct sshd port. For a machine behind a gateway, the check goes through the gateway first and says which hop stopped it: `gateway_unreachable`, `gateway_host_key_mismatch`, `gateway_refused` or `gateway_forward_failed` for the gateway and its way on, the usual outcomes for the machine itself ([Machines behind a gateway](#machines-behind-a-gateway)). On a Telnet device the button is **Check connection**, which only sees whether the device answers ([Telnet devices](#telnet-devices)).

The check signs in as the machine's default account. When a terminal, a command or a file operation as another account cannot start because the machine refuses Beacon's certificate for it, Beacon says so with `machine.auth_refused`: the account does not exist on the machine, or its sshd does not trust Beacon's certificate authority for it ([Add a machine](#add-a-machine)). `machine.unreachable` means Beacon could not connect at all; for a machine behind a gateway, its message says whether the gateway or the gateway's way on to the machine failed.

## Connect as yourself {#connect-as-yourself}

To work in the browser, choose **Open terminal** at the foot of the machine's drawer: it opens the **Terminal** page on that machine as the first account you may open a shell as, with no key of your own. For your own `ssh`, `scp` and `rsync`, follow the rest of this section; without a key, [connect with a token](#connect-with-a-token).

With the On call role or above, register a public key reserved for your account under **My account › SSH keys**, with **Add SSH key**. If you need a new key, create it on your workstation.

```bash
mkdir -p -m 700 ~/.ssh
ssh-keygen -t ed25519 -f ~/.ssh/beacon-personal
```

Register only the contents of `~/.ssh/beacon-personal.pub`. Keep the matching private key on your workstation. Beacon accepts each key fingerprint for one identity, so the agent needs a different key even on the same workstation.

Open `edge-1` on **Machines**. When the channel's public address is set (`ssh.public_address`, as the reference deployment does), its drawer shows **Your own ssh**, a `Host` block with **Copy**:

```
Host edge-1
  HostName ssh.example.com
  Port 17002
  User edge-1
  HostKeyAlias beacon
  SendEnv BEACON_RUN BEACON_REASON
```

Put it in `~/.ssh/beacon-personal.conf` and add the lines that select your key, with your private key's path:

```
  IdentityFile ~/.ssh/beacon-personal
  IdentitiesOnly yes
```

The block calls the channel's host key `beacon`, so `~/.ssh/known_hosts` needs one line for it: `beacon` followed by the key that `beacon ssh status` prints on the centre (`beacon ssh-ed25519 AAAA…`). `GET /api/v1/machines/edge-1` returns the same line as `known_hosts`. Then run `ssh -F ~/.ssh/beacon-personal.conf edge-1 hostname`. The dedicated configuration selects your key, so the connection is under your personal account.

Open **Sessions**, find the command on `edge-1` and open its page to replay it. The actor is your username. An agent's sessions show `person / agent`. Remove a personal key under **My account › SSH keys** to close its active connections and stop it from signing in again.

## Connect with a token {#connect-with-a-token}

Without a key of your own, or with a client that has none (a file manager such as FileZilla or WinSCP, a database tool's SSH tunnel), make a **connection token**: a password for one machine as one account, for your own `ssh`, `sftp`, `scp`, `rsync` or any SSH client, as JumpServer has.

1. **Make it.** Open the machine on **Machines** and choose **Connect with your own client** at the foot of its drawer; on **Terminal**, the same item in the toolbar's **…** menu is for the tab's machine. It takes the On call role or above and an access rule that lets you use the machine. Choose the account, how long the token lasts (15 minutes, an hour, 8 hours or 24 hours) and how many times it signs in (once, up to 10 or up to 100), then **Make connection token**. Beacon asks for your password again when you have not signed in recently.
2. **Copy it.** The console shows, once, the user name (`deploy@edge-1`), the password (`lbc_…`) and the lines to copy:

   ```bash
   ssh -p 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   sftp -P 17002 -o PubkeyAuthentication=no deploy@edge-1@ssh.example.com
   scp -P 17002 -o PubkeyAuthentication=no FILE deploy@edge-1@ssh.example.com:/tmp/
   ssh -p 17002 -o PubkeyAuthentication=no -N -L 5433:127.0.0.1:5432 deploy@edge-1@ssh.example.com
   ```

   `-o PubkeyAuthentication=no` keeps the client from offering your keys first. The lines need the channel's public address (**Settings › SSH channel**); without it, the console gives the user name and the password alone. A client with a form takes the host, the port, the user name and the password.
3. **Sign in.** Paste the password when the client asks for it (OpenSSH asks `Connection token:`). The first time, the client asks whether to trust the channel: the console shows its host key's fingerprint, and the `known_hosts` line (`[ssh.example.com]:17002 ssh-ed25519 AAAA…`) to add instead.

How it holds together:

- **One user name.** The token signs in, by password or keyboard-interactive sign-in, as the user name it was made for, `ACCOUNT@MACHINE`, and nothing else: not the machine's name alone, not another account, not the menu.
- **Your own session.** The connection is yours, as with your key: the access rules are checked when it signs in and while it is open, and a change that no longer gives you the machine as that account closes it. Every session is recorded under your name, and its record names the token (`connect:ID`).
- **A few sign-ins, a short life.** The first sign-in must come within five minutes, or the token lapses. Then it signs in as many times as you chose: more than once, because clients open more than one connection (`sftp` beside `ssh`, a file manager's parallel transfers, a database tool reconnecting its tunnel). It lasts what you chose, from 5 minutes to 24 hours (an hour unless you say otherwise), and when it ends, what it opened closes. Its life and its count bound what a copied token can do.
- **Listed and revoked.** **Connect with your own client** lists your tokens for the machine, and **My account › Sessions** lists them all under **Connection tokens**, apart from your sign-ins: the machine and account each signs in to, when it was made, its sign-ins so far of those it allows, the latest, and when it ends. **Revoke** ends one, and closes what it opened at once. Signing out everywhere else, a new password, and a disabled account end them too.
- **Only its hash.** Beacon keeps only the password's SHA-256, and shows the password once.
- **A wrong token learns nothing.** A wrong or ended token, or a right one for another user name, gets the answer a wrong key gets. Each counts against the address as a failed sign-in does: 20 in 10 minutes turn the address away for the rest of those 10 minutes, a right token included. The sign-in log has every attempt, with **Connection token** as the method, a refusal under the token's owner when the password was one of their tokens.
- **On record.** Making, using and revoking a token are in the audit log (`connection_token_create`; `connection_token_use`, with the address and which sign-in it was; `connection_token_revoke`) and on the machine's [timeline](reconstruct.md). The chat hears when one is made or revoked.
- **People only.** Agents and tokens have keys and certificates: asking for a connection token, they get `auth.person_required`.

REST: `POST /api/v1/connection-tokens` with `machine`, `account`, `minutes` and `uses`; `GET` lists yours; `DELETE /api/v1/connection-tokens/{id}` revokes one ([REST API](../reference/api.md#machines-and-sessions)).

## Give an agent access {#give-an-agent-access}

An interactive agent signed in with OAuth can run `run_command` without registering an SSH key. To use its own OpenSSH client, follow [Connect with your own ssh, scp and rsync](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync) to register a dedicated agent key.

A headless agent is made with its key:

```bash
docker exec beacon beacon agent add claude-oncall -owner alice -preset oncall \
  -machines edge-1,edge-2 -ssh-key "ssh-ed25519 AAAA… agent@workstation"
```

`-machines` gives the agent its own machine access, a rule of its own: the machines it names, or `all`: every machine, including machines added later. Without it, the agent reaches none. A machine named may have an end (`edge-1@72h`, `edge-1@2026-12-31`). `beacon agent machines NAME …` changes it later. The same credentials work for the MCP tools and the REST API. A token of its own keeps its keys and machines on the token (`token ssh-key`, `token machines`). [Machine access](../reference/permissions.md#machine-access) has the rules; [access rules](#access-rules) give it more, by group or label, or as some accounts.

## Let the agent connect

Either way, with the same credentials:

- **Its own ssh.** `list_machines` returns an `ssh_config` block and a `known_hosts` line. They are for the agent's own `ssh`, `scp`, `sftp` and `rsync`, with `ssh -L` port forwarding. How to put them in place is in [Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync).
- **Beacon's tools.** `run_command`, `read_file`, `write_file` and `edit_file` take the names and behaviour of an agent's own tools. `list_machines` lists the machines and the accounts the agent may use on each. Every parameter is in [MCP tools](../reference/mcp.md). Each tool call is a session of its own, recorded like any other.

Beacon keeps a session record for commands, shells, transfers, forwarded ports and each tool call. Capture depends on the session type.

- **The recording** captures terminal activity when supported, input and output as they passed. An available asciicast v3 file under `data_dir/recordings/` replays on the session's page.
- **The transcript** keeps a command's input and output, a tool's, or the individual commands and exit statuses from a shell with usable command integration.
- **SFTP and port forwards** keep connection metadata. The console shows recording and transcript capture status independently, including incomplete captures and storage failures.
- **The alert chat** hears one line per agent and machine, with a **Replay** link that uses the reader’s Beacon account.

Sessions are kept for `ssh.keep` (180 days), then deleted.

A session's recording holds at most 16 MiB of input and output, counted as the bytes that passed. Binary data takes more room in the file, since the recording escapes it, but at most six times as much. Nothing passes unrecorded: when the next input or output would not fit, Beacon closes the session and tells the agent why on stderr. The recording ends with a marker, and the session is marked as stopped at the limit. A tool call stopped this way returns `ssh.recording_limit`.

The limit covers everything a session carries as a command: `rsync`, `scp -O`, `tar` over `ssh` and `git push` included. Copy larger files with `scp` or `sftp`. They use SFTP, whose sessions keep metadata rather than the bytes, so the limit does not apply. Keep long output short with `head`, `tail` or `grep`.

A recording that cannot be written also closes its session, at once. The agent is told why on stderr, and the session is marked as stopped because its recording failed (`recording_failed`). A tool call stopped this way returns `ssh.evidence_unavailable`. A session never goes on without its recording.

A shell's commands and exit statuses are split by the shell-integration marks in its output. Any program the shell runs can print such marks, so the list is a guide, labelled as such (`commands_advisory`). The recording keeps what was typed and the output as the machine sent it, marks included.

A session without a terminal, such as a tool call or `ssh host command`, sends lines ending in a bare `\n`. The replay shows them as a terminal would, with `\r\n`. The file and the transcript keep what was sent.

## Accounts, groups and access rules {#access-rules}

A machine can accept Beacon's certificates for several **accounts**, each with a note on what it may do there (`deploy`: deploys the site; `beacon`: read only). The first is its default. `beacon machine add … -accounts deploy:deploys` adds them, `beacon machine set NAME -accounts …` changes them, and the setup Beacon prints trusts its certificate authority for those accounts alone. A machine also carries **labels** (`env=prod`) and sits in **machine groups**, a tree (`Production / Databases`); a machine may sit in several.

Many machines at once, as JumpServer's asset list has it: choose them in the table on **Machines**, and the bar above it puts them in a group or takes them out of one (**Machine groups**), gives them a label or takes one away (**Labels**), gives them an account with its note or takes one away (**Accounts**; a machine that has the account keeps it as it is, and one keeps at least one account), sets or clears their note (**Note**), removes them (**Remove**, after a confirmation that says how many), or opens a terminal tab on each you may use (**Open in the terminal**). A change is one call for them all (`POST /api/v1/machines/bulk`, or `save_machine` with `machines` and `remove_machine` with `names` over MCP), and each machine is checked and recorded as its own: a new version of its settings with its audit entry, a core machine changed only by an owner, accounts only by a person, one changed by someone else meanwhile left for you to look at again. An account added this way must still exist on each machine, its sshd trusting Beacon's certificate authority for it: **What the machine needs** on its page says how. A toast says how many changed and which were not, and why; the alert chat hears of the change once.

**Access rules** say who may use which machines, as which accounts. A rule names people, groups of people, everyone, agents or tokens, selects machines by name, by group, by label or all of them, core machines included, may name the accounts, and may be limited in time (`-from`, `-until`) or switched off. Its subjects use what it selects in every way Beacon offers: a shell, commands (`ssh host command`, `run_command`, jobs), files (SFTP, `scp`, `rsync`, the file tools and the file manager), forwarded ports, and `kubectl` on the [Kubernetes clusters](kubernetes.md) it selects. What a subject reaches is the sum of its rules. [Access rules](../reference/permissions.md#access-rules) has the details.

```bash
docker exec beacon beacon machine group add Production
docker exec beacon beacon machine group put production edge-1 edge-2
docker exec beacon beacon access add -name "Ops deploy" -subjects group:ops,agent:claude-oncall \
  -machines group:production -accounts deploy
docker exec beacon beacon access reach agent:claude-oncall
```

An agent reaches only what its own rules and its owner's both allow. `beacon machine who edge-1` lists who reaches a machine; a machine's drawer in the console shows the same under **Who can reach it**. The other way round, `beacon access reach` and **What someone reaches** on **Access rules** list what a person, an agent or a token reaches, machine by machine, as which accounts and through which of its rules (`GET /api/v1/access?subject=user:bob`); without `machines:write`, **What I reach** lists your own. A machine behind a gateway is reached with access to it alone: rules need not give anyone the gateway ([Machines behind a gateway](#machines-behind-a-gateway)).

Sign in as an account with `ssh -l deploy@edge-1 -p 17002 beacon.example.com`, or `ssh -p 17002 deploy@edge-1@beacon.example.com`; the machine's name alone signs in as the default account the rules allow. Signing in with your own name instead of a machine's, `ssh -p 17002 alice@beacon.example.com`, opens a **menu** of the machines you may open a shell on: type to search, move with the arrow keys or type a number, press Enter, and choose the account when the rules allow several. The shell is a session like any other; when it ends, the menu is back. `q`, with nothing typed, or Ctrl-D leaves it, as the line at its foot says. Without a terminal (`ssh -p 17002 alice@beacon.example.com list`) it prints the machines and how to reach each.

### Account templates {#account-templates}

An **account template**, as JumpServer's, describes a machine account once: its name (`deploy`, `ops`) and a note on what it may do there. It keeps no password or key, since machines trust Beacon's certificate authority. On **Account templates**, **Add to machines** gives its account, with its note, to the machines you choose, to a group's (with the groups under it) or to those with a label, in one go: each machine is checked and recorded as the change of many machines above is (`POST /api/v1/account-templates/{name}/apply`, or `save_machine` with `machines` and `template` over MCP), and one that has the account already keeps it as it is. The account must still exist on each machine, its sshd trusting Beacon's certificate authority for it (**What the machine needs**). A template lists the machines with its account. Changing its note changes no machine, and removing it removes no account: its machines keep theirs, and **Accounts** over the machines chosen on **Machines** takes an account away.

### Discover accounts {#discover-accounts}

**Discover accounts**, under **Accounts** on a machine's page, lists the users that exist on the machine, as JumpServer's account discovery does. Beacon reads them through its own channel as the default account you may use, with `getent passwd || dscacheutil -q user || cat /etc/passwd` (macOS keeps its people in its directory rather than in `/etc/passwd`), after reading `UID_MIN` from `/etc/login.defs` where a Linux machine has one, in the same command: a session on record like any command, with its command record, its replay and its line in the alert chat. It changes nothing on the machine. Each user comes with its UID, shell and home; those that look like the system's own (a UID under the first the machine gives to people, its `UID_MIN` or else 1000, or 500 on macOS, root aside; `nobody`; a shell such as `nologin` or `false`) are left out until **Show system users**, and those that are the machine's accounts already are marked. `root` cannot be ticked: only `beacon machine` on the host may add root, and the list says so. A person who may change the machine ticks the ones to use and **Add the accounts chosen**: one change of the machine, recorded and audited as any change of its accounts is (`machine_update`, the accounts before and after) and echoed to the chat. An account added needs no password: Beacon signs in with its certificates, and the machine's own sshd decides whom it lets in, so its setup must trust Beacon's certificate authority for the new account (**What the machine needs**).

Through the API it is `GET /api/v1/machines/{name}/users` (`machines:ssh`, and access to the machine), and over MCP `list_machines` with `users` and the machine's name; the accounts are then added with `POST /api/v1/machines/bulk` and `add_accounts`, by a person. A Telnet device has none to read (`machine.telnet`).

## Sessions, commands and transfers {#sessions}

Every session can be watched while it runs (the console streams its output, or `GET /api/v1/sessions/{id}/live`) and ended by a person with `machines:write` who may see it, with a reason (`beacon ssh terminate SESSION -reason TEXT`): its record, the audit log and the chat say who and why. A shell's commands are listed with where each starts in the recording, so the replay seeks to them.

A session with a terminal (a shell, in the console or your own `ssh`, or a command run with `ssh -t`) can also be **shared** while it runs, as JumpServer shares one: someone else joins it from their browser to watch it, or to watch and type in it. Its own person shares it with **Share** in the terminal's toolbar; a person with `machines:write` who may see it shares it from its live view. Share it with one person (their user name), or make a link that anyone signed in to Beacon may open; choose **Watch** or **Watch and type**, and how long it lasts, from 10 minutes to 24 hours. A share never outlives its session. Beacon shows a link only once and keeps only its SHA-256. A person finds the sessions shared with them under **Shared with me** on **Sessions**, and **Join** opens the terminal at its current screen. Only people signed in to the console join; agents and tokens never do. REST: `POST /api/v1/sessions/{id}/shares` with `person` or `link`, `mode` (`watch` or `type`) and `minutes`.

A share never gives anyone more than their own access. To join, a person must be able to see the session themselves, as they would to watch it. To type, their own access rules must also let them use that machine as the session's account; otherwise they only watch, and their page says why. Their access is checked when they join, and their place closes as soon as that access ends. What they type reaches the machine as the session's own input does. Everyone in the session sees a line when someone joins or leaves: its own person in their terminal, participants and watchers in theirs. The toolbar's list says who is in the session and what each may do, with **Remove** (they cannot come back through any of its shares) and **End share** (whoever joined through it leaves). Ending the session ends every place in it.

The record names who did what. The recording has a marker for each join and leave, and `beacon: input from NAME` before input whenever the typist changes. A command someone else entered names them in the transcript (`by`) and in its command record. The session's record lists who joined, with their mode and when they joined and left. The audit log has `ssh_share`, `ssh_share_join`, `ssh_share_leave`, `ssh_share_remove` and `ssh_share_end`, and the chat hears of shares, joins, departures and removals.

Every command run on a machine is a **command record**: time, who (a person, or the person's agent), machine, account, command and exit status, searchable across sessions. So is every SQL statement sent in the clear to a database through a forwarded port, with its database ([Reach a database](#databases)). In a shell with the integration Beacon starts bash 4.4 or later with, the record is the command the shell reports. In a shell without it (an older bash, such as the 4.2 of RHEL 7, or a shell started some other way) and on a Telnet device, each line entered is a record, as typed: the channel sees keys, not the line the shell will run, so a line made with tab completion, history or aliases is recorded as the keys made it. Every file moved is a **file transfer**: SFTP operation by operation, `scp` and `rsync` copies, and the file tools, with direction, path, size and result (`denied` when Beacon refused it). Both are kept as long as sessions are.

A file written through the tools (`write_file`, `edit_file`, the console's file manager) or uploaded over SFTP or `scp` keeps, on its transfer, the SHA-256 of what it was and what it became, when Beacon can know them, and for a text file of at most 256 KiB a unified diff, sealed beside the session's recording. A file whose name says it holds secrets (`.env`, `id_rsa` and the other SSH private keys, `*.key`, `*.pem` and the like) keeps its hashes only ([What a file became](reconstruct.md#files)). Each command's output is readable on its own, from the transcript or the recording ([A command's output](reconstruct.md#output)).

**Export CSV** on **Sessions**, **Command records** and **File transfers** downloads what the filters select, the newest first, up to 10,000 rows; when more match, the console says the export stopped there, so narrow the filters to get the rest. Scripts get the same file from the list's own endpoint with `format=csv`. A cell that a spreadsheet would run as a formula (one starting with `=`, `+`, `-` or `@`) starts with a single quote.

A **job** runs one command on several machines, or every machine of a group, ten at a time, each a recorded session: the console's batch commands, or `run_command` with `machines`; with `background` it answers at once, and `get_job` returns each machine's output so far or stops it. In the console, a finished job's **Run again** fills **Run a command** in as it ran, the same command on the same machines, to change or run as it was.

### Send a file to many machines {#send-a-file}

**Jobs › Send a file to machines** uploads a file once (at most 64 MiB), and Beacon writes it over SFTP to the same path on each machine chosen, or every machine of a group, ten at a time: a path ending in `/` is a directory, where the file keeps its name, and directories that are missing are made. Each machine is checked against the access rules, as the account chosen (each machine's default the rules allow when none); one the sender may not use is refused alone. Each write is an SFTP session with its file transfer on record, and the whole is a job of its own: each machine's result, the file's size and SHA-256, and the path. REST: `POST /api/v1/jobs/files?path=/etc/app/&machines=web-1,web-2` with the file as the body.

### Scheduled jobs {#scheduled-jobs}

A person can run a job on a schedule: every so many minutes, or when a cron expression says (five fields, in a time zone: `30 3 * * *` with `Asia/Shanghai` is every day at 03:30 there). **Jobs › Scheduled jobs** adds one, switches it off or on, runs it at once and lists its latest runs; each run is a normal job with a link from its schedule. A scheduled job always runs as the person who made it, and only as far as they still reach its machines: saving it checks that they may run the command there now, and each run checks again, machine by machine. A run whose maker may no longer run jobs (their account disabled, their role lowered) is refused, and the refusal is in its history, the audit log and the chat. A run that comes due while the one before still goes is skipped; runs missed while Beacon was stopped are not made up. Only its maker changes what a schedule runs; a person with `machines:write` sees every schedule and may switch any off or remove it. Agents schedule their own work and use `run_command`; REST has `/api/v1/job-schedules`.

### Name the agent run {#run}

An agent's own `ssh`, `scp`, `sftp` or `rsync` can say which agent run its work is for, and why, so that the record ties its sessions, commands and file transfers to that run:

```bash
ssh -o SetEnv=BEACON_RUN=0cdfbada62dd/9f3c -o SetEnv="BEACON_REASON=restart the stuck relay" web-1 'systemctl restart relay'
```

`BEACON_RUN` is `ALERT/DELIVERY`, as the hook that woke the agent gives them (`beacon-oncall` sets it in the agent program's environment), or one id of the agent's own: letters, digits, `-`, `_` and `.`. `BEACON_REASON` is one line, kept as given, cleaned as text from outside Beacon and cut at 500 characters. With the variables set in the agent's environment, the `SendEnv` line in the `ssh_config` block Beacon gives sends them on every connection; with a configuration of its own, add `-o SendEnv="BEACON_RUN BEACON_REASON"`. Each session channel sends them before its shell, command or subsystem starts; a forwarded port takes those its connection's sessions gave last. They stay on the channel: the machine never sees them. A malformed run is not recorded, and `ssh` prints why. [Reconstruct what happened](reconstruct.md) reads a run back.

## Run Ansible through Beacon {#ansible}

Ansible works over SSH, so people and agents run their own `ansible` and `ansible-playbook` through the channel, signed in with their own key, as with `ssh`. Beacon keeps and runs no playbooks of its own. It gives the inventory, reaches the machines and records every task.

1. **Get the inventory.** `GET /api/v1/machines?format=ansible` lists the machines you may open a session on, as an inventory Ansible reads as it is (YAML):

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

   - Every machine is reached at the channel's public address (**Settings › SSH channel**; without it the answer is `ssh.no_public_address`). `ansible_user` is the machine's name, which signs in as the default account your access rules allow. With `account=deploy`, the inventory lists the machines you may use as `deploy` and signs in as `deploy@web-1`.
   - Groups are the machine groups, nested as they are (by ID, `-` written as `_`), and the labels (`label_KEY_VALUE`). `beacon_accounts` are the accounts you may use on each machine; `beacon_critical` marks a core one.
   - The machine list's filters apply: `group`, `label`, `state` and `q`, so `?format=ansible&group=production` gives one group.
   - `ansible_remote_tmp` keeps Ansible's temporary files in the account's own home. Without it, Ansible looks for the home of `ansible_user`, which names the machine rather than an account on it, and leaves a directory called `~web-1` in the home.
   - Telnet devices are left out: Ansible's modules need files and Python.
   - Over MCP, `list_machines` with `ansible: true` answers the same inventory as `ansible_inventory`, for the machines it lists.

2. **Trust the channel's host key** once, as for your own `ssh`. Add the line the inventory's comment gives, `beacon ssh-ed25519 AAAA…` (`beacon ssh status` prints the key on the centre), to `~/.ssh/known_hosts`. `HostKeyAlias=beacon` makes every machine use it.

3. **Set up `ansible.cfg`**, with your own key, and pipelining on:

   ```ini
   [defaults]
   inventory = beacon.yml
   private_key_file = ~/.ssh/beacon-agent

   [ssh_connection]
   pipelining = True
   ```

   With pipelining, Ansible sends each module on the command's standard input. A task is then usually one session, rather than four or five without it, and the module with its arguments is kept in the session's transcript as its `stdin`. Leave Ansible's own `ControlMaster` and `ControlPersist` as they are: each machine then has one connection to the channel, carrying all its sessions.

4. **Run it**, naming the run:

   ```bash
   BEACON_RUN=deploy-20261206 BEACON_REASON="roll out the new motd" ansible-playbook site.yml
   ```

What the record shows:

- **Each command Ansible runs is a session** of kind `exec` and a command record with its exit status: the `python3` that runs a module, and, without pipelining, the `mkdir`, `chmod` and `rm` of its temporary directory.
- **Each file Ansible copies is an SFTP session** with a file transfer: the module itself without pipelining (`AnsiballZ_copy.py`), and the files `copy` and `template` send, which keep their hashes and, for text, a diff ([What a file became](reconstruct.md#files)).
- **The run.** The inventory's `SendEnv` sends `BEACON_RUN` and `BEACON_REASON` from `ansible-playbook`'s environment with every session ([Name the agent run](#run)); `-o SetEnv=BEACON_RUN=…` in `ansible_ssh_extra_args` does the same. On the timeline, `run=deploy-20261206` lists the play's sessions, commands and files in order ([Reconstruct what happened](reconstruct.md#run)).
- **The brakes apply as for any `ssh`.** A machine the rules no longer give, a paused channel or an ended session fails its task as unreachable.

Ansible's `become` runs `sudo` on the machine like any other command: what the account may do with it is the machine's `sudoers` to say.

## Reach a database {#databases}

To use a PostgreSQL, MySQL, SQL Server, MongoDB or Redis database without holding its password, and to have every statement or command recorded with its outcome even when the server requires TLS, let Beacon keep its login and sign in for you: [Databases](databases.md). This section is the other way, for any database: a forward through a machine to its port, with the client holding the login.

A database is reached through the machine that can reach it, with a forwarded port, which takes access to that machine for the person or agent. For a PostgreSQL server on `db-1`:

```bash
ssh -p 17002 -N -L 5433:127.0.0.1:5432 db-1@beacon.example.com
psql "host=127.0.0.1 port=5433 user=app dbname=appdb sslmode=disable"   # or point DBeaver, DataGrip or any client at 127.0.0.1:5433
```

The forward is a session: who opened it, from which machine, to which address and port, when, how long and how many bytes, on the session's page and in the audit log; pausing, ending the session or a change of the rules closes it at once.

**SQL statements.** As Beacon relays a forward to a database's port, it reads the PostgreSQL or MySQL protocol (MariaDB's too) on the way and records each statement the client sends. Each is a command record of kind `sql`: who, the machine, the forward's session, the database and the database user as the client gave them, the time and the statement's text. They are on the forward's session page and under **Command records** (**SQL statements**, or `GET /api/v1/commands?kind=sql`), searched and exported as CSV like any command; a session's page lists its latest 1,000. The forward's own record says which protocol it was read as, the user and the database it signed in to, and how many statements were recorded. Beacon reads a copy of what passes: it never holds the connection up or changes a byte of it.

Which ports are read:

- The ports the machine declares as databases, each a port and `postgres` or `mysql`, on whatever host the forward goes to: **Database ports** in the machine's **Edit**, `databases` in `PATCH /api/v1/machines/{name}` and `save_machine`, or `beacon machine set db-1 -databases 5432=postgres,6432=postgres`.
- While a machine declares none, a forward to port 5432 is read as PostgreSQL and one to 3306 as MySQL.
- A forward to any other port is relayed and not read.

What is recorded, and what is not:

- A simple query, and the statement of a prepared statement (PostgreSQL's extended protocol, which most drivers use, and MySQL's `COM_STMT_PREPARE`), as sent. A prepared statement is recorded once, when it is prepared, and marked as such; the times it runs are not recorded again.
- Never the password or anything else of signing in. Never the values bound to a prepared statement's parameters, which may hold secrets, nor MySQL's query attributes, nor the data of `COPY` and `LOAD DATA LOCAL INFILE`.
- A literal that a statement sets a password with (`PASSWORD '…'`, `IDENTIFIED BY '…'`) is recorded as `'***'`, as far as can be told. A secret written anywhere else in a statement's text is recorded as sent.
- A statement over 16 KiB is cut, with a marker that says how long it was.
- In MySQL, a `USE` statement or a change of database moves the database the next statements are recorded with; whether the server accepted it is not checked.

When Beacon cannot read a forward, it stops reading and goes on relaying; the forward's session page says why, and the statements after that point are not recorded:

- **Encrypted**: the client and the server agreed on TLS (or PostgreSQL's GSSAPI encryption), or the client started TLS at once. Statements are recorded only from clients that do not use TLS. `psql`, MySQL's client and most drivers try TLS first and use it whenever the server offers it, as MySQL 8 does out of the box, so turn it off for connections through Beacon: `sslmode=disable` for PostgreSQL, `--ssl-mode=DISABLED` for MySQL. The SSH channel encrypts the forward as far as the machine; from there to a database on another host the connection is then in the clear, so do this where that network is trusted, or with the database on the machine itself.
- **Compressed**: a MySQL client and server agreed on the compressed protocol.
- **Not the protocol expected**: the bytes on a database's port were not PostgreSQL's or MySQL's.
- **A message over 1 MiB**: a statement larger than that stops the reading.
- **Beacon fell behind**: rather than slow the connection down, Beacon stops reading it.

A statement is recorded, never refused. Keep the database's own audit log (PostgreSQL's `log_statement`, MySQL's audit plugin) where every statement must be on record whatever the client does, and give agents database accounts with only the rights they need. A web database client and RDP sessions are not part of Beacon ([Goals](../about/goals.md#not-doing)).

## Pause, or stop one agent

`beacon ssh pause` closes every open session at once, and refuses new ones until `beacon ssh resume`. `ssh status` says which. Anyone with `machines:write` may pause the channel; only a person, or `beacon ssh resume` on the host, resumes it.

To stop one agent rather than all, revoke its credentials or delete it on its page, or run `beacon token revoke NAME`. What it has open on machines closes at once. [Stop an agent, pause everything](stop.md) lists every switch that does the same.

A connection stays bound to the machine as it was when it opened. Removing the machine, adding it again, or taking away the account it signed in as closes what is open on it, and so does a change of the rules that no longer gives the machine, and a multiplexed connection opens no new session on the changed machine.

## Machines behind NAT {#machines-behind-nat}

Some machines Beacon cannot reach: behind NAT, behind a firewall that lets connections out only, or a box at home. Such a machine connects out to the channel itself, with the OpenSSH client it already has. Beacon reaches its sshd through that connection. Nothing is installed on the machine.

1. **On the machine, as root**, make the key it connects out with:

   ```bash
   ssh-keygen -t ed25519 -N '' -C 'beacon connector edge-9' -f /etc/ssh/beacon_connect_key
   ```

2. **On the centre**, register the key (paste the content of the machine's `/etc/ssh/beacon_connect_key.pub`):

   ```bash
   docker exec beacon beacon machine add edge-9 connector -key "ssh-ed25519 AAAA… beacon connector edge-9" -note "office NAS"
   ```

   You will see `added edge-9 as a connector machine (user beacon): it connects out to Beacon with ssh -R; …` and a script for the machine. The script sets up the CA and the `beacon` account as for any machine, then a `beacon-connector` user and a systemd unit with `Restart=always`.

   The machine's host key is pinned like any other's. Give it with `-host-key`, or let Beacon learn it at the first connection (the audit log and the chat say so). Through a connector Beacon learns only an Ed25519 key; for a machine without one, a person or `beacon machine` on the host gives its host key. Before the first session, Beacon asks the machine's SSH server through the connector for its other host keys and records them (`machine_host_key`); it refuses the machine when another machine is known by one of them, or when the given key is not among them (`machine_host_key_refused`).

   Each machine connects out with a key of its own: Beacon refuses a key another machine has already. A machine cloned from an image carries its original's key, so make a new one on the clone. A connection carries its machine only while the machine has the key and the registration it signed in with. Adding the machine again, changing its key or making it a machine Beacon dials closes the connection, and the unit connects again.

From then on everything is as for any other machine: `ssh`, `scp`, `rsync`, the tools, the recording, the pause switch.

- `machine list` shows `connector: true` and `connected`.
- A machine whose connector is not connected fails at once (`machine.disconnected`).
- After a Beacon restart, the units reconnect within seconds.
- A connector key signs in only as its own machine, and opens no session.

What the channel guarantees here is in the [security model](../self-hosting/security.md).

## Machines behind a gateway {#machines-behind-a-gateway}

A private network often has one machine Beacon can reach and many it cannot. Rather than a connector on each, name that one machine the **gateway** of the others, as JumpServer's gateways do. Beacon then reaches them through it as `ssh -J` does: it signs in to the gateway, asks the gateway's sshd for a TCP forward to the machine's address in that network, and runs the machine's own SSH handshake over the forward, with the machine's pinned host key and a certificate for the machine's account. Nothing is installed on the gateway.

1. **Add the gateway** as any other machine: at its address, or behind NAT with its connector. One hop only: a gateway is reached at its address or through its own connector, never through another gateway, and a machine others go through has no gateway of its own.

2. **Let the gateway's account forward.** Beacon signs in to the gateway as its default account (`beacon` unless you chose another), so the gateway's sshd must let that account forward TCP: `AllowTcpForwarding yes`, OpenSSH's default, or `local`. To limit it to the machines behind the gateway, add `PermitOpen` with their addresses to the `Match User` block in `/etc/ssh/sshd_config.d/beacon.conf` on the gateway, then run `sshd -t` and reload sshd:

   ```
   Match User beacon
     TrustedUserCAKeys /etc/ssh/beacon_ca.pub
     AllowTcpForwarding local
     PermitOpen 10.0.0.12:22 10.0.0.13:22
   Match all
   ```

   `PermitOpen` limits every forward that account makes, including those people and agents open on the gateway with `ssh -L`. Once machines go through the gateway, its drawer lists them under **Gateway for**, and **What the machine needs** starts with a note of what its sshd must allow them, with their addresses.

3. **Add each machine behind it**, with the gateway and the machine's address in the gateway's network: a private address, or a name the gateway resolves.

   ```bash
   docker exec beacon beacon machine add db-1 10.0.0.12 -gateway edge-gw -note "orders database"
   ```

   You will see `added db-1 at 10.0.0.12:22 through the gateway edge-gw as beacon; its host key is …` and the setup for the machine. Beacon asks for each kind of host key through the gateway, as it does for any machine, and pins the machine's own. Set the machine up as any other ([Add a machine](#add-a-machine)), on the machine itself or with **Set it up for me**, which reaches it through the gateway as well. In the console, **Add machine** has a **Gateway** select under **At an address**; REST and MCP take `gateway` (`POST /api/v1/machines`, `save_machine`).

From then on everything is as for any other machine: `ssh`, `scp`, `sftp`, `rsync`, `ssh -L`, the tools, jobs, the terminal and its file manager, **Check SSH**, the recording and the pause switch. On **Machines**, its **Connection** says `via edge-gw` and its drawer names the gateway; the terminal's tree shows `via edge-gw` beside it; `machine list` and the menu of machines say the same.

How it holds together:

- **Access is the machine's.** Reaching db-1 takes access to db-1 alone; nobody needs a rule for the gateway. The gateway hop uses Beacon's own certificate, never the person's or the agent's. It is for the gateway's default account, valid for five minutes, and allows port forwarding and nothing else: a session opened with it would run `false`. Its key ID names Beacon's connection, the machine, its address and whom it is for (`beacon 20261203-101500-3fa2c1 to db-1 (10.0.0.12:22) for alice via console`), which the gateway's sshd writes to its log. db-1 gets the certificate for the connection, as any machine does.
- **The record is the machine's.** A session on db-1 is recorded as on any machine. Its record names the gateway (`gateway`, **Gateway** on the session's page), and its recording's title ends `via gateway edge-gw`. Beacon records no session on the gateway for the forward: nothing runs there, and what passes is db-1's SSH, encrypted from Beacon to db-1. The gateway's own sshd log keeps the forward under Beacon's certificate.
- **The route is a setting.** Change it with `beacon machine set db-1 -gateway edge-gw2` (`-gateway -` for none), **Gateway** in the machine's **Edit**, or `gateway` in `PATCH /api/v1/machines/{name}` and `save_machine`. It takes what changing the machine takes, and an owner when the new gateway is critical. It is kept in the machine's settings history, restored with an earlier version, audited and told to the chat, and what was open on the old route closes. The machine's pinned host key stays, so a wrong route fails at the handshake rather than reaching another machine.
- **One record still.** Two machines behind the same gateway do not share an address, and no two machines share a host key wherever they are. So the gateway's own sshd, at `127.0.0.1:22` behind it, is refused as the gateway's second record. A gateway on Beacon's own host is named only with `beacon machine` on the host: every address behind it is one that host dials.
- **A gateway in use stays.** Removing a machine others go through is refused (`machine.gateway_in_use`) until they name another gateway, or none.
- **A connection of its own.** Each connection Beacon opens to db-1 has a connection to the gateway of its own, closed with it; an agent's `ssh` connection carries all its sessions and forwards over one.
- **Source addresses.** With `ssh.source_addresses` set, the gateway's certificates carry them; db-1's do not, since db-1 sees the connection come from the gateway ([The SSH channel](../reference/config.md#the-ssh-channel)).

When something fails, the error and **Check SSH** say which hop failed:

| Check SSH | The error says | What to look at |
| --- | --- | --- |
| `gateway_unreachable` | `the gateway edge-gw is unreachable` | The gateway's address, firewall and sshd, or its connector |
| `gateway_host_key_mismatch` | `the gateway edge-gw did not show the host key pinned for it` | The gateway's fingerprint, before you pin it again |
| `gateway_refused` | `the gateway edge-gw did not accept Beacon's certificate for beacon` | The gateway's account and its `TrustedUserCAKeys` |
| `gateway_forward_failed` | `the gateway edge-gw could not reach 10.0.0.12:22` | `AllowTcpForwarding` and `PermitOpen` on the gateway, and the address in its network |
| `host_key_mismatch`, `authentication_incomplete` | `db-1 (through the gateway edge-gw) …` | db-1 itself, as for any machine |

## Telnet devices {#telnet-devices}

Switches, routers and older appliances often speak only Telnet. Add one as a machine of protocol `telnet`, give Beacon its login, and people and agents reach its shell as they reach any machine's: in the console's terminal, as in JumpServer's, through `ssh` to the channel, and with `run_command` and jobs, which type a command at its prompt. Beacon signs in for whoever connects, so nobody holds the device's password, and every session is recorded.

**Telnet is not encrypted.** Anyone on the way between Beacon (or the gateway) and the device can read what passes, the device's password included, and the device has no host key: Beacon cannot tell it from anything else at its address. Use Telnet only on networks you trust, or through a gateway in the device's network, so that the plaintext never leaves that network.

1. **Add the device**, best behind a gateway in its network: any machine there that Beacon reaches over SSH ([Machines behind a gateway](#machines-behind-a-gateway)).

   ```bash
   docker exec beacon beacon machine add core-sw1 10.0.0.2 -protocol telnet -gateway edge-gw -note "core switch"
   ```

   You will see `added the Telnet device core-sw1 at 10.0.0.2:23 through the gateway edge-gw; …`. The port is 23 unless you give one. Beacon does not connect to add it, pins no key and prints no setup: nothing is installed on the device, and the gateway's sshd lets its default account forward to `10.0.0.2:23` as for any machine behind it. In the console, **Add machine** has **Protocol: Telnet, for a network device**, which hides the NAT choice and the operating system and shows this warning; REST and MCP take `protocol: telnet` (`POST /api/v1/machines`, `save_machine`). Like the address, the protocol changes only when the machine is added again with `-replace`, which forgets the login Beacon keeps.

2. **Give Beacon its login.** In the device's drawer, **Device login** › **Set login** takes the device's user name and password for one of its accounts in Beacon (`beacon` unless you gave others). On the command line, with the password on standard input or in a file, never as an argument:

   ```bash
   printf '%s\n' 'the-device-password' | docker exec -i beacon beacon machine login core-sw1 -username admin -password-file -
   ```

   REST: `PUT /api/v1/machines/{name}/accounts/{account}/login` with `username` and `password`. A person gives it, one who may change the device (access to all machines; an owner for a critical device), never an agent or a token: agents use the login, they do not hold it. Beacon keeps it sealed with a key derived from its master key and never shows it again: the drawer and the API say only `login_set`. A field left out keeps what is kept; a device that asks for a password alone needs no user name. **Forget login** (`DELETE` on the same path, `beacon machine login NAME -clear`) removes it. The audit log (`machine_login_set`, `machine_login_clear`) and the chat say that it was set or removed, and by whom, never the login.

3. **Check it.** **Check connection** in its drawer (`POST /api/v1/machines/{name}/check`) opens the connection on its route, reads the first bytes the device sends and closes it, sending nothing: `ready` when it answered, `telnet_silent` when it took the connection but sent nothing within 5 seconds, `telnet_closed` when it closed it at once, `unreachable` when nothing answered, and the gateway's outcomes through a gateway. Nothing in it verifies which device answered.

4. **Use it.** Open it from **Terminal**, or **Open terminal** in its drawer; an agent runs `ssh core-sw1` through the channel, or `run_command` with `machine: core-sw1`. Beacon signs in first and hands over the device's shell prompt.

How Beacon signs in: it reads the line the device is printing and matches it against three prompts, regular expressions you may change with the login (**Device prompts**; `-login-prompt`, `-password-prompt`, `-shell-prompt`; `login_prompt`, `password_prompt`, `shell_prompt`). At the login prompt (default `(?i)(login|username|user name)\s*:\s*$`) it types the user name, at the password prompt (default `(?i)password\s*:\s*$`) the password, and at the shell prompt (default `[>#$%]\s*$`) it is signed in. A prompt counts once the device has printed nothing more for a moment. What is typed meanwhile waits and reaches the device once Beacon is signed in. When it cannot sign in, it says why, with `machine.telnet_sign_in`: the device did not ask for a login, the device refused the login, or the device showed no shell prompt within 20 seconds; or the device asks for a login and Beacon keeps none for the account. Without a kept login, a person types the device's login at its prompt as before, and an agent reaches the device only if it asks for none.

How it holds together:

- **Access is as for any machine.** A rule that gives the device gives its shell, `run_command` and jobs; subjects, machines by name, group or label, accounts and validity apply unchanged. A device's accounts name nobody on the device: they hold the login Beacon signs in with, and let rules that name accounts select it.
- **A shell, no files.** The console's terminal, the menu of machines and `ssh` through the channel open its shell; the `ssh_config` blocks list it. `ssh core-sw1 'show version'` (a command), `scp`, `sftp`, forwards, the file tools (`read_file`, `write_file`, `edit_file`, `search_files`), the file manager, sending a file and **Set it up for me** refuse it with `machine.telnet`, which says that only its shell and `run_command` work there.
- **Commands at its prompt.** `run_command` (and `POST /api/v1/machines/{name}/run`) signs in, types each line of the command at the device's prompt in turn, waits for the shell prompt after each, and returns what the lines printed, without the device's echo of them and without the prompt. A pager (`--More--` and its kind) is answered with a space. A device reports no exit status: `exit_code` is null, with a `note` that says so, and a job's run on a device is `done` rather than `ok` or `failed`. A line whose prompt does not come back before the timeout ends the run (`timed_out`), with what the device printed so far. `cwd` and `stdin` are refused. Turn the device's paging off where you can (`terminal length 0`, as the first line of the command).
- **Recorded as an SSH session is.** Each session is recorded in asciicast v3 and can be replayed, watched live, shared and ended; the pause switch and access that ends close it. The recording shows the device's prompts, says `signed in by Beacon as admin` and where Beacon typed the password, which it does not record. Its record says `protocol: telnet` and `signed_in_as`, the audit log `telnet_shell` or `telnet_exec`, and the chat `used Telnet for …, N lines entered`.
- **The transcript is the lines entered.** A device prints no shell-integration marks, so each line entered at its shell is a command, with what the device printed after it and no exit status, and each is a command record. A command run with `run_command` lists each line with its output too, each where it starts in the recording.
- **The password is never shown.** Beacon types the kept password at the device's password prompt, and it goes to the device and nowhere else: not to the recording, the transcript, the command records, the audit log, the chat or an answer. Wherever the device prints it back (a device that echoes it, or a configuration that holds it), Beacon puts `********` in its place before anyone sees it or it is recorded.
- **Passwords a person types are not recorded.** Without a kept login, what a person types while the device reads a password goes to the device and nowhere else: not to the recording, which says only `beacon: NAME typed at a password prompt; not recorded`, nor to the transcript or the command records. Beacon takes a line as a password when the device's last line is a prompt for one (`Password:`, `Enter password for …:`, `PIN:`, `Enable secret:`, and their Chinese words), when it follows a login prompt before the device printed anything more (a name and a password pasted together), or when a device in line mode takes over the echo to hide it.
- **The terminal.** Beacon asks the device to echo and to suppress go-ahead, gives its terminal type (`xterm-256color`) and window size (NAWS, again at each resize), and refuses every other option. For a device that does not echo, Beacon echoes what is typed, except a password, before the device has it. A command from `run_command` gets a terminal 500 columns wide and 200 rows tall, so that the device wraps and pages little.

Beacon reads the device's prompt, not its mind, and these are the limits. A password a person types before its prompt appears (other than straight after the login name), or at a prompt that names no password on a device that does not hide it, is recorded as typed. A prompt made to look like a password prompt (a device's or a shell's ending in `Password:`) hides the lines typed at it from the recording and the command records, though not what the device prints back. A hidden line ends at Enter, and is no longer hidden after 1 KiB. A kept password shorter than four characters is not taken out of what the device prints. Output that ends in something like the shell prompt can end a command's output early. Use a gateway, and change a device password that may have been recorded or crossed a network you do not trust.

A Telnet device is reached at its address or through a gateway, which may itself be a machine behind NAT; it runs no connector. A device dialled at a name that turns out to be Beacon's own host or its link is refused, and only `beacon machine` on the host adds one at such an address. A Telnet device is nobody's gateway. Its login is kept with the device, not in the vault: who may use it is what the access rules say about the device, and nobody reads it back.

## Check it

1. **Ask the agent to run one command:**

   ```
   ssh -F ~/.ssh/beacon-claude-code.conf edge-1 hostname
   ```

2. **Read the session back.** Open **Sessions** in the console (`/workspace/sessions`), or ask for `list_sessions`. The session has a recording and shows `person / agent` as the actor. If alert chat is configured, it also gets a replay link for a signed-in reader.

When the channel refuses, it says why. [The agent cannot reach a machine](../self-hosting/troubleshooting.md#the-agent-cannot-reach-a-machine) lists every message and what to do about it. The audit log records the refusal as `ssh_refused`, with the machine and the reason, once a minute for the same identity, machine and reason.

## Next

- [Put an agent on call](on-call.md): the evidence that sends the agent to the machine, and the loop around it.
- [Review what agents did](console.md): the sessions, the transcripts and the replay.
- [Stop an agent, pause everything](stop.md): the brakes, and what each closes.
