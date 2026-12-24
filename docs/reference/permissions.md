# Permissions

Permissions are worked out afresh on every request, so a change of role, preset or access rule takes effect immediately.

## Roles {#roles}

Each role includes the ones above it.

| Role | In the API | Adds | Scopes it adds |
| --- | --- | --- | --- |
| **Viewer** | `viewer` | See monitoring, alerts, machines and session replays | `status:read`, `sessions:read` |
| **User** | `oncall` | Handle alerts, use machines, clusters and databases | `alerts:write`, `machines:ssh`, `kubernetes:access` |
| **Operator** | `operator` | Add, change and remove machines, plan maintenance, pause access | `maintenance:write`, `incidents:write`, `machines:write` |
| **Owner** | `owner` | Change the configuration, manage people and everyone's agents | `config:write`, `accounts:write`, `secrets:use`, `alerts:report` |

Owners use every machine, cluster and database. Everyone else uses what an [access rule](#access-rules) gives them. Beacon always keeps at least one enabled owner.

What people may do in the vault depends on the [collection](vault.md#permissions), not on the role.

## Agents {#presets}

An agent can do only what both its preset and its owner's role allow.

| Preset | In the API | Scopes |
| --- | --- | --- |
| **Read only** | `readonly` | A viewer's, and `secrets:use` |
| **User** | `oncall` | A user's, and `secrets:use` |
| **Operator** | `operator` | An operator's, and `secrets:use` |
| **Custom** | `custom` | Those listed for it, with `beacon agent add -scopes` or the API |

- An agent never manages people or other agents, even with `accounts:write`.
- A client that signs in through the browser is also held to what was chosen on the consent page.
- An agent needs [access rules](#access-rules) of its own. Even then it can never reach more than its owner can.

## Scopes {#scopes}

A token made with `beacon token create` has the scopes it names, fixed when it is made.

| Scope | Allows |
| --- | --- |
| `status:read` | Read alerts, monitors, machines, sessions, the configuration and the audit log |
| `sessions:read` | Read the commands, transcripts and recordings of sessions |
| `alerts:write` | Acknowledge and silence alerts, add notes, check now |
| `machines:ssh` | Use machines and databases. Includes `sessions:read` |
| `kubernetes:access` | Use clusters, and read the sessions in their pods. Not with an OAuth sign-in |
| `maintenance:write` | Plan and end maintenance |
| `incidents:write` | Reserved, no route uses it |
| `machines:write` | Add, change and remove machines, clusters and databases, pause access. Needs access to all machines |
| `config:write` | Change monitors, notification channels, locations and status pages |
| `accounts:write` | Manage people and everyone's agents, within the token's own scopes |
| `secrets:use` | Let an agent use the vault items it was given |
| `alerts:report` | Report how an agent's run for an alert went |
| `probe:write` | Send a probe location's results. From `beacon enroll probe NAME` |
| `host:write` | Send a host's metrics. From `beacon enroll host NAME` |
| `heartbeat:write` | Report that a job ran. From `beacon enroll heartbeat NAME` |
| `metrics:read` | Query metrics |
| `alerts:send` | Send alerts |
| `changes:write` | Send change events |

A token with `probe:write`, `host:write` or `heartbeat:write` writes only under its own name. The scope each route needs is in the [REST API](api.md).

## Access rules {#access-rules}

A rule can only allow, never forbid. What someone can use is the sum of every rule in force for them.

| Part of a rule | Values |
| --- | --- |
| Who | People, groups, everyone, agents, tokens |
| Machines | All, by name, by group (with the groups under it), by label (`key=value` or `key`) |
| Clusters, databases | As machines |
| Accounts | All, or the machine's accounts named |
| Database accounts | All, or those named |
| Time | From, until |

- A rule covers every way to use a machine: terminal, commands, files, jobs and forwarded ports. What happens inside a cluster is up to its RBAC, and inside a database to the account's rights.
- Beacon checks the rules each time something starts. When a rule changes, any connection it no longer allows is closed.
- A new Beacon has the rule **Everyone: all machines**.
- Agents and tokens also have machine access of their own, set on their page or with `beacon agent machines` and `beacon token machines`. A machine named there can have an end: `web-1@72h`, `web-1@2026-12-31`.

## Who may change what {#changes}

| Change | Needs |
| --- | --- |
| Access rules | A person with `machines:write` and access to all machines |
| Machines, clusters, databases | `machines:write` and access to all machines |
| A **Core** machine, cluster or database, or the mark itself | An owner |
| The account Beacon signs in to a machine with | A person. `root` only with `beacon machine` on Beacon's host |
| A machine or cluster on Beacon's own host | `beacon machine` or `beacon kube` on that host |
| A database's login | A person |
| The machine named in a monitor | `config:write`, `machines:write` and access to the machine |
| Access to all machines, for an agent or a token | A person |
| The role **Owner**, or anything about an owner | An owner |

A machine is not added twice. An address or a host key that another machine has is refused (`machine.alias`).

## Tokens {#tokens}

| | |
| --- | --- |
| Form | `lbt_` and 52 characters. Beacon keeps only a SHA-256 |
| Lifetime | 1 hour to 2 years |
| Renewing | `POST /api/v1/tokens/{name}/renew`, by the token itself, at most once a day. The old secret works for ten more minutes |
| Tokens of enrolled machines | Replaced with `beacon enroll -rotate` |
| Revoking an agent's token | The agent, its owner, or whoever manages that owner's agents |
| Revoking another token | `machines:write`, access to all machines, and every scope the token has |

## Accounts {#accounts}

| | |
| --- | --- |
| Username | 2 to 32 lower-case letters, digits, dots, dashes and underscores. It never changes |
| Password | At least 10 characters, not the username and not a common password |
| Invitation | Works once, for 24 hours |
| Reset link | Works once, for 30 minutes |
| Both links | Stop working when whoever made them may no longer make them |
| Sign-in | Lasts 12 hours (`security.session_lifetime`) |
| Changes to passkeys, email address and connected clients | Need a sign-in or the password within 10 minutes (`security.recent_sign_in`) |
| Remembered device | Skips the second step for 30 days |
| Passkeys | Work only at the host of `public_url`. After a change of host, everyone adds them again |
| Email codes | Work for 10 minutes. Need a mail server and a confirmed address |
| New password | Ends the person's other sign-ins, their agents' browser sign-ins and remembered devices. Agents' tokens keep working |
| Reset link used | Also removes the person's SSH keys and passkeys |
| Person removed | Their account, agents, personal vault, attachments and Sends are deleted for good. The jobs they saved are switched off |
| Names in the audit log | A person `alice`, their agent `alice / claude-code`, the command line `cli:root`, Beacon itself `beacon` |
