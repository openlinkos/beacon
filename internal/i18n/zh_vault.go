package i18n

// zhVault holds the Chinese for the password vault.
var zhVault = map[string]string{ //nolint:gosec // G101: translations, no credential here
	// chat echoes of vault actions
	"%s performed %s on vault item %s via %s":              "%[1]s 经%[4]s对保险库条目 %[3]s 执行了 %[2]s",
	"%s created vault collection %s via %s":                "%[1]s 经%[3]s创建了保险库集合 %[2]s",
	"%s changed vault collection %s via %s":                "%[1]s 经%[3]s修改了保险库集合 %[2]s",
	"%s deleted vault collection %s via %s":                "%[1]s 经%[3]s删除了保险库集合 %[2]s",
	"%s let agent %s %s %s until %s via %s":                "%[1]s 经%[6]s允许 Agent %[2]s 以 %[3]s 方式使用 %[4]s，直到 %[5]s",
	"%s revoked agent %s's access to %s via %s":            "%[1]s 经%[4]s撤销了 Agent %[2]s 对 %[3]s 的访问",
	"%s imported %d items into vault collection %s via %s": "%[1]s 经%[4]s向保险库集合 %[3]s 导入了 %[2]d 个条目",

	"The vault is unavailable": "保险库不可用",

	// the agent tools, as the console's API page describes them
	"List the vault items granted to the caller, without their secrets.":                                   "列出授权给调用方的保险库条目，不含密钥。",
	"Send a granted API credential's request with its secret, which the caller never sees.":                "代为发送已授权 API 凭据的请求并附上密钥，调用方始终看不到密钥。",
	"Read a vault item's secrets and current TOTP code under a read grant, recording the reason in audit.": "凭读取授权读取保险库条目的密钥和当前 TOTP 验证码，并把原因写入审计日志。",
}
