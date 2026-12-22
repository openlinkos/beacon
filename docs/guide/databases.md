# Databases

Use a PostgreSQL, MySQL, Microsoft SQL Server, MongoDB or Redis database through Beacon, which keeps its login: the people and agents who use it do not hold its password.

You need:

- Beacon running with the SSH channel on ([Turn it on](machines.md#turn-it-on)).
- For your own client: the channel's public address, and your SSH key registered in Beacon ([Connect as yourself](machines.md#connect-as-yourself)).

## Add a database {#add-a-database}

A database has:

- a name;
- an engine: `postgres`, `mysql`, `sqlserver`, `mongodb` or `redis`;
- an address, how Beacon reaches it, and how it checks its TLS;
- one or more accounts: the names clients sign in as and access rules go by.

In the console, **Databases › Add database**. Through the API:

```bash
curl -s -X POST -H "Authorization: Bearer $BEACON_TOKEN" https://beacon.example.com/api/v1/databases -d '{
  "name": "orders", "engine": "postgres", "address": "127.0.0.1:5432", "via": "db-1",
  "tls": "verify", "ca": "-----BEGIN CERTIFICATE-----…", "default_database": "orders",
  "accounts": [{"name": "ro", "note": "reads"}, {"name": "rw", "note": "the application"}],
  "labels": {"env": "prod"}, "note": "orders, primary"
}'
```

On the centre, with `beacon database add`:

```bash
docker exec beacon beacon database add orders -engine postgres -address 127.0.0.1:5432 -via db-1 -tls require \
  -default-database orders -accounts "ro:reads,rw:the application" -labels env=prod -note "orders, primary"
docker exec beacon beacon database add docs -engine mongodb -address docs.example.com -tls verify \
  -default-database shop -auth-source admin -accounts "ro:reads"
docker exec beacon beacon database add cache -engine redis -address 127.0.0.1 -via cache-1 -accounts ro
```

It prints the commands that keep a login and give access. The other commands ([Command line](../reference/cli.md#beacon-database)):

- `database list` lists the databases, and whether a login is kept for each account;
- `database set NAME` changes what its flags give (`-via -` for none);
- `database remove NAME` removes one with its logins.

The fields:

- **address** is `host` or `host:port`. Without a port, the engine's own: 5432 for PostgreSQL, 3306 for MySQL, 1433 for SQL Server, 27017 for MongoDB and 6379 for Redis. A SQL Server named instance is reached by its port.
- **via** names the machine Beacon reaches the database through. Without it, Beacon dials the address from its own host.
- **tls** is `off`, `require` (encrypted, the server's certificate not checked) or `verify` (checked against `ca`, PEM, or the system's roots, for `tls_server_name` or the address's host).
- **default_database** is the database used when the client names none. For Redis it is a number (`0`, `1`, …); for MongoDB, none is `admin`.
- **auth_source** is MongoDB's alone: the database its users are defined in (none: `admin`). A change of it keeps the logins.

Databases sit in machine groups and carry labels, for access rules to select them by. A critical (core) database, one reached through a critical machine, and the mark itself take an owner.

**Through a machine (`via`).** Beacon signs in to that machine as its default account and forwards to the address, which the machine resolves. So `127.0.0.1` there is the database on the machine itself.

- The machine's sshd must allow TCP forwarding to the address (`AllowTcpForwarding`, and `PermitOpen` if set).
- It is a machine reached over SSH and behind no gateway: Beacon goes through one machine at most.

**From Beacon's own host (no `via`).** A database at this host's own address or link (`localhost`, `127.0.0.1`, `169.254.…`) is refused (`machine.forbidden`): reach it through the machine it runs on. Only `beacon database add` on the host adds one there.

Adding, changing and removing a database takes `machines:write` with access to all machines, or `beacon database` on the host. Each change is in the audit log (`database_add`, `database_update`, `database_remove`) and echoed to the chat.

## Keep its logins {#logins}

For each account, Beacon keeps a login: the server's user name and its password. In the console, choose **Set login** beside the account, under **Accounts** on the database's page. Through the API, as a person signed in to the console:

```
PUT /api/v1/databases/orders/accounts/ro/login
{"user": "orders_ro", "password": "…"}
```

On the centre, with the password on standard input or in a file, never as an argument:

```bash
printf '%s\n' 'the-password' | docker exec -i beacon beacon database login orders -account ro -user orders_ro -password-file -
```

`-account` may be left out on a database of one account; `-clear` forgets the login. In the console, **Change login** and **Forget login** are in the account's **…** menu.

- Only a person who may change the database, or `beacon database login` on the host, gives Beacon a login. A token or an agent may not.
- The login is sealed with a key derived from the master key, and never shown again: views say only `login_set`, when and by whom.
- A user name or a password left out keeps the one kept. `DELETE` on the same path forgets it. The audit log (`database_login_set`, `database_login_clear`) and the chat say that it was set, never what it is.
- **Changing the connection forgets the logins.** Changing the database's address, the machine it is reached through or how its TLS is checked forgets every login it keeps. So do removing an account and adding the database again (`replace`). Set them again after such a change.

How Beacon signs in to each engine:

- **PostgreSQL**: SCRAM-SHA-256, MD5, or a password in clear text over TLS only.
- **MySQL and MariaDB**: `caching_sha2_password`, `mysql_native_password`, or `mysql_clear_password` over TLS only.
- **SQL Server**: SQL Server authentication (a login of the server's own, not Windows'). With `tls` `require` or `verify`, Beacon asks for encryption; when the server has it off, only the message that carries the password goes inside TLS, and the rest is not encrypted. With `tls` `off` and a server that encrypts all the same, its certificate is not checked.
- **MongoDB**: SCRAM-SHA-256, or SCRAM-SHA-1 for a user that has only that. MongoDB 3.6 or later.
- **Redis**: a user of Redis's access control lists (Redis 6 and later). For `requirepass`, Redis 5 and earlier included, keep the login with the user name `default` and that password.

Give each account the rights you want people and agents to have through it, in the database itself: `GRANT SELECT` for a reading account, a MongoDB role of `read`, a Redis ACL user with `+@read`, say. Beacon adds no restriction of its own and filters no statement.

### Check a login {#check}

The console checks a login as soon as you save it, and again with **Check connection** beside the account under **Accounts**. A login kept through the API or on the centre is not checked automatically. A check signs in and out, running nothing and opening no session.

It gives the server's version, or why it failed: no login kept, the server unreachable, TLS failed, the login refused (in the server's words), or something answering that does not speak the engine's protocol.

Through the API, `POST /api/v1/databases/orders/accounts/ro/check`, for whoever may use the database as the account or may change databases. Each check is in the audit log (`database_check`).

## Let people and agents use it {#access}

An access rule lets its subjects use the databases it selects, as it lets them use its machines and clusters: all of them, by name, by machine group or by label. `database_accounts` names the accounts they use; none is every account.

```
POST /api/v1/access-rules
{"name": "orders, reading", "subjects": [{"kind": "group", "name": "ops"}, {"kind": "agent", "name": "claude-code"}],
 "databases": {"names": ["orders"]}, "database_accounts": ["ro"]}
```

In the console, an access rule's form has **Databases** and **Database accounts**. On the centre:

```bash
docker exec beacon beacon access add -name "orders, reading" -subjects group:ops,agent:claude-code \
  -databases orders -database-accounts ro
```

- Using a database takes `machines:ssh`, even when the rules give no machine.
- An owner uses every database as every account. Anyone else needs a rule. An agent needs a rule of its own, and its owner must be able to use the database as the account too.
- An OAuth sign-in (MCP) whose consent named machines, rather than all of them, uses no database.
- Taking access away closes what is open on the database at once. So do changing its route, removing it, the agent or its token, and the pause switch ([Pause access](stop.md)).

## Use it with your own client {#own-client}

Sign in to the SSH channel as yourself, and forward a local port to the database by its name. The forward's host is the database, whatever port it names.

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

```bash
ssh -N -o HostKeyAlias=beacon -L 13306:orders:3306 -p 17002 alice@beacon.example.com
mysql -h 127.0.0.1 -P 13306 -u ro --ssl-mode=DISABLED orders
```

```bash
ssh -N -o HostKeyAlias=beacon -L 11433:mssql:1433 -p 17002 alice@beacon.example.com
sqlcmd -S 127.0.0.1,11433 -U ro -P beacon -No -d orders
```

```bash
ssh -N -o HostKeyAlias=beacon -L 17017:docs:27017 -p 17002 alice@beacon.example.com
mongosh "mongodb://127.0.0.1:17017/shop?directConnection=true"
```

```bash
ssh -N -o HostKeyAlias=beacon -L 16379:cache:6379 -p 17002 alice@beacon.example.com
redis-cli -p 16379
```

- **No password is asked for.** One the client sends anyway is passed over, not kept.
- **So the forward lets in, as you, whatever reaches its local port.** `ssh -L` listens on your machine's loopback, which every user and program on that machine can reach. Forward from a machine only you use, and close the forward when you are done.
- **The client's user names the account.** When it names none of the database's accounts (`psql` sends your login name), Beacon takes the one account you may use, and says which there are when you may use several.
- **The client's database** is the database on the server. When it names none, or only its user (as `libpq` does by default), it is the database's `default_database`.
- **Beacon offers your client no TLS**: the SSH channel encrypts that side. `sslmode=prefer` (`psql`'s default) and `--ssl-mode=PREFERRED` work too. A client that requires TLS (`sslmode=require`, `--ssl-mode=REQUIRED`, `sqlcmd -N m`, `mongosh --tls`, `redis-cli --tls`) is refused.
- **The commands**: the console's database page shows both under **Local client**; `GET /api/v1/databases`, and MCP's `list_machines` under `databases`, give the `ssh` command (`forward`). An agent uses the same `ssh`, signed in with its own key.
- **When Beacon cannot let a client in**, the client prints why, after `beacon:`: no rule gives the account, Beacon keeps no login for it, or the server refused the login.

For each engine's client:

- **SQL Server**
  - its user names the account, and its database (`-d`) the database;
  - its password, which `sqlcmd` wants (any will do), is passed over;
  - use `-No` (`Encrypt=Optional` for a driver). A client that requires encryption (`-N m`, `-N s`, TDS 8's strict encryption) cannot connect.
- **MongoDB**
  - To name the account among several, sign in with PLAIN and any password: `mongosh "mongodb://ro:beacon@127.0.0.1:17017/shop?directConnection=true&authMechanism=PLAIN&authSource=%24external"`.
  - SCRAM, `mongosh`'s default when a user is given, is refused.
- **Redis**
  - The first command's user names the account (`redis-cli --user ro --pass beacon` sends `AUTH ro beacon`); with none, Beacon takes the one you may use.
  - A later `AUTH`, or `HELLO`'s `AUTH`, does not change the account.
  - `-n` and `SELECT` choose the database as usual.
  - Passwords in replies are hidden: `CONFIG GET` answers the settings that hold one (`requirepass`, `masterauth` and the like) as `***`, and `ACL GETUSER` and `ACL LIST` answer the password hashes hidden, as [run_command does](#record). After `SUBSCRIBE`, `MONITOR`, `CLIENT REPLY OFF` and the like, any reply shaped like one of those answers is hidden.

## Run a statement {#run}

`run_command` with `database` instead of machines runs one statement there, as the account you name (none: the one you may use). It answers the statement's `columns`, its `rows` (as text; null for NULL; the first 100), its `row_count`, its `tag` and the server's `error`:

```json
{"database": "orders", "account": "ro", "command": "SELECT id, state FROM orders ORDER BY id DESC LIMIT 5"}
```

For MongoDB, `command` is a command document as JSON, its first key the command's name. Extended JSON's `$oid`, `$date`, `$numberLong`, `$numberDecimal` and the rest are read as the values they stand for. For Redis, it is a command line, as `redis-cli` reads one, with its quotes and escapes:

```json
{"database": "docs", "command": "{\"find\": \"orders\", \"filter\": {\"state\": \"open\"}, \"limit\": 10}"}
{"database": "cache", "command": "HGETALL session:42"}
```

Their answer is the `reply`, as JSON.

- **MongoDB's reply** is relaxed Extended JSON: `{"$oid": …}`, `{"$date": …}`, and a 64-bit integer beyond 2^53 as `{"$numberLong": "…"}`. `row_count` is the documents of a cursor's first batch, or a write's `n`. Its error is `ok: 0`, or a write's first `writeErrors` (`code`, the `codeName` as `state`, `errmsg` as `message`).
- **Redis's reply** has its type in `reply_type` (`bulk string of 12 bytes`, `array of 3 elements`, `integer`, `nil`), and its error's first word (`ERR`, `WRONGTYPE`) as `code`. The value is written:
  - a string as a string, one that is not UTF-8 as `redis-cli` writes it, with `\xHH`;
  - a number as a number; one beyond 2^53, and a big number, as a string;
  - nil as null, an array or a set as an array, a map as an object.

SQL Server's values are text: numbers, `money` with four decimal places, dates and times as SQL Server writes them (`2026-12-07 09:30:00.1234567`), binary data as `0x…`, a `uniqueidentifier` in its usual form.

Through the REST API it is `POST /api/v1/databases/orders/run`, with:

- `statement` and `account`;
- `database`, on the server: for Redis a number; for MongoDB none is the default, else `admin`;
- `timeout`: 60 seconds by default, at most 600;
- `rows`: 100 by default, at most 1000 (MongoDB's documents, Redis's elements).

In the console, open **Query** on the database's page, choose the **Account**, write the statement and choose **Run**:

- one statement for PostgreSQL, MySQL and SQL Server, with up to 1000 rows;
- a command document for MongoDB, a command for Redis.

The limits of a run:

- Each run is a connection of its own: a transaction does not outlive the statement. Several statements separated by semicolons, or a SQL Server batch, answer the last one's result.
- A long result is cut: `next` says how many rows the answer holds and how to read the rest ([below](#record)).
- A MongoDB or Redis reply is cut as the answer holds it (`rows` documents or elements, 30,000 characters of JSON), and `next` says how to narrow the command. A MongoDB cursor's other documents are left on the server, and the cursor closed.
- A statement that runs past its timeout has its connection closed (`timed_out`); a transaction is then rolled back by the server.

| Error | Means |
| --- | --- |
| `database.no_login` | Beacon keeps no login for the account |
| `database.sign_in` | The server refused the login |
| `database.unreachable` | The server could not be reached |
| `access.denied` | No rule lets you use the account |

## What is recorded {#record}

- **Each connection** is a session of kind `database`, machine `database:orders`, account the database's account. It holds who, how (`ssh`, `mcp`, `api`, `console`), the agent run and its reason, the engine, the server's user Beacon signed in as and the database, how many statements, and the machine it went through (`gateway`).

  It is recorded as asciicast v3, to replay in **Sessions**, watch live and end there (`POST /api/v1/sessions/{id}/terminate`). Its audit entry is `database_session`.
- **Each statement or command** is a command record of kind `sql` (`GET /api/v1/commands?machine=database:orders&kind=sql`). It holds:
  - who, the database and the account, and the text;
  - the database and the server's user it went to, and whether it was prepared;
  - from the server's answer, its `rows` (returned or affected; MongoDB's documents; a Redis reply's elements), a Redis reply's type and size (`reply`), or its `error` (code and message);
  - its `duration_ms`.

  Statements are searched and exported as CSV, and are on the [timeline](reconstruct.md) (`database=orders`).
- **What the text is**, for each engine:
  - PostgreSQL and MySQL: the statement as sent. A PostgreSQL function call without a statement is recorded with the function's number (`-- a function call, of the function numbered 2923 (pg_proc's oid)`), and a MySQL command without one as the statement it stands for, with its name (``DROP DATABASE `shop` -- COM_DROP_DB``).
  - SQL Server: a batch's text; each RPC's statement (`sp_executesql`'s, a prepared one's), or `EXEC` and the procedure's name for another procedure; a transaction manager's request as the statement it stands for (`BEGIN TRANSACTION`, `COMMIT TRANSACTION`).
  - MongoDB: the command's name and its collection. Then, for a command that reads or writes documents, its filter (`find orders {"state":"open"}`: `find`'s filter, `count`'s and `findAndModify`'s query, `update`'s and `delete`'s first `q`, `aggregate`'s pipeline). The documents a command writes are counted and not kept (`insert orders [3 documents]`); for another command, its other fields.

    A value whose name looks like a secret (`pwd`, `password`, `token`, `secret`, `credential`, an API or private key) is `***`. The fields a driver adds of itself (`lsid`, `$clusterTime`, `$readPreference`) are left out.
  - Redis: the command and its arguments. The values a command writes are kept out and written as their sizes (`SET session:42 [118 bytes] EX 3600`; `HSET`'s, `LPUSH`'s, `MSET`'s, `XADD`'s fields', `PUBLISH`'s message, `EVAL`'s arguments). Keys, fields read and options are kept. An argument over 16 KiB is recorded by its size.
  - A MongoDB command that is not JSON (`mongosh`'s own syntax, `{createUser: "app", pwd: "…"}`) or a Redis command line whose quotes do not close is not run. It is recorded by its first word and its size (`createUser [beacon: not read as a command, 55 bytes]`).
- **Its output** (`GET /api/v1/commands/{seq}/output`, `get_session` with `command`):
  - For a statement Beacon ran, the result as text (for MongoDB and Redis, the reply the answer held, as indented JSON), up to 10,000 rows and 1 MiB.
  - For a statement your own client sent, a line with its rows, its reply's type or its error, and the time it took. The rows are not kept.
- **Never recorded**:
  - the password;
  - the values bound to a prepared statement's parameters or an RPC's;
  - the data of `COPY`, `LOAD DATA LOCAL INFILE` or SQL Server's bulk load;
  - the documents MongoDB writes, and the values Redis writes.

  A secret a statement or command sets is recorded as `***`, as far as can be told:
  - a literal after `PASSWORD`, `SECRET` or `IDENTIFIED BY` (`CREATE LOGIN app WITH PASSWORD = '***'`), in any of the engine's ways to write one (`$$…$$`, `U&'…'`, `N'…'`, `0x…`, `PASSWORD('…')`, after a comment), and MySQL's `REPLACE '…'` after it. It is hidden to the end of the statement when its quote does not close, and in the server's message about the statement, which may quote it;
  - the password in a connection string (`password=…`, `PWD=…`) or an address (`postgresql://app:…@db.example.com`) a statement holds;
  - Redis's `AUTH` and `HELLO … AUTH`, `CONFIG SET requirepass` and `masterauth`, `ACL SETUSER`'s passwords and hashes (`>***`), `MIGRATE`'s `AUTH`, and Sentinel's `auth-pass` and `sentinel-pass`;
  - SQL Server's `sp_addlogin`, `sp_password` and the procedures like them;
  - MongoDB's `createUser` and `updateUser` (`pwd`), and a sign-in on a connection already open.

  A password among other values (`INSERT INTO users VALUES ('app', '…')`) is recorded as sent.

  Redis's `CONFIG GET` answers those settings' values as `***`, `ACL GETUSER` its password hashes as `***`, and `ACL LIST` each hash as `#` followed by `*`s, in the answer and in the output kept. A statement over 16 KiB is cut, with a marker that gives its size.
- A recording that cannot be written, or reaches its 16 MiB limit, closes the session.
- What your client sends that Beacon cannot read does not reach the server, and closes the session: its `stopped` is `unread`, and `database.unrecorded` says why (`unknown_protocol`, `compressed`, `too_large`).

Who covers a database (an owner, or a rule that gives it) sees its sessions and statements, with the scopes that read sessions; anyone else does not.

## Limits {#limits}

- PostgreSQL, MySQL and MariaDB, SQL Server, MongoDB and Redis only. Other databases (Oracle, ClickHouse, …) are reached with a forward through a machine, which records nothing of their protocol ([Reach a database](machines.md#databases)).
- Beacon reaches one server: not a MongoDB replica set's or sharded cluster's other members (connect with `directConnection=true`), nor the nodes a Redis Cluster redirects to (`MOVED`), nor Sentinel.
- Signing in with Kerberos or GSSAPI, client certificates, `sha256_password`, `client_ed25519`, several factors, Windows or Microsoft Entra authentication (SQL Server), x.509, LDAP or AWS IAM (MongoDB) is not supported.
- A statement prepared once and run many times is recorded once, when prepared; its later runs are not recorded again. A batch of several statements in one message, or in one sync of PostgreSQL's extended protocol, has its rows counted in the order the server answered.
- A MySQL client is offered neither TLS nor compression; a MongoDB client, no compression; a SQL Server client, no MARS, and none of LOGIN7's feature extensions (session recovery, UTF-8, Always Encrypted) is passed on.
- These close the session (`unread`): MySQL's `COM_CLONE`, MongoDB's compressed messages and those older than `OP_MSG` (`OP_INSERT`, `OP_UPDATE`, `OP_DELETE`), and a Redis `HELLO` with `AUTH` in another form than `HELLO 3 AUTH name password SETNAME name` (`SETNAME` may be left out). A SQL Server client older than TDS 7.2 (SQL Server 2005) cannot sign in.
- After a Redis `SUBSCRIBE`, `MONITOR` or `CLIENT REPLY OFF`, the commands that follow are recorded without their outcome.
