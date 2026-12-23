# Browser extension

## Install and connect {#install}

In Chrome or Edge:

1. Download the extension whose name ends in `_chrome.zip` from the [releases page](https://github.com/openlinkos/beacon/releases) and unzip it.
2. Open `chrome://extensions` (`edge://extensions` in Edge), turn on **Developer mode**, press **Load unpacked** and choose the unzipped folder.
3. Open the extension's settings, enter the **Beacon address**, such as `https://beacon.example.com`, and press **Connect**. When the browser asks, allow the extension to reach that address.
4. On the Beacon page that opens, check the account and press **Connect**.

The extension is ready when its settings say **Connected to** your Beacon.

## Fill a login {#fill}

On a website's sign-in page, press the Beacon icon in the toolbar, then **Fill**.

![The extension lists the logins for this site, each with a Fill button](/media/guide/extension-fill-en.webp)

Ctrl+Shift+L does the same, or ⌘⇧L on a Mac. The extension fills the form and never submits it.

If the login you want is not listed, add the website's address to its item.

## Save new passwords {#save}

Turn on **Offer to save new logins and update changed passwords** in the extension's settings. When you next sign in to a website, a bar at the top of the page asks. Press **Save** or **Update**.

## Firefox {#firefox}

Download the extension whose name ends in `_firefox.zip`, open `about:debugging#/runtime/this-firefox`, press **Load Temporary Add-on** and choose the file. Load it again each time Firefox has been closed.

## Next {#next}

- [Import the passwords you have](import.md)
- [How addresses match](../reference/vault.md#matching)
- [Save passkeys with the extension](../reference/vault.md#passkeys)
