# Log in to a machine

Log in to a machine you have [added](machines.md) from the browser or with the ssh on your own computer. Either way, what you do is recorded.

## Log in from the browser {#in-the-browser}

1. Open **Bastion › Machines** and click **Connect** beside the machine. A terminal opens in the browser.

   ![A terminal in the browser, with the machines on the left](/media/guide/terminal-en.webp)

2. You are logged in as the machine's default account. To use another, select it at the top left of the terminal. To open a second machine in a new tab, click it in the list on the left.

3. Click **Files** to upload and download files, or to edit one on the machine.

   ![The Files window, listing a directory](/media/guide/files-en.webp)

To see later what was done, [replay the session](sessions.md).

## Use the ssh on your own computer {#own-client}

To use your own terminal, scp, rsync or VS Code, give Beacon your public key first.

1. Click your initial at the top right and open **Personal settings › My account**. Click **Add SSH key** and paste the content of `~/.ssh/id_ed25519.pub`.

2. On the machine's page, open **Setup** and click **Copy** beside **SSH config**. Paste it into `~/.ssh/config` on your computer.

   ![The SSH config on the machine's page](/media/guide/own-client-en.webp)

3. Log in and copy files as you always do:

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

In VS Code, install the Remote - SSH extension and choose `web-1` from the list of hosts.

To use a password instead of a key, for example in FileZilla or WinSCP, generate a [connection token](../reference/ssh.md#connection-tokens).

## Log in as another account {#another-account}

The SSH config logs you in as the default account. For another, such as `deploy`, put it before the machine's name:

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

## Next {#next}

- [Let a colleague log in](access.md)
- [Replay a session](sessions.md)
- [Log in to a database](databases.md)
