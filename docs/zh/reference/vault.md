---
sourceHash: sha256-5feb359d
---

# 密码库

操作步骤见指南：[条目](../guide/vault.md)、[共享密码](../guide/sharing.md)、[导入密码](../guide/import.md)和[浏览器扩展](../guide/extension.md)。

## 条目类型 {#items}

| 类型 | 字段（密钥加粗） |
| --- | --- |
| 登录信息 | 用户名、**密码**、**TOTP**（base32 密钥或 `otpauth://` 地址）、网站及其[匹配方式](#matching)、[通行密钥](#passkeys) |
| 支付卡 | 持卡人、卡组织、**卡号**、到期月份和年份、**安全码** |
| 身份 | 称谓、姓名、地址、公司、邮箱、电话、用户名、**社会保障号**、**护照号码**、**驾照号码** |
| 安全笔记 | 笔记内容 |
| SSH 密钥 | **私钥**、公钥、指纹。Beacon 可以生成 Ed25519 密钥对 |
| API 凭据 | HTTPS 端点、请求方法、其他方法、请求头、**密钥** |

每个条目还有名称、备注、附件和自定义字段：文本、**隐藏**、复选框，登录信息还可以有关联字段。关联字段的名称写网页输入框的 `id`、`name`、标签或占位文字，扩展会往这个输入框里填用户名或密码。名称前加上 `id=`、`name=`、`label=` 或 `placeholder=`，就只比较这一项。

TOTP 支持 SHA-1、SHA-256 和 SHA-512，6 到 10 位数字，周期不限。

## 集合权限 {#permissions}

每种权限都包含上面的权限。同一条目在多个集合里时，按其中最高的权限。

| 权限 | API 中的值 | 可以 |
| --- | --- | --- |
| **查看（不含密钥）** | `view_without_secrets` | 看到条目，看不到密钥，可以在请求、命令和文件里[使用](#use) |
| **查看** | `view` | 查看和复制密钥，查看 TOTP 验证码，下载附件，用通行密钥登录 |
| **编辑** | `edit` | 添加、修改、移入回收站和恢复条目，把条目分配到集合，添加附件和通行密钥 |
| **管理** | `manage` | 永久删除条目，修改集合的名称和成员，删除集合，给 Agent 授权 |

| 谁 | 可以 |
| --- | --- |
| 所有人 | 使用个人密码库。除了自己授权的 Agent 和紧急联系人，其他人看不到 |
| 所有者，以及他们角色为[所有者](permissions.md#presets)的 Agent | 管理全部集合，一次导出全部集合，修改**密码库 › 设置** |
| 密码库管理员（**密码库 › 设置**，`credentials.admins`） | 管理全部集合，一次导出全部集合 |

- 共享的条目不能变回个人条目。用**克隆**可以复制一份到个人密码库，附件和通行密钥不会复制。
- `Ops/Databases` 显示在 `Ops` 下面，但成员是单独的：`Ops` 的权限对它无效。
- 文件夹、收藏和归档只对自己生效，共享的条目也一样。
- 集合里还有只属于这一个集合的条目时，不能删除。

## Agent {#agents}

条目、集合和个人密码库都可以授权给 Agent，期限 1 到 365 天，权限有四种。

| 权限 | API 中的值 | Agent 可以 |
| --- | --- | --- |
| **仅使用** | `use` | 看到条目和备注，[使用](#use)里面的密钥。密钥由 Beacon 填到 Agent 指定的位置，不写入对话和记录 |
| **查看** | `read` | 还能读取内容本身，例如隐藏字段里的恢复码（要说明理由，理由会记录），下载附件，[导出](#export)它能读取的条目 |
| **编辑** | `edit` | 还能添加、修改、移入回收站和恢复条目，添加附件，[导入](#import-formats)文件 |
| **管理** | `manage` | 还能永久删除条目，修改集合的名称和成员，给其他 Agent 授权 |

- 登录网站、调用 API 和运行程序，有**仅使用**就够用。每次使用都有记录，包括是哪个 Agent、用了哪个条目、用在哪里。这个权限不保证 Agent 一定[拿不到密钥](#masking)，因此只授权你放心交给它的条目。
- 授权条目或集合，要对它有**管理**权限。个人密码库只能授权给自己的 Agent：点**我的密码库**旁边的编辑按钮。授权期间，只有你能给这个 Agent 添加令牌和 SSH 密钥。
- Agent 要有作用域 `secrets:use`，**自定义**以外的角色都包含它。对同一条目，Agent 的权限不会超过它的所有者；所有者失去权限时，Agent 同时失去。
- Agent 只能看到授权给它的条目。在它的页面上把**可见范围**设为**所有者可见的全部名称**后，`list_secrets` 加上 `directory`（`GET /api/v1/vault/items?directory=true`）还会在 `may_ask_for` 里列出你能看到的其他条目，供它[申请授权](../guide/access-requests.md#agent)。每个条目只有 ID、类型、名称、网站和所在集合，不含用户名、备注、自定义字段、附件和网址的路径，也不包括回收站和归档里的条目。只有你能开启。开启期间，只有你能给这个 Agent 添加令牌和 SSH 密钥。
- Agent 给其他 Agent 授权时，权限和期限都不会超过自己的。
- Agent 只能导出它的所有者有**管理**权限的集合，导出的文件不含通行密钥。
- 你授权 Agent 访问自己的密码库后，它也能处理你的 Send：**查看**可列出，**编辑**可创建、修改和删除。
- 紧急访问、收藏，以及创建和使用通行密钥，由成员自己操作。
- 条目的**访问权限**里显示每个 Agent 最近一次使用的时间。`GET /api/v1/vault/grants?agent=NAME` 列出一个 Agent 获得的全部授权，其中 `last_used` 是最近一次使用的时间。

## 使用密钥而不读取 {#use}

Agent 执行任务需要密码或密钥时，可以由 Beacon 直接填到要用的地方。Agent 只需指定条目，程序的输出和文件的记录里，密钥都替换成 `[secret:条目名称]`。有**仅使用**权限就可以这样使用。

| 用在哪里 | MCP | REST |
| --- | --- | --- |
| [请求](#use-request) | `use_secret` | `POST /api/v1/vault/items/{id}/use` |
| [命令](#use-command) | `run_command` 的 `secrets` | `POST /api/v1/machines/{name}/run`、`POST /api/v1/jobs` |
| [文件](#use-file) | `write_file` 的 `secrets` | `PUT /api/v1/machines/{name}/files/text` |
| [Agent 自己电脑上的程序](#vault-run) | 在终端运行 `beacon vault run` | |

每次使用都先写入条目的操作记录和操作日志，再取出密钥。记录里有机器、会话，以及 Agent 给出的[运行标识和理由](ssh.md#run)。命令记录里也会列出这条命令用到的条目。

### 用在请求里 {#use-request}

| 条目 | 发往 | 方式 |
| --- | --- | --- |
| API 凭据 | 它的端点，以及端点下的路径 | 密钥放在它的请求头里。请求方法用它自己的，或者**其他方法**里的一种 |
| 登录信息 | 它自己的 `https://` 地址，范围由[匹配方式](#matching)决定：**完全相同**和**开头相同**只能请求匹配的地址，其他方式可以请求这台主机上的任意路径。匹配方式为**从不匹配**或**正则表达式**的地址不使用。有多个地址时用 `uri` 选择 | 用户名和密码以 HTTP Basic 发送，请求方法不限 |

- 返回状态码、最多 64 KiB 的文本、Cookie，以及后续请求要用的响应头：`Link`、`Location`、`Content-Type`、`ETag`、`Last-Modified`、`Retry-After`、`X-Total-Count`、`X-Request-Id`、限流信息，还有保存会话的 `Authorization`、`X-Auth-Token`、`X-Subject-Token` 和 `X-CSRF-Token`。遇到重定向时返回重定向本身，不会跟随。
- 响应里含有密钥时，只返回状态码和 `note`，不返回内容。有些服务会原样返回收到的内容，如果只去掉密钥，逐个提交猜测的人就能看出哪个猜对了。每次都会记录，并发出[告警](metrics.md#security-alerts) `SecretReflected`。
- 出现这样的响应后，不论是谁发的请求，条目都会对只能使用、不能查看它的人锁定，与多次登录失败后锁定账号相同，他们再使用会返回 `secret.reflected`。可以查看密钥的人不受影响。查明服务返回密钥的原因后，由有**管理**权限的人在条目页面点**恢复使用**解除锁定，Agent 可以调用 `POST /api/v1/vault/items/{id}/use/resume`。条目的 `use_suspended_at` 是锁定的时间。
- Agent、令牌和无权查看密钥的成员，只能使用至少 8 个字符的密钥。更短的可能这样被猜出，返回 `secret.too_short`。
- 无权查看密钥的人也不能使用弱密钥，会返回 `secret.too_weak`。按[弱密码](#reports)报告 0 到 4 的评分，密钥至少要达到 3，约需猜测 2^45 次。生成器按默认设置生成的密码可以达到 4。
- 调用方发送的内容按原样记录，包括地址里的路径、运行标识和理由。Beacon 只检查响应，查找的是 API 凭据的密钥或登录信息的密码，包括编码后的形式，以及请求内容里用到的隐藏字段。其他隐藏字段、TOTP 密钥和历史密码没有发给服务，因此不查找。TOTP 验证码会替换成 `[secret:条目名称]`。
- 响应不是 UTF-8 文本时不返回内容，因为无法在其中查找密钥。
- 一次请求最多可以另加 20 个请求头。放密钥的请求头和 `Authorization` 不能加，除非密钥[放在请求内容里](#use-sign-in)或者没有发送。会改变请求去向或解析方式的也不能加，例如 `Host`、`X-Forwarded-*`、`Content-Encoding`、`Transfer-Encoding`、`Accept-Encoding`、`Accept-Charset`、`Range`，以及 `X-HTTP-Method-Override` 等指定其他请求方法的请求头。查询参数或内容里的 `_method` 字段、超出地址范围或经过两次百分号编码的路径，同样会被拒绝。
- 勾选了**每次都要求输入密码**的条目，成员自己不能用在请求里。
- 地址必须在公网上，域名解析到内网地址也会被拒绝。要访问内网的服务，由所有者把它的主机加入**允许的 API 主机**（`credentials.allowed_hosts`）。这个列表里有主机时，其他主机都会被拒绝。

::: warning
**仅使用**和**查看（不含密钥）**权限只适合密钥是随机生成的条目。如果服务会原样返回收到的内容，一次请求就能尝试几千个值，猜中的那一次才会触发锁定。密钥有规律时，例如一个单词加几位数字，这一次请求就把范围缩小到几千个，即使密钥没有被评为弱密钥。
:::

### 用来登录 {#use-sign-in}

网站和 API 的登录请求，用户名和密码放在请求内容里。在要填的位置写 `{"$secret": "字段"}`，字段与[命令](#use-command)里的相同：

```json
{
  "path": "/api/session",
  "body": {
    "email": {"$secret": "username"},
    "password": {"$secret": "password"},
    "code": {"$secret": "totp"}
  }
}
```

请求默认以 JSON 格式用 `POST` 发送，只发往条目自己的地址。加上 `"content_type": "application/x-www-form-urlencoded"` 时按表单发送。API 凭据也可以这样用。这时密钥只放在请求内容里，不会再放进请求头。

登录后的会话在响应里：Cookie 在 `set_cookie`，令牌在响应内容或响应头里。后续请求把它放进 `headers` 的 `Cookie` 或 `Authorization`，并加上 `without_secret`：

```json
{
  "path": "/api/orders",
  "headers": {"Cookie": "session=…"},
  "without_secret": true
}
```

- `without_secret` 表示这次请求不带密钥，仍然只发往条目的地址。登录表单里有隐藏的 CSRF 字段时，先用它获取登录页面。
- Cookie 和令牌会出现在对话里，在会话结束前，拿到它们就能使用这个会话。
- 要跳转到其他主机登录，或者表单由脚本生成的网站，需要[用浏览器登录](#use-browser)。

### 用在命令里 {#use-command}

```json
{
  "machine": "db-1",
  "command": "pg_dump -h 127.0.0.1 -U backup shop > /backup/shop.sql",
  "secrets": [{"id": "743b833d27138fe8c9d18e02c3786e00", "env": "PGPASSWORD"}]
}
```

| 每一项包含 | |
| --- | --- |
| `id` | 条目 |
| `field` | `password`、`username`、`totp`（当前的验证码）、`private_key`、`secret`，或自定义字段的名称。不写时，登录信息取密码，API 凭据取密钥，SSH 密钥取私钥 |
| 三选一：`env` | 保存密钥的环境变量 |
| `file` | 保存临时文件路径的环境变量，密钥在这个文件里。只有执行命令的账号能读取，命令结束或连接中断时删除。无法确认是否已经删除时，结果里的 `note` 会给出它所在的目录 |
| `stdin` | 设为 `true` 时，密钥作为命令的标准输入 |

一条命令最多使用 20 项，在多台机器上执行作业时，每台机器都会重新取用。密钥不会出现在命令行里，因此在机器的进程列表里也看不到。机器上无需另外配置。

Telnet 设备和数据库会返回 `secret.unsupported`，它们由 Beacon [代为登录](ssh.md#telnet)。保存的作业和自愈规则不能使用密钥。勾选了**每次都要求输入密码**的条目，成员自己不能用在命令里。

### 用在文件里 {#use-file}

```json
{
  "machine": "web-1",
  "path": "/etc/shop/db.conf",
  "content": "user = shop\npassword = {{secret:db}}\n",
  "secrets": [{"id": "743b833d27138fe8c9d18e02c3786e00", "name": "db"}]
}
```

新建的文件只有写入它的账号能读取（`0600`），已有的文件保持原来的权限。记录的差异里，密钥显示为 `[secret:条目名称]`。

### 去掉密钥的范围 {#masking}

机器返回的内容都会先去掉密钥，再保存或返回，包括输出、录像、文字记录、作业结果，以及文件原来的内容。识别的是完整的密钥，中间夹有颜色等终端控制符时也能识别，还包括以下写法：

| 写法 | 例如 |
| --- | --- |
| JSON | `\"`、`\u0027` |
| HTML | `&quot;`、`&#39;`、`&#x27;` |
| URL | `%2F`、`%2f`，用 `+` 表示空格 |
| Shell 的引号和转义 | `printf %q`、`export -p`、`declare -p`、`set` |
| base64 和十六进制 | 分成多行或带空格时也能识别 |

只出现一部分的密钥会保留在文本里。如果这样也去掉，就可以逐个字符地猜出密钥。

调用方发送的内容按原样记录，包括命令、标准输入和文件内容，只有 Beacon 填入密钥的位置显示 `[secret:条目名称]`。如果把调用方自己写的值也去掉，记录就会告诉他猜对了。

::: warning
这样可以避免密钥无意中进入提示词、记录和聊天，但不能阻止 Agent 有意获取：它在机器上能执行命令时，有**仅使用**权限就能做到。只有你放心把密钥交给它时，才授权它在机器上使用。

- 命令先改变了密钥再输出，例如只输出一部分、倒序、加密，或者与其他内容一起转成 base64。
- 命令把密钥发送到别处，或者写入文件，之后又被读取。
- 命令执行期间，机器的管理员或同一账号查看了它的环境变量。
:::

短于 4 个字符的内容无法与其他文本区分，不能用在命令和文件里。

### 用在 Agent 自己的电脑上 {#vault-run}

先在命令行登录一次，身份选获得授权的那个 Agent：

```bash
beacon login https://beacon.example.com -agent claude
```

浏览器会打开 Beacon。确认 Agent，选择有效期，点**允许**。之后 Agent 就可以带着密钥启动程序：

```bash
beacon vault run -env PGPASSWORD="Shop database" -env PGUSER="Shop database:username" -- psql -h db.example.com shop
beacon vault run -file KEY="Deploy key" -- sh -c 'ssh -i "$KEY" deploy@web-1.example.com uptime'
```

`beacon vault run` 把密钥放进环境变量后启动程序，并从程序的输出里去掉密钥。条目用 ID 或名称指定，冒号后面可以写字段。用 `-file` 时，密钥放在临时文件里，变量的值是文件路径。这个文件只有你的账号能读取，程序结束时删除。

- 密钥会发送到运行程序的电脑。每次都记录字段、程序和电脑的名称，也计入[告警](metrics.md#security-alerts) `SecretReadsUnusual`。
- 登录状态保存在配置目录的 `beacon/sign-ins.json`（Linux 在 `~/.config`，macOS 在 `~/Library/Application Support`），只有你的账号能读取。运行 `beacon logout`，或在 Agent 页面的 **OAuth 登录**里点**吊销**，都可以结束登录。
- 浏览器在另一台电脑上时，在那里打开 `beacon login` 显示的地址。最后浏览器会停在一个打不开的页面，把它的地址粘贴到终端。
- 在脚本或容器里，可以改为设置 `BEACON_URL`，并把 Agent 的令牌放在 `BEACON_TOKEN` 里。设置了 `BEACON_RUN` 和 `BEACON_REASON` 时，也会写入记录。
- 退出码与程序的相同。程序的输出不直接连到终端，全屏界面的程序无法使用。
- Linux 和 macOS 的 `beacon` 可以在[发布页](https://github.com/openlinkos/beacon/releases)下载。

### 用浏览器登录 {#use-browser}

有些网站必须用真实的浏览器登录。这时由 Agent 写一个操作浏览器的脚本，启动时把用户名和密码放进环境变量：

```bash
beacon vault run -env SITE_USER="Shop admin:username" -env SITE_PASSWORD="Shop admin" -- node sign-in.mjs
```

```js
await page.fill('#email', process.env.SITE_USER)
await page.fill('#password', process.env.SITE_PASSWORD)
await page.click('button[type=submit]')
```

- 登录要用脚本，不要用 Agent 通过 MCP 调用的浏览器工具。那类工具输入的是模型写出的文字，密码会因此进入对话。
- TOTP 验证码（`-env SITE_CODE="Shop admin:totp"`）取自脚本启动的时刻，脚本要在半分钟内填好。
- 页面上看得到密码时不要截图，图片里的密钥不会被去掉。

## 系统凭据 {#links}

Beacon 登录你的数据库、集群、邮件服务器和通知服务时，要用到各自的账号密码或令牌。把它们关联到密码库条目后，只需在条目里修改一次，新的值会自动同步到所有使用它的地方。

| 用于 | 条目 |
| --- | --- |
| 数据库、Telnet 设备的登录信息 | 登录信息 |
| Kubernetes 集群的令牌 | API 凭据 |
| 集群的客户端证书和私钥 | 用两个隐藏字段分别保存证书和私钥的条目 |
| 通知渠道的密钥，例如令牌、Webhook 地址 | API 凭据；密码也可以用登录信息 |
| 系统设置里的密钥，例如邮件服务器的密码；自愈规则的密钥 | API 凭据；密码也可以用登录信息 |

- 在填写登录信息或令牌的窗口里点**使用密码库条目**。需要对条目有**查看**权限，并且有权修改使用它的对象，Agent 也是如此。
- 条目要在集合里，并且没有勾选**每次都要求输入密码**。
- 使用的地方各自保存一份加密的副本，密码库无法打开时，告警仍然可以发出。
- 密码、API 凭据的密钥和隐藏字段，只能用在填写密钥的地方。用户名这类会显示出来的内容，只能取自条目里的可见字段。
- 密钥本身是地址时（例如 Webhook 地址、Bark 地址），协议、主机和端口不变，新的值才会同步。要换到另一台服务器，由有权修改使用它的对象的人重新选择条目。
- 在使用的地方填写其他值，或者修改它的地址，关联随之解除。对条目有**编辑**权限时，也可以在条目页面的**使用位置**里点**解除关联**。现有的值继续使用。
- 正在使用的条目，解除关联后才能移到回收站。
- 能看到使用它的对象、但无权查看条目的人，只会看到密钥来自密码库条目，以及是否已更新。
- 使用[主备](deployment.md#standby)时密码库不能打开，登录信息和令牌需要手动填写。

**密码库 › 系统凭据**列出你有权修改的全部登录信息、令牌和密钥：是否来自条目，由谁在什么时间设置。列表不显示具体的值。

新的值没有送达时，原来的值继续使用，页面上标记**未更新**并写明原因：

| 原因 | 处理 |
| --- | --- |
| 建立关联的账号或凭据已失效，或者无权查看条目、无权修改使用它的对象 | 由有这两项权限的人重新选择条目 |
| 地址与关联时不同 | 确认地址后重新选择条目 |
| 条目中的地址已更换 | 确认密钥要发往新地址后，重新选择条目 |
| 条目设置了每次都要求输入密码，没有对应的字段，或者把会显示出来的字段改成了隐藏 | 改正条目，一分钟内会自动送达 |
| 新值未被接受 | 改正条目里的值 |
| 暂时无法连接 | 无需处理，Beacon 一分钟后重试，之后逐渐延长间隔 |
| 需要重新关联 | 由能查看条目的人查看具体原因 |

使用 API 时，用 `vault_item` 填写条目的 ID，代替密钥。不使用默认字段时，在 `vault_fields` 里指定条目的字段。[通知渠道](channels.md#common)和[系统设置](config.md#vault-secrets)可以有多个密钥，在 `vault_secrets` 里按密钥分别填写。

同时在 `destination` 里填写密钥发往的地址，以 `GET` 查询该对象或系统凭据列表时看到的为准。这时地址已经不同的话，不会建立关联，并返回 `vault.place_moved`。在同一个请求里新建的对象无需填写。

```bash
curl -X PUT https://beacon.example.com/api/v1/databases/orders/accounts/app/login \
  -H "Authorization: Bearer $BEACON_TOKEN" -H "Content-Type: application/json" \
  -d '{"vault_item": "ITEM_ID", "destination": "db.example.com:5432"}'
```

| 请求 | 作用 |
| --- | --- |
| `GET /api/v1/vault/credentials` | 列出系统凭据，每一项有 `kind`、`place`、`destination` 和 `version` |
| `GET /api/v1/vault/links` | 列出关联，可以按 `item`、`kind` 或 `place` 筛选 |
| `POST /api/v1/vault/links` | 把列表里的一项关联到条目，填写 `item_id`、`kind`、`place` 和 `destination`，还可以填写 `if_version` |
| `DELETE /api/v1/vault/links/{id}` | 解除关联，需要有权编辑条目，或者有权修改使用它的对象 |

## 限制 {#limits}

| 项目 | 限制 |
| --- | --- |
| 保留的旧密码 | 每个条目 5 个 |
| 回收站 | 30 天，之后永久删除 |
| 单个附件 | 100 MiB，用 `credentials.attachment_max_mib` 最多改为 4096 |
| 一个条目的附件 | 100 个 |
| 一个密码库的附件总量 | 不限，用 `credentials.attachment_vault_max_mib` 限制 |
| 一个登录信息的通行密钥 | 20 个 |
| 文件夹 | 500 个，最多嵌套 10 层 |
| Send | 最长 31 天，同时最多 200 个；文件 100 MiB，用 `credentials.send_file_max_mib` 最多改为 4096 |
| 导入文件 | 16 MiB，zip 为 12 MiB |
| 生成的密码 | 5 到 128 个字符 |
| 生成的密码短语 | 3 到 20 个单词 |
| 生成历史 | 最近 20 个，只在当前浏览器标签页里 |
| 查看或复制密钥 | 每个成员或 Agent 十分钟 60 次 |
| 在请求、命令和文件里使用密钥 | 每个成员或 Agent 每分钟 120 次 |
| 请求的响应里含有密钥 | 出现一次，条目就对无权查看它的人锁定 |
| 密钥最短长度 | 无权查看的人用在请求里 8 个字符，用在命令和文件里 4 个字符 |
| 密钥最低强度 | 无权查看的人用在请求里，评分（0 到 4）至少为 3，约需猜测 2^45 次 |
| 一条命令或一个文件里的密钥 | 20 项 |
| 关联条目 | 每个成员或 Agent 十分钟 60 次 |
| 一个条目的关联 | 50 处 |
| 打开 Send | 每个来源地址每分钟 60 次；每个 Send 十分钟内最多输错 10 次密码 |

## 密码确认 {#password}

| 操作 | 要求 |
| --- | --- |
| 导出、接管密码库 | 每次 |
| 查看或复制勾选了**每次都要求输入密码**的条目，取消这个选项 | 每次 |
| 给 Agent 授权，创建或使用通行密钥，指定紧急联系人，申请或批准紧急访问 | 15 分钟内没有登录过、也没有输入过密码时 |
| 用扩展复制或填写密码和验证码 | 15 分钟内没有登录过、也没有输入过密码时 |

输错五次后，15 分钟内不能再试。Agent 使用自己的令牌或 OAuth 登录，不需要输入密码。

## 地址匹配 {#matching}

登录信息里有一个网站与当前页面匹配，扩展就会列出这个条目。

| 匹配方式 | API 中的值 | 匹配条件 |
| --- | --- | --- |
| **基础域名**（默认） | `domain` | 基础域名相同：`https://example.com` 匹配 `https://login.example.com/sign-in` |
| **主机** | `host` | 主机名和端口相同 |
| **开头相同** | `starts_with` | 页面地址以它开头 |
| **完全相同** | `exact` | 页面地址与它相同 |
| **正则表达式** | `regex` | 页面地址匹配这个表达式，不分大小写（RE2） |
| **从不匹配** | `never` | 不匹配 |

基础域名按[公共后缀列表](https://publicsuffix.org)计算：`example.co.uk` 是一个网站，`alice.github.io` 和 `bob.github.io` 是两个。IP 地址和 `localhost` 这样的名称，本身就是基础域名。

**个人设置 › 域名规则**里列的是算作同一个网站的域名，例如 `google.com` 和 `youtube.com`。每个人可以排除内置的分组，也可以添加最多 100 组，每组 2 到 50 个域名。

## 浏览器扩展 {#extension}

| 快捷键 | 作用 |
| --- | --- |
| Ctrl+Shift+Y，Mac 上是 ⌘⇧Y | 打开列表 |
| Ctrl+Shift+L，Mac 上是 ⌘⇧L | 页面只有一个登录信息时直接填写，否则打开列表 |

| 设置（默认关闭） | 作用 |
| --- | --- |
| **在登录字段中显示 Beacon 图标** | 直接在输入框里填写 |
| **页面加载时自动填写** | 不用点击就填写。条件：页面是 `https`，恰好有一个登录信息保存的就是这个主机，它没有要求每次输入密码，你在 15 分钟内输入过密码。被入侵的网站可能读到填写的内容 |
| **提示保存新的登录、更新已更改的密码** | 登录网站后询问 |
| **网站请求通行密钥时提供 Beacon** | 创建和使用[通行密钥](#passkeys) |

| 扩展 | |
| --- | --- |
| 读取 | 登录信息的名称、用户名和地址；复制或填写时读取那一个密码或验证码。不读取备注、其他类型和已归档的条目 |
| 写入 | 只在你点按钮时：个人密码库里的登录信息、新密码、二维码里的 TOTP 密钥、通行密钥 |
| 发给 Beacon | 使用扩展时所在页面的地址。开启自动填写后，还有每个出现密码框的 `https` 页面。开启通行密钥后，还有每个请求通行密钥的网站 |
| 连接有效期 | 最后一次使用后 30 天。在**个人设置 › 我的账号**断开、修改密码、在所有地方退出登录或账号停用时结束 |
| 记录 | 每次复制、填写和修改，都在条目的操作记录和操作日志里 |

在扩展的列表里点**扫描页面上的二维码**，可以读出页面上的两步验证密钥，存入登录信息。

## 通行密钥 {#passkeys}

在扩展里打开**网站请求通行密钥时提供 Beacon**。网站创建通行密钥时，在弹出的窗口里点**保存到 Beacon**。网站要求使用时，选择通行密钥，点**登录**。

| | |
| --- | --- |
| 使用范围 | 任何连接到你的 Beacon 的浏览器 |
| 页面 | `https`，`localhost` 上可以是 `http`。依赖方是页面的主机，或它上级的可注册域名 |
| 密钥 | ES256，由 Beacon 生成。私钥只会出现在设密码的导出文件里 |
| 证明 | `none`，AAGUID 为 `6d094b3d-4673-465d-8f5a-7ca3d2f4a387` |
| 权限 | 有**查看**就能使用，创建和删除需要**编辑** |
| 删除 | 在打开的条目里删除。网站上的那一个也要去删掉 |

## 紧急访问 {#emergency-access}

在**个人设置 › 紧急访问**点**添加紧急联系人**，选择成员、访问权限和 1 到 90 天的等待期。对方在自己的**紧急访问**页面里接受。此后对方申请访问时，你会立即收到通知，可以批准或拒绝。等待期满仍未答复，对方自动获得访问权限。

| 访问权限 | 联系人可以 |
| --- | --- |
| **可查看**（`view`） | 读取你的全部个人条目 |
| **可接管**（`takeover`） | 还能把这些条目全部移到自己的密码库或一个集合，之后它们不再属于你 |

最多 20 个联系人。紧急访问不包括集合里的条目。你可以随时撤销访问，已经完成的接管不能撤回。

## 安全报告 {#reports}

**密码库 › 安全报告**检查你能看到密钥的条目。

| 报告 | 找出 | 需要 |
| --- | --- | --- |
| 弱密码 | 容易猜到的密码 | |
| 重复使用的密码 | 多个条目共用的密码 | |
| 不安全的网站 | 以 `http://` 开头的地址 | |
| 陈旧的密码 | 一年没有更换，天数可以改 | |
| 已泄露的密码 | 出现在已知泄露中的密码。每个密码 SHA-1 的前五位会发给 Have I Been Pwned | `credentials.exposed_password_check` |
| 未启用的两步验证 | 网站支持两步验证，但 Beacon 里没有 TOTP 密钥 | `credentials.two_factor_directory_check` |
| 数据泄露 | 一个邮箱地址或用户名出现过的泄露，和你在那些网站的登录信息 | `secrets.hibp_api_key` |

需要的设置由所有者在**密码库 › 设置**里填写。

## 导入格式 {#import-formats}

所有格式都会导入用户名、密码、地址和备注。zip 无需解压。

| 来源 | 文件 | 格式 | 还会导入 |
| --- | --- | --- | --- |
| Bitwarden | JSON，未加密或设了密码，或带附件的 zip | `bitwarden_json` | 所有类型的条目、文件夹、收藏、TOTP、通行密钥（ES256）、附件 |
| Bitwarden | CSV | `bitwarden_csv` | 文件夹、收藏、TOTP、自定义字段 |
| Chrome、Edge、Brave、Opera、Vivaldi、Arc | CSV | `chrome_csv` | |
| Firefox | CSV | `firefox_csv` | |
| Apple 密码、Safari | CSV | `apple_csv` | TOTP |
| 1Password 8 | 1PUX | `1password_1pux` | 支付卡、身份、SSH 密钥、TOTP、密码历史、其他字段、收藏，第一个标签作为文件夹。导入到集合时，每个密码库成为它下面的一个集合。不导入文档 |
| 1Password 7 | 1PIF | `1password_1pif` | 同 1PUX |
| 1Password | CSV | `1password_csv` | TOTP、收藏，第一个标签作为文件夹 |
| KeePass 2 | XML | `keepass_xml` | 群组作为文件夹、TOTP、其他字段 |
| KeePass 1.x | XML | `keepass1_xml` | 群组作为文件夹，到期时间作为字段 |
| KeePassXC、KeePassX | CSV | `keepassxc_csv` | 群组作为文件夹、TOTP |
| LastPass | CSV | `lastpass_csv` | 支付卡、地址、文件夹、收藏、TOTP |
| Dashlane | CSV，整个 zip 或其中一个文件 | `dashlane_csv` | 支付卡、银行账户、身份、TOTP，类别作为文件夹 |
| Proton Pass | 未加密的 JSON，或 zip | `protonpass_json` | 支付卡、身份、SSH 密钥、其他字段，每个密码库作为文件夹，置顶的作为收藏。不导入别名 |
| Proton Pass | CSV | `protonpass_csv` | 支付卡、身份，每个密码库作为文件夹。不导入别名 |
| NordPass | CSV | `nordpass_csv` | 支付卡、身份、文件夹、自定义字段 |
| Keeper | CSV，没有表头 | `keeper_csv` | 文件夹、TOTP、自定义字段 |
| Enpass | JSON | `enpass_json` | 支付卡、嵌套文件夹、收藏、TOTP、其他字段 |
| RoboForm | CSV | `roboform_csv` | 文件夹、TOTP、其他字段 |
| Zoho Vault | CSV | `zohovault_csv` | 文件夹、收藏、TOTP、其他字段 |
| Passbolt | CSV（LastPass） | `passbolt_csv` | 同 LastPass |
| SafeInCloud | XML | `safeincloud_xml` | 支付卡、TOTP、其他字段，第一个标签作为文件夹，加星的作为收藏 |
| Sticky Password | XML | `stickypassword_xml` | 分组作为文件夹 |
| Password Depot 17 | 未加密的 XML | `passworddepot_xml` | 支付卡、身份，其他类型作为登录信息或笔记，分组作为文件夹，收藏 |
| Password Safe | XML | `pwsafe_xml` | 分组作为文件夹 |
| mSecure | CSV，没有表头 | `msecure_csv` | 支付卡，其他类型作为笔记，文件夹 |
| Avira Password Manager | CSV | `avira_csv` | 第二用户名 |
| True Key | CSV | `truekey_csv` | 支付卡，其他类型作为笔记，收藏 |
| Myki | CSV，任意一个文件 | `myki_csv` | 支付卡、身份、TOTP |
| Buttercup | CSV | `buttercup_csv` | 分组作为文件夹、TOTP、其他字段 |
| Padlock | CSV | `padlock_csv` | 第一个标签作为文件夹，其他列作为字段 |
| Codebook | CSV | `codebook_csv` | 类别作为文件夹、收藏、TOTP、其他字段 |
| LogMeOnce | CSV | `logmeonce_csv` | 分组作为文件夹 |
| Delinea Secret Server | CSV | `delinea_csv` | 文件夹、其他字段。没有地址的成为笔记 |
| Netwrix Password Secure | 以分号分隔的 CSV | `netwrix_csv` | 组织单元作为文件夹、TOTP，其他列作为字段 |
| Psono | 未加密的 JSON | `psono_json` | 书签、TOTP，环境变量和 GPG 密钥作为笔记，嵌套文件夹 |
| Password Boss | 未加密的 JSON | `passwordboss_json` | 支付卡、文件夹、TOTP、自定义字段 |
| Passman | JSON | `passman_json` | 第一个标签作为文件夹、TOTP、自定义字段。不导入文件 |
| 卡巴斯基密码管理器 | TXT | `kaspersky_txt` | |

- 原密码管理器回收站里的条目不导入。
- Beacon 里没有对应字段的内容会存为自定义字段，从名称看是密钥的设为隐藏。
- 没有用户名、密码、地址和 TOTP 的登录信息成为安全笔记。
- Beacon 读不出的 TOTP 成为名为 `TOTP` 的隐藏字段。

## 导出格式 {#export}

| 格式 | 包含 | 加密 |
| --- | --- | --- |
| 设密码的 JSON | 所有类型的条目，含通行密钥 | 是 |
| 未加密的 JSON | 所有类型的条目，不含通行密钥 | 否 |
| CSV | 登录信息和安全笔记 | 否 |

CSV 的列是 `folder,favorite,type,name,notes,fields,reprompt,login_uri,login_username,login_password,login_totp`。导出集合时，`folder,favorite` 换成 `collections`。三种格式都不含附件。

### 设密码的文件 {#protected-file}

使用 Bitwarden 的格式：

```json
{
  "encrypted": true,
  "passwordProtected": true,
  "salt": "<16 random bytes, base64>",
  "kdfType": 0,
  "kdfIterations": 600000,
  "encKeyValidation_DO_NOT_EDIT": "2.<iv>|<ciphertext>|<mac>",
  "data": "2.<iv>|<ciphertext>|<mac>"
}
```

| 部分 | 方法 |
| --- | --- |
| 密钥 | 用 PBKDF2-SHA256 从密码和盐（base64 文本的字节）得出，再用 HKDF-Expand-SHA256 得到 32 字节的加密密钥（info 为 `enc`）和 32 字节的 MAC 密钥（info 为 `mac`） |
| 加密的字符串 | AES-256-CBC，PKCS#7 填充，对 IV 和密文计算 HMAC-SHA256，全部是 base64 |
| `data` | 未加密的 JSON 导出 |
| API 凭据 | 成为登录信息，端点作为地址，密钥作为密码，并附带一个 Beacon 能读回的 `beacon` 对象 |

## 用 API 创建 Send {#send-api}

1. 生成随机的 32 字节密钥和 12 字节 IV，用 AES-256-GCM 加密 JSON `{"text": "…"}`。
2. 调用 `POST /api/v1/vault/sends`，带上 `ciphertext`、`iv`（base64url，不带填充）和设置。链接是 `/send/{id}#{key}`，其中密钥为 base64url。

发送文件时，改为加密 `{"file": {"name": "…", "type": "…", "size": …}}`，并用同一把密钥和另一个 IV 加密文件。请求里带上 `"type": "file"` 和 `file_size`，再用 `PUT /api/v1/vault/sends/{id}/file` 上传文件的 IV 和密文。

全部接口见 [REST API](api.md#vault)，Agent 的工具见 [MCP](mcp.md#vault)，`beacon vault` 见[命令行](cli.md)。
