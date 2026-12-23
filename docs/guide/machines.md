# Machines

## Add a machine {#add-a-machine}

You need a machine whose SSH port Beacon can reach.

1. Open **Bastion › Machines**, press **Add machine**, give a name and an address, and save.

   ![The Add machine dialog with a name and an address](/media/guide/machine-add-en.webp)

2. The machine's page opens. Press **Run setup**, give a root login once, and press **Set up**.

   ![The machine's Setup tab with Run setup marked](/media/guide/machine-setup-en.webp)

   The login is used this once and not kept. You can also copy the script, run it as root yourself, and press **Check SSH**.

3. When the machine says **Ready**, press **Connect**.

   ![The machine's page, showing Ready](/media/guide/machine-ready-en.webp)

The script makes an account called `beacon` that trusts certificates signed by Beacon. They expire within minutes, and no key stays on the machine.

## Limit the account {#limit-the-account}

What someone can do after signing in is up to the account on the machine. To allow restarting one service and nothing else, put this in `/etc/sudoers.d/beacon`:

```
beacon ALL=(root) NOPASSWD: /usr/bin/systemctl restart nginx
```

Add more accounts under **Accounts** on the machine's page.

## Add many at once {#import}

Press the import button beside **Add machine** and choose a CSV file. Its first line names the columns:

```csv
name,address,accounts
web-1,web-1.example.com,beacon
web-2,web-2.example.com:2222,beacon
```

Each machine still needs its setup script run once. To use a `groups` column, make the machine groups first.

## A machine Beacon cannot reach {#behind-nat}

[Let it connect to Beacon](../reference/ssh.md#behind-nat), or [go through another machine](../reference/ssh.md#gateway).

## Next {#next}

- [Log in](login.md)
- [Let a colleague in](access.md)
- [Authorise an agent](agents.md)
