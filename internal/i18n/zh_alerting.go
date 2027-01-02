package i18n

// zhAlerting holds the Chinese for alert handling: silences by matchers, inhibit rules and notification rules.
var zhAlerting = map[string]string{
	// chat echoes of silences by matchers
	"%s silenced \"%s\" until ended via %s: %s":   "%[1]s 经%[3]s静默了「%[2]s」，需手动结束：%[4]s",
	"%s silenced \"%s\" from %s via %s: %s":       "%[1]s 经%[4]s设置了自 %[3]s 起对「%[2]s」的静默，需手动结束：%[5]s",
	"%s silenced \"%s\" from %s to %s via %s: %s": "%[1]s 经%[5]s设置了 %[3]s 至 %[4]s 对「%[2]s」的静默：%[6]s",

	// a silence that lasts until somebody ends it, on the card and the alert's page
	"ended by hand (%s)":         "手动结束（%s）",
	"Silenced by %s until ended": "%s 已静默，需手动结束",

	// refusals of the rules' routes
	"This inhibit rule is not there any more.":      "这条抑制规则已不存在。",
	"This notification rule is not there any more.": "这条通知规则已不存在。",
}
