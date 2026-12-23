# Log in

## In the browser {#in-the-browser}

1. Open **Bastion › Machines** and press **Connect** beside a machine.

   ![A terminal in the browser, with the machines on the left](/media/guide/terminal-en.webp)

2. Choose another account above the terminal. Click a machine on the left to open one more.

3. Press **Files** to upload, download or edit files on the machine.

   ![The Files window, listing a directory](/media/guide/files-en.webp)

What is done on a machine is recorded, and can be [replayed](sessions.md) later.

## With your own ssh {#own-client}

Before the first use, an owner fills in **Public address** under **Bastion › SSH access**, for example `beacon.example.com:17002`.

1. Click your picture at the top right, open **Personal settings › My account**, press **Add SSH key**, and paste the content of `~/.ssh/id_ed25519.pub`.

2. On the machine's page, under **Setup**, copy the **SSH config** into `~/.ssh/config` on your computer.

   ![The SSH config on the machine's page](/media/guide/own-client-en.webp)

3. Log in and copy files as you always do:

   ```bash
   ssh web-1
   scp app.tar.gz web-1:/tmp/
   ```

In VS Code, install the Remote - SSH extension and choose `web-1`.

## As another account {#another-account}

Put the account before the machine:

```bash
ssh -p 17002 deploy@web-1@beacon.example.com
```

For a client that cannot use a key, make a [connection token](../reference/ssh.md#connection-tokens).

## Next {#next}

- [Let a colleague in](access.md)
- [Replay what was done](sessions.md)
- [Log in to a database](databases.md)
