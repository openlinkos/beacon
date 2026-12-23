# Permissions

Whoever acts in Beacon is one of three things:

- **A person**, signed in with an account and carrying a **role**.
- **An agent**, owned by a person and carrying a **preset**.
- **A token of its own**, carrying scopes by name. It is a machine's (a probe, a host, a heartbeat, the rule engine, a change sender, a metrics reader), or a legacy token from before accounts.

What each may do is resolved afresh on every request, so demoting or disabling a person limits their agents at once. A person's scopes come from their role. An agent's come from its preset, or from a custom list an owner set.

How to manage people is in [Invite your team](../guide/people.md). The scope each route needs is in the [REST API](api.md) and [MCP tools](mcp.md) references.

## Roles

A person's role, weakest first. Each may do what the one before it may, and more:

| Role | Scopes | What it is for |
| --- | --- | --- |
| `viewer` | `status:read`, `sessions:read` | Seeing what happens: alerts, evidence, sessions, the console |
| `oncall` | + `alerts:write`, `machines:ssh`, `kubernetes:access` | Working an alert: acknowledging, silencing, notes, and reaching machines through the SSH channel and Kubernetes clusters through Beacon's proxy |
| `operator` | + `maintenance:write`, `incidents:write`, `machines:write` | Changing what is run: maintenance windows, machines and their keys |
| `owner` | + `config:write`, `accounts:write`, `secrets:use`, `alerts:report` | Deployment configuration, people, every vault collection and delegation of execution reporting |

## Presets

An agent never does more than its owner's role allows. It may use a scope when its **preset**, or its custom list, gives it *and* its owner's role does too. A caller never gives an agent a scope or a machine it does not hold itself.

Owner accounts, standalone administration tokens and the local command line administer accounts. An agent identity cannot use `accounts:write` for account or Agent administration, including when an older custom scope contains it.

A standalone token is held to the roles its own scopes cover. It invites someone, makes a person's password reset link or changes a person (role, disabling, display name, contact) only when it holds every scope of that person's role, and gives a role only when it holds every scope of the role. It must also reach what the role reaches. The `oncall` and `operator` roles reach machines, so a token gives them, or acts on someone who has them, only with access to all machines (`all`). The owner role reaches every machine and changes critical ones: only an owner or the command line gives the owner role, or acts on an owner; no token does. Any credential that administers accounts may withdraw a pending link.

An invitation or a reset link is checked again when it is opened and when it is used: it works only while whoever made it could still make it under these rules.

A new token for an agent, or an SSH key added to it, comes from the agent itself (its own keys), its owner, an owner, the command line, or a standalone token that holds every scope the agent's preset asks for and whose machine access covers the agent's. A credential never carries more than whoever made it holds.

| Preset | Scopes it asks for | Whose agents get it |
| --- | --- | --- |
| `readonly` | `status:read`, `sessions:read` | the strongest a viewer's agents may have |
| `oncall` | + `alerts:write`, `machines:ssh`, `kubernetes:access` | the strongest that the agents of a person with this role may have |
| `operator` | + `maintenance:write`, `incidents:write`, `machines:write` | the strongest an operator's or an owner's agents may have |
| `custom` | A list of its own from the scopes of people and agents, at least one | set through the API by an owner or a standalone token with `accounts:write` (never an agent), with `beacon agent add -scopes`, or by claiming a legacy token whose scopes no preset matches exactly. The console shows it and can replace it with another preset, but does not set it. Never beyond the owner's role or what the caller may do. Claiming never widens what a token may do |

A person's agents get the strongest preset their owner's role allows, unless they choose less (`beacon agent add -preset`, or the console).

An OAuth sign-in (Claude Code, Codex) is also held to the preset and the machines the person allowed at the consent page. An SSH key an agent added through an OAuth sign-in carries that sign-in's ceiling too.

## Scopes

People's and agents' scopes cover the REST API, MCP and the SSH channel. Machine scopes cover the metrics gateway ([Sources](sources.md)).

| Scope | Who holds it | What it allows |
| --- | --- | --- |
| `status:read` | every role, every preset | Reading: alerts, evidence and timeline, changes, silences, audit, machines and sessions, configuration, status pages |
| `sessions:read` | every role, every preset | Sessions' commands, transcripts and recordings, for the sessions the credential may see. `machines:ssh` shows the same, so `sessions:read` adds nothing to a credential that has `machines:ssh`. Both are held to the machines the credential reaches |
| `alerts:write` | oncall and above | Acknowledging, silencing, notes, probing on demand |
| `machines:ssh` | oncall and above | The SSH channel and its tools, on the machines the credential reaches; and the databases Beacon keeps the logins of that its rules give it |
| `kubernetes:access` | oncall and above | Kubernetes clusters through Beacon's proxy, those its access rules give it, with a static token or a person's own credential for kubectl, never an OAuth sign-in; and the sessions and command records in their pods ([Kubernetes clusters](../guide/kubernetes.md)) |
| `maintenance:write` | operator and above | Planning and ending maintenance windows |
| `incidents:write` | operator and above | Reserved for incidents written by hand; no route takes it yet |
| `machines:write` | operator and above | Adding, changing and removing machines and connector keys, with access to all machines; deleting tokens within the caller's own access; pausing access |
| `config:write` | owner | Changing what Beacon monitors: monitors, tags, notification channels, the catalogue, status pages |
| `accounts:write` | owner account or standalone administration token | Managing people, within the roles the credential's own scopes cover, and everyone's agents |
| `secrets:use` | every agent's preset, whatever its owner's role; custom agents when chosen | An agent's use of the vault: the items and collections granted to it ([Vault](#vault)) |
| `alerts:report` | standalone token or custom agent of an owner | Reporting execution for the deliveries assigned to this reporter in `agents[].reporter` |
| `probe:write` | a machine's token, from `beacon enroll probe <location>` | Pushing results, fetching targets and settings; needs a subject, writes only as its own location |
| `host:write` | a machine's token, from `beacon enroll host <name>` | Pushing host metrics; needs a subject, writes only as its own host |
| `heartbeat:write` | a machine's token, from `beacon enroll heartbeat <name>` | Pushing one sample per success; needs a subject, writes only its own heartbeat |
| `metrics:read` | a machine's or an expert's token | Metric queries through the gateway |
| `alerts:send` | a machine's or an expert's token | Posting alerts of its own, as the rule engine does, labelled with the token's name |
| `changes:write` | a machine's or an expert's token | Posting change events |

A token of its own carries its scopes by name, fixed when it was made. An agent's rights follow the agent, whichever of its tokens or OAuth sign-ins it presents.

`GET /api/v1/tokens` and `POST /api/v1/tokens/{name}/renew` take any scope: a credential lists the tokens it may see and renews itself.

## Machines

`probe:write`, `host:write` and `heartbeat:write` need a **subject**: the location, host or heartbeat the token writes as. The gateway labels everything they write with it, and with `job` set to the kind of token (`probe`, `host`, `heartbeat`), in place of anything the sender says about itself. So a probe cannot speak for another, a host cannot pass for a probe, and a heartbeat token writes only its own heartbeat. A token whose machine has expired (a `vps` in the catalogue past its date) can no longer write.

### Access rules {#access-rules}

**Access rules** say who may use which machines on the SSH channel, as which accounts, which Kubernetes clusters, and which databases Beacon keeps the logins of. A rule has:

- **subjects**: people (`person`), groups of people (`group`), every person (`everyone`), agents (`agent`) and tokens of their own (`token`);
- **machines**: all of them (`all`, machines added later included), machines by name, machine groups (a group and every group under it) and labels (`key=value`, or a key with any value);
- **clusters**: Kubernetes clusters, selected as machines are ([Kubernetes clusters](../guide/kubernetes.md#access));
- **databases**: databases Beacon keeps the logins of, selected the same way, with **database accounts**, the accounts of theirs the subjects use (none: every one), through their own client, `run_command` and the console ([Databases](../guide/databases.md#access));
- **accounts**: the machines' accounts it allows, or every account;
- a validity (`valid_from`, `valid_until`) and a switch (`enabled`).

A rule lets its subjects **use** what it selects, in every way Beacon offers: a shell (the console's terminal, `ssh` with a terminal, the menu), commands (`ssh host command`, `run_command`, jobs), files (SFTP, scp, rsync, the file tools, the file manager, a file sent to many machines), forwarded ports (`ssh -L`, database forwards), kubectl on its clusters, where what is allowed inside a cluster is its own RBAC's to say, and SQL on its databases as the accounts it allows, where what is allowed is the database's own grants to that account's login. It applies from any address at any time, within its validity. `actions`, as earlier scripts send it, is taken and ignored; a rule sent with a source network or a time window is refused (`bad_input`).

What a subject reaches is the union of the live rules it matches; each shell, command, SFTP operation, transfer and forwarded port is checked as it starts, and what is open is checked again whenever a rule, a machine or a credential changes.

- A machine or cluster marked **critical** (shown as **Core** in the console) is selected as any other, by name, `all`, a group or a label. Only an owner changes it, or the mark ([Changing machines](#changing-machines)).
- An **owner** reaches every machine as every account.
- An **agent** reaches only what its own rules and its owner's both allow, read afresh on every request; an OAuth sign-in no more than the machines its consent named. A person's rules (their own, their groups' and everyone's) do not apply to their agents, which need rules of their own.

```bash
docker exec beacon beacon access add -name "Ops on production" -subjects group:ops -machines group:production -accounts deploy
```

Access rules are changed by a person with `machines:write` and access to all machines, or `beacon access` on the host. Each change is audited and echoed to the chat.

### Machine access {#machine-access}

Every token of its own and every agent also has its **own machine access**: a rule of its own (`direct`, with `origin` naming the subject), which `beacon agent machines`, `beacon token machines`, the agent's page and the consent page set, and which is changed only through the subject:

| Machine access | Reaches |
| --- | --- |
| `all` | Every machine, including machines added later |
| `named` | Only the machines it names |

It gives every account on those machines. A credential given no machine access, an empty list or a value Beacon does not know has no rule of its own. `beacon token create` and `beacon agent add` make a credential with no machines unless `-machines` names them or says `all`.

A named machine may have an end, which it keeps through later changes unless they give another; the command line takes `name@72h`, `name@2026-12-31` or `name@never`. Access stops at the end on the next request, and within a minute Beacon removes the name, records it in the audit log (`machine_access_end`) and closes what was open on it.

When access rules came in, Beacon moved each token's, agent's and person's machine access onto its own rule, with the same ends, and gave every person a rule, `everyone-machines` (**Everyone: all machines**), which their role gave them before. Each move is in the audit log (`access_rule_migrate`). That rule gives every person every machine, critical ones included, as far as their role allows: narrow or remove it to give people only the machines their rules name.

Who may give machine access:

- Only a person, within their role, or `beacon` on the host gives `all`, in a rule or as a subject's own access. A token or an agent names machines, and only machines it reaches itself.
- A change that gives nothing new (fewer machines, or an earlier end) is not held to the caller.

### Changing machines {#changing-machines}

Using a machine takes `machines:ssh` and access to it. Changing a machine takes `machines:write` and access to all machines, so a credential that names its machines changes none of them, its own included. This applies to adding a machine, adding it again with `replace`, editing it, restoring earlier settings, removing it and setting its connector key, and to changing many at once.

Marking or unmarking a machine critical, and any change to a critical machine, takes an owner or `beacon machine` on the host. The account Beacon signs in to a machine with is changed only by a person or `beacon` on the host, and `root` only by `beacon` on the host. A new machine reached as an account other than `beacon` takes a person or `beacon` on the host too. The machine itself trusts Beacon's certificate authority for that one account ([Add a machine](../guide/machines.md#add-a-machine)), so a change of the account in Beacon also needs that line run again on the machine.

One machine has one record. A machine is not added, or added again with `replace`, at another machine's address or with any host key another machine is known by, whoever asks (`machine.alias`). Beacon asks a machine for a host key of each kind it can pin and knows the machine by all of them, not only the one pinned. Addresses are compared with the host in lower case and IP addresses in their usual form. A connector machine whose connection forwards another machine's SSH server pins nothing, and the refusal is in the audit log (`machine_host_key_refused`). Through a connector Beacon pins only an Ed25519 key, and a host key given for a connector machine by an agent or a token is an Ed25519 key too. A machine at a loopback, unspecified or link-local address, or at `localhost`, is added only by `beacon machine` on the host, whether the address is given or a name leads there: Beacon's own host holds its certificate authority.

A machine's gateway is part of its route, as its address is ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)). Setting or changing it takes what any change of the machine takes, is kept in its settings history, audited and told to the chat, and closes what was open on the old route. Naming a critical machine as a gateway takes an owner; the machines behind it are not critical for that. A gateway on Beacon's own host is named only by `beacon machine` on the host: whatever address a machine behind it has is one that host dials, and may be its own. Behind any other gateway a loopback address is the gateway's own host, a machine on record already, which the one-record rule refuses by its host keys. Addresses are compared per gateway, host keys across all machines. Reaching a machine through its gateway takes access to the machine alone: the gateway hop is Beacon's own certificate, for the gateway's default account and port forwarding alone, never the person's or agent's, and grants nothing on the gateway.

Adding a machine takes `machines:write` and access to all machines, not an owner. A machine is reached only once it trusts Beacon's certificate authority, which takes root on it. When you retire a machine, remove that trust from it as well as its record in Beacon.

Kubernetes clusters are changed as machines are: adding, changing and removing one takes `machines:write` and access to all machines; a critical cluster, or the mark, an owner; a cluster at this host's own address or link, `beacon kube` on the host. Using one takes `kubernetes:access` and a rule that selects it, an agent's own and its owner's both.

Databases are changed as clusters are, a database reached through a critical machine counting as critical; only a person (or beacon on the host) gives Beacon a database's login. Using one takes `machines:ssh` and a rule that selects it as the account, an agent's own and its owner's both; a principal whose rules give databases and no machine keeps `machines:ssh` to sign in to the channel. An OAuth sign-in whose consent named machines rather than all of them uses none.

A monitor's designated machine (its `machine`) is set, cleared or moved only with `config:write`, `machines:write` and access to the machine before and after, whichever route changes it: a put or patch of the monitor, its removal, an import or a revert.

### Deleting tokens {#deleting-tokens}

`DELETE /api/v1/tokens/{name}`, or **Revoke** on the console's **Tokens** page, deletes a token that reaches machines, or an agent's token. Deleting a token of its own takes `machines:write`, access to all machines and every scope the token holds. An agent's token is deleted by the agent itself, its owner, or an administrator who manages that owner's agents (an owner, or a standalone token with `accounts:write`), without `machines:write`. Deleting ends that token at once; the agent keeps its other credentials.

Credentials from before machine access was explicit keep what they reached. On its first start an upgraded Beacon gives each token, agent and OAuth sign-in that named no machines `all`. A list that named machines stays named. Each change is in the audit log (`machine_access_migrate`).

Tokens are `lbt_` and 52 more characters, and Beacon keeps only their SHA-256. A token expires between 1 hour and 2 years from its making. A revoked token stops working at once.

Its holder renews it before it expires, at most once a day. Renewing gives a new secret with the same name, scopes, subject, machine access and keys, and the old secret works for ten minutes more. An enrolled machine's token is replaced with `beacon enroll -rotate` instead.

## Vault {#vault}

Every person has a personal vault that only they can see, owners included. Shared items live in collections. Owners and the vault's admins create collections and manage all of them, and each collection gives its members (people and groups) one of these permissions:

| Permission | May |
| --- | --- |
| `view_without_secrets` | See items without their secrets; send an API credential's request |
| `view` | Also reveal and copy secrets and see TOTP codes |
| `edit` | Also add, change, trash and restore items, and move them in or out of the collection |
| `manage` | Also delete items for good, rename the collection, change its members, delete it, and grant it or its items to agents |

A person's permission on an item is the strongest its collections give them. Granting to an agent, making or using a site's passkey, arranging emergency access and revealing a secret from the browser extension need a sign-in, or the password entered again, within 15 minutes. Exporting, taking over a vault, revealing a reprompt item's secrets and turning its reprompt off need the password every time.

An agent gets an item or a collection only by a grant, in `use` mode (send an API credential's request without seeing the secret) or `read` mode (read the secrets, giving a reason), until a time within 365 days. It needs `secrets:use` and never gets more than its owner: `use` works while the owner sees the item, `read` while the owner may see its secrets. The command line's `beacon vault` manages collections on the host and never reaches personal vaults ([The vault](../guide/vault.md)).
