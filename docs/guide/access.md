# Access rules

**Bastion › Access rules** decides who can use which machines, and with which accounts.

## Let a colleague use some machines {#add-a-rule}

A new Beacon comes with one rule, **Everyone: all machines**, so every member can use every machine. To open up only some of them, add your new rules first and delete that one afterwards.

1. Open **Bastion › Access rules** and click **Add rule**.

2. Under **Granted to**, choose a member, a user group or an agent. Under **Machines**, choose individual machines or machine groups. Clusters and databases are chosen in the same dialog.

3. Under **Accounts**, list the machine accounts they can use, for example `deploy`. Leave it empty to allow all accounts.

4. If the access is only needed for a few days, set **Valid until**.

   ![The Add rule dialog with a member, a machine and an end date](/media/guide/access-rule-add-en.webp)

5. Click **Add rule**. It takes effect immediately.

6. Back in the list, open **Everyone: all machines** and click **Delete rule**.

::: warning
The moment you delete **Everyone: all machines**, anyone not covered by another rule is disconnected. Check that the rules you need are in place first.
:::

Two things to know:

- Rules do not limit owners. An owner can always use every machine.
- A colleague's agent does not inherit their access. It needs a rule of its own, and it can never reach more machines than the colleague can.

## Take access away {#take-away}

Open the rule and click **Delete rule**. Any session that depended on this rule alone is closed immediately.

A rule with a **Valid until** date ends by itself when the time comes. You do not need to delete it.

## See who can use a machine {#who}

Open the machine's page and go to **Authorised users**. For each person it shows the accounts they can use and the rule that grants them.

![Authorised users on a machine's page, with accounts and rules](/media/guide/access-who-en.webp)

To see it the other way round, which machines one person can use, filter **Access rules** by **Granted to**.

## Pause all access {#stop}

In an emergency, when everyone has to stop right now, go to **Bastion › SSH access** and click **Pause all SSH access**.

Every session, of people and of agents, is closed, and nobody can reach a machine, a cluster or a database. While access is paused, the **Machines** page shows "SSH access is paused for all machines." at the top, and anyone who tries to connect is told the same.

To resume, click **Resume SSH access** on this page or beside that message on the **Machines** page. Pausing and resuming take an operator or an owner. An agent cannot resume access.

## Next {#next}

- [Log in to a machine](login.md)
- [Replay a session](sessions.md)
- [Permissions reference](../reference/permissions.md#access-rules)
