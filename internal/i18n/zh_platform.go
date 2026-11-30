package i18n

// zhPlatform holds the Chinese for accounts, groups, sign-in, agents, tokens, settings and audit, and
// for the console's shared frame and components (frontend/src/shell.tsx, frontend/src/ui).
var zhPlatform = map[string]string{
	// The console's frame and command palette.
	"Go to":                             "前往",
	"Go to…":                            "前往…",
	"Search pages, machines, monitors…": "搜索页面、机器、监控项…",
	"Searching…":                        "正在搜索…",
	"Nothing found.":                    "没有找到。",
	"Light theme":                       "浅色主题",
	"Dark theme":                        "深色主题",
	"Theme as the system":               "主题跟随系统",
	"OpenAPI description":               "OpenAPI 描述",
	"Public home":                       "公开主页",
	"Not available to you":              "无权访问",
	"There is no page at this address.": "这个地址没有页面。",
	"This page needs {scope}, which your role does not give.": "这个页面需要 {scope} 权限，你的角色没有。",

	// Shared components: tables, trees, menus, toasts, heartbeats.
	"{count} selected":                 "已选 {count} 项",
	"{from}–{to} of {total}":           "第 {from}–{to} 项，共 {total} 项",
	"Clear selection":                  "取消选择",
	"Select all on this page":          "选择本页全部",
	"Select {name}":                    "选择 {name}",
	"Selected rows":                    "已选的行",
	"Nothing here yet.":                "这里还没有内容。",
	"Nothing matches the search.":      "没有符合搜索的结果。",
	"Search {name}":                    "搜索{name}",
	"More actions":                     "更多操作",
	"Dismiss":                          "关闭提示",
	"Up":                               "正常",
	"Down":                             "故障",
	"Last {count} checks, {down} down": "最近 {count} 次检测，{down} 次故障",

	// The browser terminal.
	"SSH terminal on {machine}": "{machine} 上的 SSH 终端",
	"Font size":                 "字号",
	"Smaller text":              "缩小文字",
	"Larger text":               "放大文字",
	"Find":                      "查找",
	"Find in the terminal":      "在终端中查找",
	"Previous match":            "上一个匹配",
	"Next match":                "下一个匹配",
}
