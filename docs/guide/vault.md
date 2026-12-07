# The vault

Beacon's vault keeps a team's passwords, keys and service secrets: each person has a personal vault, and shared collections give people and groups the access they need. Agents get grants on items or collections and can use an API credential in a request without ever seeing it. Every reveal, copy, use, export and grant is recorded in the audit log before the secret leaves the vault.

The model follows Bitwarden's, so a team that keeps its passwords in Vaultwarden or Bitwarden finds the same items, attachments, collections, Send links, emergency access, imports and exports.

## In the console {#in-the-console}

**Vault › Items** is laid out as Bitwarden's web vault: filters on the left (all items, favourites, the archive, the trash, each type, your folders and the collections), the list in the middle, each item with its username and where it lives (**My vault** or its collections, so that items of one name are told apart), its username, password and TOTP code a click away, and the open item on the right. The list sorts by its columns, name, where it lives or when it was last edited, a second click turning the order round, and your browser remembers the choice. There you copy or show each field, watch the TOTP code count down, open a website, see a login's [passkeys](#passkeys), upload, download and delete its attachments (or drop files on it), see who can see the item and which agents have it, and read what was done with it. **New item** asks for the type first; the password field has the generator beside it. When a secret needs your password again, the console asks for it and carries on.

**Collections** lists the collections you are in, with their members, permissions and agents. **Send** (texts and files), **Emergency access** and **Reports** are the pages of the same names, and **Tools** holds the generator, import, export and the domain rules ([equivalent domains](#matching)), as in Bitwarden; an owner switches the exposed-password check on, and sets the hosts API credentials may go to and the limits of attachments and file Sends, under **Tools › Settings**. ⌘ K finds an item by name.

### Locking {#lock}

As Bitwarden's vault timeout, the vault in the console locks after a time without activity: 1, 5, 15 (the default) or 30 minutes, 1 or 4 hours, or only when the browser restarts, as you choose under **My account › Vault**. There is no "never". Activity is what you do anywhere in the console, in any of its tabs: moving the mouse, typing, scrolling. **Lock** on the items page, or **Lock now** under **My account › Vault**, locks it at once, and a lock beside **Items** in the sidebar shows that it is locked.

While it is locked, every vault page shows the lock screen in its place, so the page goes with whatever it showed or held; the rest of the console keeps working. Unlocking takes your password, and your code with two-factor sign-in, under a sign-in's limits; or, with a passkey or a security key on your account ([Passkeys and security keys](people.md#passkeys)), **Unlock with a passkey**, which asks the key to verify you by fingerprint, face or the device's PIN, as Bitwarden unlocks with biometrics. Signing in unlocks it too.

Beacon keeps the lock itself. The unlock is on your console session, bound to a cookie of this browser that has no expiry, which the browser drops when it restarts. Revealing or copying a secret, a TOTP code, downloading a file, cloning with secrets and exporting answer `vault.locked` while it is locked, and once the time has passed without activity, whatever the page did. A timeout made shorter counts at once; a longer one only from your next activity, so it never opens a vault that has locked. The browser extension keeps its own rule ([What the extension may do](#browser-security)).

## Fill from your browser {#browser}

Beacon's browser extension fills your logins into web pages, as Bitwarden's does: it lists the logins saved for the page you are on, copies a username, a password or a TOTP code, fills the login form when you ask, offers to save a new login or update a changed password after you sign in, saves and uses [passkeys](#passkeys) kept in Beacon, and reads a site's TOTP QR code from the page. It is in the repository (`contrib/browser-extension`), works in Chrome, Edge and Firefox, and talks only to your Beacon.

### Install {#browser-install}

Build it from a checkout of the repository, with Node.js and pnpm as for the console (the build uses the console's own toolchain and adds no dependency):

```sh
sh scripts/build-extension.sh   # contrib/browser-extension/dist/chrome, dist/firefox and the two zips
```

- **Chrome and Edge**: open `chrome://extensions` (`edge://extensions`), switch on **Developer mode**, choose **Load unpacked** and pick `contrib/browser-extension/dist/chrome` (or the unzipped folder).
- **Firefox**: open `about:debugging#/runtime/this-firefox`, choose **Load Temporary Add-on** and pick `manifest.json` in `contrib/browser-extension/dist/firefox`. A temporary add-on goes when Firefox closes; to keep it, sign the zip for your own use on addons.mozilla.org ("On your own").

### Connect {#browser-connect}

1. In the extension's settings, enter the address you open Beacon at, such as `https://beacon.example.com`, and allow the extension to reach it when the browser asks.
2. Choose **Connect**. A tab opens Beacon's **Connect a browser extension** page; sign in if you have to, check that it names the extension you just started from, and choose **Connect**. Beacon asks for your password again when your sign-in is older than the recent sign-in window.
3. The tab closes and the extension shows whom it is connected as.

**My account › Browser extensions** lists the extensions connected to your vault, with where they were connected from and when they were last used; they are among your **Sessions** too. **Disconnect** ends one at once; so does **Disconnect** in the extension's settings.

### Use {#browser-use}

- **The toolbar button** (Ctrl+Shift+Y, ⌘⇧Y on a Mac) lists the logins saved for the page, and a search over all your logins. Each has buttons to copy the username, the password or the TOTP code, and **Fill**. What you copy is cleared from the clipboard 30 seconds later, whatever it then holds.
- **Fill** puts the username and the password in the page's login form; it never submits the form. Before filling a page that is not `https://`, or a login that is not saved for the page (one you found by searching), the extension asks first. It fills only the page itself and frames of the same origin, never a frame from another site. A login's [linked fields](#items) say which of the page's fields take its username and password, for sites whose fields the extension would otherwise miss.
- **Ctrl+Shift+L** (⌘⇧L) fills the page's login at once when exactly one is saved for it; otherwise it opens the list to choose from. The browser's extension shortcut settings change both keys.
- **Filling when a page loads** (Bitwarden's "autofill on page load") is off at first, and switched on in the settings as the icon is. Then, once a page shows a password field, the extension fills the login without submitting it, but only when all of these hold: the page is `https://` and the form is in the page itself, never a frame; Beacon has exactly one login for the page, and it is saved for the page's very host (not only its base domain or an [equivalent domain](#matching)); your permission shows its password; it does not ask for your password every time; your Beacon password was entered in the extension within the last 15 minutes; and you have not started typing in the form. Otherwise nothing happens and nothing is asked. As Bitwarden warns, a compromised or untrusted site can exploit it: a page could hide the form and read what is filled without your noticing. Each fill is recorded as any other is.
- **The Beacon icon in login fields** is off at first: switching it on in the settings lets the extension read the pages you open to find login forms (the browser asks to allow it on all sites). Clicking the icon offers the logins saved for that page, never others.
- **Offers to save and update logins** are off at first too, and switched on in the settings the same way. After you sign in to a site, a bar at the top of the page offers to **Save** the login in your own vault when Beacon has none for that username there, or to **Update** its password when you signed in with another one or changed it on the site, as Bitwarden's does. Nothing is saved until you click the bar; close it to leave things as they are, or choose **Never for this site**, which the settings list and can undo. To tell a changed password at sign-in, the extension asks Beacon whether the password you typed differs from the saved one: Beacon answers yes or no, only within 15 minutes of your sign-in or of your password entered again, never for a login that asks for your password every time, and the extension offers nothing when it cannot ask. A change-password form says so itself. Logins that ask for your password every time are changed in the console, never from the bar.

- **Passkeys** are off at first, and switched on in the settings as the icon is (**Offer Beacon when a site asks for a passkey**). Then, when a site makes a passkey or asks for one, a small window of the extension's offers to save it to Beacon or sign in with one Beacon keeps, or to use the browser's own passkey or security key ([Passkeys](#passkeys)).
- **Scan the page for a QR code**, at the foot of the toolbar button's list, reads the QR code a site shows when you turn on two-step sign-in. The extension captures what the tab shows, reads the code in the browser, and when it holds an `otpauth://totp/` address, offers to keep it in a login saved for the page that you may change (**Keep it here**, or **Replace** a secret it already has). The picture never leaves the browser; only the address goes to Beacon, when you click. Once it is kept, the popup shows the login's current code with **Copy code** and the seconds it has left, and the next code when it runs out, for a few minutes: enter it on the site to finish. Each code shown is recorded as a copy in the login's history.

When a password needs your sign-in again (after 15 minutes) or the item asks for your password every time ("reprompt"), the extension asks for your Beacon password in its own window, never in the page.

### How addresses match {#matching}

A login's addresses match the page by their match type, as in Bitwarden:

| Match | The page matches when |
| --- | --- |
| `domain` (the default) | it has the same base domain: `https://example.com` matches `https://login.example.com/sign-in`, whatever the scheme, the port or the path |
| `host` | it has the same host name and port (the port when it is not the scheme's own) |
| `starts_with` | its address starts with the login's |
| `exact` | its address is the login's |
| `regex` | its address matches the login's, a case-insensitive regular expression (RE2) |
| `never` | never |

The base domain is a host name's registrable part by the [Public Suffix List](https://publicsuffix.org), as Bitwarden reads it: its ICANN section (`example.co.uk`, `example.com.au`) and its private one, where hosting platforms give each customer a name under their own (`alice.github.io` and `bob.github.io` are two sites, as are two buckets under `s3.amazonaws.com`). The list comes with Beacon and is as new as the release. An IP address, a name of one label such as `localhost`, or a name the list cannot read is its own base domain.

**Equivalent domains** make several base domains one site, as Bitwarden's domain rules do: a login whose address matches by `domain` (the default) also matches a page on any domain of its group, so a login saved for `google.com` is offered on `youtube.com`. The other match types never use them. Beacon has Bitwarden's well-known groups built in (Google, Apple, Microsoft, Amazon's and eBay's countries, and some forty more); under **Vault › Tools › Domain rules** each person excludes any of them and adds groups of their own, each of 2 to 50 domains (kept as base domains), at most 100. They are each person's own, and hold wherever Beacon matches that person's logins to a page, the browser extension included. They sit under the vault's signed head, as who may do what does, since they decide on which sites a login is offered.

### What the extension may do {#browser-security}

The extension holds a **device credential** of its own, not your password or a console session. It acts for you and reaches only your logins, never those you archived: their names, usernames and addresses, and one login's password or current TOTP code when you copy or fill it, with its linked fields (which hold no secret) when it fills the password; never notes, the other custom fields, password history or other item types. Every copy and fill is in the item's history and the audit log, with `extension` as the way it came. When you click **Save** or **Update** on its bar, it may also save a login in your own vault (never in a collection, never another type) or change the password of a login you may edit, keeping the old one in the history; when you keep a TOTP secret it read from a QR code, put that in a login you may edit; and, with passkeys switched on, have Beacon make a passkey in a new login of your own or a login you may edit, and sign a site's sign-in with one, never holding its private key. These are recorded the same way, and are all it may write. The credential lasts 30 days after its last use, and ends with your sessions: when you change or reset your password, sign out everywhere, or an owner disables your account. Connecting needs your approval in a signed-in console, and the approval goes only to the browser tab the extension opened ([Security](../self-hosting/security.md#browser-extension)).

The extension sends the address of the page you ask about to your Beacon, to find its logins; it drops the address's fragment. With filling when a page loads switched on, it also sends the address of every `https` page that shows a password field; with passkeys switched on, the site of every page that asks for a passkey. A proxy in front of Beacon may log them.

Revealing a password or a TOTP code from the extension needs a sign-in or your password entered again in it within the last 15 minutes, its own rule beside the console's [lock](#lock). With the offers switched on, it keeps what you submit in a sign-in form in the browser's memory for two minutes at most, out of the pages' reach, and sends the password to Beacon only to compare it with a saved login's or when you click Save or Update.

## What it holds {#items}

| Type | Fields (secrets in bold) |
| --- | --- |
| Login | username, **password**, **TOTP** (a base32 secret or an `otpauth://` URI), addresses with how a browser matches them (`domain`, `host`, `starts_with`, `exact`, `regex`, `never`), [passkeys](#passkeys) (each a site's and an account's, its **private key** never shown) |
| Secure note | the note |
| Card | cardholder, brand, **number**, expiry month and year, **security code** |
| Identity | title, names, address, company, email, phone, username, **national insurance or social security number**, **passport number**, **licence number** |
| SSH key | **private key**, public key, fingerprint; Beacon can generate an Ed25519 pair |
| API credential | an HTTPS endpoint, method and header name, and the **secret** sent in that header |

Every item also has a name, notes, custom fields (text, **hidden**, yes/no or, on a login, linked), a password history (the last five passwords, with the date each was replaced), and whether it asks for the password again ("reprompt"). Each person keeps their own folders and favourites, also for shared items, as in Bitwarden.

A linked field, as Bitwarden's, names a field on the site's page and links it to the login's username or password: the browser extension fills that page field with it, for sites whose fields have odd names. The name matches the page field's `id`, `name`, label or placeholder, whatever the case, or only one of them when it starts with `id=`, `name=`, `label=` or `placeholder=` (`id=j_password`). It holds no secret of its own.

A list shows each item's name and summary (username, addresses, card brand and last four digits, fingerprint, endpoint, a login's passkeys by site and account), never a secret. Opening an item shows everything except its secrets; revealing it shows them, and is recorded.

## Passkeys {#passkeys}

A login keeps passkeys, as Bitwarden's do: the credentials (FIDO2, WebAuthn) a site lets you sign in with in place of a password. Beacon is their authenticator and keeps each private key; the [browser extension](#browser-use) answers the site's requests with it, so the same passkey signs you in from any browser connected to your Beacon. The private key never leaves Beacon, but in a password-protected export.

- **Saving one.** With **Offer Beacon when a site asks for a passkey** switched on in the extension's settings, a site that makes a passkey opens a small window of the extension's: **Save to Beacon**, in a new login in your own vault (named after the site, with the account's name and the page's address) or in a login of yours for the site that you may edit, chosen for you when one is saved under the same user name; **Use the browser's own** passkey or security key; or **Cancel**. When Beacon already keeps a passkey the site names as one it has, the window says so, and **OK, tell the site** answers the site as an authenticator does (`InvalidStateError`), so that it can say the passkey is set up. Beacon makes the key pair (ES256), keeps the private key sealed as the item's secrets are, and gives the site the public key, with an attestation of format `none` and Beacon's AAGUID, `6d094b3d-4673-465d-8f5a-7ca3d2f4a387`.
- **Signing in.** When a site asks for a passkey and Beacon keeps one for it that you may use, the window lists them: choose one and Beacon signs the site's challenge, or use the browser's own, or cancel. When Beacon has none for the site, the browser's own answers at once, as without the extension. Suggestions in the browser's own autofill, which a page asks for before you choose to sign in, stay the browser's.
- **Only for the page's site.** Beacon signs only for a site the page may sign in to: the passkey's relying party must be the page's host or a registrable domain above it (`example.com` for `login.example.com`, never `github.io` for `alice.github.io`), on an `https` page (`http` on `localhost`). Beacon writes the client data itself, with the page's address as the browser reports it to the extension, never as the page states it.
- **What it asks.** Saving or using a passkey asks what revealing a password asks: in the console, the vault unlocked; from the extension, a sign-in or your Beacon password entered in it within the last 15 minutes, and your password every time for a login that asks for it. Beacon then tells the site that you were present and verified. Each use is recorded before the signature leaves Beacon (`vault.passkey.sign`, with the site) and moves the passkey's counter on; making and deleting one are recorded as changes of the login.
- **Who may use it.** Whoever may reveal the login's secrets (`view`, `edit` or `manage`) may sign in with its passkeys, and `edit` makes and deletes them. Agents never sign with a passkey or make one; an agent's `read` grant shows a login's passkeys, never their keys.
- **In the console**, an open login lists its passkeys, by site, account and the day each was made, and **Delete** removes one with its private key (remove it from the site too). No answer carries a private key: not the console, the API or MCP, an agent's read, an emergency contact's look, nor a clone, which leaves passkeys out as Bitwarden's does.

[Import and export](#import-export) carry them as Bitwarden's `fido2Credentials`.

## Attachments {#attachments}

Any item can hold files of any type, as in Bitwarden: recovery codes, a signed contract, a key file. Each file is at most 100 MiB unless an owner sets `credentials.attachment_max_mib` (up to 4096), and `credentials.attachment_vault_max_mib` can cap what each person's own vault (with the files of their [Sends](#send)), and the shared collections together, hold in all. An item holds at most 100 files.

| Permission on the item | May |
| --- | --- |
| `view_without_secrets` | see each file's name, size, and who uploaded it when |
| `view` | also download it, as a reveal: with the vault unlocked, and the password every time for a reprompt item |
| `edit` | also upload and delete files, while the item is out of the trash |

Every upload, download and deletion is in the audit log and the item's history, a download before the file leaves Beacon. Agents never reach attachments, whatever their grant.

Each file is encrypted as it arrives, so neither an upload nor a download holds it in memory: it has a random 256-bit key of its own, sealed like the item's content and kept in the item's signed row with the file's name and size, and the file is a sequence of 64 KiB chunks, each sealed with AES-256-GCM under that key with its number and whether it is the last (the STREAM construction). A chunk changed, moved, dropped or cut off, or another file put in its place, is refused on download. The files are in `<data-dir>/vault-attachments/`, a directory per item, beside the database that holds their keys; back them up together ([Backup and restore](../self-hosting/backup.md)).

A file stays while its item is in the trash, and goes when the item is deleted for good. The hourly sweep also removes any file no item names, such as one whose upload was cut off.

## Personal vault and collections {#sharing}

An item lives either in its creator's personal vault, which nobody else can see (owners included), or in one or more collections. A personal item can be moved into collections; a shared item stays shared ([clone it](#clone) to keep a personal copy). **Assign to collections**, in an open item's **…** menu, adds it to collections you may edit or takes it out of them without editing the item, as Bitwarden's does; the same in the list does it for [several items at once](#organise).

Owners create collections and manage all of them, and so do the vault's admins, as Bitwarden's Admin role: people and groups an owner names in **Vault › Tools › Settings › Vault admins** (`credentials.admins`: `alice`, or `group:security` for a group), who need not be Beacon's owners. They also export the whole organisation. The vault's settings stay the owners'. Each collection lists its members, people or groups, each with a permission:

| Permission | May |
| --- | --- |
| `view_without_secrets` | see the items without their secrets, and send an API credential's request (the way Bitwarden's "hide passwords" still autofills) |
| `view` | also reveal and copy secrets and see TOTP codes |
| `edit` | also add, change, trash and restore items, and move them in or out of the collection |
| `manage` | also delete items for good, rename the collection, change its members, delete it, and grant it or its items to agents |

Each permission gives what the one before it gives, and more, so nobody changes an item whose secrets they may not see. A person's permission on a shared item is the strongest their collections give. Folders and favourites need only that the person sees the item. Members who had `edit_except_secrets`, a permission of earlier builds, have `view_without_secrets` instead, from the first start of this version, which the audit log records for each collection.

Collections nest by name, as Bitwarden's do: a collection named `Ops/Databases` sits under `Ops` in the filters, which fold as the folders do, and shows under its whole name where there is no `Ops` you are in. Choosing `Ops` lists the items of the collections under it too, those you are in (`GET /api/v1/vault/items?collection=…&nested=true`). The nesting is only in the names: each collection keeps its own members and permissions, so `manage` on `Ops` gives nothing in `Ops/Databases`. Renaming `Ops` offers to rename the collections under it that you manage, `Ops/Databases` to `Operations/Databases`, each recorded as a change of its own; those you do not manage keep their names.

## Agents: use without seeing {#agents}

An agent gets nothing in the vault until someone with `manage` gives it a grant on an item or a whole collection, until a time at most 365 days away:

- **`use`**: the agent may send an API credential's request. Beacon puts the secret in the header, sends the item's method to its endpoint (with a path and a query the agent adds), and returns the answer with the secret taken out. The agent never sees the secret.
- **`read`**: the agent may also read the item whole, giving a reason that is recorded before the secret is unsealed.

An agent never gets more than its owner: a grant works only while the agent holds `secrets:use` (every preset gives it, whatever the owner's role; a custom agent must choose it) and while its owner can see the item themselves (and its secrets, for `read`). A demoted owner, an agent removed from a group's collection or an expired grant stops access at the next request. Trashed items are out of every agent's reach.

Agents use the MCP tools [`list_secrets`, `use_secret` and `read_secret`](../reference/mcp.md#vault) or the same operations of the [REST API](../reference/api.md#vault). A refusal tells the agent how to get what it asked for: reading an item granted for use only answers `vault.use_only`, saying what it may do with the item and that a read needs a `read` grant (and its owner seeing the item's secrets); an item no grant gives it answers `vault.not_found` with how to get one, in the same words whether the item exists or not. An API credential's endpoint must be on a host in `credentials.allowed_hosts` when that list is set, and is never a loopback, private or link-local address.

## Trash, folders and favourites {#organise}

Deleting an item moves it to the trash, where it can be restored for 30 days; then Beacon deletes it for good, with its grants and attachments. Someone with `manage` can delete a trashed item for good at once. `beacon vault purge` runs the same sweep on the host.

Folders are each person's own and nest as Bitwarden's do: a folder named `Work/Clients` sits inside `Work` when you have a folder `Work`, and shows under its whole name when you do not. The filters show your folders as a tree, with how many items each holds. **Add a folder inside**, in a folder's menu, makes one inside it, and renaming a folder renames those inside it too: `Work` to `Job` makes `Work/Clients` `Job/Clients`. Deleting a folder leaves its items in no folder, and the folders inside it under their whole names. A name has at most 10 levels of up to 100 characters each.

**Archive**, in an open item's **…** menu or for several items at once, puts it in your archive, as Bitwarden's does: it leaves your list, your folders' counts, your search and the browser extension's suggestions, without going to the trash, and **Archive** in the filters lists it, with **Unarchive** to bring it back. The archive is yours alone, as favourites are: archiving a shared item hides it from nobody else, needs only that you see it, and changes nothing for agents. Each archive and unarchive is in the item's history. An item archived in 1Password or Enpass arrives in the archive when imported.

Several items are moved at once, as in Bitwarden's web vault: tick them in the list, or tick the box above it for everything the list shows (its filter and search), and the **…** beside the count moves them to a folder, assigns them to collections or takes them out, archives them (in the archive, takes them out of it), or moves them to the trash; in the trash it restores them or deletes them for good. Each item is checked as it would be on its own: a folder or the archive needs only that you see the item; collections need `edit` on it and in each collection it joins or leaves, and a shared item stays in at least one; the trash needs `edit`, deleting for good `manage`. Items you may not change stay as they were, and the console lists them with the reason. Each change is recorded as it would be on its own, and the alert chat hears one line for each kind of change to shared items.

## Clone an item {#clone}

**Clone**, in an open item's **…** menu, makes a new item from it, as Bitwarden's does: in your own vault or a collection you may edit, under a name and in a folder you choose ("Name - Clone" and the item's folder unless you change them). The copy holds everything you may see of the item, its secrets only when you may see them (`view`, `edit` or `manage`); then cloning asks what showing them asks, the vault unlocked and, for a reprompt item, your password. Attachments and passkeys stay with the original, and the password history starts afresh. Both items record the clone. An item in the trash or one you see through emergency access cannot be cloned, and agents and the browser extension cannot clone.

## Generator and TOTP {#generator}

The generator makes passwords of 5 to 128 characters (upper and lower case, digits, symbols, avoiding look-alike characters, with minimum digits and symbols) and passphrases of 3 to 20 words from the EFF large word list, with a separator, capitals and a number, all from `crypto/rand`. The console generates passwords in the browser, and passphrases and usernames through the API.

It makes usernames too, as Bitwarden's does: a random word from the same list (capitalised, and with four digits, if you like); your email address with `+` and eight random letters and digits before the `@` (`name+k3x9q2mf@example.com`), for a mailbox that delivers what follows a `+` to you; or eight random characters at a domain whose every address reaches you (`k3x9q2mf@example.com`). The item form has the generator beside the username as well as the password.

A username can also be a new alias at your email forwarding service, as Bitwarden's forwarded email alias: SimpleLogin, addy.io, Firefox Relay, Fastmail (masked email) or Forward Email. Save your API token for the service under **Forwarding services** on the generator page, with the domain your addresses are made at for addy.io and Forward Email. Beacon seals the token with the vault's key, as it seals items' secrets, and shows only whether one is saved; replace or remove it there. **Create an alias** has Beacon's server ask the service for a new address, described as `Generated by Beacon for example.com` with the site: on the item form, the login's first address; on the generator page, the website you give. An alias is made only when you ask, since each one is a real address at the service. Beacon asks only the services' own hosted APIs, with a timeout and never following a redirect; each alias is recorded in the audit log with the service and the site, and neither the record nor an error ever holds the token: an error says what the service said (`vault.forwarder`). DuckDuckGo's Email Protection is not offered, since it publishes no API, nor are self-hosted SimpleLogin and addy.io servers, so that Beacon's server never calls an address someone typed. Through the API: `username_type` `forwarded` with `forwarder` and `website` on `POST /api/v1/vault/generate`, and `forwarders` in `PATCH /api/v1/vault/preferences`; people only.

The console keeps the last 20 values you copied or used from the generator, with when, in the browser tab's session storage: they are never sent to Beacon, and closing the tab clears them. **Generator history**, on the generator page and beside the item form's generators, lists them to copy again; **Clear history** empties it.

A login's TOTP gives the current code and the seconds it still holds (RFC 6238 with SHA-1, SHA-256 or SHA-512, 6 to 10 digits, any period). People with `view` see it; an agent with a `read` grant gets the current code with `read_secret`.

The item form's TOTP field reads the QR code a site shows when you turn on two-step sign-in: paste a picture of it from the clipboard, drop the picture on the field, or choose it with **Read a QR code**, and the `otpauth://` address it holds fills the field. The picture is read in the browser, with the browser's own barcode reader where it has one (Chrome on macOS, Android and ChromeOS) and Beacon's where it has not (Firefox, Chrome on Windows and Linux), and is never sent to Beacon. The browser extension's **Scan the page for a QR code** does the same with what the tab shows ([Use](#browser-use)).

## Send {#send}

A Send shares a text or a file by link, as Bitwarden's does, with an expiry, a deletion date (at most 31 days), a maximum number of views, an optional password, whether to show who sent it and, for a text, whether to hide it until the recipient chooses **Show the text**. A private note, as Bitwarden's, reminds you what the Send was for: you alone see it, in your list of Sends; it is kept with the Send's settings rather than in what the link encrypts, never reaches the recipient and is never in the audit log. The browser encrypts it with AES-256-GCM under a random key that goes only in the link's fragment (`/send/{id}#key`), which browsers never send to a server: Beacon keeps only the ciphertext and the settings, and cannot read the text, the file or the file's name. Showing a text counts a view; a file's page shows its name and size, and each download counts a view. A disabled, expired or used-up Send says it is no longer available, and Beacon deletes it, with its file, after its deletion date.

**Edit**, in a Send's menu, changes its settings without its text or file, as Bitwarden's does: its name and private note, deletion date and expiry, the most views (with how many it has had), its password (set, changed or removed) and whether it shows who sent it, hides its text until shown or is disabled. Each change is recorded.

**Copy link**, in the same menu, copies the link again in the browser that made the Send, and only there. Bitwarden keeps a Send's key encrypted under the person's own key, which its server never sees; Beacon's vault has no such key, since Beacon seals the items itself (so that agents can use secrets without seeing them), and a key made from your password would not do, as the password reaches Beacon at every sign-in. So the browser keeps a key of its own for you, an AES-256-GCM key made non-extractable (the page can use it, nobody can read it out) and kept in the browser's storage for Beacon's address, which never leaves it. A new Send's key is wrapped under it, and Beacon keeps the wrapped key with the Send as text it cannot open, giving it back only to you, and only while your vault is unlocked. Beacon, a copy of its database and its `master.key` cannot rebuild a link; another browser of yours cannot either, nor this one once its site data is cleared, and then the link is in the hands of those you gave it to alone, as before. A Send made before this version has no wrapped key.

A file is at most 100 MiB unless an owner sets `credentials.send_file_max_mib` (up to 4096, under **Vault › Tools › Settings**), and it counts towards `credentials.attachment_vault_max_mib` with the sender's attachments. As in Bitwarden, the browser encrypts and decrypts the whole file in memory. The encrypted files are in `<data-dir>/vault-sends/`; a file Send whose upload never finished is deleted a day later.

The protocol, for the console and any other client:

1. Make a 32-byte key and a 12-byte IV with a cryptographic random generator, and encrypt the UTF-8 JSON `{"text": "…"}` with AES-256-GCM (16-byte tag, no additional data).
2. `POST /api/v1/vault/sends` with `ciphertext` and `iv` (base64url without padding) and the settings. The answer's `id` and the key make the link `/send/{id}#{base64url key}`. The console then sends `link_key` (`PATCH /api/v1/vault/sends/{id}`), the key wrapped under its browser's own key as `v1.{that key's id}.{base64url of a 12-byte IV and the AES-256-GCM ciphertext}`, with `beacon/send-link/v1`, a zero byte and the Send's `id` as additional data, so that it opens for that Send alone; Beacon keeps it as it is (at most 256 characters of base64url and dots) and lists it with the Send, and another client may keep its own or none.
3. The recipient's page reads the key from the fragment, `POST /api/v1/vault/sends/{id}/access` (with `password` if asked for), and decrypts `ciphertext` with `iv`.

For a file, step 1 encrypts `{"file": {"name": "…", "type": "…", "size": …}}`, and the file itself under the same key with a new IV: the encrypted file is that IV followed by the ciphertext and its tag. Step 2 adds `"type": "file"` and `file_size`, the encrypted file's length, and then `PUT /api/v1/vault/sends/{id}/file` sends the encrypted file; the link opens once all of it has arrived. In step 3, `access` answers the name and size without counting a view, and `POST /api/v1/vault/sends/{id}/access/file` (with `password` if asked for) answers the encrypted file and counts one.

## Emergency access {#emergency-access}

As in Bitwarden, a person can name someone else of the team as a **trusted emergency contact**, who can reach their personal vault when they cannot: on leave, ill, or gone. **Vault › Emergency access** lists your trusted emergency contacts, and the people who have named you (**Designated as emergency contact**).

1. You name a contact with a level and a wait time of 1 to 90 days (7 unless you choose), with a recent sign-in. At most 20.
2. The contact accepts, in their own console.
3. When it is needed, the contact asks for access. You are told at once: in the alert chat, in a banner above your vault, by a count beside **Emergency access**, and by email when you have a confirmed address ([Security notices](people.md#security-notices)).
4. You approve, and access is granted then; or you reject, and the contact stays a contact who may ask again. If you do neither, access is granted when the wait time runs out. The contact is told by email when you approve, and both of you when the wait runs out.

| Level | The contact may |
| --- | --- |
| `view` | read your personal items: open them, reveal their secrets and TOTP codes, download their attachments, read what was done with them. Nothing changes them |
| `takeover` | also take them over: move every one of your personal items, those in the trash too, into their own vault or into a collection they may edit, giving their password. The items keep their content, history and attachments; your agents' grants on them end. From then on they are the contact's, or the collection's, and no longer yours |

You can revoke granted access, or remove the contact, at any time; a takeover already done stays done. The contact needs their own vault unlocked to reveal anything, as for their own items, and their looks are recorded as emergency access. A vault opened this way is read-only and stays out of the contact's own lists, folders and reports. Only personal vaults are reached: shared collections, which owners manage, never are, and agents are never given anything this way.

Owners see every relationship in the team, which gives them no access. A relationship names both people by when their account was made: if either account is removed and made again under the same name, it gives nothing (if the grantor's account is removed, a contact still reaches what is left of their vault).

## Import and export {#import-export}

Import reads Bitwarden JSON (unencrypted or password-protected) and CSV, 1Password CSV, Chrome, Edge and other Chromium browsers' CSV, Firefox CSV and KeePass 2 XML, and the exports of the other password managers below, into a person's own vault or a collection they may edit. A preview shows how many items of each type and which folders it holds, and which records it cannot read and why, before anything changes. Folders are made by name. Once it is done, the page says what came in, as Bitwarden's does: how many items of each type, where they went (**My vault** or the collection) and into which of your folders, with links to see them.

| From | The file | What comes in |
| --- | --- | --- |
| LastPass | CSV (`lastpass_csv`) | Logins with TOTP, secure notes, and the cards and addresses LastPass keeps as notes; folders (`grouping`) and favourites |
| Apple Passwords and Safari | CSV (`apple_csv`) | Logins with notes and TOTP |
| 1Password 8 | 1PUX, the zip or its `export.data` (`1password_1pux`) | Logins and passwords with TOTP, password history and the other fields, sensitive ones hidden; cards, notes, identities (with passports, driving licences and social security numbers) and SSH keys; the first tag as the folder, favourites. Nothing from 1Password's trash; a document's file stays in 1Password |
| 1Password 7 | 1PIF (`1password_1pif`) | The same, from its records |
| Dashlane | Its CSV export, the zip or any one of its files (`dashlane_csv`) | Logins with notes and TOTP, the category as the folder, the other usernames as fields; secure notes; cards, and bank accounts as notes with their numbers hidden; passports, driving licences and social security numbers as identities; names, emails, phone numbers and addresses as identities |
| Proton Pass | CSV (`protonpass_csv`) | Logins with each address's match, notes, cards and identities; each vault as a folder. Aliases stay in Proton Pass |
| Proton Pass | JSON, unencrypted: the zip or its `data.json` (`protonpass_json`) | Logins with all their addresses, notes, cards, identities and SSH keys, with their extra fields; Wi-Fi networks and custom items as notes; each vault as a folder, pinned items as favourites. Nothing from Proton's trash; aliases stay in Proton Pass |
| NordPass | CSV (`nordpass_csv`) | Logins with all their addresses, notes, cards, identities, folders and custom fields |
| Keeper | CSV, which has no header (`keeper_csv`) | Logins with folders, notes, TOTP and custom fields |
| KeePassXC | CSV (`keepassxc_csv`) | Logins with notes and TOTP; groups below the root group as folders |
| Enpass | JSON (`enpass_json`) | Logins, cards and notes with nested folders, favourites, TOTP and the other fields, sensitive ones hidden; nothing from Enpass's trash |
| RoboForm | CSV (`roboform_csv`) | Logins, safe notes, folders, TOTP and the other fields |
| Zoho Vault | CSV (`zohovault_csv`) | Logins, the username and password taken from the secret's lines and the other lines as fields; notes, folders, favourites and TOTP |

Each is read as Bitwarden's importer for it reads it, Proton Pass's CSV as Proton's own exporter writes it. A zip file is taken as it is: choose it in the console, give it to `beacon vault import`, or send it base64-encoded as the API's `content`. As in Bitwarden, a value too long or of several lines for a custom field goes to the notes, and a login without a username, a password or an address becomes a secure note; a TOTP Beacon cannot read is kept as a hidden field named `TOTP` rather than losing the login.

Export writes a person's own vault, a collection they manage, or, for an owner, the whole organisation, in Bitwarden's JSON, unencrypted or password-protected, or in Bitwarden's CSV. Each needs the person's password every time and is recorded. As in Bitwarden, an export leaves attachments out (the console says how many); download them from each item.

[Passkeys](#passkeys) go as Bitwarden's `fido2Credentials`, each with its private key (`keyValue`, PKCS #8), only in a password-protected file: a passkey's private key never leaves Beacon in the clear, so an unencrypted JSON or a CSV file leaves passkeys out, and the console says how many. Bitwarden's JSON, plain or password-protected, brings them in, with their counters; Beacon keeps ES256 passkeys only, and leaves out one of another kind, keeping its login and saying so in the preview.

An owner's **Every collection (the organisation)** exports every collection at once, as Bitwarden's organisation export does: every shared item with the collections it is in, the JSON listing the collections and each item's `collectionIds`, the CSV naming each item's collections in `collections`, joined by commas. Personal vaults are never in it. Besides the audit log, the alert chat is told (`POST /api/v1/vault/export` with `organization: true`).

A CSV file holds logins and secure notes only, as Bitwarden's does; the console says how many cards, identities and SSH keys it left out, which JSON holds. A personal vault's file has Bitwarden's columns `folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp`, and a collection's or the organisation's an organisation's, with `collections` in place of `folder` and `favorite`. Custom fields are `name: value` lines (linked fields, which have no value, are left out), a login's addresses are joined by commas, and an API credential is a login with its endpoint as the address and its secret as the password. Every secret in it is readable: keep it somewhere safe and delete it when done.

The password-protected file follows Bitwarden's format:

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

The key is PBKDF2-SHA256 of the export password with the salt (the base64 text, as bytes), stretched with HKDF-Expand-SHA256 into a 32-byte encryption key (info `enc`) and a 32-byte MAC key (info `mac`). Each encrypted string is AES-256-CBC with PKCS#7 padding and HMAC-SHA256 over the IV and the ciphertext, all base64; `data` holds the unencrypted JSON export. API credentials, which Bitwarden lacks, are exported as logins (endpoint as the address, secret as the password) with a `beacon` object that Beacon reads back. Linked fields are Bitwarden's field type 3, with `linkedId` 100 for the username and 101 for the password, and come back from Bitwarden's JSON the same way.

## Reports {#reports}

Reports look at the items whose secrets the person may see:

- **weak**: passwords an attacker with a dictionary and the common patterns guesses easily (a score of 0 to 2 of 4), counting the username, name and addresses as known words;
- **reused**: passwords that more than one item shares;
- **unsecured**: login addresses that are `http://`;
- **old**: passwords not changed for a year (or the days asked for);
- **exposed**: passwords found in known breaches, through the Have I Been Pwned range API, only when an owner switches `credentials.exposed_password_check` on. Only the first five hexadecimal digits of each password's SHA-1 leave Beacon, and the answers are padded. Otherwise Beacon calls nothing outside.
- **inactive two-step login**: logins for sites that offer two-step login with an authenticator app, where the item keeps no TOTP secret, as in Bitwarden. The sites are [2fa.directory](https://2fa.directory)'s list, matched by an address's host or base domain, with the site's page on turning it on. Only when an owner switches `credentials.two_factor_directory_check` on: Beacon then fetches the whole list at most once a day, so nothing of the vault leaves it. If the list cannot be read, the report says so and the rest is as usual.

The **data breach report** checks one account, an email address or a username, against Have I Been Pwned, as Bitwarden's does: the breaches it was in, newest first, with what each exposed, and your logins under that account for the breached site whose password is older than the breach, the ones to change first. It needs an API key from Have I Been Pwned, which an owner saves in **Vault › Tools › Settings** (`hibp_api_key`, a secret of the vault's settings). Only the account leaves Beacon; the audit records that a check was made, without the account (`POST /api/v1/vault/reports/breaches`).

## Security {#security}

- **The server can decrypt.** Items are sealed with AES-256-GCM under a key derived from `<data-dir>/master.key`, so a copy of the database alone reveals nothing. But Beacon holds that key, so it can decrypt: it has to, to send an API credential for an agent that may not see it, and to sign with a passkey whose private key never leaves it. This is unlike Bitwarden, whose server never sees a key. Protect `master.key` and the host as you would the secrets themselves. Send is the exception: its key never reaches Beacon.
- **Who may do what is signed.** Items, collections and grants sit under a signed head, anchored in `<data-dir>/team-credentials/epochs`: editing the database file or rolling it back cannot widen anyone's access, and makes the vault refuse to serve until it is restored ([Backup and restore](../self-hosting/backup.md)).
- **Secrets need the vault unlocked.** In the console, revealing or copying a secret, a TOTP code, downloading a file, cloning with secrets and exporting need the vault unlocked in that browser, which locks after the time you chose without activity ([Locking](#lock)); in the browser extension, a sign-in or the password entered again in it within the last 15 minutes. Granting to an agent, and naming or changing an emergency contact, asking for emergency access and approving it, need a sign-in or the password entered again within the last 15 minutes (unlocking counts). A reprompt item asks for the password every time; exporting always does. Five wrong passwords lock this for a quarter of an hour.
- **Recorded before released.** Reveals (with the field and whether it was copied, and `via extension` from the browser), agents' reads (with their reasons), uses, TOTP codes, passkeys' signatures (with the site), attachments' downloads, exports, imports, grants, emergency access and every change are in the audit log, committed before a secret is unsealed. Changes to shared items, agents' uses and reads, and emergency access (who asked, approved, rejected or took over, never an item) are echoed to the alert chat; personal vaults' items stay out of the chat. Secret values never appear in logs, errors or audit details.
- **Custody, not policing.** Beacon keeps credentials and records their use; it does not police how people use them. Owners set no rules on personal vaults, Send, the lock timeout, item types or the generator, as Bitwarden's organisation policies do.
- **Limits.** Reveals are limited to 60 in ten minutes per person or agent, uses to 120 a minute, and Send links to 60 opens a minute per address and ten wrong passwords in ten minutes per Send.

## From team credentials {#migration}

The team credentials of earlier versions become vault items on the first start, keeping their ids: API credentials and tokens become API credentials, passwords and database credentials logins, SSH keys SSH keys and notes secure notes. Each goes into a collection named after its old vault (`Team credentials` when it had none), which owners manage as they managed every credential, and its grants become grants on the item in the mode its old policy allowed. The signed head and its anchor carry on.

## Command line {#cli}

On the host, without the console, an operator can import a file into a collection, export a collection password-protected and run the purge ([CLI reference](../reference/cli.md)):

```sh
beacon vault import -collection Ops -format bitwarden_json export.json
beacon vault export -collection Ops -password-file /root/export-password -out ops.json
beacon vault purge
```

The command line never reaches people's personal vaults.
