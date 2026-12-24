# Items

Everything you keep in the vault is an item: a website's username and password, a card, an SSH key.

## Save a website's password {#add-a-login}

1. Open **Vault › Items** and click **New item**.
2. Enter a name, the username and the website. Paste the password you already have, or click **Generate** beside it: the new password goes straight into the field.

   ![The New item dialog with the generator open under the password](/media/guide/item-add-en.webp)

3. Click **Add item**.

The item is kept in **My vault**, where only you can see it. Not even owners can.

To keep something other than a website password, choose another type at the top of the dialog: a card, an identity, a secure note, an SSH key or an API credential.

## Copy a password {#copy}

You do not need to open an item to use it: the icons at the end of its row copy the username, password or verification code. Passwords and codes are cleared from the clipboard after 30 seconds.

To see everything in an item, click its name:

![An open item with show and copy beside each line](/media/guide/item-page-en.webp)

Changing a password does not lose the old one: **Password history** keeps the last five. A deleted item goes to the **Trash** first, where you can restore it for 30 days.

## Generate two-step codes {#totp}

The item can also generate the two-step verification codes a website asks for.

1. Turn on two-step verification at the website and take a screenshot of the QR code it shows.
2. Back in Beacon, edit the item, click **Read a QR code** beside **TOTP secret**, choose the screenshot and click **Save**.
3. The item now shows a **Verification code (TOTP)**. Enter it at the website to finish.

## Generate a password on its own {#generator}

When you only need a random password, not an item, open **Vault › Generator**. Choose password, passphrase or username at the top right, set the length and click **Copy**.

![The generator with a strong password and its options](/media/guide/generator-en.webp)

## Next {#next}

- [Fill passwords in the browser](extension.md)
- [Import the passwords you already have](import.md)
- [Share passwords with colleagues](sharing.md)
