# Databases

By the end of this page people and agents use a PostgreSQL, MySQL, Microsoft SQL Server, MongoDB or Redis database through Beacon, and none of them holds its password. Beacon keeps the login sealed, signs in to the server for whoever comes, and records every statement and command. How a connection goes:

- the caller comes to Beacon: with their own client (`psql`, `mysql`, `sqlcmd`, `mongosh`, `redis-cli`, a driver) through the SSH channel, with `run_command`, or on the console's **Databases** page;
- Beacon checks who they are, the scope `machines:ssh` and an access rule that lets them use the database, as the account they name;
- Beacon signs in to the server with the login it keeps for that account, over TLS when the database says so, from its own host or through a machine;
- the connection is a session, and each statement or command a record with its outcome (rows, documents or the reply's type) or its error, and how long it took.

Because Beacon makes the connection to the server itself, it reads every statement even when the server requires TLS: the TLS is Beacon's.

Beacon's job here is the channel, the custody of the login and the record, not policy. It filters no statement and approves none. An account that may only read is a database login with only those rights, which an administrator keeps for an account of its own. The pause switch stops everything. Afterwards, a person or an agent reads in the record what was done.

You need:

- Beacon running with the SSH channel on: it records the sessions ([Turn it on](machines.md#turn-it-on)).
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

On the centre, `beacon database add` does the same:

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

- **address** is `host` or `host:port`, as the server is dialled. Without a port, the engine's own: 5432 for PostgreSQL, 3306 for MySQL, 1433 for SQL Server, 27017 for MongoDB and 6379 for Redis. A SQL Server named instance is reached by its port.
- **via** names the machine Beacon reaches the database through, as it reaches a machine behind a gateway. Without it, Beacon dials the address from its own host (both below).
- **tls** is `off`, `require` (encrypted, the server's certificate not checked) or `verify` (checked against `ca`, PEM, or the system's roots, for `tls_server_name` or the address's host). Redis and MongoDB speak TLS from the start of the connection. PostgreSQL and MySQL ask for it in their protocol, and SQL Server settles it in its PRELOGIN ([below](#logins)).
- **default_database** is the database on the server a connection signs in to when the client names none. For Redis it is a number (`0`, `1`, …), selected once Beacon has signed in. For MongoDB, it is the database a command runs on when none is named (none: `admin`).
- **auth_source** is MongoDB's alone: the database its users are defined in (none: `admin`). A change of it keeps the logins: they still go to the same server.

Databases sit in machine groups and carry labels, as clusters do, so that access rules select them the same way. A critical (core) database, one reached through a critical machine, and the mark itself take an owner.

**Through a machine (`via`).** Beacon signs in to that machine with a certificate for its default account that forwards ports and nothing else. It asks the machine for a channel to the address, which the machine resolves in its own network. So `127.0.0.1` there is the database on the machine itself.

- The machine's sshd must allow TCP forwarding to the address (`AllowTcpForwarding`, and `PermitOpen` if set).
- It is a machine reached over SSH and behind no gateway: Beacon goes through one machine at most.

**From Beacon's own host (no `via`).** A database at this host's own address or link (`localhost`, `127.0.0.1`, `169.254.…`) is refused (`machine.forbidden`): reach it through the machine it runs on. Only `beacon database add` on the host adds one there, as only `beacon machine add` on the host adds a machine there.

Adding, changing and removing a database takes `machines:write` with access to all machines, as changing machines does, or `beacon database` on the host. Each change is in the audit log (`database_add`, `database_update`, `database_remove`) and echoed to the chat.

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

- Only a person who may change the database, or `beacon database login` on the host, gives Beacon a login. A token or an agent may not.
- The login is sealed with a key derived from the master key, bound to the database, its registration and the account. It is never shown again: views say only `login_set`, when and by whom.
- A user name or a password left out keeps the one kept. `DELETE` on the same path forgets it. The audit log (`database_login_set`, `database_login_clear`) and the chat say that it was set, never what it is.
- **A kept login goes only where it was kept for.** Changing the database's address, the machine it is reached through or how its TLS is checked forgets every login it keeps. So do removing an account and adding the database again (`replace`), which is a new registration. Set them again after such a change: nobody who may change a database can send its password somewhere else.

How Beacon signs in to each engine:

- **PostgreSQL**: SCRAM-SHA-256 (checking the server's proof), MD5, or a password in clear text over TLS only.
- **MySQL and MariaDB**: `caching_sha2_password` (its full authentication over TLS, or with the server's RSA key), `mysql_native_password`, or `mysql_clear_password` over TLS only.
- **SQL Server**: SQL Server authentication (a login of the server's own, not Windows'). In its PRELOGIN Beacon asks for encryption when `tls` is `require` or `verify`, and does what the server answers:
  - everything inside TLS (TLS 1.2, which TDS 7 carries);
  - or, when the server has encryption off, the LOGIN7 that carries the password alone inside TLS.

  With `tls` `off` and a server that encrypts all the same, its certificate is not checked, as SQL Server's own clients do not check it either.
- **MongoDB**: SCRAM-SHA-256, or SCRAM-SHA-1 for a user that has only that, against the auth source, the server's proof checked. MongoDB 3.6 or later.
- **Redis**: `AUTH user password` for a user of Redis's access control lists (Redis 6 and later). For `requirepass`, keep the login with the user name `default` and that password. Beacon then signs in with `AUTH password`, which every Redis reads, Redis 5 and earlier too. Then `SELECT` of the default database.

Give each account the rights you want people and agents to have through it, in the database itself: `GRANT SELECT` for a reading account, a MongoDB role of `read`, a Redis ACL user with `+@read`, say. Beacon adds no restriction of its own.

### Check a login {#check}

A login is checked as soon as it is kept, and again with **Check** beside each account in **Logins**. Beacon reaches the server the way a statement would: from its host or through the machine, with the database's TLS settings. It signs in with the login it keeps and signs out at once, running nothing and opening no session.

It says whether it signed in, with the server's version:

- from the sign-in, for PostgreSQL, MySQL and SQL Server;
- from `buildInfo`, for MongoDB;
- from `INFO server` for Redis, or `HELLO` for a Redis account that may not run `INFO`.

Otherwise it says why not: no login kept, the server unreachable, TLS failed, the login refused (in the server's words), or something answering that does not speak the engine's protocol. A wrong password shows there, not at the first use.

Through the API, `POST /api/v1/databases/orders/accounts/ro/check`, for whoever may use the database as the account or may change databases. Each check is in the audit log (`database_check`), and nothing of the login is in the answer.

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
- An owner uses every database as every account. Anyone else needs a rule. An agent needs a rule of its own, and its owner must be able to use the database as the account too.
- An OAuth sign-in (MCP) whose consent named machines, rather than all of them, uses no database.
- Taking access away closes what is open on the database at once. So do changing its route, removing it, the agent or its token, and the pause switch ([Stop an agent, pause everything](stop.md)).

## Use it with your own client {#own-client}

Sign in to the SSH channel as yourself, as for the menu, and forward a local port to the database by its name. The forward's host is the database, whatever port it names.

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

- **No password is asked for**: your SSH identity is the authentication, and Beacon answers the client's sign-in itself. A password the client sends anyway is passed over, never kept.
- **So the forward lets in, as you, whatever reaches its local port.** `ssh -L` listens on your machine's loopback, which every user and program on that machine can reach. Forward from a machine only you use, and close the forward when you are done. Beacon records each connection under your name.
- **The client's user names the account.** When it names none of the database's accounts (`psql` sends your login name), Beacon takes the one account you may use, and says which there are when you may use several.
- **The client's database** is the database on the server. When it names none, or only its user (as `libpq` does by default), it is the database's `default_database`.
- **Beacon offers your client no TLS**: the SSH channel encrypts that side. `sslmode=prefer` (`psql`'s default) and `--ssl-mode=PREFERRED` work too. A client that requires TLS (`sslmode=require`, `--ssl-mode=REQUIRED`, `sqlcmd -N m`, `mongosh --tls`, `redis-cli --tls`) is refused. Beacon's own connection to the server uses TLS as the database says.
- **The commands**: `GET /api/v1/databases` gives the `ssh` command for each database you may use (`forward`), and so does MCP's `list_machines`, under `databases`. An agent uses the same `ssh`, signed in with its own key. The console's database drawer shows both commands under **Use it with your own client**. It says so when the channel has no public address yet or you have no SSH key in Beacon.
- **Ctrl-C in `psql`** sends a cancel request on a connection of its own, through the same forward; Beacon passes it to the server.
- **When Beacon cannot let a client in**, the client prints why, after `beacon:`: no rule gives the account, Beacon keeps no login for it, or the server refused the login.

Each engine's client signs in its own way, and Beacon answers each:

- **SQL Server.** Beacon answers the client's PRELOGIN that it has no encryption, and reads its LOGIN7:
  - its user names the account, and its database (`-d`) the database;
  - its password, which `sqlcmd` wants (any will do), is passed over;
  - `-No` (`Encrypt=Optional` for a driver) lets the client go on without encryption. A client that requires it (`-N m`, `-N s`, TDS 8's strict encryption) gives up.

  Beacon signs in to the server with a LOGIN7 like the client's (its TDS version, packet size, options and names), so that the server's answer, which Beacon passes back, fits the client. Windows authentication is not answered.
- **MongoDB.** A driver's `hello` goes to the server, which Beacon has dialled but not yet signed in to. Its answer comes back without what would sign the client in or compress the connection (`saslSupportedMechs`, `speculativeAuthenticate`, `compression`).
  - A driver opens connections that only watch the server, saying `hello` and nothing else. Those are answered so for as long as the driver keeps them, the server's answers to an awaited `hello` passed on as it streams them. They are no sessions.
  - The first other command signs Beacon in as the account, then goes on to the server.
  - To name the account among several, sign in with PLAIN and any password, which Beacon answers itself: `mongosh "mongodb://ro:beacon@127.0.0.1:17017/shop?directConnection=true&authMechanism=PLAIN&authSource=%24external"`.
  - SCRAM, `mongosh`'s default when a user is given, is refused with a message that says so: it would have Beacon prove a password it does not hold.
- **Redis.** Redis has no handshake, so Beacon reads the client's commands itself as it relays them.
  - The first one's user names the account (`redis-cli --user ro --pass beacon` sends `AUTH ro beacon`); with none, Beacon takes the one you may use. Beacon waits for that first command as long as the client likes, as `redis-cli` waits for a line typed.
  - Each `AUTH`, and `HELLO`'s `AUTH`, is passed on with the login Beacon keeps in place of what the client gave. So the server answers it in its turn, and the connection stays signed in as the account.
  - `-n` and `SELECT` choose the database as usual.
  - The server's replies come back as it sent them, but for the passwords Beacon keeps: `CONFIG GET` answers the settings that hold one (`requirepass`, `masterauth` and the like) as `***`, whatever the pattern, and `ACL GETUSER` and `ACL LIST` answer the password hashes hidden, as [run_command does](#record), in a transaction's `EXEC` too. After `SUBSCRIBE`, `MONITOR`, `CLIENT REPLY OFF` and the like, which leave the replies that follow impossible to pair with their commands, any reply shaped like one of those answers is hidden the same way.

## Run a statement {#run}

`run_command` with `database` instead of machines runs one statement there, as the account you name (none: the one you may use). It answers the statement's `columns`, its `rows` (as text; null for NULL; the first 100), its `row_count`, its `tag` and the server's `error`:

```json
{"database": "orders", "account": "ro", "command": "SELECT id, state FROM orders ORDER BY id DESC LIMIT 5"}
```

For MongoDB, `command` is a command document as JSON, its first key the command's name, as a driver sends it. Extended JSON's `$oid`, `$date`, `$numberLong`, `$numberDecimal` and the rest are read as the values they stand for. For Redis, it is a command line, as `redis-cli` reads one, with its quotes and escapes:

```json
{"database": "docs", "command": "{\"find\": \"orders\", \"filter\": {\"state\": \"open\"}, \"limit\": 10}"}
{"database": "cache", "command": "HGETALL session:42"}
```

Their answer is the `reply`, as JSON.

- **MongoDB's reply** is relaxed Extended JSON: `{"$oid": …}`, `{"$date": …}`, and a 64-bit integer beyond 2^53 as `{"$numberLong": "…"}`, which JavaScript and MCP would otherwise round. `row_count` is the documents of a cursor's first batch, or a write's `n`. Its error is `ok: 0`, or a write's first `writeErrors` (`code`, the `codeName` as `state`, `errmsg` as `message`).
- **Redis's reply** has its type in `reply_type` (`bulk string of 12 bytes`, `array of 3 elements`, `integer`, `nil`), and its error's first word (`ERR`, `WRONGTYPE`) as `code`. The value is written:
  - a string as a string, one that is not UTF-8 as `redis-cli` writes it, with `\xHH`;
  - a number as a number; one beyond 2^53, and a big number, as a string, so that no reader rounds it;
  - nil as null, an array or a set as an array, a map as an object.

SQL Server answers columns and rows as the others do, a value as text: numbers, `money` with four decimal places, dates and times as SQL Server writes them (`2026-12-07 09:30:00.1234567`), binary data as `0x…`, a `uniqueidentifier` in its usual form.

The REST API's twin is `POST /api/v1/databases/orders/run`, with:

- `statement` and `account`;
- `database`, on the server: for Redis a number; for MongoDB none is the default, else `admin`;
- `timeout`: 60 seconds by default, at most 600;
- `rows`: 100 by default, at most 1000 (MongoDB's documents, Redis's elements).

In the console, the database's drawer has a Run panel labelled for the engine:

- **Run SQL** for PostgreSQL, MySQL and SQL Server, with up to 1000 rows shown as a table, a long value scrolled in its cell;
- **Run a command** for MongoDB (a command document) and Redis (a command), its reply shown as indented JSON.

What was run on the database is below it. A longer result says how many rows it shows, and links to the session, whose page has the whole result.

- Each run is a connection of its own: a transaction does not outlive the statement. Several statements separated by semicolons, or a SQL Server batch, answer the last one's result, as `psql -c` does.
- A long result is cut: `next` says how many rows the answer holds and how to read the rest, which is the statement's output ([below](#record)).
- A MongoDB or Redis reply is cut as the answer holds it (`rows` documents or elements, 30,000 characters of JSON), and `next` says how to narrow the command. A MongoDB cursor's other documents are left on the server, and the cursor closed.
- A statement that runs past its timeout has its connection closed (`timed_out`); a transaction is then rolled back by the server.

| Error | Means |
| --- | --- |
| `database.no_login` | Beacon keeps no login for the account |
| `database.sign_in` | The server refused the login |
| `database.unreachable` | The server could not be reached |
| `access.denied` | No rule lets you use the account |

## What is recorded {#record}

Everything is read through the routes the record already has, so a person or an agent can reconstruct what happened:

- **Each connection** is a session of kind `database`, machine `database:orders`, account the database's account. It holds who, how (`ssh`, `mcp`, `api`, `console`), the agent run and its reason, the engine, the server's user Beacon signed in as and the database, how many statements, and the machine it went through (`gateway`).

  It is recorded as asciicast v3, each statement and what came of it, to replay in **Sessions**, watch live and end there (`POST /api/v1/sessions/{id}/terminate`). Its audit entry is `database_session`.
- **Each statement or command** is a command record of kind `sql` (`GET /api/v1/commands?machine=database:orders&kind=sql`). It holds:
  - who, the database and the account, and the text;
  - the database and the server's user it went to, and whether it was prepared;
  - from the server's answer, its `rows` (returned or affected; MongoDB's documents; a Redis reply's elements), a Redis reply's type and size (`reply`), or its `error` (code and message);
  - its `duration_ms`.

  Statements are searched and exported as CSV as any command, and are on the [timeline](reconstruct.md) (`database=orders`) and in its bundle.
- **What the text is**, for each engine:
  - PostgreSQL and MySQL: the statement as sent.
  - SQL Server: a batch's text; an RPC's statement (`sp_executesql`'s, a prepared one's), or `EXEC` and the procedure's name for one called by name; a transaction manager's request as the statement it stands for (`BEGIN TRANSACTION`, `COMMIT TRANSACTION`).
  - MongoDB: the command's name and its collection. Then, for a command that reads or writes documents, its filter (`find orders {"state":"open"}`: `find`'s filter, `count`'s and `findAndModify`'s query, `update`'s and `delete`'s first `q`, `aggregate`'s pipeline). The documents a command writes are counted and not kept (`insert orders [3 documents]`); for another command, its other fields.

    A value whose name looks like a secret (`pwd`, `password`, `token`, `secret`, `credential`, an API or private key) is `***`. The fields a driver adds of itself (`lsid`, `$clusterTime`, `$readPreference`) are left out.
  - Redis: the command and its arguments, quoted as `redis-cli` shows them. The values a command writes are kept out and written as their sizes (`SET session:42 [118 bytes] EX 3600`; `HSET`'s, `LPUSH`'s, `MSET`'s, `XADD`'s fields', `PUBLISH`'s message, `EVAL`'s arguments): they are the data, as a statement's bound parameters are. Keys, fields read and options are kept. An argument over 16 KiB is recorded by its size.
  - A MongoDB command that is not JSON (`mongosh`'s own syntax, `{createUser: "app", pwd: "…"}`) or a Redis command line whose quotes do not close is not run. It is recorded by its first word and its size (`createUser [beacon: not read as a command, 55 bytes]`): Beacon cannot tell which of its other words is a password.
- **Its output** (`GET /api/v1/commands/{seq}/output`, `get_session` with `command`):
  - For a statement Beacon ran, the result as text (for MongoDB and Redis, the reply the answer held, as indented JSON), up to 10,000 rows and 1 MiB. It is what Beacon showed whoever ran it, kept as a command's output is, so that a reader sees what the agent saw.
  - For a statement your own client sent, a line with its rows, its reply's type or its error, and the time it took. The rows go to your client and are not kept: a forward can carry a whole dump, and keeping it would copy the database into Beacon's record.
- **Never recorded**:
  - the password, which nobody reads back and no record holds;
  - the values bound to a prepared statement's parameters or an RPC's, which may hold secrets;
  - the data of `COPY`, `LOAD DATA LOCAL INFILE` or SQL Server's bulk load;
  - the documents MongoDB writes, and the values Redis writes.

  A secret a statement or command sets is recorded as `***`, as far as can be told:
  - a literal after `PASSWORD`, `SECRET` or `IDENTIFIED BY` (`CREATE LOGIN app WITH PASSWORD = '***'`), to the end of the statement when its quote does not close, and `***` too in the server's message about the statement, which may quote it;
  - Redis's `AUTH` and `HELLO … AUTH`, `CONFIG SET requirepass` and `masterauth`, `ACL SETUSER`'s passwords and hashes (`>***`), `MIGRATE`'s `AUTH`, and Sentinel's `auth-pass` and `sentinel-pass`;
  - SQL Server's `sp_addlogin`, `sp_password` and the procedures like them;
  - MongoDB's `createUser` and `updateUser` (`pwd`), and a sign-in on a connection already open.

  Redis's `CONFIG GET` answers those settings' values as `***`, `ACL GETUSER` its password hashes as `***`, and `ACL LIST` each hash as `#` followed by `*`s: run through Beacon (`run_command`, `POST /api/v1/databases/{name}/run`), in the answer and in the output kept, and to your own client through the SSH channel. A statement over 16 KiB is cut, with a marker.
- **Nothing passes unrecorded.** Beacon reads every statement on its way, and the connection waits for the record rather than outrun it. A recording that cannot be written, or reaches its 16 MiB limit, closes the session.

Who covers a database (an owner, or a rule that gives it) sees its sessions and statements, with the scopes that read sessions; anyone else does not.

## Limits {#limits}

- PostgreSQL, MySQL and MariaDB, SQL Server, MongoDB and Redis only. Other databases (Oracle, ClickHouse, …) are reached with a forward through a machine, which records nothing of their protocol ([Reach a database](machines.md#databases)).
- Beacon reaches one server: not a MongoDB replica set's or sharded cluster's other members (connect with `directConnection=true`), nor the nodes a Redis Cluster redirects to (`MOVED`), nor Sentinel.
- Signing in with Kerberos or GSSAPI, client certificates, `sha256_password`, `client_ed25519`, several factors, Windows or Microsoft Entra authentication (SQL Server), x.509, LDAP or AWS IAM (MongoDB) is not supported.
- A statement prepared once and run many times is recorded once, when prepared; its later runs are not recorded again. A batch of several statements in one message, or in one sync of PostgreSQL's extended protocol, has its rows counted in the order the server answered. Of several RPCs in one SQL Server message, the first is recorded.
- A MySQL client is offered neither TLS nor compression; a MongoDB client, no compression; a SQL Server client, no MARS, and none of LOGIN7's feature extensions (session recovery, UTF-8, Always Encrypted) is passed on.
- After a Redis `SUBSCRIBE`, `MONITOR` or `CLIENT REPLY OFF`, what the server sends no longer answers a command: the commands that follow are recorded without their outcome.
