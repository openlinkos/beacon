package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

// SignWebhook returns the Beacon signature of the exact bytes sent to a webhook.
func SignWebhook(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ValidWebhookURL reports whether an endpoint is an absolute HTTP(S) URL without userinfo or a fragment.
func ValidWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && validWebhookURL(raw, u)
}

func validWebhookURL(raw string, u *url.URL) bool {
	host := u.Hostname()
	if (u.Scheme != "http" && u.Scheme != "https") || host == "" || u.User != nil ||
		strings.Contains(raw, "#") || strings.ContainsFunc(raw, unicode.IsSpace) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return false
		}
	}
	if strings.HasPrefix(u.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6()
	}
	return !strings.ContainsAny(host, ":[]")
}
