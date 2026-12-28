package vault

import (
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
)

// What the alert chat is told of the items in collections: who did what to which item.

// didWords says that name did action to the item or items named what, via.
func didWords(lang i18n.Lang, action, name, what, via string) string {
	switch action {
	case "vault.item.create":
		return i18n.T(lang, "%s created vault item %s via %s", name, what, via)
	case "vault.item.update":
		return i18n.T(lang, "%s changed vault item %s via %s", name, what, via)
	case "vault.item.clone":
		return i18n.T(lang, "%s cloned vault item %s via %s", name, what, via)
	case "vault.item.trash":
		return i18n.T(lang, "%s moved vault item %s to the trash via %s", name, what, via)
	case "vault.item.restore":
		return i18n.T(lang, "%s restored vault item %s via %s", name, what, via)
	case "vault.item.purge":
		return i18n.T(lang, "%s deleted vault item %s for good via %s", name, what, via)
	case "vault.item.read":
		return i18n.T(lang, "%s read the secrets of vault item %s via %s", name, what, via)
	case "vault.item.use":
		return i18n.T(lang, "%s used vault item %s in a request via %s", name, what, via)
	case "vault.item.use_resumed":
		return i18n.T(lang, "%s resumed the use of vault item %s via %s", name, what, via)
	case "vault.item.totp":
		return i18n.T(lang, "%s read the TOTP code of vault item %s via %s", name, what, via)
	case "vault.passkey.create":
		return i18n.T(lang, "%s saved a passkey in vault item %s via %s", name, what, via)
	case "vault.passkey.delete":
		return i18n.T(lang, "%s deleted a passkey of vault item %s via %s", name, what, via)
	case "vault.attachment.upload":
		return i18n.T(lang, "%s attached a file to vault item %s via %s", name, what, via)
	case "vault.attachment.download":
		return i18n.T(lang, "%s downloaded a file of vault item %s via %s", name, what, via)
	case "vault.attachment.delete":
		return i18n.T(lang, "%s deleted a file of vault item %s via %s", name, what, via)
	}
	return i18n.T(lang, "%s performed %s on vault item %s via %s", name, action, what, via)
}

// didManyWords is didWords for the n items of a bulk action.
func didManyWords(lang i18n.Lang, action, name string, n int, via, list string) string {
	switch action {
	case "vault.item.update":
		return i18n.T(lang, "%s changed %d vault items via %s: %s", name, n, via, list)
	case "vault.item.trash":
		return i18n.T(lang, "%s moved %d vault items to the trash via %s: %s", name, n, via, list)
	case "vault.item.restore":
		return i18n.T(lang, "%s restored %d vault items via %s: %s", name, n, via, list)
	case "vault.item.purge":
		return i18n.T(lang, "%s deleted %d vault items for good via %s: %s", name, n, via, list)
	}
	return i18n.T(lang, "%s performed %s on %d vault items via %s: %s", name, action, n, via, list)
}

// lentWords says that name used fields of the item called what for a command, or a file, on a machine.
func lentWords(lang i18n.Lang, name string, fields []string, what string, to Place) string {
	if to.For == "a file" {
		return i18n.T(lang, "%s used the %s of vault item %s for a file on %s", name, fieldWords(lang, fields), what, to.Machine)
	}
	return i18n.T(lang, "%s used the %s of vault item %s for a command on %s", name, fieldWords(lang, fields), what, to.Machine)
}

// lentProgramWords says that name used fields of the item called what for a program on a computer of its own. What it
// calls the two stands in the log alone.
func lentProgramWords(lang i18n.Lang, name string, fields []string, what string) string {
	return i18n.T(lang, "%s used the %s of vault item %s on its own computer", name, fieldWords(lang, fields), what)
}

func fieldWords(lang i18n.Lang, fields []string) string {
	words := make([]string, len(fields))
	for i, f := range fields {
		words[i] = fieldWord(lang, f)
	}
	return strings.Join(words, ", ")
}

// fieldWord is a field of an item as a person reads it; one the item's people named keeps their name.
func fieldWord(lang i18n.Lang, field string) string {
	switch field {
	case "password":
		return i18n.T(lang, "password")
	case "username":
		return i18n.T(lang, "username")
	case "totp":
		return i18n.T(lang, "TOTP code")
	case "secret":
		return i18n.T(lang, "secret")
	case "private_key":
		return i18n.T(lang, "private key")
	}
	return field
}
