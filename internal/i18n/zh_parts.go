package i18n

import "fmt"

// zh joins the Chinese catalogue's parts. Each area keeps its entries in its own file
// (zh_monitoring.go, zh_rules.go, zh_alerting.go, zh_access.go, zh_vault.go, zh_platform.go, zh_security.go, zh_collectors.go, zh_alerts_console.go) so that work on one area does
// not collide with another; zh_refusals.go has what the API refuses, and zh.go what is shared. A key may appear in only one part.
var zh = join(zhCore, zhMonitoring, zhRules, zhAlerting, zhAlertsConsole, zhAccess, zhVault, zhPlatform, zhRefusals, zhSecurity, zhCollectors, zhSecurityConsole, zhBuiltinRules, zhDashboards)

func join(parts ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, p := range parts {
		for k, v := range p {
			if _, dup := out[k]; dup {
				panic(fmt.Sprintf("i18n: %q is in more than one part of the catalogue", k))
			}
			out[k] = v
		}
	}
	return out
}
