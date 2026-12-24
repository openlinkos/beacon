# Log in to a machine

Once a machine is [added](machines.md), you can log in from the browser or with the ssh on your own computer. Either way, what you do is recorded.

## Log in from the browser {#in-the-browser}

Nothing to install: the quick way to take a look.

1. Open **Bastion › Machines** and click **Connect** beside the machine. A terminal opens in the browser.

   ![A terminal in the browser, with the machines on the left](/media/guide/terminal-en.webp)

2. You are logged in as the machine's default account. To use another, select it at the top left of the terminal. To connect to a second machine at the same time, click it in the list on the left. It opens in a new tab.

3. To transfer files, click **Files**. You can upload and download, or edit a file on the machine directly.

   ![The Files window, listing a directory](/media/guide/files-en.webp)

To see later what was done, [replay the session](sessions.md).

## Use the ssh on your own computer {#own-client}

If you prefer your own terminal, or need scp, rsync or VS Code, give Beacon your public key first.

1. Click your picture at the top right and open **Personal settings › My account**. Click **Add SSH key** and paste the content of `~/.ssh/id_ed25519.pub`.

2. On the machine's page, open **Setup** and click **Copy** beside **SSH config**. Add what you copied to `~/.ssh/config` on your computer.

   ![The SSH config on the machine's page](/media/guide/own-client-en.webp)

3. From now on, log in and copy files as you always do:

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

VS Code works too: install the Remote - SSH extension and pick `web-1` from the list of hosts.

## Log in as another account {#another-account}

The configuration above logs you in as the default account. To use a different one, such as `deploy`, put it before the machine's name:

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

For a client that cannot sign in with a key, such as FileZilla or WinSCP, generate a [connection token](../reference/ssh.md#connection-tokens).

## Next {#next}

- [Let a colleague log in](access.md)
- [Replay a session](sessions.md)
- [Log in to a database](databases.md)
