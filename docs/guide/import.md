# Import passwords

## Import from a file {#from-file}

You can move the passwords saved in your browser or in another password manager into Beacon in one go.

1. First [export a file](#export-from) from wherever the passwords are now.
2. Open **Vault › Items** and click the import button to the right of **New item**.
3. Under **From**, choose where the file comes from. Under **Into**, choose **My vault** or a collection. Then choose the file.
4. Click **Preview** and check that the numbers look right. Items that cannot be imported are listed separately, each with the reason.

   ![The import page with a preview of how many items will come in](/media/guide/import-en.webp)

5. If everything looks right, click **Import … items**.
6. Finally, delete the exported file. The passwords in it are not encrypted.

## Where to export {#export-from}

| From | Where to export | Choose in Beacon |
| --- | --- | --- |
| Chrome | `chrome://password-manager/settings`, Export passwords | **Chromium browsers (CSV)** |
| Firefox | `about:logins`, the menu at the top right, Export Passwords | **Firefox (CSV)** |
| Apple Passwords | File in the menu bar, Export All Passwords to File | **Apple Passwords (CSV)** |
| 1Password 8 | File in the menu bar, Export, as 1PUX | **1Password 8 (1PUX)** |
| Bitwarden | Export, with `.json` as the file format | **Bitwarden (JSON)** |

Choose **Chromium browsers (CSV)** for Edge, Brave and similar browsers too. If your Bitwarden file is password-protected, also enter that password under **Export password**. More than thirty other formats are listed in the [vault reference](../reference/vault.md#import-formats).

## Export your vault {#export}

To keep a backup, or to move to another password manager, export your items to a file.

1. Click your initial at the top right and open **Personal settings › Export**.
2. Choose **What** to export and the **Format**. **Password-protected JSON** is encrypted and needs an **Export password** of its own, at least 8 characters long. The other two formats are not encrypted, so anyone who gets the file can read it.
3. Under **Your password**, enter the password you sign in to Beacon with, and click **Export**.

Attachments are not included in the file. Download them from each item.

## Next {#next}

- [Fill passwords in the browser](extension.md)
- [Share passwords with colleagues](sharing.md)
