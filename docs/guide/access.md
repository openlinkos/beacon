# Access rules

## Let a colleague use some machines {#add-a-rule}

A new Beacon lets everyone use every machine. To limit that, first open **Everyone: all machines** under **Bastion › Access rules** and press **Delete rule**. Rules do not limit owners.

1. Open **Bastion › Access rules** and press **Add rule**.

2. Under **Granted to**, choose a member, a user group or an agent. Under **Machines**, choose machines or machine groups.

3. Under **Accounts**, name the accounts they may use. Leave it empty for all of them.

4. To give access for a while only, fill in **Valid until**.

   ![The Add rule dialog with a member, a machine and an end date](/media/guide/access-rule-add-en.webp)

5. Press **Add rule**. It applies at once.

A colleague's agents need a rule of their own, and reach only machines the colleague may use too. Clusters and databases are chosen in the same dialog.

## Take it away {#take-away}

Open the rule and press **Delete rule**. Sessions that only this rule allowed close at once.

When **Valid until** comes, the access ends by itself.

## See who may use a machine {#who}

Open **Authorised users** on the machine's page. Beside each name are the accounts they may use and the rule that lets them in.

![Authorised users on a machine's page, with accounts and rules](/media/guide/access-who-en.webp)

To see what one person may use, filter **Access rules** by **Granted to**.

## Stop everything {#stop}

Under **Bastion › SSH access**, press **Pause all SSH access**. Every session of people and agents closes, and nobody reaches a machine, a cluster or a database until someone resumes it.

## Next {#next}

- [Log in to a machine](login.md)
- [Replay what was done](sessions.md)
- [Permissions reference](../reference/permissions.md#access-rules)
