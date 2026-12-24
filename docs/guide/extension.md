# Browser extension

With the browser extension installed, you no longer copy passwords out of the vault: one click fills them in when you sign in to a website.

## Install and connect {#install}

For now, the extension is installed by hand. In Chrome or Edge:

1. On the [releases page](https://github.com/openlinkos/beacon/releases), download the file whose name ends in `_chrome.zip` and unzip it.
2. Open `chrome://extensions` (`edge://extensions` in Edge), turn on **Developer mode**, click **Load unpacked** and choose the unzipped folder.
3. Click the Beacon icon in the toolbar, then **Open settings**. Under **Beacon address**, enter the address you open Beacon at, such as `https://beacon.example.com`, and click **Connect**. The address has to start with `https://`, unless Beacon runs on your own computer. Allow the extension to access it when the browser asks.
4. On the Beacon page that opens, check that the account is yours and click **Connect**.

The extension is ready when its settings show **Connected to** and your Beacon.

## Fill in a sign-in page {#fill}

On a website's sign-in page, click the Beacon icon in the toolbar, then **Fill** beside the login you want. If asked for your Beacon password, enter it. You are not asked again for 15 minutes.

![The extension lists the logins for this site, each with a Fill button](/media/guide/extension-fill-en.webp)

You can also press Ctrl+Shift+L, or ⌘⇧L on a Mac. The extension fills the form but never submits it.

If the login you want is not listed, its item probably lacks the website's address. Add the address to the item and the login appears.

## Save new passwords {#save}

In the extension's settings, turn on **Offer to save new logins and update changed passwords**. A bar at the top of the page then asks when you sign in to a website. Click **Save** for a new account, or **Update** for a changed password.

## Install in Firefox {#firefox}

Download the file whose name ends in `_firefox.zip`, open `about:debugging#/runtime/this-firefox`, click **Load Temporary Add-on** and choose the file. Firefox removes a temporary add-on when it closes, so load it again next time.

## Next {#next}

- [Import the passwords you already have](import.md)
- [How website addresses are matched](../reference/vault.md#matching)
- [Save passkeys with the extension](../reference/vault.md#passkeys)
