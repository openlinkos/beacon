# Import formats

How to import is in [The vault](../guide/vault.md#import-export). The formats besides those of Bitwarden, the browsers, 1Password CSV and KeePass 2:

| From | The file | What comes in |
| --- | --- | --- |
| LastPass | CSV (`lastpass_csv`) | Logins with TOTP, secure notes, and the cards and addresses LastPass keeps as notes; folders (`grouping`) and favourites |
| Apple Passwords and Safari | CSV (`apple_csv`) | Logins with notes and TOTP |
| 1Password 8 | 1PUX, the zip or its `export.data` (`1password_1pux`) | Logins and passwords with TOTP, password history and the other fields, sensitive ones hidden; cards, notes, identities (with passports, driving licences and social security numbers) and SSH keys; the first tag as the folder, favourites. Nothing from 1Password's trash; documents stay in 1Password |
| 1Password 7 | 1PIF (`1password_1pif`) | The same, from its records |
| Dashlane | Its CSV export, the zip or any one of its files (`dashlane_csv`) | Logins with notes and TOTP, the category as the folder, the other usernames as fields; secure notes; cards, and bank accounts as notes with their numbers hidden; passports, driving licences and social security numbers as identities; names, emails, phone numbers and addresses as identities |
| Proton Pass | CSV (`protonpass_csv`) | Logins with each address's match, notes, cards and identities; each vault as a folder. Aliases stay in Proton Pass |
| Proton Pass | JSON, unencrypted: the zip or its `data.json` (`protonpass_json`) | Logins with all their addresses, notes, cards, identities and SSH keys, with their extra fields; Wi-Fi networks and custom items as notes; each vault as a folder, pinned items as favourites. Nothing from Proton's trash; aliases stay in Proton Pass |
| NordPass | CSV (`nordpass_csv`) | Logins with all their addresses, notes, cards, identities, folders and custom fields |
| Keeper | CSV, which has no header (`keeper_csv`) | Logins with folders, notes, TOTP and custom fields |
| KeePassXC and KeePassX | CSV (`keepassxc_csv`) | Logins with notes and TOTP; groups below the root group as folders |
| KeePass 1.x | XML (`keepass1_xml`) | Logins with notes, the group and the groups above it as the folder, an expiry as a field |
| Enpass | JSON (`enpass_json`) | Logins, cards and notes with nested folders, favourites, TOTP and the other fields, sensitive ones hidden; nothing from Enpass's trash |
| RoboForm | CSV (`roboform_csv`) | Logins, safe notes, folders, TOTP and the other fields |
| Zoho Vault | CSV (`zohovault_csv`) | Logins, the username and password taken from the secret's lines and the other lines as fields; notes, folders, favourites and TOTP |
| Passbolt | Its *CSV (LastPass)* export (`passbolt_csv`) | As LastPass's |
| SafeInCloud | XML (`safeincloud_xml`) | Logins (the first login field the username, websites the addresses, the one-time password the TOTP, the password named as one the password, other secrets hidden fields), cards, notes and the other fields; the first label as the folder, starred cards as favourites. Templates and deleted cards stay out |
| Sticky Password | XML (`stickypassword_xml`) | Logins with their account's name, address and comments, and a login's remark as a field; groups as folders |
| Password Depot 17 | XML, unencrypted (`passworddepot_xml`) | Passwords, remote desktops, PuTTY, TeamViewer, banking (its TANs hidden), certificates and encrypted files as logins; cards; identities; licences, information and documents as notes; custom fields of their kind (hidden, dates, checkboxes); groups as folders, favourites |
| Password Safe | XML (`pwsafe_xml`) | Logins with notes, the email as the username when there is none; the group's levels as folders |
| mSecure | CSV, which has no header (`msecure_csv`) | Logins, cards, and the other types as notes named with their type; every field, secure ones hidden; folders |
| Avira Password Manager | CSV (`avira_csv`) | Logins, with the secondary username |
| True Key | CSV (`truekey_csv`) | Logins, cards, notes, and the other kinds as notes with their fields; favourites |
| Myki | Any one of its CSV files (`myki_csv`) | Logins with TOTP, two-factor codes, cards, notes, identities, and ID cards as identities with their passport, driving licence or social security number |
| Buttercup | CSV (`buttercup_csv`) | Logins with their group as the folder, an `otpauth://` property as the TOTP, the other properties as fields |
| Padlock | CSV (`padlock_csv`) | Logins by their columns' names, the other columns as fields; the first tag as the folder |
| Codebook | CSV (`codebook_csv`) | Logins with TOTP, phone, PIN (hidden) and the other fields; categories as folders, favourites |
| LogMeOnce | CSV (`logmeonce_csv`) | Logins with their group as the folder |
| Delinea Secret Server | CSV (`delinea_csv`) | Secrets with a URL as logins, others as notes, the template's other fields as fields; folders |
| Netwrix Password Secure | CSV, separated by semicolons (`netwrix_csv`) | Logins with TOTP and all their addresses, the other columns as fields; the organisational unit as the folder |
| Psono | JSON, unencrypted (`psono_json`) | Website and application passwords, bookmarks and TOTP entries as logins; notes, environment variables and GPG keys (the private key hidden) as notes; nested folders |
| Password Boss | JSON, unencrypted, the current export or the older one (`passwordboss_json`) | Logins with TOTP, cards with their PIN hidden, notes, custom fields, tags and folders |
| Passman (Nextcloud) | JSON (`passman_json`) | Logins with TOTP and custom fields, the first tag as the folder. Files stay in Passman |
| Kaspersky Password Manager | TXT (`kaspersky_txt`) | Websites and applications as logins, notes |

A zip is taken as it is: in the console, with `beacon vault import`, or base64-encoded as the API's `content`. A file is at most 16 MiB, and a zip at most 12 MiB. A field or column the reader has no place for is kept as a custom field, hidden when its name says it holds a secret. A plain custom field's value too long or of several lines goes to the notes; a hidden one stays a hidden field. A login without a username, password, address or TOTP becomes a secure note. A TOTP Beacon cannot read is kept as a hidden field named `TOTP`.

## Password-protected files {#protected-file}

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

- **The keys**: PBKDF2-SHA256 of the export password with the salt (the base64 text, as bytes), stretched with HKDF-Expand-SHA256 into a 32-byte encryption key (info `enc`) and a 32-byte MAC key (info `mac`).
- **Each encrypted string**: AES-256-CBC with PKCS#7 padding, and HMAC-SHA256 over the IV and the ciphertext, all base64. `data` holds the unencrypted JSON export.
- **API credentials**, which Bitwarden lacks, go as logins (endpoint as the address, secret as the password), with a `beacon` object Beacon reads back.
- **Linked fields** are Bitwarden's field type 3, `linkedId` 100 for the username and 101 for the password, read back the same way.
