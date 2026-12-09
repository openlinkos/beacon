package vault

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The other password managers' exports, read as Bitwarden's importers read them (github.com/bitwarden/clients,
// libs/importer), which are the reference for their columns. Proton Pass's CSV, which Bitwarden does not
// read, follows Proton's own exporter.
const (
	FormatLastPassCSV  = "lastpass_csv"
	FormatAppleCSV     = "apple_csv" // Apple Passwords, and Safari
	FormatDashlaneCSV  = "dashlane_csv"
	FormatProtonCSV    = "protonpass_csv"
	FormatProtonJSON   = "protonpass_json"
	FormatNordPassCSV  = "nordpass_csv" //nolint:gosec // G101: a format name
	FormatKeeperCSV    = "keeper_csv"
	FormatKeePassXCCSV = "keepassxc_csv" //nolint:gosec // G101: a format name
	FormatEnpassJSON   = "enpass_json"
	FormatRoboFormCSV  = "roboform_csv"
	FormatZohoVaultCSV = "zohovault_csv"
)

// table is a CSV file: its rows and, unless it has none, its header's columns by lower-case name.
type table struct {
	col  map[string]int
	head []string // the header as written
	rows [][]string
}

func readTable(content string, header bool) (table, error) {
	return readTableSep(content, header, ',')
}

// readTableSep reads a file whose columns sep separates.
func readTableSep(content string, header bool, sep rune) (table, error) {
	cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(content, "\ufeff")))
	cr.Comma = sep
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	rows, err := cr.ReadAll()
	if err != nil || len(rows) == 0 {
		return table{}, inputErr("the file is not CSV")
	}
	t := table{col: map[string]int{}, rows: rows}
	if header {
		for i, h := range rows[0] {
			name := strings.ToLower(strings.TrimSpace(h))
			if _, seen := t.col[name]; !seen {
				t.col[name] = i
			}
		}
		t.head, t.rows = rows[0], rows[1:]
	}
	return t, nil
}

// rest keeps the row's cells in the columns not known, in their order, as custom fields, hidden when
// the column's name says it holds a secret: a column Beacon has no place for is not dropped.
func (t table) rest(r *importRecord, row []string, known ...string) {
	for i, h := range t.head {
		name := strings.ToLower(strings.TrimSpace(h))
		if i < len(row) && t.col[name] == i && name != "" && !slices.Contains(known, name) {
			r.field(strings.TrimSpace(h), row[i], secretName(name))
		}
	}
}

// secretName reports whether a field's name says it holds a secret: one of Bitwarden's names for a
// password, or a name with a word such as password, secret, PIN, TOTP or private in it.
func secretName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if slices.Contains(passwordNames, n) {
		return true
	}
	for _, w := range strings.FieldsFunc(n, func(r rune) bool { return r == ' ' || r == '_' || r == '-' || r == '.' }) {
		if slices.Contains([]string{"password", "passwort", "pass", "pwd", "secret", "passphrase", "pin", "cvv", "cvc", "totp", "otp", "private"}, w) {
			return true
		}
	}
	return false
}

// need says which column a file of the format lacks; each entry may name alternatives, "a|b".
func (t table) need(names ...string) error {
	for _, n := range names {
		found := false
		for _, alt := range strings.Split(n, "|") {
			if _, ok := t.col[alt]; ok {
				found = true
			}
		}
		if !found {
			return inputErr("the CSV has no " + strings.ReplaceAll(n, "|", " or ") + " column; is it the right format?")
		}
	}
	return nil
}

// get is the first of the named columns the file has, in row.
func (t table) get(row []string, names ...string) string {
	for _, n := range names {
		if i, ok := t.col[n]; ok {
			if i < len(row) {
				return row[i]
			}
			return ""
		}
	}
	return ""
}

func (t table) has(name string) bool {
	_, ok := t.col[name]
	return ok
}

// blank reports whether every cell of row is empty: a line a spreadsheet left.
func blank(row []string) bool {
	return !slices.ContainsFunc(row, func(c string) bool { return strings.TrimSpace(c) != "" })
}

// ---- building records

// newLogin is a login record named name, or after its address's host when it has no name.
func newLogin(name, username, password, totp string, uris ...string) importRecord {
	l := &Login{Username: ptr(strings.TrimSpace(username)), Password: ptr(password), TOTP: ptr(strings.TrimSpace(totp))}
	for _, u := range uris {
		if u = strings.TrimSpace(u); u != "" && u != "http://" && u != "https://" {
			l.URIs = append(l.URIs, URI{URI: u})
		}
	}
	if strings.TrimSpace(name) == "" && len(l.URIs) > 0 {
		name = l.URIs[0].URI
		if u, err := url.Parse(name); err == nil && u.Hostname() != "" {
			name = u.Hostname()
		}
	}
	r := newRecord(TypeLogin, name)
	r.in.Login = l
	return r
}

// noteIfEmpty makes a login without a username, a password or an address a secure note, as Bitwarden does.
func (r *importRecord) noteIfEmpty() {
	if l := r.in.Login; r.in.Type == TypeLogin && (l == nil || str(l.Username) == "" && str(l.Password) == "" && len(l.URIs) == 0 && str(l.TOTP) == "") {
		r.in.Type, r.in.Login = TypeNote, nil
	}
}

// field adds a custom field; a value too long or of several lines goes to the notes instead, as
// Bitwarden's importers put it, except a hidden one, which stays a hidden field as long as a field's
// value may be (5000 bytes), out of plain sight.
func (r *importRecord) field(name, value string, hidden bool) {
	name = strings.TrimSpace(name)
	if strings.TrimSpace(value) == "" {
		return
	}
	if hidden && utf8.RuneCountInString(name) <= 200 && textOK(value, 5000) {
		r.secret(name, value) // a secret stays hidden, of as many lines as it has, rather than in the notes
		return
	}
	if utf8.RuneCountInString(value) > 200 || strings.ContainsAny(strings.TrimSpace(value), "\r\n") || utf8.RuneCountInString(name) > 200 {
		r.note(name + ": " + value)
		return
	}
	typ := FieldText
	if hidden {
		typ = FieldHidden
	}
	v := value
	r.in.Fields = append(r.in.Fields, Field{Name: name, Type: typ, Value: &v})
}

// note adds a line to the record's notes.
func (r *importRecord) note(line string) {
	if line = strings.TrimRight(line, " \r\n"); line == "" {
		return
	}
	if n := str(r.in.Notes); n != "" {
		line = strings.TrimRight(n, "\r\n") + "\n" + line
	}
	r.in.Notes = &line
}

// folderPath is a folder's name with \ as well as / between its levels, without a leading /.
func folderPath(name string) string {
	return strings.TrimLeft(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"), "/")
}

var monthNames = []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}

var expiryRE = regexp.MustCompile(`^0?(\d{1,2})\s*[/-]\s*(\d{2}|\d{4})$`)

// expiry reads a card's expiry: MM/YY, MM/YYYY, MM-YYYY, MMYYYY, YYYY-MM or a month's name and a year ("June,2020").
func expiry(s string) (month, year string) {
	s = strings.TrimSpace(s)
	if len(s) == 6 && digitsOnly(s) == s { // MMYYYY
		s = s[:2] + "/" + s[2:]
	}
	if y, m, ok := strings.Cut(s, "-"); ok && len(y) == 4 && len(m) <= 2 { // YYYY-MM
		s = m + "/" + y
	}
	if name, y, ok := strings.Cut(s, ","); ok {
		if i := slices.Index(monthNames, strings.ToLower(strings.TrimSpace(name))); i >= 0 && strings.TrimSpace(y) != "" {
			return strconv.Itoa(i + 1), strings.TrimSpace(y)
		}
		return "", ""
	}
	m := expiryRE.FindStringSubmatch(s)
	if m == nil {
		return "", ""
	}
	if n, _ := strconv.Atoi(m[1]); n < 1 || n > 12 {
		return "", ""
	}
	month, year = strings.TrimLeft(m[1], "0"), m[2]
	if len(year) == 2 {
		year = "20" + year
	}
	return month, year
}

// splitName is a full name's first, middle and last names.
func splitName(full string) (first, middle, last string) {
	parts := strings.Fields(full)
	switch len(parts) {
	case 0:
	case 1:
		first = parts[0]
	case 2:
		first, last = parts[0], parts[1]
	default:
		first, middle, last = parts[0], strings.Join(parts[1:len(parts)-1], " "), parts[len(parts)-1]
	}
	return first, middle, last
}

// ---- LastPass CSV: url,username,password,totp,extra,name,grouping,fav

// LastPass's secure notes of a known kind hold "key:value" lines after "NoteType:...", the free text after
// "Notes:".
var (
	lastPassCard = map[string]func(*Card, string){
		"Number":        func(c *Card, v string) { c.Number = ptr(v) },
		"Name on Card":  func(c *Card, v string) { c.CardholderName = ptr(v) },
		"Security Code": func(c *Card, v string) { c.Code = ptr(v) },
		"Expiration Date": func(c *Card, v string) {
			m, y := expiry(v)
			c.ExpMonth, c.ExpYear = ptr(m), ptr(y)
		},
	}
	lastPassAddress = map[string]func(*Identity, string){
		"Title":             func(i *Identity, v string) { i.Title = ptr(v) },
		"First Name":        func(i *Identity, v string) { i.FirstName = ptr(v) },
		"Middle Name":       func(i *Identity, v string) { i.MiddleName = ptr(v) },
		"Last Name":         func(i *Identity, v string) { i.LastName = ptr(v) },
		"Company":           func(i *Identity, v string) { i.Company = ptr(v) },
		"Address 1":         func(i *Identity, v string) { i.Address1 = ptr(v) },
		"Address 2":         func(i *Identity, v string) { i.Address2 = ptr(v) },
		"Address 3":         func(i *Identity, v string) { i.Address3 = ptr(v) },
		"City / Town":       func(i *Identity, v string) { i.City = ptr(v) },
		"State":             func(i *Identity, v string) { i.State = ptr(v) },
		"Zip / Postal Code": func(i *Identity, v string) { i.PostalCode = ptr(v) },
		"Country":           func(i *Identity, v string) { i.Country = ptr(v) },
		"Email Address":     func(i *Identity, v string) { i.Email = ptr(v) },
		"Username":          func(i *Identity, v string) { i.Username = ptr(v) },
	}
)

func parseLastPass(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("url", "name", "extra"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		var r importRecord
		extra := t.get(row, "extra")
		if t.get(row, "url") == "http://sn" {
			r = lastPassNote(t.get(row, "name"), extra)
		} else {
			r = newLogin(t.get(row, "name"), t.get(row, "username"), t.get(row, "password"), t.get(row, "totp"), t.get(row, "url"))
			r.in.Notes = ptr(extra)
		}
		if g := t.get(row, "grouping"); g != "(none)" {
			r.folder = folderPath(g)
		}
		r.favourite = t.get(row, "fav") == "1"
		out = append(out, r)
	}
	return out, nil, nil
}

func lastPassNote(name, extra string) importRecord {
	lines := strings.Split(strings.ReplaceAll(extra, "\r\n", "\n"), "\n")
	kind := ""
	if k, v, ok := strings.Cut(lines[0], ":"); ok && k == "NoteType" {
		kind = v
	}
	if kind != "Credit Card" && kind != "Address" {
		r := newRecord(TypeNote, name)
		r.in.Notes = ptr(extra)
		return r
	}
	r := newRecord(TypeCard, name)
	card, identity := &Card{}, &Identity{}
	if kind == "Address" {
		r = newRecord(TypeIdentity, name)
	}
	for i := 1; i < len(lines); i++ {
		key, value, ok := strings.Cut(lines[i], ":")
		if !ok || key == "" {
			continue
		}
		if key == "Notes" {
			r.note(strings.Join(append([]string{value}, lines[i+1:]...), "\n"))
			break
		}
		if value == "" || value == "," {
			continue
		}
		if set, ok := lastPassCard[key]; ok && kind == "Credit Card" {
			set(card, value)
		} else if set, ok := lastPassAddress[key]; ok && kind == "Address" {
			set(identity, value)
		} else {
			r.field(key, value, false)
		}
	}
	r.in.Card, r.in.Identity = card, identity
	return r
}

// ---- Apple Passwords and Safari CSV: Title,URL,Username,Password,Notes,OTPAuth

func parseApple(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("title", "url", "username", "password"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		r := newLogin(t.get(row, "title"), t.get(row, "username"), t.get(row, "password"), t.get(row, "otpauth"), t.get(row, "url"))
		r.in.Notes = ptr(t.get(row, "notes"))
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Dashlane's CSV export: a zip of credentials.csv, securenotes.csv, payments.csv, ids.csv and
// personalInfo.csv, each read by its columns as Bitwarden reads them; or one of those files alone.

func parseDashlane(content string) ([]importRecord, []ImportProblem, error) {
	files, isZip, err := zipped(content, func(n string) bool { return strings.HasSuffix(strings.ToLower(n), ".csv") })
	if err != nil || !isZip {
		if err != nil {
			return nil, nil, err
		}
		return parseDashlaneCSV(content)
	}
	var out []importRecord
	var problems []ImportProblem
	for _, name := range slices.Sorted(maps.Keys(files)) {
		recs, _, err := parseDashlaneCSV(string(files[name]))
		if err != nil {
			problems = append(problems, ImportProblem{Name: path.Base(name), Message: "not one of Dashlane's files that Beacon reads"})
			continue
		}
		out = append(out, recs...)
	}
	if len(problems) == len(files) {
		return nil, nil, inputErr("the zip file holds none of Dashlane's CSV files")
	}
	return out, problems, nil
}

func parseDashlaneCSV(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	var read func(t table, row []string) importRecord
	switch {
	case t.need("username", "title", "password", "url") == nil:
		read = dashlaneCredential
	case t.need("cc_number", "type") == nil:
		read = dashlanePayment
	case t.need("number", "type", "issue_date") == nil:
		read = dashlaneID
	case t.need("first_name", "item_name") == nil:
		read = dashlanePersonal
	case t.need("title", "note") == nil:
		read = func(t table, row []string) importRecord {
			r := newRecord(TypeNote, t.get(row, "title"))
			r.in.Notes = ptr(t.get(row, "note"))
			return r
		}
	default:
		return nil, nil, inputErr("the CSV is not one of Dashlane's: export from Dashlane as CSV and import the zip, or one of its files")
	}
	var out []importRecord
	for _, row := range t.rows {
		if !blank(row) {
			out = append(out, read(t, row))
		}
	}
	return out, nil, nil
}

// dashlanePayment is a row of payments.csv: a card, or a bank account as a note with its numbers hidden.
func dashlanePayment(t table, row []string) importRecord {
	name := cmp.Or(t.get(row, "account_name"), t.get(row, "name"))
	if t.get(row, "type") != "credit_card" {
		r := newRecord(TypeNote, cmp.Or(name, t.get(row, "issuing_bank")))
		r.field("Account holder", t.get(row, "account_holder"), false)
		r.field("Account number", t.get(row, "account_number"), true)
		r.field("Routing number", t.get(row, "routing_number"), true)
		r.field("Bank", t.get(row, "issuing_bank"), false)
		r.field("Country", t.get(row, "country"), false)
		r.in.Notes = ptr(cmp.Or(str(r.in.Notes), t.get(row, "note")))
		return r
	}
	r := newRecord(TypeCard, name)
	r.in.Card = &Card{CardholderName: ptr(t.get(row, "account_holder")), Number: ptr(t.get(row, "cc_number")), Code: ptr(t.get(row, "code")),
		ExpMonth: ptr(strings.TrimLeft(t.get(row, "expiration_month"), "0")), ExpYear: ptr(t.get(row, "expiration_year"))}
	r.in.Notes = ptr(t.get(row, "note"))
	return r
}

// dashlaneID is a row of ids.csv: a passport, driving licence, social security number or other ID, as an
// identity with its number where Beacon keeps that kind.
func dashlaneID(t table, row []string) importRecord {
	kind, number := t.get(row, "type"), t.get(row, "number")
	r := newRecord(TypeIdentity, cmp.Or(t.get(row, "name"), kind))
	first, middle, last := splitName(t.get(row, "name"))
	id := &Identity{FirstName: ptr(first), MiddleName: ptr(middle), LastName: ptr(last)}
	switch kind {
	case "passport":
		id.PassportNumber = ptr(number)
	case "driver_license":
		id.LicenseNumber = ptr(number)
	case "social_security":
		id.SSN = ptr(number)
	default:
		r.field(kind, number, true)
	}
	r.in.Identity = id
	r.field("Issued", t.get(row, "issue_date"), false)
	r.field("Expires", t.get(row, "expiration_date"), false)
	r.field("Place of issue", t.get(row, "place_of_issue"), false)
	r.field("State", t.get(row, "state"), false)
	return r
}

// dashlanePersonal is a row of personalInfo.csv, a name, an email, a phone number or an address, as an
// identity.
func dashlanePersonal(t table, row []string) importRecord {
	full := strings.Join(nonEmpty(t.get(row, "first_name"), t.get(row, "middle_name"), t.get(row, "last_name")), " ")
	r := newRecord(TypeIdentity, cmp.Or(t.get(row, "item_name"), cmp.Or(full, t.get(row, "type"))))
	r.in.Identity = &Identity{Title: ptr(t.get(row, "title")), FirstName: ptr(t.get(row, "first_name")), MiddleName: ptr(t.get(row, "middle_name")),
		LastName: ptr(t.get(row, "last_name")), Username: ptr(t.get(row, "login")), Email: ptr(t.get(row, "email")), Phone: ptr(t.get(row, "phone_number")),
		Address1: ptr(t.get(row, "address")), Address2: ptr(strings.Join(nonEmpty(t.get(row, "address_building"), t.get(row, "address_apartment"), t.get(row, "address_floor")), ", ")),
		City: ptr(t.get(row, "city")), State: ptr(t.get(row, "state")), PostalCode: ptr(t.get(row, "zip")), Country: ptr(t.get(row, "country"))}
	r.field("Date of birth", t.get(row, "date_of_birth"), false)
	r.field("Job title", t.get(row, "job_title"), false)
	r.field("Website", t.get(row, "url"), false)
	return r
}

// dashlaneCredential is a row of credentials.csv: username,username2,username3,title,password,note,url,category,otpSecret.
func dashlaneCredential(t table, row []string) importRecord {
	totp := t.get(row, "otpurl", "otpsecret")
	r := newLogin(t.get(row, "title"), t.get(row, "username"), t.get(row, "password"), totp, t.get(row, "url"))
	r.in.Notes = ptr(t.get(row, "note"))
	r.folder = folderPath(t.get(row, "category"))
	for name, i := range t.col {
		switch name {
		case "username", "title", "password", "note", "url", "category", "otpsecret", "otpurl":
			continue
		}
		if i < len(row) {
			r.field(name, row[i], false)
		}
	}
	slices.SortFunc(r.in.Fields, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	r.noteIfEmpty()
	return r
}

// ---- Proton Pass CSV: type,name,url,autofillUrls,email,username,password,note,totp,createTime,modifyTime,vault

// protonCard and protonIdentity are what Proton Pass writes in a card's or an identity's note, as JSON.
type protonCard struct {
	CardholderName     string `json:"cardholderName"`
	Number             string `json:"number"`
	VerificationNumber string `json:"verificationNumber"`
	ExpirationDate     string `json:"expirationDate"`
	PIN                string `json:"pin"`
	Note               string `json:"note"`
}

type protonIdentity struct {
	FullName             string `json:"fullName"`
	FirstName            string `json:"firstName"`
	MiddleName           string `json:"middleName"`
	LastName             string `json:"lastName"`
	Email                string `json:"email"`
	PhoneNumber          string `json:"phoneNumber"`
	Organization         string `json:"organization"`
	Company              string `json:"company"`
	StreetAddress        string `json:"streetAddress"`
	ZipOrPostalCode      string `json:"zipOrPostalCode"`
	City                 string `json:"city"`
	StateOrProvince      string `json:"stateOrProvince"`
	CountryOrRegion      string `json:"countryOrRegion"`
	SocialSecurityNumber string `json:"socialSecurityNumber"`
	PassportNumber       string `json:"passportNumber"`
	LicenseNumber        string `json:"licenseNumber"`
	Note                 string `json:"note"`
}

// protonModes are Proton Pass's URL modes as Beacon's matches: default, exact and never.
var protonModes = []string{"", "exact", "never"}

func parseProton(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("name", "url", "username", "password", "note", "totp"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	var problems []ImportProblem
	for i, row := range t.rows {
		if blank(row) {
			continue
		}
		name, note := t.get(row, "name"), t.get(row, "note")
		var r importRecord
		switch typ := t.get(row, "type"); typ {
		case "login", "":
			username, email := t.get(row, "username"), t.get(row, "email")
			if !t.has("email") || username == "" { // the oldest exports hold the email in username
				username, email = cmp.Or(username, email), ""
			}
			r = newLogin(name, username, t.get(row, "password"), t.get(row, "totp"))
			var modes []struct {
				URL  string `json:"url"`
				Mode int    `json:"mode"`
			}
			if json.Unmarshal([]byte(t.get(row, "autofillurls")), &modes) == nil && len(modes) > 0 {
				for _, m := range modes {
					if u := strings.TrimSpace(m.URL); u != "" && m.Mode >= 0 && m.Mode < len(protonModes) {
						r.in.Login.URIs = append(r.in.Login.URIs, URI{URI: u, Match: protonModes[m.Mode]})
					}
				}
			} else {
				for _, u := range strings.Split(t.get(row, "url"), ",") {
					if u = strings.TrimSpace(u); u != "" {
						r.in.Login.URIs = append(r.in.Login.URIs, URI{URI: u})
					}
				}
			}
			if name == "" && len(r.in.Login.URIs) > 0 {
				r = withName(r, r.in.Login.URIs[0].URI)
			}
			r.field("Email", email, false)
			r.in.Notes = ptr(note)
		case "creditCard":
			r = newRecord(TypeCard, name)
			var c protonCard
			if json.Unmarshal([]byte(note), &c) != nil {
				problems = append(problems, ImportProblem{Record: i + 1, Name: name, Message: "the card's details are not readable"})
				continue
			}
			m, y := expiry(c.ExpirationDate)
			r.in.Card = &Card{CardholderName: ptr(c.CardholderName), Number: ptr(c.Number), Code: ptr(c.VerificationNumber), ExpMonth: ptr(m), ExpYear: ptr(y)}
			r.field("PIN", c.PIN, true)
			r.in.Notes = ptr(c.Note)
		case "identity":
			r = newRecord(TypeIdentity, name)
			var x protonIdentity
			if json.Unmarshal([]byte(note), &x) != nil {
				problems = append(problems, ImportProblem{Record: i + 1, Name: name, Message: "the identity's details are not readable"})
				continue
			}
			first, middle, last := x.FirstName, x.MiddleName, x.LastName
			if first == "" && last == "" {
				first, middle, last = splitName(x.FullName)
			}
			r.in.Identity = &Identity{FirstName: ptr(first), MiddleName: ptr(middle), LastName: ptr(last), Email: ptr(x.Email),
				Phone: ptr(x.PhoneNumber), Company: ptr(cmp.Or(x.Organization, x.Company)), Address1: ptr(x.StreetAddress),
				PostalCode: ptr(x.ZipOrPostalCode), City: ptr(x.City), State: ptr(x.StateOrProvince), Country: ptr(x.CountryOrRegion),
				SSN: ptr(x.SocialSecurityNumber), PassportNumber: ptr(x.PassportNumber), LicenseNumber: ptr(x.LicenseNumber)}
			r.in.Notes = ptr(x.Note)
		case "alias":
			problems = append(problems, ImportProblem{Record: i + 1, Name: name, Message: "a Proton Pass alias stays in Proton Pass"})
			continue
		default: // notes, and what Beacon has no type for (Wi-Fi, SSH keys, custom items): a note
			r = newRecord(TypeNote, name)
			r.in.Notes = ptr(note)
			r.field("Password", t.get(row, "password"), true)
		}
		r.folder = folderPath(t.get(row, "vault"))
		out = append(out, r)
	}
	return out, problems, nil
}

// ---- Proton Pass JSON: data.json, alone or in Proton's unencrypted zip, as Bitwarden reads it

type protonExport struct {
	Encrypted bool `json:"encrypted"`
	Vaults    map[string]struct {
		Name  string `json:"name"`
		Items []struct {
			State  int  `json:"state"` // 2: in the trash
			Pinned bool `json:"pinned"`
			Data   struct {
				Type     string `json:"type"`
				Metadata struct {
					Name string `json:"name"`
					Note string `json:"note"`
				} `json:"metadata"`
				ExtraFields []protonField   `json:"extraFields"`
				Content     json.RawMessage `json:"content"`
			} `json:"data"`
		} `json:"items"`
	} `json:"vaults"`
}

type protonField struct {
	FieldName string `json:"fieldName"`
	Type      string `json:"type"` // text, hidden, totp, timestamp
	Data      struct {
		Content string `json:"content"`
		TOTPURI string `json:"totpUri"`
	} `json:"data"`
}

// protonContent is an item's content, whichever its type: a login's, a card's, an identity's
// (protonIdentity), an SSH key's, a Wi-Fi network's or a custom item's sections.
type protonContent struct {
	protonIdentity
	CardholderName     string   `json:"cardholderName"`
	Number             string   `json:"number"`
	VerificationNumber string   `json:"verificationNumber"`
	ExpirationDate     string   `json:"expirationDate"`
	PIN                string   `json:"pin"`
	ItemEmail          string   `json:"itemEmail"`
	ItemUsername       string   `json:"itemUsername"`
	Username           string   `json:"username"`
	Password           string   `json:"password"`
	URLs               []string `json:"urls"`
	TOTPURI            string   `json:"totpUri"`
	PrivateKey         string   `json:"privateKey"`
	PublicKey          string   `json:"publicKey"`
	SSID               string   `json:"ssid"`
	Sections           []struct {
		SectionName   string        `json:"sectionName"`
		SectionFields []protonField `json:"sectionFields"`
	} `json:"sections"`
}

func parseProtonJSON(content string) ([]importRecord, []ImportProblem, error) {
	data := []byte(content)
	if files, ok, err := zipped(content, func(n string) bool { return path.Base(n) == "data.json" }); err != nil {
		return nil, nil, err
	} else if ok {
		for _, b := range files {
			data = b
		}
		if len(files) == 0 {
			return nil, nil, inputErr("the zip file is not Proton Pass's export: it holds no data.json")
		}
	}
	var x protonExport
	if json.Unmarshal(data, &x) != nil || x.Vaults == nil {
		return nil, nil, inputErr("the file is not Proton Pass's JSON export (data.json)")
	}
	if x.Encrypted {
		return nil, nil, inputErr("the export is encrypted with PGP: export from Proton Pass again without encryption")
	}
	var out []importRecord
	var problems []ImportProblem
	n := 0
	for _, id := range slices.Sorted(maps.Keys(x.Vaults)) {
		v := x.Vaults[id]
		for _, it := range v.Items {
			n++
			name := it.Data.Metadata.Name
			if it.State == 2 {
				continue
			}
			var c protonContent
			_ = json.Unmarshal(it.Data.Content, &c)
			var r importRecord
			switch it.Data.Type {
			case "login":
				username, email := cmp.Or(c.ItemUsername, c.Username), c.ItemEmail
				if username == "" {
					username, email = email, ""
				}
				r = newLogin(name, username, c.Password, c.TOTPURI, c.URLs...)
				r.field("Email", email, false)
			case "creditCard":
				r = newRecord(TypeCard, name)
				m, y := expiry(c.ExpirationDate)
				r.in.Card = &Card{CardholderName: ptr(c.CardholderName), Number: ptr(c.Number), Code: ptr(c.VerificationNumber), ExpMonth: ptr(m), ExpYear: ptr(y)}
				r.field("PIN", c.PIN, true)
			case "identity":
				r = newRecord(TypeIdentity, name)
				first, middle, last := c.FirstName, c.MiddleName, c.LastName
				if first == "" && last == "" {
					first, middle, last = splitName(c.FullName)
				}
				r.in.Identity = &Identity{FirstName: ptr(first), MiddleName: ptr(middle), LastName: ptr(last), Email: ptr(c.Email),
					Phone: ptr(c.PhoneNumber), Company: ptr(cmp.Or(c.Organization, c.Company)), Address1: ptr(c.StreetAddress),
					PostalCode: ptr(c.ZipOrPostalCode), City: ptr(c.City), State: ptr(c.StateOrProvince), Country: ptr(c.CountryOrRegion),
					SSN: ptr(c.SocialSecurityNumber), PassportNumber: ptr(c.PassportNumber), LicenseNumber: ptr(c.LicenseNumber)}
			case "sshKey":
				r = newRecord(TypeSSHKey, name)
				r.in.SSHKey = &SSHKey{PrivateKey: ptr(c.PrivateKey), PublicKey: ptr(c.PublicKey)}
			case "alias":
				problems = append(problems, ImportProblem{Record: n, Name: name, Message: "a Proton Pass alias stays in Proton Pass"})
				continue
			default: // notes, and what Beacon has no type for (Wi-Fi, custom items): a note with their fields
				r = newRecord(TypeNote, name)
				r.field("SSID", c.SSID, false)
				r.field("Password", c.Password, true)
				for _, s := range c.Sections {
					for _, f := range s.SectionFields {
						r.protonField(f)
					}
				}
			}
			for _, f := range it.Data.ExtraFields {
				r.protonField(f)
			}
			r.note(it.Data.Metadata.Note)
			r.folder, r.favourite = folderPath(v.Name), it.Pinned
			out = append(out, r)
		}
	}
	return out, problems, nil
}

// protonField adds a Proton Pass field: a second TOTP and hidden ones hidden.
func (r *importRecord) protonField(f protonField) {
	if f.Type == "totp" {
		r.field(f.FieldName, f.Data.TOTPURI, true)
		return
	}
	r.field(f.FieldName, f.Data.Content, f.Type == "hidden")
}

// withName is r named after an address's host.
func withName(r importRecord, address string) importRecord {
	n := address
	if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
		n = u.Hostname()
	}
	r.in.Name = &n
	return r
}

// ---- NordPass CSV

func parseNordPass(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("name", "type", "url", "username", "password", "note"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		name := t.get(row, "name")
		var r importRecord
		switch t.get(row, "type") {
		case "password":
			uris := []string{t.get(row, "url")}
			var more []string
			if json.Unmarshal([]byte(t.get(row, "additional_urls")), &more) == nil {
				uris = append(uris, more...)
			}
			r = newLogin(name, t.get(row, "username"), t.get(row, "password"), "", uris...)
		case "credit_card":
			r = newRecord(TypeCard, name)
			m, y := expiry(t.get(row, "expirydate"))
			r.in.Card = &Card{CardholderName: ptr(t.get(row, "cardholdername")), Number: ptr(t.get(row, "cardnumber")),
				Code: ptr(t.get(row, "cvc")), ExpMonth: ptr(m), ExpYear: ptr(y)}
		case "note":
			r = newRecord(TypeNote, name)
		case "identity":
			r = newRecord(TypeIdentity, name)
			first, middle, last := splitName(t.get(row, "full_name"))
			r.in.Identity = &Identity{FirstName: ptr(first), MiddleName: ptr(middle), LastName: ptr(last),
				Address1: ptr(t.get(row, "address1")), Address2: ptr(t.get(row, "address2")), City: ptr(t.get(row, "city")),
				State: ptr(t.get(row, "state")), PostalCode: ptr(t.get(row, "zipcode")), Country: ptr(strings.ToUpper(t.get(row, "country"))),
				Email: ptr(t.get(row, "email")), Phone: ptr(t.get(row, "phone_number"))}
		default: // a folder's own row, or a kind Beacon does not know
			continue
		}
		r.in.Notes = ptr(t.get(row, "note"))
		r.folder = folderPath(t.get(row, "folder"))
		var fields []struct {
			Label string `json:"label"`
			Type  string `json:"type"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(t.get(row, "custom_fields")), &fields) == nil {
			for _, f := range fields {
				r.field(f.Label, f.Value, f.Type == "hidden")
			}
		}
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Keeper CSV, without a header: folder, title, login, password, website, notes, shared folder, then
// custom fields as name and value pairs

func parseKeeper(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, false)
	if err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for i, row := range t.rows {
		if len(row) < 6 || i == 0 && strings.EqualFold(row[0], "folder") && strings.EqualFold(row[1], "title") {
			continue
		}
		r := newLogin(row[1], row[2], row[3], "", row[4])
		r.in.Notes = ptr(strings.TrimRight(row[5], " \r\n"))
		r.folder = folderPath(row[0])
		for j := 7; j+1 < len(row); j += 2 {
			switch name, value := row[j], row[j+1]; name {
			case "TFC:Keeper", "$oneTimeCode":
				r.in.Login.TOTP = ptr(strings.TrimSpace(value))
			case "$type":
			default:
				r.field(name, value, false)
			}
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, nil, inputErr("the CSV has no Keeper records: folder, title, login, password, website and notes")
	}
	return out, nil, nil
}

// ---- KeePassXC CSV: "Group","Title","Username","Password","URL","Notes","TOTP","Icon","Last Modified","Created";
// and KeePassX's, its first six columns, which Bitwarden's importer reads without the group too

func parseKeePassXC(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("title", "username", "password", "url"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		if blank(row) {
			continue
		}
		r := newLogin(t.get(row, "title"), t.get(row, "username"), t.get(row, "password"), t.get(row, "totp"), t.get(row, "url"))
		r.in.Notes = ptr(t.get(row, "notes"))
		// The group is the whole path from the root group, whose own name comes first.
		if _, path, ok := strings.Cut(t.get(row, "group"), "/"); ok {
			r.folder = path
		}
		t.rest(&r, row, "group", "title", "username", "password", "url", "notes", "totp", "icon", "last modified", "created")
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Enpass JSON

type enpassExport struct {
	Folders []struct {
		UUID   string `json:"uuid"`
		Parent string `json:"parent_uuid"`
		Title  string `json:"title"`
	} `json:"folders"`
	Items []struct {
		Title        string        `json:"title"`
		Note         string        `json:"note"`
		TemplateType string        `json:"template_type"`
		Favorite     int           `json:"favorite"`
		Trashed      int           `json:"trashed"`
		Archived     int           `json:"archived"`
		Folders      []string      `json:"folders"`
		Fields       []enpassField `json:"fields"`
	} `json:"items"`
}

type enpassField struct {
	Label     string `json:"label"`
	Type      string `json:"type"`
	Value     string `json:"value"`
	Sensitive int    `json:"sensitive"`
	Deleted   int    `json:"deleted"`
}

func parseEnpass(raw []byte) ([]importRecord, []ImportProblem, error) {
	var ex enpassExport
	if err := json.Unmarshal(raw, &ex); err != nil || ex.Items == nil {
		return nil, nil, inputErr("the file is not an Enpass JSON export")
	}
	parent, title := map[string]string{}, map[string]string{}
	for _, f := range ex.Folders {
		parent[f.UUID], title[f.UUID] = f.Parent, strings.TrimSpace(f.Title)
	}
	path := func(id string) string {
		var levels []string
		for seen := 0; id != "" && title[id] != "" && seen < maxFolderDepth; seen++ {
			levels = append([]string{title[id]}, levels...)
			id = parent[id]
		}
		return strings.Join(levels, "/")
	}
	var out []importRecord
	for _, it := range ex.Items {
		if it.Trashed > 0 {
			continue
		}
		hasPassword := slices.ContainsFunc(it.Fields, func(f enpassField) bool { return f.Type == "password" && f.Value != "" && f.Deleted == 0 })
		var r importRecord
		tt := it.TemplateType
		switch {
		case strings.HasPrefix(tt, "login.") || strings.HasPrefix(tt, "password.") || !strings.HasPrefix(tt, "identity.") && !strings.HasPrefix(tt, "creditcard.") && hasPassword:
			r = newRecord(TypeLogin, it.Title)
			r.in.Login = &Login{}
		case strings.HasPrefix(tt, "creditcard."):
			r = newRecord(TypeCard, it.Title)
			r.in.Card = &Card{}
		default:
			r = newRecord(TypeNote, it.Title)
		}
		for _, f := range it.Fields {
			if f.Deleted != 0 || f.Type == "section" || f.Value == "" {
				continue
			}
			v := f.Value
			if l := r.in.Login; l != nil {
				switch {
				case (f.Type == "username" || f.Type == "email") && l.Username == nil:
					l.Username = ptr(strings.TrimSpace(v))
					continue
				case f.Type == "password" && l.Password == nil:
					l.Password = &v
					continue
				case f.Type == "totp" && l.TOTP == nil:
					l.TOTP = ptr(strings.TrimSpace(v))
					continue
				case f.Type == "url":
					l.URIs = append(l.URIs, URI{URI: strings.TrimSpace(v)})
					continue
				case strings.HasPrefix(f.Type, ".Android#"):
					l.URIs = append(l.URIs, URI{URI: "androidapp://" + strings.TrimSpace(v)})
					continue
				}
			}
			if c := r.in.Card; c != nil {
				switch f.Type {
				case "ccName":
					c.CardholderName = ptr(v)
					continue
				case "ccNumber":
					c.Number = ptr(v)
					continue
				case "ccCvc":
					c.Code = ptr(v)
					continue
				case "ccType":
					c.Brand = ptr(v)
					continue
				case "ccExpiry":
					if m, y := expiry(v); m != "" {
						c.ExpMonth, c.ExpYear = &m, &y
						continue
					}
				}
			}
			r.field(f.Label, v, f.Sensitive == 1)
		}
		r.in.Notes = ptr(strings.TrimRight(it.Note, " \r\n"))
		r.favourite, r.archived = it.Favorite > 0, it.Archived > 0
		if len(it.Folders) > 0 {
			r.folder = path(it.Folders[0])
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- RoboForm CSV: Name,Url,MatchUrl,Login,Pwd,Note,Folder,RfFieldsV2

func parseRoboForm(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("name", "url", "login", "pwd|password"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		username, password := t.get(row, "login"), t.get(row, "pwd", "password")
		if blank(row) || t.get(row, "name") == "" && password == "" && t.get(row, "url") == "" {
			continue
		}
		r := newLogin(t.get(row, "name"), username, password, "", t.get(row, "url"))
		r.in.Notes = ptr(t.get(row, "note"))
		r.folder = folderPath(t.get(row, "folder"))
		// The fields fill RfFieldsV2 and the cells after it: each "name,,,type,value", a type of pwd hidden.
		if i, ok := t.col["rffieldsv2"]; ok && i < len(row) {
			alternates := 0
			for _, cell := range row[i:] {
				parts := strings.SplitN(cell, ",", 5)
				if len(parts) < 5 {
					continue
				}
				name, typ, value := strings.TrimSuffix(parts[0], "$"), parts[3], parts[4]
				switch {
				case value == "":
				case name == "TOTP KEY":
					r.in.Login.TOTP = ptr(strings.TrimSpace(value))
				case name == "User ID" && value == username, name == "Password" && value == password:
				case name == "User ID" || name == "Password":
					alternates++
					r.field("Alternate "+name+" "+strconv.Itoa(alternates), value, typ == "pwd")
				default:
					if name == "-no-name-" {
						name = "Field"
					}
					r.field(name, value, typ == "pwd")
				}
			}
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Zoho Vault CSV: "Password Name","Description","Password URL","SecretData","Notes","CustomData",
// "Tags","Classification","Favorite","TOTP","Folder Name"

// The names a field of a username, a password or an address goes by, as Bitwarden's importers know
// them: Zoho Vault's secret lines and Padlock's columns name theirs so.
var (
	usernameNames = []string{"user", "name", "user name", "username", "login name", "email", "e-mail", "id", "userid", "user id",
		"login", "form_loginname", "wpname", "mail", "loginid", "login id", "log", "personlogin", "first name", "last name",
		"card#", "account #", "member", "member #", "nom", "benutzername"}
	passwordNames = []string{"password", "pass word", "passphrase", "pass phrase", "pass", "code", "code word", "codeword",
		"secret", "secret word", "personpwd", "key", "keyword", "key word", "keyphrase", "key phrase", "form_pw", "wppassword",
		"pin", "pwd", "pw", "pword", "passwd", "p", "serial", "serial#", "license key", "reg #", "passwort"}
)

func parseZohoVault(content string) ([]importRecord, []ImportProblem, error) {
	t, err := readTable(content, true)
	if err != nil {
		return nil, nil, err
	}
	if err := t.need("password name|secret name", "secretdata"); err != nil {
		return nil, nil, err
	}
	var out []importRecord
	for _, row := range t.rows {
		name := t.get(row, "password name", "secret name")
		if strings.TrimSpace(name) == "" {
			continue
		}
		r := newLogin(name, "", "", t.get(row, "totp", "login_totp"), t.get(row, "password url", "secret url"))
		for _, cell := range []string{t.get(row, "secretdata"), t.get(row, "customdata")} {
			for _, line := range strings.Split(strings.ReplaceAll(cell, "\r\n", "\n"), "\n") {
				key, value, ok := strings.Cut(line, ":")
				if !ok || key == "" || value == "" || key == "SecretType" {
					continue
				}
				l := r.in.Login
				switch lower := strings.ToLower(key); {
				case l.Username == nil && slices.Contains(usernameNames, lower):
					l.Username = ptr(strings.TrimSpace(value))
				case l.Password == nil && slices.Contains(passwordNames, lower):
					l.Password = ptr(value)
				default:
					r.field(key, value, false)
				}
			}
		}
		r.field("Description", t.get(row, "description"), false)
		r.in.Notes = ptr(t.get(row, "notes"))
		r.favourite = t.get(row, "favorite") == "1"
		r.folder = folderPath(t.get(row, "folder name", "chambername"))
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}
