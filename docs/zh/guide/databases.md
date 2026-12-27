---
sourceHash: sha256-fc4ffb1b
---

# 数据库

成员或 Agent 需要查询线上数据时，通常要先拿到数据库的密码。密码交给 Beacon 保管以后，成员和 Agent 按各自的授权通过 Beacon 连接数据库，由 Beacon 代为登录，执行的每条语句都有记录。

## 添加数据库 {#add-a-database}

1. 打开**堡垒机 › 数据库**，点**添加数据库**。填写**名称**，选择**引擎**（PostgreSQL、MySQL、SQL Server、MongoDB 或 Redis），填写**地址**，在**账号**里填一个账号名，例如只读的 `ro`，再点**添加数据库**。

   ![添加数据库的窗口，已填写地址、经由和账号](/media/guide/database-add-zh.webp)

   如果数据库只允许本机访问，地址填 `127.0.0.1:5432`，**经由**选数据库所在的那台机器。

2. 在数据库页面的**账号**里，点这个账号的**设置登录信息**，填写数据库的用户名和密码，点**保存**。Beacon 会立即尝试登录一次，并提示填写是否正确。密码加密保存，以后不会再显示。密码已经在密码库里时，点**使用密码库条目**[选择条目](vault.md#link)，无需填写。

3. 切换到**查询**，输入一条语句，点**执行**。

   ![查询页面，一条 SELECT 语句和它的结果](/media/guide/database-query-zh.webp)

之后如果修改了地址、**经由**或 **TLS**，已保存的密码会被清除，需要重新设置登录信息。

## 用自己的客户端连接 {#own-client}

psql 和图形客户端可以继续使用，连接经过 Beacon，由 Beacon 代为登录数据库。

先在 Beacon 里[添加 SSH 公钥](login.md#own-client)，然后在数据库页面点**本地客户端**，窗口里有两行命令。在一个终端里运行第一行并保持运行，再打开一个终端运行第二行：

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

图形客户端的用法相同：连接 `127.0.0.1:15432`，密码留空。如果客户端要求必须填写密码，随意填写一个。

## 授权成员使用数据库 {#share}

成员或 Agent 要使用这个数据库，先在[授权规则](access.md)里添加一条规则：**数据库**选这个数据库，**数据库账号**填对方可以使用的账号，例如只读的 `ro`。

对方执行的每条语句都会出现在**命令记录**里。

## 接下来 {#next}

- [设置谁可以使用数据库](access.md)
- [查看执行过的语句](sessions.md)
- [授权 Agent 接替你的工作](agents.md)
