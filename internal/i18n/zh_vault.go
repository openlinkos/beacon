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
}
