package monitor

import (
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
)

// ReasonWords says why a check failed (probe_failure_info{reason}) in words, in language l, as the
// console says it; a reason it does not know is said as it is.
func ReasonWords(l i18n.Lang, reason string) string {
	switch reason {
	case "dns":
		return i18n.T(l, "DNS lookup failed")
	case "connect":
		return i18n.T(l, "Connection failed")
	case "timeout":
		return i18n.T(l, "Timed out")
	case "tls":
		return i18n.T(l, "TLS handshake failed")
	case "not_ssl":
		return i18n.T(l, "Not served over TLS")
	case "http_status":
		return i18n.T(l, "Unexpected HTTP status")
	case "body":
		return i18n.T(l, "Keyword not found")
	case "keyword":
		return i18n.T(l, "Keyword check failed")
	case "json_query":
		return i18n.T(l, "JSON query did not match")
	case "no_push":
		return i18n.T(l, "No push received")
	case "failed", "push_down":
		return i18n.T(l, "The job reported a failure")
	case "upside_down":
		return i18n.T(l, "Upside down: the check passed")
	case "no_reply":
		return i18n.T(l, "No echo reply")
	case "dns_answer":
		return i18n.T(l, "Unexpected DNS answer")
	case "auth":
		return i18n.T(l, "Authentication failed")
	case "banner":
		return i18n.T(l, "Unexpected reply")
	case "manifest":
		return i18n.T(l, "Manifest not found")
	case "protocol":
		return i18n.T(l, "Protocol error")
	case "redirects":
		return i18n.T(l, "Too many redirects")
	case "config":
		return i18n.T(l, "Check misconfigured")
	case "not_serving":
		return i18n.T(l, "Not serving")
	case "not_found":
		return i18n.T(l, "Container not found")
	case "not_running":
		return i18n.T(l, "Container not running")
	case "unhealthy":
		return i18n.T(l, "Container unhealthy")
	case "proxy":
		return i18n.T(l, "Proxy failed")
	case "oauth2":
		return i18n.T(l, "No OAuth 2 token")
	case "alarm":
		return i18n.T(l, "Resource alarm in effect")
	case "topic":
		return i18n.T(l, "Topic unavailable")
	case "no_such_object":
		return i18n.T(l, "No such OID")
	case "value":
		return i18n.T(l, "Value did not match")
	case "browser":
		return i18n.T(l, "No browser at the probe")
	case "tailscale":
		return i18n.T(l, "No Tailscale at the probe")
	}
	if status, ok := strings.CutPrefix(reason, "grpc_"); ok && status != "" {
		return i18n.T(l, "gRPC status %s", strings.ToUpper(status))
	}
	return reason
}
