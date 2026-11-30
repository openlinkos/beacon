package i18n

// zhAccess holds the Chinese for machines, SSH access, the terminal, sessions and access rules.
var zhAccess = map[string]string{
	"%s ended %s's session on %s: %s":                "%s 结束了 %s 在 %s 上的会话：%s",
	"Command rule %s refused %s's command on %s: %s": "命令规则 %s 拒绝了 %s 在 %s 上的命令：%s",
	"High-risk command (rule %s) by %s on %s: %s":    "高危命令（规则 %s）由 %s 在 %s 上执行：%s",
	"job %s: %d succeeded, %d did not: %s":           "作业 %s：%d 台成功，%d 台未成功：%s",
	"%s added access rule %s":                        "%s 添加了访问规则 %s",
	"%s changed access rule %s":                      "%s 修改了访问规则 %s",
	"%s removed access rule %s":                      "%s 删除了访问规则 %s",
	"%s added command rule %s (%s)":                  "%s 添加了命令规则 %s（%s）",
	"%s changed command rule %s (%s)":                "%s 修改了命令规则 %s（%s）",
	"%s removed command rule %s":                     "%s 删除了命令规则 %s",
	"%s added machine group %s":                      "%s 添加了机器分组 %s",
	"%s removed machine group %s":                    "%s 删除了机器分组 %s",
	"Add a machine, or change its accounts, groups, labels, note or critical flag.": "添加机器，或修改它的账号、分组、标签、备注和核心标记。",
	"Follow a job on several machines: each one's output so far; stop it.":          "跟进在多台机器上运行的作业：每台到目前为止的输出；也可以停止它。",
	"A person ended this session": "有人结束了这个会话",
	"The access rules do not give you a shell on this machine as this account": "访问规则不允许你以这个账号在这台机器上打开 shell",
}
