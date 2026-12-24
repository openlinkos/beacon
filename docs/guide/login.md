# Log in to a machine

Once a machine is [added](machines.md) to Beacon, you can log in from the browser or keep using the ssh on your own computer. Neither way needs the machine's key, and what you do after logging in is recorded.

## Log in from the browser {#in-the-browser}

The terminal in the browser needs nothing installed, which suits a quick look at a machine.

1. Open **Bastion › Machines** and click **Connect** beside the machine. A terminal opens in the browser.

   ![A terminal in the browser, with the machines on the left](/media/guide/terminal-en.webp)

2. You are logged in as the machine's default account. To use another, select it at the top left of the terminal. To open a second machine in a new tab, click it in the list on the left.

3. Click **Files** to upload and download files, or to edit one on the machine.

   ![The Files window, listing a directory](/media/guide/files-en.webp)

Everything done in the session can be [replayed](sessions.md) later.

## Use the ssh on your own computer {#own-client}

If you prefer your own terminal, or need scp, rsync or VS Code, add your SSH public key to Beacon first.

1. Click your initial at the top right and open **Personal settings › My account**. Click **Add SSH key** and paste the content of `~/.ssh/id_ed25519.pub`.

2. On the machine's page, open **Setup** and click **Copy** beside **SSH config**. Paste it into `~/.ssh/config` on your computer.

   ![The SSH config on the machine's page](/media/guide/own-client-en.webp)

3. Log in and copy files as you always do:

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

In VS Code, install the Remote - SSH extension and choose `web-1` from the list of hosts.

Where setting up a key is inconvenient, as in FileZilla or WinSCP, generate a [connection token](../reference/ssh.md#connection-tokens) and enter it as the password.

## Log in as another account {#another-account}

The SSH config logs you in as the default account. For another, such as `deploy`, put it before the machine's name:

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

## Next {#next}

- [Authorise a colleague to log in](access.md)
- [Replay a session](sessions.md)
- [Log in to a database](databases.md)
