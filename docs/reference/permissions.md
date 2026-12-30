# Permissions

A change of role or access rule takes effect immediately, because permissions are checked afresh on every request.

## Roles {#roles}

Each role includes the ones above it. **Auditor** stands apart: it is a viewer that also reads every record, and only an owner includes it.

| Role | In the API | Adds | Scopes it adds |
| --- | --- | --- | --- |
| **Viewer** | `viewer` | See monitoring, alerts, machines and session replays | `status:read`, `sessions:read` |
| **User** | `oncall` | Handle alerts, use machines, clusters and databases | `alerts:write`, `machines:ssh`, `kubernetes:access` |
| **Operator** | `operator` | Add, change and remove machines, plan maintenance, pause access | `maintenance:write`, `incidents:write`, `machines:write` |
| **Owner** | `owner` | Change the configuration, manage people and everyone's agents | `config:write`, `accounts:write`, `secrets:use`, `alerts:report`, and an auditor's |
| **Auditor** | `auditor` | Added to a viewer: read every record, raise alerts, add notes | `audit:read`, `alerts:raise` |

Owners use every machine, cluster and database. Everyone else uses what an [access rule](#access-rules) gives them. Beacon always keeps at least one enabled owner.

What people may do in the vault depends on the [collection](vault.md#permissions), not on the role.

## Agents {#presets}

An agent can do only what both its role and its owner's role allow. Within that, it can do what a person with the same rights can.

| Role | In the API | Scopes |
| --- | --- | --- |
| **Read only** | `readonly` | A viewer's, and `secrets:use` |
| **User** | `oncall` | A user's, and `secrets:use` |
| **Operator** | `operator` | An operator's, and `secrets:use` |
| **Owner** | `owner` | An owner's |
| **Auditor** | `auditor` | An auditor's. Its owner must be an owner or an auditor, who can also make it |
| **Custom** | `custom` | Those listed for it, with `beacon agent add -scopes`, `beacon agent role -scopes` or the API |

- With the role **Owner**, an owner's agent administers Beacon as its owner does: people, agents, collections, settings, **Core** machines. It is never chosen for you.
- With `accounts:write`, a **Custom** agent manages people and agents, except where a [change](#changes) needs an owner.
- A person alone looks after their own sign-in and account, allows a client on the consent page and makes connection tokens. The vault keeps [a few things](vault.md#agents) for people too.
- A client that signs in through the browser signs in as one of the person's agents and may do what that agent may, except use Kubernetes clusters. The tokens and SSH keys it makes end with its sign-in.
- An agent can have an end. From then on, all its tokens, sign-ins and SSH keys are refused, and none of them can outlast it.
- A token or a browser sign-in given with **No end** works until it is revoked, or its agent ends or is deleted. An agent that has an end gives none.
- A disabled agent is refused everywhere with `agent.disabled`: its tokens, SSH keys and sign-ins. What it has open closes, its [callback](webhooks.md#activity) is not called, and the jobs and self-healing rules it saved do not run. **Enable** gives everything back, so it needs what giving the agent a new token needs, a recent sign-in included; disabling needs only what managing the agent needs.
- Agents and tokens that an agent made belong to their own owners, and keep working when it is disabled or deleted. The audit log lists what it made.
- An agent's access is chosen on its page: all machines, clusters and databases, or the machines you name. [Access rules](#access-rules) can add more. It can never reach more than its owner can, and one with the role **Owner** is held to the same.
- An agent or a person that lacks something can [request it](../guide/access-requests.md). Whoever could give it anyway grants it, never whoever asked.
- An agent sees the vault items, clusters and databases it was given, and the names of all machines. **Visibility** on its page adds the names of everything else its owner sees, so that it can request what it needs. It is off for a new agent and gives no access.
- The API takes and returns the role as `role`. `preset`, its earlier name, still works. `GET /api/v1/me` and `whoami` describe an agent's role, owner, access and end in one line, `summary`.

## Scopes {#scopes}

A token made with `beacon token create` has the scopes it names, fixed when it is made.

| Scope | Allows |
| --- | --- |
| `status:read` | Read alerts, monitors, machines, sessions, the configuration and the audit log |
| `sessions:read` | Read the commands, transcripts and recordings of sessions |
| `audit:read` | Read every record, whatever machines its holder can use: the audit log with its details, everyone's sign-ins, sessions, commands, file transfers, and what was done in shared collections. Never a secret, nor anything of another person's own vault |
| `alerts:write` | Raise, acknowledge and silence alerts, add notes, check now |
| `alerts:raise` | [Raise alerts](metrics.md#raised-alerts) and add notes, nothing else. The notes stay off the status page, and one that begins with `public:` is refused |
| `machines:ssh` | Use machines and databases. Includes `sessions:read` |
| `kubernetes:access` | Use clusters, and read the sessions in their pods. Not with an OAuth sign-in |
| `maintenance:write` | Plan and end maintenance |
| `incidents:write` | Reserved, no route uses it |
| `machines:write` | Pause access and end sessions. With access to all machines, change machines, clusters, databases and access rules |
| `config:write` | Change monitors, notification channels, locations and status pages |
| `accounts:write` | Manage people, groups, everyone's agents and share links, within the holder's own rights. With `config:write`, change settings |
| `secrets:use` | Let an agent use what it was [given in the vault](vault.md#agents) |
| `alerts:report` | Report how an agent's run for an alert went |
| `probe:write` | Send a probe location's results. From `beacon enroll probe NAME` |
| `host:write` | Send a host's metrics. From `beacon enroll host NAME` |
| `heartbeat:write` | Report that a job ran. From `beacon enroll heartbeat NAME` |
| `metrics:read` | Query metrics |
| `alerts:send` | Send alerts |
| `changes:write` | Send change events |

A token with `probe:write`, `host:write` or `heartbeat:write` writes only under its own name. The scope each route needs is in the [REST API](api.md).

## Access rules {#access-rules}

Rules only allow, so what someone can use is the sum of every rule in force for them.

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
- Agents and tokens also have machine access of their own, set on their page or with `beacon agent machines` and `beacon token machines`. A machine named there can have an end: `web-1@72h`, `web-1@2026-12-31`. **All machines, clusters and databases** (`all`) covers whatever the owner may use, including what is added later. With machines named, clusters and databases need an access rule for the agent. One on all machines alone gives it the machines without the rest.

## Rights a change needs {#changes}

Nobody, person or agent, gives more than they have: no role, scope, machine or time beyond their own. Where the table names a person or an agent, a token made with `beacon token create` is not enough. Where it names an owner, their agent with the role **Owner** can do it too.

| Change | Needs |
| --- | --- |
| Access rules | A person or an agent with `machines:write` and access to all machines |
| Machines, clusters, databases | `machines:write` and access to all machines |
| Their labels, and the groups they are in | As above. When an access rule would then cover one more of them, also the access that this rule gives |
| A **Core** machine, cluster or database, or the mark itself | An owner |
| The account Beacon signs in to a machine with | A person or an agent. `root` only with `beacon machine` on Beacon's host |
| A machine or cluster at Beacon's own `localhost` | `beacon machine` or `beacon kube` on that host. By the server's LAN or public address, as any other |
| A database's login | A person or an agent |
| The machine named in a monitor | `config:write`, `machines:write` and access to the machine |
| Access to all machines, clusters and databases, for an agent or a token | A person, or an agent that has it |
| The role **Owner** or **Auditor**, or anything about an owner | An owner. An agent must also reach every machine with every account, every cluster and every database, as **All machines, clusters and databases** gives it |
| A token, an SSH key, the role **Owner** or a new custom scope for an agent | A person must have signed in or entered their password within 10 minutes (`security.recent_sign_in`). This also applies to allowing a client the role **Owner** |
| A token or an SSH key for an agent that someone let into their own vault, or shows the names of everything they see | That person, or `beacon agent` on Beacon's host |
| Showing an agent the names of everything its owner sees | Its owner, an agent of theirs that sees them, or `beacon agent directory` on Beacon's host. Whoever manages the agent can turn it off |
| Someone's password reset, second factor or email address | `accounts:write`. An agent also needs the role **Owner** |
| [Settings](config.md) | `config:write` and `accounts:write`. An agent also needs the role **Owner**, except for those under **Monitoring** |
| The recipients of alerts | An owner, or `beacon config recipients` on Beacon's host |
| The keys of Feishu's callbacks, and buttons in a Telegram channel that has an API address of its own | An owner |
| Ending an alert someone else raised | An owner |
| Resuming access after a pause | An owner, or `beacon ssh resume` on Beacon's host |
| An agent's [activity callback](webhooks.md#activity) | `config:write`, and what managing the agent needs. Removing it needs only the latter |
| Switching on a job someone else saved | An owner, or the person whose agent saved it. No agent |

A machine is not added twice. An address or a host key that another machine has is refused (`machine.alias`).

## Tokens {#tokens}

| | |
| --- | --- |
| Form | `lbt_` and 52 characters. Beacon keeps only a SHA-256 |
| Lifetime | 1 hour to 2 years, or no end when whoever gives it chooses that (`never`) |
| Changing an agent's token | `PATCH /api/v1/tokens/{name}` with `expires`, counted from now, by whoever may give that agent a token. The secret stays |
| Renewing | `POST /api/v1/tokens/{name}/renew`, by the token itself, at most once a day. The old secret works for ten more minutes |
| Tokens made after a sign-in through the browser | End with that sign-in at the latest |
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
| New password | Ends the person's other sign-ins, their agents' browser sign-ins, those without an end included, and remembered devices. Agents' tokens keep working, except those made after such a browser sign-in |
| Reset link used | Also removes the person's SSH keys and passkeys |
| Person removed | Their account, agents, personal vault, attachments and Sends are deleted for good. The jobs they saved are switched off |
| Names in the audit log | A person `alice`, their agent `alice / claude-code`, the command line `cli:root`, Beacon itself `beacon` |
