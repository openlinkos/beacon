package i18n

// zhRules holds the Chinese for the alert rules Beacon evaluates.
var zhRules = map[string]string{
	// Configuration echoes: the kind of item.
	"alert rule": "告警规则",

	// What the API refuses (frontend/src/lib/refusals.ts).
	"This alert rule is not there any more.":             "这条告警规则已不存在。",
	"A built-in rule cannot be removed. Switch it off.":  "内置规则不能删除，可以停用。",
	"The rule file cannot be imported. Check its rules.": "规则文件无法导入，请检查其中的规则。",
	"The expression is not valid PromQL.":                "表达式不是有效的 PromQL。",
	"The query is not valid PromQL.":                     "查询不是有效的 PromQL。",
	"The metrics cannot be read now. Try again.":         "暂时无法读取指标，请重试。",
	"The result is too large. Narrow the query.":         "结果过大，请缩小查询范围。",

	// The MCP page: what query_metrics does.
	"Evaluate a Prometheus query over the metrics of machines and monitors.": "对机器和监控项的指标执行 Prometheus 查询。",
}
