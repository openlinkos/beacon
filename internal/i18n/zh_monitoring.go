package i18n

// zhMonitoring holds the Chinese for monitors, alerts, notifications, status pages and maintenance.
var zhMonitoring = map[string]string{ //nolint:gosec // G101: translations, some of which mention tokens; no credential here
	// Configuration echoes: the kinds of item.
	"monitor": "监控项",
	"tag":     "标签",

	// Monitor states.
	"Unknown": "未知",

	// Push monitors.
	"%s issued a push token for monitor %s via %s": "%[1]s 经 %[3]s 为监控项 %[2]s 签发了推送令牌",
}
