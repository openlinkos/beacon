package vault

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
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
// host name: its last two labels, or three under a shared suffix (sharedSuffix). Beacon keeps a short list
// rather than the whole Public Suffix List, so a site under a shared domain the list lacks (a hosting
// platform that gives each customer a name under its own) shares its base domain with that platform's
// other customers: use host for such sites. An IP address or a name of one label (localhost) is its own
// base domain.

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
	if _, err := netip.ParseAddr(name); err == nil {
		return name
	}
	labels := strings.Split(name, ".")
	n := len(labels)
	if n <= 2 {
		return name
	}
	if sharedSuffix(labels[n-2], labels[n-1]) {
		return strings.Join(labels[n-3:], ".")
	}
	return strings.Join(labels[n-2:], ".")
}

// sharedSuffix reports whether second.top is a public suffix of two labels: a generic second level under a
// country's domain (co.uk, com.au, ne.jp), or a platform that gives its customers names under its own.
func sharedSuffix(second, top string) bool {
	if len(top) == 2 && countrySecondLevels[second] {
		return true
	}
	return platformSuffixes[second+"."+top]
}

// countrySecondLevels are the second levels that countries' registries open to everyone: example.co.uk and
// example.com.au are registered whole.
var countrySecondLevels = map[string]bool{
	"ac": true, "co": true, "com": true, "ed": true, "edu": true, "gen": true, "go": true, "gob": true, "gov": true,
	"gr": true, "info": true, "lg": true, "ltd": true, "me": true, "mil": true, "ne": true, "net": true, "nic": true,
	"nom": true, "or": true, "org": true, "plc": true, "sch": true, "biz": true, "web": true,
}

// platformSuffixes are common hosting platforms whose customers each get a name under the platform's.
var platformSuffixes = map[string]bool{
	"amplifyapp.com": true, "appspot.com": true, "azurestaticapps.net": true, "azurewebsites.net": true,
	"bitbucket.io": true, "blogspot.com": true, "cloudfront.net": true, "deno.dev": true, "duckdns.org": true,
	"elasticbeanstalk.com": true, "firebaseapp.com": true, "fly.dev": true, "github.io": true, "gitlab.io": true,
	"glitch.me": true, "herokuapp.com": true, "myshopify.com": true, "netlify.app": true, "ngrok-free.app": true,
	"ngrok.app": true, "ngrok.io": true, "onrender.com": true, "pages.dev": true, "readthedocs.io": true,
	"replit.app": true, "run.app": true, "surge.sh": true, "synology.me": true, "trycloudflare.com": true,
	"ts.net": true, "vercel.app": true, "web.app": true, "wixsite.com": true, "workers.dev": true,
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
