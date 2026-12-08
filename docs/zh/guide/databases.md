---
sourceHash: sha256-203534eb
---

# 数据库

读完这一页，人和 Agent 就能通过 Beacon 使用一个 PostgreSQL、MySQL、Microsoft SQL Server、MongoDB 或 Redis 数据库，而他们谁也不持有它的密码。Beacon 把登录凭据密封保管，替来访者登录服务器，并记录每一条语句和命令。一次连接是这样走的：

- 调用者来到 Beacon：用自己的客户端（`psql`、`mysql`、`sqlcmd`、`mongosh`、`redis-cli`、驱动程序）经 SSH 通道，用 `run_command`，或者在控制台的 **数据库** 页面；
- Beacon 检查调用者是谁、`machines:ssh` 权限范围，以及允许调用者以所指账号使用这个数据库的访问规则；
- Beacon 用它为该账号保管的登录凭据登录服务器：数据库要求时走 TLS，从它自己的主机出发，或者经一台机器；
- 这次连接是一个会话，每条语句或命令是一条记录，带着它的结果（行、文档或回复的类型）或错误，以及耗时。

因为到服务器的连接是 Beacon 自己建立的，即使服务器要求 TLS，它也能读到每一条语句：TLS 是 Beacon 的。

Beacon 在这里负责的是通道、登录凭据的保管和记录，不是策略。它不过滤任何语句，也不审批任何语句。只能读的账号，就是一个只有读权限的数据库登录，由管理员为单独的账号保管。暂停开关能停下一切。事后，人或 Agent 都能从记录里读到做过什么。

你需要：

- Beacon 已在运行，并且打开了 SSH 通道：会话靠它记录（[打开通道](machines.md#turn-it-on)）。
- 用自己的客户端时：通道的公开地址，以及登记在 Beacon 里的你的 SSH 密钥（[以自己的身份连接](machines.md#connect-as-yourself)）。

## 添加数据库 {#add-a-database}

一个数据库有：

- 名称；
- 引擎：`postgres`、`mysql`、`sqlserver`、`mongodb` 或 `redis`；
- 地址、Beacon 怎样到达它，以及怎样检查它的 TLS；
- 一个或多个账号：客户端登录时用的、访问规则所指的名字。

在控制台里是 **数据库 › 添加数据库**。通过 API：

```bash
curl -s -X POST -H "Authorization: Bearer $BEACON_TOKEN" https://beacon.example.com/api/v1/databases -d '{
  "name": "orders", "engine": "postgres", "address": "127.0.0.1:5432", "via": "db-1",
  "tls": "verify", "ca": "-----BEGIN CERTIFICATE-----…", "default_database": "orders",
  "accounts": [{"name": "ro", "note": "reads"}, {"name": "rw", "note": "the application"}],
  "labels": {"env": "prod"}, "note": "orders, primary"
}'
```

在中心上，`beacon database add` 做同样的事：

```bash
docker exec beacon beacon database add orders -engine postgres -address 127.0.0.1:5432 -via db-1 -tls require \
  -default-database orders -accounts "ro:reads,rw:the application" -labels env=prod -note "orders, primary"
docker exec beacon beacon database add docs -engine mongodb -address docs.example.com -tls verify \
  -default-database shop -auth-source admin -accounts "ro:reads"
docker exec beacon beacon database add cache -engine redis -address 127.0.0.1 -via cache-1 -accounts ro
```

它会打印保管登录凭据和授予访问的命令。其他命令（[命令行](../reference/cli.md#beacon-database)）：

- `database list` 列出各个数据库，以及每个账号是否保管了登录凭据；
- `database set NAME` 修改它的参数给出的内容（`-via -` 表示不经机器）；
- `database remove NAME` 连同登录凭据移除一个数据库。

各个字段：

- **address** 是 `host` 或 `host:port`，即拨号连接服务器的地址。不写端口时用引擎自己的端口：PostgreSQL 5432、MySQL 3306、SQL Server 1433、MongoDB 27017、Redis 6379。SQL Server 的命名实例按它的端口到达。
- **via** 指定 Beacon 经哪台机器到达这个数据库，就像它到达网关后面的机器那样。不写时，Beacon 从它自己的主机拨号（两种情况都见下文）。
- **tls** 是 `off`、`require`（加密，不检查服务器的证书）或 `verify`（按 `ca`（PEM）或系统根证书检查，名称为 `tls_server_name` 或地址中的主机名）。Redis 和 MongoDB 从连接一开始就走 TLS。PostgreSQL 和 MySQL 在各自的协议里请求它，SQL Server 则在它的 PRELOGIN 里商定（[见下文](#logins)）。
- **default_database** 是客户端没有指定时，连接登录到的服务器上的数据库。对 Redis 它是一个数字（`0`、`1`、…），在 Beacon 登录之后选中。对 MongoDB，它是命令没有指定数据库时在其上执行的数据库（不写：`admin`）。
- **auth_source** 只属于 MongoDB：定义它的用户的那个数据库（不写：`admin`）。修改它会保留登录凭据：它们仍然发往同一台服务器。

数据库和集群一样，可以放在机器分组里、带标签，访问规则以同样的方式选中它们。核心数据库、经核心机器到达的数据库，以及这个标记本身，都只有所有者能改。

**经一台机器（`via`）。** Beacon 用一张只能转发端口、不能做别的事的证书，以那台机器的默认账号登录。再请它打开到这个地址的通道，地址由那台机器在它自己的网络里解析。所以这里的 `127.0.0.1` 指的就是那台机器本机上的数据库。

- 那台机器的 sshd 必须允许到这个地址的 TCP 转发（`AllowTcpForwarding`，设置了 `PermitOpen` 时也要列上）。
- 它必须是通过 SSH 到达、且不在网关后面的机器：Beacon 最多经过一台机器。

**从 Beacon 自己的主机（不写 `via`）。** 位于本机地址或链路上（`localhost`、`127.0.0.1`、`169.254.…`）的数据库会被拒绝（`machine.forbidden`）：请经它所在的机器到达它。只有主机上的 `beacon database add` 能在那里添加数据库，就像只有主机上的 `beacon machine add` 能在那里添加机器。

添加、修改和移除数据库需要 `machines:write`，并且能访问全部机器，和修改机器一样；或者用主机上的 `beacon database`。每次修改都写进审计日志（`database_add`、`database_update`、`database_remove`），并回显到聊天群。

## 保管它的登录凭据 {#logins}

Beacon 为每个账号保管一份登录凭据：服务器上的用户名和它的密码。在控制台里，是数据库抽屉中的 **登录凭据**。通过 API，以登录了控制台的人的身份：

```
PUT /api/v1/databases/orders/accounts/ro/login
{"user": "orders_ro", "password": "…"}
```

在中心上，密码从标准输入或文件读取，从不作为参数：

```bash
printf '%s\n' 'the-password' | docker exec -i beacon beacon database login orders -account ro -user orders_ro -password-file -
```

数据库只有一个账号时可以不写 `-account`；`-clear` 忘掉登录凭据。

- 只有能修改这个数据库的人，或主机上的 `beacon database login`，才能把登录凭据交给 Beacon。令牌和 Agent 都不行。
- 登录凭据用从主密钥派生的密钥密封，绑定到这个数据库、它的注册和这个账号。之后再也不会显示：各处只说 `login_set`、何时、由谁设置。
- 不写用户名或密码时，保留已保管的那个。对同一路径 `DELETE` 会忘掉它。审计日志（`database_login_set`、`database_login_clear`）和聊天群只说设置了，从不说它是什么。
- **保管的登录凭据只发往保管时的去处。** 修改数据库的地址、到达它所经的机器，或者检查它的 TLS 的方式，会忘掉它保管的全部登录凭据。移除一个账号，或者重新添加这个数据库（`replace`，这是一次新的注册），也是如此。这类修改之后请重新设置：能修改数据库的人，没有办法把它的密码送到别处。

Beacon 怎样登录各个引擎：

- **PostgreSQL**：SCRAM-SHA-256（并检查服务器的证明）、MD5，或者只在 TLS 上发送明文密码。
- **MySQL 和 MariaDB**：`caching_sha2_password`（它的完整认证走 TLS，或者用服务器的 RSA 公钥加密）、`mysql_native_password`，或者只在 TLS 上用 `mysql_clear_password`。
- **SQL Server**：SQL Server 身份验证（服务器自己的登录名，不是 Windows 的）。`tls` 为 `require` 或 `verify` 时，Beacon 在 PRELOGIN 里请求加密，并按服务器的回答去做：
  - 全部走 TLS（TLS 1.2，由 TDS 7 承载）；
  - 或者在服务器关闭了加密时，只让携带密码的 LOGIN7 走 TLS。

  `tls` 为 `off`、而服务器照样加密时，不检查它的证书，SQL Server 自己的客户端也不检查。
- **MongoDB**：SCRAM-SHA-256，或者对只有 SCRAM-SHA-1 的用户用 SCRAM-SHA-1，向认证源（auth source）认证，并检查服务器的证明。需要 MongoDB 3.6 或更高版本。
- **Redis**：对 Redis 访问控制列表（ACL）里的用户用 `AUTH user password`（Redis 6 及以后）。用 `requirepass` 时，以用户名 `default` 和这个密码保管登录凭据。Beacon 这时用 `AUTH password` 登录，每个 Redis 都认得这种写法，Redis 5 及更早的版本也一样。然后 `SELECT` 默认数据库。

在数据库里给每个账号分配你希望人和 Agent 通过它拥有的权限，比如只读账号用 `GRANT SELECT`、MongoDB 的 `read` 角色，或者带 `+@read` 的 Redis ACL 用户。Beacon 不另加限制。

### 检查登录凭据 {#check}

登录凭据一保管好就会检查一次，之后在 **登录凭据** 里每个账号旁的 **检查** 可以再查。Beacon 按执行语句的路径到达服务器：从它的主机或经那台机器，按数据库的 TLS 设置。它用保管的凭据登录后随即退出，不执行任何语句，也不打开会话。

它会说出是否登录成功，并附上服务器版本：

- PostgreSQL、MySQL 和 SQL Server 取自登录过程；
- MongoDB 取自 `buildInfo`；
- Redis 取自 `INFO server`，不能执行 `INFO` 的 Redis 账号则取自 `HELLO`。

否则说明原因：没有保管登录凭据、服务器无法到达、TLS 失败、登录被拒（用服务器自己的话），或者应答的一方不讲这个引擎的协议。密码错了，在这里就能看出来，而不是等到第一次使用时。

通过 API 是 `POST /api/v1/databases/orders/accounts/ro/check`，能以这个账号使用数据库的人或能修改数据库的人都可以调用。每次检查都写入审计日志（`database_check`），回答里不含登录凭据的任何内容。

## 让人和 Agent 使用它 {#access}

访问规则让它的主体使用它选中的数据库，就像让他们使用它选中的机器和集群一样：全部、按名称、按机器分组或按标签。`database_accounts` 指定他们使用的账号；不写就是全部账号。

```
POST /api/v1/access-rules
{"name": "on call: orders, reading", "subjects": [{"kind": "group", "name": "oncall"}, {"kind": "agent", "name": "claude-code"}],
 "databases": {"names": ["orders"]}, "database_accounts": ["ro"]}
```

在控制台里，访问规则的表单在 **机器** 和 **Kubernetes 集群** 旁边还有 **数据库** 和它们的账号。在中心上：

```bash
docker exec beacon beacon access add -name "on call: orders, reading" -subjects group:oncall,agent:claude-code \
  -databases orders -database-accounts ro
```

- 使用数据库需要 `machines:ssh`。规则只给了数据库、没有给机器的人或 Agent 也保留它，用来登录 SSH 通道。
- 所有者能以全部账号使用全部数据库。其他人需要规则。Agent 需要自己的规则，而且它的所有者也必须能以这个账号使用这个数据库。
- OAuth 登录（MCP）的授权如果指定了具体的机器、而不是全部机器，就用不了任何数据库。
- 收回访问权限会立刻关掉在这个数据库上打开的一切。修改它的路径、移除它、移除 Agent 或它的令牌，以及暂停开关，也都如此（[停下 Agent，暂停一切](stop.md)）。

## 用你自己的客户端使用它 {#own-client}

以你自己的身份登录 SSH 通道（和打开菜单时一样），把一个本地端口按名称转发到数据库。转发的主机就是数据库，端口写什么都行。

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

- **不会要密码**：你的 SSH 身份就是认证，Beacon 自己回应客户端的登录。客户端仍然发来的密码会被跳过，从不保留。
- **所以，凡是连到这个本地端口的，转发都以你的身份放行。** `ssh -L` 监听你这台机器的回环地址，这台机器上的每个用户和程序都连得到。只在你一个人用的机器上转发，用完就关掉。Beacon 把每个连接记在你名下。
- **客户端的用户名指定账号。** 它不是这个数据库的任何账号时（`psql` 会发送你的登录名），Beacon 选你能用的那唯一一个账号；你能用的账号有好几个时，它会告诉你有哪些。
- **客户端的数据库**是服务器上的数据库。没有指定，或者只写了用户名（`libpq` 默认如此）时，用这个数据库的 `default_database`。
- **Beacon 不向你的客户端提供 TLS**：那一侧由 SSH 通道加密。`sslmode=prefer`（`psql` 的默认值）和 `--ssl-mode=PREFERRED` 也可以用。要求 TLS 的客户端（`sslmode=require`、`--ssl-mode=REQUIRED`、`sqlcmd -N m`、`mongosh --tls`、`redis-cli --tls`）会被拒绝。Beacon 到服务器的连接按数据库的设置使用 TLS。
- **命令从哪里来**：`GET /api/v1/databases` 为你能用的每个数据库给出这条 `ssh` 命令（`forward`），MCP 的 `list_machines` 在 `databases` 下也给出。Agent 用同样的 `ssh`，用它自己的密钥登录。控制台的数据库抽屉在 **用你自己的客户端使用它** 下给出这两条命令。SSH 通道还没有公开地址，或者你在 Beacon 里还没有 SSH 密钥时，它会说明。
- **在 `psql` 里按 Ctrl-C**，会经同一个转发、在一条单独的连接上发出取消请求；Beacon 把它转给服务器。
- **Beacon 不能放客户端进来时**，客户端会打印原因，以 `beacon:` 开头：没有规则给这个账号、Beacon 没有为它保管登录凭据，或者服务器拒绝了登录凭据。

每个引擎的客户端都有自己的登录方式，Beacon 一一应答：

- **SQL Server。** Beacon 回答客户端的 PRELOGIN，说自己没有加密，再读取它的 LOGIN7：
  - 其中的用户名指定账号，数据库（`-d`）指定数据库；
  - 它的密码（`sqlcmd` 要求有一个，写什么都行）会被跳过；
  - `-No`（驱动程序用 `Encrypt=Optional`）让客户端在不加密的情况下继续。要求加密的客户端（`-N m`、`-N s`、TDS 8 的严格加密）会放弃。

  Beacon 用一个和客户端相仿的 LOGIN7（同样的 TDS 版本、包大小、选项和名称）登录服务器，好让服务器的回答（Beacon 把它转回去）适合这个客户端。不应答 Windows 身份验证。
- **MongoDB。** 驱动程序的 `hello` 发往服务器（Beacon 已经拨通它，但还没有登录）。服务器的回答再转回来，去掉其中会让客户端登录或压缩连接的部分（`saslSupportedMechs`、`speculativeAuthenticate`、`compression`）。
  - 驱动程序会打开一些只用来监视服务器的连接，只说 `hello`、别的什么都不说。这些连接就这样应答，驱动程序保持多久就保持多久，服务器以流式发来的对等待型 `hello` 的回答随来随转。它们不算会话。
  - 第一条其他命令让 Beacon 以这个账号登录，然后再发往服务器。
  - 要在几个账号中指定一个，用 PLAIN 和任意密码登录，Beacon 自己应答它：`mongosh "mongodb://ro:beacon@127.0.0.1:17017/shop?directConnection=true&authMechanism=PLAIN&authSource=%24external"`。
  - SCRAM（给出用户时 `mongosh` 的默认方式）会被拒绝，并附一条说明原因的消息：它会要 Beacon 证明一个它并不持有的密码。
- **Redis。** Redis 没有握手，所以 Beacon 在转发客户端的命令时自己读它们。
  - 第一条命令里的用户名指定账号（`redis-cli --user ro --pass beacon` 发送 `AUTH ro beacon`）；没有用户名时，Beacon 选你能用的那一个。客户端想等多久，Beacon 就等这第一条命令多久，就像 `redis-cli` 等你敲入一行。
  - 每条 `AUTH`，以及 `HELLO` 里的 `AUTH`，都换上 Beacon 保管的登录凭据、而不是客户端给的内容再转发。这样服务器照常回答它，连接也一直以这个账号登录。
  - `-n` 和 `SELECT` 照常选择数据库。
  - 服务器的回复按它发出的原样返回，只有 Beacon 保管的密码除外：`CONFIG GET` 把保存密码的设置（`requirepass`、`masterauth` 之类）答成 `***`，无论用什么模式；`ACL GETUSER` 和 `ACL LIST` 答出的密码哈希会被隐去，和 [run_command 一样](#record)，事务的 `EXEC` 里也是。在 `SUBSCRIBE`、`MONITOR`、`CLIENT REPLY OFF` 之类的命令之后，后面的回复无法再和命令一一对应，这时凡是形如上述回答的回复，都同样隐去。

## 执行一条语句 {#run}

`run_command` 用 `database` 代替机器，就以你指定的账号（不写：你能用的那一个）在那里执行一条语句。它回答语句的 `columns`、`rows`（文本；NULL 为 null；前 100 行）、`row_count`、`tag` 和服务器的 `error`：

```json
{"database": "orders", "account": "ro", "command": "SELECT id, state FROM orders ORDER BY id DESC LIMIT 5"}
```

对 MongoDB，`command` 是一个 JSON 格式的命令文档，第一个键是命令名，和驱动程序发送的一样。Extended JSON 的 `$oid`、`$date`、`$numberLong`、`$numberDecimal` 等按它们代表的值读取。对 Redis，它是一行命令，和 `redis-cli` 读取的一样，带着引号和转义：

```json
{"database": "docs", "command": "{\"find\": \"orders\", \"filter\": {\"state\": \"open\"}, \"limit\": 10}"}
{"database": "cache", "command": "HGETALL session:42"}
```

它们的回答是 `reply`，为 JSON。

- **MongoDB 的回答**写成宽松模式的 Extended JSON：`{"$oid": …}`、`{"$date": …}`；超过 2^53 的 64 位整数写成 `{"$numberLong": "…"}`，否则 JavaScript 和 MCP 会把它舍入。`row_count` 是游标第一批的文档数或写操作的 `n`。错误是 `ok: 0` 或写操作的第一个 `writeErrors`（`code`，`codeName` 作为 `state`，`errmsg` 作为 `message`）。
- **Redis 的回复**把类型放在 `reply_type` 里（`bulk string of 12 bytes`、`array of 3 elements`、`integer`、`nil`），错误的第一个词（`ERR`、`WRONGTYPE`）作为 `code`。值这样写：
  - 字符串写成字符串，不是 UTF-8 的按 `redis-cli` 的写法用 `\xHH`；
  - 数字写成数字；超过 2^53 的数和大数写成字符串，免得读取方舍入；
  - nil 写成 null，数组或集合写成数组，映射写成对象。

SQL Server 和其他引擎一样回答列和行，值为文本：数字，带四位小数的 `money`，按 SQL Server 写法的日期和时间（`2026-12-07 09:30:00.1234567`），写成 `0x…` 的二进制数据，以及通常形式的 `uniqueidentifier`。

REST API 对应的是 `POST /api/v1/databases/orders/run`，参数有：

- `statement` 和 `account`；
- `database`，即服务器上的数据库：对 Redis 是一个数字；对 MongoDB，不写就是默认数据库，否则是 `admin`；
- `timeout`：默认 60 秒，最多 600；
- `rows`：默认 100，最多 1000（MongoDB 指文档，Redis 指元素）。

在控制台里，数据库抽屉有一个按引擎命名的执行面板：

- PostgreSQL、MySQL 和 SQL Server 是 **执行 SQL**，最多取 1000 行并显示成表格，过长的值在单元格内滚动；
- MongoDB（命令文档）和 Redis（命令）是 **执行命令**，回复显示为缩进的 JSON。

下面是在这个数据库上执行过的内容。结果更长时，会说明显示了多少行，并链接到会话，会话页面上有完整结果。

- 每次执行都是一条单独的连接：事务不会延续到语句之后。用分号分开的几条语句，或者一个 SQL Server 批处理，回答最后一条的结果，和 `psql -c` 一样。
- 很长的结果会被截断：`next` 说明回答里有多少行，以及怎样读到其余的，也就是这条语句的输出（[见下文](#record)）。
- MongoDB 或 Redis 的回复按回答能容纳的部分截断（`rows` 个文档或元素、30,000 个字符的 JSON），`next` 说明怎样缩小命令的范围。MongoDB 游标里其余的文档留在服务器上，游标随即关闭。
- 超过超时时间的语句，它的连接会被关闭（`timed_out`）；事务随后由服务器回滚。

| 错误 | 含义 |
| --- | --- |
| `database.no_login` | Beacon 没有为这个账号保管登录凭据 |
| `database.sign_in` | 服务器拒绝了登录凭据 |
| `database.unreachable` | 无法到达服务器 |
| `access.denied` | 没有规则让你使用这个账号 |

## 记录了什么 {#record}

一切都通过记录已有的接口读取，所以人或 Agent 都能还原发生了什么：

- **每次连接**是一个 `database` 类型的会话，机器是 `database:orders`，账号是数据库的账号。它带着是谁、怎样来的（`ssh`、`mcp`、`api`、`console`）、Agent 运行和它给出的原因、引擎、Beacon 登录时用的服务器用户和数据库、多少条语句，以及经过的机器（`gateway`）。

  它以 asciicast v3 录制，包含每条语句和它的结果，可以在 **会话** 里回放、实时观看和结束（`POST /api/v1/sessions/{id}/terminate`）。它的审计条目是 `database_session`。
- **每条语句或命令**是一条 `sql` 类型的命令记录（`GET /api/v1/commands?machine=database:orders&kind=sql`），包括：
  - 是谁、数据库和账号，以及文本；
  - 它发往的数据库和服务器用户，是否是预备语句；
  - 根据服务器的回答得到的 `rows`（返回或影响的行数；MongoDB 的文档数；Redis 回复的元素数）、Redis 回复的类型和大小（`reply`），或者 `error`（代码和消息）；
  - `duration_ms`。

  语句和其他命令一样可以搜索、导出为 CSV，也在[时间线](reconstruct.md)上（`database=orders`）和它的事件包里。
- **文本是什么**，按引擎：
  - PostgreSQL 和 MySQL：发出的语句本身。
  - SQL Server：批处理的文本；RPC 的语句（`sp_executesql` 的、预备语句的），按名称调用的存储过程记为 `EXEC` 加上过程名；事务管理器的请求记为它所代表的语句（`BEGIN TRANSACTION`、`COMMIT TRANSACTION`）。
  - MongoDB：命令名和它的集合。读写文档的命令再加上它的过滤条件（`find orders {"state":"open"}`：`find` 的 filter，`count` 和 `findAndModify` 的 query，`update` 和 `delete` 的第一个 `q`，`aggregate` 的 pipeline）。命令写入的文档只计数、不保留（`insert orders [3 documents]`）；其他命令记下它的其余字段。

    名字看起来像机密的值（`pwd`、`password`、`token`、`secret`、`credential`、API 密钥或私钥）记为 `***`。驱动程序自己添加的字段（`lsid`、`$clusterTime`、`$readPreference`）不记。
  - Redis：命令和它的参数，按 `redis-cli` 显示的方式加引号。命令写入的值不保留，只记大小（`SET session:42 [118 bytes] EX 3600`；`HSET`、`LPUSH`、`MSET` 写入的值和 `XADD` 字段的值，`PUBLISH` 的消息，`EVAL` 的参数）：它们是数据，就像语句绑定的参数一样。键、读取的字段和选项都保留。超过 16 KiB 的参数按大小记录。
  - 不是 JSON 的 MongoDB 命令（`mongosh` 自己的写法，如 `{createUser: "app", pwd: "…"}`）或引号没有闭合的 Redis 命令行不会执行。它只按第一个词和大小记录（`createUser [beacon: not read as a command, 55 bytes]`）：Beacon 分辨不出其余的词里哪个是密码。
- **它的输出**（`GET /api/v1/commands/{seq}/output`，`get_session` 带 `command`）：
  - Beacon 执行的语句，输出是结果的文本（MongoDB 和 Redis 是回答里的回复，写成缩进的 JSON），最多 10,000 行、1 MiB。这就是 Beacon 给执行者看到的内容，和命令的输出一样保留，读记录的人能看到 Agent 当时看到的东西。
  - 你自己的客户端发出的语句，输出是一行，说明它的行数、回复的类型或错误，以及耗时。这些行发给了你的客户端，不会保留：一个转发可以带走整个数据库的转储，保留它就等于把数据库复制进 Beacon 的记录。
- **从不记录**：
  - 密码：没有人能读回它，任何记录都不含它；
  - 预备语句或 RPC 绑定的参数值，其中可能有机密；
  - `COPY`、`LOAD DATA LOCAL INFILE` 和 SQL Server 批量加载的数据；
  - MongoDB 写入的文档，以及 Redis 写入的值。

  语句或命令设置的机密尽可能记录成 `***`：
  - `PASSWORD`、`SECRET` 或 `IDENTIFIED BY` 之后的字面量（`CREATE LOGIN app WITH PASSWORD = '***'`），引号没有闭合时直到语句结尾；服务器关于这条语句的消息可能引用它，其中也记成 `***`；
  - Redis 的 `AUTH` 和 `HELLO … AUTH`、`CONFIG SET requirepass` 和 `masterauth`、`ACL SETUSER` 的密码和哈希（`>***`）、`MIGRATE` 的 `AUTH`，以及 Sentinel 的 `auth-pass` 和 `sentinel-pass`；
  - SQL Server 的 `sp_addlogin`、`sp_password` 及同类存储过程；
  - MongoDB 的 `createUser` 和 `updateUser`（`pwd`），以及在已打开的连接上的登录。

  Redis 的 `CONFIG GET` 把这些设置的值答成 `***`，`ACL GETUSER` 把密码哈希答成 `***`，`ACL LIST` 把每个哈希答成 `#` 后跟一串 `*`：经 Beacon 运行时（`run_command`、`POST /api/v1/databases/{name}/run`），回答和保存的输出里都是；经 SSH 通道用你自己的客户端时也是。超过 16 KiB 的语句会被截断，并带上标记。
- **没有记录就不放行。** Beacon 在途中读到每一条语句，连接会等记录跟上，而不是抢在记录前面。录像写不进去，或者达到 16 MiB 的上限，会话就会关闭。

覆盖这个数据库的人（所有者，或者有规则给了它的人），在有读取会话的权限范围时，能看到它的会话和语句；其他人看不到。

## 限制 {#limits}

- 只支持 PostgreSQL、MySQL 和 MariaDB、SQL Server、MongoDB 和 Redis。其他数据库（Oracle、ClickHouse 等）经机器的端口转发到达，Beacon 不记录它们的协议（[连数据库](machines.md#databases)）。
- Beacon 只到达一台服务器：不到达 MongoDB 副本集或分片集群的其他成员（请用 `directConnection=true` 连接），不到达 Redis Cluster 重定向去的节点（`MOVED`），也不支持 Sentinel。
- 不支持用 Kerberos 或 GSSAPI、客户端证书、`sha256_password`、`client_ed25519`、多因素、Windows 或 Microsoft Entra 身份验证（SQL Server）、x.509、LDAP 或 AWS IAM（MongoDB）登录。
- 预备一次、执行多次的语句只在预备时记录一次；之后的执行不再记录。一条消息里、或 PostgreSQL 扩展协议的一次同步里的多条语句，按服务器回答的顺序计算行数。一条 SQL Server 消息里有多个 RPC 时，只记录第一个。
- 不向 MySQL 客户端提供 TLS 和压缩；不向 MongoDB 客户端提供压缩；不向 SQL Server 客户端提供 MARS，LOGIN7 的功能扩展（会话恢复、UTF-8、Always Encrypted）也一个都不转发。
- Redis 执行 `SUBSCRIBE`、`MONITOR` 或 `CLIENT REPLY OFF` 之后，服务器发来的内容不再是对命令的回答：之后的命令记录时不带结果。
