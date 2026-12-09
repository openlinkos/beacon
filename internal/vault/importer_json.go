package vault

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// More managers' JSON exports, each read as Bitwarden's importer for it reads it, the keys it has no
// place for kept as custom fields in the order the file gives them.
const (
	FormatPsonoJSON        = "psono_json"
	FormatPasswordBossJSON = "passwordboss_json"
	FormatPassmanJSON      = "passman_json"
)

// member is a key of a JSON object and its value.
type member struct {
	key   string
	value json.RawMessage
}

// members reads a JSON object's keys and values in the order it has them.
func members(raw json.RawMessage) ([]member, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	var out []member
	for dec.More() {
		t, err := dec.Token()
		key, isKey := t.(string)
		if err != nil || !isKey {
			return nil, false
		}
		var v json.RawMessage
		if dec.Decode(&v) != nil {
			return nil, false
		}
		out = append(out, member{key, v})
	}
	return out, true
}

// jsonText is a JSON value as text: a string as it is, a number or true or false as written, null
// nothing, and an array or object as its JSON.
func jsonText(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	if t := string(bytes.TrimSpace(v)); t != "null" {
		return t
	}
	return ""
}

// secret adds a hidden custom field, of several lines if need be: a key's lines stay together, out
// of the notes.
func (r *importRecord) secret(name, value string) {
	if strings.TrimSpace(value) != "" {
		r.in.Fields = append(r.in.Fields, Field{Name: strings.TrimSpace(name), Type: FieldHidden, Value: &value})
	}
}

// ---- Psono JSON: {"folders": [{"name", "items", "folders"}], "items": [...]}, each item's keys named
// after its type: website_password_title, website_password_url…

func parsePsono(content string) ([]importRecord, []ImportProblem, error) {
	type folder struct {
		Name    string            `json:"name"`
		Items   []json.RawMessage `json:"items"`
		Folders json.RawMessage   `json:"folders"`
	}
	var doc struct {
		Folders json.RawMessage   `json:"folders"`
		Items   []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(content), &doc); err != nil || doc.Folders == nil && doc.Items == nil {
		return nil, nil, inputErr("the file is not a Psono JSON export")
	}
	var out []importRecord
	var problems []ImportProblem
	n := 0
	read := func(items []json.RawMessage, path string) {
		for _, raw := range items {
			n++
			r, ok := psonoItem(raw)
			if !ok {
				problems = append(problems, ImportProblem{Record: n, Message: "the item is not readable"})
				continue
			}
			r.folder = path
			out = append(out, r)
		}
	}
	read(doc.Items, "")
	var walk func(raw json.RawMessage, path string, depth int)
	walk = func(raw json.RawMessage, path string, depth int) {
		var fs []folder
		if depth >= maxFolderDepth || json.Unmarshal(raw, &fs) != nil {
			return
		}
		for _, f := range fs {
			p := strings.TrimLeft(path+"/"+strings.ReplaceAll(strings.TrimSpace(f.Name), "/", "-"), "/")
			read(f.Items, p)
			walk(f.Folders, p, depth+1)
		}
	}
	walk(doc.Folders, "", 0)
	if len(out) == 0 && n > 0 {
		return nil, nil, inputErr("the file is not a Psono JSON export: none of its items has a type")
	}
	return out, problems, nil
}

// psonoItem is an item by its type: a website's password, an application's, a bookmark and a TOTP as
// logins; a note, environment variables, a GPG key and any other type as notes.
func psonoItem(raw json.RawMessage) (importRecord, bool) {
	ms, ok := members(raw)
	if !ok {
		return importRecord{}, false
	}
	vals := map[string]string{}
	for _, m := range ms {
		vals[m.key] = jsonText(m.value)
	}
	typ := vals["type"]
	if typ == "" {
		return importRecord{}, false
	}
	get := func(key string) string { return vals[typ+"_"+key] }
	title := cmp.Or(get("title"), vals["name"])
	used := []string{"type", "name", "create_date", "write_date", "title", "notes"}
	var r importRecord
	switch typ {
	case "website_password":
		r = newLogin(title, get("username"), get("password"), "", get("url"))
		used = append(used, "username", "password", "url", "autosubmit", "urlfilter")
	case "application_password":
		r = newLogin(title, get("username"), get("password"), "")
		used = append(used, "username", "password")
	case "bookmark":
		r = newLogin(title, "", "", "", get("url"))
		used = append(used, "url", "urlfilter")
	case "totp":
		r = newLogin(title, "", "", psonoTOTP(title, get("code"), get("period"), get("digits"), get("algorithm")))
		used = append(used, "code", "period", "digits", "algorithm")
	case "environment_variables":
		r = newRecord(TypeNote, title)
		var vars []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		for _, m := range ms {
			if m.key == typ+"_variables" && json.Unmarshal(m.value, &vars) == nil {
				for _, v := range vars {
					r.field(v.Key, v.Value, secretName(v.Key))
				}
			}
		}
		used = append(used, "variables")
	case "mail_gpg_own_key":
		r = newRecord(TypeNote, title)
		r.field("Name", get("name"), false)
		r.field("Email", get("email"), false)
		r.note(get("public"))
		r.secret("Private key", get("private"))
		used = append(used, "name", "email", "public", "private")
	default:
		r = newRecord(TypeNote, title)
	}
	r.note(get("notes"))
	// The other keys, without the type's prefix: website_password_url_filter is url_filter.
	for _, m := range ms {
		key := strings.TrimPrefix(m.key, typ+"_")
		if slices.Contains(used, key) || slices.Contains(used, m.key) {
			continue
		}
		v := jsonText(m.value)
		if v == "true" || v == "false" {
			if string(bytes.TrimSpace(m.value)) == v { // a JSON boolean
				r.in.Fields = append(r.in.Fields, Field{Name: key, Type: FieldBoolean, Value: ptr(v)})
				continue
			}
		}
		r.field(key, v, secretName(key))
	}
	r.noteIfEmpty()
	return r, true
}

// psonoTOTP is a TOTP's secret, as an otpauth:// URI when its period, digits or algorithm are not the
// usual ones.
func psonoTOTP(title, secret, period, digits, algorithm string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" || (period == "" || period == "30") && (digits == "" || digits == "6") && (algorithm == "" || strings.EqualFold(algorithm, "SHA1")) {
		return secret
	}
	q := url.Values{"secret": {secret}}
	if period != "" {
		q.Set("period", period)
	}
	if digits != "" {
		q.Set("digits", digits)
	}
	if algorithm != "" {
		q.Set("algorithm", strings.ToUpper(algorithm))
	}
	return "otpauth://totp/" + url.PathEscape(cmp.Or(title, "Psono")) + "?" + q.Encode()
}

// ---- Password Boss JSON: the current export, an array of items with their fields on them; or the
// older one, {"folders": [...], "items": [...]}, each item's fields under "identifiers"

// passwordBossOwn are the keys of the current export's items that every item has, read or of no use.
var passwordBossOwn = []string{"id", "itemType", "itemTypeName", "logoColor", "folder", "name", "notes", "customFields", "tags"}

func parsePasswordBoss(content string) ([]importRecord, []ImportProblem, error) {
	var flat []json.RawMessage
	if json.Unmarshal([]byte(content), &flat) == nil {
		var out []importRecord
		var problems []ImportProblem
		for i, raw := range flat {
			r, ok := passwordBossItem(raw)
			if !ok {
				problems = append(problems, ImportProblem{Record: i + 1, Message: "the item is not readable"})
				continue
			}
			out = append(out, r)
		}
		return out, problems, nil
	}
	var legacy struct {
		Folders []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"folders"`
		Items []struct {
			Name        string          `json:"name"`
			Type        string          `json:"type"`
			URL         string          `json:"login_url"`
			Folder      string          `json:"folder"`
			Identifiers json.RawMessage `json:"identifiers"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(content), &legacy) != nil || legacy.Items == nil {
		return nil, nil, inputErr("the file is not a Password Boss JSON export")
	}
	folders := map[string]string{}
	for _, f := range legacy.Folders {
		folders[f.ID] = f.Name
	}
	var out []importRecord
	for _, it := range legacy.Items {
		ms, ok := members(it.Identifiers)
		if !ok {
			continue // an item without its fields, which Bitwarden leaves out too
		}
		var r importRecord
		var card *Card
		if it.Type == "CreditCard" {
			r = newRecord(TypeCard, it.Name)
			card = &Card{}
			r.in.Card = card
		} else {
			r = newLogin(it.Name, "", "", "", it.URL)
		}
		for _, m := range ms {
			v := jsonText(m.value)
			l := r.in.Login
			switch k := m.key; {
			case strings.TrimSpace(v) == "", k == "ignoreItemInSecurityScore":
			case k == "notes":
				r.note(strings.NewReplacer(`\r\n`, "\n", `\n`, "\n").Replace(v))
			case k == "custom_fields":
				passwordBossCustom(&r, m.value)
			case card != nil && k == "cardNumber":
				card.Number = &v
			case card != nil && k == "nameOnCard":
				card.CardholderName = &v
			case card != nil && k == "security_code":
				card.Code = &v
			case card != nil && k == "expires" && dateOK(v):
				month, year := dateExpiry(v)
				card.ExpMonth, card.ExpYear = &month, &year
			case card != nil && k == "cardType":
			case l != nil && (k == "username" || k == "email") && l.Username == nil:
				l.Username = ptr(strings.TrimSpace(v))
			case l != nil && k == "password" && l.Password == nil:
				l.Password = &v
			case l != nil && k == "totp" && l.TOTP == nil:
				l.TOTP = ptr(strings.TrimSpace(v))
			case l != nil && len(l.URIs) == 0 && slices.Contains(uriNames, k):
				l.URIs = []URI{{URI: strings.TrimSpace(v)}}
			default:
				r.field(k, v, secretName(k))
			}
		}
		r.folder = folderPath(folders[it.Folder])
		r.noteIfEmpty()
		out = append(out, r)
	}
	if len(out) == 0 && len(legacy.Items) > 0 {
		return nil, nil, inputErr("the file is not a Password Boss JSON export: none of its items has identifiers")
	}
	return out, nil, nil
}

// passwordBossItem is an item of the current export: a card when Password Boss calls it one, else a
// login, which without a username, password or address is a note.
func passwordBossItem(raw json.RawMessage) (importRecord, bool) {
	ms, ok := members(raw)
	if !ok {
		return importRecord{}, false
	}
	vals := map[string]string{}
	for _, m := range ms {
		vals[m.key] = jsonText(m.value)
	}
	var r importRecord
	used := slices.Clone(passwordBossOwn)
	if vals["itemTypeName"] == "CreditCard" {
		r = newRecord(TypeCard, vals["name"])
		card := &Card{Number: ptr(vals["cardNumber"]), CardholderName: ptr(vals["nameOnCard"]), Code: ptr(vals["securityCode"])}
		if month, year := dateExpiry(vals["expirationDate"]); month != "" {
			card.ExpMonth, card.ExpYear = &month, &year
		}
		r.in.Card = card
		r.field("Issuing Bank", vals["issuingBank"], false)
		r.field("Issue Date", vals["issueDate"], false)
		r.field("PIN", vals["pin"], true)
		used = append(used, "cardNumber", "nameOnCard", "securityCode", "expirationDate", "cardType", "issuingBank", "issueDate", "pin")
	} else {
		username := vals["username"]
		used = append(used, "url", "username", "password", "totp")
		if strings.TrimSpace(username) == "" {
			username = vals["email"]
			used = append(used, "email")
		}
		r = newLogin(vals["name"], username, vals["password"], vals["totp"], vals["url"])
	}
	r.note(vals["notes"])
	for _, m := range ms {
		switch {
		case m.key == "customFields":
			passwordBossCustom(&r, m.value)
		case m.key == "tags":
			var tags []string
			if json.Unmarshal(m.value, &tags) == nil {
				r.field("Tags", strings.Join(tags, ", "), false)
			}
		case !slices.Contains(used, m.key):
			r.field(m.key, jsonText(m.value), secretName(m.key))
		}
	}
	r.folder = folderPath(vals["folder"])
	r.noteIfEmpty()
	return r, true
}

// passwordBossCustom adds an item's custom fields, [{"name", "value"}].
func passwordBossCustom(r *importRecord, raw json.RawMessage) {
	var fs []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw, &fs) == nil {
		for _, f := range fs {
			r.field(f.Name, jsonText(f.Value), secretName(f.Name))
		}
	}
}

// ---- Passman (Nextcloud) JSON: an array of credentials, each with its label, username, email,
// password, url, description, otp, tags and custom fields

func parsePassman(content string) ([]importRecord, []ImportProblem, error) {
	var creds []struct {
		Label       string `json:"label"`
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		URL         string `json:"url"`
		Description string `json:"description"`
		OTP         *struct {
			Secret string `json:"secret"`
		} `json:"otp"`
		Tags []struct {
			Text string `json:"text"`
		} `json:"tags"`
		CustomFields []struct {
			Label     string          `json:"label"`
			Value     json.RawMessage `json:"value"`
			FieldType string          `json:"field_type"`
		} `json:"custom_fields"`
	}
	if err := json.Unmarshal([]byte(content), &creds); err != nil || len(creds) == 0 {
		return nil, nil, inputErr("the file is not a Passman JSON export")
	}
	var out []importRecord
	var problems []ImportProblem
	for i, c := range creds {
		username, email := c.Username, c.Email
		if strings.TrimSpace(username) == "" {
			username, email = email, ""
		}
		totp := ""
		if c.OTP != nil {
			totp = c.OTP.Secret
		}
		r := newLogin(c.Label, username, c.Password, totp, c.URL)
		r.field("Email", email, false)
		r.note(c.Description)
		for _, f := range c.CustomFields {
			switch f.FieldType {
			case "text", "password":
				r.field(f.Label, jsonText(f.Value), f.FieldType == "password")
			case "file":
				problems = append(problems, ImportProblem{Record: i + 1, Name: c.Label, Message: "a file in Passman stays in Passman: " + f.Label})
			}
		}
		if len(c.Tags) > 0 {
			r.folder = folderPath(c.Tags[0].Text)
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, problems, nil
}

// dateOK reports whether s is a card's expiry or a date.
func dateOK(s string) bool {
	m, _ := dateExpiry(s)
	return m != ""
}
