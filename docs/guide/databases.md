# Databases

By the end of this page people and agents use a PostgreSQL or MySQL database through Beacon, and none of them holds its password. Beacon keeps the login sealed, signs in to the server for whoever comes, and records every statement. How a connection goes:

- the caller comes to Beacon: with their own client (`psql`, `mysql`, a driver) through the SSH channel, with `run_command`, or on the console's **Databases** page;
- Beacon checks who they are, the scope `machines:ssh` and an access rule that lets them use the database, as the account they name;
- Beacon signs in to the server with the login it keeps for that account, over TLS when the database says so, from its own host or through a machine;
- the connection is a session, and each statement a record with its rows or its error and how long it took.

Because Beacon makes the connection to the server itself, it reads every statement even when the server requires TLS: the TLS is Beacon's.

Beacon's job here is the channel, the custody of the login and the record, not policy. It filters no statement and approves none: an account that may only read is a database login with only those rights, which an administrator keeps for an account of its own. The pause switch stops everything. Afterwards, a person or an agent reads in the record what was done.

You need:

- Beacon running with the SSH channel on: it records the sessions ([Turn it on](machines.md#turn-it-on)).
- For your own client: the channel's public address, and your SSH key registered in Beacon ([Connect as yourself](machines.md#connect-as-yourself)).

## Add a database {#add-a-database}

A database has a name, an engine (`postgres` or `mysql`), an address, how Beacon reaches it, how it checks its TLS, and one or more accounts: the names clients sign in as and access rules go by. In the console, **Databases › Add database**. Through the API:

```bash
curl -s -X POST -H "Authorization: Bearer $BEACON_TOKEN" https://beacon.example.com/api/v1/databases -d '{
  "name": "orders", "engine": "postgres", "address": "127.0.0.1:5432", "via": "db-1",
  "tls": "verify", "ca": "-----BEGIN CERTIFICATE-----…", "default_database": "orders",
  "accounts": [{"name": "ro", "note": "reads"}, {"name": "rw", "note": "the application"}],
  "labels": {"env": "prod"}, "note": "orders, primary"
}'
```

On the centre, `beacon database add` does the same:

```bash
docker exec beacon beacon database add orders -engine postgres -address 127.0.0.1:5432 -via db-1 -tls require \
  -default-database orders -accounts "ro:reads,rw:the application" -labels env=prod -note "orders, primary"
```

It prints the commands that keep a login and give access. `database list` lists the databases and whether a login is kept for each account; `database set NAME` changes what its flags give (`-via -` for none); `database remove NAME` removes one with its logins ([Command line](../reference/cli.md#beacon-database)).

- **address** is `host` or `host:port` (5432 for PostgreSQL and 3306 for MySQL by default), as the server is dialled.
- **via** names the machine Beacon reaches the database through, as it reaches a machine behind a gateway: it signs in to that machine with a certificate for its default account that forwards ports and nothing else, and asks it for a channel to the address, which that machine resolves in its own network. So `127.0.0.1` there is the database on the machine itself. The machine's sshd must allow TCP forwarding to the address (`AllowTcpForwarding`, and `PermitOpen` if set). It is a machine reached over SSH and behind no gateway: Beacon goes through one machine at most. Without `via`, Beacon dials the address from its own host; a database at this host's own address or link (`localhost`, `127.0.0.1`, `169.254.…`) is refused (`machine.forbidden`): reach it through the machine it runs on. Only `beacon database add` on the host adds one there, as only `beacon machine add` on the host adds a machine there.
- **tls** is `off`, `require` (encrypted, the server's certificate not checked) or `verify` (checked against `ca`, PEM, or the system's roots, for `tls_server_name` or the address's host).
- **default_database** is the database on the server a connection signs in to when the client names none.
- Databases sit in machine groups and carry labels, as clusters do, so that access rules select them the same way. A critical (core) database, one reached through a critical machine, and the mark itself take an owner.
- Adding, changing and removing a database takes `machines:write` with access to all machines, as changing machines does, or `beacon database` on the host. Each change is in the audit log (`database_add`, `database_update`, `database_remove`) and echoed to the chat.

## Keep its logins {#logins}

For each account, Beacon keeps a login: the server's user name and its password. In the console, the database's drawer, **Logins**. Through the API, as a person signed in to the console:

```
PUT /api/v1/databases/orders/accounts/ro/login
{"user": "orders_ro", "password": "…"}
```

On the centre, with the password on standard input or in a file, never as an argument:

```bash
printf '%s\n' 'the-password' | docker exec -i beacon beacon database login orders -account ro -user orders_ro -password-file -
```

`-account` may be left out on a database of one account; `-clear` forgets the login.

- Only a person who may change the database, or `beacon database login` on the host, gives Beacon a login; a token or an agent may not.
- The login is sealed with a key derived from the master key, bound to the database, its registration and the account, and never shown again: views say only `login_set`, when and by whom. A user name or a password left out keeps the one kept. `DELETE` on the same path forgets it. The audit log (`database_login_set`, `database_login_clear`) and the chat say that it was set, never what it is.
- **A kept login goes only where it was kept for.** Changing the database's address, the machine it is reached through or how its TLS is checked forgets every login it keeps; so does removing an account, and adding the database again (`replace`), which is a new registration. Set them again after such a change: nobody who may change a database can send its password somewhere else.
- Beacon signs in to PostgreSQL with SCRAM-SHA-256 (checking the server's proof), MD5, or a password in clear text over TLS only; to MySQL and MariaDB with `caching_sha2_password` (its full authentication over TLS, or with the server's RSA key), `mysql_native_password`, or `mysql_clear_password` over TLS only.

Give each account the rights you want people and agents to have through it, in the database itself: `GRANT SELECT` for a reading account, say. Beacon adds no restriction of its own.

### Check a login {#check}

A login is checked as soon as it is kept, and again with **Check** beside each account in **Logins**: Beacon reaches the server the way a statement would (from its host or through the machine, with the database's TLS settings), signs in with the login it keeps and signs out at once, running nothing and opening no session. It says whether it signed in (with the server's version), and otherwise why not: no login kept, the server unreachable, TLS failed, the login refused (in the server's words), or something answering that does not speak the engine's protocol. A wrong password shows there, not at the first use. Through the API, `POST /api/v1/databases/orders/accounts/ro/check`, for whoever may use the database as the account or may change databases; each check is in the audit log (`database_check`), and nothing of the login is in the answer.

## Let people and agents use it {#access}

An access rule lets its subjects use the databases it selects, as it lets them use its machines and clusters: all of them, by name, by machine group or by label. `database_accounts` names the accounts they use; none is every account.

```
POST /api/v1/access-rules
{"name": "on call: orders, reading", "subjects": [{"kind": "group", "name": "oncall"}, {"kind": "agent", "name": "claude-code"}],
 "databases": {"names": ["orders"]}, "database_accounts": ["ro"]}
```

In the console, an access rule's form has **Databases** and their accounts beside **Machines** and **Kubernetes clusters**. On the centre:

```bash
docker exec beacon beacon access add -name "on call: orders, reading" -subjects group:oncall,agent:claude-code \
  -databases orders -database-accounts ro
```

- Using a database takes `machines:ssh`. A person or an agent whose rules give databases and no machine keeps it, to sign in to the SSH channel.
- An owner uses every database as every account. Anyone else needs a rule; an agent needs a rule of its own, and its owner must be able to use the database as the account too.
- An OAuth sign-in (MCP) whose consent named machines, rather than all of them, uses no database.
- Taking access away closes what is open on the database at once; so do changing its route, removing it, the agent or its token, and the pause switch ([Stop an agent, pause everything](stop.md)).

## Use it with your own client {#own-client}

Sign in to the SSH channel as yourself, as for the menu, and forward a local port to the database by its name: the forward's host is the database, whatever port it names.

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

```bash
ssh -N -o HostKeyAlias=beacon -L 13306:orders:3306 -p 17002 alice@beacon.example.com
mysql -h 127.0.0.1 -P 13306 -u ro --ssl-mode=DISABLED orders
```

- No password is asked for: your SSH identity is the authentication, and Beacon answers the client's sign-in itself. A password the client sends anyway is passed over, never kept.
- So the forward lets in, as you, whatever reaches its local port: `ssh -L` listens on your machine's loopback, which every user and program on that machine can reach. Forward from a machine only you use, and close the forward when you are done; Beacon records each connection under your name.
- The client's user names the account. When it names none of the database's accounts (`psql` sends your login name), Beacon takes the one account you may use, and says which there are when you may use several.
- The client's database is the database on the server; when it names none, or only its user (as `libpq` does by default), the database's `default_database`.
- Beacon offers your client no TLS: the SSH channel encrypts that side. `sslmode=prefer` (`psql`'s default) and `--ssl-mode=PREFERRED` work too; a client that requires TLS (`sslmode=require`, `--ssl-mode=REQUIRED`) is refused. Beacon's own connection to the server uses TLS as the database says.
- `GET /api/v1/databases` gives the `ssh` command for each database you may use (`forward`), and so does MCP's `list_machines`, under `databases`. An agent uses the same `ssh`, signed in with its own key. The console's database drawer shows both commands under **Use it with your own client**, and says so when the channel has no public address yet or you have no SSH key in Beacon.
- Ctrl-C in `psql` sends a cancel request on a connection of its own, through the same forward; Beacon passes it to the server.
- When Beacon cannot let a client in, the client prints why, after `beacon:`: no rule gives the account, Beacon keeps no login for it, or the server refused the login.

## Run a statement {#run}

`run_command` with `database` instead of machines runs one statement there, as the account you name (none: the one you may use), and answers its `columns`, its `rows` (as text; null for NULL; the first 100), its `row_count`, its `tag` and the server's `error`:

```json
{"database": "orders", "account": "ro", "command": "SELECT id, state FROM orders ORDER BY id DESC LIMIT 5"}
```

The REST API's twin is `POST /api/v1/databases/orders/run` with `statement`, `account`, `database` (on the server), `timeout` (60 seconds by default, at most 600) and `rows` (100 by default, at most 1000). In the console, the database's drawer, **Run SQL**, runs a statement as one of the accounts you may use that Beacon keeps a login for, asks for up to 1000 rows and shows them as a table, a long value scrolled in its cell, with what was run on the database below it. A longer result says how many rows it shows and links to the session, whose page has the whole result.

- Each run is a connection of its own: a transaction does not outlive the statement. Several statements separated by semicolons answer the last one's result, as `psql -c` does.
- A long result is cut: `next` says how many rows the answer holds and how to read the rest, which is the statement's output (below).
- A statement that runs past its timeout has its connection closed (`timed_out`); a transaction is then rolled back by the server.
- `database.no_login` says Beacon keeps no login for the account, `database.sign_in` that the server refused it, `database.unreachable` that it could not be reached, `access.denied` that no rule lets you use the account.

## What is recorded {#record}

Everything is read through the routes the record already has, so a person or an agent can reconstruct what happened:

- **Each connection** is a session of kind `database`, machine `database:orders`, account the database's account, with who, how (`ssh`, `mcp`, `api`, `console`), the agent run and its reason, the server's user Beacon signed in as and the database, how many statements, and the machine it went through (`gateway`). It is recorded as asciicast v3, each statement and what came of it, to replay in **Sessions**, watch live and end there (`POST /api/v1/sessions/{id}/terminate`). Its audit entry is `database_session`.
- **Each statement** is a command record of kind `sql` (`GET /api/v1/commands?machine=database:orders&kind=sql`): who, the database and the account, the statement's text, the database and the server's user it went to, whether it was prepared, and, from the server's answer, its `rows` (returned or affected) or its `error` (code and message), and its `duration_ms`. Statements are searched and exported as CSV as any command, and are on the [timeline](reconstruct.md) (`database=orders`) and in its bundle.
- **Its output** (`GET /api/v1/commands/{seq}/output`, `get_session` with `command`): for a statement Beacon ran, the result as text, up to 10,000 rows and 1 MiB, because it is what Beacon showed whoever ran it, as a command's output is kept, so that a reader sees what the agent saw. For a statement your own client sent, a line with its rows or its error and the time it took: the rows go to your client and are not kept, since a forward can carry a whole dump, and keeping it would copy the database into Beacon's record.
- **Never** the password, which nobody reads back and no record holds, nor the values bound to a prepared statement's parameters, which may hold secrets, nor the data of `COPY` and `LOAD DATA LOCAL INFILE`. A literal that a statement sets a password with (`PASSWORD '…'`, `IDENTIFIED BY '…'`) is recorded as `'***'`, as far as can be told; a statement over 16 KiB is cut, with a marker.
- **Nothing passes unrecorded.** Beacon reads every statement on its way, and the connection waits for the record rather than outrun it. A recording that cannot be written, or reaches its 16 MiB limit, closes the session.

Who covers a database (an owner, or a rule that gives it) sees its sessions and statements, with the scopes that read sessions; anyone else does not.

## Limits {#limits}

- PostgreSQL, MySQL and MariaDB only. Other databases are reached with a forward through a machine, which records nothing of their protocol ([Reach a database](machines.md#databases)).
- Signing in with Kerberos or GSSAPI, client certificates, `sha256_password`, `client_ed25519` or several factors is not supported.
- A statement prepared once and run many times is recorded once, when prepared; its later runs are not recorded again. A batch of several statements in one message, or in one sync of PostgreSQL's extended protocol, has its rows counted in the order the server answered.
- A MySQL client is offered neither TLS nor compression.
