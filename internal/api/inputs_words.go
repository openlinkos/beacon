package api

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What the person who fills a request in reads first is what becomes of the value, in their language: the call itself,
// which the agent wrote, is in the details. The operations that take a secret are few and marked (inputs_fields.go),
// and each has its words here (TestInputWords); any other is said by its summary in the API's description.
//
// The sentence is Beacon's, and names two things it did not choose: what keeps the value and the server it is sent to
// (inputs_goes.go). Both stand in quotation marks, which neither can hold itself, at the end of what is said, so that no
// name goes on as the sentence would. What Beacon alone says, such as who can read the value, is on lines of its own
// after it (Facts).

// InputUse is what becomes of the values: a sentence, the addresses they go to with what tells that server from another,
// as they are and as the call makes them, or where they are kept, and what to be warned of.
type InputUse struct {
	Text  string      `json:"text"`
	Facts []InputFact `json:"facts,omitempty"`
	// Given says that whoever asks wrote, in this very call, to which server the values go.
	Given bool `json:"given,omitempty"`
	// Unencrypted says that the way to one of them is not encrypted.
	Unencrypted bool `json:"unencrypted,omitempty"`
	// Lookalike says that a server's name has letters that can pass for others; it is shown by its xn-- name.
	Lookalike bool `json:"lookalike,omitempty"`
}

// inputWord is what an operation that takes a secret does, as a name, and what becomes of the value.
type inputWord struct {
	summary func(i18n.Lang) string
	use     func(c inputCall, b becomes) string
}

// becomes is what a sentence says of the values.
type becomes struct {
	name    string // of what the call changes or adds, in quotation marks
	to      string // the servers a secret is sent to, or a login is for, in quotation marks; "" for none
	secret  bool   // a secret is asked for
	itself  bool   // and it is an address
	signs   bool   // or it signs what is sent
	several bool   // more is asked for than one secret
}

func summaryOf(o *Operation, lang i18n.Lang) string {
	if w, ok := inputWords[o.Name()]; ok {
		return w.summary(lang)
	}
	return o.Summary
}

// The longest a name is in a sentence, and a server's, whose end says whose it is.
const (
	maxQuotedName   = 40
	maxQuotedServer = 60
)

// quoteMarks are what could end a quotation, or begin another.
const quoteMarks = "\"\u201c\u201d\u201e\u201f\u00ab\u00bb\u2039\u203a\u300c\u300d\u300e\u300f\u301d\u301e\u301f\uff02\uff62\uff63"

// quoted is a text that whoever asks, or another, chose, as it stands in a sentence or a line of Beacon's.
func quoted(l i18n.Lang, text string) string {
	return i18n.T(l, "“%s”", unquoted(store.CleanText(text, maxQuotedName, false)))
}

func unquoted(text string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(quoteMarks, r) {
			return '\''
		}
		return r
	}, text)
}

// quotedServers are servers in a sentence, by their names: the first ones, and how many more there are.
func quotedServers(l i18n.Lang, addresses []string) string {
	const most = 3
	var out []string
	for _, address := range addresses {
		name := []rune(unquoted(store.CleanText(serverName(address), 300, false)))
		if len(name) > maxQuotedServer {
			name = append([]rune("…"), name[len(name)-maxQuotedServer+1:]...)
		}
		if text := i18n.T(l, "“%s”", string(name)); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if len(out) > most {
		out = append(out[:most], fmt.Sprintf("+%d", len(out)-most))
	}
	return strings.Join(out, ", ")
}

// savedIn is what becomes of a value that a place keeps, which Beacon sends messages or requests by.
func savedIn(c inputCall, place string, b becomes) string {
	switch {
	case b.to != "":
		return i18n.T(c.lang, "Saved in %s and sent to %s.", place, b.to)
	case b.itself:
		return i18n.T(c.lang, "Saved in %s, as the address it sends to.", place)
	case b.signs:
		return i18n.T(c.lang, "Saved in %s, to sign what is sent.", place)
	case b.secret:
		return i18n.T(c.lang, "Saved in %s and sent nowhere.", place)
	}
	return i18n.T(c.lang, "Saved in %s.", place)
}

// triedBy is what becomes of a value that a test message by a channel takes.
func triedBy(c inputCall, by string, b becomes) string {
	switch {
	case b.to != "":
		return i18n.T(c.lang, "Used once for a test message by %s to %s, and not kept.", by, b.to)
	case b.itself:
		return i18n.T(c.lang, "Used once as the address of a test message by %s, and not kept.", by)
	case b.signs:
		return i18n.T(c.lang, "Used once to sign a test message by %s, and not kept.", by)
	}
	return i18n.T(c.lang, "Used once for a test message by %s, and not kept.", by)
}

// keptBy is what becomes of a cluster's credential.
func keptBy(c inputCall, cluster string, b becomes) string {
	switch {
	case b.to != "":
		return i18n.T(c.lang, "Kept as the credential of %s and sent to %s.", cluster, b.to)
	case b.itself:
		return i18n.T(c.lang, "Kept as the credential of %s and sent to the server it names.", cluster)
	}
	return i18n.T(c.lang, "Kept as the credential of %s.", cluster)
}

// storedIn is what becomes of what an item of the vault keeps, and storedAs of the one part of it a call sets. Nothing
// sends it by itself: what they name is where the item is used.
func storedIn(c inputCall, item string, b becomes) string {
	if b.to != "" {
		return i18n.T(c.lang, "Stored in %s, for use with %s.", item, b.to)
	}
	return i18n.T(c.lang, "Stored in %s.", item)
}

func storedAs(c inputCall, part string, b becomes) string {
	if b.to != "" {
		return i18n.T(c.lang, "Kept as %s, for use with %s.", part, b.to)
	}
	return i18n.T(c.lang, "Kept as %s.", part)
}

var inputWords = map[string]inputWord{
	"POST " + prefix + "notification-channels": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a notification channel") },
		func(c inputCall, b becomes) string {
			return savedIn(c, i18n.T(c.lang, "the new notification channel %s", b.name), b)
		},
	},
	"PUT " + prefix + "notification-channels/{id}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a notification channel") },
		func(c inputCall, b becomes) string {
			return savedIn(c, i18n.T(c.lang, "the notification channel %s", b.name), b)
		},
	},
	"POST " + prefix + "notification-channels/test": {
		func(l i18n.Lang) string { return i18n.T(l, "Test a notification channel") },
		func(c inputCall, b becomes) string {
			return triedBy(c, i18n.T(c.lang, "the notification channel %s", b.name), b)
		},
	},
	"POST " + prefix + "settings/alerting/test": {
		func(l i18n.Lang) string { return i18n.T(l, "Test a notification channel") },
		func(c inputCall, b becomes) string {
			channel, _ := c.body["channel"].(string)
			by := map[string]string{"pushover": "Pushover", "bark": "Bark", "feishu_app": i18n.T(c.lang, "Feishu"), "feishu_group_bot": i18n.T(c.lang, "Feishu")}[channel]
			return triedBy(c, cmp.Or(by, quoted(c.lang, channel)), b)
		},
	},
	"PATCH " + prefix + "settings/{section}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change the system settings") },
		func(c inputCall, b becomes) string {
			return savedIn(c, i18n.T(c.lang, "the system settings under %s", sectionName(c.lang, c.path["section"])), b)
		},
	},
	"PUT " + prefix + "settings": {
		func(l i18n.Lang) string { return i18n.T(l, "Change the system settings") },
		func(c inputCall, b becomes) string { return savedIn(c, i18n.T(c.lang, "the system settings"), b) },
	},
	"PUT " + prefix + "agents/{name}/callback": {
		func(l i18n.Lang) string { return i18n.T(l, "Set an agent's callback") },
		func(c inputCall, b becomes) string {
			return i18n.T(c.lang, "Kept as the secret that signs the calls of agent %s to %s.", b.name, b.to)
		},
	},
	"PUT " + prefix + "databases/{name}/accounts/{account}/login": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a database's login") },
		func(c inputCall, b becomes) string {
			if b.several {
				return i18n.T(c.lang, "Kept as the login of account %s of database %s and sent to %s.", quoted(c.lang, c.path["account"]), b.name, b.to)
			}
			return i18n.T(c.lang, "Kept as the password of account %s of database %s and sent to %s.", quoted(c.lang, c.path["account"]), b.name, b.to)
		},
	},
	"PUT " + prefix + "machines/{name}/accounts/{account}/login": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a device's login") },
		func(c inputCall, b becomes) string {
			if b.several {
				return i18n.T(c.lang, "Kept as the login of account %s on machine %s and sent to %s.", quoted(c.lang, c.path["account"]), b.name, b.to)
			}
			return i18n.T(c.lang, "Kept as the password of account %s on machine %s and sent to %s.", quoted(c.lang, c.path["account"]), b.name, b.to)
		},
	},
	"POST " + prefix + "machines/{name}/setup": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a machine up") },
		func(c inputCall, b becomes) string {
			if b.to == "" { // it connects by itself
				return i18n.T(c.lang, "Used once to set up machine %s, and not kept.", b.name)
			}
			return i18n.T(c.lang, "Used once to set up machine %s at %s, and not kept.", b.name, b.to)
		},
	},
	"POST " + prefix + "kubernetes/clusters": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a Kubernetes cluster") },
		func(c inputCall, b becomes) string { return keptBy(c, i18n.T(c.lang, "the new cluster %s", b.name), b) },
	},
	"PATCH " + prefix + "kubernetes/clusters/{name}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a Kubernetes cluster") },
		func(c inputCall, b becomes) string { return keptBy(c, i18n.T(c.lang, "the cluster %s", b.name), b) },
	},
	"POST " + prefix + "vault/items": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a vault item") },
		func(c inputCall, b becomes) string {
			return storedIn(c, i18n.T(c.lang, "the new vault item %s", b.name), b)
		},
	},
	"PATCH " + prefix + "vault/items/{id}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a vault item") },
		func(c inputCall, b becomes) string {
			return storedIn(c, i18n.T(c.lang, "the vault item %s", b.name), b)
		},
	},
	"PUT " + prefix + "vault/items/{id}/password": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a vault item's password") },
		func(c inputCall, b becomes) string {
			return storedAs(c, i18n.T(c.lang, "the password of the vault item %s", b.name), b)
		},
	},
	"PUT " + prefix + "vault/items/{id}/totp": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a vault item's TOTP secret") },
		func(c inputCall, b becomes) string {
			return storedAs(c, i18n.T(c.lang, "the TOTP secret of the vault item %s", b.name), b)
		},
	},
	"POST " + prefix + "vault/logins": {
		func(l i18n.Lang) string { return i18n.T(l, "Save a login") },
		func(c inputCall, b becomes) string {
			return storedAs(c, i18n.T(c.lang, "the password of a new vault item"), b)
		},
	},
}

// sectionName is a section of the settings as the console names it.
func sectionName(l i18n.Lang, section string) string {
	return cmp.Or(map[string]string{
		"general": i18n.T(l, "General"), "security": i18n.T(l, "Security"), "ssh": i18n.T(l, "SSH access"), "storage": i18n.T(l, "Storage"),
		"probe": i18n.T(l, "Probe locations"), "vault": i18n.T(l, "Vault"), "email": i18n.T(l, "Email"), "alerting": i18n.T(l, "Notification rules"),
	}[section], quoted(l, section))
}

// bodyText is a field of the body in words.
func bodyText(c inputCall, path string) string {
	text, _ := shownValue(in(c.body, path))
	return text
}

// inputUse is what becomes of the values r asks for, in the reader's language. t is what the call changes, if it is
// about something that is there.
func (s *Server) inputUse(c inputCall, t *InputTarget, r store.InputRequest) *InputUse {
	use := &InputUse{}
	name, goes := cmp.Or(bodyText(c, "name"), bodyText(c, "type")), going{}
	if t != nil {
		if goes = t.going; t.Kind != "vault" { // which is where the item goes, and not its name
			name = cmp.Or(t.Name, name)
		}
		use.Facts = slices.DeleteFunc(slices.Clone(t.Facts), func(f InputFact) bool { return !f.goes && f.New == "" })
	}
	if strings.HasPrefix(c.route.Path, prefix+"notification-channels") {
		var saved *store.NotificationChannel
		if t != nil && !t.Gone {
			id, _ := c.body["id"].(string)
			if x, ok := s.Auth.Store.Channel(cmp.Or(c.path["id"], id)); ok {
				saved = &x
			}
		}
		var facts []InputFact
		goes, facts = s.channelGoes(c, saved)
		for i, f := range facts {
			facts[i].Value, facts[i].New = plainAddresses(f.Value), plainAddresses(f.New)
		}
		facts = slices.DeleteFunc(facts, func(f InputFact) bool { return f.Value == "" && f.New == "" })
		use.Facts = append(facts, slices.DeleteFunc(use.Facts, func(f InputFact) bool { return f.leads })...) // what else it changes
	}
	use.Unencrypted = goes.clear
	use.Lookalike = slices.ContainsFunc(goes.servers, func(at string) bool { return lookalike(serverName(at)) })
	for _, f := range use.Facts {
		use.Given = use.Given || f.leads && f.New != ""
		use.Lookalike = use.Lookalike || f.leads && strings.Contains(f.Value+f.New, "xn--")
	}
	b := becomes{name: quoted(c.lang, name), to: quotedServers(c.lang, goes.servers), secret: asksSecret(r), itself: goes.itself, signs: goes.signs}
	b.several = len(r.Inputs) > 1 || !b.secret
	if w, ok := inputWords[c.route.Name()]; ok {
		use.Text = w.use(c, b)
	} else {
		use.Text = i18n.T(c.lang, "Sent in a request that %s wrote, which the details show.", r.AskerName)
	}
	return use
}

// inputSaid is the input that a refusal of the values is about: the one whose field it names, or the only one.
func inputSaid(found map[string][]string, msg string) string {
	var named []string
	for name, at := range found {
		if msg != "" && slices.ContainsFunc(at, func(place string) bool { return saysOf(msg, place) }) {
			named = append(named, name)
		}
	}
	if len(named) == 0 && len(found) == 1 {
		for name := range found {
			named = append(named, name)
		}
	}
	if len(named) != 1 {
		return ""
	}
	return strings.TrimSpace(named[0])
}
