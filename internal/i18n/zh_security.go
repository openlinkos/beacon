package i18n

// zhSecurity holds the Chinese for machines' security events and their alerts.
var zhSecurity = map[string]string{
	"Unexpected login on {machine}": "{machine} 异常登录",
	"{user} signed in from {source}. If the address is yours, add it to the trusted sources in Security events.": "{user} 从 {source} 登录。地址可信时，在「安全事件」的例外中加入可信来源。",
	"{user} signed in from {source}. If that is the gateway, add it to the trusted sources in Security events.":  "{user} 从 {source} 登录。如果是网关的地址，在「安全事件」的例外中加入可信来源。",
	"{user} signed in from {source}. If that is Beacon, enter it under Addresses machines see in SSH access.":    "{user} 从 {source} 登录。如果是 Beacon 的地址，在「堡垒机 › SSH 访问」的来源地址中填写。",
	"{user} signed in from {source} after {failures} failed logins from there. Check that it was expected.":      "{user} 从 {source} 登录，此前该地址已有 {failures} 次登录失败。请核实这次登录。",

	"Login brute force on {machine}": "{machine} 暴力破解",
	"At least 10 logins from {source} failed within 5 minutes. One that succeeds raises Unexpected login.": "来自 {source} 的登录 5 分钟内失败至少 10 次。此后如有登录成功，会触发异常登录告警。",

	"Suspicious process on {machine}": "{machine} 进程异常行为",
	"{process} started from a temporary directory as {user}. If expected, ignore the process in Security events.": "{process} 以 {user} 从临时目录启动。属于正常业务时，在「安全事件」的例外中忽略该进程。",
	"{process} runs as {user} from a deleted executable. If expected, ignore the process in Security events.":     "{process} 以 {user} 运行，可执行文件已被删除。属于正常业务时，在「安全事件」的例外中忽略该进程。",
	"{parent} started the shell {process} as {user}. If expected, ignore the process in Security events.":         "{parent} 以 {user} 启动了 Shell {process}。属于正常业务时，在「安全事件」的例外中忽略该进程。",

	"Listening port opened on {machine}":                                           "{machine} 监听端口变化",
	"{process} listens on {port}. If expected, allow the port in Security events.": "{process} 开始监听 {port}。属于正常业务时，在「安全事件」的例外中允许该端口。",

	"Watched file changed on {machine}":                            "{machine} 文件变更",
	"{path} was changed. Check who did it in the command records.": "{path} 被修改。请在命令记录中核实操作人。",
	"{path} was created. Check who did it in the command records.": "{path} 被创建。请在命令记录中核实操作人。",
	"{path} was deleted. Check who did it in the command records.": "{path} 被删除。请在命令记录中核实操作人。",
}
