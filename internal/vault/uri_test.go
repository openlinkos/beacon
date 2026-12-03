package vault

import (
	"strings"
	"testing"
)

func TestBaseDomain(t *testing.T) {
	for name, want := range map[string]string{
		"example.com":              "example.com",
		"login.example.com":        "example.com",
		"a.b.example.com":          "example.com",
		"example.co.uk":            "example.co.uk",
		"www.example.co.uk":        "example.co.uk",
		"shop.example.com.au":      "example.com.au",
		"mail.example.ne.jp":       "example.ne.jp",
		"alice.github.io":          "alice.github.io",
		"docs.alice.github.io":     "alice.github.io",
		"app.vercel.app":           "app.vercel.app",
		"co.uk":                    "co.uk",
		"localhost":                "localhost",
		"192.0.2.10":               "192.0.2.10",
		"2001:db8::1":              "2001:db8::1",
		"intranet":                 "intranet",
		"service.internal.example": "internal.example",
		// beyond a short list: the whole Public Suffix List, its private section too
		"shop.example.kawasaki.jp":         "shop.example.kawasaki.jp", // *.kawasaki.jp is a suffix
		"bucket.s3.amazonaws.com":          "bucket.s3.amazonaws.com",
		"alice.blogspot.com":               "alice.blogspot.com",
		"www.example.gov.uk":               "example.gov.uk",
		"login.example.org.cn":             "example.org.cn",
		"mail.example.xn--fiqs8s":          "example.xn--fiqs8s",
		"tenant.example.azurewebsites.net": "example.azurewebsites.net",
	} {
		if got := baseDomain(name); got != want {
			t.Errorf("baseDomain(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestURIMatches(t *testing.T) {
	cases := []struct {
		uri, match, page string
		want             bool
	}{
		// domain, the default: the base domain, whatever the scheme, port and path
		{"https://example.com", "", "https://login.example.com/sign-in?next=/", true},
		{"example.com", "domain", "https://www.example.com", true},
		{"https://example.com", "", "http://example.com:8080/", true},
		{"https://example.com", "", "https://example.org/", false},
		{"https://example.com", "", "https://example.com.evil.test/", false},
		{"https://alice.github.io", "", "https://mallory.github.io/", false},
		{"https://example.co.uk", "", "https://other.co.uk/", false},
		{"https://192.0.2.10/admin", "", "https://192.0.2.10:8443/", true},
		{"https://192.0.2.10", "", "https://192.0.2.11/", false},
		{"https://example.com", "", "chrome://extensions", false},
		{"androidapp://com.example", "", "https://example.com", false},
		// host: the host and a port that is not the scheme's own
		{"https://login.example.com", "host", "https://login.example.com/x", true},
		{"https://login.example.com", "host", "https://www.example.com/", false},
		{"https://login.example.com:443", "host", "https://login.example.com/", true},
		{"https://login.example.com", "host", "https://login.example.com:8443/", false},
		{"https://login.example.com:8443", "host", "https://login.example.com:8443/", true},
		{"login.example.com", "host", "http://LOGIN.example.com./", true},
		// starts_with, exact, regex, never
		{"https://example.com/app/", "starts_with", "https://example.com/app/login", true},
		{"https://example.com/app/", "starts_with", "https://example.com/other", false},
		{"https://example.com/login", "exact", "https://example.com/login", true},
		{"https://example.com/login", "exact", "https://example.com/login?x=1", false},
		{`^https://(www\.)?example\.com/`, "regex", "https://WWW.example.com/a", true},
		{`^https://(www\.)?example\.com/`, "regex", "https://example.org/", false},
		{`([`, "regex", "https://example.com/", false},
		{"https://example.com", "never", "https://example.com", false},
		{"https://example.com", "something new", "https://example.com", false},
	}
	for _, c := range cases {
		p, ok := parsePage(c.page)
		if !ok {
			t.Fatalf("the page %q does not parse", c.page)
		}
		if got := (URI{URI: c.uri, Match: c.match}).matches(p); got != c.want {
			t.Errorf("%q (%s) against %q = %v, want %v", c.uri, c.match, c.page, got, c.want)
		}
	}
	for _, bad := range []string{"", " ", "https://example.com/\x00", "https://example.com/" + strings.Repeat("a", MaxPageURI)} {
		if _, ok := parsePage(bad); ok {
			t.Errorf("the page %q parses", bad)
		}
	}
}
