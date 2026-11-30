package i18n

// zhMonitoring holds the Chinese for monitors, alerts, notifications, status pages and maintenance.
var zhMonitoring = map[string]string{ //nolint:gosec // G101: translations, some of which mention tokens; no credential here
	// Configuration echoes: the kinds of item.
	"monitor": "监控项",
	"tag":     "标签",

	// Monitor states.
	"Unknown":  "未知",
	"Degraded": "部分故障",

	// Notification channels.
	"[Firing] %s":        "【告警】%s",
	"[Resolved] %s":      "【已恢复】%s",
	"[Still firing] %s":  "【仍在告警】%s",
	"%s since %s.":       "%s，始于 %s。",
	"Resolved after %s.": "持续 %s 后恢复。",
	"Test from Beacon":   "来自 Beacon 的测试消息",
	"%s sent this test to notification channel %s.": "%s 向通知渠道 %s 发送了这条测试消息。",
	"%s saved notification channel %s (%s) via %s":  "%[1]s 经 %[4]s 保存了通知渠道 %[2]s（%[3]s）",
	"%s removed notification channel %s via %s":     "%[1]s 经 %[3]s 删除了通知渠道 %[2]s",

	// Push monitors.
	"%s issued a push token for monitor %s via %s": "%[1]s 经 %[3]s 为监控项 %[2]s 签发了推送令牌",
}
