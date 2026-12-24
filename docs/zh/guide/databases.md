---
sourceHash: sha256-ad49a46c
---

# 数据库

数据库的密码交给 Beacon 保管以后，同事查数据不用知道密码，执行过的每条语句也都有记录。

## 添加数据库 {#add-a-database}

支持 PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis。

1. 打开**堡垒机 › 数据库**，点**添加数据库**。填上**名称**，选好**引擎**，填**地址**，在**账号**里写一个账号名，比如只读的 `ro`，再点**添加数据库**。

   ![添加数据库的窗口，已填写地址、经由和账号](/media/guide/database-add-zh.webp)

   数据库只允许本机访问的话，地址填 `127.0.0.1:5432`，**经由**选数据库所在的那台机器。

2. 在数据库页面的**账号**里，点这个账号的**设置登录信息**，填上数据库的用户名和密码，点**保存**。Beacon 会马上试着登录一次，告诉你填得对不对。密码加密保存，以后不会再显示。

3. 切到**查询**，输入一条语句，点**执行**。

   ![查询页面，一条 SELECT 语句和它的结果](/media/guide/database-query-zh.webp)

以后如果改了地址、**经由**或 **TLS**，存着的密码会被清掉，要重新设置一次登录信息。

## 用自己的客户端连接 {#own-client}

用 psql 或者图形客户端也行：Beacon 替你登录数据库，你不用知道密码。

先在 Beacon 里[添加 SSH 公钥](login.md#own-client)，然后在数据库页面点**本地客户端**，窗口里有两行命令。在一个终端里运行第一行，让它一直开着，再开一个终端运行第二行：

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

图形客户端也一样，连 `127.0.0.1:15432`，密码留空。客户端非要填密码，随便填一个。

## 让同事使用数据库 {#share}

在[授权规则](access.md)里加一条规则：**数据库**选这个库，**数据库账号**填他可以用的账号，比如只读的 `ro`。

他执行的每条语句都记在**命令记录**里。

## 接下来 {#next}

- [限制谁能使用数据库](access.md)
- [查看执行过的语句](sessions.md)
- [授权 Agent 接替你的工作](agents.md)
