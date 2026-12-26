package api

import (
	"cmp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// What the person who fills a request in reads first is what becomes of the value, in their language: the call itself,
// which the agent wrote, is in the details. The operations that take a secret are few and marked (inputs_fields.go),
// and each has its words here (TestInputWords); any other is said by its summary in the API's description.

// InputUse is what becomes of the values: a sentence, and the addresses they go to with what tells that server from
// another, as they are and as the call makes them, which whoever asks may have chosen.
type InputUse struct {
	Text  string      `json:"text"`
	Facts []InputFact `json:"facts,omitempty"`
}

// inputWord is what an operation that takes a secret does, as a name, and what becomes of the value.
type inputWord struct {
	summary func(i18n.Lang) string
	use     func(c inputCall, name string, several bool) string // name: the object's; several: more values than the secret
}

func summaryOf(o *Operation, lang i18n.Lang) string {
	if w, ok := inputWords[o.Name()]; ok {
		return w.summary(lang)
	}
	return o.Summary
}

var inputWords = map[string]inputWord{
	"POST " + prefix + "notification-channels": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a notification channel") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Saved in the new notification channel %s.", name)
		},
	},
	"PUT " + prefix + "notification-channels/{id}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a notification channel") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Saved in the notification channel %s.", name)
		},
	},
	"POST " + prefix + "notification-channels/test": {
		func(l i18n.Lang) string { return i18n.T(l, "Test a notification channel") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Used once for a test message to the notification channel %s, and not kept.", name)
		},
	},
	"POST " + prefix + "settings/alerting/test": {
		func(l i18n.Lang) string { return i18n.T(l, "Test a notification channel") },
		func(c inputCall, _ string, _ bool) string {
			to, _ := c.body["channel"].(string)
			if words := map[string]string{"pushover": "Pushover", "bark": "Bark", "feishu_app": i18n.T(c.lang, "Feishu"), "feishu_group_bot": i18n.T(c.lang, "Feishu")}[to]; words != "" {
				to = words
			}
			return i18n.T(c.lang, "Used once for a test message to %s, and not kept.", to)
		},
	},
	"PATCH " + prefix + "settings/{section}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change the system settings") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Saved in the system settings, under %s.", sectionName(c.lang, name))
		},
	},
	"PUT " + prefix + "settings": {
		func(l i18n.Lang) string { return i18n.T(l, "Change the system settings") },
		func(c inputCall, _ string, _ bool) string { return i18n.T(c.lang, "Saved in the system settings.") },
	},
	"PUT " + prefix + "agents/{name}/callback": {
		func(l i18n.Lang) string { return i18n.T(l, "Set an agent's callback") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Kept as the signing secret of the callback of agent %s.", name)
		},
	},
	"PUT " + prefix + "databases/{name}/accounts/{account}/login": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a database's login") },
		func(c inputCall, name string, several bool) string {
			if several {
				return i18n.T(c.lang, "Kept as the login of account %s of database %s.", c.path["account"], name)
			}
			return i18n.T(c.lang, "Kept as the password of account %s of database %s.", c.path["account"], name)
		},
	},
	"PUT " + prefix + "machines/{name}/accounts/{account}/login": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a device's login") },
		func(c inputCall, name string, several bool) string {
			if several {
				return i18n.T(c.lang, "Kept as the login of account %s on machine %s.", c.path["account"], name)
			}
			return i18n.T(c.lang, "Kept as the password of account %s on machine %s.", c.path["account"], name)
		},
	},
	"POST " + prefix + "machines/{name}/setup": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a machine up") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Used once to sign in to machine %s and set it up, and not kept.", name)
		},
	},
	"POST " + prefix + "kubernetes/clusters": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a Kubernetes cluster") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Kept as the credential of the new cluster %s.", name)
		},
	},
	"PATCH " + prefix + "kubernetes/clusters/{name}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a Kubernetes cluster") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Kept as the credential of cluster %s.", name)
		},
	},
	"POST " + prefix + "vault/items": {
		func(l i18n.Lang) string { return i18n.T(l, "Add a vault item") },
		func(c inputCall, _ string, _ bool) string {
			item := cmp.Or(bodyText(c, "name"), i18n.T(c.lang, "Item"))
			if len(textsOf(c.body["collection_ids"])) == 0 {
				return i18n.T(c.lang, "Stored in the vault item %s in your personal vault.", item)
			}
			return i18n.T(c.lang, "Stored in the vault item %s in %s, where whoever can view the item can read it.", item, c.place)
		},
	},
	"PATCH " + prefix + "vault/items/{id}": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a vault item") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Stored in the vault item %s in %s, where whoever can view the item can read it.", name, c.place)
		},
	},
	"PUT " + prefix + "vault/items/{id}/password": {
		func(l i18n.Lang) string { return i18n.T(l, "Change a vault item's password") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Kept as the password of the vault item %s in %s, where whoever can view the item can read it.", name, c.place)
		},
	},
	"PUT " + prefix + "vault/items/{id}/totp": {
		func(l i18n.Lang) string { return i18n.T(l, "Set a vault item's TOTP secret") },
		func(c inputCall, name string, _ bool) string {
			return i18n.T(c.lang, "Kept as the TOTP secret of the vault item %s in %s, where whoever can view the item can read it.", name, c.place)
		},
	},
	"POST " + prefix + "vault/logins": {
		func(l i18n.Lang) string { return i18n.T(l, "Save a login") },
		func(c inputCall, _ string, _ bool) string {
			return i18n.T(c.lang, "Kept as the password of a new login for %s in your personal vault.", bodyText(c, "uri"))
		},
	},
}

// sectionName is a section of the settings as the console names it.
func sectionName(l i18n.Lang, section string) string {
	return cmp.Or(map[string]string{
		"general": i18n.T(l, "General"), "security": i18n.T(l, "Security"), "ssh": i18n.T(l, "SSH access"), "storage": i18n.T(l, "Storage"),
		"probe": i18n.T(l, "Probe locations"), "vault": i18n.T(l, "Vault"), "email": i18n.T(l, "Email"), "alerting": i18n.T(l, "Notification rules"),
	}[section], section)
}

// bodyText is a field of the body in words.
func bodyText(c inputCall, path string) string {
	text, _ := shownValue(in(c.body, path))
	return store.CleanText(text, maxInputLabel, false)
}

// inputUse is what becomes of the values r asks for, in the reader's language. t is what the call changes, if it is
// about something that is there.
func inputUse(c inputCall, t *InputTarget, r store.InputRequest) *InputUse {
	use := &InputUse{}
	name := cmp.Or(bodyText(c, "name"), bodyText(c, "type"))
	if t != nil {
		name, c.place = cmp.Or(t.Name, name), t.place
		use.Facts = slices.DeleteFunc(slices.Clone(t.Facts), func(f InputFact) bool { return !f.goes && f.New == "" })
	} else {
		use.Facts = newAddresses(c)
	}
	if w, ok := inputWords[c.route.Name()]; ok {
		use.Text = w.use(c, store.CleanText(name, maxInputLabel, false), len(r.Inputs) > 1)
	} else {
		use.Text = i18n.T(c.lang, "Sent in a request that %s wrote, which the details show.", r.AskerName)
	}
	return use
}

// newAddresses are the addresses the body gives what it adds, which the values go to.
func newAddresses(c inputCall) (out []InputFact) {
	add := func(label string, v any) {
		if _, blank, _ := blankOf(asObject(v)); blank {
			return
		}
		if text, ok := shownValue(v); ok && text != "" {
			out = append(out, InputFact{Label: label, Value: text})
		}
	}
	add(i18n.T(c.lang, "API server"), c.body["server"])
	for _, f := range channels.Providers[bodyText(c, "type")] {
		if f.Kind == "url" {
			add(i18n.T(c.lang, "Address"), cmp.Or(in(c.body, "settings."+f.Name), in(c.body, "secrets."+f.Name)))
		}
	}
	return out
}

func asObject(v any) map[string]any { m, _ := v.(map[string]any); return m }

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
