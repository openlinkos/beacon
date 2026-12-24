# Access rules

Not everyone on a team needs to log in to every machine. Access rules decide who can use which machines, as which account and until when. You set them under **Bastion › Access rules**.

## Let a colleague use some machines {#add-a-rule}

A newly installed Beacon has one rule, **Everyone: all machines**, so every member can use every machine. To open only some of them, add your own rules first and delete that one afterwards.

1. Open **Bastion › Access rules** and click **Add rule**.

2. Under **Granted to**, choose a member, a user group or an agent. Under **Machines**, choose machines or machine groups. Clusters and databases are chosen in the same dialog.

3. Under **Accounts**, list the machine accounts they can use, for example `deploy`. Leave it empty to allow every account.

4. For access that should end, set **Valid until**.

   ![The Add rule dialog with a member, a machine and an end date](/media/guide/access-rule-add-en.webp)

5. Click **Add rule**. It takes effect immediately.

6. Back in the list, open **Everyone: all machines** and click **Delete rule**.

::: warning
Deleting **Everyone: all machines** immediately disconnects anyone no other rule covers. Add the rules you need first.
:::

Rules do not limit owners, who can always use every machine.

A colleague's agent needs a rule of its own, and never reaches more machines than the colleague can.

## Take access away {#take-away}

When access is no longer needed, open its rule and click **Delete rule**. Any session that depended on this rule alone is closed immediately.

A rule with a **Valid until** date ends on that date without being deleted.

## See who can use a machine {#who}

On the machine's page, open **Authorised users**. For each person it shows the accounts they can use and the rule that grants them.

![Authorised users on a machine's page, with accounts and rules](/media/guide/access-who-en.webp)

To see which machines one person can use, filter **Access rules** by **Granted to**.

## Pause all access {#stop}

In an emergency, when everyone has to stop, open **Bastion › SSH access** and click **Pause all SSH access**.

Every session, of people and of agents, is closed, and nobody can reach a machine, a cluster or a database. While access is paused, the **Machines** page shows "SSH access is paused for all machines." at the top, and anyone who tries to connect is told the same.

To resume, click **Resume SSH access** on the same page or beside that message. Pausing and resuming take an operator or an owner. An agent cannot resume access.

## Next {#next}

- [Log in to a machine](login.md)
- [Replay a session](sessions.md)
- [Read the access rules in detail](../reference/permissions.md#access-rules)
