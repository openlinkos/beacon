package i18n

// zhAccess holds the Chinese for machines, SSH access, the terminal, sessions and access rules.
var zhAccess = map[string]string{
	"%s ended %s's session on %s: %s":                "%s 结束了 %s 在 %s 上的会话：%s",
	"Command rule %s refused %s's command on %s: %s": "命令规则 %s 拒绝了 %s 在 %s 上的命令：%s",
	"High-risk command (rule %s) by %s on %s: %s":    "高危命令（规则 %s）由 %s 在 %s 上执行：%s",
	"job %s: %d succeeded, %d did not: %s":           "作业 %s：%d 台成功，%d 台未成功：%s",
}
