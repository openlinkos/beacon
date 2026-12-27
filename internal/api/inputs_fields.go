package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/openlinkos/beacon/internal/channels"
)

// A secret a person fills in may stand only where the operation takes one: in a field that the API seals and
// never answers, and that no record holds. So nothing has to look for the value in what comes back, which would
// tell whoever plants a guess there whether it was right. openapi.yaml marks these fields, and only what it marks
// takes a secret: writeOnly, or x-secret where one schema serves a request and an answer, for every field of a
// free map, or, given as an object, for a field that is one beside other fields of these values.

// takesSecret reports whether a field of object with the schema s takes a secret.
func takesSecret(s, object map[string]any) bool {
	switch when := s["x-secret"].(type) {
	case bool:
		return when
	case map[string]any:
		for name, value := range when {
			if object[name] != value {
				return false
			}
		}
		return true
	}
	return s["writeOnly"] == true
}

// personsOwn reports whether a field takes the person's own password, which nobody asks them for: writeOnly, and
// said to be no secret an input request may ask for.
func personsOwn(s map[string]any) bool { return s["writeOnly"] == true && s["x-secret"] == false }

// formsOf are the schema v and those it is made of, whichever of them a value then has.
func formsOf(v any) []map[string]any {
	s, _ := v.(map[string]any)
	if s == nil {
		return nil
	}
	out := []map[string]any{s}
	for _, word := range []string{"allOf", "oneOf", "anyOf"} {
		for _, x := range sequence(s[word]) {
			out = append(out, formsOf(x)...)
		}
	}
	return out
}

// fieldOf are the schemas of the field name of an object that has the schemas forms.
func fieldOf(forms []map[string]any, name string) (out []map[string]any) {
	for _, s := range forms {
		fields, _ := s["properties"].(map[string]any)
		if x, ok := fields[name]; ok {
			out = append(out, formsOf(x)...)
		} else {
			out = append(out, formsOf(s["additionalProperties"])...)
		}
	}
	return out
}

// blank is a place of a body where a value goes, and what the operation says of it.
type blank struct {
	name, at string
	taken
}

// taken is what an operation makes of a field, and of every field in it.
type taken struct {
	secret      bool // it takes a secret
	own         bool // it takes the person's own password
	destination bool // it says where a secret goes (checkDestinations)
}

// blanksOf are the blanks of v, a body or a part of one at a place, which has the schemas forms.
func blanksOf(forms []map[string]any, v any, at string, as taken) (out []blank) {
	switch v := v.(type) {
	case []any:
		var items []map[string]any
		for _, s := range forms {
			items = append(items, formsOf(s["items"])...)
		}
		for i, x := range v {
			out = append(out, blanksOf(items, x, at+"["+strconv.Itoa(i)+"]", as)...)
		}
	case map[string]any:
		if name, is, _ := blankOf(v); is {
			return []blank{{name, at, as}}
		}
		for _, name := range slices.Sorted(maps.Keys(v)) {
			field := fieldOf(forms, name)
			out = append(out, blanksOf(field, v[name], placeOf(at, name), taken{
				secret:      as.secret || slices.ContainsFunc(field, func(s map[string]any) bool { return takesSecret(s, v) }),
				own:         as.own || slices.ContainsFunc(field, personsOwn),
				destination: as.destination || slices.ContainsFunc(field, isDestination),
			})...)
		}
	}
	return out
}

// secretFields names the fields of a body with the schema v that take a secret, in the order of their names.
func secretFields(v any) []string {
	var out []string
	add := func(name string) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	var walk func(v any, at string)
	field := func(x any, at string) {
		for _, s := range formsOf(x) {
			switch when := s["x-secret"].(type) {
			case map[string]any:
				var beside []string
				for _, name := range slices.Sorted(maps.Keys(when)) {
					beside = append(beside, fmt.Sprintf("%s %v", name, when[name]))
				}
				add(at + " (" + strings.Join(beside, ", ") + ")")
				return
			default:
				if !takesSecret(s, nil) {
					continue
				}
				if slices.Contains(schemaTypes(s), "object") {
					at += ".*"
				}
				add(at)
				return
			}
		}
		walk(x, at)
	}
	walk = func(v any, at string) {
		for _, s := range formsOf(v) {
			fields, _ := s["properties"].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(fields)) {
				field(fields[name], placeOf(at, name))
			}
			if s["items"] != nil {
				field(s["items"], at+"[]")
			}
			if s["additionalProperties"] != nil {
				field(s["additionalProperties"], at+".*")
			}
		}
	}
	walk(v, "")
	return out
}

// checkItemPlaces refuses a request that asks a person which item of the vault gives a value, and which field of it:
// whoever asks names it, and may link only what they may read.
func checkItemPlaces(found map[string][]string) error {
	for _, name := range slices.Sorted(maps.Keys(found)) {
		for _, at := range found[name] {
			for part := range strings.SplitSeq(at, ".") {
				if strings.EqualFold(part, "vault_item") || strings.EqualFold(part, "vault_fields") {
					return &InputProblem{http.StatusBadRequest, "input.not_secret_field",
						placeName(at) + " says which item of the vault gives the value, so it takes no secret; list_secrets (GET /api/v1/vault/items) lists those you may use or read"}
				}
			}
		}
	}
	return nil
}

// checkSecretPlaces refuses a request that asks for a secret where the operation takes none, and one that asks for
// the person's own password, whatever it says of it.
func checkSecretPlaces(o *Operation, in InputAsk) error {
	secret := map[string]bool{}
	for _, f := range in.Inputs {
		secret[f.Name] = f.Secret == nil || *f.Secret
	}
	for _, b := range blanksOf(formsOf(o.Body), any(in.Body), "", taken{}) {
		if b.own {
			return &InputProblem{http.StatusBadRequest, "input.not_secret_field", b.at + " is the person's own password, which nobody asks them for"}
		}
		if !secret[b.name] || b.secret {
			continue
		}
		takes := "it has no field for a secret"
		if fields := secretFields(o.Body); len(fields) > 0 {
			takes = "its fields for a secret are " + strings.Join(fields, ", ")
		}
		return &InputProblem{http.StatusBadRequest, "input.not_secret_field", fmt.Sprintf(
			"%s of %s can be read later, so it takes no secret; %s. Ask for a value that is no secret with secret: false", placeName(b.at), o.Name(), takes)}
	}
	return nil
}

// Where a secret goes is for whoever asks to say, in the body, where the person reads it beside what is there now. A
// person asked for it too would type what the label tells them to, and see that nowhere. openapi.yaml marks the fields
// with x-destination: true, that say where a secret is kept, to which server it is sent and what tells that server from
// another, and who reads it. Two more kinds of fields it cannot tell: a notification channel's, by its type, and the
// settings'.

func isDestination(s map[string]any) bool { return s["x-destination"] == true }

// plainSettings are the settings that say nothing of where a secret of the settings goes. Any other does, for all that
// is known here.
var plainSettings = map[string]bool{
	"email.username": true, "email.from": true, "email.from_name": true, "victoriametrics.username": true, "ssh.recordings_s3.bucket": true,
	"feishu.chat_id": true, "feishu.webhook_keyword": true, "pushover.retry": true, "pushover.expire": true,
}

// checkDestinations refuses a request for a secret that asks for where a secret goes as well. A field that is both,
// such as a webhook's address, may be asked for when no other secret goes with it.
func (s *Server) checkDestinations(o *Operation, c inputCall, in InputAsk) error {
	secret := map[string]bool{}
	for _, f := range in.Inputs {
		secret[f.Name] = f.Secret == nil || *f.Secret
	}
	blanks := blanksOf(formsOf(o.Body), any(in.Body), "", taken{})
	var sent []blank // the secrets that go somewhere
	for i, b := range blanks {
		setting, isSetting := strings.CutPrefix(b.at, "settings.")
		onlySigns := false
		switch {
		case strings.HasPrefix(o.Path, prefix+"notification-channels"):
			name := setting
			if !isSetting {
				if name, isSetting = strings.CutPrefix(b.at, "secrets."); !isSetting {
					break
				}
			}
			blanks[i].destination, onlySigns = channels.Destination(s.channelType(c), name)
		case strings.HasPrefix(o.Path, prefix+"settings") && isSetting:
			blanks[i].destination = !plainSettings[setting]
		}
		if secret[b.name] && !onlySigns {
			sent = append(sent, b)
		}
	}
	for _, b := range blanks {
		if b.destination && slices.ContainsFunc(sent, func(other blank) bool { return other.at != b.at }) {
			return &InputProblem{http.StatusBadRequest, "input.destination_blank", fmt.Sprintf(
				"%s of %s says where a secret goes or who reads it, so no person is asked for it with a secret: write it in the body, where they see it, or ask for the secret in a request of its own",
				placeName(b.at), o.Name())}
		}
	}
	return nil
}

// channelType is the type of the notification channel a call is about: the body's, or the saved one's.
func (s *Server) channelType(c inputCall) string {
	if typ, ok := c.body["type"].(string); ok {
		return typ
	}
	id, _ := c.body["id"].(string)
	x, _ := s.Auth.Store.Channel(cmp.Or(c.path["id"], id))
	return x.Type
}

// foldKey is a key as encoding/json compares it with a field's name where the two differ: without case, by
// Unicode's simple folding.
func foldKey(key string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for x := unicode.SimpleFold(r); x != r; x = unicode.SimpleFold(x) {
			least = min(least, x)
		}
		return least
	}, key)
}

// oneReading refuses a JSON document that two readers may read differently: with a key twice in one object, or
// with keys that only case or Unicode folding tells apart, from each other or from the name of a field in schema.
// The person would be shown the one, and the operation could take the other.
func oneReading(raw []byte, schema any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return readOnce(dec, formsOf(schema), "")
}

func ambiguous(at, key, other string) error {
	if key == other {
		return &InputProblem{http.StatusBadRequest, "input.ambiguous_key", fmt.Sprintf("%s has the key %s twice", placeName(at), strconv.QuoteToASCII(key))}
	}
	return &InputProblem{http.StatusBadRequest, "input.ambiguous_key", fmt.Sprintf("in %s the key %s is read as %s too; keep one, written as the operation has it",
		placeName(at), strconv.QuoteToASCII(key), strconv.QuoteToASCII(other))}
}

func readOnce(dec *json.Decoder, forms []map[string]any, at string) error {
	t, err := dec.Token()
	if err != nil {
		return errors.New("not JSON")
	}
	switch t {
	case json.Delim('['):
		var items []map[string]any
		for _, s := range forms {
			items = append(items, formsOf(s["items"])...)
		}
		for i := 0; dec.More(); i++ {
			if err := readOnce(dec, items, at+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
		}
	case json.Delim('{'):
		known := map[string]string{foldKey(blankKey): blankKey}
		for _, s := range forms {
			fields, _ := s["properties"].(map[string]any)
			for name := range fields {
				known[foldKey(name)] = name
			}
		}
		seen := map[string]string{}
		for dec.More() {
			k, err := dec.Token()
			key, isKey := k.(string)
			if err != nil || !isKey {
				return errors.New("not JSON")
			}
			folded := foldKey(key)
			if other, twice := seen[folded]; twice {
				return ambiguous(at, key, other)
			}
			if name, ok := known[folded]; ok && name != key {
				return ambiguous(at, key, name)
			}
			seen[folded] = key
			if err := readOnce(dec, fieldOf(forms, key), placeOf(at, key)); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = dec.Token()
	return err
}
