---
sourceHash: sha256-22f747ee
---

# 数据库

通过 Beacon 使用 PostgreSQL、MySQL、Microsoft SQL Server、MongoDB 或 Redis，登录信息由 Beacon 保存，人和 Agent 不需要知道密码。

你需要：

- Beacon 已经运行，并且打开了 SSH 服务（[打开 SSH 服务](machines.md#turn-it-on)）。
- 使用自己的客户端时：SSH 服务的公开地址，以及登记在 Beacon 里的 SSH 密钥（[以自己的身份连接](machines.md#connect-as-yourself)）。

## 添加数据库 {#add-a-database}

一个数据库包括：

- 名称；
- 引擎：`postgres`、`mysql`、`sqlserver`、`mongodb` 或 `redis`；
- 地址、Beacon 怎样连接它，以及怎样检查它的 TLS；
- 一个或多个账号：客户端用这个名称登录，授权规则也按这个名称选择。

在控制台里，点**数据库 › 添加数据库**。通过 API：

```bash
curl -s -X POST -H "Authorization: Bearer $BEACON_TOKEN" https://beacon.example.com/api/v1/databases -d '{
  "name": "orders", "engine": "postgres", "address": "127.0.0.1:5432", "via": "db-1",
  "tls": "verify", "ca": "-----BEGIN CERTIFICATE-----…", "default_database": "orders",
  "accounts": [{"name": "ro", "note": "reads"}, {"name": "rw", "note": "the application"}],
  "labels": {"env": "prod"}, "note": "orders, primary"
}'
```

在中心上，用 `beacon database add`：

```bash
docker exec beacon beacon database add orders -engine postgres -address 127.0.0.1:5432 -via db-1 -tls require \
  -default-database orders -accounts "ro:reads,rw:the application" -labels env=prod -note "orders, primary"
docker exec beacon beacon database add docs -engine mongodb -address docs.example.com -tls verify \
  -default-database shop -auth-source admin -accounts "ro:reads"
docker exec beacon beacon database add cache -engine redis -address 127.0.0.1 -via cache-1 -accounts ro
```

它会打印保存登录信息和授权要用的命令。其他命令（[命令行](../reference/cli.md#beacon-database)）：

- `database list` 列出数据库，以及每个账号是否保存了登录信息；
- `database set NAME` 修改参数里给出的内容（`-via -` 表示不经机器）；
- `database remove NAME` 移除一个数据库和它的登录信息。

字段：

- **address** 是 `host` 或 `host:port`。不写端口时使用引擎的默认端口：PostgreSQL 5432、MySQL 3306、SQL Server 1433、MongoDB 27017、Redis 6379。SQL Server 的命名实例用它的端口连接。
- **via** 指定 Beacon 经哪台机器连接这个数据库。不写时，Beacon 从自己的主机连接。
- **tls** 是 `off`、`require`（加密，不检查服务器的证书）或 `verify`（用 `ca`（PEM）或系统根证书检查，名称取 `tls_server_name` 或地址中的主机名）。
- **default_database** 是客户端没有指定数据库时使用的数据库。Redis 填数字（`0`、`1`、…）；MongoDB 不写时是 `admin`。
- **auth_source** 只用于 MongoDB：用户定义在哪个数据库里（不写时是 `admin`）。修改它不会删除登录信息。

数据库可以放进机器分组、带标签，供授权规则选择。核心数据库、经核心机器连接的数据库，以及核心标记本身，都只有所有者能修改。

**经一台机器连接（`via`）。** Beacon 以那台机器的默认账号登录，再转发到数据库的地址。地址由那台机器解析，所以 `127.0.0.1` 指那台机器本机上的数据库。

- 那台机器的 sshd 必须允许到这个地址的 TCP 转发（`AllowTcpForwarding`；设置了 `PermitOpen` 时，也要包含这个地址）。
- 那台机器必须使用 SSH，并且不在网关后面：Beacon 最多经过一台机器。

**从 Beacon 自己的主机连接（不写 `via`）。** 地址是 Beacon 主机自身或链路本地地址（`localhost`、`127.0.0.1`、`169.254.…`）的数据库会被拒绝（`machine.forbidden`）：请经它所在的机器连接。只有主机上的 `beacon database add` 能添加这样的数据库。

添加、修改和移除数据库需要 `machines:write`，并且能访问全部机器；也可以用主机上的 `beacon database`。每次修改都记入操作日志（`database_add`、`database_update`、`database_remove`），并同步到告警群。

## 保存登录信息 {#logins}

每个账号保存一份登录信息：服务器上的用户名和密码。在控制台里，打开数据库详情的**账号**，点账号旁的**设置登录信息**。通过 API 时，必须是登录了控制台的人：

```
PUT /api/v1/databases/orders/accounts/ro/login
{"user": "orders_ro", "password": "…"}
```

在中心上，密码从标准输入或文件读取，不要写在参数里：

```bash
printf '%s\n' 'the-password' | docker exec -i beacon beacon database login orders -account ro -user orders_ro -password-file -
```

数据库只有一个账号时可以不写 `-account`；`-clear` 删除登录信息。在控制台里，**修改登录信息**和**删除登录信息**在账号的 **…** 菜单里。

- 只有能修改这个数据库的人，或主机上的 `beacon database login`，才能设置登录信息。令牌和 Agent 不能设置。
- 登录信息用从主密钥派生的密钥加密，保存后不再显示，只显示 `login_set`、设置时间和设置人。
- 没有填写用户名或密码时，保留已保存的内容。对同一路径发送 `DELETE` 会删除登录信息。设置和删除都记入操作日志（`database_login_set`、`database_login_clear`）并通知告警群，不包含内容。
- **修改连接信息会删除登录信息。** 修改数据库的地址、所经的机器或检查 TLS 的方式，移除一个账号，或者重新添加这个数据库（`replace`），都会删除已保存的登录信息。修改后请重新设置。

各个引擎的登录方式：

- **PostgreSQL**：SCRAM-SHA-256、MD5；明文密码只在 TLS 上发送。
- **MySQL 和 MariaDB**：`caching_sha2_password`、`mysql_native_password`；`mysql_clear_password` 只在 TLS 上使用。
- **SQL Server**：SQL Server 身份验证（服务器自己的登录名，不是 Windows 的）。`tls` 为 `require` 或 `verify` 时，Beacon 请求加密；服务器关闭了加密时，只有带密码的登录消息使用 TLS，其余内容不加密。`tls` 为 `off` 而服务器仍然加密时，不检查它的证书。
- **MongoDB**：SCRAM-SHA-256；用户只有 SCRAM-SHA-1 时使用 SCRAM-SHA-1。需要 MongoDB 3.6 或更高版本。
- **Redis**：Redis 访问控制列表（ACL）里的用户（Redis 6 及以后）。使用 `requirepass` 时，用户名填 `default`，密码填这个密码；Redis 5 及更早版本也这样填。

请在数据库里给每个账号分配人和 Agent 需要的权限，例如只读账号用 `GRANT SELECT`、MongoDB 的 `read` 角色，或者带 `+@read` 的 Redis ACL 用户。Beacon 不会另加限制，也不过滤语句。

### 检查登录信息 {#check}

在控制台里保存登录信息后会立即检查一次，之后可以在**账号**里点账号旁的**检测连接**再次检查。通过 API 或在中心上保存时，不会自动检查。检查时登录后立即退出，不执行语句，也不打开会话。

检查成功时显示服务器版本，失败时说明原因：没有保存登录信息、无法连接服务器、TLS 失败、登录被拒（附服务器返回的消息），或者应答的服务使用的不是这个引擎的协议。

API 是 `POST /api/v1/databases/orders/accounts/ro/check`，能以这个账号使用数据库，或能修改数据库，就可以调用。每次检查都记入操作日志（`database_check`）。

## 授权使用 {#access}

授权规则选择数据库的方式和选择机器、集群一样：全部、按名称、按机器分组或按标签。`database_accounts` 指定可以使用的账号；不写表示全部账号。

```
POST /api/v1/access-rules
{"name": "orders, reading", "subjects": [{"kind": "group", "name": "ops"}, {"kind": "agent", "name": "claude-code"}],
 "databases": {"names": ["orders"]}, "database_accounts": ["ro"]}
```

在控制台里，授权规则的表单有**数据库**和**数据库账号**。在中心上：

```bash
docker exec beacon beacon access add -name "orders, reading" -subjects group:ops,agent:claude-code \
  -databases orders -database-accounts ro
```

- 使用数据库需要 `machines:ssh`，即使规则没有给任何机器。
- 所有者可以用全部账号使用全部数据库。其他人需要授权规则。Agent 需要自己的规则，它的所有者也必须能以同一个账号使用这个数据库。
- 通过 OAuth 登录（MCP）时，如果授权的是部分机器而不是全部机器，就不能使用任何数据库。
- 收回权限后，这个数据库上打开着的连接会立即关闭。修改连接路径、移除数据库、移除 Agent 或它的令牌，以及暂停访问，也会关闭连接（[暂停访问](stop.md)）。

## 用自己的客户端连接 {#own-client}

以你自己的身份登录 SSH 服务，把一个本地端口转发到数据库。转发的主机名填数据库的名称，端口可以任意填写。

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

- **不需要输入密码。** 客户端仍然发来密码时，Beacon 会忽略，不保存。
- **能连到这个本地端口的程序，都会以你的身份使用数据库。** `ssh -L` 监听本机的回环地址，同一台机器上的每个用户和程序都能连接。请只在你一个人使用的机器上转发，用完就关闭。
- **客户端的用户名对应数据库账号。** 用户名不是这个数据库的账号时（`psql` 会发送你的登录名），如果你只能用一个账号，就用这个账号；能用多个时，Beacon 会列出这些账号。
- **客户端指定的数据库**是服务器上的数据库。没有指定，或者只写了用户名（`libpq` 默认如此）时，使用 `default_database`。
- **Beacon 不向你的客户端提供 TLS**，这一段由 SSH 加密。`sslmode=prefer`（`psql` 的默认值）和 `--ssl-mode=PREFERRED` 也可以用。要求 TLS 的客户端（`sslmode=require`、`--ssl-mode=REQUIRED`、`sqlcmd -N m`、`mongosh --tls`、`redis-cli --tls`）会被拒绝。
- **获取命令**：控制台的数据库详情在**本地客户端**下显示这两条命令；`GET /api/v1/databases` 和 MCP 的 `list_machines`（在 `databases` 下）返回 `ssh` 命令（`forward`）。Agent 使用同样的 `ssh` 命令，用自己的密钥登录。
- **Beacon 拒绝客户端时**，客户端会打印以 `beacon:` 开头的原因：没有规则允许使用这个账号、Beacon 没有保存它的登录信息，或者服务器拒绝了登录信息。

各个引擎的客户端：

- **SQL Server**
  - 用户名对应账号，数据库（`-d`）对应服务器上的数据库；
  - 密码会被忽略（`sqlcmd` 要求填写，填什么都可以）；
  - 使用 `-No`（驱动程序用 `Encrypt=Optional`）。要求加密的客户端（`-N m`、`-N s`、TDS 8 的严格加密）无法连接。
- **MongoDB**
  - 能用多个账号时，用 PLAIN 和任意密码登录来指定账号：`mongosh "mongodb://ro:beacon@127.0.0.1:17017/shop?directConnection=true&authMechanism=PLAIN&authSource=%24external"`。
  - SCRAM（指定用户时 `mongosh` 的默认方式）会被拒绝。
- **Redis**
  - 第一条命令里的用户名对应账号（`redis-cli --user ro --pass beacon` 会发送 `AUTH ro beacon`）；没有用户名时，使用你能用的那个账号。
  - 之后的 `AUTH` 和 `HELLO` 里的 `AUTH` 不会切换账号。
  - `-n` 和 `SELECT` 照常选择数据库。
  - 回复里的密码会隐藏：`CONFIG GET` 把保存密码的设置（`requirepass`、`masterauth` 等）显示为 `***`，`ACL GETUSER` 和 `ACL LIST` 里的密码哈希也会隐藏，和 [run_command 一样](#record)。执行 `SUBSCRIBE`、`MONITOR`、`CLIENT REPLY OFF` 等命令后，格式像上述内容的回复都会隐藏。

## 执行一条语句 {#run}

`run_command` 里用 `database` 代替机器，就会以你指定的账号（不写时是你能用的那个）执行一条语句。它返回 `columns`、`rows`（文本；NULL 为 null；前 100 行）、`row_count`、`tag` 和服务器的 `error`：

```json
{"database": "orders", "account": "ro", "command": "SELECT id, state FROM orders ORDER BY id DESC LIMIT 5"}
```

对 MongoDB，`command` 是一个 JSON 格式的命令文档，第一个键是命令名。Extended JSON 的 `$oid`、`$date`、`$numberLong`、`$numberDecimal` 等按对应的值读取。对 Redis，它是一行命令，引号和转义的写法和 `redis-cli` 一样：

```json
{"database": "docs", "command": "{\"find\": \"orders\", \"filter\": {\"state\": \"open\"}, \"limit\": 10}"}
{"database": "cache", "command": "HGETALL session:42"}
```

MongoDB 和 Redis 的结果放在 `reply` 里，格式是 JSON。

- **MongoDB 的回复**使用宽松模式的 Extended JSON：`{"$oid": …}`、`{"$date": …}`；超过 2^53 的 64 位整数写成 `{"$numberLong": "…"}`。`row_count` 是游标第一批的文档数，或写操作的 `n`。错误来自 `ok: 0`，或写操作的第一个 `writeErrors`（`code`，`codeName` 作为 `state`，`errmsg` 作为 `message`）。
- **Redis 的回复**把类型放在 `reply_type` 里（`bulk string of 12 bytes`、`array of 3 elements`、`integer`、`nil`），错误的第一个词（`ERR`、`WRONGTYPE`）放在 `code` 里。值的写法：
  - 字符串写成字符串；不是 UTF-8 时，和 `redis-cli` 一样用 `\xHH`；
  - 数字写成数字；超过 2^53 的数和大数写成字符串；
  - nil 写成 null，数组或集合写成数组，映射写成对象。

SQL Server 的值是文本：数字，带四位小数的 `money`，按 SQL Server 写法的日期和时间（`2026-12-07 09:30:00.1234567`），写成 `0x…` 的二进制数据，以及通常形式的 `uniqueidentifier`。

REST API 是 `POST /api/v1/databases/orders/run`，参数有：

- `statement` 和 `account`；
- `database`，服务器上的数据库：Redis 填数字；MongoDB 不填时使用默认数据库，没有默认数据库时使用 `admin`；
- `timeout`：默认 60 秒，最多 600；
- `rows`：默认 100，最多 1000（MongoDB 指文档，Redis 指元素）。

在控制台里，打开数据库详情的**查询**，选择**账号**，写好语句，点**执行**：

- PostgreSQL、MySQL 和 SQL Server 写一条语句，最多显示 1000 行；
- MongoDB 写命令文档，Redis 写命令。

执行时的限制：

- 每次执行都使用单独的连接，事务不会延续到下一条语句。用分号分开的多条语句，或者一个 SQL Server 批处理，只返回最后一条的结果。
- 很长的结果会截断：`next` 说明返回了多少行，以及怎样读取其余的行（[见下文](#record)）。
- MongoDB 或 Redis 的回复按 `rows` 个文档或元素、30,000 个字符的 JSON 截断，`next` 说明怎样缩小命令的范围。MongoDB 游标里其余的文档不会读取，游标会关闭。
- 语句超过超时时间时，它的连接会关闭（`timed_out`），事务由服务器回滚。

| 错误 | 含义 |
| --- | --- |
| `database.no_login` | Beacon 没有保存这个账号的登录信息 |
| `database.sign_in` | 服务器拒绝了登录信息 |
| `database.unreachable` | 无法连接服务器 |
| `access.denied` | 没有规则允许你使用这个账号 |

## 记录内容 {#record}

- **每次连接**是一个类型为 `database` 的会话，机器写作 `database:orders`，账号是数据库的账号。会话记录谁连接、通过什么方式（`ssh`、`mcp`、`api`、`console`）、Agent 运行和原因、引擎、Beacon 登录用的服务器用户和数据库、多少条语句，以及经过的机器（`gateway`）。

  会话以 asciicast v3 录制，可以在**会话**里回放、实时观看和结束（`POST /api/v1/sessions/{id}/terminate`）。操作日志记为 `database_session`。
- **每条语句或命令**是一条类型为 `sql` 的命令记录（`GET /api/v1/commands?machine=database:orders&kind=sql`），包括：
  - 操作人、数据库、账号和语句文本；
  - 发往的数据库和服务器用户，以及是否是预备语句；
  - `rows`（返回或影响的行数；MongoDB 的文档数；Redis 回复的元素数）、Redis 回复的类型和大小（`reply`），或者 `error`（代码和消息）；
  - 耗时 `duration_ms`。

  语句可以搜索、导出为 CSV，也会出现在[时间线](reconstruct.md)上（`database=orders`）。
- **语句文本**，各引擎不同：
  - PostgreSQL 和 MySQL：发送的语句。PostgreSQL 不带语句的函数调用记录函数编号（`-- a function call, of the function numbered 2923 (pg_proc's oid)`）；MySQL 不带语句的命令记为对应的语句，并注明命令名（``DROP DATABASE `shop` -- COM_DROP_DB``）。
  - SQL Server：批处理的文本；每个 RPC 的语句（`sp_executesql` 的语句、预备语句），其他存储过程记为 `EXEC` 加过程名；事务管理器的请求记为对应的语句（`BEGIN TRANSACTION`、`COMMIT TRANSACTION`）。
  - MongoDB：命令名和集合。读写文档的命令还记录过滤条件（`find orders {"state":"open"}`：`find` 的 filter，`count` 和 `findAndModify` 的 query，`update` 和 `delete` 的第一个 `q`，`aggregate` 的 pipeline）。命令写入的文档只记录数量（`insert orders [3 documents]`）；其他命令记录其余字段。

    字段名像机密的值（`pwd`、`password`、`token`、`secret`、`credential`、API 密钥或私钥）记为 `***`。驱动程序自动添加的字段（`lsid`、`$clusterTime`、`$readPreference`）不记录。
  - Redis：命令和参数。命令写入的值只记录大小（`SET session:42 [118 bytes] EX 3600`；`HSET`、`LPUSH`、`MSET` 写入的值，`XADD` 字段的值，`PUBLISH` 的消息，`EVAL` 的参数）。键、读取的字段和选项会保存。超过 16 KiB 的参数只记录大小。
  - 不是 JSON 的 MongoDB 命令（`mongosh` 自己的写法，如 `{createUser: "app", pwd: "…"}`）或引号没有闭合的 Redis 命令不会执行，只记录第一个词和大小（`createUser [beacon: not read as a command, 55 bytes]`）。
- **输出**（`GET /api/v1/commands/{seq}/output`，或带 `command` 的 `get_session`）：
  - Beacon 执行的语句，输出是结果的文本（MongoDB 和 Redis 是返回的回复，写成缩进的 JSON），最多 10,000 行、1 MiB。
  - 你自己的客户端发出的语句，输出只有一行，说明行数、回复的类型或错误，以及耗时。结果行不会保存。
- **不记录的内容**：
  - 密码；
  - 预备语句或 RPC 绑定的参数值；
  - `COPY`、`LOAD DATA LOCAL INFILE` 和 SQL Server 批量加载的数据；
  - MongoDB 写入的文档，以及 Redis 写入的值。

  语句或命令设置的机密，能识别时记录成 `***`：
  - `PASSWORD`、`SECRET` 或 `IDENTIFIED BY` 之后的字面量（`CREATE LOGIN app WITH PASSWORD = '***'`），各引擎的写法都能识别（`$$…$$`、`U&'…'`、`N'…'`、`0x…`、`PASSWORD('…')`、写在注释之后），包括后面 MySQL 的 `REPLACE '…'`。引号没有闭合时直到语句结尾；服务器消息里引用的部分也记成 `***`；
  - 语句里连接字符串（`password=…`、`PWD=…`）或地址（`postgresql://app:…@db.example.com`）中的密码；
  - Redis 的 `AUTH` 和 `HELLO … AUTH`、`CONFIG SET requirepass` 和 `masterauth`、`ACL SETUSER` 的密码和哈希（`>***`）、`MIGRATE` 的 `AUTH`，以及 Sentinel 的 `auth-pass` 和 `sentinel-pass`；
  - SQL Server 的 `sp_addlogin`、`sp_password` 及同类存储过程；
  - MongoDB 的 `createUser` 和 `updateUser`（`pwd`），以及在已打开的连接上的登录。

  和其他值写在一起的密码（`INSERT INTO users VALUES ('app', '…')`）会按原样记录。

  通过 Beacon 查询 Redis 时，返回的内容和保存的输出里，`CONFIG GET` 把这些设置的值显示为 `***`，`ACL GETUSER` 把密码哈希显示为 `***`，`ACL LIST` 把每个哈希显示为 `#` 加一串 `*`。超过 16 KiB 的语句会截断，并加上标记，注明原来的大小。
- 录像无法写入，或者达到 16 MiB 上限时，会话会关闭。
- 客户端发来的内容如果 Beacon 无法读取，就不会发给服务器，会话随即关闭：`stopped` 为 `unread`，`database.unrecorded` 说明原因（`unknown_protocol`、`compressed`、`too_large`）。

所有者和授权规则允许使用这个数据库的人，并有能读取会话的作用域时，可以看到它的会话和语句；其他人看不到。

## 限制 {#limits}

- 只支持 PostgreSQL、MySQL 和 MariaDB、SQL Server、MongoDB 和 Redis。其他数据库（Oracle、ClickHouse 等）要经机器转发端口连接，Beacon 不记录它们的协议内容（[连数据库](machines.md#databases)）。
- Beacon 只连接一台服务器：不连接 MongoDB 副本集或分片集群的其他成员（请用 `directConnection=true` 连接），不连接 Redis Cluster 重定向到的节点（`MOVED`），也不支持 Sentinel。
- 不支持用 Kerberos 或 GSSAPI、客户端证书、`sha256_password`、`client_ed25519`、多因素、Windows 或 Microsoft Entra 身份验证（SQL Server）、x.509、LDAP 或 AWS IAM（MongoDB）登录。
- 预备一次、执行多次的语句，只在预备时记录一次，之后的执行不再记录。一条消息里，或 PostgreSQL 扩展协议的一次同步里有多条语句时，按服务器应答的顺序计算行数。
- MySQL 客户端不能使用 TLS 和压缩；MongoDB 客户端不能使用压缩；SQL Server 客户端不能使用 MARS 和 LOGIN7 的功能扩展（会话恢复、UTF-8、Always Encrypted）。
- 以下情况会关闭会话（`unread`）：MySQL 的 `COM_CLONE`；MongoDB 的压缩消息和早于 `OP_MSG` 的消息（`OP_INSERT`、`OP_UPDATE`、`OP_DELETE`）；Redis 带 `AUTH` 的 `HELLO` 不是 `HELLO 3 AUTH 用户名 密码 SETNAME 名称` 的形式（`SETNAME` 可以省略）。早于 TDS 7.2（SQL Server 2005）的 SQL Server 客户端无法登录。
- Redis 执行 `SUBSCRIBE`、`MONITOR` 或 `CLIENT REPLY OFF` 之后，后面的命令记录不带结果。
