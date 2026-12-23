# Databases

## Add a database {#add-a-database}

1. Open **Bastion › Databases**, press **Add database**, and fill in the name, the engine, the address and an account.

   ![The Add database dialog with an address, a machine and an account](/media/guide/database-add-en.webp)

   For a database that only its own machine can reach, enter `127.0.0.1:5432` and choose that machine under **Reached through**.

2. On the database's page, under **Accounts**, press **Set login** and enter the database's user name and password.

3. Open **Query**, type a statement and press **Run**.

   ![The query page, a SELECT statement and its rows](/media/guide/database-query-en.webp)

PostgreSQL, MySQL, SQL Server, MongoDB and Redis work. The password is kept encrypted and not shown again.

After changing the address, **Reached through** or **TLS**, set the login again.

## With your own client {#own-client}

First [add your SSH key](login.md#own-client) to Beacon.

On the database's page, press **Local client** and copy its two lines. Run the first, then the second in another terminal:

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

You do not need the database's password. A graphical client connects to `127.0.0.1:15432` too, with an empty password.

## Let a colleague use it {#share}

Choose it under **Databases** in an [access rule](access.md), and name the accounts they may use under **Database accounts**, for example the read-only `ro`.

Every statement is in **Command records**, with who ran it.

## Next {#next}

- [Limit who may use it](access.md)
- [See the statements that were run](sessions.md)
- [Authorise an agent](agents.md)
