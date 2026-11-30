package i18n

import "maps"

// The Chinese for the platform's part: signing in, two-factor sign-in, sessions, people, agents, tokens,
// the audit and sign-in logs and the settings. Keyed by the English format string, as zh is.

func init() { maps.Copy(zh, zhPlatform) }

var zhPlatform = map[string]string{ //nolint:gosec // G101: translations that mention keys and codes; no credential here
	// Two-factor sign-in at the console's sign-in.
	"Code":     "验证码",
	"Key":      "密钥",
	"Continue": "继续",
	"Enter the code from your authenticator app, or one of your recovery codes.":                                                 "输入身份验证器应用中的验证码，或一个恢复码。",
	"The owner requires two-factor sign-in. Add this key to an authenticator app, then enter the code it shows.":                 "所有者要求启用两步验证登录。请将此密钥添加到身份验证器应用，然后输入它显示的验证码。",
	"Keep these recovery codes somewhere safe. Each signs you in once if you lose your authenticator; they are not shown again.": "请把这些恢复码保存在安全的地方。丢失身份验证器时，每个恢复码可登录一次；它们不会再次显示。",
	"The code is wrong or has been used. Enter the current code from your authenticator app, or a recovery code.":                "验证码错误或已被使用。请输入身份验证器应用当前显示的验证码，或一个恢复码。",
	"The sign-in has expired; sign in again with your password.":                                                                 "登录已过期，请重新输入密码登录。",

	// The tool registry's areas, on the console's MCP and API pages.
	"Identity": "身份",

	// What administrators do about people's sign-ins, echoed to the chat.
	"%s reset the two-factor sign-in of %s via %s": "%[1]s 经%[3]s重置了 %[2]s 的两步验证登录",
	"%s signed %s out everywhere via %s":           "%[1]s 经%[3]s让 %[2]s 在所有设备上退出登录",
	"%s removed %s from Beacon via %s":             "%[1]s 经%[3]s将 %[2]s 从 Beacon 移除",
}
