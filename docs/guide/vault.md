# The vault

Beacon's vault keeps a team's passwords, keys and service secrets, in personal vaults and shared collections.

## In the console {#in-the-console}

**Vault › Items** lists the items you may see:

- **Filters**: all items, favourites, the archive, the trash, each type, your folders, your own vault and the collections. **+** beside **Folders** or **Collections** adds one.
- **A chosen collection**: how many members it has, beside its name, opens its name, members, permissions and agents.
- **The list**: copy an item's username, password and TOTP code, and sort by name, collection or last edit.
- **The open item**: its fields to copy or show, websites, [passkeys](#passkeys) and attachments. Below them, **Access** (who can see it, and the agents that may use it) and **Activity** unfold.

**New item** opens the form; choose the type at its top. ⌘ K finds an item by name.

The other pages:

- **Send**, **Generator** and **Reports**.
- **Import**, beside **New item**.
- **Domain rules** ([equivalent domains](#matching)), **Emergency access** and **Export**, in **Personal settings**.
- **Settings**, for owners: the exposed-password and two-step login checks, the Have I Been Pwned API key, the hosts API credentials may reach, the limits of attachments and file Sends, and the vault's admins.

The vault is open for as long as you are signed in to the console. An item with **Ask for my password each time** switched on (a *reprompt* item) asks for your password whenever you show or copy a secret of it. Every export asks for it too.

## Fill from your browser {#browser}

Beacon's browser extension works in Chrome, Edge and Firefox, and talks only to your Beacon. Its source is in `contrib/browser-extension`.

### Install {#browser-install}

Each [release](https://github.com/openlinkos/beacon/releases) carries the extension zipped for Chrome and Edge (`beacon-extension_VERSION_chrome.zip`) and for Firefox (`beacon-extension_VERSION_firefox.zip`). Both are listed in the release's signed `SHA256SUMS`, so check them as you would the binaries ([Install](../self-hosting/install.md#without-docker)).

- **Chrome and Edge**: unzip it, open `chrome://extensions` (`edge://extensions`), switch on **Developer mode**, choose **Load unpacked** and pick the unzipped folder.
- **Firefox**: open `about:debugging#/runtime/this-firefox`, choose **Load Temporary Add-on** and pick the zip. A temporary add-on goes when Firefox closes; to keep it, sign the zip for your own use on addons.mozilla.org ("On your own").

To build it from a checkout instead, you need Node.js and pnpm:

```sh
sh scripts/build-extension.sh   # contrib/browser-extension/dist/chrome, dist/firefox and the two zips
```

### Connect {#browser-connect}

1. **Enter your Beacon's address** in the extension's settings, such as `https://beacon.example.com`. Allow the extension to reach it when the browser asks.
2. **Choose Connect.** A tab opens Beacon's **Connect a browser extension** page. Sign in if needed, check it names the extension you started from, and choose **Connect**. An old sign-in asks for your password again.
3. **Check**: the tab closes and the extension shows whom it is connected as.

**My account › Browser extensions** lists connected extensions. **Disconnect**, there or in the extension's settings, ends one at once.

### Use {#browser-use}

- **The toolbar button** (Ctrl+Shift+Y, ⌘⇧Y on a Mac) lists the page's logins and searches all yours. Each has buttons to copy the username, password or TOTP code, and **Fill**. Copies are cleared from the clipboard after 30 seconds, whatever it then holds.
- **Fill** fills the username and password, never submitting the form. It asks first on a page that is not `https://`, or for a login not saved for that site. It fills the page and same-origin frames only, never another site's frame. A login's [linked fields](#items) help on sites with odd fields.
- **Ctrl+Shift+L** (⌘⇧L) fills at once when the page has exactly one login; otherwise it opens the list. Change both keys in the browser's extension shortcut settings.

These are off at first; switch them on in the extension's settings:

- **The Beacon icon in login fields.** The extension reads the pages you open to find login forms, so the browser asks for access to all sites.
- **Filling when a page loads**. When a page shows a password field, the extension fills the login, without submitting, only when all hold:
  - the page is `https://` and the form is not in a frame;
  - Beacon has exactly one login for the page, saved for its very host (not just its base or an [equivalent domain](#matching));
  - you may see its password, and it does not ask for your password every time;
  - you entered your Beacon password in the extension within 15 minutes;
  - you have not started typing in the form.

  A compromised site could hide the form and read what is filled. Each fill is recorded.
- **Offers to save and update logins.** After you sign in to a site, a bar offers:
  - **Save**, into your own vault, when Beacon has no login for that username there;
  - **Update**, when you signed in with another password or changed it;
  - **Never for this site**, listed in the settings and undoable.

  Nothing is saved until you click. On a sign-in form, the extension asks Beacon whether the password differs from the saved one. Beacon answers only yes or no, within 15 minutes of a sign-in or password re-entry; without an answer, nothing is offered. Logins that ask for your password every time are changed in the console only.
- **Passkeys** (**Offer Beacon when a site asks for a passkey**). When a site makes or asks for a passkey, a small window offers Beacon or the browser's own passkey or security key ([Passkeys](#passkeys)).

**Scan the page for a QR code**, at the foot of the toolbar list, reads the QR code a site shows for two-step sign-in:

1. **Scan.** The extension reads the tab's picture in the browser; the picture never leaves it.
2. **Keep the secret.** For an `otpauth://totp/` address, choose **Keep it here** for a login of the page you may change, or **Replace** its secret. Only the address goes to Beacon.
3. **Finish on the site.** For a few minutes the popup shows the current code, with **Copy code**. Each code shown is recorded as a copy.

When a password needs your sign-in again (after 15 minutes), or for a reprompt item, the extension asks for your Beacon password in its own window, never in the page.

### How addresses match {#matching}

A login's addresses match the page by their match type:

| Match | The page matches when |
| --- | --- |
| `domain` (the default) | it has the same base domain: `https://example.com` matches `https://login.example.com/sign-in`, whatever the scheme, the port or the path |
| `host` | it has the same host name and port (the port when it is not the scheme's own) |
| `starts_with` | its address starts with the login's |
| `exact` | its address is the login's |
| `regex` | its address matches the login's, a case-insensitive regular expression (RE2) |
| `never` | never |

The **base domain** is a host's registrable part by the [Public Suffix List](https://publicsuffix.org), its private section included: `alice.github.io` and `bob.github.io` are two sites, `example.co.uk` is one. The list comes with each release. An IP address, a one-label name such as `localhost` or a name the list cannot read is its own base domain.

**Equivalent domains** make several base domains one site for `domain` matching: a login saved for `google.com` is offered on `youtube.com`.

- Bitwarden's well-known groups are built in: Google, Apple, Microsoft, Amazon's and eBay's countries, and some forty more.
- Under **Personal settings › Domain rules**, each person excludes built-in groups and adds their own: at most 100 groups, of 2 to 50 domains each.
- The rules are each person's own and apply wherever Beacon matches their logins, the extension included.

### What the extension may do {#browser-security}

The extension holds a **device credential** of its own, not your password or a console session. It reaches only your logins, never archived ones.

- **It reads** their names, usernames and addresses. When you copy or fill, it reads one login's password or TOTP code, and its linked fields. Never notes, other custom fields, password history or other item types.
- **It writes** only when you click: a new login in your own vault (never in a collection), or a new password on a login you may edit, the old one kept in history. Also a TOTP secret read from a QR code, into a login you may edit; and with passkeys on, a passkey Beacon makes or a sign-in Beacon signs. The extension never holds a private key.
- **It is recorded**: every copy, fill and write, in the item's history and the audit log, as `extension`.
- **It lasts** 30 days after its last use, and ends when you change or reset your password, sign out everywhere, or an owner disables your account.
- **Connecting** needs your approval in a signed-in console, delivered only to the tab the extension opened ([Security](../self-hosting/security.md#browser-extension)).

**What it sends.** The extension sends your Beacon the address of the page you ask about, without its fragment. With filling when a page loads, it sends every `https` page that shows a password field. With passkeys, it sends every site that asks for one. A proxy in front of Beacon may log them.

**A recent sign-in.** Revealing a password or TOTP code from the extension needs a sign-in or your password in it within 15 minutes. With the save offers on, it keeps what you submit in a sign-in form in browser memory for two minutes at most, out of pages' reach. The password goes to Beacon only to compare with a saved one, or when you click Save or Update.

## What it holds {#items}

| Type | Fields (secrets in bold) |
| --- | --- |
| Login | username, **password**, **TOTP** (a base32 secret or an `otpauth://` URI), addresses with how a browser matches them (`domain`, `host`, `starts_with`, `exact`, `regex`, `never`), [passkeys](#passkeys) (each a site's and an account's, its **private key** never shown) |
| Secure note | the note |
| Card | cardholder, brand, **number**, expiry month and year, **security code** |
| Identity | title, names, address, company, email, phone, username, **social security number**, **passport number**, **licence number** |
| SSH key | **private key**, public key, fingerprint; Beacon can generate an Ed25519 pair |
| API credential | an HTTPS endpoint, method and header name, and the **secret** sent in that header |

Every item also has a name, notes, custom fields (text, **hidden**, checkbox or, on a login, linked) and its last five passwords with when each was replaced. **Ask for my password each time**, on the form, makes it a reprompt item; turning it off asks for your password too (the API answers `vault.password_wrong` without it). Folders and favourites are each person's own, also for shared items.

A **linked field** ties a field on the site's page to the login's username or password, for sites with odd field names. It matches the field's `id`, `name`, label or placeholder, whatever the case. A prefix (`id=`, `name=`, `label=` or `placeholder=`) matches only that one: `id=j_password`.

Lists show names and summaries, never secrets. Revealing a secret in an open item is recorded.

## Passkeys {#passkeys}

A login can keep passkeys (FIDO2, WebAuthn). Beacon is their authenticator and keeps each private key. The [extension](#browser-use) answers sites with it, so one passkey works in any browser connected to your Beacon. A private key leaves Beacon only in a password-protected export.

- **Saving.** With passkeys on in the extension, a site making a passkey opens a window: **Save to Beacon**, **Use the browser's own** passkey or security key, or **Cancel**. Beacon saves it in a new login of yours (named after the site, with the account and the page's address), or in a login of yours for the site that you may edit.
- **The key.** Beacon makes an ES256 key pair and seals the private key like any item secret. The site gets the public key, with a `none` attestation and Beacon's AAGUID, `6d094b3d-4673-465d-8f5a-7ca3d2f4a387`. When the site names a passkey Beacon already keeps, the window says so, and **OK, tell the site** answers as an authenticator does (`InvalidStateError`).
- **Signing in.** The window lists the site's passkeys you may use, and Beacon signs with the one you choose. With none in Beacon, the browser's own answers at once.
- **Only for the page's site.** The relying party must be the page's host or a registrable domain above it (`example.com` for `login.example.com`, never `github.io` for `alice.github.io`). The page must be `https` (`http` on `localhost`).
- **What it asks.** Making or using a passkey needs a sign-in or your password within 15 minutes, in the console as in the extension, and your password every time for a reprompt login.
- **The record.** Each use is recorded before the signature leaves Beacon (`vault.passkey.sign`, with the site when the login is shared). Making and deleting one are recorded as changes of the login.
- **Who.** `view`, `edit` or `manage` may sign in with a login's passkeys; `edit` makes and deletes them. Agents never sign with or make a passkey; a `read` grant shows passkeys, never their keys.
- **In the console**, an open login lists its passkeys by site, account and date. **Delete** removes one with its private key (remove it from the site too). No answer carries a private key, and a clone leaves passkeys out.

[Import and export](#import-export) carry them as Bitwarden's `fido2Credentials`.

## Attachments {#attachments}

Any item can hold files:

- **A file** is at most 100 MiB, or `credentials.attachment_max_mib` (up to 4096).
- **An item** holds at most 100 files.
- **A vault** can be capped in all with `credentials.attachment_vault_max_mib`: each person's own vault, with their [Sends](#send)' files, and the shared collections together.

| Permission on the item | May |
| --- | --- |
| `view_without_secrets` | see each file's name, size, and who uploaded it when |
| `view` | also download it, as a reveal: the password every time for a reprompt item |
| `edit` | also upload and delete files, while the item is out of the trash |

Uploads, downloads and deletions are in the audit log and the item's history. Agents never reach attachments, whatever their grant.

Files are encrypted, each under its own 256-bit key, in 64 KiB chunks sealed with AES-256-GCM. A file changed, cut off or swapped is refused on download.

Files are in `<data-dir>/vault-attachments/`, a directory per item; back them up with the database, which holds their keys ([Backup and restore](../self-hosting/backup.md)). A file stays while its item is in the trash, and goes when the item is deleted for good.

## Share items {#sharing}

An item lives in its creator's personal vault, which nobody else can see (owners included), or in one or more collections. A personal item can move into collections; a shared item stays shared ([clone it](#clone) for a personal copy). **Assign to collections**, in an item's **…** menu, adds or removes collections you may edit without editing the item; the list does it for [several items](#organise).

Owners create and manage all collections, and so do the vault's admins. Admins are the people and groups in **Vault › Settings**, under **Vault admins** (`credentials.admins`: `alice`, or `group:security`). They need not be Beacon's owners, and may export all collections. Only owners change the vault's settings.

Each member of a collection, a person or a group, has a permission:

| Permission | May |
| --- | --- |
| `view_without_secrets` | see the items without their secrets, and send an API credential's request |
| `view` | also reveal and copy secrets and see TOTP codes |
| `edit` | also add, change, trash and restore items, and move them in or out of the collection |
| `manage` | also delete items for good, rename the collection, change its members, delete it, and grant it or its items to agents |

Each permission includes the one before it. On a shared item, a person has the strongest permission their collections give. Folders and favourites need only that they see the item.

**Nesting.** `Ops/Databases` sits under `Ops` in the filters, or shows its whole name when you are not in `Ops`.

- Choosing `Ops` also lists the items of the collections under it you are in (`GET /api/v1/vault/items?collection=…&nested=true`).
- Nesting is only by name: each collection keeps its own members, so `manage` on `Ops` gives nothing in `Ops/Databases`.
- Renaming `Ops` offers to rename the collections under it you manage, each recorded as its own change.

## Authorise an agent to use items {#agents}

An agent gets nothing until someone with `manage` grants it an item (under **Access** in the open item) or a whole collection (under **Agents** in the open collection). Choose the agent, what it may do and for how long, at most 365 days, then **Give access**:

- **Use without seeing** (`use`): the agent may send an API credential's request. Beacon puts the secret in the header, calls the item's endpoint with its method (adding the agent's path and query), and returns the answer with the secret taken out.
- **Read the secrets** (`read`): the agent may also read the item whole, giving a reason that is recorded before the secret is unsealed.

A grant works only while the agent holds `secrets:use` (every preset has it, whatever the owner's role; a custom agent must choose it). Its owner must also see the item, and its secrets for `read`. A demoted owner, a lost group collection or an expired grant ends access at the next request. Trashed items are out of every agent's reach.

Agents use the MCP tools [`list_secrets`, `use_secret` and `read_secret`](../reference/mcp.md#vault) or the same [REST API](../reference/api.md#vault) operations. A refusal is one of:

- `vault.use_only`: the item is granted for use only. A read needs a `read` grant, and an owner who sees the item's secrets.
- `vault.not_found`: no grant covers the item, or there is no such item. The answer is the same for both.

An API credential's endpoint must be on a host in `credentials.allowed_hosts` when that list is set. It is never a loopback, private or link-local address.

## Organise items {#organise}

**Trash.** A deleted item can be restored from the trash for 30 days; then Beacon deletes it for good, with its grants and attachments. Someone with `manage` can delete it for good sooner. `beacon vault purge` runs the same sweep on the host.

**Folders** are each person's own, and nest by name:

- `Work/Clients` sits inside `Work` when you have a folder `Work`; otherwise it shows its whole name.
- **Add a folder inside**, in a folder's menu, makes one inside it. Renaming `Work` to `Job` makes `Work/Clients` `Job/Clients`.
- Deleting a folder leaves its items unfiled, and its sub-folders under their whole names.
- A name has at most 10 levels of up to 100 characters, and 400 characters in all.

**Archive**, in an item's **…** menu or for several items, takes an item out of your list, folder counts, search and the extension's suggestions, without trashing it. The **Archive** filter lists it; **Unarchive** brings it back. It is yours alone: it hides nothing from others and changes nothing for agents. Each archive and unarchive is in the item's history.

**Several items at once.** Tick them, or the box above the list for all it shows (its filter and search). The bar over the list then:

- moves them to a folder;
- assigns them to collections, or takes them out;
- archives them, or in the archive, unarchives them;
- moves them to the trash; in the trash, restores them or deletes them for good.

Each item is checked as if alone. A folder or the archive needs only that you see it. Collections need `edit` on the item and in each collection it joins or leaves, and a shared item keeps at least one. The trash needs `edit`, deleting for good `manage`. Items you may not change are listed with the reason.

## Clone an item {#clone}

**Clone**, in an item's **…** menu, copies it into your own vault or a collection you may edit. It is named "Name - Clone", in the item's folder, unless you change them.

- The copy holds what you may see. Secrets come only with `view`, `edit` or `manage`, and need your password for a reprompt item.
- Attachments and passkeys stay with the original; the password history starts afresh.
- Both items record the clone.
- Items in the trash or seen through emergency access cannot be cloned. Agents and the extension cannot clone.

## Generator {#generator}

The generator makes:

- **passwords** of 5 to 128 characters: upper and lower case, digits and symbols, avoiding look-alikes, with minimum digits and symbols;
- **passphrases** of 3 to 20 words from the EFF large word list, with a separator, capitals and a number;
- **usernames**: a random word (capitalised, with four digits, if you like); your address with `+` and eight random characters before the `@` (`name+k3x9q2mf@example.com`), for a mailbox with plus addressing; or eight random characters at a catch-all domain of yours (`k3x9q2mf@example.com`).

**Forwarded email aliases.** A username can be a new alias at SimpleLogin, addy.io, Firefox Relay, Fastmail (masked email) or Forward Email:

1. **Save your API token** under **Forwarding services** on the generator page, with your domain for addy.io and Forward Email. It is encrypted and not shown again; replace or remove it there.
2. **Choose Create an alias.** Beacon's server asks the service for a new address described as `Generated by Beacon for example.com`. The site is the login's first address on the item form, or the website you give on the generator page.

Only the services' hosted APIs are supported, not self-hosted SimpleLogin or addy.io. Each alias is audited with the service, never the site or the token. An error says what the service said (`vault.forwarder`).

Through the API, for people only: `username_type` `forwarded` with `forwarder` and `website` on `POST /api/v1/vault/generate`, and `forwarders` in `PATCH /api/v1/vault/preferences`.

**Generator history** holds the last 20 values you copied or used, with when, in the tab's session storage. They never reach Beacon, and closing the tab clears them. **Clear history** empties it.

**TOTP.** A login gives its current code and seconds left (RFC 6238; SHA-1, SHA-256 or SHA-512; 6 to 10 digits; any period). People with `view` see it; an agent with a `read` grant gets it with `read_secret`.

To fill the TOTP field from a site's QR code, paste or drop a picture of it, or choose **Read a QR code**. The browser reads it and never sends it to Beacon. The extension's **Scan the page for a QR code** reads it from the tab ([Use](#browser-use)).

## Send {#send}

A Send shares a text or a file by link, with:

- an expiry, and a deletion date at most 31 days away;
- a maximum number of views, and an optional password;
- whether to show who sent it and, for a text, whether to hide it until the recipient chooses **Show the text**;
- a private note only you see, in your list of Sends. It never reaches the recipient or the audit log.

The browser encrypts the content with AES-256-GCM, under a random key only in the link's fragment (`/send/{id}#key`). Browsers never send the fragment, so Beacon cannot read the text, the file or the file's name.

Showing a text counts a view. Each download of a file counts a view. A disabled, expired or used-up Send says it is no longer available, and Beacon deletes it with its file after the deletion date.

**Edit**, in a Send's menu, changes its settings but not its content. Each change is recorded.

**Copy link** copies the link again, only in the browser that made the Send. The link cannot be recovered from another browser, after clearing site data, or for a Send made by an older version, and Beacon cannot rebuild it.

A file is at most 100 MiB, or `credentials.send_file_max_mib` (up to 4096, under **Vault › Settings**). It counts towards `credentials.attachment_vault_max_mib` with the sender's attachments. The browser encrypts and decrypts the whole file in memory. Encrypted files are in `<data-dir>/vault-sends/`; a file Send whose upload never finished is deleted a day later.

The protocol, for other clients:

1. **Encrypt.** Make a 32-byte key and a 12-byte IV with a cryptographic random generator. Encrypt the UTF-8 JSON `{"text": "…"}` with AES-256-GCM (16-byte tag, no additional data).
2. **Create.** `POST /api/v1/vault/sends` with `ciphertext`, `iv` (base64url without padding) and the settings. The answer's `id` and the key make the link `/send/{id}#{base64url key}`.
3. **Keep the link's key (optional).** The console sends `link_key` with `PATCH /api/v1/vault/sends/{id}`: the key wrapped under its browser's key, as `v1.{that key's id}.{base64url of a 12-byte IV and the AES-256-GCM ciphertext}`. The additional data is `beacon/send-link/v1`, a zero byte and the Send's `id`. Beacon keeps it as it is (at most 256 base64url characters and dots); another client may keep its own or none.
4. **Open.** The recipient's page reads the key from the fragment, calls `POST /api/v1/vault/sends/{id}/access` (with `password` if asked for), and decrypts `ciphertext` with `iv`.

For a file:

- Step 1 encrypts `{"file": {"name": "…", "type": "…", "size": …}}`, and the file under the same key with a new IV. The encrypted file is that IV, then the ciphertext and its tag.
- Step 2 adds `"type": "file"` and `file_size`, the encrypted length. `PUT /api/v1/vault/sends/{id}/file` then uploads it; the link opens once all of it has arrived.
- In step 4, `access` answers the name and size without counting a view. `POST /api/v1/vault/sends/{id}/access/file` (with `password` if asked for) answers the encrypted file and counts one.

## Emergency access {#emergency-access}

Name a teammate as a **trusted emergency contact**, who can reach your personal vault when you cannot. **Personal settings › Emergency access** lists your contacts, and those who named you (**Designated as emergency contact**).

1. **Add emergency contact**: choose the person, a level and a wait of 1 to 90 days (7 by default). At most 20 contacts. Naming a contact, or changing one later, needs a sign-in or your password within 15 minutes.
2. **The contact accepts**, on the same page of their own console.
3. **The contact asks for access**, with a sign-in or their password within 15 minutes. You are told at once, in the console, in the alert chat, and by email with a confirmed address ([Security notices](people.md#security-notices)).
4. **Approve or reject.** Approving grants access now, and needs a sign-in or your password within 15 minutes; rejecting leaves them a contact who may ask again. Doing neither grants access when the wait runs out. The contact is emailed when you approve, and both of you when the wait runs out.

| Level | The contact may |
| --- | --- |
| **Can view** (`view`) | read your personal items: open them, reveal their secrets and TOTP codes, download their attachments, read what was done with them. Nothing changes them |
| **Can take over** (`takeover`) | also take them over: move every one of your personal items, those in the trash too, into their own vault or into a collection they may edit, giving their password. The items keep their content, history and attachments; your agents' grants on them end. From then on they are the contact's, or the collection's, and no longer yours |

- Opening the vault once access is granted, accepting, rejecting, revoking and removing ask for no password.
- You can revoke access or remove the contact at any time; a finished takeover stays done.
- Each look is recorded as emergency access. The vault they open is read-only.
- Shared collections are never reached, and agents get nothing this way. Owners see every relationship under **Everyone in the team**, which gives them no access.
- Removing an account deletes its personal vault and ends its emergency access, on both sides. To keep the items, have a contact take them over first. A new account of the same name gets nothing.

## Import and export {#import-export}

**Import** reads these into your own vault or a collection you may edit:

- Bitwarden JSON (unencrypted or password-protected), the zip Bitwarden exports with attachments, and CSV;
- 1Password CSV, the CSV of Chrome, Edge and the other Chromium browsers (Brave, Opera, Vivaldi, Arc), Firefox CSV and KeePass 2 XML;
- the other password managers' exports in [Import formats](../reference/import-formats.md).

Before anything changes, a preview shows the items of each type, the attachments, the folders and collections, and which records it cannot read and why. Folders are made by name. A file is at most 16 MiB, and a zip at most 12 MiB.

- **Attachments.** The files in Bitwarden's zip (`bitwarden_json`, the zip as it is) become attachments of their items, within an upload's limits: the largest file, the vault's room and 100 an item. When several items share a name and not all of them have files, which file is whose cannot be told: the preview lists those files as left out, with any file beyond the limits, and the rest comes in.
- **1Password's vaults.** A 1PUX imported into a collection brings each 1Password vault into a collection nested under it, `Team/Private` under `Team`. A collection of that name you may edit is used. If there is none and you are an owner or a vault admin, the import makes it, with the members of the collection chosen, and records it. For anyone else, the items of a vault without one go into the collection chosen. Into your own vault, the first tag is the folder.

**Export** writes your own vault, a collection you manage or, for owners and the vault's admins, all collections. The format is Bitwarden's JSON, unencrypted or protected with a password of at least 8 characters, or Bitwarden's CSV. Each export asks for your password and is recorded. Attachments are left out; download them from each item.

- **Passkeys** go as Bitwarden's `fido2Credentials`, with private keys (`keyValue`, PKCS #8), only in a password-protected file. Bitwarden's JSON brings them in with their counters. Beacon keeps ES256 passkeys only; another kind is left out, its login kept, and the preview says so.
- **All collections** exports every shared item with its collections. The JSON lists the collections and each item's `collectionIds`; the CSV names them in `collections`, joined by commas. Personal vaults are never in it. The alert chat is told too (`POST /api/v1/vault/export` with `organization: true`).
- **CSV** holds logins and secure notes only, not cards, identities or SSH keys. Every secret in it is readable: keep it safe and delete it when done.
  - A personal vault's file has Bitwarden's columns `folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp`. One of a collection or of all collections has `collections` in place of `folder` and `favorite`.
  - Custom fields are `name: value` lines (not linked fields), and addresses are joined by commas. An API credential is a login, its endpoint the address and its secret the password.

## Reports {#reports}

Reports look at the items whose secrets you may see:

- **Weak passwords**: passwords easily guessed with a dictionary and common patterns (a score of 0 to 2 of 4), counting the username, name and addresses as known words;
- **Reused passwords**: passwords more than one item shares;
- **Unsecured websites**: login addresses that are `http://`;
- **Old passwords**: passwords not changed for a year (or the days asked for);
- **Exposed passwords**: passwords in known breaches, by the Have I Been Pwned range API, only when an owner switches on `credentials.exposed_password_check`. Only the first five hex digits of each password's SHA-1 leave Beacon, and the answers are padded.
- **Inactive two-step login**: logins without a TOTP secret, for sites that offer two-step login with an authenticator app. The sites are [2fa.directory](https://2fa.directory)'s list, matched by host or base domain. Only when an owner switches on `credentials.two_factor_directory_check`: Beacon fetches the whole list at most daily, so nothing of the vault leaves.

**Data breach** checks one email address or username against Have I Been Pwned. It shows the breaches it was in, with what each exposed, and lists your logins for those sites under that account whose password is older than the breach: change those first.

- An owner saves the Have I Been Pwned API key in **Vault › Settings** (`hibp_api_key`).
- Only the account leaves Beacon. The audit records the check without the account (`POST /api/v1/vault/reports/breaches`).

## Security {#security}

- **The server can decrypt.** Items are sealed with AES-256-GCM under a key derived from `<data-dir>/master.key`, so a database copy alone reveals nothing. Beacon holds the key: protect `master.key` and the host as you would the secrets. Send is the exception: its key never reaches Beacon.
- **Who may do what is signed.** Items, collections and grants sit under a signed head, anchored in `<data-dir>/team-credentials/epochs`. Editing or rolling back the database cannot widen anyone's access; the vault refuses to serve until it is restored ([Backup and restore](../self-hosting/backup.md)).
- **Some acts need a recent sign-in**, or the password again within 15 minutes: granting to an agent, making or using a site's passkey, naming or changing an emergency contact, asking for or approving emergency access, and revealing a secret from the browser extension. The 15 minutes are fixed.
- **Some acts need the password every time**: revealing a secret of a reprompt item, turning reprompt off, exporting, and taking over a vault. After five wrong passwords, Beacon takes none for 15 minutes.
- **Recorded before released.** The audit log holds every reveal (its field, whether copied, `via extension` from the browser), agents' reads with their reasons, uses, TOTP codes, passkey signatures, attachment downloads, exports, imports, grants, emergency access and every change. Secret values never appear in logs, errors or audit details.
- **Names stay with who sees the item.** The audit log names a personal item, a folder or a Send by its id alone; entries of v0.3.0-rc.63 and earlier may have the name, which only its owner is shown. An entry about a shared item has its name, its file's or its passkey's site, for whoever sees the item.
- **Echoed to the chat.** The alert chat hears of changes to shared items, agents' uses and reads, and emergency access (who asked, approved, rejected or took over, never an item). Personal items stay out of it: an agent's grant on one says only *a personal item*.
- **No policies.** Owners set no rules on personal vaults, Send, item types or the generator.
- **Limits.** Per person or agent, 60 reveals in ten minutes and 120 uses a minute. Send links take 60 opens a minute per address, and ten wrong passwords in ten minutes per Send.

## From team credentials {#migration}

Earlier versions' team credentials become vault items on the first start, keeping their ids:

| Before | After |
| --- | --- |
| API credentials and tokens | API credentials |
| Passwords and database credentials | Logins |
| SSH keys | SSH keys |
| Notes | Secure notes |

Each goes into a collection named after its old vault (`Team credentials` when it had none), which owners manage. Its grants become grants on the item, in the mode its old policy allowed.

## Command line {#cli}

On the host, you can import a file into a collection, export a collection password-protected and run the purge ([CLI reference](../reference/cli.md)):

```sh
beacon vault import -collection Ops -format bitwarden_json export.json
beacon vault export -collection Ops -password-file /root/export-password -out ops.json
beacon vault purge
```

The command line never reaches people's personal vaults.
