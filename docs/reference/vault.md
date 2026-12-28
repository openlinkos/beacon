# Vault

The steps are in the guide: [Items](../guide/vault.md), [Share passwords](../guide/sharing.md), [Import passwords](../guide/import.md) and [Browser extension](../guide/extension.md).

## Item types {#items}

| Type | Fields (secrets in bold) |
| --- | --- |
| Login | username, **password**, **TOTP** (a base32 secret or an `otpauth://` address), websites with their [match](#matching), [passkeys](#passkeys) |
| Card | cardholder, brand, **number**, expiry month and year, **security code** |
| Identity | form of address, names, address, company, email, phone, username, **social security number**, **passport number**, **licence number** |
| Secure note | the note |
| SSH key | **private key**, public key, fingerprint. Beacon can generate an Ed25519 pair |
| API credential | HTTPS endpoint, method, other methods, header name, **secret** |

Every item also has a name, notes, attachments and custom fields: text, **hidden**, checkbox, and on a login also linked. A linked field is named after the page field's `id`, `name`, label or placeholder, and fills it with the username or password. With `id=`, `name=`, `label=` or `placeholder=` before the name, only that one is compared.

TOTP: SHA-1, SHA-256 or SHA-512, 6 to 10 digits, any period.

## Collection permissions {#permissions}

Each permission includes the ones above it. Someone who sees an item through several collections has the strongest of their permissions.

| Permission | In the API | May |
| --- | --- | --- |
| **View without secrets** | `view_without_secrets` | See the items without their secrets, and [use](#use) them in requests, commands and files |
| **View** | `view` | Reveal and copy secrets, see TOTP codes, download attachments, sign in with passkeys |
| **Edit** | `edit` | Add, change, trash and restore items, assign them to collections, add attachments and passkeys |
| **Manage** | `manage` | Delete items for good, change the collection's name and members, delete the collection, give agents access |

| Who | May |
| --- | --- |
| Anyone | Use their own vault. Nobody else sees it, except the agents and emergency contacts they let in |
| Owner, and their agent with the role [Owner](permissions.md#presets) | Manage all collections and export them together, change **Vault › Settings** |
| Vault admin (**Vault › Settings**, `credentials.admins`) | Manage all collections and export them together |

- A shared item never becomes a personal one again. **Clone** makes a personal copy, without attachments and passkeys.
- `Ops/Databases` is shown under `Ops`. It has its own members: a permission in `Ops` gives nothing in it.
- Folders, favourites and the archive are each person's own, also for shared items.
- A collection that holds an item found nowhere else cannot be deleted.

## Agents {#agents}

You can give an agent an item, a collection or your own vault, for 1 to 365 days, with one of four permissions.

| Permission | In the API | The agent may |
| --- | --- | --- |
| **Use only** | `use` | See the items with their notes, and [use](#use) them. Beacon puts the secret where the agent says, without the plain value entering the conversation or a record |
| **View** | `read` | Also read the content itself, such as recovery codes in a hidden field, giving a reason that is recorded, download attachments, and [export](#export) what it can read |
| **Edit** | `edit` | Also add, change, trash and restore items, add attachments, and [import](#import-formats) a file |
| **Manage** | `manage` | Also delete items for good, change the collection's name and members, and give other agents access |

- **Use only** covers signing in, calling an API and running programs, and each use is recorded with the agent, the item and the place. It does not guarantee that the agent can never [obtain the value](#masking), so give an agent only items you would trust it with.
- An item or a collection is given by someone with **Manage** on it. Your own vault opens to your own agents only: click the edit button beside **My vault**. While an agent has access to it, nobody but you can give that agent a token or an SSH key.
- The agent needs the scope `secrets:use`, which every role but **Custom** has. It can never do more with an item than its owner can, and loses the access when its owner does.
- An agent sees only the items it was given. When you set **Visibility** on its page to **Names of everything its owner sees**, `list_secrets` with `directory` (`GET /api/v1/vault/items?directory=true`) lists the other items you see too, under `may_ask_for`, for it to [request](../guide/access-requests.md#agent). Each has its id, type, name, websites and collections. Usernames, notes, custom fields, attachments and the path of an address are left out, and so are items in the trash or your archive. Only you can turn this on, and while it is on, nobody else can give the agent a token or an SSH key.
- An agent that gives another agent access gives no more than its own permission, and for no longer.
- An agent exports a collection only when its owner manages it. Its files leave out passkeys.
- With access to your own vault, your agent also has your Sends: **View** lists them, **Edit** makes, changes and deletes them.
- Emergency access, favourites, and making or using passkeys stay with people.
- An item's **Access** shows when each agent last used it. `GET /api/v1/vault/grants?agent=NAME` lists what one agent was given, with `last_used`.

## Use a secret without reading it {#use}

An agent that needs a password or a key for a task can have Beacon put it where it belongs. The agent names the item and gets the result, with `[secret:ITEM]` wherever a program's output or a file has the value. **Use only** is enough for this.

| Where it goes | MCP | REST |
| --- | --- | --- |
| [A request](#use-request) | `use_secret` | `POST /api/v1/vault/items/{id}/use` |
| [A command](#use-command) | `run_command` with `secrets` | `POST /api/v1/machines/{name}/run`, `POST /api/v1/jobs` |
| [A file](#use-file) | `write_file` with `secrets` | `PUT /api/v1/machines/{name}/files/text` |
| [A program on its own computer](#vault-run) | `beacon vault run` in its shell | |

Each use is in the item's activity and the audit log before the value is taken out, with the machine and session, and the agent's [run and reason](ssh.md#run). The command record names the items a command was given.

### In a request {#use-request}

| Item | Goes to | With |
| --- | --- | --- |
| API credential | Its endpoint, and paths under it | The secret in its header. The method is its own, or one of its **Other methods** |
| Login | One of its own `https://` addresses, as far as its [match](#matching) goes: with **Exactly** or **Starts with**, only what matches, otherwise any path on its host. Addresses with **Never match** or **Regular expression** are not used. `uri` chooses between several | The username and password as HTTP Basic, with any method |

- The answer holds the status, the text up to 64 KiB, the cookies, and the headers for going on: `Link`, `Location`, `Content-Type`, `ETag`, `Last-Modified`, `Retry-After`, `X-Total-Count`, `X-Request-Id`, the rate limits and the session headers `Authorization`, `X-Auth-Token`, `X-Subject-Token` and `X-CSRF-Token`. A redirect is answered, not followed.
- An answer that holds the secret is withheld: only its status and a `note` are returned. Some services repeat what they are sent, and whoever sends guesses to one could learn the secret from what is missing in the answer. Each time is recorded and raises the [alert](metrics.md#security-alerts) `SecretReflected`.
- After such an answer, whoever got it, the item is locked for everyone who may use it but not read it, as failed sign-ins lock an account. They get `secret.reflected`. Whoever may read the secret can still use it. When you know why the service returned the secret, someone with **Manage** ends the lock with **Resume use** on the item's page, or an agent with `POST /api/v1/vault/items/{id}/use/resume`. `use_suspended_at` on the item says since when it is locked.
- Agents, tokens and people who may not see the secret can only use one of at least 8 characters. A shorter one could be guessed in this way and answers `secret.too_short`.
- Whoever may not read the secret cannot use a weak one either and gets `secret.too_weak`. The secret has to reach 3 on the scale from 0 to 4 of the report [Weak passwords](#reports), which is about 2^45 guesses. What the generator makes by default reaches 4.
- What the caller sends is recorded as it was sent: the address with its path, the run and the reason. Beacon looks in the answer only, for the secret of the API credential or the password of the login, plain or encoded, and for the hidden fields the body marks. Other hidden fields, the TOTP secret and earlier passwords are not looked for, because the service never received them. A TOTP code is replaced by `[secret:ITEM]`.
- An answer that is not UTF-8 text comes without its body, because the secret cannot be looked for in it.
- A request takes up to 20 headers of its own. Refused are the header the secret goes in and `Authorization`, unless the secret is [in the body](#use-sign-in) or left out, and those that change where a request goes or how it is read, such as `Host`, `X-Forwarded-*`, `Content-Encoding`, `Transfer-Encoding`, `Accept-Encoding`, `Accept-Charset`, `Range` and the headers that name another method, such as `X-HTTP-Method-Override`. So are a field `_method` in the query or the body, and a path that leaves the address or is percent-encoded twice.
- An item with **Ask for my password each time** does not go into a person's own requests.
- The address must be public, also when its name leads to a private one. To use a service in your own network, an owner adds its host to **Allowed API hosts** (`credentials.allowed_hosts`). With hosts in that list, all others are refused.

::: warning
Give **Use only** and **View without secrets** on items with generated secrets. If a service returns what it is sent, one request can try thousands of values, and the lock comes with the one that holds the right value. For a secret that follows a pattern, such as a word and a number, that request narrows it down to a few thousand candidates, even where the secret is not rated weak.
:::

### In a sign-in {#use-sign-in}

A website or an API takes the username and password in the body of the sign-in. Write `{"$secret": "FIELD"}` where each belongs, with the same fields as in [a command](#use-command):

```json
{
  "path": "/api/session",
  "body": {
    "email": {"$secret": "username"},
    "password": {"$secret": "password"},
    "code": {"$secret": "totp"}
  }
}
```

The body goes out as JSON, or as a form with `"content_type": "application/x-www-form-urlencoded"`, by `POST` to one of the item's own addresses. It works for an API credential in the same way. The secret is then in the body alone, not in a header as well.

The answer has the session: cookies in `set_cookie`, a token in the body or a header. The agent continues by sending it in `headers`, as `Cookie` or `Authorization`, with `without_secret`:

```json
{
  "path": "/api/orders",
  "headers": {"Cookie": "session=…"},
  "without_secret": true
}
```

- `without_secret` leaves the secret out of a request to the item's addresses. Use it too for the sign-in page, when the form has a hidden CSRF field to send back.
- Whoever has the cookie or token has the session until it ends, and it is part of the conversation.
- A website that signs in on another host, or builds its form with scripts, needs [a browser](#use-browser).

### In a command {#use-command}

```json
{
  "machine": "db-1",
  "command": "pg_dump -h 127.0.0.1 -U backup shop > /backup/shop.sql",
  "secrets": [{"id": "743b833d27138fe8c9d18e02c3786e00", "env": "PGPASSWORD"}]
}
```

| Each secret has | |
| --- | --- |
| `id` | The item |
| `field` | `password`, `username`, `totp` (the current code), `private_key`, `secret` or a custom field's name. Without it, the password of a login, the secret of an API credential or the private key of an SSH key |
| One of `env` | The environment variable that holds the value |
| `file` | The environment variable that holds the path of a temporary file with the value. Only the account can read the file. It is deleted when the command ends, and when the connection breaks. If Beacon cannot tell whether it is gone, `note` in the result names its directory |
| `stdin` | `true`: the value is the command's standard input |

A command takes up to 20 secrets, and a job takes them for each machine. The value is never on the command line, so the machine's process list does not show it. It needs nothing set up on the machine.

Telnet devices and databases answer `secret.unsupported`. Beacon [signs in to them](ssh.md#telnet) itself. Saved jobs and self-healing rules take no secrets. An item with **Ask for my password each time** does not go into its owner's own commands.

### In a file {#use-file}

```json
{
  "machine": "web-1",
  "path": "/etc/shop/db.conf",
  "content": "user = shop\npassword = {{secret:db}}\n",
  "secrets": [{"id": "743b833d27138fe8c9d18e02c3786e00", "name": "db"}]
}
```

A new file can be read by the account only (`0600`), and an existing one keeps its mode. The recorded diff shows `[secret:ITEM]` in place of the value.

### What is taken out {#masking}

Beacon looks for the value in everything the machine sends back, before it keeps or answers any of it: the output, the recording, the transcript, a job's results and what a file held before. It finds the whole value, also when colours or other control codes of a terminal stand inside it, and in these forms:

| Form | As in |
| --- | --- |
| JSON | `\"`, `\u0027` |
| HTML | `&quot;`, `&#39;`, `&#x27;` |
| A URL | `%2F`, `%2f`, `+` for a space |
| A shell's quotes | `printf %q`, `export -p`, `declare -p`, `set` |
| Base64 and hexadecimal | Also over several lines, or with spaces |

A part of the value stays in the text. If it were taken out, somebody could find the value by guessing one character after the other.

What the caller sends is recorded as they wrote it: the command, its standard input and the content of a file, with `[secret:ITEM]` only where Beacon put a value. If a value they typed were taken out there, the record would tell them that they guessed right.

::: warning
This keeps a secret from getting into a prompt, a record or a chat by accident. It does not stop an agent that sets out to get it: with a shell on a machine, **Use only** is enough to do so. Let an agent use an item on machines only if you would trust it with the secret.

- The command changes the value before it prints it: a part of it, reversed, encrypted, or in base64 together with other text.
- The command sends the value somewhere else, or writes it to a file that is read later.
- The administrator of the machine, or the same account, looks at the command's environment while it runs.
:::

A command or a file takes no value shorter than 4 characters, because it cannot be told from other text.

### On the agent's own computer {#vault-run}

Sign the command line in once, as the agent that was given the item:

```bash
beacon login https://beacon.example.com -agent claude
```

Beacon opens in the browser. Check the agent, choose for how long and click **Allow**. From then on the agent starts programs with secrets:

```bash
beacon vault run -env PGPASSWORD="Shop database" -env PGUSER="Shop database:username" -- psql -h db.example.com shop
beacon vault run -file KEY="Deploy key" -- sh -c 'ssh -i "$KEY" deploy@web-1.example.com uptime'
```

`beacon vault run` starts the program with the values in its environment, and takes them out of what the program prints. An item is named by its id or name, and a field follows after a colon. With `-file`, the variable holds the path of a temporary file with the value, which only you can read and which is deleted when the program ends.

- The value goes to the computer the program runs on. This is recorded with the fields, the program and the computer, and counts towards the [alert](metrics.md#security-alerts) `SecretReadsUnusual`.
- The sign-in is kept in `beacon/sign-ins.json` in your configuration folder (`~/.config` on Linux, `~/Library/Application Support` on macOS), where only your account can read it. `beacon logout` ends it, and so does **Revoke** under **OAuth sign-ins** on the agent's page.
- If the browser is on another computer, open the address that `beacon login` prints. The browser ends on a page that does not load: paste its address into the terminal.
- In a script or a container, set `BEACON_URL` and the agent's token in `BEACON_TOKEN` instead. With `BEACON_RUN` and `BEACON_REASON` set, the record has them too.
- The program's exit status is returned. Its output does not go to a terminal directly, so a program with a full screen of its own does not work.
- `beacon` for Linux and macOS is on the [releases page](https://github.com/openlinkos/beacon/releases).

### Sign in with a browser {#use-browser}

For a website that needs a real browser, the agent writes a script that drives one, and starts it with the username and password in its environment:

```bash
beacon vault run -env SITE_USER="Shop admin:username" -env SITE_PASSWORD="Shop admin" -- node sign-in.mjs
```

```js
await page.fill('#email', process.env.SITE_USER)
await page.fill('#password', process.env.SITE_PASSWORD)
await page.click('button[type=submit]')
```

- Use a script for this, not the browser tools an agent calls over MCP: those type what the model writes, and the password would be in the conversation.
- A TOTP code (`-env SITE_CODE="Shop admin:totp"`) is the one valid when the script starts, so let the script enter it within half a minute.
- Take no screenshot while the password can be seen on the page. A picture is not searched for secrets.

## System credentials {#links}

Beacon signs in to your databases, clusters, mail server and notification services with logins and tokens of its own. When one of them comes from an item, you change it in the item, and Beacon brings the new value to every place that uses it.

| Used for | Item |
| --- | --- |
| The login of a database or a Telnet device | A login |
| The token of a Kubernetes cluster | An API credential |
| The client certificate and key of a cluster | An item with both in hidden custom fields |
| A secret of a notification channel, such as a token or a webhook address | An API credential, or a login for a password |
| A secret in the settings, such as the mail server's password, or of a self-healing rule | An API credential, or a login for a password |

- **Use vault item** is in the form where the login or the token is entered. It takes **View** on the item, for an agent too, and the right to change the place that will use it.
- The item is in a collection and does not have **Ask for my password each time**.
- Each place keeps an encrypted copy, so an alert still goes out while the vault is closed.
- A password, an API credential's secret or a hidden custom field goes only into a field where a secret is entered. A field that stays visible, such as a username, takes only a visible field of the item.
- When the secret is itself an address, such as a webhook's or that of Bark, new values arrive only while its protocol, host and port stay the same. For another server, someone who may change the place chooses the item again there.
- Entering another value there, or changing its address, ends the link. So does **Unlink** under **Used by** on the item's page, which takes **Edit** on the item. The place goes on with the value it has.
- An item that is in use can go to the trash once you have unlinked it.
- Whoever can see the place but not the item reads there only that the secret comes from a vault item, and whether it is up to date.
- With a [standby](deployment.md#standby), whose vault is closed, logins and tokens are entered by hand.

**Vault › System credentials** lists every login, token and secret in the places you may change: whether it comes from an item, who set it and when, never the value itself.

When a new value does not arrive, the place goes on with the old one and is marked **Not updated**, with the reason:

| Reason | What to do |
| --- | --- |
| Whoever linked it has no working account or credential any more, may not read the item, or may not change the place | Someone who may do both chooses the item again |
| The address is not the one that was linked | Check the address, then choose the item again |
| The address in the item is another one now | If the secret should go to the new address, choose the item again |
| The item asks for a password each time, has no such field any more, or keeps it hidden now while the place shows it | Correct the item, and the value arrives within a minute |
| The value was not accepted | Correct the value in the item |
| The place could not be reached | Wait: Beacon tries again, first after a minute and then less often |
| It has to be linked again | Someone who can see the item reads the reason there |

With the API, a place takes `vault_item`, the item's ID, instead of the secret. `vault_fields` names the item's fields where they are not the usual ones. A [notification channel](channels.md#common) and the [settings](config.md#vault-secrets) can have several secrets, and take these for each of them in `vault_secrets`.

Give `destination` too: where the secret is sent, as you read it in the answer to a `GET` of the place, or in the list of credentials. If the place sends it elsewhere by then, nothing is linked and the answer is `vault.place_moved`. A place that the same request adds needs none.

```bash
curl -X PUT https://beacon.example.com/api/v1/databases/orders/accounts/app/login \
  -H "Authorization: Bearer $BEACON_TOKEN" -H "Content-Type: application/json" \
  -d '{"vault_item": "ITEM_ID", "destination": "db.example.com:5432"}'
```

| Request | Does |
| --- | --- |
| `GET /api/v1/vault/credentials` | Lists the system credentials, with the `kind`, `place`, `destination` and `version` of each |
| `GET /api/v1/vault/links` | Lists the links, all or those of an `item`, a `kind` or a `place` |
| `POST /api/v1/vault/links` | Links a place in that list to an item: `item_id`, `kind`, `place`, `destination`, and `if_version` if you like |
| `DELETE /api/v1/vault/links/{id}` | Unlinks it, for whoever may edit the item or change the place |

## Limits {#limits}

| What | Limit |
| --- | --- |
| Previous passwords kept | 5 an item |
| Trash | 30 days, then deleted for good |
| Attachment | 100 MiB, or `credentials.attachment_max_mib` up to 4096 |
| Attachments of an item | 100 |
| Attachments of a vault | No limit, or `credentials.attachment_vault_max_mib` |
| Passkeys of a login | 20 |
| Folders | 500, nested 10 levels deep |
| Send | 31 days, 200 at a time; a file up to 100 MiB, or `credentials.send_file_max_mib` up to 4096 |
| Import | 16 MiB, or 12 MiB as a zip |
| Generated password | 5 to 128 characters |
| Generated passphrase | 3 to 20 words |
| Generator history | The last 20 values, in the browser tab only |
| Showing or copying secrets | 60 in ten minutes for each person or agent |
| Using a secret in a request, a command or a file | 120 a minute for each person or agent |
| Answers to a request that hold the secret | The first locks the item for whoever may not read it |
| Shortest secret | 8 characters in a request of someone who may not see it, 4 in a command or a file |
| Weakest secret in a request of someone who may not read it | 3 on a scale from 0 to 4, about 2^45 guesses |
| Secrets in a command or a file | 20 |
| Linking a place to an item | 60 in ten minutes for each person or agent |
| Places an item is linked to | 50 |
| Opening Sends | 60 a minute for each address; 10 wrong passwords in ten minutes for each Send |

## Password prompts {#password}

| When | Asked |
| --- | --- |
| Export, take over a vault | Every time |
| Show or copy a secret of an item with **Ask for my password each time**, turn that off | Every time |
| Give an agent access, make or use a passkey, name an emergency contact, ask for or approve emergency access | Unless you signed in or entered it within 15 minutes |
| Copy or fill a password or code with the extension | Unless you signed in or entered it within 15 minutes |

After five wrong passwords, you cannot try again for 15 minutes. An agent is not asked, since its credential identifies it.

## Address matching {#matching}

The extension offers a login when one of its websites matches the page.

| Match | In the API | The page matches when |
| --- | --- | --- |
| **Base domain** (default) | `domain` | it has the same base domain: `https://example.com` matches `https://login.example.com/sign-in` |
| **Host** | `host` | it has the same host name and port |
| **Starts with** | `starts_with` | its address starts with the login's |
| **Exactly** | `exact` | its address is the login's |
| **Regular expression** | `regex` | its address matches the login's, whatever the case (RE2) |
| **Never match** | `never` | never |

The base domain follows the [Public Suffix List](https://publicsuffix.org): `example.co.uk` is one site, `alice.github.io` and `bob.github.io` are two. An IP address and a name such as `localhost` are their own base domain.

**Personal settings › Domain rules** holds the domains that count as one site, such as `google.com` and `youtube.com`. Each person can exclude the built-in groups and add up to 100 of their own, of 2 to 50 domains.

## Browser extension {#extension}

| Keys | Does |
| --- | --- |
| Ctrl+Shift+Y, ⌘⇧Y on a Mac | Opens the list |
| Ctrl+Shift+L, ⌘⇧L on a Mac | Fills when the page has exactly one login, otherwise opens the list |

| Setting, off at first | Does |
| --- | --- |
| **Show the Beacon icon in login fields** | Fills from the field itself |
| **Fill when a page loads** | Fills without a click when the page is `https`, exactly one login is saved for its very host, the login does not ask for the password each time, and you entered your password within 15 minutes. A compromised website could read what is filled |
| **Offer to save new logins and update changed passwords** | Asks after you sign in to a website |
| **Offer Beacon when a site asks for a passkey** | Makes and uses [passkeys](#passkeys) |

| The extension | |
| --- | --- |
| Reads | The names, usernames and addresses of your logins; a password or code when you copy or fill it. Not notes, other items or archived ones |
| Writes | Only when you click the button: a login in your own vault, a new password, a TOTP secret from a QR code, a passkey |
| Sends to Beacon | The address of the page you use it on. With filling on load, every `https` page with a password field. With passkeys, every site that asks for one |
| Stays connected | 30 days after its last use. Ends when you disconnect it in **Personal settings › My account**, change your password, sign out everywhere or are disabled |
| Records | Each copy, fill and change, in the item's activity and the audit log |

**Scan the page for a QR code** in the extension's list reads a two-step secret from the page and keeps it in a login.

## Passkeys {#passkeys}

Turn on **Offer Beacon when a site asks for a passkey** in the extension. When a site makes a passkey, choose **Save to Beacon** in the window that opens. When it asks for one, choose the passkey and click **Sign in**.

| | |
| --- | --- |
| Works | In every browser connected to your Beacon |
| Pages | `https`, or `http` on `localhost`. The relying party is the page's host or a registrable domain above it |
| Key | ES256, made by Beacon. The private key leaves Beacon only in a password-protected export |
| Attestation | `none`, AAGUID `6d094b3d-4673-465d-8f5a-7ca3d2f4a387` |
| Use | **View** and above. Making and deleting needs **Edit** |
| Delete | In the open item. Remove it at the site too |

## Emergency access {#emergency-access}

Under **Personal settings › Emergency access**, click **Add emergency contact** and choose a person, what they can do and a wait of 1 to 90 days. They accept on the same page of their own account. When they ask for access, you are notified immediately and can approve or reject it. If the wait runs out without an answer from you, access is granted.

| Access | The contact may |
| --- | --- |
| **Can view** (`view`) | Read all your personal items |
| **Can take over** (`takeover`) | Also move all of them into their own vault or a collection. They are then no longer yours |

At most 20 contacts. Collections are never part of it. You can withdraw access at any time, but not a takeover that is done.

## Reports {#reports}

**Vault › Reports** checks the items whose secrets you may see.

| Report | Finds | Needs |
| --- | --- | --- |
| Weak passwords | Passwords that are easily guessed | |
| Reused passwords | One password in several items | |
| Unsecured websites | Addresses with `http://` | |
| Old passwords | Not changed for a year, or the days you choose | |
| Exposed passwords | Passwords in known breaches. The first five digits of each SHA-1 go to Have I Been Pwned | `credentials.exposed_password_check` |
| Inactive two-step login | Sites that offer two-step sign-in, without a TOTP secret in Beacon | `credentials.two_factor_directory_check` |
| Data breach | Breaches an email address or username was in, and your logins there | `secrets.hibp_api_key` |

An owner sets what is needed under **Vault › Settings**.

## Import formats {#import-formats}

Usernames, passwords, addresses and notes come in from every format. A zip is taken as it is.

| From | File | Format | Also comes in |
| --- | --- | --- | --- |
| Bitwarden | JSON, plain or password-protected, or the zip with attachments | `bitwarden_json` | All item types, folders, favourites, TOTP, passkeys (ES256), attachments |
| Bitwarden | CSV | `bitwarden_csv` | Folders, favourites, TOTP, custom fields |
| Chrome, Edge, Brave, Opera, Vivaldi, Arc | CSV | `chrome_csv` | |
| Firefox | CSV | `firefox_csv` | |
| Apple Passwords, Safari | CSV | `apple_csv` | TOTP |
| 1Password 8 | 1PUX | `1password_1pux` | Cards, identities, SSH keys, TOTP, password history, other fields, the first tag as the folder, favourites. Into a collection, each vault becomes a collection under it. Documents stay out |
| 1Password 7 | 1PIF | `1password_1pif` | As 1PUX |
| 1Password | CSV | `1password_csv` | TOTP, the first tag as the folder, favourites |
| KeePass 2 | XML | `keepass_xml` | Groups as folders, TOTP, other fields |
| KeePass 1.x | XML | `keepass1_xml` | Groups as folders, the expiry as a field |
| KeePassXC, KeePassX | CSV | `keepassxc_csv` | Groups as folders, TOTP |
| LastPass | CSV | `lastpass_csv` | Cards, addresses, folders, favourites, TOTP |
| Dashlane | CSV, the zip or one file | `dashlane_csv` | Cards, bank accounts, identities, TOTP, the category as the folder |
| Proton Pass | JSON, plain, or the zip | `protonpass_json` | Cards, identities, SSH keys, other fields, each vault as a folder, pinned items as favourites. Aliases stay out |
| Proton Pass | CSV | `protonpass_csv` | Cards, identities, each vault as a folder. Aliases stay out |
| NordPass | CSV | `nordpass_csv` | Cards, identities, folders, custom fields |
| Keeper | CSV, no header | `keeper_csv` | Folders, TOTP, custom fields |
| Enpass | JSON | `enpass_json` | Cards, nested folders, favourites, TOTP, other fields |
| RoboForm | CSV | `roboform_csv` | Folders, TOTP, other fields |
| Zoho Vault | CSV | `zohovault_csv` | Folders, favourites, TOTP, other fields |
| Passbolt | CSV (LastPass) | `passbolt_csv` | As LastPass |
| SafeInCloud | XML | `safeincloud_xml` | Cards, TOTP, other fields, the first label as the folder, starred cards as favourites |
| Sticky Password | XML | `stickypassword_xml` | Groups as folders |
| Password Depot 17 | XML, plain | `passworddepot_xml` | Cards, identities, other kinds as logins or notes, groups as folders, favourites |
| Password Safe | XML | `pwsafe_xml` | Groups as folders |
| mSecure | CSV, no header | `msecure_csv` | Cards, other kinds as notes, folders |
| Avira Password Manager | CSV | `avira_csv` | The secondary username |
| True Key | CSV | `truekey_csv` | Cards, other kinds as notes, favourites |
| Myki | CSV, any one of its files | `myki_csv` | Cards, identities, TOTP |
| Buttercup | CSV | `buttercup_csv` | Groups as folders, TOTP, other fields |
| Padlock | CSV | `padlock_csv` | The first tag as the folder, other columns as fields |
| Codebook | CSV | `codebook_csv` | Categories as folders, favourites, TOTP, other fields |
| LogMeOnce | CSV | `logmeonce_csv` | Groups as folders |
| Delinea Secret Server | CSV | `delinea_csv` | Folders, other fields. Secrets without an address become notes |
| Netwrix Password Secure | CSV with semicolons | `netwrix_csv` | The organisational unit as the folder, TOTP, other columns as fields |
| Psono | JSON, plain | `psono_json` | Bookmarks, TOTP, environment variables and GPG keys as notes, nested folders |
| Password Boss | JSON, plain | `passwordboss_json` | Cards, folders, TOTP, custom fields |
| Passman | JSON | `passman_json` | The first tag as the folder, TOTP, custom fields. Files stay out |
| Kaspersky Password Manager | TXT | `kaspersky_txt` | |

- Items in the other program's trash are not imported.
- A field without a place in Beacon becomes a custom field, hidden when its name says that it is a secret.
- A login without a username, password, address and TOTP becomes a secure note.
- A TOTP that Beacon cannot read becomes a hidden field called `TOTP`.

## Export formats {#export}

| Format | Holds | Encrypted |
| --- | --- | --- |
| Password-protected JSON | Every item type, with passkeys | Yes |
| Plain JSON | Every item type, without passkeys | No |
| CSV | Logins and secure notes | No |

The CSV's columns are `folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp`. For a collection, `collections` takes the place of `folder,favorite`. Attachments are in none of them.

### Password-protected file {#protected-file}

It is Bitwarden's format:

```json
{
  "encrypted": true,
  "passwordProtected": true,
  "salt": "<16 random bytes, base64>",
  "kdfType": 0,
  "kdfIterations": 600000,
  "encKeyValidation_DO_NOT_EDIT": "2.<iv>|<ciphertext>|<mac>",
  "data": "2.<iv>|<ciphertext>|<mac>"
}
```

| Part | How |
| --- | --- |
| Keys | PBKDF2-SHA256 of the password with the salt (the bytes of its base64 text), then HKDF-Expand-SHA256: 32 bytes to encrypt (info `enc`), 32 bytes for the MAC (info `mac`) |
| Encrypted strings | AES-256-CBC with PKCS#7 padding, HMAC-SHA256 over the IV and the ciphertext, all base64 |
| `data` | The plain JSON export |
| API credentials | A login with the endpoint as the address and the secret as the password, and a `beacon` object that Beacon reads back |

## Make a Send with the API {#send-api}

1. Make a random 32-byte key and a 12-byte IV. Encrypt the JSON `{"text": "…"}` with AES-256-GCM.
2. `POST /api/v1/vault/sends` with `ciphertext` and `iv` (base64url without padding) and the settings. The link is `/send/{id}#{key}`, with the key as base64url.

For a file, encrypt `{"file": {"name": "…", "type": "…", "size": …}}` instead, and the file under the same key with an IV of its own. Send `"type": "file"` and `file_size`, then `PUT /api/v1/vault/sends/{id}/file` with the file's IV and its ciphertext.

All routes are in the [REST API](api.md#vault), the agents' tools in [MCP](mcp.md#vault), and `beacon vault` in the [command line](cli.md).
