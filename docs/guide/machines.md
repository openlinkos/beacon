# Machines

The more people and agents need to log in to your servers, the harder the keys you hand out are to take back. Once a machine is added to Beacon, people and agents log in through Beacon, each with their own access, and nobody's key has to be kept on the machine. Everything they do after logging in can be replayed.

## Add a machine {#add-a-machine}

Beacon must be able to reach the machine's SSH port. To add the server Beacon itself runs on, use its LAN or public address: with the Compose installation, `localhost` is Beacon's own container.

1. Open **Bastion › Machines** and click **Add machine**. The **Name** takes lower-case letters, digits and dashes, for example `web-1`. Write the **Address** as `host:port` if the port is not 22. Then click **Add machine**.

   ![The Add machine dialog with a name and an address](/media/guide/machine-add-en.webp)

2. On the machine's page, which opens next, click **Run setup**. Under **Username**, enter root or an account that can use sudo, then its password or private key, and click **Set up**.

   ![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

   The password or key is used once and not kept. If you would rather not enter it, click **Copy**, run the script on the machine as root, then click **Check SSH**.

3. Once the status changes to **Ready**, click **Connect** to log in.

   ![The machine's page, showing Ready](/media/guide/machine-ready-en.webp)

The setup script creates an account called `beacon` on the machine and makes the machine trust certificates signed by Beacon.

## Limit what the account can do {#limit-the-account}

What someone can do after logging in depends on the account's permissions on the machine. To let `beacon` restart nginx and nothing else, add this line to `/etc/sudoers.d/beacon`:

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

For another account, such as `deploy`, click **Add account** under **Accounts** on the machine's page, then run the setup script again to create it on the machine.

## Add many machines at once {#import}

If you have many machines, import them from one CSV file. Its first line names the columns:

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

Click the import button beside **Add machine**, then **Choose CSV file**. Every row is checked first: a row with a problem shows the reason and is not imported. When the rows are right, click **Import N machines**. One file can hold up to 500 machines.

Each imported machine still needs the setup script run once. Copy it from the import results. To use a `groups` column, create the machine groups first.

## Add a machine on a private network {#behind-nat}

A machine that Beacon cannot reach directly can still be added: it can [connect to Beacon itself](../reference/ssh.md#behind-nat) or be [reached through another machine](../reference/ssh.md#gateway).

## Next {#next}

- [Log in to a machine](login.md)
- [Authorise a member to log in](access.md)
- [Authorise an agent to take over your work](agents.md)
