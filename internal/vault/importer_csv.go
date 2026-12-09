package vault

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"
)

// More managers' CSV exports, each read as Bitwarden's importer for it reads it. A column the importer
// has no place for is kept as a custom field (table.rest). Passbolt's is its "CSV (LastPass)" export,
// which Bitwarden reads as LastPass's.
const (
	FormatPassboltCSV  = "passbolt_csv" //nolint:gosec // G101: a format name
	FormatMSecureCSV   = "msecure_csv"
	FormatAviraCSV     = "avira_csv"
	FormatTrueKeyCSV   = "truekey_csv"
	FormatMykiCSV      = "myki_csv"
	FormatButtercupCSV = "buttercup_csv"
	FormatPadlockCSV   = "padlock_csv"
	FormatDelineaCSV   = "delinea_csv"
	FormatNetwrixCSV   = "netwrix_csv"
	FormatCodebookCSV  = "codebook_csv"
	FormatLogMeOnceCSV = "logmeonce_csv"
)

// uriNames are the names a column of an address goes by, as Bitwarden's importers know them.
var uriNames = []string{"url", "hyper link", "hyperlink", "link", "host", "hostname", "host name", "server", "address", "hyper ref",
	"href", "web", "website", "web site", "site", "web-site", "uri", "ort", "adresse"}

// ---- mSecure CSV, without a header: "name|id", type, folder, notes, then a cell for each field,
// "label|kind|value", the kind a number (2 an address, 7 a username, 8 a password, 9 a secure field,
// 12 a card's or an account's number)

var mSecureCell = regexp.MustCompile(`(?s)^([^|]*)\|(\d*)\|(.*)$`)

func parseMSecure(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, false)
	if err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if len(row) < 3 || !strings.Contains(row[0], "|") {
			continue
		}
		name, _, _ := strings.Cut(row[0], "|")
		kind := strings.TrimSpace(row[1])
		var r importRecord
		var card *Card
		switch kind {
		case "Login", "Web Logins":
			r = newLogin(name, "", "", "")
		case "Credit Card":
			r = newRecord(TypeCard, name)
			card = &Card{}
			r.in.Card = card
		default: // what Beacon has no type for: a note with its fields, named with its type
			r = newRecord(TypeNote, strings.TrimPrefix(kind+": "+strings.TrimSpace(name), ": "))
		}
		if len(row) > 3 {
			r.note(strings.ReplaceAll(row[3], `\n`, "\n"))
		}
		for _, cell := range row[min(4, len(row)):] {
			m := mSecureCell.FindStringSubmatch(cell)
			if m == nil {
				r.note(cell)
				continue
			}
			label, code, value := strings.TrimSpace(m[1]), m[2], m[3]
			v := strings.TrimSpace(value)
			l := r.in.Login
			switch {
			case v == "":
			case l != nil && (code == "2" || label == "Website" || label == "URL"):
				l.URIs = append(l.URIs, URI{URI: v})
			case l != nil && l.Username == nil && (code == "7" || label == "Username"):
				l.Username = &v
			case l != nil && l.Password == nil && (code == "8" || label == "Password"):
				l.Password = &value
			case card != nil && label == "Card Number" && card.Number == nil:
				card.Number = &v
			case card != nil && label == "Name on Card" && card.CardholderName == nil:
				card.CardholderName = &v
			case card != nil && label == "Security Code" && card.Code == nil:
				card.Code = &v
			case card != nil && label == "Expiration Date" && card.ExpMonth == nil && expiryOK(v):
				month, year := expiry(v)
				card.ExpMonth, card.ExpYear = &month, &year
			default:
				r.field(label, value, code == "8" || code == "9" || code == "12" || secretName(label))
			}
		}
		if f := strings.TrimSpace(row[2]); f != "Unassigned" {
			r.folder = folderPath(f)
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, nil, inputErr("the CSV has no mSecure records: \"name|id\", type, folder, notes and \"label|kind|value\" fields")
	}
	return out, nil, nil
}

// ---- Avira CSV: name,website,username,secondary_username,password

func parseAvira(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("website", "username", "password"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		username, second := t.get(row, "username"), t.get(row, "secondary_username")
		if strings.TrimSpace(username) == "" {
			username, second = second, ""
		}
		r := newLogin(t.get(row, "name"), username, t.get(row, "password"), "", t.get(row, "website"))
		r.field("Secondary username", second, false)
		t.rest(&r, row, "name", "website", "username", "secondary_username", "password")
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- True Key CSV: one header for every kind of item: a login's name, url, login, password and memo;
// a card's title, cardholder, number and expiryDate; a note's title and note or document_content

// trueKeyAside are True Key's columns of how it shows and fills an item.
var trueKeyAside = []string{"kind", "autologin", "favorite", "hexcolor", "protectedwithpassword", "subdomainonly", "type", "tk_export_version"}

func parseTrueKey(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("kind", "name|title"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		var r importRecord
		var used []string
		switch kind := strings.ToLower(strings.TrimSpace(t.get(row, "kind"))); kind {
		case "login":
			r = newLogin(t.get(row, "name"), t.get(row, "login"), t.get(row, "password"), "", t.get(row, "url"))
			r.note(t.get(row, "memo"))
			used = []string{"name", "login", "password", "url", "memo"}
		case "cc":
			r = newRecord(TypeCard, t.get(row, "title"))
			card := &Card{CardholderName: ptr(t.get(row, "cardholder")), Number: ptr(t.get(row, "number"))}
			if m, y := dateExpiry(t.get(row, "expirydate")); m != "" {
				card.ExpMonth, card.ExpYear = &m, &y
			}
			r.in.Card = card
			r.note(t.get(row, "note"))
			used = []string{"title", "cardholder", "number", "expirydate", "note"}
		default: // notes, and what Beacon has no type for: a note with the item's columns as fields
			r = newRecord(TypeNote, t.get(row, "title"))
			r.note(cmp.Or(t.get(row, "note"), t.get(row, "document_content")))
			used = []string{"title", "note", "document_content"}
		}
		r.favourite = strings.EqualFold(t.get(row, "favorite"), "true")
		t.rest(&r, row, append(used, trueKeyAside...)...)
		out = append(out, r)
	}
	return out, nil, nil
}

// dateExpiry reads a card's expiry, or the month and year of a date: 2030-06-30, or 2030-06-30T00:00:00Z.
func dateExpiry(s string) (month, year string) {
	s = strings.TrimSpace(s)
	if m, y := expiry(s); m != "" {
		return m, y
	}
	if len(s) >= len(time.DateOnly) {
		if d, err := time.Parse(time.DateOnly, s[:len(time.DateOnly)]); err == nil {
			return itoa(int(d.Month())), itoa(d.Year())
		}
	}
	return "", ""
}

// ---- Myki CSV: one file for each kind, told apart by its columns: accounts (url), two-factor codes
// (authToken), cards (cardNumber), identities (firstName), ID cards (idType) and notes (content)

func parseMyki(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("nickname"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		name := t.get(row, "nickname")
		var r importRecord
		var used []string
		switch {
		case t.has("url"):
			r = newLogin(name, t.get(row, "username"), t.get(row, "password"), t.get(row, "twofasecret"), t.get(row, "url"))
			used = []string{"url", "username", "password", "twofasecret"}
		case t.has("authtoken"):
			r = newLogin(name, "", "", t.get(row, "authtoken"))
			used = []string{"authtoken"}
		case t.has("cardnumber"):
			r = newRecord(TypeCard, name)
			r.in.Card = &Card{CardholderName: ptr(t.get(row, "cardname")), Number: ptr(t.get(row, "cardnumber")), Code: ptr(t.get(row, "cvv")),
				ExpMonth: ptr(strings.TrimLeft(t.get(row, "exp_month"), "0")), ExpYear: ptr(fullYear(t.get(row, "exp_year")))}
			used = []string{"cardname", "cardnumber", "cvv", "exp_month", "exp_year"}
		case t.has("firstname"):
			r = newRecord(TypeIdentity, name)
			r.in.Identity = &Identity{Title: ptr(t.get(row, "title")), FirstName: ptr(t.get(row, "firstname")), MiddleName: ptr(t.get(row, "middlename")),
				LastName: ptr(t.get(row, "lastname")), Email: ptr(t.get(row, "email")), Phone: ptr(t.get(row, "number")),
				Address1: ptr(t.get(row, "firstaddressline")), Address2: ptr(t.get(row, "secondaddressline")), City: ptr(t.get(row, "city")),
				Country: ptr(t.get(row, "country")), PostalCode: ptr(t.get(row, "zipcode"))}
			used = []string{"title", "firstname", "middlename", "lastname", "email", "number", "firstaddressline", "secondaddressline", "city", "country", "zipcode"}
		case t.has("idtype"):
			r = newRecord(TypeIdentity, name)
			first, middle, last := splitName(t.get(row, "idname"))
			id := &Identity{FirstName: ptr(first), MiddleName: ptr(middle), LastName: ptr(last), Country: ptr(t.get(row, "idcountry"))}
			switch kind, number := t.get(row, "idtype"), t.get(row, "idnumber"); kind {
			case "Passport":
				id.PassportNumber = ptr(number)
			case "Social Security":
				id.SSN = ptr(number)
			case "Driver's License":
				id.LicenseNumber = ptr(number)
			default:
				r.field(kind, number, true)
			}
			r.in.Identity = id
			used = []string{"idname", "idcountry", "idtype", "idnumber"}
		case t.has("content"):
			r = newRecord(TypeNote, name)
			r.note(t.get(row, "content"))
			used = []string{"content"}
		default:
			return nil, nil, inputErr("the CSV is not one of Myki's: accounts, two-factor codes, cards, identities, ID cards or notes")
		}
		r.note(t.get(row, "additionalinfo"))
		used = append(used, "nickname", "additionalinfo")
		if strings.EqualFold(strings.TrimSpace(t.get(row, "status")), "active") {
			used = append(used, "status") // what every item's is
		}
		t.rest(&r, row, used...)
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// fullYear is a card's year with its century: 30 is 2030.
func fullYear(y string) string {
	if y = strings.TrimSpace(y); len(y) == 2 && digitsOnly(y) == y {
		return "20" + y
	}
	return y
}

// ---- Buttercup CSV: !group_id,!group_name,title,username,password,URL,id, then the entries' other
// properties, each a column

func parseButtercup(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("!group_name", "title"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		known := []string{"!group_id", "!group_name", "!type", "title", "username", "password", "url", "note", "notes", "id"}
		totp := ""
		for i, h := range t.head { // a property holding an otpauth:// URI is the login's TOTP
			if v := strings.TrimSpace(row[min(i, len(row)-1)]); totp == "" && i < len(row) && strings.HasPrefix(v, "otpauth://") {
				totp = v
				known = append(known, strings.ToLower(strings.TrimSpace(h)))
			}
		}
		r := newLogin(t.get(row, "title"), t.get(row, "username"), t.get(row, "password"), totp, t.get(row, "url"))
		r.note(t.get(row, "note", "notes"))
		r.folder = folderPath(t.get(row, "!group_name"))
		t.rest(&r, row, known...)
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Padlock CSV: name,tags, then a column for each field name its records have

func parsePadlock(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if len(t.head) < 2 || !strings.EqualFold(strings.TrimSpace(t.head[0]), "name") || !strings.EqualFold(strings.TrimSpace(t.head[1]), "tags") {
		return nil, nil, inputErr("the CSV is not Padlock's: its first columns are name and tags")
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) || len(row) < 2 {
			continue
		}
		r := newLogin(row[0], "", "", "")
		l := r.in.Login
		for i := 2; i < len(row) && i < len(t.head); i++ {
			name, v := strings.ToLower(strings.TrimSpace(t.head[i])), row[i]
			switch {
			case strings.TrimSpace(v) == "":
			case l.Username == nil && slices.Contains(usernameNames, name):
				l.Username = ptr(strings.TrimSpace(v))
			case l.Password == nil && slices.Contains(passwordNames, name):
				l.Password = &v
			case len(l.URIs) == 0 && slices.Contains(uriNames, name):
				l.URIs = []URI{{URI: strings.TrimSpace(v)}}
			default:
				r.field(strings.TrimSpace(t.head[i]), v, secretName(name))
			}
		}
		if str(r.in.Name) == "" && len(l.URIs) > 0 {
			r = withName(r, l.URIs[0].URI)
		}
		if tag, _, _ := strings.Cut(row[1], ","); strings.TrimSpace(tag) != "" {
			r.folder = folderPath(tag)
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Delinea Secret Server CSV: "Secret Name", then the template's fields, each a column: a secret
// with a URL is a login (Username, Password, URL), any other a note; Folder and Notes

func parseDelinea(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("secret name"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		name := t.get(row, "secret name")
		var r importRecord
		used := []string{"secret name", "folder", "notes"}
		if strings.TrimSpace(t.get(row, "url")) != "" {
			r = newLogin(name, t.get(row, "username"), t.get(row, "password"), "", t.get(row, "url"))
			used = append(used, "username", "password", "url")
		} else {
			r = newRecord(TypeNote, name)
		}
		r.note(t.get(row, "notes"))
		r.folder = folderPath(t.get(row, "folder"))
		t.rest(&r, row, used...)
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Netwrix Password Secure CSV: columns separated by ;, named as Bitwarden's importer knows them
// (Beschreibung, Benutzername, Passwort…), each row at times quoted once more as a whole

var (
	netwrixFolder   = []string{"organisationseinheit", "organisational unit"}
	netwrixName     = []string{"beschreibung"}
	netwrixUsername = []string{"benutzername"}
	netwrixPassword = []string{"passwort"}
	netwrixURI      = []string{"internetseite", "internetadresse", "webseite", "webseite1", "website", "webmail", "web page", "url"}
	netwrixNotes    = []string{"informationen", "kommentare"}
	netwrixTOTP     = []string{"one-time passwort"}
)

func parseNetwrix(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTableSep(content, true, ';')
	if err != nil {
		return nil, nil, err
	}
	if len(t.head) == 1 && strings.Contains(t.head[0], ";") { // every row quoted as a whole: read inside
		lines := []string{t.head[0]}
		for _, row := range t.rows {
			lines = append(lines, row[0])
		}
		if t, err = readTableSep(strings.Join(lines, "\n"), true, ';'); err != nil {
			return nil, nil, err
		}
	}
	if err := t.need(strings.Join(netwrixName, "|")); err != nil {
		return nil, nil, err
	}
	first := func(row []string, names []string) string {
		for _, n := range names {
			if v := t.get(row, n); strings.TrimSpace(v) != "" {
				return v
			}
		}
		return ""
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		var uris []string
		for _, n := range netwrixURI {
			uris = append(uris, t.get(row, n))
		}
		r := newLogin(first(row, netwrixName), first(row, netwrixUsername), first(row, netwrixPassword), first(row, netwrixTOTP), uris...)
		r.note(first(row, netwrixNotes))
		r.folder = folderPath(first(row, netwrixFolder))
		t.rest(&r, row, slices.Concat(netwrixFolder, netwrixName, netwrixUsername, netwrixPassword, netwrixURI, netwrixNotes, netwrixTOTP)...)
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Codebook CSV: Entry,Category,Favorite,Username,Email,Password,TOTP,Website,Note, and its other
// fields (Phone, PIN, Account, Date…)

func parseCodebook(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("entry", "password"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		username, email := t.get(row, "username"), t.get(row, "email")
		used := []string{"entry", "category", "favorite", "username", "password", "totp", "website", "note"}
		if strings.TrimSpace(username) == "" {
			username = email
			used = append(used, "email")
		}
		r := newLogin(t.get(row, "entry"), username, t.get(row, "password"), t.get(row, "totp"), t.get(row, "website"))
		r.note(t.get(row, "note"))
		r.folder = folderPath(t.get(row, "category"))
		r.favourite = strings.EqualFold(t.get(row, "favorite"), "true")
		t.rest(&r, row, used...)
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- LogMeOnce CSV: name,url,username,password,group, and what else it writes

func parseLogMeOnce(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("name", "url", "username", "password", "group"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if strings.TrimSpace(t.get(row, "name")) == "" {
			continue // as Bitwarden's importer leaves them out
		}
		r := newLogin(t.get(row, "name"), t.get(row, "username"), t.get(row, "password"), "", t.get(row, "url"))
		r.folder = folderPath(t.get(row, "group"))
		t.rest(&r, row, "name", "url", "username", "password", "group")
		out = append(out, r)
	}
	return out, nil, nil
}
