# Security model

## Who may do what

- **People sign in with Beacon's own accounts.** Usernames and passwords, argon2id hashes, roles (viewer, user, operator, owner), with an authenticator app, passkeys or security keys, or codes sent to a confirmed email address as a second factor. There is no outside identity provider. [Roles](../guide/people.md#roles), [two-factor sign-in](../guide/people.md#two-factor-sign-in), [email codes](../guide/people.md#email-codes).

  An email code is kept as SHA-256 only, bound to its sign-in and to the address it went to, and works once for ten minutes. Without a mail server none is sent, and a person with email codes alone is refused until an owner resets their two-factor sign-in.
- **An agent acts for one person, within that person's rights.** It signs in by MCP's OAuth or a scoped token. What it may do is its preset within its owner's role, decided afresh on every request: when the owner's role is lowered, the agent's rights shrink at once. [Agents](../guide/people.md#agents).
- **A machine's token writes only as its own subject**, and an expired machine cannot write. The rule engine's alerts need the rules token.
- **Tokens are stored as SHA-256 hashes**, carry scopes and expire. Failed attempts are limited per address.
- **Every write is on record.** Each change through the API, MCP, a card or the command line lands in the audit log, echoed to the alert chat ([Who the audit log names](../guide/people.md#who-the-audit-log-names)).

  When the audit log cannot be written, a change that gives access is not made, and refused (`audit.not_recorded`):
  - a new account, agent, token or SSH key, or a token's renewal;
  - an invitation or a reset link;
  - a raised role or an enabled account;
  - a wider agent or token, or an OAuth client allowed;
  - a machine enrolled or its token rotated (the old token keeps working).

  Beacon writes the entry in the same transaction as the change; allowing an OAuth client to use an existing agent is recorded before the client gets its code. A change that takes access away goes ahead. Every entry that could not be written is logged at ERROR and counted in `beacon_audit_write_failures_total`.

### Passkeys {#passkeys}

[Passkeys](../guide/people.md#passkeys) are WebAuthn credentials:

- **Bound to `public_url`.** The relying party ID is its host, and the only origin taken is that URL's. A key's answer from another origin, from a frame of another site, or signed for another relying party ID is refused.
- **Each challenge works once.** Beacon makes 32 random bytes for every registration and sign-in, keeps only their SHA-256, and ends the challenge at its first answer, right or wrong, or after five minutes. A registration's challenge belongs to the console session that asked for it; a second step's to that sign-in.
- **What is checked.** The client data's type, challenge and origin; the relying party ID's hash; the user present flag; the user verified flag for a passkey alone, which then counts as both factors; the signature (ES256, EdDSA or RS256) with the stored public key; and the sign counter.

  A counter that does not move on, when both it and the stored one are above zero, refuses the key and is logged as a warning: the key may have been copied.
- **Attestation is not verified.** The format `none` is taken. Packed self-attestation has its signature checked with the new key. Any other format, or packed attestation with a certificate, is taken as `none`. Certificate chains are not checked, so Beacon neither learns nor limits which make of authenticator people use.
- **Nothing secret is kept.** Per key: its ID, its public key, its sign counter, its transports, whether it is discoverable, and its AAGUID. The account gets a random user handle, never its username. Adding and removing a key need a recent sign-in in a console session, are audited (`webauthn_add`, `webauthn_remove`) and are echoed to the alert chat. No token, agent or MCP client reaches them.
- **Remembered devices skip the second step only.** A random token in an `HttpOnly`, `Secure`, `SameSite=Lax` cookie, kept as SHA-256 only and bound to the account, for 30 days. The password is asked every time. They are audited (`remembered_device_add`, `remembered_device_remove`), and all of them end when the password changes or is reset, when the authenticator app or email codes are turned off, at a two-factor reset, and with the last key when no other second factor is left.

## The SSH channel

People and agents reach machines through Beacon without holding a machine's key. [Manage machines](../guide/machines.md) sets it up.

- A person signs in with their own key, or with a connection token made in the console after a recent sign-in. A connection token is a password for one machine as one account:
  - It is kept as SHA-256 only, signs in a limited number of times, the first within five minutes, and lasts at most 24 hours.
  - When it ends or is revoked, what it opened closes.
  - A wrong token is answered as a wrong key is, and counts against its address ([Connect with a token](../guide/machines.md#connect-with-a-token)).
- An agent signs in to Beacon with its own key.
- Machines trust only Beacon's certificate authority. Every connection gets a certificate valid for five minutes, which names the account on the machine.
- Beacon connects people and agents only to the machines they may reach.
- When access ends, what is open closes. This is checked again every minute, and before every new session and tool call. Access ends with the pause switch, with the credential, with a change of the access rules, and when the machine is removed, enrolled again or no longer has the account.
- When an instance loses the HA lease, everything open on its channel closes.
- Each machine's host key is pinned, and each machine is known by every host key it offered: no second record reaches it under another name with another of its keys.
- A machine behind a gateway is reached through a TCP forward on the gateway ([Machines behind a gateway](../guide/machines.md#machines-behind-a-gateway)):
  - Beacon signs in to the gateway with its own certificate for the gateway's default account, which allows port forwarding and nothing else.
  - The machine's own handshake runs over the forward, end to end, with its pinned host key: the gateway carries encrypted SSH and cannot stand in for the machine.
  - Reaching it takes access to the machine, not to the gateway. Its certificates name no source address, because the machine sees the gateway's.
- A Telnet device's login is kept by Beacon, as a machine credential ([Telnet devices](../guide/machines.md#telnet-devices)):
  - A person who may change the device gives it, never an agent or a token.
  - It is sealed in the database with a key derived from the master key, bound to the device's registration and the account. It is forgotten when the device is registered again, loses the account or gets another gateway, and when its gateway is registered again with another host key.
  - Beacon types it at the device's prompts for whoever the access rules let open its shell or run a command there, so agents reach the device without holding it.
  - It is never shown again: the API and the console say only `login_set`, and the audit log and the chat say who set it. The recording, the transcript, the command records and answers never hold the password; where the device prints it back, Beacon puts `********` in its place.
  - Telnet is not encrypted and the device has no key to pin, so Beacon cannot verify it. The login crosses the network in plaintext between Beacon and the device. Through a gateway, the TCP connection leaves from the gateway, inside its SSH connection, and the plaintext stays on the device's network.
  - Without a kept login, a person types it at the device's prompt. What is typed at a password prompt, as far as Beacon can tell, is not recorded.
  - A Telnet device is a TCP connection to whatever address it is given. So only those who may change all machines add one, and a name that reaches Beacon's own host is refused.
- Every session is recorded, with a replay, and closed when its recording reaches 16 MiB or cannot be written; what was recorded until then is kept. A terminal's recording has what the screen showed, not the keys: a password typed at a prompt is neither in it nor in the command records. One typed before the program hides what is typed is shown by the machine, and is in the recording. A command or a shell without a terminal keeps its `stdin` in the transcript, a password piped into it included. A shell's list of commands, read from its screen and from marks a program can also print, is a guide; the recording is the record.
- **Passwords typed before the upgrade.** Records of v0.3.0-rc.63 and earlier can hold passwords typed at a prompt: command records from shells other than bash 4.4 or later, which show them, since nothing tells them from commands, and the recordings' files on disk, whose keys Beacon no longer shows or exports. Change the passwords typed into terminals before the upgrade, and shorten **Keep sessions for** (`ssh.keep`, **Bastion › SSH access**, at least 24 hours) to have the old command records and recordings deleted, with the sessions, file transfers and job runs of that time. Beacon overwrites what it deletes in `beacon.db`, but what was deleted before the upgrade, and stray copies of records written before it, stay in the file until SQLite uses their space again or you compact it, which `beacon storage` cannot do: stop Beacon and run `sqlite3 beacon.db VACUUM`. PostgreSQL keeps deleted rows in its files until it has vacuumed them and used their space again.
- Refused connections of signed-in identities go to the audit log as `ssh_refused`, limited so that they cannot flood it. A registered key whose holder may not sign in now, for want of `machines:ssh`, a live credential or an enabled account, is refused when it is offered, as a key Beacon does not know is: the port does not tell anyone holding a public key whether Beacon knows it.
- Before sign-in, the port holds at most 64 connections, 10 from one address (an IPv6 address counts by its /64). Each has 10 seconds to ask to sign in, and 30 seconds in all. An address with 20 failed handshakes in 10 minutes is turned away until the 10 minutes are up. A connection closed before it sends anything, such as a port check, does not count.

The channel reviews no command and runs nothing on its own. It passes on no agent forwarding, no X11 and no remote port forwarding for agents. Beacon calls no model.

To stop access, [pause the whole channel](../guide/stop.md#pause-the-whole-channel), end sessions or change the access rules.

## Kubernetes clusters {#kubernetes-clusters}

People and agents use a cluster with `kubectl` without holding its credential ([Kubernetes clusters](../guide/kubernetes.md)). What each may do inside a cluster is the cluster's own RBAC.

- The credential (a token, or a client certificate and key) is sealed with the master key, bound to the cluster's name and registration, and never answered, logged or audited: views say only its kind and that it is set. A change of the server's host or port, or of how its certificate is checked, takes the token again. A kubeconfig whose user runs a plugin is refused, so Beacon runs nothing to get a credential.
- The proxy takes an agent's or a token's static token (stored as SHA-256), or a person's own credential for `kubectl` (`lbk_…`, stored as SHA-256, for one cluster, 12 hours, issued with a recent sign-in, ending with the person's sessions), with `kubernetes:access` and an access rule that selects the cluster; an agent's own rule and its owner's both, read afresh on every request. An OAuth access token never reaches a cluster.
- The caller's `Authorization` and `Impersonate-*` headers never reach the cluster. With impersonation on, Beacon names who acts (`beacon:NAME`, `beacon:agent:NAME`), and the identity it keeps needs only the right to impersonate.
- When access ends (a rule, the credential, the cluster removed or added again), the pause switch is used, or the instance loses the HA lease, what is open closes: watches, exec, attach and port-forward.
- Every request is audited with its metadata. A write's body is kept with every Secret's values, the last-applied annotation that repeats them, a JSON patch's values to a Secret and a TokenReview's token redacted; answers are never kept. exec and attach are recorded as sessions and close when their recording cannot be written; port-forward is recorded by its metadata.
- Beacon passes Secrets' values in answers to whoever the cluster lets read them, records no data of a port-forward, and does not record exec or attach over SPDY, so it refuses them.
- A cluster's API server is a URL anyone who may change clusters gives, so only those who may change all machines add one, and one at this host's own address or link only `beacon kube` on the host.

## The vault {#the-vault}

- **The server can decrypt.** Vault items are sealed with AES-256-GCM under a key derived from `master.key`, so a copy of the database alone reveals nothing. Beacon holds that key and can decrypt: sending an API credential for an agent that may not see it needs that. Protect `master.key` and the host as you would the secrets themselves. [The vault](../guide/vault.md#security).
- **Send is encrypted end to end.** A Send's text or file is encrypted in the browser, and its key goes only in the link's fragment, which browsers never send to a server. Beacon stores ciphertext it cannot read.
- **Who may see what is signed.** Items, collections and agents' grants sit under a signed head anchored in a file beside the database: editing or rolling back the database cannot widen anyone's access.
- **What revealing a secret takes:**
  - A reveal needs a console session; in the browser extension, a sign-in or the password entered within the last 15 minutes.
  - An item that asks for the password each time, and an export, need the password every time.
  - An agent needs a `read` grant and a reason.

  Each is in the audit log before the secret is unsealed, and secret values never appear in logs, errors or audit details.
- **A personal vault is one person's.** Nobody else can read it, Beacon's owners included, except a contact that person named for [emergency access](../guide/vault.md#emergency-access). The audit log, the timeline and the alert chat tell nobody else what its items are called.
- **Reports ask outside services only when an owner switches them on:**
  - Exposed passwords: Have I Been Pwned's range API gets the first five hexadecimal digits of each password's SHA-1.
  - Sites without two-step login: the list of 2fa.directory is read, at most once a day. Nothing from the vault is sent.
  - Data breaches: with an owner's API key, Have I Been Pwned gets the email address or username a person asks about.

### The browser extension's credential {#browser-extension}

The [browser extension](../guide/vault.md#browser) holds a device credential (`lbd_…`) of its own, stored as its SHA-256 like a token:

- **Bound to a person, scoped to their logins.** It acts for the person who connected it, never as an agent or a token, with no scopes. It reaches only:
  - the vault's status, the list of logins (names, usernames, addresses), one login's password or current TOTP code to copy or fill, the password entered again, and itself;
  - when the person clicks the bar that offers it: saving a login in their own vault, and changing the password of a login they may edit (never one that asks for the password each time), with whether a typed password differs from a saved login's, answered under a reveal's rules; and keeping in such a login a TOTP secret it read from a QR code on the page;
  - with passkeys switched on, having Beacon make a [passkey](../guide/vault.md#passkeys) and sign a site's sign-in with one, under a reveal's rules and only for a relying party the page's origin may use. The private key never reaches the extension.

  Every other route answers `auth.device_scope`, and it opens neither the console, MCP nor the share pages. A reveal keeps the vault's rules: a recent sign-in (15 minutes from connecting or the password entered again in the extension), the password every time for an item that asks for it, the rate limit, and an audit record with `via` `extension` before the secret is unsealed.
- **Connected only by its person, to that browser.** Connecting is OAuth's authorization code flow with PKCE.
  - The person approves in a signed-in console with a recent sign-in.
  - The one-time code, valid two minutes, goes only to the fragment of the tab the extension opened, and only the extension that made the challenge holds the verifier.
  - A link someone sends cannot connect their extension to your vault; a code used twice revokes the credential it bought.
  - The connection is in the sign-in log (kind `extension`) and the audit log.
- **Ends with the person's sessions.** It is listed under **My account** with the sessions, lasts 30 days from its last use, and ends at once when it is disconnected, when the person changes or resets the password, signs out everywhere, has two-factor sign-in reset, or is disabled or removed. It is a bearer credential, never accepted as the console's cookie, and the extension sends it without cookies.
- **What the browser holds.** The extension keeps the credential in the browser profile's extension storage, which a person with the unlocked profile, or malware on the computer, could read; it never holds the person's password. Disconnect a browser you no longer control under **My account**.

## Text from outside Beacon

Alerts carry text set by probes, rule engines, the probed services and CI. Any of it could hold instructions meant for an agent. Beacon:

- **cleans it**: terminal escapes, control and invisible characters are removed, and long strings are cut;
- **checks values** that go into queries;
- **marks the fields** it carries in an `untrusted` object, with a note to read them as data.

Such fields appear in [the evidence](../guide/on-call.md#the-evidence) and in [a healing rule's payload](../reference/webhooks.md#the-payload).

The console's `Content-Security-Policy` allows scripts, styles, fonts and forms from Beacon only, and its pages are marked `noindex`.

## What the operator carries

1. **HTTPS under `public_url`.** The console's cookie is `Secure`, and the OAuth clients check the issuer. So serve Beacon over HTTPS (or on `localhost`); the reference deployment puts Caddy in front. [Configuration](configuration.md).
2. **`master.key` and what it seals.** Settings secrets, notification channels' secrets, the SSH channel's keys, the credentials of Kubernetes clusters, the logins of databases and Telnet devices, and the vault are encrypted in the database under `<data-dir>/master.key`. Protect the data directory and its backups as you would the keys themselves. [Encrypted secrets in the database](configuration.md#encrypted-secrets-in-the-database).
3. **The ports.** In the reference deployment only 80 and 443 (Caddy) and 17002 (the SSH channel) face the Internet. 17001, 17006, 8428 and 8880 are bound to `127.0.0.1`. `/metrics` answers direct connections only, so it stays off the proxies. [Ports](index.md#ports).
4. **A private chat.** Cards and the signed links they open go to your chat. Anyone holding a link sees that page until it expires, so the chat the links go to must be private. [Signed links](../guide/console.md#signed-links).
5. **The rights of the `beacon` account on machines.** They decide what people and agents can do once signed in. Give it only what the work needs, such as a sudoers entry with the exact commands. Also exempt the centre's address from OpenSSH's penalties. [On a server](install.md#3-the-first-machine).

## Reporting a hole

Report a hole privately, with the version and how to reproduce it, to the address in the [security policy](https://github.com/openlinkos/beacon/blob/main/SECURITY.md). Do not open a public issue for it.

## What next

- [Backup and restore](backup.md)
- [Goals](../about/goals.md)
