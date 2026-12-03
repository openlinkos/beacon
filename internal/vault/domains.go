package vault

import (
	"slices"
	"strings"
)

// Equivalent domains, as Bitwarden's domain rules: groups of base domains that are one site to sign in
// to, such as google.com, youtube.com and gmail.com. A login whose address matches by base domain (the
// default) matches a page on any domain of its group; the other match types never use them. Beacon
// ships the global groups below, after Bitwarden's well-known list; each person may exclude any of them
// and add groups of their own (Preferences). Every domain here is a base domain (baseDomain), which
// TestGlobalEquivalents checks.

// EquivalentGroup is one global group of equivalent domains, by a name that stays the same.
type EquivalentGroup struct {
	ID       string   `json:"id"`
	Domains  []string `json:"domains"`
	Excluded bool     `json:"excluded"` // the person excluded it
}

var globalEquivalents = []EquivalentGroup{
	{ID: "alibaba", Domains: []string{"alibaba.com", "aliexpress.com", "aliyun.com"}},
	{ID: "amazon", Domains: []string{"amazon.com", "amazon.ca", "amazon.com.mx", "amazon.com.br", "amazon.co.uk", "amazon.de",
		"amazon.fr", "amazon.it", "amazon.es", "amazon.nl", "amazon.se", "amazon.pl", "amazon.com.be", "amazon.com.tr", "amazon.ae",
		"amazon.sa", "amazon.in", "amazon.co.jp", "amazon.sg", "amazon.com.au"}},
	{ID: "apple", Domains: []string{"apple.com", "icloud.com"}},
	{ID: "atlassian", Domains: []string{"atlassian.com", "atlassian.net", "bitbucket.org", "jira.com", "statuspage.io", "trello.com"}},
	{ID: "autodesk", Domains: []string{"autodesk.com", "tinkercad.com"}},
	{ID: "bankofamerica", Domains: []string{"bankofamerica.com", "bofa.com", "mbna.com"}},
	{ID: "basecamp", Domains: []string{"basecamp.com", "basecamphq.com", "37signals.com", "highrisehq.com"}},
	{ID: "citi", Domains: []string{"citi.com", "citibank.com", "citicards.com", "citibankonline.com", "accountonline.com"}},
	{ID: "comcast", Domains: []string{"comcast.com", "comcast.net", "xfinity.com"}},
	{ID: "cox", Domains: []string{"cox.com", "cox.net", "coxbusiness.com"}},
	{ID: "discord", Domains: []string{"discord.com", "discordapp.com"}},
	{ID: "discover", Domains: []string{"discover.com", "discovercard.com"}},
	{ID: "disney", Domains: []string{"disney.com", "disneyplus.com", "go.com"}},
	{ID: "docusign", Domains: []string{"docusign.com", "docusign.net"}},
	{ID: "dropbox", Domains: []string{"dropbox.com", "getdropbox.com"}},
	{ID: "ea", Domains: []string{"ea.com", "origin.com"}},
	{ID: "ebay", Domains: []string{"ebay.com", "ebay.ca", "ebay.co.uk", "ebay.de", "ebay.fr", "ebay.it", "ebay.es", "ebay.nl", "ebay.be",
		"ebay.at", "ebay.ch", "ebay.ie", "ebay.pl", "ebay.com.au", "ebay.com.hk", "ebay.com.sg", "ebay.com.my", "ebay.ph", "ebay.in",
		"ebay.co.jp"}},
	{ID: "envato", Domains: []string{"envato.com", "themeforest.net", "codecanyon.net", "videohive.net", "audiojungle.net",
		"graphicriver.net", "photodune.net", "3docean.net"}},
	{ID: "facebook", Domains: []string{"facebook.com", "messenger.com"}},
	{ID: "gap", Domains: []string{"gap.com", "bananarepublic.com", "oldnavy.com"}},
	{ID: "google", Domains: []string{"google.com", "youtube.com", "gmail.com"}},
	{ID: "intuit", Domains: []string{"intuit.com", "turbotax.com"}},
	{ID: "mercadolibre", Domains: []string{"mercadolibre.com", "mercadolibre.com.ar", "mercadolibre.com.mx", "mercadolivre.com",
		"mercadolivre.com.br"}},
	{ID: "microsoft", Domains: []string{"microsoft.com", "live.com", "outlook.com", "hotmail.com", "msn.com", "bing.com", "office.com",
		"office365.com", "microsoftonline.com", "microsoftstore.com", "xbox.com", "skype.com", "azure.com", "windowsazure.com",
		"windows.com", "passport.net"}},
	{ID: "morganstanley", Domains: []string{"morganstanley.com", "morganstanleyclientserv.com", "stockplanconnect.com", "ms.com"}},
	{ID: "netcup", Domains: []string{"netcup.de", "netcup.eu", "customercontrolpanel.de"}},
	{ID: "opendns", Domains: []string{"opendns.com", "umbrella.com", "dnsomatic.com"}},
	{ID: "oracle", Domains: []string{"oracle.com", "mysql.com"}},
	{ID: "pinterest", Domains: []string{"pinterest.com", "pinterest.co.uk", "pinterest.de", "pinterest.fr", "pinterest.es",
		"pinterest.jp", "pinterest.com.au"}},
	{ID: "pokemon", Domains: []string{"pokemon.com", "pokemon-gl.com"}},
	{ID: "proton", Domains: []string{"proton.me", "protonmail.com", "protonvpn.com"}},
	{ID: "schwab", Domains: []string{"schwab.com", "schwabplan.com"}},
	{ID: "siriusxm", Domains: []string{"siriusxm.com", "sirius.com"}},
	{ID: "sony", Domains: []string{"sony.com", "playstation.com", "sonyentertainmentnetwork.com"}},
	{ID: "stackexchange", Domains: []string{"stackexchange.com", "stackoverflow.com", "superuser.com", "serverfault.com",
		"askubuntu.com", "mathoverflow.net", "stackapps.com"}},
	{ID: "steam", Domains: []string{"steampowered.com", "steamcommunity.com", "steamgames.com"}},
	{ID: "tesla", Domains: []string{"tesla.com", "teslamotors.com"}},
	{ID: "twitter", Domains: []string{"x.com", "twitter.com"}},
	{ID: "ubiquiti", Domains: []string{"ui.com", "ubnt.com"}},
	{ID: "ubisoft", Domains: []string{"ubisoft.com", "ubi.com"}},
	{ID: "united", Domains: []string{"united.com", "ual.com"}},
	{ID: "verizon", Domains: []string{"verizon.com", "verizon.net"}},
	{ID: "wellsfargo", Domains: []string{"wellsfargo.com", "wf.com", "wellsfargoadvisors.com"}},
	{ID: "wikimedia", Domains: []string{"wikipedia.org", "wikimedia.org", "wiktionary.org", "wikibooks.org", "wikiquote.org",
		"wikisource.org", "wikinews.org", "wikiversity.org", "wikivoyage.org", "wikidata.org", "mediawiki.org"}},
	{ID: "wise", Domains: []string{"wise.com", "transferwise.com"}},
	{ID: "xiaomi", Domains: []string{"mi.com", "xiaomi.com"}},
	{ID: "yandex", Domains: []string{"yandex.com", "yandex.ru", "ya.ru"}},
	{ID: "zendesk", Domains: []string{"zendesk.com", "zopim.com"}},
}

// globalByDomain is the global groups each domain is in, by index.
var globalByDomain = func() map[string][]int {
	out := map[string][]int{}
	for i, g := range globalEquivalents {
		for _, d := range g.Domains {
			out[d] = append(out[d], i)
		}
	}
	return out
}()

func globalGroup(id string) bool {
	return slices.ContainsFunc(globalEquivalents, func(g EquivalentGroup) bool { return g.ID == id })
}

// Limits of a person's own groups.
const (
	maxCustomGroups = 100
	maxGroupDomains = 50
)

// equivalents is the set of base domains that are one site with domain under r's rules: the global
// groups r does not exclude and r's own groups. Nil when domain is in none.
func (r prefsRow) equivalents(domain string) map[string]bool {
	if domain == "" {
		return nil
	}
	var out map[string]bool
	add := func(ds []string) {
		if out == nil {
			out = map[string]bool{}
		}
		for _, d := range ds {
			out[d] = true
		}
	}
	for _, i := range globalByDomain[domain] {
		if !slices.Contains(r.Excluded, globalEquivalents[i].ID) {
			add(globalEquivalents[i].Domains)
		}
	}
	for _, g := range r.Custom {
		if slices.Contains(g, domain) {
			add(g)
		}
	}
	return out
}

// customGroups checks and tidies a person's own groups: each domain a host name (an address is taken
// for its host), kept as its base domain, without repeats in a group, and each group of two sites at
// least once tidied; an empty group is dropped.
func customGroups(in [][]string) ([][]string, error) {
	if len(in) > maxCustomGroups {
		return nil, inputErr("at most 100 groups of equivalent domains")
	}
	out := [][]string{}
	for _, g := range in {
		if len(g) > maxGroupDomains {
			return nil, inputErr("a group of equivalent domains has at most 50 domains")
		}
		var group []string
		for _, raw := range g {
			d, ok := domainOf(raw)
			if !ok {
				return nil, inputErr("an equivalent domain is a host name such as example.com, of at most 253 characters")
			}
			if !slices.Contains(group, d) {
				group = append(group, d)
			}
		}
		switch len(group) {
		case 0:
		case 1:
			return nil, inputErr("a group of equivalent domains names at least two different sites: " + quoteName(group[0]) + " alone")
		default:
			out = append(out, group)
		}
	}
	return out, nil
}

// domainOf is the base domain of a host name, or of an address's host.
func domainOf(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 253 || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", false
	}
	_, domain := hostOf(raw)
	if domain == "" || !strings.Contains(domain, ".") && !strings.Contains(domain, ":") {
		return "", false // a name of one label, such as localhost, is no site of the internet
	}
	return domain, true
}
