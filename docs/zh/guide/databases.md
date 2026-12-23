---
sourceHash: sha256-00000000
---

# 数据库

## 添加数据库 {#add-a-database}

1. 打开**堡垒机 › 数据库**，点**添加数据库**，填写名称、引擎、地址和账号。

   ![添加数据库的窗口，已填写地址、经由和账号](/media/guide/database-add-zh.webp)

   数据库只允许本机访问时，地址填写 `127.0.0.1:5432`，**经由**选择它所在的机器。

2. 在数据库页面的**账号**里点**设置登录信息**，填写数据库的用户名和密码。

3. 打开**查询**，输入语句，点**执行**。

   ![查询页面，一条 SELECT 语句和它的结果](/media/guide/database-query-zh.webp)

支持 PostgreSQL、MySQL、SQL Server、MongoDB 和 Redis。密码加密保存，不会再显示。

修改地址、**经由**或 **TLS** 后，要重新设置登录信息。

## 用本机的客户端 {#own-client}

先在 Beacon 里[添加 SSH 公钥](login.md#own-client)。

在数据库页面点**本地客户端**，复制两行命令。先运行第一行，再在另一个终端运行第二行：

```bash
ssh -N -o HostKeyAlias=beacon -L 15432:orders:5432 -p 17002 alice@beacon.example.com
psql "host=127.0.0.1 port=15432 user=ro dbname=orders sslmode=disable"
```

不需要数据库的密码。图形客户端也连接 `127.0.0.1:15432`，密码留空。

## 让同事使用 {#share}

在[授权规则](access.md)里选择**数据库**，在**数据库账号**里填写允许使用的账号，例如只读的 `ro`。

每条语句都在**命令记录**里，可以查到是谁执行的。

## 接下来 {#next}

- [限制谁能使用](access.md)
- [查看执行过的语句](sessions.md)
- [授权 Agent](agents.md)
