package vault

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Matching a web page's address against a login's addresses, with Bitwarden's match types, so that a
// browser extension asks for the logins of the page it is on (List with Filter.URI):
//
//   - domain (the default): the base domain of both is the same (login.example.com and example.com), whatever
//     the scheme, the port or the path;
//   - host: the host name and the port are the same (the port only when it is not the scheme's own);
//   - starts_with: the page's address starts with the login's;
//   - exact: the page's address is the login's;
//   - regex: the login's address is a regular expression (RE2, case-insensitive) the page's address matches;
//   - never: never.
//
// A login whose address matches by base domain also matches a page on a domain equivalent to it, as
// Bitwarden's equivalent domains (domains.go): the global groups the person did not exclude, and their
// own. The other match types never use them.
//
// A login's address without a scheme is read as http://. The base domain is the registrable part of a
// host name by the Public Suffix List, as Bitwarden reads it: its ICANN section (example.co.uk, example.com.au)
// and its private one, where hosting platforms give each customer a name under their own
// (alice.github.io and bob.github.io are two sites). An IP address, a name of one label (localhost) or a
// name the list cannot read (a public suffix itself, a made-up top level) is its own base domain.

// MaxPageURI is the longest page address a list matches.
const MaxPageURI = 4096

// page is a web page's address, as matching needs it.
type page struct {
	raw        string
	host       string          // the host and the port, when it is not the scheme's own; empty without a host
	domain     string          // the base domain of the host name
	equivalent map[string]bool // the base domains that are one site with domain (domains.go), for whoever asks
	match      string          // how an address that does not say matches: an owner's default_match, else domain
}

// parsePage reads the page's address; false when it is too long or not an address.
func parsePage(raw string) (page, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxPageURI || strings.ContainsFunc(raw, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return page{}, false
	}
	p := page{raw: raw}
	p.host, p.domain = hostOf(raw)
	return p, true
}

// hostOf is an address's host (with its port when that is not the scheme's own) and base domain, for an
// http or https address, or one without a scheme; empty otherwise.
func hostOf(raw string) (host, domain string) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return "", ""
	}
	name := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if name == "" {
		return "", ""
	}
	host = name
	if strings.Contains(name, ":") { // an IPv6 address
		host = "[" + name + "]"
	}
	port := u.Port()
	own := u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443"
	if port != "" && !own {
		host += ":" + port
	}
	return host, baseDomain(name)
}

// baseDomain is a host name's registrable domain: see the comment at the top.
func baseDomain(name string) string {
	if _, err := netip.ParseAddr(name); err == nil || !strings.Contains(name, ".") {
		return name
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return name
	}
	return d
}

// matches reports whether the login's address u matches the page, by its match type.
func (u URI) matches(p page) bool {
	match := u.Match
	if match == "" {
		match = p.match
	}
	switch match {
	case "", "domain":
		_, domain := hostOf(u.URI)
		return domain != "" && (domain == p.domain || p.equivalent[domain])
	case "host":
		host, _ := hostOf(u.URI)
		return host != "" && host == p.host
	case "starts_with":
		return strings.HasPrefix(p.raw, u.URI)
	case "exact":
		return p.raw == u.URI
	case "regex":
		re, err := regexp.Compile("(?i)" + u.URI)
		return err == nil && re.MatchString(p.raw)
	}
	return false // never, or a type this version does not know
}

// matchesAny reports whether any of the login's addresses matches the page.
func matchesAny(uris []URI, p page) bool {
	return slices.ContainsFunc(uris, func(u URI) bool { return u.matches(p) })
}

// sameHost reports whether one of the login's addresses that match the page is on the page's own host
// (the host name, and the port when it is not the scheme's own): never a match through the base domain
// of another host or through an equivalent domain. A browser extension fills when a page loads only
// such a login.
func sameHost(uris []URI, p page) bool {
	return p.host != "" && slices.ContainsFunc(uris, func(u URI) bool {
		host, _ := hostOf(u.URI)
		return host == p.host && u.matches(p)
	})
}
