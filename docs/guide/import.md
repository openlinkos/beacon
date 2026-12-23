# Import

## Import passwords {#from-file}

1. [Export a file](#export-from) from your browser or the password manager you use now.
2. Open **Vault › Items** and press the import button beside **New item**.
3. Choose where the file is from under **From**, choose **My vault** or a collection under **Into**, then choose the file.
4. Press **Preview** and check the numbers. Items that cannot be imported are listed with the reason.

   ![The import page with a preview of how many items will come in](/media/guide/import-en.webp)

5. Press **Import … items**.
6. Delete the exported file. The passwords in it are not encrypted.

## Where to export {#export-from}

| From | Where its export is | Choose in Beacon |
| --- | --- | --- |
| Chrome | `chrome://password-manager/settings`, Export passwords | **Chromium browsers (CSV)** |
| Firefox | `about:logins`, the menu at the top right, Export Passwords | **Firefox (CSV)** |
| Apple Passwords | File in the menu bar, Export All Passwords to File | **Apple Passwords (CSV)** |
| 1Password 8 | File in the menu bar, Export, as 1PUX | **1Password 8 (1PUX)** |
| Bitwarden | Export, with `.json` as the file format | **Bitwarden (JSON)** |

Choose **Chromium browsers (CSV)** for Edge, Brave and the like too. More than thirty other formats are in the [vault reference](../reference/vault.md#import-formats).

## Export {#export}

1. Press your initial at the top right and open **Personal settings › Export**.
2. Choose what to export and the format. **Password-protected JSON** is encrypted. Anyone who gets one of the other two can read it.
3. Enter your password and press **Export**.

Attachments are not in the file. Download them from their items.

## Next {#next}

- [Fill passwords in the browser](extension.md)
- [Share with colleagues](sharing.md)
