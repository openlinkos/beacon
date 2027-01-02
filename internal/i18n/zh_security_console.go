package i18n

// zhSecurityConsole holds the Chinese of the console's security events: the list, an event's fields and the
// exceptions of the detections. The detections' names are the trade's (Aliyun, Tencent, Elkeid, Wazuh).
var zhSecurityConsole = map[string]string{
	"Security events":                        "安全事件",
	"Event":                                  "事件",
	"No events in this time":                 "这段时间没有事件",
	"{count} events over the limit not kept": "{count} 条事件超出限额未保存",
	"{count} events sent twice":              "{count} 条事件重复上报",

	// the kinds of event
	"Machine login":  "登录",
	"Process start":  "进程启动",
	"Listening port": "监听端口",
	"File change":    "文件变更",

	// the detections
	"Unexpected login":           "异常登录",
	"Brute force":                "暴力破解",
	"Abnormal process behaviour": "进程异常行为",
	"Listening port change":      "监听端口变化",
	"File integrity monitoring":  "文件完整性监控",

	// an event in one line
	"{user} signed in from {source}":             "{user} 从 {source} 登录成功",
	"{user} failed to sign in from {source}":     "{user} 从 {source} 登录失败",
	"{user} signed in through {service}":         "{user} 通过 {service} 登录成功",
	"{user} failed to sign in through {service}": "{user} 通过 {service} 登录失败",
	"{user} started {exe}":                       "{user} 启动 {exe}",
	"{process} began to listen on {port}":        "{process} 开始监听 {port}",
	"{process} stopped listening on {port}":      "{process} 停止监听 {port}",
	"{process} was listening on {port}":          "{process} 已在监听 {port}",
	"{path} created":                             "{path} 被创建",
	"{path} modified":                            "{path} 被修改",
	"{path} deleted":                             "{path} 被删除",

	// an event's fields
	"Received":                             "接收时间",
	"Accepted":                             "成功",
	"Executable":                           "可执行文件",
	"Deleted from the disk":                "已从磁盘删除",
	"Process name":                         "进程名",
	"Parent process":                       "父进程",
	"Process":                              "进程",
	"Port opened":                          "开始监听",
	"Port closed":                          "停止监听",
	"Listening when the collector started": "采集器启动时已在监听",
	"Creation":                             "创建",
	"Modification":                         "修改",
	"Deletion":                             "删除",
	"File owner":                           "属主",
	"Event ID":                             "事件 ID",

	// the exceptions
	"Exceptions":        "例外",
	"Edit exceptions":   "设置例外",
	"Detections":        "检测项",
	"Trusted sources":   "可信来源",
	"Ignored processes": "忽略的进程",
	"Allowed ports":     "允许的端口",
	"Add source":        "添加来源",
	"Add process":       "添加进程",
	"Add port":          "添加端口",
	"Exceptions saved":  "例外已保存",
	"An address or a CIDR range, such as 198.51.100.0/24":                            "IP 地址或 CIDR 网段，例如 198.51.100.0/24",
	"A process name, or an executable’s path, where * stands for any part of a name": "进程名或可执行文件路径，路径中 * 匹配任意一段名称",
	"tcp/8080, udp/53, tcp/8000-8100, or 8080 for both protocols":                    "tcp/8080、udp/53、tcp/8000-8100，只写 8080 表示两种协议",

	// one event's exception
	"Trust source":                          "加入可信来源",
	"Ignore process":                        "加入忽略的进程",
	"Allow port":                            "加入允许的端口",
	"Add exception":                         "添加例外",
	"Exception added":                       "例外已添加",
	"Already an exception":                  "已在例外中",
	"Add {value} to the trusted sources?":   "将 {value} 加入可信来源？",
	"Add {value} to the ignored processes?": "将 {value} 加入忽略的进程？",
	"Allow {value} on {machine}?":           "允许 {machine} 监听 {value}？",
	"Logins from it raise no alert.":        "来自该地址的登录不再告警。",
	"Its starts raise no alert.":            "该进程启动不再告警。",
	"Its opening raises no alert.":          "该端口开始监听不再告警。",
}
