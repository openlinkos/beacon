package api

import (
	"cmp"
	"encoding/json"
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/idna"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// A person who gives a secret is told which server it is sent to, whatever the operation, and is warned when whoever
// asks chose that server, when the way to it is not encrypted, and when its name is not what it looks like. Where a
// secret goes is said once for all: a channel's by its type (channels.SentTo), a setting's and a rule's by the settings
// (config.SecretGoes), and any other's by the object it is given to (inputs_target.go).

// going is where the secrets a call asks for go once it is made.
type going struct {
	servers []string // what they are sent to, each by its address
	clear   bool     // the way to one of them is not encrypted
	itself  bool     // one is an address, or holds it, which the person gives
	signs   bool     // one signs what is sent, and stays
}

func (g *going) to(address string, clear bool) {
	if address == "" {
		return
	}
	if !slices.Contains(g.servers, address) {
		g.servers = append(g.servers, address)
	}
	g.clear = g.clear || clear
}

func unencrypted(address string) bool { return strings.HasPrefix(strings.ToLower(address), "http://") }

// asks reports whether v, a part of the body, has a blank for a secret.
func (c inputCall) asks(v any) bool {
	found := map[string][]string{}
	_ = places(v, "", found)
	for name := range found {
		if c.secret[name] {
			return true
		}
	}
	return false
}

// texts are the fields of an object of the body, in words.
func texts(v any) map[string]string {
	out := map[string]string{}
	for name, x := range asObject(v) {
		out[name], _ = shownValue(x)
	}
	return out
}

func asObject(v any) map[string]any { m, _ := v.(map[string]any); return m }

// channelGoes says where the secrets go that c asks for a notification channel, and which of its fields say so: of
// saved as they are now and as the call makes them, or of a new one, when saved is nil.
func (s *Server) channelGoes(c inputCall, saved *store.NotificationChannel) (g going, facts []InputFact) {
	typ := s.channelType(c)
	settings, secrets := texts(in(c.body, "settings")), texts(in(c.body, "secrets"))
	address, clear := channels.SentTo(typ, settings, secrets)
	for name, v := range asObject(in(c.body, "secrets")) {
		if !c.asks(v) {
			continue
		}
		switch destination, signs := channels.Destination(typ, name); {
		case signs:
			g.signs = true
		case destination:
			g.itself = true
		default:
			g.to(address, clear)
		}
	}
	t := &InputTarget{}
	row := func(name, usual string) (was, next string, blank bool) {
		next = cmp.Or(settings[name], usual)
		if saved != nil {
			was = cmp.Or(saved.Settings[name], usual)
		} else if next == usual { // what nobody chose
			was = usual
		}
		return was, next, blankIn(c.body, "settings."+name)
	}
	if typ == "email" {
		was, next, blank := row("host", "")
		t.server(c, i18n.T(c.lang, "Mail server"), was, next, blank)
		was, next, blank = row("port", "587")
		t.server(c, i18n.T(c.lang, "Port"), was, next, blank)
		was, next, blank = row("security", "starttls")
		t.told(c, i18n.T(c.lang, "Encryption"), encryption(c.lang, was), encryption(c.lang, next), blank)
		return g, t.Facts
	}
	was := ""
	if saved != nil {
		was, _ = channels.SentTo(typ, saved.Settings, nil)
		if address == "" { // it is one of the secrets that are kept
			address = was
		}
	} else if usual, _ := channels.SentTo(typ, map[string]string{"region": settings["region"], "actions": settings["actions"]}, nil); usual == address {
		was = usual
	}
	blank := false
	for _, f := range channels.Providers[typ] {
		blank = blank || f.Kind == "url" && (blankIn(c.body, "settings."+f.Name) || blankIn(c.body, "secrets."+f.Name))
	}
	if !g.itself {
		t.server(c, i18n.T(c.lang, "Address"), was, address, blank)
	}
	return g, t.Facts
}

// blankIn reports whether a field of the body is one the person fills in.
func blankIn(body map[string]any, path string) bool {
	_, blank, _ := blankOf(asObject(in(body, path)))
	return blank
}

// encryption is how a connection is encrypted, in words: none, starttls or tls.
func encryption(l i18n.Lang, how string) string {
	switch how {
	case "none":
		return i18n.T(l, "None")
	case "":
		return ""
	}
	return strings.ToUpper(how)
}

// server adds a fact that says to which server the values go: now, and next, once the call is made. blank says that
// the person fills it in, and not whoever asks.
func (t *InputTarget) server(c inputCall, label, now, next string, blank bool) {
	t.told(c, label, plainAddresses(now), plainAddresses(next), blank)
}

// told is server for what is said in words of Beacon's.
func (t *InputTarget) told(c inputCall, label, now, next string, blank bool) {
	f := InputFact{Label: label, Value: now, goes: true, leads: !blank}
	if next != now {
		f.New = cmp.Or(next, i18n.T(c.lang, "None"))
	}
	t.Facts = append(t.Facts, f)
}

// settingsOnce are the settings as c leaves them, and whether they are all replaced.
func settingsOnce(c inputCall, now config.Config) config.Config {
	given := asObject(named(c.body["settings"]))
	if given == nil {
		return now
	}
	all := given
	switch c.route.Name() {
	case "POST " + prefix + "settings/alerting/test": // by the settings as they are, but for the app's edition
		if domain, _ := in(given, "feishu.domain").(string); domain != "" {
			now.Feishu.Domain = domain
		}
		return now
	case "PATCH " + prefix + "settings/{section}":
		all, _ = toMap(now)
		for k, v := range given {
			all[k] = mergePatch(all[k], v)
		}
	}
	b, _ := json.Marshal(all)
	var next config.Config
	_ = json.Unmarshal(b, &next) // what does not fit its field is refused when it is asked for
	return *next.WithDefaults()
}

// settingsGo says where the secrets of the settings go that c asks for, once the settings are next, and adds the facts
// for what no setting says. The settings that say which server are answered by their paths.
func (t *InputTarget) settingsGo(c inputCall, now, next config.Config) (by map[string]bool) {
	by = map[string]bool{}
	add := func(d config.Destination) {
		t.going.signs, t.going.itself = t.going.signs || d.Signs, t.going.itself || d.Itself
		if !d.Signs {
			t.going.to(d.Address, d.Clear)
		}
		for _, path := range d.Settings {
			by[path] = true
		}
	}
	given := asObject(in(c.body, "secrets"))
	for _, name := range slices.Sorted(maps.Keys(given)) {
		if name == agentSecrets {
			continue
		}
		d, _ := next.SecretGoes(name)
		if asked := c.asks(given[name]); asked {
			add(d)
			if d.Address != "" && len(d.Settings) == 0 {
				t.server(c, i18n.T(c.lang, "Address"), d.Address, d.Address, false)
			}
		} else if address, ok := shownValue(given[name]); ok && d.Itself { // whoever asks chose where the rest goes
			t.server(c, i18n.T(c.lang, "Address"), "", address, false)
		}
	}
	rules := asObject(given[agentSecrets])
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		for field, v := range asObject(rules[rule]) {
			if d, _ := next.RuleSecretGoes(rule, field != "secret"); c.asks(v) {
				add(d)
			}
		}
		was, _ := now.RuleSecretGoes(rule, true)
		then, _ := next.RuleSecretGoes(rule, true)
		t.server(c, i18n.T(c.lang, "Rule %s", quoted(c.lang, rule)), was.Address, then.Address, false)
	}
	return by
}

// ---- names of servers

// serverName is the server an address leads to, with its port, as a sentence names it: a name of other letters than
// ASCII by what is looked up for it (xn--…).
func serverName(address string) string {
	host := strings.TrimSpace(address)
	if u, err := url.Parse(host); strings.Contains(host, "://") && err == nil && u.Host != "" {
		host = u.Host
	}
	return asciiHost(host)
}

// asciiHost is a host, with a port or without, in lower case and by its xn-- name when it has one.
func asciiHost(host string) string {
	name, port := host, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		name, port = h, p
	}
	if strings.ContainsFunc(name, notASCII) {
		ascii, err := idna.Lookup.ToASCII(name)
		if err != nil { // no name anybody could register: it is shown all the same as what it is
			ascii, err = idna.Punycode.ToASCII(name)
		}
		if err != nil {
			return host
		}
		name = ascii
	}
	if name = strings.ToLower(name); port != "" {
		return net.JoinHostPort(name, port)
	}
	return name
}

func notASCII(r rune) bool { return r > '~' }

// plainAddresses is a text with addresses in it, each with other letters than ASCII in its server's name by that
// server's xn-- name. Any other text is as it was.
func plainAddresses(text string) string {
	if !strings.ContainsFunc(text, notASCII) && !strings.Contains(text, "%") {
		return text
	}
	var out strings.Builder
	for len(text) > 0 {
		end := strings.IndexAny(text, " ,()")
		word := text
		if end >= 0 {
			word = text[:end]
		}
		scheme, rest, web := strings.Cut(word, "://")
		if u, err := url.Parse(word); web && err == nil && strings.ContainsFunc(u.Host, notASCII) {
			after := ""
			if i := strings.IndexAny(rest, "/?#"); i >= 0 {
				after = rest[i:]
			}
			user := ""
			if u.User != nil {
				user = u.User.String() + "@"
			}
			word = scheme + "://" + user + asciiHost(u.Host) + after
		} else if !web && strings.ContainsFunc(word, notASCII) {
			word = asciiHost(word)
		}
		out.WriteString(word)
		if end < 0 {
			break
		}
		out.WriteByte(text[end])
		text = text[end+1:]
	}
	return out.String()
}

// lookalike reports whether the server's name has letters that can pass for others: what is shown of one is its xn--
// name, or, where it has none, the letters themselves.
func lookalike(server string) bool {
	return strings.ContainsFunc(server, notASCII) || strings.HasPrefix(server, "xn--") || strings.Contains(server, ".xn--")
}
