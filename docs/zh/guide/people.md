---
sourceHash: sha256-76e86e05
---

# 邀请你的团队

读完这一页，团队里的每个人都用自己的账号和角色登录 Beacon。每个人的 Agent 以本人的名义行事，永远不会超出本人的角色允许的范围。

一切都以人为名。审计日志、告警群和机器上的会话这样记：

- Alice 在控制台上做的事，记作 `alice`；
- Alice 的 Agent 做的事，记作 `alice / claude-code`。

成员只能用 Beacon 自己的账号登录。不支持 GitHub、飞书、OIDC、LDAP 或任何其他登录方式。

你需要第一个账号，即你在[装在服务器上](../self-hosting/install.md)第 4 步里建的所有者。这一页从那里继续。命令在中心上执行，参考部署里是 `docker exec beacon beacon …`。

## 角色 {#roles}

每个角色能做它上面那个角色能做的一切，再多一些：

| 角色 | 能做什么 | 在上一行之外增加 |
| --- | --- | --- |
| 查看者 | 看到一切：告警、机器、会话及回放、配置、审计日志 | `status:read`、`sessions:read` |
| 值班 | 还能处理告警；其 Agent 经 SSH 通道使用机器 | + `alerts:write`、`machines:ssh` |
| 运维 | 还能增删机器、暂停 Agent、安排维护 | + `maintenance:write`、`incidents:write`、`machines:write` |
| 所有者 | 还能改配置、邀请成员、定角色、管理所有 Agent | + `config:write`、`accounts:write` |

控制台、命令行和 API 说的是角色。scope 在角色之下，[REST API](../reference/api.md#scopes) 里有清单。

标为核心的机器是“一切”的例外。owner 能到全部机器、看到全部会话。其他角色能到、并能看到会话的，是授权规则给他的机器，以及 owner 用 `beacon user machines NAME ca-1,ca-2` 在其账号上点名的核心机器（`none` 收回）。规则 `everyone-machines` 给每个人全部非核心机器，与有授权规则之前角色给的一样；所有者可以在控制台的**授权规则**页或用 `beacon access` 收窄它（[账户、用户组与授权规则](machines.md#access-rules)）。规则见[机器访问](../reference/permissions.md#machine-access)。每个请求都会重读角色，所以改动立刻生效，对本人和对他的 Agent 都是。Beacon 始终保留至少一个启用状态的所有者，会让它一个所有者都不剩的改动将被拒绝。

## 第一个所有者 {#the-first-owner}

1. **找到初始化链接。** 还没有账号的 Beacon 在启动时把一次性初始化链接写进日志：`docker compose logs beacon | grep setup_link`（[装在服务器上](../self-hosting/install.md)第 4 步有示例）。链接过期后，趁 Beacon 还没有账号，在中心上再打印一条：

   ```bash
   docker exec beacon beacon setup
   ```

2. **打开链接。** 它打开**Set Beacon up**。选一个用户名、显示名和密码。这个账号是所有者，且你已登录。

链接只生效一次，Beacon 有了账号之后任何链接都不再有效。从那时起，成员凭邀请加入。第一个账号存在之前，登录页只收令牌，并说明去哪里找初始化链接。

## 邀请成员 {#invite-people}

1. **按每个人需要的角色发出邀请。** 在控制台的**People**页上，用**Invite someone**给出角色和一条说明这是给谁的备注。或者在中心上：

   ```bash
   docker exec beacon beacon user invite -role oncall -note "Bob, on call from Monday"
   ```

   你会看到：

   ```
   An invitation to join as oncall, until 2026-11-03 09:00:00. Send the link to that person only; it works once:
   https://status.example.com/workspace/join?code=…
   ```

2. **只把链接发给那个人。** 链接只在那时显示一次，只生效一次，有效期 24 小时。对方打开它，选好用户名和密码，就以邀请写明的角色登录了。

**或者通过邮件发送。** 所有者设置好邮件服务器之后（[邮件](#email)），**Invite someone**还可以填写对方的邮箱地址。链接就只发到那个地址，控制台里谁也看不到它。邮件写明谁发出的邀请、加入哪个 Beacon（它的名字和 `public_url`）、什么角色，以及链接有效到什么时候。链接只生效一次，有效期 24 小时，和其他邀请一样。用它加入的人就有了这个地址，且已确认，因为只有那个邮箱收到了链接。审计日志记下它发往哪里（`user_invite`）。

**People**页列出尚未使用的邀请，**Withdraw**可以撤回一条，撤回前会先确认：链接立即失效。告警群会听到有人受邀、有人加入，但永远不会听到链接本身。

在**People**页上点成员的名字，打开此人自己的页面：角色和它允许做的事、最近登录时间、谁邀请的、此人的 Agent，以及此人尚未使用的重设链接。所有者在这里编辑此人或生成重设链接。其他人只能打开自己的页面。

邀请链接和重设链接只在生成它的人仍然有权生成时才有效：仍在启用的所有者、未过期且具备相应 scope 和机器访问的令牌（[见下](#change-a-role-disable-someone)），或者命令行。停用或降级这个人、吊销这个令牌，都会撤回他们生成的链接。旧版 Beacon 生成的链接没有记录是谁生成的，已不再有效：请重新生成。

用户名：

- 是 2 到 32 个小写字母、数字、点、连字符和下划线，以字母或数字开头；
- 是成员在审计日志里的名字，所以永不更改；
- 不能是 `beacon`、`root`、`rules` 或 `unknown`，这些是保留名。

显示名只决定控制台怎么称呼这个人。

## 密码 {#passwords}

密码至少 10 个字符，不能是用户名，也不能是最常见的那批密码。所有者可以对新密码提更多要求（[密码规则](#password-rules)）。Beacon 只保存它的 argon2id 哈希，比较在常数时间内完成。

- **改自己的密码**：打开控制台侧栏底部的**我的账号**。输入当前密码和新密码。
- **忘记密码**由所有者重置：**People**页上的**Password reset link**，或在中心上执行 `beacon user reset bob`。它打印一条只显示一次、只生效一次、有效期 30 分钟的链接。对方用它设置新密码。此人有已确认的邮箱地址且设置了邮件服务器时，此人页面上的**Email a password reset link**会改为把链接发到那里，别人都看不到。

无论哪种方式设置了新密码，以下都会结束：

- 此人在控制台的其他登录；
- 此人的 Agent 的 OAuth 登录（Claude Code、Codex 等需要重新登录），连同它们在机器上打开着的一切和经这些登录添加的 SSH 密钥；
- 为第二步验证记住的浏览器（[见下](#remember-this-device)）；
- 发给此人的其他重设链接。

用重设链接设置新密码时，还会移除此人自己的 SSH 密钥、通行密钥和安全密钥，用这些 SSH 密钥打开的连接随之关闭：账号可能曾被别人掌握，别人登记的密钥会比新密码活得更久。此人之后重新添加自己的密钥。修改自己的密码不会移除密钥。

此人的 Agent 的令牌仍然有效。重设页面会列出这些令牌，勾选**Also revoke these tokens now**会在设置新密码时一并吊销；否则请到 Agent 的页面吊销。重设还会撤回此人生成的邀请链接和重设链接。

**People**页列出尚未使用的重设链接，**Withdraw**可以撤回一条。

### 密码规则 {#password-rules}

所有者在**设置 › 安全**里为新密码设定规则，就像 Bitwarden 设定主密码要求（`security.password`，[登录](../reference/config.md#signing-in)）：

- **最短长度**：从 Beacon 自己的 10 个字符起，最多 128 个字符。
- **字符种类**：小写字母、大写字母、数字、符号这四类中至少要有几类（0 到 4）。
- **最低强度**：0（不限）到 4（强），用的是密码库报告判断弱密码的同一套估算。用户名、显示名和邮箱地址算作攻击者知道的词。
- **拒绝已泄露的密码**：在已知数据泄露中出现过的密码会被拒绝。Beacon 向 Have I Been Pwned 的 range API 查询时只发送密码 SHA-1 的前五位十六进制数字，并要求填充，所以密码和它的哈希都不会离开 Beacon。默认关闭，只有所有者打开时才生效。连不上这个 API 时，新密码会被拒绝，而不是不经检查就放行：请一分钟后再试。

规则在每次设置密码时生效：用邀请链接或初始设置链接加入、在**我的账号**里修改自己的密码，以及用重设链接设置新密码。所有者没有办法直接设置别人的密码：所有者生成重设链接，对方在那里设置的新密码要符合规则。加入页、重设页和**我的账号**都会显示当前的规则；被拒绝时会说明违反了哪一条（`password.too_short`、`password.too_few_kinds`、`password.too_guessable`、`password.breached`）。

已经设置的密码不会被强制修改。成员用密码登录时，Beacon 按当前的规则判断这个密码，只记下它是否符合。不符合的，**我的账号**上会出现一条提示，请此人修改，直到改了密码或所有者改了规则为止。关于密码的其他信息一概不保存。

## 两步验证 {#two-factor-sign-in}

成员输入密码之后，还可以用第二步验证登录：身份验证器应用中的验证码、通行密钥或安全密钥（[见下](#passkeys)），或者发到邮箱的验证码（[见下](#email-codes)）。任何能读 `otpauth://` 二维码的应用都行：1Password、Google Authenticator、Microsoft Authenticator 等。在**我的账号**的**两步验证**一节，输入密码，扫描页面上的二维码，再输入应用随后显示的六位数字。页面会给你十个**恢复码**：请保存在安全的地方。丢了应用时，每个恢复码可以登录一次，它们不会再显示。

此后登录页在密码之后还会要验证码。每个验证码只能用一次。输错验证码与输错密码计入同样的限制。关闭应用或生成新的恢复码，需要密码和验证码。

所有者可以在**设置**的**安全**一节要求每个人都有第二步验证（`security.require_two_factor`）。还没有的人下次登录时先设置好身份验证器应用，才能进入控制台。应用、密钥和邮箱验证码各自都满足这一要求。此后谁也不能移除自己最后一种第二步验证：只有还剩另一种时，才能关闭应用、移除最后一把密钥或关闭邮箱验证码。已经打开的会话持续到各自结束。

丢了应用和恢复码、丢了密钥，或者邮箱验证码发不到的人，请所有者在**成员**页上此人的页面里使用**重置两步验证**（`DELETE /api/v1/users/{name}/two-factor`），或在中心上：

```bash
docker exec beacon beacon user two-factor-reset bob
```

重置会移除应用、通行密钥和安全密钥、邮箱验证码，以及记住的设备。此后他只用密码登录；所有者要求两步验证时，他会重新设置。仅凭重设密码链接永远绕不过第二步。

做显示密钥、导出、添加通行密钥这类敏感操作之前，如果你登录已超过十分钟（`security.recent_sign_in`），控制台会要你再输入一次密码；有身份验证器应用或邮箱验证码时还要验证码：应用中的验证码、恢复码，或控制台为此发到你邮箱的验证码。这里不会要求密钥。

### 通行密钥和安全密钥 {#passkeys}

通行密钥可以单独完成登录：它保存在你的电脑、手机或密码管理器里，会要你的指纹、面容或 PIN。安全密钥（例如 YubiKey）是输入密码之后的第二步。两者都是 WebAuthn 凭据，Beacon 只保存它们的公钥。

在**我的账号**的**通行密钥和安全密钥**一节：

- **添加通行密钥**请浏览器创建一个会验证你的通行密钥；**添加安全密钥**接受任何密钥，用作第二步。给它起一个你认得出的名字。添加需要十分钟内登录过，否则页面会要你再输入一次密码。
- 列表显示每把密钥，以及添加时间和最后使用时间。**移除**可以去掉其中一把，同样需要近期登录。

在登录页上，**用通行密钥登录**让你选一把自己的通行密钥，不用输入用户名和密码。验证了你的通行密钥算作两步都已完成。有密钥的账号输入密码之后，第二步会出现**使用通行密钥或安全密钥**；账号同时有身份验证器应用时，旁边仍可输入验证码。一个人可以只有应用、只有密钥，或两者都有。每一种都是第二步验证，所以任何一种都满足所有者的要求。

密钥只在 Beacon 的 `public_url` 上可用：依赖方 ID 是它的主机名，页面必须在这个 URL 的来源上。IP 地址不能作依赖方 ID。请在成员添加密钥之前设好 `public_url`，此后不要改它的主机名：为一个主机名创建的密钥，到另一个主机名上就用不了。只有密钥、又用不了它们的人，请所有者按上面的方法重置。在密钥之外再设置身份验证器应用会得到恢复码；多一把密钥也一样。

每把密钥的应答都由 Beacon 自己检查。不验证证明（attestation）：Beacon 接受任何品牌的验证器（[安全模型](../self-hosting/security.md#passkeys)）。

### 邮箱验证码 {#email-codes}

发到你邮箱的验证码也可以作为第二步，就像 Bitwarden 的邮箱两步登录。它需要一个已确认的地址（[你的地址](#your-address)），以及所有者设置的邮件服务器（[邮件](#email)）。

在**我的账号**的**邮箱验证码**一节点**开启**：十分钟内登录过的前提下，Beacon 往你的地址发一个验证码，你在那里输入它。所以只有能收到信的邮箱才能开启。关闭同样需要近期登录，并会忘记你记住的设备。开启和关闭都记入审计日志（`two_factor_email_enable`、`two_factor_email_disable`），同步到告警群，并通知你的地址。

登录时，输入密码后选择**用邮件发送验证码**：

- 验证码有六位数字，十分钟内有效，只能用一次。只有最新发出的那个有效。
- 一次登录最多发五个验证码，两次之间至少隔 30 秒；同一个账号十分钟内最多收到十个。
- 邮件写明验证码、用途、到期时间，以及请求它的地址和浏览器。邮件里从不会有能让你直接登录的链接。
- Beacon 只保存验证码的 SHA-256，并绑定到这次登录和它所发往的地址：另一次登录的验证码不能用。
- 输错验证码和输错身份验证器验证码一样计入限制。登录日志把这种方式记为 `email_code`。

邮箱验证码和应用、密钥一样是第二步验证，几种可以随意搭配。**记住此设备**对它同样有效；敏感操作前再次输入密码时，也可以用控制台为此发到邮箱的验证码。

邮箱验证码开启期间，地址可以更换，但不能删除：确认新地址之后，验证码就发到新地址。要删除地址，请先关闭邮箱验证码。

没有邮件服务器，或者没有已确认的地址时，Beacon 不发验证码，所以邮箱验证码既不能开启，登录时也不会提供。所有者之后移除了邮件服务器时，同时有应用或密钥的人用它们登录。只有邮箱验证码这一种第二步验证的人，登录时会被拒绝，并看到说明原因的提示（`two_factor.email_unavailable`），处理方式和丢了身份验证器一样：所有者重置他的两步验证，他再用密码登录并重新设置。为他记住的浏览器仍然可以登录。只凭密码永远不行。

### 记住此设备 {#remember-this-device}

第二步提供**记住此设备 30 天**。勾选后，这个浏览器 30 天内跳过第二步，但每次仍要输入密码。不要在共用的电脑上勾选。Beacon 把一个随机令牌放进 `HttpOnly`、`Secure`、`SameSite=Lax` 的 cookie，只保存它的 SHA-256，并绑定到你的账号。

**我的账号**的**记住的设备**一节列出它们：浏览器、地址、记住时间和最后使用时间。**忘记**结束其中一个；**全部忘记**结束所有的，包括当前浏览器。修改或重设密码、关闭身份验证器应用或邮箱验证码、所有者重置你的两步验证，以及在没有其他第二步验证时移除最后一把密钥，也会让它们全部失效。

## 会话与登录日志 {#sessions-and-the-sign-in-log}

**我的账号**在 SSH 密钥下面列出你的控制台会话，当前会话在前，其余按最新排列，每页十个：浏览器和设备、地址、登录方式，以及各自最后使用的时间。**退出**结束其中一个；**在其他所有地方退出**结束除当前之外的全部会话。设置新密码也会结束其他会话。所有者可以在**成员**页上某人的页面里让此人在所有地方退出登录。一次登录有效 12 小时（`security.session_lifetime`）。

**登录日志**页记录每一次登录尝试，包括控制台、为 MCP 客户端授权，以及 SSH 通道，无论成功与否，附时间、用户名、地址、浏览器和方式。所有者看到所有人的，其他人只看到自己的。保留时间与审计日志相同。

控制台登录的方式是：只用密码 `password`；`totp` 或 `recovery_code`（密码，再加验证码）；`security_key`（密码，再加通行密钥或安全密钥）；`email_code`（密码，再加发到邮箱的验证码）；`remembered_device`（在记住的浏览器上输入密码）；或 `passkey`（只用通行密钥）。未通过的密钥记为 `wrong_key`，并写明原因：来源不对、签名或签名计数器不成立。

这一页和**审计日志**页上的**导出 CSV** 会下载当前筛选选中的条目，最新的在前，最多 10,000 条；符合条件的更多时，控制台会说明导出到此为止。脚本在 `GET /api/v1/sign-ins` 或 `GET /api/v1/audit` 上加 `format=csv` 拿到同样的文件，各自的权限照旧：导出的只是你能读到的内容。

## 邮件 {#email}

所有者在**设置 › 邮箱**里设置好邮件服务器之后，Beacon 就会自己发邮件：主机、端口和加密方式（STARTTLS、TLS 或不加密）、用户名和密码，以及发件地址和名字（[邮件](../reference/config.md#email)）。那里的**发送测试邮件**会立即给你自己的地址发一封；服务器没有接收时，会说明是哪一步失败。没有邮件服务器时 Beacon 什么都不发，这一页上的一切照旧。

### 你的地址 {#your-address}

每个人都可以填一个邮箱地址：自己在**我的账号**的**邮箱地址**里填写，和添加通行密钥一样需要最近登录过；或者由所有者在**People**页此人的页面上填写。新地址处于**未确认**状态。Beacon 会往那里发一个链接，24 小时内有效；此人打开链接并选择**确认地址**后，地址就确认了。这个链接不会让任何人登录。**重新发送链接**会再发一个新的，每分钟最多一次。通过发到某个地址的邀请加入时，这个地址已经确认。

Beacon 只向已确认的地址发送安全通知，这样，填错的地址或不属于此人的地址，就收不到可能被当成真通知的邮件。**People**和**我的账号**会把未确认的地址标出来。换了新地址就又变回未确认，被替换的已确认地址会收到通知。

### 安全通知 {#security-notices}

每条通知发给相关的那个人，用他的语言：控制台为他设置的语言，否则用 Beacon 的语言。

| 通知 | 何时发送 |
| --- | --- |
| 新的登录 | 从这个账号以前没有登录过的浏览器类型（同一系统上的同一种浏览器，不论版本）登录控制台或为 MCP 客户端授权，或者登录时记住了浏览器、跳过第二步验证。账号的第一次登录不算新的登录 |
| 密码已修改 | 你修改了密码，或用重设密码链接设置了新密码 |
| 两步验证已关闭 | 你关闭了身份验证器应用，或者所有者重置了你的两步验证 |
| 邮箱验证码已开启或关闭 | 在**我的账号**上 |
| 添加或移除了通行密钥或安全密钥 | 在**我的账号**上 |
| 紧急访问 | 你的紧急联系人申请访问你的密码库（发给你）；你批准了对方的申请（发给对方）；等待期已过（发给双方） |
| 邮箱地址已更改 | 发到被替换的已确认地址 |

通知写明发生了什么、什么时候、来自哪个地址和浏览器，以及如果不是你本人该怎么做。通知里没有任何密钥，也没有能让人直接登录的链接：请自己打开 Beacon。Beacon 从不通过邮件索要密码。

## 改角色、停用某个成员 {#change-a-role-disable-someone}

在**People**页上，或在中心上：

```bash
docker exec beacon beacon user role bob operator   # bob 现在是运维；其会话和 Agent 随之立刻变化
docker exec beacon beacon user disable bob         # bob 被停用
docker exec beacon beacon user enable bob          # bob 被重新启用
```

调低角色会立刻收紧此人的登录和他的 Agent。停用某人会结束其登录、停下其 Agent、关闭这些 Agent 在机器上打开着的一切。两者都会撤回此人生成的邀请链接和重设链接。控制台上没有人能停用自己。

带 `accounts:write` 的独立令牌只能邀请、重设、修改其所持 scope 覆盖该角色全部 scope 的成员，也只能授予这样的角色。它还必须能到这个角色能到的机器：

- 所有者角色能到每一台机器，含核心机器，所以只有所有者或命令行能邀请所有者、生成所有者的重设链接、修改所有者，任何令牌都不能；
- 值班和运维角色能到全部非核心机器，所以令牌只有在能访问全部机器时，才能授予这些角色，或管理有这些角色的人；
- 账号上点名了核心机器的人，只有所有者或命令行能重设或修改。

只有 `accounts:write` 的令牌谁都管不了。所有者和命令行不受此限（[角色、预设与权限](../reference/permissions.md#presets)）。

`beacon user list` 列出所有人，带角色、状态、最近登录和 Agent。后面是尚未使用的邀请。

## Agent {#agents}

Agent 是替某个人（它的所有者）行事的程序。可以是某人工作站上的 Claude Code、钩子唤醒后由 `beacon-oncall` 启动的 Agent，或一个 CI 任务。一个 Agent 有：

- 一个**名字**：2 到 40 个小写字母、数字、点、连字符和下划线，全 Beacon 唯一。审计日志记作 `所有者 / 名字`。
- 一个**预设**（见下）；
- 它能经 SSH 通道使用的**机器**：全部非核心机器（含以后接入的），或它点名的机器，永远不超过所有者能到的。两者都没有，又没有授权规则点名这个 Agent，就一台也到不了。核心机器只有点名才能到；
- 它的 **SSH 密钥**；
- 它的**凭据**：无界面 Agent 和 CI 用令牌（`lbt_…`），交互式客户端用 OAuth 登录。

控制台这样显示 Agent 的**预设**：

| 预设 | 控制台里的名字 | 请求的权限 |
| --- | --- | --- |
| `readonly` | 只读 | 查看者的 scope |
| `oncall` | 值班 | 值班成员的 scope：还能处理告警、使用机器 |
| `operator` | 操作员 | 运维成员的 scope |

一个 Agent 能做的，是**它的预设所请求**、且**其所有者角色所允许**的交集，每个请求都重新计算。降级或停用所有者，立刻收紧或停下其 Agent，用他们手里已有的令牌也一样。

- 没有任何预设给 `config:write` 或 `accounts:write`。
- 预设超出所有者角色的，在创建或修改 Agent 时会被拒绝。
- 调用者绝不会给 Agent 一个自己并不持有的 scope 或机器。只有人能给出全部机器，只有 owner 能点名核心机器；owner 给 Agent 点名的核心机器，不另给期限就 30 天后到期。
- **custom** 预设（控制台里叫**自定义**）的 Agent 自行列出 scope，仍不超过所有者的角色，也不超过调用者自己能做的。持有 `accounts:write` 的人或旧式令牌经 API 设置（`POST /api/v1/agents` 或 `PATCH /api/v1/agents/{name}` 的 `scopes`）；命令行也可以（`beacon agent add … -scopes status:read,config:write`）。控制台显示这些 scope，也能把 Agent 改成别的预设，但不编辑它们。Agent 永远不能设置，哪怕它自己持有 `accounts:write`。清单只能是人的 scope，且不能为空。Agent 实际能做的，仍是与所有者角色的交集，每个请求重新读取。

控制台的**Agents**页列出你的 Agent；所有者能看到所有人的。**新建 Agent**先问它的**接入方式**：

- **通过浏览器登录的 MCP 客户端（Claude Code、Codex）**不带令牌。在 **MCP** 页面把 Beacon 添加到客户端；在授权页上填写这个 Agent 的名字，客户端就以它登录。
- **脚本或 CI 任务**需要令牌。创建 Agent 时一并签发，有效期 30、90 或 365 天，只显示一次。

每个 Agent 的页面（点它的名字打开）：

- 显示它的预设和它现在能做什么；
- 修改其预设和机器；它点名的核心机器保持不变（用 `beacon agent machines` 修改）；
- 列出其 OAuth 登录、令牌和密钥，可吊销或删除其中任何一项；
- 可以连同全部凭据一起删除这个 Agent。

吊销令牌或登录、移除密钥、删除 Agent，都会先确认，并说明后果：比如令牌被吊销后立即失效，用它的程序会收到 401。

成员创建和管理自己的 Agent。所有者可以管理任何人的。给 Agent 新的令牌或添加密钥，只能由它的所有者、owner、命令行，或者持有该 Agent 预设所请求的全部 scope、且能到该 Agent 能到的每一台机器（含它点名的核心机器）的独立令牌来做：新凭据永远不会超出给出它的人所持有的。

## 接入 Claude Code {#connect-claude-code}

Claude Code 经浏览器、用 MCP 的 OAuth 登录。它既能用 Beacon 的工具，也能用它自己的 ssh、scp 和 rsync 使用机器：见[接入 Claude Code](../integrations/claude-code.md)。Codex 的登录方式相同：见[接入 Codex](../integrations/codex.md)。

## 一次登录能做什么 {#what-a-sign-in-may-do}

每次 OAuth 登录把你允许的东西记为它自己的上限。客户端能做的是这次登录的预设和机器允许的，再受 Agent 本身、再受你的角色约束。每次请求都重新读取。

授权页上的机器，是全部非核心机器，或只是你勾选的那些。选了**只给这些**却一台没勾，会再问一次，绝不当成全部。核心机器只对 owner 显示，单独列出、默认不勾；勾选要明确确认，这次登录最多可访问它 30 天，且不会比复用的 Agent 本身更久。复用的 Agent 若不能访问任何非核心机器，可以只允许你勾选的核心机器，或一台都不给；页面上会说明。

允许一个客户端不会改变任何已有的 Agent。所以它不会放宽另一个客户端的登录、Agent 的令牌或密钥。要让一个复用的 Agent 权限更大，先在它的页面上改好 Agent，再从客户端重新登录。

Agent 页面的**OAuth sign-ins**下列出每次登录：客户端、被允许的内容、最近使用时间。**Revoke**可以结束它。

## 无界面 Agent 与 CI {#headless-agents-and-ci}

独立运行的程序拿一个令牌，在控制台的**Agents**页（**新建 Agent**，再选**脚本或 CI 任务**）或用 `beacon agent add` 创建。令牌到期前它自己续期。`beacon-oncall` 是钩子唤醒 Agent 的参考执行器。见[无界面 Agent 与 CI](../integrations/headless.md)。

## SSH 密钥 {#ssh-keys}

SSH 通道按公钥让 Agent 登录。无界面 Agent 用手里已有的令牌、经 API 自己登记公钥；通过浏览器登录的 MCP 客户端，由它的所有者在 Agent 页面上为它登记。接口：

- `POST /api/v1/ssh-keys`，以及 `GET` 和 `DELETE`（`machines:ssh`）：调用者自己的密钥；
- `POST /api/v1/agents/{name}/ssh-keys`，以及 `GET` 和 `DELETE`：Agent 的密钥，供它的所有者或 owner 使用。

你自己的密钥在**我的账号**的**SSH 密钥**一节：在那里添加一把，就能用自己的 ssh、scp 和 rsync。Agent 的密钥在 Agent 的页面上。移除密钥前会先确认。

给每个 Agent 和每个个人账号分别登记密钥。Beacon 会拒绝已登记给其他身份的密钥指纹。按[接入 Claude Code](../integrations/claude-code.md#connect-with-your-own-ssh-scp-and-rsync)生成并登记 Agent 的密钥，再让 SSH 客户端选用它。

密钥属于谁：

- **Agent 自己登记的密钥**属于它登记时所用的凭据（`via`：`token:NAME` 或 `grant:ID`）。只在那份凭据有效期间可用。凭据被吊销或 Agent 被删除时一并消失。
- **所有者添加的密钥**留在 Agent 上。所有者在 Agent 页面上用**添加 SSH 公钥**添加，或用 `beacon agent add` 的 `-ssh-key`。

一个 Agent 至多持有 20 把密钥，一把密钥只能到达其持有者能到达的机器。密钥的每次添加和删除，告警群都会听到。

## 停下一个 Agent {#stop-an-agent}

被吊销或收窄的凭据从下一个请求起被拒绝。Agent 在机器上打开着的一切立刻关闭。能触发这件事的每一个开关，以及一次停下所有 Agent 的那一个，见[停下 Agent，暂停一切](stop.md)：

- 吊销令牌或登录；
- 删除 Agent；
- 收窄其机器或预设；
- 停用或降级其所有者。

## 审计日志里写谁 {#who-the-audit-log-names}

审计日志、告警群的回显和机器上的会话，这样记下每个动手的人或程序：

| 谁做的 | 记作 |
| --- | --- |
| 成员 | `alice` |
| 其 Agent，无论它用哪份凭据 | `alice / claude-code` |
| 遗留令牌或机器令牌 | 令牌名 |
| 中心上的命令行 | `cli:` 加连上管理套接字的操作系统用户，由 Linux 和 macOS 报告。命令自报的名字不同时，作为自称附在后面：`cli:root (claims alice)` |
| Beacon 自己 | `beacon` |

之前的记录保持原来的名字。完整的对照表在权限参考里（[角色、预设与权限](../reference/permissions.md)）。

## 从只有令牌的时代迁移 {#moving-from-tokens}

在账号功能出现之前就在运行的 Beacon 上，每个令牌照旧工作，带着自己的 scope。审计日志按名字称呼它。什么都不做也不会坏。要引入成员和 Agent：

1. **启动这个版本。** 还没有账号时，它把初始化链接写进日志，并写明找到多少个遗留令牌（`legacy_tokens`）。打开链接建好所有者账号。链接过期了，`beacon setup` 再打印一条，但只在 Beacon 还没有账号时可以。
2. **邀请成员**（**People**，或 `beacon user invite`），按各自的角色。
3. **把 Agent 用的令牌认领**为其所有者的 Agent（[见下](#claiming-a-token)），或保持原样。
4. **吊销成员用来登录控制台的那些令牌**，等他们都有了账号之后。
5. **方便时把交互式 Agent 改成 OAuth**：`claude mcp remove beacon`，再不带请求头地添加一次并登录。

### 认领令牌 {#claiming-a-token}

控制台的**令牌**页按**类型**列出全部令牌：

- **机器**：检测点、主机、心跳发送方、规则引擎、发送告警、读取指标、上报变更的令牌。控制台不创建它们；在中心上用 `beacon enroll` 和 `beacon token create` 创建，用 `beacon token revoke NAME` 吊销。页面上有说明。
- **独立令牌**：不属于任何 Agent 的令牌。旧式的只带人的 scope，不受任何角色限制，所以页面提供把它变成某人的 Agent。
- **Agent**：Agent 的令牌，能做的就是其 Agent 能做的。

所有者把旧式令牌转为 Agent：在它那一行的菜单里点**变成 Agent**，或在中心上：

```bash
docker exec beacon beacon token claim claude-code -owner alice
```

```
token claude-code is agent alice / claude-code's now (oncall, may do status:read,sessions:read,alerts:write,machines:ssh); it keeps its secret and expiry
```

令牌的密钥和有效期不变，用它的一切照常工作。它的机器和 SSH 密钥移交给 Agent。

预设取 scope 恰与令牌一致的那个，没有完全一致的就用 custom。所以认领永远不会放宽令牌能做的事。

- `-preset` 可以另选更窄的预设。要求令牌没有的 scope 的预设会被拒绝。
- `-agent` 把令牌加到此人已有的某个 Agent 上。该 Agent 当前能做的超出令牌的，会被拒绝。

机器的令牌永远不会被标为 Legacy，也永远不被认领：检测点、主机、心跳、规则引擎、变更来源、读指标的令牌都是。所有者在**令牌**页上看到它们，类型为**机器**。

## 命令行 {#the-command-line}

管理成员和 Agent 的命令：

- `beacon user list`
- `beacon user invite -role ROLE [-note TEXT]`
- `beacon user role NAME ROLE`
- `beacon user disable` 和 `beacon user enable NAME`
- `beacon user reset NAME`
- `beacon user two-factor-reset NAME`
- `beacon user machines NAME a,b|none`
- `beacon agent add NAME -owner USER [-preset P] [-scopes a,b] [-machines all|a,b] [-expires 365d] [-ssh-key KEY]`
- `beacon agent list`
- `beacon agent machines NAME all|a,b|none`
- `beacon agent remove NAME`
- `beacon token claim NAME -owner USER`

`ROLE` 是 `viewer`、`oncall`、`operator` 或 `owner`。预设是 `readonly`、`oncall`、`operator` 或 `custom`。每个子命令和参数见命令行参考：[命令行](../reference/cli.md)。

同样的操作在 REST API 的 `/api/v1/users` 和 `/api/v1/agents` 下（[REST API](../reference/api.md#people-and-ssh-keys)）。以所有者账号或独立管理令牌管理成员账号需要 `accounts:write`。Agent 凭据可以在现有 SSH 权限内管理自己的 SSH 密钥。这些都不经 MCP 提供：管理属于控制台、API 和命令行。

## 安全 {#security}

账号、令牌和 OAuth 登录是如何保管的，见[安全模型](../self-hosting/security.md)。那里讲 argon2id 与 SHA-256、一次性链接，以及 Agent 能做什么如何在每个请求上重新决定。

### OAuth 端点 {#the-oauth-endpoints}

MCP 客户端用到的 OAuth 路由列在[REST API](../reference/api.md#other-routes-on-port-17001)里：元数据文档、注册、授权页、令牌与吊销端点。

## 检查一下 {#check-it}

1. **让你邀请的人登录。** `beacon user list` 里列出这个人、其角色和最近登录。此人做的每件事在审计日志里都记作 `alice`。
2. **给他建一个 Agent，让 Agent 调 `GET /api/v1/me`。** 应答里写着 `alice / name`、它的预设和它现在能做什么。
3. **把这个人的角色降为查看者，再问一次。** Agent 用手里已有的令牌，能做的事也立刻变少。

## 下一步 {#next}

- [让 Agent 值班](on-call.md)：服务出事时这些 Agent 做什么。
- [复查 Agent 做了什么](console.md)：审计日志、会话和回放。
- [停下 Agent，暂停一切](stop.md)：各个刹车，以及每一个会关掉什么。
