---
sourceHash: sha256-ea597c21
---

# 导入格式

导入方法见[密码库](../guide/vault.md#import-export)。Bitwarden、浏览器、1Password CSV 和 KeePass 2 之外的格式：

| 来源 | 文件 | 导入的内容 |
| --- | --- | --- |
| LastPass | CSV（`lastpass_csv`） | 带 TOTP 的登录信息、安全笔记，以及 LastPass 存成笔记的支付卡和地址；文件夹（`grouping`）和收藏 |
| Apple 密码和 Safari | CSV（`apple_csv`） | 带备注和 TOTP 的登录信息 |
| 1Password 8 | 1PUX，整个 zip 或其中的 `export.data`（`1password_1pux`） | 登录信息和密码，带 TOTP、密码历史和其他字段，敏感字段为隐藏字段；支付卡、笔记、身份（包括护照、驾照和社会保障号）和 SSH 密钥；第一个标签作为文件夹，以及收藏。不导入 1Password 回收站里的条目；文档留在 1Password |
| 1Password 7 | 1PIF（`1password_1pif`） | 同上，取自它的记录 |
| Dashlane | 它的 CSV 导出，整个 zip 或其中任意一个文件（`dashlane_csv`） | 带备注和 TOTP 的登录信息，类别作为文件夹，其他用户名作为字段；安全笔记；支付卡，以及作为笔记的银行账户（账号为隐藏字段）；护照、驾照和社会保障号作为身份；姓名、邮箱、电话号码和地址作为身份 |
| Proton Pass | CSV（`protonpass_csv`） | 登录信息（含每个地址的匹配方式）、笔记、支付卡和身份；每个密码库作为一个文件夹。别名留在 Proton Pass |
| Proton Pass | 未加密的 JSON：整个 zip 或其中的 `data.json`（`protonpass_json`） | 登录信息及其全部地址、笔记、支付卡、身份和 SSH 密钥，以及它们的额外字段；Wi-Fi 网络和自定义条目作为笔记；每个密码库作为一个文件夹，置顶的条目作为收藏。不导入 Proton 回收站里的条目；别名留在 Proton Pass |
| NordPass | CSV（`nordpass_csv`） | 登录信息及其全部地址、笔记、支付卡、身份、文件夹和自定义字段 |
| Keeper | CSV，没有表头（`keeper_csv`） | 登录信息，带文件夹、备注、TOTP 和自定义字段 |
| KeePassXC 和 KeePassX | CSV（`keepassxc_csv`） | 带备注和 TOTP 的登录信息；根组之下的组作为文件夹 |
| KeePass 1.x | XML（`keepass1_xml`） | 带备注的登录信息，所在组及其上级组作为文件夹，到期时间作为字段 |
| Enpass | JSON（`enpass_json`） | 登录信息、支付卡和笔记，带嵌套文件夹、收藏、TOTP 和其他字段，敏感字段为隐藏字段；不导入 Enpass 回收站里的条目 |
| RoboForm | CSV（`roboform_csv`） | 登录信息、安全笔记、文件夹、TOTP 和其他字段 |
| Zoho Vault | CSV（`zohovault_csv`） | 登录信息，用户名和密码取自密钥的各行，其余各行作为字段；备注、文件夹、收藏和 TOTP |
| Passbolt | 它的 *CSV (LastPass)* 导出（`passbolt_csv`） | 同 LastPass |
| SafeInCloud | XML（`safeincloud_xml`） | 登录信息（第一个登录名字段作为用户名，网站作为地址，一次性密码作为 TOTP，名称表明是密码的那个作为密码，其他密钥为隐藏字段）、支付卡、笔记和其他字段；第一个标签作为文件夹，加星的卡片作为收藏。不导入模板和已删除的卡片 |
| Sticky Password | XML（`stickypassword_xml`） | 登录信息，带所属账户的名称、地址和备注，条目的附注作为字段；分组作为文件夹 |
| Password Depot 17 | 未加密的 XML（`passworddepot_xml`） | 密码、远程桌面、PuTTY、TeamViewer、网银（TAN 为隐藏字段）、证书和加密文件作为登录信息；支付卡；身份；许可证、信息和文档作为笔记；自定义字段保留其类型（隐藏、日期、复选框）；分组作为文件夹，以及收藏 |
| Password Safe | XML（`pwsafe_xml`） | 带备注的登录信息，没有用户名时以邮箱作为用户名；组的各级作为文件夹 |
| mSecure | CSV，没有表头（`msecure_csv`） | 登录信息、支付卡，其他类型作为以类型命名的笔记；保留每个字段，安全字段为隐藏字段；文件夹 |
| Avira Password Manager | CSV（`avira_csv`） | 登录信息，带第二用户名 |
| True Key | CSV（`truekey_csv`） | 登录信息、支付卡、笔记，其他种类作为带字段的笔记；收藏 |
| Myki | 它的任意一个 CSV 文件（`myki_csv`） | 带 TOTP 的登录信息、双重验证码、支付卡、笔记、身份，以及作为身份的证件（护照、驾照或社会保障号） |
| Buttercup | CSV（`buttercup_csv`） | 登录信息，分组作为文件夹，`otpauth://` 属性作为 TOTP，其他属性作为字段 |
| Padlock | CSV（`padlock_csv`） | 按列名读取的登录信息，其他列作为字段；第一个标签作为文件夹 |
| Codebook | CSV（`codebook_csv`） | 带 TOTP、电话、PIN（隐藏）和其他字段的登录信息；类别作为文件夹，以及收藏 |
| LogMeOnce | CSV（`logmeonce_csv`） | 登录信息，分组作为文件夹 |
| Delinea Secret Server | CSV（`delinea_csv`） | 有 URL 的密钥作为登录信息，其他作为笔记，模板的其他字段作为字段；文件夹 |
| Netwrix Password Secure | 以分号分隔的 CSV（`netwrix_csv`） | 带 TOTP 和全部地址的登录信息，其他列作为字段；组织单元作为文件夹 |
| Psono | 未加密的 JSON（`psono_json`） | 网站和应用密码、书签和 TOTP 条目作为登录信息；笔记、环境变量和 GPG 密钥（私钥为隐藏字段）作为笔记；嵌套文件夹 |
| Password Boss | 未加密的 JSON，现在的或较早的导出（`passwordboss_json`） | 带 TOTP 的登录信息、支付卡（PIN 为隐藏字段）、笔记、自定义字段、标签和文件夹 |
| Passman（Nextcloud） | JSON（`passman_json`） | 带 TOTP 和自定义字段的登录信息，第一个标签作为文件夹。文件留在 Passman |
| 卡巴斯基密码管理器 | TXT（`kaspersky_txt`） | 网站和应用作为登录信息，以及笔记 |

可以直接使用 zip 文件：在控制台里选择、交给 `beacon vault import`，或在 API 的 `content` 中以 base64 编码发送。文件最大 16 MiB，zip 最大 12 MiB。没有对应位置的字段或列保存为自定义字段，名称表明内容敏感的设为隐藏字段。普通自定义字段的值太长或有多行时放进备注；隐藏字段的值仍保存为隐藏字段。没有用户名、密码、地址和 TOTP 的登录信息会成为安全笔记。Beacon 无法识别的 TOTP 保存为名为 `TOTP` 的隐藏字段。

## 受密码保护的文件 {#protected-file}

受密码保护的文件遵循 Bitwarden 的格式：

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

- **密钥**：用 PBKDF2-SHA256 从导出密码和盐（base64 文本本身的字节）得出，再用 HKDF-Expand-SHA256 扩展成 32 字节的加密密钥（info 为 `enc`）和 32 字节的 MAC 密钥（info 为 `mac`）。
- **每个加密字符串**：带 PKCS#7 填充的 AES-256-CBC，附有对 IV 和密文计算的 HMAC-SHA256，全部以 base64 编码。`data` 中是未加密的 JSON 导出。
- **API 凭据**：Bitwarden 没有这种类型，导出为登录信息（端点作为地址，密钥作为密码），并附带一个 Beacon 能读回的 `beacon` 对象。
- **关联字段**：Bitwarden 的字段类型 3，`linkedId` 为 100 表示用户名，101 表示密码，导入时同样读回。
