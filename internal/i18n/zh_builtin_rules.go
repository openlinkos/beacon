package i18n

// zhBuiltinRules holds the Chinese of the built-in alert rules' summaries and descriptions
// (internal/rules/builtin.go). Each is the rule's template with the same actions; the names follow the
// trade's and Nightingale's built-in rules.
var zhBuiltinRules = map[string]string{
	// a rule without data, of any rule: its name stays as it is
	"{rule}: no data":                "{rule}：无数据",
	"{rule}: no data from {machine}": "{machine} {rule}：无数据",
	"No series of {metrics} for {duration}: the rule cannot tell whether its expression is met.":                "{metrics} 已有 {duration} 没有数据，无法判断规则的表达式是否成立。",
	"No series of {metrics} from {machine} for {duration}: the rule cannot tell whether its expression is met.": "{machine} 的 {metrics} 已有 {duration} 没有数据，无法判断规则的表达式是否成立。",

	"CPU usage is high on {{ $labels.host }}":                                             "{{ $labels.host }} CPU 使用率过高",
	`CPU usage has been above 90% for 5 minutes, and is {{ printf "%.1f" $value }}% now.`: `CPU 使用率超过 90% 已持续 5 分钟，当前 {{ printf "%.1f" $value }}%。`,

	"The load is high on {{ $labels.host }}": "{{ $labels.host }} 负载过高",
	`The 1-minute load per core has been above 2 for 10 minutes, and is {{ printf "%.2f" $value }} now.`: `每核 1 分钟负载超过 2 已持续 10 分钟，当前 {{ printf "%.2f" $value }}。`,

	"Memory is running out on {{ $labels.host }}":                                  "{{ $labels.host }} 内存不足",
	`{{ $value | humanizePercentage }} of the memory is available, less than 10%.`: `可用内存 {{ $value | humanizePercentage }}，低于 10%。`,
	"Memory is almost exhausted on {{ $labels.host }}":                             "{{ $labels.host }} 内存即将耗尽",
	`{{ $value | humanizePercentage }} of the memory is available, less than 5%.`:  `可用内存 {{ $value | humanizePercentage }}，低于 5%。`,

	"Swap is filling up on {{ $labels.host }}":                        "{{ $labels.host }} Swap 使用率过高",
	`{{ printf "%.1f" $value }}% of the swap is used, more than 80%.`: `Swap 已使用 {{ printf "%.1f" $value }}%，超过 80%。`,

	"Disk space is running out on {{ $labels.host }}: {{ $labels.mountpoint }}":                                           "{{ $labels.host }} 磁盘空间不足：{{ $labels.mountpoint }}",
	`{{ $value | humanizePercentage }} of {{ $labels.mountpoint }} ({{ $labels.device }}) is left, less than 10%.`:        `{{ $labels.mountpoint }}（{{ $labels.device }}）剩余 {{ $value | humanizePercentage }}，低于 10%。`,
	"Disk space is almost exhausted on {{ $labels.host }}: {{ $labels.mountpoint }}":                                      "{{ $labels.host }} 磁盘空间即将耗尽：{{ $labels.mountpoint }}",
	`{{ $value | humanizePercentage }} of {{ $labels.mountpoint }} ({{ $labels.device }}) is left, less than 5%.`:         `{{ $labels.mountpoint }}（{{ $labels.device }}）剩余 {{ $value | humanizePercentage }}，低于 5%。`,
	"The disk may fill within 24 hours on {{ $labels.host }}: {{ $labels.mountpoint }}":                                   "{{ $labels.host }} 磁盘预计 24 小时内写满：{{ $labels.mountpoint }}",
	`At the rate of the last 3 hours, {{ $labels.mountpoint }} ({{ $labels.device }}) has no space left within 24 hours.`: `按最近 3 小时的写入速度，{{ $labels.mountpoint }}（{{ $labels.device }}）将在 24 小时内写满。`,

	"Inodes are running out on {{ $labels.host }}: {{ $labels.mountpoint }}":                                                      "{{ $labels.host }} inode 不足：{{ $labels.mountpoint }}",
	`{{ $value | humanizePercentage }} of the inodes of {{ $labels.mountpoint }} ({{ $labels.device }}) are free, less than 10%.`: `{{ $labels.mountpoint }}（{{ $labels.device }}）空闲 inode {{ $value | humanizePercentage }}，低于 10%。`,

	"A filesystem cannot be read on {{ $labels.host }}: {{ $labels.mountpoint }}":                         "{{ $labels.host }} 文件系统读取出错：{{ $labels.mountpoint }}",
	`{{ $labels.mountpoint }} ({{ $labels.device }}) answers with an error when its statistics are read.`: `读取 {{ $labels.mountpoint }}（{{ $labels.device }}）的统计信息时返回错误。`,

	"A filesystem is read-only on {{ $labels.host }}: {{ $labels.mountpoint }}":                                               "{{ $labels.host }} 文件系统只读：{{ $labels.mountpoint }}",
	`{{ $labels.mountpoint }} ({{ $labels.device }}) is mounted read-only, as the kernel remounts a filesystem after errors.`: `{{ $labels.mountpoint }}（{{ $labels.device }}）以只读方式挂载，内核在文件系统出错后会这样重新挂载。`,

	"File descriptors are running out on {{ $labels.host }}":                                     "{{ $labels.host }} 文件描述符不足",
	`{{ printf "%.1f" $value }}% of the kernel's file descriptors are allocated, more than 90%.`: `内核文件描述符已分配 {{ printf "%.1f" $value }}%，超过 90%。`,

	"The kernel killed a process for memory on {{ $labels.host }}": "{{ $labels.host }} 发生 OOM",
	`The OOM killer ran within the last 30 minutes.`:               `最近 30 分钟内 OOM killer 终止过进程。`,

	"A disk is saturated on {{ $labels.host }}: {{ $labels.device }}":                                                 "{{ $labels.host }} 磁盘 IO 繁忙：{{ $labels.device }}",
	`{{ $labels.device }} has been busy {{ $value | humanizePercentage }} of the time, more than 80%, for 5 minutes.`: `{{ $labels.device }} 的 IO 使用率 {{ $value | humanizePercentage }}，超过 80% 已持续 5 分钟。`,

	"A network interface receives errors on {{ $labels.host }}: {{ $labels.device }}":                                  "{{ $labels.host }} 网卡入方向错包增多：{{ $labels.device }}",
	`{{ $value | humanizePercentage }} of the packets {{ $labels.device }} received in the last 2 minutes had errors.`: `最近 2 分钟 {{ $labels.device }} 收到的包有 {{ $value | humanizePercentage }} 出错。`,
	"A network interface has transmit errors on {{ $labels.host }}: {{ $labels.device }}":                              "{{ $labels.host }} 网卡出方向错包增多：{{ $labels.device }}",
	`{{ $value | humanizePercentage }} of the packets {{ $labels.device }} sent in the last 2 minutes had errors.`:     `最近 2 分钟 {{ $labels.device }} 发出的包有 {{ $value | humanizePercentage }} 出错。`,

	"The connection tracking table is filling up on {{ $labels.host }}":                     "{{ $labels.host }} conntrack 表将满",
	`{{ $value | humanizePercentage }} of the conntrack entries are in use, more than 80%.`: `conntrack 表已使用 {{ $value | humanizePercentage }}，超过 80%。`,

	"The clock is off on {{ $labels.host }}": "{{ $labels.host }} 时钟偏移",
	`The clock is {{ $value | humanizeDuration }} from its reference, more than 50 ms, and is not coming back.`: `时钟偏移 {{ $value | humanizeDuration }}，超过 50 毫秒且没有缩小。`,

	"The clock is not synchronising on {{ $labels.host }}":                                         "{{ $labels.host }} 时钟未同步",
	`The kernel reports that no time server disciplines the clock. Check that NTP or chrony runs.`: `内核报告时钟没有与时间服务器同步。请检查 NTP 或 chrony 是否运行。`,

	"{{ $labels.groupname }} is not running on {{ $labels.host }}":  "{{ $labels.host }} 进程不存在：{{ $labels.groupname }}",
	`No process of {{ $labels.groupname }} has run for 30 seconds.`: `{{ $labels.groupname }} 已有 30 秒没有进程运行。`,

	"A systemd unit failed on {{ $labels.host }}: {{ $labels.name }}": "{{ $labels.host }} systemd 服务失败：{{ $labels.name }}",
	`{{ $labels.name }} is in the failed state.`:                      `{{ $labels.name }} 处于 failed 状态。`,

	"{{ $labels.host }} restarted":                            "{{ $labels.host }} 机器重启",
	`The machine booted {{ $value | humanizeDuration }} ago.`: `机器在 {{ $value | humanizeDuration }} 前启动。`,
}
