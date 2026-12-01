# The vault

Beacon's vault keeps a team's passwords, keys and service secrets: each person has a personal vault, and shared collections give people and groups the access they need. Agents get grants on items or collections and can use an API credential in a request without ever seeing it. Every reveal, copy, use, export and grant is recorded in the audit log before the secret leaves the vault.

The model follows Bitwarden's, so a team that keeps its passwords in Vaultwarden or Bitwarden finds the same items, collections, Send links, imports and exports.

## In the console {#in-the-console}

**Vault › Items** is laid out as Bitwarden's web vault: filters on the left (all items, favourites, the trash, each type, your folders and the collections), the list in the middle with the username and password a click away, and the open item on the right. There you copy or show each field, watch the TOTP code count down, open a website, see who can see the item and which agents have it, and read what was done with it. **New item** asks for the type first; the password field has the generator beside it. When a secret needs your password again, the console asks for it and carries on.

**Collections** lists the collections you are in, with their members, permissions and agents. **Send** and **Reports** are the pages of the same names, and **Tools** holds the generator, import and export, as in Bitwarden; an owner switches the exposed-password check on, and sets the hosts API credentials may go to, under **Tools › Settings**. ⌘ K finds an item by name.

## What it holds {#items}

| Type | Fields (secrets in bold) |
| --- | --- |
| Login | username, **password**, **TOTP** (a base32 secret or an `otpauth://` URI), addresses with how a browser matches them (`domain`, `host`, `starts_with`, `exact`, `regex`, `never`) |
| Secure note | the note |
| Card | cardholder, brand, **number**, expiry month and year, **security code** |
| Identity | title, names, address, company, email, phone, username, **national insurance or social security number**, **passport number**, **licence number** |
| SSH key | **private key**, public key, fingerprint; Beacon can generate an Ed25519 pair |
| API credential | an HTTPS endpoint, method and header name, and the **secret** sent in that header |

Every item also has a name, notes, custom fields (text, **hidden** or yes/no), a password history (the last five passwords, with the date each was replaced), and whether it asks for the password again ("reprompt"). Each person keeps their own folders and favourites, also for shared items, as in Bitwarden.

A list shows each item's name and summary (username, addresses, card brand and last four digits, fingerprint, endpoint), never a secret. Opening an item shows everything except its secrets; revealing it shows them, and is recorded.

## Personal vault and collections {#sharing}

An item lives either in its creator's personal vault, which nobody else can see (owners included), or in one or more collections. A personal item can be moved into collections; a shared item stays shared (clone it to keep a personal copy).

Owners create collections and manage all of them. Each collection lists its members, people or groups, each with a permission:

| Permission | May |
| --- | --- |
| `view_without_secrets` | see the items without their secrets, and send an API credential's request (the way Bitwarden's "hide passwords" still autofills) |
| `view` | also reveal and copy secrets and see TOTP codes |
| `edit` | also add, change, trash and restore items, and move items in or out of the collection |
| `manage` | also delete items for good, rename the collection, change its members, delete it, and grant it or its items to agents |

A person's permission on a shared item is the strongest of their collections. Folders and favourites need only that the person sees the item.

## Agents: use without seeing {#agents}

An agent gets nothing in the vault until someone with `manage` gives it a grant on an item or a whole collection, until a time at most 365 days away:

- **`use`**: the agent may send an API credential's request. Beacon puts the secret in the header, sends the item's method to its endpoint (with a path and a query the agent adds), and returns the answer with the secret taken out. The agent never sees the secret.
- **`read`**: the agent may also read the item whole, giving a reason that is recorded before the secret is unsealed.

An agent never gets more than its owner: a grant works only while the agent holds `secrets:use` (every preset gives it, whatever the owner's role; a custom agent must choose it) and while its owner can see the item themselves (and its secrets, for `read`). A demoted owner, an agent removed from a group's collection or an expired grant stops access at the next request. Trashed items are out of every agent's reach.

Agents use the MCP tools [`list_secrets`, `use_secret` and `read_secret`](../reference/mcp.md#vault) or the same operations of the [REST API](../reference/api.md#vault). An API credential's endpoint must be on a host in `credentials.allowed_hosts` when that list is set, and is never a loopback, private or link-local address.

## Trash, folders and favourites {#organise}

Deleting an item moves it to the trash, where it can be restored for 30 days; then Beacon deletes it for good, with its grants. Someone with `manage` can delete a trashed item for good at once. `beacon vault purge` runs the same sweep on the host.

## Generator and TOTP {#generator}

The generator makes passwords of 5 to 128 characters (upper and lower case, digits, symbols, avoiding look-alike characters, with minimum digits and symbols) and passphrases of 3 to 20 words from the EFF large word list, with a separator, capitals and a number, all from `crypto/rand`. The console generates in the browser too.

A login's TOTP gives the current code and the seconds it still holds (RFC 6238 with SHA-1, SHA-256 or SHA-512, 6 to 10 digits, any period). People with `view` see it; an agent with a `read` grant gets the current code with `read_secret`.

## Send {#send}

A Send shares a text by link, with an expiry, a deletion date (at most 31 days), a maximum number of views, an optional password and whether to show who sent it. The browser encrypts the text with AES-256-GCM under a random key that goes only in the link's fragment (`/send/{id}#key`), which browsers never send to a server: Beacon keeps only the ciphertext and the settings, and cannot read the text. Opening the link counts a view; a disabled, expired or used-up Send says it is no longer available, and Beacon deletes it after its deletion date.

The protocol, for the console and any other client:

1. Make a 32-byte key and a 12-byte IV with a cryptographic random generator, and encrypt the UTF-8 JSON `{"text": "…"}` with AES-256-GCM (16-byte tag, no additional data).
2. `POST /api/v1/vault/sends` with `ciphertext` and `iv` (base64url without padding) and the settings. The answer's `id` and the key make the link `/send/{id}#{base64url key}`.
3. The recipient's page reads the key from the fragment, `POST /api/v1/vault/sends/{id}/access` (with `password` if asked for), and decrypts `ciphertext` with `iv`.

## Import and export {#import-export}

Import reads Bitwarden JSON (unencrypted or password-protected) and CSV, 1Password CSV, Chrome, Edge and other Chromium browsers' CSV, Firefox CSV and KeePass 2 XML, into a person's own vault or a collection they may edit. A preview shows how many items of each type and which folders it holds, and which records it cannot read and why, before anything changes. Folders are made by name.

Export writes a person's own vault, or a collection they manage, in Bitwarden's JSON: unencrypted, or password-protected. Both need the person's password every time and are recorded. The password-protected file follows Bitwarden's format:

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

The key is PBKDF2-SHA256 of the export password with the salt (the base64 text, as bytes), stretched with HKDF-Expand-SHA256 into a 32-byte encryption key (info `enc`) and a 32-byte MAC key (info `mac`). Each encrypted string is AES-256-CBC with PKCS#7 padding and HMAC-SHA256 over the IV and the ciphertext, all base64; `data` holds the unencrypted JSON export. API credentials, which Bitwarden lacks, are exported as logins (endpoint as the address, secret as the password) with a `beacon` object that Beacon reads back.

## Reports {#reports}

Reports look at the items whose secrets the person may see:

- **weak**: passwords an attacker with a dictionary and the common patterns guesses easily (a score of 0 to 2 of 4), counting the username, name and addresses as known words;
- **reused**: passwords that more than one item shares;
- **unsecured**: login addresses that are `http://`;
- **old**: passwords not changed for a year (or the days asked for);
- **exposed**: passwords found in known breaches, through the Have I Been Pwned range API, only when an owner switches `credentials.exposed_password_check` on. Only the first five hexadecimal digits of each password's SHA-1 leave Beacon, and the answers are padded. Otherwise Beacon calls nothing outside.

## Security {#security}

- **The server can decrypt.** Items are sealed with AES-256-GCM under a key derived from `<data-dir>/master.key`, so a copy of the database alone reveals nothing. But Beacon holds that key, so it can decrypt: it has to, to send an API credential for an agent that may not see it. This is unlike Bitwarden, whose server never sees a key. Protect `master.key` and the host as you would the secrets themselves. Send is the exception: its key never reaches Beacon.
- **Who may do what is signed.** Items, collections and grants sit under a signed head, anchored in `<data-dir>/team-credentials/epochs`: editing the database file or rolling it back cannot widen anyone's access, and makes the vault refuse to serve until it is restored ([Backup and restore](../self-hosting/backup.md)).
- **A recent sign-in for secrets.** Revealing or copying a secret, a TOTP code and granting to an agent need a sign-in or the password entered again within the last 15 minutes. A reprompt item asks for the password every time; exporting always does. Five wrong passwords lock this for a quarter of an hour.
- **Recorded before released.** Reveals (with the field and whether it was copied), agents' reads (with their reasons), uses, TOTP codes, exports, imports, grants and every change are in the audit log, committed before a secret is unsealed. Changes to shared items and agents' uses and reads are echoed to the alert chat; personal vaults stay out of the chat. Secret values never appear in logs, errors or audit details.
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
