# Items

Each thing you keep in the vault is an item, such as a website's username and password, a card or an SSH key.

## Save a website's password {#add-a-login}

1. Open **Vault › Items** and click **New item**.
2. Enter a name, the username and the website. Paste the password you already have, or click **Generate** beside it to fill in a new one.

   ![The New item dialog with the generator open under the password](/media/guide/item-add-en.webp)

3. Click **Add item**.

The new item is kept in **My vault**, which only you can see, and that holds for owners too. To share an item with colleagues, [assign it to a collection](sharing.md).

To keep something else, choose another type at the top of the dialog: a card, an identity, a secure note, an SSH key or an API credential.

## Copy a password {#copy}

The icons at the end of each row in the list copy the username, password or verification code directly. Passwords and codes are cleared from the clipboard after 30 seconds.

To see everything in an item, click its name:

![An open item with show and copy beside each line](/media/guide/item-page-en.webp)

When you change a password, **Password history** keeps the last five. A deleted item goes to the **Trash**, where you can restore it for 30 days.

## Generate verification codes {#totp}

An item can generate the two-step verification codes a website asks for.

1. Turn on two-step verification at the website and take a screenshot of the QR code it shows.
2. In Beacon, edit the item, click **Read a QR code** beside **TOTP secret**, choose the screenshot and click **Save**.
3. The item now shows a **Verification code (TOTP)**. Enter it at the website to finish.

## Generate a password on its own {#generator}

When you only need a random password, open **Vault › Generator**. Choose password, passphrase or username at the top right, set the length and click **Copy**.

![The generator with a strong password and its options](/media/guide/generator-en.webp)

## Change a password once for Beacon too {#link}

When Beacon signs in to a database, a cluster or a notification service, it can take the password from an item. From then on you change it only in the item.

1. [Assign the item to a collection](sharing.md).
2. Open the form where the password is entered, for example **Set login** on a database's page. Click **Use vault item**, choose the item and click **Save**.
3. The item now shows the database under **Used by**. When you change the item, the new password arrives there at once, and a place it did not reach is marked **Not updated**.

**Vault › System credentials** shows every password and token Beacon uses, and which of them come from an item. What each kind of item can be used for is in the [reference](../reference/vault.md#links).

## Next {#next}

- [Fill passwords in the browser](extension.md)
- [Import the passwords you already have](import.md)
- [Share passwords with colleagues](sharing.md)
