package i18n

// zhCollectors holds the Chinese for the machines' collectors: their installation, the collection
// configuration and the alert of a machine that stopped reporting.
var zhCollectors = map[string]string{ //nolint:gosec // G101: translations, one of which mentions a password; no credential here
	// chat echoes
	"%s installed the collector on %d of %d machines":             "%s 安装采集器：%d/%d 台机器成功",
	"%s removed the collector from %d of %d machines":             "%s 卸载采集器：%d/%d 台机器成功",
	"%s changed the default collection configuration":             "%s 修改了默认采集配置",
	"%s reset the default collection configuration":               "%s 恢复了默认采集配置",
	"%s changed the collection configuration of machine group %s": "%s 修改了机器分组 %s 的采集配置",
	"%s removed the collection configuration of machine group %s": "%s 删除了机器分组 %s 的采集配置",
	"%s changed the collection configuration of machine %s":       "%s 修改了机器 %s 的采集配置",
	"%s removed the collection configuration of machine %s":       "%s 删除了机器 %s 的采集配置",

	// the operation log
	"Collector installation started":   "已开始安装采集器",
	"Collector removal started":        "已开始卸载采集器",
	"Collector installed":              "采集器已安装",
	"Collector removed":                "采集器已卸载",
	"Collection configuration changed": "采集配置已修改",
	"Collection configuration removed": "采集配置已删除",

	// why an installation is refused
	"Set the public address in Platform › Settings first.":          "请先在“平台 › 设置”填写公开地址。",
	"The account is not root and has no sudo without a password.":   "这个账号不是 root，也不能免密执行 sudo。",
	"A collector needs Linux on x86_64 or aarch64 with systemd.":    "采集器需要 x86_64 或 aarch64 的 Linux，并使用 systemd。",
	"This machine runs a probe location already.":                   "这台机器已是拨测节点。",
	"Its collector is being installed or removed now.":              "采集器正在安装或卸载。",
	"The collector could not be downloaded or verified.":            "采集器下载或校验失败。",
	"The machine did not finish. Open the run to see what it said.": "机器上没有完成，请打开这次执行查看输出。",

	// MachineDown
	"Machine {machine} stopped reporting":                         "机器 {machine} 失联",
	"Check the machine, its collector and its network to Beacon.": "请检查这台机器、采集器和它到 Beacon 的网络。",
}
