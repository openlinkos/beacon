# Machines

Add a machine to Beacon to log in to it from the browser, run commands on it in bulk, and see who did what on it.

## Add a machine {#add-a-machine}

First make sure Beacon can reach the machine's SSH port.

1. Open **Bastion › Machines** and click **Add machine**. The **Name** takes lower-case letters, digits and dashes, for example `web-1`. Write the **Address** as `host:port` if the port is not 22. Then click **Add machine**.

   ![The Add machine dialog with a name and an address](/media/guide/machine-add-en.webp)

2. The machine's page opens next. Click **Run setup**. Under **Username**, enter root or an account that can use sudo, then its password or private key, and click **Set up**.

   ![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

   Beacon uses the password or key this once and does not keep it. If you would rather not enter it, click **Copy**, run the script on the machine as root yourself, then click **Check SSH**.

3. Once the status changes to **Ready**, click **Connect** to log in.

   ![The machine's page, showing Ready](/media/guide/machine-ready-en.webp)

The setup script creates an account called `beacon` on the machine and makes it trust certificates signed by Beacon. A certificate expires after 5 minutes, so nobody's key has to be stored on the machine.

## Limit what the account can do {#limit-the-account}

What someone can do after logging in through Beacon depends on the account's permissions on the machine. For example, to let `beacon` restart nginx and nothing else, add this line to `/etc/sudoers.d/beacon`:

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

If you need another account, such as `deploy`, click **Add account** under **Accounts** on the machine's page, then run the setup script again to create it on the machine.

## Add many machines at once {#import}

To add a lot of machines, import a CSV file. The first line names the columns:

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

Click the import button beside **Add machine**, then **Choose CSV file**. Every row is checked first, and a row with a problem shows the reason and is not imported. If all is well, click **Import N machines**. One file can hold up to 500 machines.

After the import, each machine still needs the setup script run once. You can copy it from the import results. To use a `groups` column, create the machine groups first.

## Add a machine on a private network {#behind-nat}

You can still add a machine that Beacon cannot reach, in one of two ways: [have the machine connect to Beacon](../reference/ssh.md#behind-nat), or [connect through another machine](../reference/ssh.md#gateway).

## Next {#next}

- [Log in to a machine](login.md)
- [Let a colleague log in](access.md)
- [Authorise an agent to take over your work](agents.md)
