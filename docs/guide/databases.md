# Databases

A person or an agent that needs to query production data usually has to be given the database password first. When Beacon keeps the password, they connect through Beacon, each with their own access. Beacon signs in for them, and every statement they run is recorded.

## Add a database {#add-a-database}

1. Open **Bastion › Databases** and click **Add database**. Enter a **Name**, select the **Engine** (PostgreSQL, MySQL, SQL Server, MongoDB or Redis), enter the **Address**, and under **Accounts** enter the name of an account, for example the read-only `ro`. Then click **Add database**.

   ![The Add database dialog with an address, a machine and an account](/media/guide/database-add-en.webp)

   For a database that accepts connections only from its own machine, enter `127.0.0.1:5432` as the address and select that machine under **Reached through**.

2. On the database's page, under **Accounts**, click **Set login** for the account, enter the database's user name and password, and click **Save**. Beacon tries the login and says whether it works. The password is stored encrypted and never shown again. If it is already in the vault, click **Use vault item** and [choose the item](vault.md#link) instead.

3. Open **Query**, enter a statement and click **Run**.

   ![The query page, a SELECT statement and its rows](/media/guide/database-query-en.webp)

If you later change the address, **Reached through** or **TLS**, the stored password is deleted and you have to set the login again.

## Connect with your own client {#own-client}

You can keep using psql or a graphical client: the connection goes through Beacon, which signs in to the database for you.

[Add your SSH key](login.md#own-client) to Beacon, then click **Local client** on the database's page. Run the first of its two commands in a terminal and leave it running, then run the second in another terminal:

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

For a graphical client, connect to `127.0.0.1:15432` and leave the password empty. If the client insists on a password, enter anything.

## Give a member access to a database {#share}

Before a member or an agent can use the database, add a rule under [Access rules](access.md): select the database under **Databases**, and under **Database accounts** enter the accounts they can use, for example `ro`.

Every statement they run is in **Command records**.

## Next {#next}

- [Set who can use a database](access.md)
- [See the statements that were run](sessions.md)
- [Authorise an agent to take over your work](agents.md)
