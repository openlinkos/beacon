# Invite your team

People sign in only with Beacon's own accounts. There is no sign-in through GitHub, Feishu, OIDC, LDAP or anything else.

You need the first account, the owner you made in [On a server](../self-hosting/install.md), step 4. The commands run on the centre, as `docker exec beacon beacon …` in the reference deployment.

## Roles {#roles}

Each role may do what the one above it may, and more:

| Role | May | Adds |
| --- | --- | --- |
| Viewer | See alerts, machines, sessions and their replays, the configuration, the audit log | `status:read`, `sessions:read` |
| User | Also act on alerts, and reach machines, Kubernetes clusters and databases | + `alerts:write`, `machines:ssh`, `kubernetes:access` |
| Operator | Also add and remove machines, pause access, schedule maintenance | + `maintenance:write`, `incidents:write`, `machines:write` |
| Owner | Also change the configuration, invite people, set roles, manage every agent | + `config:write`, `accounts:write`, `secrets:use`, `alerts:report` |

The [REST API](../reference/api.md#scopes) lists the scopes.

Which machines a person reaches:

- An owner reaches every machine and sees every session.
- Anyone else reaches the machines their access rules give them, and sees those machines' sessions.
- The rule **Everyone: all machines** (`everyone-machines`) gives every person every machine, core machines included, as far as their role allows. An owner narrows it on the console's **Access rules** page or with `beacon access` ([Access rules](machines.md#access-rules)).

[Machine access](../reference/permissions.md#machine-access) has the rules.

A change of role takes effect at once, for the person and for their agents. Beacon always keeps at least one enabled owner, and refuses the change that would leave it without one.

## The first owner {#the-first-owner}

1. **Find the setup link.** A Beacon without accounts writes a one-time setup link to its log when it starts: `docker compose logs beacon | grep setup_link`. Once it has expired, print another on the centre, while Beacon still has no account:

   ```bash
   docker exec beacon beacon setup
   ```

2. **Open the link.** It opens **Set Beacon up**. Choose a username, a display name and a password. That account is an owner, and you are signed in.

   Your browser's language and time zone become Beacon's own, for cards, chat messages and times, unless Beacon was started with `BEACON_LANGUAGE` and `BEACON_TIMEZONE`. **System settings › General** changes them.

A link works once, and none works once Beacon has an account. From then on, people join by invitation.

## Invite people {#invite-people}

1. **Invite each person with the role they need.** On the console's **People** page, choose **Invite someone**, give the role and a note saying who it is for. Or on the centre:

   ```bash
   docker exec beacon beacon user invite -role oncall -note "Bob, joining on Monday"
   ```

   The output:

   ```
   An invitation to join as oncall, until 2026-11-03 09:00:00. Send the link to that person only; it works once:
   https://status.example.com/workspace/join?code=…
   ```

2. **Send the link to that person only.** It is shown only then, and works once, for 24 hours. The person opens it, chooses a username and a password, and is signed in with the role the invitation gives.

**Or send it by email.** Once an owner has set a mail server ([Email](#email)), **Invite someone** also takes the person's email address:

- The link goes to that address only, and nobody sees it in the console.
- The person who joins with it has that address, confirmed.
- The audit log records where it went (`user_invite`).

The **People** page lists the links not yet used under **Unused links**, and **Withdraw** ends one, after asking: the link stops working at once. The chat hears that someone was invited and that someone joined, never the link.

**People** is for owners. A person's row opens their page:

- **Edit** changes their role and email address.
- The **…** menu makes a reset link, resets two-factor sign-in, and disables or removes them. Disabling keeps everything. Removing deletes their account, agents and personal vault for good, and switches off the jobs they saved; what they put in collections stays.
- **Signed-in devices** lists where they are signed in, and **Sign out everywhere** there ends all of it.

Everyone has their own details on **My account**.

An invitation or a reset link works only while whoever made it could still make it:

- an enabled owner;
- an unexpired token with the scopes and the machine access for it ([below](#change-a-role-disable-someone));
- the command line.

Disabling or demoting the person, or revoking the token, withdraws the links they made. A link from an older Beacon no longer works: make a new one.

A username:

- is 2 to 32 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit;
- names the person in the audit log, so it never changes;
- cannot be `beacon`, `root`, `rules` or `unknown`, which are reserved.

## Passwords {#passwords}

A password has at least 10 characters, is not the username, and is not one of the commonest passwords.

- **To change your own**, open **Personal settings › My account** from your initial at the top right, and choose **Change password**. Give the current password with the new one.
- **A forgotten password** is reset by an owner: **Make reset link** in the **…** menu of the person's page, or `beacon user reset bob` on the centre. The link is shown once, works once and lasts 30 minutes. With it the person chooses a new password.
- **By email**: when the person has a confirmed address and a mail server is set, **Email reset link** in the same menu sends the link there instead, and nobody else sees it.

A new password, chosen either way, ends:

- the person's other console sign-ins;
- the OAuth sign-ins of the person's agents (Claude Code, Codex and the like sign in again), with what they have open on machines and the SSH keys they added;
- the browsers remembered for the second step ([below](#remember-this-device));
- the other reset links for the person.

A reset link also removes the person's own SSH keys, passkeys and security keys, and what was open with the SSH keys closes. The person adds their keys again afterwards. Changing your own password keeps your keys.

The tokens of the person's agents keep working. Tick **Also revoke its agents’ tokens** on the reset page to revoke them with the new password; otherwise revoke them on the agent's page. A reset also withdraws the invitations and reset links the person made.

## Two-factor sign-in {#two-factor-sign-in}

A person may sign in with a second factor after the password:

- a code from an authenticator app;
- a passkey or security key ([below](#passkeys));
- a code sent by email ([below](#email-codes)).

Any app that reads `otpauth://` QR codes works: 1Password, Google Authenticator, Microsoft Authenticator and the like. To set one up:

1. **Choose Set up** beside **Two-factor sign-in** on **My account**, and give your password.
2. **Scan the code the page shows**, and enter the six digits the app then shows.
3. **Keep the ten recovery codes** the page gives you somewhere safe. Each signs you in once if you lose the app, and they are not shown again.

A code works once. Wrong codes count against the same limits as wrong passwords. Turning the app off, or making new recovery codes, takes your password and a code.

An owner can require a second factor of everyone, in **System settings › Security** (`security.require_two_factor`):

- Someone without one sets up an authenticator app at their next sign-in, before the console opens.
- An app, a key and email codes each meet the requirement.
- Nobody can remove their last second factor.
- Sessions already open run to their end.

Someone who lost the app and the recovery codes, or their keys, or whose email codes cannot reach them, asks an owner. The owner uses **Reset two-factor sign-in** in the **…** menu of their page (`DELETE /api/v1/users/{name}/two-factor`), or on the centre:

```bash
docker exec beacon beacon user two-factor-reset bob
```

The reset removes the app, the passkeys and security keys, email codes, and the remembered devices, and ends their console sessions. They then sign in with their password alone, and set it up again when the owner requires it. A password reset link alone never passes the second factor.

Some actions need a recent sign-in: adding or removing a passkey or security key, changing your email address, turning email codes on or off, connecting a browser extension, making a connection token or a credential for kubectl. When you signed in more than ten minutes ago (`security.recent_sign_in`), the console asks again:

- for your password;
- and for a code when you have an authenticator app or email codes: the app's code, a recovery code, or a code the console emails you for it.

A key is not asked for there. This setting does not cover the vault, whose own time is fixed at 15 minutes ([Security](vault.md#security)).

### Passkeys {#passkeys}

A passkey signs you in by itself: your computer, your phone or a password manager keeps it, and asks for your fingerprint, face or PIN. A security key, such as a YubiKey, is a second step after your password.

On **My account**, under **Passkeys**:

- **Add passkey** asks the browser for a passkey that verifies you; **Add security key** for any key, to use as a second step. Adding one needs a sign-in within the last ten minutes, or the page asks for your password again.
- **Remove** takes one off, also with a recent sign-in.

On the sign-in page:

- **Use a passkey** lets you pick one of your passkeys, with no username or password. A passkey that verified you counts as both factors.
- After the password, an account with keys is offered **Use a passkey** as the second step, beside the code when it also has an authenticator app.

Keys work only at Beacon's `public_url`. The relying party ID is its host, and the page must be at that URL's origin; an IP address cannot be one. Set `public_url` before people add keys, and keep its host: a key made for one host does not work on another.

Someone with keys only, who cannot use them any more, asks an owner for the reset above.

### Email codes {#email-codes}

A code sent to your email address can be the second step. It needs a confirmed address ([Your address](#your-address)) and a mail server set by an owner ([Email](#email)).

To turn them on, choose **Turn on** beside **Email codes** on **My account**, then **Send the code**, and enter the code sent to your address. It takes a sign-in within the last ten minutes. Turning them off takes a recent sign-in too, and forgets your remembered devices. Both are in the audit log (`two_factor_email_enable`, `two_factor_email_disable`), echoed to the alert chat, and told to your address.

At sign-in, after the password, choose **Email a code**:

- The code has six digits and works for ten minutes, once. Only the latest code sent works.
- A sign-in sends at most five codes, at least 30 seconds apart, and one account gets at most ten in ten minutes.
- The email never holds a link that signs you in.
- A wrong code counts like a wrong authenticator code against the limits.

While email codes are on, your address can change but not go: codes go to the new address once you confirm it. To remove the address, turn email codes off first.

Without a mail server, or without a confirmed address, Beacon sends no code. Email codes then cannot be turned on, and are not offered at sign-in. When an owner removes the mail server later:

- A person who also has an app or a key signs in with that.
- A person whose only second factor is email codes is refused at sign-in, with a message saying so (`two_factor.email_unavailable`). A browser remembered for them still signs them in; the password alone never does.

An owner then resets their two-factor sign-in, and they sign in with their password and set one up again.

### Remember this device {#remember-this-device}

The second step offers **Remember this device for 30 days**. This browser then skips the second step for 30 days, but the password is still asked every time. Do not tick it on a shared computer.

**My account** lists them under **Remembered devices**. **Forget** ends one; **Forget all** ends every one, this browser's too. All of them also end when:

- your password changes or is reset;
- you turn the authenticator app or email codes off;
- an owner resets your two-factor sign-in;
- your last key goes while you have no other second factor.

## Sign-ins {#sessions-and-the-sign-in-log}

**My account** lists them by kind:

- **Signed-in devices**: your console sign-ins. **Sign out** ends one, and **Sign out elsewhere** all but this one.
- **Browser extensions**: **Disconnect** ends one.
- **Connection tokens**, when you have any: **Revoke** ends one.

An owner signs someone out with **Sign out everywhere**, under **Signed-in devices** on their page.

A sign-in lasts 12 hours (`security.session_lifetime`).

The **Sign-ins** page is the sign-in log. It holds every attempt to sign in, whether it worked or not: to the console, for an MCP client's consent, from a browser extension, and to the SSH channel. An owner sees everyone's; anyone else sees their own. It is kept as long as the audit log.

How a console sign-in was made is its method:

| Method | How |
| --- | --- |
| `password` | The password alone |
| `totp`, `recovery_code` | The password, then a code |
| `security_key` | The password, then a passkey or security key |
| `email_code` | The password, then a code sent by email |
| `remembered_device` | The password on a remembered browser |
| `passkey` | A passkey alone |

A key that is not accepted is logged as `wrong_key`, with why: another origin, a signature or a sign counter that does not hold.

**Export CSV** there and on the **Audit log** downloads the entries the filters select, the newest first, up to 10,000. The audit log shows sign-outs only when **Action** is set to **Signed out of the console**. Scripts get the same file with `format=csv` on `GET /api/v1/sign-ins` or `GET /api/v1/audit`, under the same permissions: an export holds only what you may read.

## Email {#email}

Beacon sends email of its own once an owner sets a mail server in **System settings › Email** ([Email](../reference/config.md#email)):

- the host, port and security (STARTTLS, TLS or none);
- a username and password;
- the address and name the email comes from.

**Send test email** there sends one at once to your own address, and says which step failed when the server does not take it. Without a mail server Beacon sends nothing.

### Your address {#your-address}

Each person may give an email address:

- their own on **My account**, under **Email address**, which takes a recent sign-in as adding a passkey does;
- or an owner gives it with **Edit** on the person's page.

A new address is **unconfirmed**. Beacon sends a link there, valid for 24 hours. The address is confirmed when the person opens it and chooses **Confirm the address**; the link signs nobody in. **Resend link** sends a new one, at most once a minute. An address given by joining with an invitation sent there is confirmed already.

Beacon sends security notices only to a confirmed address. A new address is unconfirmed again, and the confirmed address it replaces is told.

### Security notices {#security-notices}

Each notice goes to the person it concerns, in their language: the console's language for them, or else Beacon's.

| Notice | When |
| --- | --- |
| New sign-in | A sign-in to the console, or for an MCP client's consent, from a kind of browser the account has not signed in from before (the same browser on the same system, whatever its version), or one that remembered the browser for the second step. The account's very first sign-in is not new |
| Password changed | You changed your password, or chose a new one with a reset link |
| Two-factor sign-in turned off | You turned the authenticator app off, or an owner reset your two-factor sign-in |
| Email codes turned on or off | On **My account** |
| Passkey or security key added or removed | On **My account** |
| Emergency access | Your emergency contact asked for access to your vault (to you); you approved their request (to them); the wait ran out (to both) |
| Email address changed | To the confirmed address it replaces |

A notice carries no secret and no link that signs anyone in: open Beacon yourself. Beacon never asks for a password by email.

## Change a role, disable someone {#change-a-role-disable-someone}

On the **People** page, or on the centre:

```bash
docker exec beacon beacon user role bob operator   # bob is operator now; their sessions and agents follow at once
docker exec beacon beacon user disable bob         # bob is disabled
docker exec beacon beacon user enable bob          # bob is enabled
```

A lower role limits the person's sign-ins and their agents at once. Disabling someone ends their sign-ins, stops their agents and closes what those agents have open on machines. Either withdraws the invitations and reset links the person made. Nobody disables themself on the console.

A standalone token with `accounts:write` invites, resets and changes only people whose role's scopes it holds, and gives only such roles. It must also reach what the role reaches:

- the owner role reaches every machine, so only an owner or the command line invites an owner, makes an owner's reset link, or changes an owner, and no token does;
- the user and operator roles reach machines, so a token gives them, or acts on people who have them, only with access to all machines.

A token with `accounts:write` alone reaches nobody. Owners and the command line are not limited ([Permissions](../reference/permissions.md#presets)).

`beacon user list` shows everyone, and the invitations not yet used.

## Agents {#agents}

You can authorise an agent to take over your work. Each agent acts for one person, its owner, and has:

- a **name**: 2 to 40 lower-case letters, digits, dots, dashes and underscores, unique in Beacon. The audit log names it `owner / name`.
- a **preset** (below);
- the **machines** it may reach through the SSH channel: all of them (machines added later included), or the ones it names, and never more than its owner reaches. With neither it reaches none, unless an access rule names the agent;
- its **SSH keys**;
- its **credentials**: tokens (`lbt_…`) for headless agents and CI, OAuth sign-ins for interactive clients.

An agent's **Preset**:

| Preset | In the console | Asks for |
| --- | --- | --- |
| `readonly` | Read only | A viewer's scopes |
| `oncall` | User | A user's scopes: also working alerts and reaching machines |
| `operator` | Operator | An operator's scopes |

An agent may do what its preset asks for **and** its owner's role allows, worked out again on every request. Demoting or disabling the person limits or stops their agents at once, on the tokens they already hold.

- No preset gives `config:write` or `accounts:write`.
- A preset above the owner's role is refused when the agent is made or changed.
- A caller never gives an agent a scope or a machine it does not hold itself. Only a person gives access to all machines.
- A **custom** agent (**Custom** in the console) lists scopes of its own instead, still within the owner's role and within what the caller may do.

A custom agent's scopes:

- are set by a person or a legacy token with `accounts:write`, through the API (`scopes` on `POST /api/v1/agents` or `PATCH /api/v1/agents/{name}`) or the command line (`beacon agent add … -scopes status:read,config:write`);
- are never set by an agent, even one that holds `accounts:write`;
- are people's scopes only, and never empty;
- are shown on the console, which can move the agent to another preset but does not edit them.

The console's **Agents** page lists your agents; an owner sees everyone's. **New agent** asks for its name, **Owner**, **How it connects**, **Preset** and **Machines**. How it connects is one of:

- **MCP client**: a client that signs in through the browser, such as Claude Code or Codex. It gets no token. Add Beacon to the client from the **MCP** page; on the consent page, enter the agent's name and the client signs in as this agent. See [Claude Code](../integrations/claude-code.md) and [Codex](../integrations/codex.md).
- **Token**: for a script or a CI job. The agent is made with a token for 30, 90 or 365 days, shown once. See [Run agents in the background](../integrations/headless.md).

Each agent's page:

- changes its preset and machines with **Edit**;
- lists its tokens, OAuth sign-ins and SSH keys under **Credentials**, where **New token** (30, 90 or 365 days) and **Add SSH key** add one, and each can be revoked or removed;
- deletes the agent with all its credentials, with **Delete agent** in its **…** menu.

A revoked token stops working at once, and programs using it get 401.

People make and manage their own agents. An owner manages anyone's. A new token for an agent, or a key added to it, comes only from:

- its owner, or an owner;
- the command line;
- a standalone token that holds every scope the agent's preset asks for and reaches every machine the agent does.

A credential never carries more than whoever made it holds.

## What a sign-in may do {#what-a-sign-in-may-do}

Each OAuth sign-in keeps what you allowed as a ceiling of its own. The client may do what its sign-in's preset and machines allow, within what the agent may do, within your role.

On the consent page, the machines are all of them, or only those you tick. **Only these** with nothing ticked is asked again, never taken for all. For an agent you reuse:

- the machines are among the agent's own, and the sign-in reaches none for longer than the agent does;
- an agent that reaches no machine is allowed with none.

Allowing a client never changes an existing agent. To give an agent you reuse more, change the agent on its page first, then sign in again from the client.

The agent's page lists each sign-in under **Credentials**, in **OAuth sign-ins**. **Revoke** ends it.

## SSH keys {#ssh-keys}

Your own keys are on **My account**, under **SSH keys**: add one there to use your own ssh, scp and rsync.

The SSH channel signs an agent in by its public key. A headless agent registers its own key through the API, with the token it already has; an MCP client signed in through the browser gets its key from its person, on the agent's page. The routes:

- `POST /api/v1/ssh-keys`, `GET` and `DELETE` (`machines:ssh`): the caller's own keys;
- `POST /api/v1/agents/{name}/ssh-keys`, `GET` and `DELETE`: an agent's keys, for its owner or an owner.

Register a separate key for each agent and each person. Beacon refuses a key fingerprint already registered to another identity. Follow [Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync) to create and register an agent key and select it in the SSH client.

Who a key belongs to:

- **A key the agent registers itself** belongs to the credential it came with (`via`: `token:NAME` or `grant:ID`). It signs in only while that credential works. It goes when the credential is revoked or the agent is deleted.
- **A key the owner adds** stays with the agent. The owner adds it with **Add SSH key** under **Credentials** on the agent's page, or `-ssh-key` on `beacon agent add`.

An agent holds at most 20 keys, and a key reaches only the machines its holder may reach. The chat hears of every key added or removed.

## Who the audit log names {#who-the-audit-log-names}

The audit log, the chat's echoes and the sessions on machines name each actor this way:

| Who acted | Named |
| --- | --- |
| A person | `alice` |
| An agent of theirs, whatever credential it used | `alice / claude-code` |
| A legacy or machine token | By its name |
| The command line on the centre | `cli:` and the operating system's user that connected to the admin socket, as Linux and macOS report it. A different name sent by the command is kept beside it as a claim: `cli:root (claims alice)` |
| Beacon itself | `beacon` |

## Moving from tokens {#moving-from-tokens}

On a Beacon that ran before accounts, every token keeps working as it did, with its own scopes. To bring people and agents in:

1. **Start this version.** With no account yet, it writes the setup link to its log, and how many legacy tokens it found (`legacy_tokens`). Open the link and make your owner account. If the link has expired, `beacon setup` prints a new one, but only while Beacon has no account.
2. **Invite the people** (**People**, or `beacon user invite`), each with their role.
3. **Claim the tokens agents use** as agents of their people ([below](#claiming-a-token)), or leave them as they are.
4. **Revoke the tokens people signed in to the console with**, once those people have accounts.
5. **Move interactive agents to OAuth** when convenient: `claude mcp remove beacon`, then add it again without a header and sign in.

### Claiming a token {#claiming-a-token}

The console's **Tokens** page lists every token by **Kind**:

- **Machine**: those of probes, hosts, heartbeat senders, the rule engine, alert senders, metrics readers and change senders. The console does not make them; `beacon enroll` and `beacon token create` on the centre do, and `beacon token revoke NAME` revokes one.
- **Standalone**: tokens of their own that belong to no agent. A legacy one carries only people's scopes and no role limits it, so the page offers to make it an agent of a person.
- **Agent**: the tokens of agents, which do what their agent may.

An owner converts a legacy token with **Convert to agent** in its row's menu, or on the centre:

```bash
docker exec beacon beacon token claim claude-code -owner alice
```

```
token claude-code is agent alice / claude-code's now (oncall, may do status:read,sessions:read,alerts:write,machines:ssh,kubernetes:access,secrets:use); it keeps its secret and expiry
```

The token keeps its secret and its expiry, so whatever uses it goes on working. Its machines and SSH keys move to the agent.

The preset is the one with exactly the token's scopes, or custom when none matches. So a claim never widens what a token may do.

- `-preset` chooses a narrower preset. One that asks for a scope the token does not hold is refused.
- `-agent` names an existing agent of the same person to add the token to. It is refused when that agent may do more than the token may now.

Machines' tokens, of the kind **Machine** on **Tokens**, are never legacy and never claimed.

## The command line {#the-command-line}

Every subcommand and flag is in the command-line reference: [Command line](../reference/cli.md).

The same operations are on the REST API under `/api/v1/users` and `/api/v1/agents` ([REST API](../reference/api.md#people-and-ssh-keys)), with `accounts:write` for owner accounts and standalone administration tokens. An agent credential can manage its own SSH keys within its SSH access. None of this is offered through MCP.

## Next

- [Let an agent handle alerts](on-call.md)
- [The console](console.md)
- [Pause access](stop.md)
