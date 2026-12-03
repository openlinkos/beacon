# Invite your team

By the end of this page everyone on your team signs in with their own account and role. Each person's agents act for that person, and never do more than that person's role allows.

Everything is named after a person. The audit log, the chat and the sessions on machines say:

- `alice` for what Alice did on the console;
- `alice / claude-code` for what Alice's agent did.

People sign in only with Beacon's own accounts. There is no sign-in through GitHub, Feishu, OIDC, LDAP or anything else.

You need the first account, the owner you made in [On a server](../self-hosting/install.md), step 4. This page goes on from there. The commands run on the centre, as `docker exec beacon beacon …` in the reference deployment.

## Roles {#roles}

Each role may do what the one above it may, and more:

| Role | May | Adds |
| --- | --- | --- |
| Viewer | See everything: alerts, machines, sessions and their replays, the configuration, the audit log | `status:read`, `sessions:read` |
| On call | Also act on alerts; their agents reach machines through the SSH channel | + `alerts:write`, `machines:ssh` |
| Operator | Also add and remove machines, pause agents, schedule maintenance | + `maintenance:write`, `incidents:write`, `machines:write` |
| Owner | Also change the configuration, invite people, set roles, manage every agent | + `config:write`, `accounts:write` |

The console, the command line and the API speak of roles. The scopes stay underneath, as the [REST API](../reference/api.md#scopes) lists them.

Machines marked critical are the exception to "everything". An owner reaches every machine and sees every session. Anyone else reaches, and sees the sessions of, the machines their access rules give them, and only the critical machines an owner named on their account with `beacon user machines NAME ca-1,ca-2` (`none` takes them away). The rule `everyone-machines` gives every person every machine that is not critical, as their role did before access rules; an owner narrows it on the console's **Access rules** page or with `beacon access` ([Accounts, groups and access rules](machines.md#access-rules)). [Machine access](../reference/permissions.md#machine-access) has the rules. A role is read again on every request, so a change takes effect at once, for the person and for their agents. Beacon always keeps at least one enabled owner, and refuses the change that would leave it without one.

## The first owner {#the-first-owner}

1. **Find the setup link.** A Beacon without accounts writes a one-time setup link to its log when it starts: `docker compose logs beacon | grep setup_link` ([On a server](../self-hosting/install.md), step 4, shows it). Once it has expired, print another on the centre, while Beacon still has no account:

   ```bash
   docker exec beacon beacon setup
   ```

2. **Open the link.** It opens **Set Beacon up**. Choose a username, a display name and a password. That account is an owner, and you are signed in.

A link works once, and none works once Beacon has an account. From then on, people join by invitation. Until the first account exists, the sign-in page offers only a token, and says where to find the setup link.

## Invite people {#invite-people}

1. **Invite each person with the role they need.** On the console's **People** page, use **Invite someone** with the role and a note saying who it is for. Or on the centre:

   ```bash
   docker exec beacon beacon user invite -role oncall -note "Bob, on call from Monday"
   ```

   You will see:

   ```
   An invitation to join as oncall, until 2026-11-03 09:00:00. Send the link to that person only; it works once:
   https://status.example.com/workspace/join?code=…
   ```

2. **Send the link to that person only.** It is shown only then, and works once, for 24 hours. The person opens it, chooses a username and a password, and is signed in with the role the invitation gives.

**Or send it by email.** Once an owner has set a mail server ([Email](#email)), **Invite someone** also takes the person's email address. The link then goes to that address only, and nobody sees it in the console. The message says who invited them, to which Beacon (its name and `public_url`), with which role, and until when the link works. The link is one-time and lasts 24 hours, as any invitation does. The person who joins with it has that address, confirmed, since only that mailbox had the link. The audit log records where it went (`user_invite`).

**People** lists the invitations not yet used, and **Withdraw** ends one, after asking: the link stops working at once. The chat hears that someone was invited and that someone joined, never the link.

Each person's name on **People** opens their page: their role and what it allows, when they last signed in, who invited them, their agents, and the reset links of theirs not yet used. An owner edits the person or makes a reset link there. Anyone else opens only their own page.

An invitation or a reset link works only while whoever made it could still make it: an enabled owner, an unexpired token with the scopes and the machine access for it ([below](#change-a-role-disable-someone)), or the command line. Disabling or demoting the person, or revoking the token, withdraws the links they made. A link from an older Beacon, which does not record who made it, no longer works: make a new one.

A username:

- is 2 to 32 lower-case letters, digits, dots, dashes and underscores, starting with a letter or a digit;
- names the person in the audit log, so it never changes;
- cannot be `beacon`, `root`, `rules` or `unknown`, which are reserved.

The display name is only how the console shows the person.

## Passwords {#passwords}

A password has at least 10 characters, is not the username, and is not one of the commonest passwords. An owner may ask more of new passwords ([Password rules](#password-rules)). Beacon keeps only its argon2id hash, compared in constant time.

- **To change your own**, open **My account** at the foot of the console's sidebar. Give the current password with the new one.
- **A forgotten password** is reset by an owner, with **Password reset link** on the **People** page, or on the centre with `beacon user reset bob`. That prints a link that is shown once, works once and lasts 30 minutes. With it the person chooses a new password. When the person has a confirmed address and a mail server is set, **Email a password reset link** on their page sends the link there instead, and nobody else sees it.

A new password, chosen either way, ends:

- the person's other console sign-ins;
- the OAuth sign-ins of the person's agents (Claude Code, Codex and the like sign in again), with what they have open on machines and the SSH keys they added;
- the browsers remembered for the second step ([below](#remember-this-device));
- the other reset links for the person.

A reset link also removes the person's own SSH keys, passkeys and security keys, and what was open with the SSH keys closes: someone else may have held the account, and a key they registered would outlast the new password. The person adds their keys again afterwards. Changing your own password keeps your keys.

The tokens of the person's agents keep working. The reset page names them, and **Also revoke these tokens now** revokes them with the new password. Otherwise revoke them on the agent's page. A reset also withdraws the invitations and reset links the person made.

**People** lists the reset links not yet used, and **Withdraw** ends one.

### Password rules {#password-rules}

An owner sets rules for new passwords in **Settings › Security**, as Bitwarden sets master password requirements (`security.password`, [Signing in](../reference/config.md#signing-in)):

- **Least length**: from 10, Beacon's own, up to 128 characters.
- **Kinds of character**: at least this many of the four kinds, lower case, upper case, digits and symbols (0 to 4).
- **Least strength**: 0 (any) to 4 (strong), by the same estimate the vault's reports use for weak passwords. The username, display name and address count as words an attacker knows.
- **Refuse breached passwords**: a password found in known data breaches is refused. Beacon asks Have I Been Pwned's range API with only the first five hexadecimal digits of the password's SHA-1, with padding, so that neither the password nor its hash leaves Beacon. Off by default; on only when an owner switches it on. When the API cannot be reached, the new password is refused, not let through unchecked: try again in a minute.

The rules apply whenever a password is set: joining with an invitation or the setup link, changing your own on **My account**, and choosing one with a reset link. There is no way for an owner to set someone's password: an owner makes a reset link, and the person's new password meets the rules there. The join and reset pages and **My account** show the rules in force, and a refusal names the rule a password breaks (`password.too_short`, `password.too_few_kinds`, `password.too_guessable`, `password.breached`).

Passwords already set are not forced to change. When a person signs in with a password, Beacon judges it by the rules in force, and keeps only whether it met them. A password that does not shows a note on **My account**, asking the person to change it, until they do or the owner changes the rules. Nothing else about the password is kept.

## Two-factor sign-in {#two-factor-sign-in}

A person may sign in with a second factor after the password: a code from an authenticator app, a passkey or security key ([below](#passkeys)), or a code sent by email ([below](#email-codes)). Any app that reads `otpauth://` QR codes works: 1Password, Google Authenticator, Microsoft Authenticator and the like. On **My account**, under **Two-factor sign-in**, give your password, scan the code the page shows, and enter the six digits the app then shows. The page gives you ten **recovery codes**: keep them somewhere safe. Each signs you in once if you lose the app, and they are not shown again.

From then on the sign-in page asks for the code after the password. A code works once. Wrong codes count against the same limits as wrong passwords. Turning the app off, or making new recovery codes, takes your password and a code.

An owner can require a second factor of everyone, in **Settings**, **Security** (`security.require_two_factor`). Someone without one then sets up an authenticator app at their next sign-in, before the console opens. An app, a key and email codes each meet the requirement. Nobody can then remove their last second factor: the app, the last key, or email codes go only while another of them stays. Sessions already open run to their end.

Someone who lost the app and the recovery codes, or their keys, or whose email codes cannot reach them, asks an owner, who uses **Reset two-factor sign-in** on their page on **People** (`DELETE /api/v1/users/{name}/two-factor`), or on the centre:

```bash
docker exec beacon beacon user two-factor-reset bob
```

The reset removes the app, the passkeys and security keys, email codes, and the remembered devices. They then sign in with their password alone, and set it up again when the owner requires it. A password reset link alone never passes the second factor.

Before a sensitive action, such as revealing a secret, exporting or adding a passkey, the console asks for your password again when you signed in more than ten minutes ago (`security.recent_sign_in`), and for a code when you have an authenticator app or email codes: the app's code, a recovery code, or a code the console emails you for it. A key is not asked for there.

### Passkeys and security keys {#passkeys}

A passkey signs you in by itself: your computer, your phone or a password manager keeps it, and asks for your fingerprint, face or PIN. A security key, such as a YubiKey, is a second step after your password. Both are WebAuthn credentials, and Beacon keeps only their public keys.

On **My account**, under **Passkeys and security keys**:

- **Add a passkey** asks the browser for a passkey that verifies you; **Add a security key** for any key, to use as a second step. Give it a name you will recognise. Adding one needs a sign-in within the last ten minutes, or the page asks for your password again.
- The list shows each key, with when it was added and last used. **Remove** takes one off, also with a recent sign-in.

On the sign-in page, **Sign in with a passkey** lets you pick one of your passkeys, with no username or password. A passkey that verified you counts as both factors. After the password, an account with keys is offered **Use a passkey or security key** as the second step, beside the code when it also has an authenticator app. A person may have an app, keys, or both. Each is a second factor, so either meets the owner's requirement.

Keys work only at Beacon's `public_url`: the relying party ID is its host, and the page must be at that URL's origin. An IP address cannot be one. Set `public_url` before people add keys, and keep its host: a key made for one host does not work on another. Someone with keys only, who cannot use them any more, asks an owner for the reset above. An authenticator app beside your keys gives you recovery codes; a second key does as well.

Every key's answer is checked by Beacon itself. Attestation is not verified: Beacon takes any make of authenticator ([Security model](../self-hosting/security.md#passkeys)).

### Email codes {#email-codes}

A code sent to your email address can be the second step, as in Bitwarden's email two-step login. It needs a confirmed address ([Your address](#your-address)) and a mail server set by an owner ([Email](#email)).

On **My account**, **Turn on** under **Email codes** sends a code to your address, with a sign-in within the last ten minutes, and you enter it there. So only a mailbox that works turns them on. Turning them off takes a recent sign-in too, and forgets your remembered devices. Both are in the audit log (`two_factor_email_enable`, `two_factor_email_disable`), echoed to the alert chat, and told to your address.

At sign-in, after the password, choose **Email me a code**:

- The code has six digits and works for ten minutes, once. Only the latest code sent works.
- A sign-in sends at most five codes, at least 30 seconds apart, and one account gets at most ten in ten minutes.
- The email says the code, what it is for, when it expires, and the address and browser that asked for it. It never holds a link that signs you in.
- Beacon keeps only the code's SHA-256, bound to that sign-in and to the address it went to: a code from another sign-in does not work.
- A wrong code counts like a wrong authenticator code against the limits. The sign-in log names the method `email_code`.

Email codes are a second factor like the app and keys, and you may have any mix of them. **Remember this device** works with them, and so does entering your password again before a sensitive action, with a code the console emails for it.

While email codes are on, your address can change but not go: codes go to the new address once you confirm it. To remove the address, turn email codes off first.

Without a mail server, or without a confirmed address, Beacon sends no code, so email codes cannot be turned on and are not offered at sign-in. When an owner removes the mail server later, a person who also has an app or a key signs in with that. A person whose only second factor is email codes is refused at sign-in with a message saying so (`two_factor.email_unavailable`), as for a lost authenticator: an owner resets their two-factor sign-in, and they sign in with their password and set one up again. A browser remembered for them still signs them in. The password alone never does.

### Remember this device {#remember-this-device}

The second step offers **Remember this device for 30 days**. This browser then skips the second step for 30 days, but the password is still asked every time. Do not tick it on a shared computer. Beacon puts a random token in an `HttpOnly`, `Secure`, `SameSite=Lax` cookie and keeps only its SHA-256, bound to your account.

**My account** lists them under **Remembered devices**: the browser, the address, when each was remembered and last used. **Forget** ends one; **Forget all** ends every one, this browser's too. All of them also end when your password changes or is reset, when you turn the authenticator app or email codes off, when an owner resets your two-factor sign-in, and when your last key goes while you have no other second factor.

## Sessions and the sign-in log {#sessions-and-the-sign-in-log}

**My account** lists your console sessions below your SSH keys, this session first and then the newest, ten to a page: the browser and device, the address, how you signed in, and when each was last used. **Sign out** ends one; **Sign out everywhere else** ends all but this one. A new password ends the others too. An owner signs someone out everywhere from their page on **People**. A sign-in lasts 12 hours (`security.session_lifetime`).

The **Sign-ins** page is the sign-in log: every attempt to sign in to the console, for an MCP client's consent, and to the SSH channel, whether it worked or not, with the time, the username, the address, the browser and how. An owner sees everyone's; anyone else sees their own. It is kept as long as the audit log.

How a console sign-in was made is its method: `password` alone, `totp` or `recovery_code` (the password, then a code), `security_key` (the password, then a passkey or security key), `email_code` (the password, then a code sent by email), `remembered_device` (the password on a remembered browser), or `passkey` (a passkey alone). A key that is not accepted is logged as `wrong_key`, with why: another origin, a signature or a sign counter that does not hold.

**Export CSV** there and on the **Audit log** downloads the entries the filters select, the newest first, up to 10,000; when more match, the console says the export stopped there. Scripts get the same file with `format=csv` on `GET /api/v1/sign-ins` or `GET /api/v1/audit`, under the same permissions: an export holds only what you may read.

## Email {#email}

Beacon sends email of its own once an owner sets a mail server in **Settings › Email**: the host, port and security (STARTTLS, TLS or none), a username and password, and the address and name the email comes from ([Email](../reference/config.md#email)). **Send a test email** there sends one at once to your own address, and says which step failed when the server does not take it. Without a mail server Beacon sends nothing, and everything on this page works as before.

### Your address {#your-address}

Each person may give an email address: their own on **My account**, under **Email address**, which takes a recent sign-in as adding a passkey does; or an owner gives it on the person's page on **People**. A new address is **unconfirmed**. Beacon sends a link there, valid for 24 hours, and the address is confirmed when the person opens it and chooses **Confirm the address**. The link signs nobody in. **Send the link again** sends a new one, at most once a minute. An address given by joining with an invitation sent there is confirmed already.

Beacon sends security notices only to a confirmed address, so that a mistyped address, or one that is not the person's, receives nothing that could pass for a real notice. **People** and **My account** show an unconfirmed address as such. A new address is unconfirmed again, and the confirmed address it replaces is told.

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

A notice says what happened, when, from which address and browser, and what to do if it was not you. It carries no secret and no link that signs anyone in: open Beacon yourself. Beacon never asks for a password by email.

## Change a role, disable someone {#change-a-role-disable-someone}

On the **People** page, or on the centre:

```bash
docker exec beacon beacon user role bob operator   # bob is operator now; their sessions and agents follow at once
docker exec beacon beacon user disable bob         # bob is disabled
docker exec beacon beacon user enable bob          # bob is enabled
```

A lower role limits the person's sign-ins and their agents at once. Disabling someone ends their sign-ins, stops their agents and closes what those agents have open on machines. Either withdraws the invitations and reset links the person made. Nobody disables themself on the console.

A standalone token with `accounts:write` invites, resets and changes only people whose role's scopes it holds, and gives only such roles. It must also reach what the role reaches:

- the owner role reaches every machine, critical ones included, so only an owner or the command line invites an owner, makes an owner's reset link, or changes an owner, and no token does;
- the on-call and operator roles reach every machine that is not critical, so a token gives them, or acts on people who have them, only with access to all machines;
- a person with critical machines named on their account is reset or changed only by an owner or the command line.

A token with `accounts:write` alone reaches nobody. Owners and the command line are not limited ([Roles, presets and scopes](../reference/permissions.md#presets)).

`beacon user list` shows everyone, with their role, status, last sign-in and agents. The invitations not yet used follow.

## Agents {#agents}

An agent is a program that acts for one person, its owner. It may be Claude Code on someone's workstation, the agent `beacon-oncall` starts when a hook wakes it, or a CI job. An agent has:

- a **name**: 2 to 40 lower-case letters, digits, dots, dashes and underscores, unique in Beacon. The audit log names it `owner / name`.
- a **preset** (below);
- the **machines** it may reach through the SSH channel: all of them that are not critical (machines added later included), or the ones it names, and never more than its owner reaches. With neither it reaches none, unless an access rule names the agent. A critical machine is reached only when named;
- its **SSH keys**;
- its **credentials**: tokens (`lbt_…`) for headless agents and CI, OAuth sign-ins for interactive clients.

The console shows an agent's **Preset** by these names:

| Preset | In the console | Asks for |
| --- | --- | --- |
| `readonly` | Read only | A viewer's scopes |
| `oncall` | On call | An on-call person's scopes: also working alerts and reaching machines |
| `operator` | Operator | An operator's scopes |

An agent may do what its preset asks for **and** its owner's role allows, worked out again on every request. Demoting or disabling the person limits or stops their agents at once, on the tokens they already hold.

- No preset gives `config:write` or `accounts:write`.
- A preset above the owner's role is refused when the agent is made or changed.
- A caller never gives an agent a scope or a machine it does not hold itself. Only a person gives access to all machines, and only an owner names a critical machine; an owner's critical machines for an agent end after 30 days unless another end is given.
- A **custom** agent (**Custom** in the console) lists scopes of its own instead, still within the owner's role and within what the caller may do. A person or a legacy token with `accounts:write` sets them through the API (`scopes` on `POST /api/v1/agents` or `PATCH /api/v1/agents/{name}`); the command line does too (`beacon agent add … -scopes status:read,config:write`). The console shows them, and can move the agent to another preset, but does not edit them. An agent never sets them, even one that holds `accounts:write`. The list is people's scopes only, and never empty. What the agent may do stays the intersection with its owner's role, read again on every request.

The console's **Agents** page lists your agents; an owner sees everyone's. **New agent** asks first **How it connects**:

- **An MCP client that signs in through the browser (Claude Code, Codex)** gets no token. Add Beacon to the client from the **MCP** page; on the consent page, enter the agent's name and the client signs in as this agent.
- **A script or CI job** needs a token. The agent is made with one, for 30, 90 or 365 days, shown once.

Each agent's page, opened by its name:

- shows its preset and what it may do now;
- changes its preset and machines; the critical machines it names stay as they are (`beacon agent machines` changes them);
- lists its OAuth sign-ins, tokens and keys, and revokes or removes any of them;
- deletes the agent with all its credentials.

Revoking a token or a sign-in, removing a key and deleting the agent each ask first, and say what happens: a revoked token, for one, stops working at once, and programs using it get 401.

People make and manage their own agents. An owner manages anyone's. A new token for an agent, or a key added to it, comes from its owner, an owner, the command line, or a standalone token that holds every scope the agent's preset asks for and reaches every machine the agent does, its critical machines included: a credential never carries more than whoever made it holds.

## Connect Claude Code {#connect-claude-code}

Claude Code signs in through the browser, with MCP's OAuth. It reaches machines with its own ssh, scp and rsync as well as Beacon's tools: see [Claude Code](../integrations/claude-code.md). Codex signs in the same way: [Codex](../integrations/codex.md).

## What a sign-in may do {#what-a-sign-in-may-do}

Each OAuth sign-in keeps what you allowed as a ceiling of its own. The client may do what its sign-in's preset and machines allow, within what the agent may do, within your role. This is read afresh on every request.

On the consent page, the machines are all those that are not critical, or only those you tick. **Only these** with nothing ticked is asked again, never taken for all. Critical machines are offered to owners alone, in a list of their own and unticked; ticking one takes a confirmation, and the sign-in reaches it for 30 days at most, and never longer than a reused agent does. A reused agent that reaches no machine that is not critical is allowed with the critical machines you tick, or with none; the page says so.

Allowing a client never changes an existing agent. So it never widens another client's sign-in, the agent's tokens or its keys. To give an agent you reuse more, change the agent on its page first, then sign in again from the client.

The agent's page lists each sign-in under **OAuth sign-ins**: the client, what it was allowed, when it was last used. **Revoke** ends it.

## Headless agents and CI {#headless-agents-and-ci}

A program that runs alone gets a token, made on the console's **Agents** page (**New agent**, then **A script or CI job**) or with `beacon agent add`. It renews the token by itself. `beacon-oncall` is the reference harness for the agent a hook wakes. See [Headless agents and CI](../integrations/headless.md).

## SSH keys {#ssh-keys}

The SSH channel signs an agent in by its public key. A headless agent registers its own key through the API, with the token it already has; an MCP client signed in through the browser gets its key from its person, on the agent's page. The routes:

- `POST /api/v1/ssh-keys`, `GET` and `DELETE` (`machines:ssh`): the caller's own keys;
- `POST /api/v1/agents/{name}/ssh-keys`, `GET` and `DELETE`: an agent's keys, for its owner or an owner.

Your own keys are on **My account**, under **SSH keys**: add one there to use your own ssh, scp and rsync. An agent's keys are on the agent's page. Removing a key asks first.

Register a separate key for each agent and each person. Beacon refuses a key fingerprint already registered to another identity. Follow [Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync) to create and register an agent key and select it in the SSH client.

Who a key belongs to:

- **A key the agent registers itself** belongs to the credential it came with (`via`: `token:NAME` or `grant:ID`). It signs in only while that credential works. It goes when the credential is revoked or the agent is deleted.
- **A key the owner adds** stays with the agent. The owner adds it with **Add SSH key** on the agent's page, or `-ssh-key` on `beacon agent add`.

An agent holds at most 20 keys, and a key reaches only the machines its holder may reach. The chat hears of every key added or removed.

## Stop an agent {#stop-an-agent}

A revoked or narrowed credential is refused from its next request on. What the agent has open on machines is closed at once. Every switch that does this is in [Stop an agent, pause everything](stop.md), with the one that stops every agent at once:

- revoking a token or a sign-in;
- deleting the agent;
- narrowing its machines or preset;
- disabling or demoting its owner.

## Who the audit log names {#who-the-audit-log-names}

The audit log, the chat's echoes and the sessions on machines name each actor this way:

| Who acted | Named |
| --- | --- |
| A person | `alice` |
| An agent of theirs, whatever credential it used | `alice / claude-code` |
| A legacy or machine token | By its name |
| The command line on the centre | `cli:` and the operating system's user that connected to the admin socket, as Linux and macOS report it. A different name sent by the command is kept beside it as a claim: `cli:root (claims alice)` |
| Beacon itself | `beacon` |

Entries made before keep the names they had. The full table is in the permissions reference ([Roles, presets and scopes](../reference/permissions.md)).

## Moving from tokens {#moving-from-tokens}

On a Beacon that ran before accounts, every token keeps working as it did, with its own scopes. The audit log calls it by its name. Nothing breaks if nobody does anything. To bring people and agents in:

1. **Start this version.** With no account yet, it writes the setup link to its log, and how many legacy tokens it found (`legacy_tokens`). Open the link and make your owner account. If the link has expired, `beacon setup` prints a new one, but only while Beacon has no account.
2. **Invite the people** (**People**, or `beacon user invite`), each with their role.
3. **Claim the tokens agents use** as agents of their people ([below](#claiming-a-token)), or leave them as they are.
4. **Revoke the tokens people signed in to the console with**, once those people have accounts.
5. **Move interactive agents to OAuth** when convenient: `claude mcp remove beacon`, then add it again without a header and sign in.

### Claiming a token {#claiming-a-token}

The console's **Tokens** page lists every token by **Kind**:

- **Machine**: those of probes, hosts, heartbeat senders, the rule engine, alert senders, metrics readers and change senders. The console does not make them; `beacon enroll` and `beacon token create` on the centre do, and `beacon token revoke NAME` revokes one. The page says so.
- **Standalone**: tokens of their own that belong to no agent. A legacy one carries only people's scopes and no role limits it, so the page offers to make it an agent of a person.
- **Agent**: the tokens of agents, which do what their agent may.

An owner converts a legacy token with **Make it an agent** in its row's menu, or on the centre:

```bash
docker exec beacon beacon token claim claude-code -owner alice
```

```
token claude-code is agent alice / claude-code's now (oncall, may do status:read,sessions:read,alerts:write,machines:ssh); it keeps its secret and expiry
```

The token keeps its secret and its expiry, so whatever uses it goes on working. Its machines and SSH keys move to the agent.

The preset is the one with exactly the token's scopes, or custom when none matches. So a claim never widens what a token may do.

- `-preset` chooses a narrower preset. One that asks for a scope the token does not hold is refused.
- `-agent` names an existing agent of the same person to add the token to. It is refused when that agent may do more than the token may now.

Machines' tokens are never legacy and never claimed: those of probes, hosts, heartbeats, the rule engine, change senders and metrics readers. An owner sees them on **Tokens** as **Machine**.

## The command line {#the-command-line}

The commands for people and agents:

- `beacon user list`
- `beacon user invite -role ROLE [-note TEXT]`
- `beacon user role NAME ROLE`
- `beacon user disable` and `beacon user enable NAME`
- `beacon user reset NAME`
- `beacon user two-factor-reset NAME`
- `beacon user machines NAME a,b|none`
- `beacon agent add NAME -owner USER [-preset P] [-scopes a,b] [-machines all|a,b] [-expires 365d] [-ssh-key KEY]`
- `beacon agent list`
- `beacon agent machines NAME all|a,b|none`
- `beacon agent remove NAME`
- `beacon token claim NAME -owner USER`

`ROLE` is `viewer`, `oncall`, `operator` or `owner`. A preset is `readonly`, `oncall`, `operator` or `custom`. Every subcommand and flag is in the command-line reference: [Command line](../reference/cli.md).

The same operations are on the REST API under `/api/v1/users` and `/api/v1/agents` ([REST API](../reference/api.md#people-and-ssh-keys)), with `accounts:write` for owner accounts and standalone administration tokens. An Agent credential can manage its own SSH keys within its SSH access. None of this is offered through MCP: administration is the console's, the API's and the command line's.

## Security {#security}

How the accounts, the tokens and the OAuth sign-ins are kept is in the [security model](../self-hosting/security.md). It covers argon2id and SHA-256, the one-time links, and how what an agent may do is decided on every request.

### The OAuth endpoints {#the-oauth-endpoints}

The OAuth routes an MCP client uses are listed in the [REST API](../reference/api.md#other-routes-on-port-17001): the metadata documents, registration, the consent page, and the token and revocation endpoints.

## Check it

1. **Have the person you invited sign in.** `beacon user list` shows them, their role and their last sign-in. The audit log names them (`alice`) on whatever they do.
2. **Make one of their agents and ask it for `GET /api/v1/me`.** The answer names `alice / name`, its preset and what it may do now.
3. **Demote the person to viewer and ask again.** The agent may do less at once, on the token it already holds.

## Next

- [Put an agent on call](on-call.md): what those agents do when a service breaks.
- [Review what agents did](console.md): the audit log, the sessions and the replays.
- [Stop an agent, pause everything](stop.md): the brakes, and what each closes.
