package vault

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
)

// 1Password's own exports, read as Bitwarden's importers read them: the 1PUX file of 1Password 8 (a
// zip holding export.data, JSON) and the 1PIF file of 1Password 7 and earlier (JSON records between
// separator lines). Both carry an item's category, its login fields, its sections of typed fields, its
// notes, password history, favourite and tags; the first tag becomes the folder, as in Bitwarden. A
// 1PUX's items keep the vault they were in, which an import into a collection makes a collection
// nested under it (importCollections).
const (
	FormatOnePassword1PUX = "1password_1pux"
	FormatOnePassword1PIF = "1password_1pif"
)

// openZip reads content as a zip file, which the console sends base64-encoded; ok is false when
// content is not a zip file.
func openZip(content string) (zr *zip.Reader, ok bool, err error) {
	raw, notBase64 := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
	if isZip := notBase64 == nil && bytes.HasPrefix(raw, []byte("PK\x03\x04")); !isZip {
		return nil, false, nil // text: the file itself
	}
	zr, err = zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, true, inputErr("the zip file cannot be read")
	}
	return zr, true, nil
}

// errZipTooBig is a zip file holding more than an import reads of it.
var errZipTooBig = inputErr("the zip file holds more than the vault imports at once (16 MiB a file)")

// readZipped is a file of a zip, at most limit bytes once unpacked: no more of it is unpacked.
func readZipped(f *zip.File, limit int) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, inputErr("the zip file cannot be read")
	}
	defer func() { _ = rc.Close() }()
	b, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, inputErr("the zip file cannot be read")
	}
	if len(b) > limit {
		return nil, errZipTooBig
	}
	return b, nil
}

// zipped reads content as a zip file, which the console sends base64-encoded: the files want names,
// each at most MaxImport bytes and together twice that. ok is false when content is not a zip file.
func zipped(content string, want func(name string) bool) (files map[string][]byte, ok bool, err error) {
	zr, ok, err := openZip(content)
	if !ok || err != nil {
		return nil, ok, err
	}
	files = map[string][]byte{}
	total := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !want(f.Name) {
			continue
		}
		b, err := readZipped(f, min(MaxImport, 2*MaxImport-total))
		if err != nil {
			return nil, true, err
		}
		total += len(b)
		files[f.Name] = b
	}
	return files, true, nil
}

// onePasswordItem is an item of either file, as both describe it.
type onePasswordItem struct {
	category  string // 1PUX's category: 001 login, 002 card, 003 note, 004 identity, 005 password, ...
	title     string
	urls      []string
	username  string // the login fields designated username and password
	password  string
	notes     string
	sections  []onePasswordField
	history   []PasswordHistory
	favourite bool
	archived  bool
	tags      []string
}

// onePasswordField is a field of a section: its id, its title, its kind and its value as text.
type onePasswordField struct {
	id, title, kind, value string
	address                *onePasswordAddress
	sshKey                 *struct {
		PrivateKey string `json:"privateKey"`
		Metadata   struct {
			PublicKey   string `json:"publicKey"`
			Fingerprint string `json:"fingerprint"`
		} `json:"metadata"`
	}
}

type onePasswordAddress struct {
	Street  string `json:"street"`
	City    string `json:"city"`
	State   string `json:"state"`
	Zip     string `json:"zip"`
	Country string `json:"country"`
}

// The categories, as 1PUX numbers them; 1PIF's type names map to them.
var onePasswordTypes = map[string]string{
	"001": TypeLogin, "005": TypeLogin, "102": TypeLogin, "109": TypeLogin, "110": TypeLogin, "112": TypeLogin, // login, password, database, router, server, API credential
	"002": TypeCard,                                                                                                       // credit card
	"003": TypeNote, "100": TypeNote, "101": TypeNote, "107": TypeNote, "111": TypeNote, "113": TypeNote, "115": TypeNote, // note, licence, bank account, rewards, email, medical, crypto wallet
	"004": TypeIdentity, "103": TypeIdentity, "104": TypeIdentity, "105": TypeIdentity, "106": TypeIdentity, "108": TypeIdentity, // identity, driver's licence, outdoor licence, membership, passport, SSN
	"114": TypeSSHKey,
}

var onePIFTypes = map[string]string{
	"webforms.WebForm": "001", "passwords.Password": "005", "wallet.financial.CreditCard": "002", "securenotes.SecureNote": "003",
	"identities.Identity": "004", "wallet.government.DriversLicense": "103", "wallet.government.Passport": "106",
	"wallet.government.SsnUS": "108", "wallet.computer.Database": "102", "wallet.computer.Router": "109",
	"wallet.computer.UnixServer": "110", "wallet.onlineservices.Email.v2": "111", "wallet.computer.License": "100",
	"wallet.financial.BankAccountUS": "101",
}

// record makes a Beacon item of x, as Bitwarden's importer does.
func (x onePasswordItem) record() (importRecord, bool) {
	typ, known := onePasswordTypes[x.category]
	if !known {
		if x.category == "006" { // a document: its file stays in 1Password
			return importRecord{}, false
		}
		typ = TypeNote
	}
	r := newRecord(typ, x.title)
	if typ == TypeLogin {
		r = newLogin(x.title, x.username, x.password, "", x.urls...)
	}
	r.favourite, r.archived, r.history = x.favourite, x.archived, x.history
	if len(x.tags) > 0 {
		r.folder = folderPath(x.tags[0])
	}
	card, identity, key := &Card{}, &Identity{}, &SSHKey{}
	setOnce := func(p **string, v string) bool {
		if *p != nil || strings.TrimSpace(v) == "" {
			return false
		}
		*p = &v
		return true
	}
	for _, f := range x.sections {
		name := cmp.Or(f.title, f.id)
		switch {
		case f.kind == "totp" && typ == TypeLogin && r.in.Login.TOTP == nil:
			r.in.Login.TOTP = ptr(strings.TrimSpace(f.value))
			continue
		case typ == TypeLogin && (f.id == "username" && setOnce(&r.in.Login.Username, f.value) || f.id == "password" && setOnce(&r.in.Login.Password, f.value)):
			continue
		case typ == TypeLogin && (f.id == "url" || f.id == "website" || f.id == "hostname" || f.id == "server") && strings.Contains(f.value, "."):
			r.in.Login.URIs = append(r.in.Login.URIs, URI{URI: strings.TrimSpace(f.value)})
			continue
		case typ == TypeCard && f.id == "cardholder" && setOnce(&card.CardholderName, f.value),
			typ == TypeCard && f.id == "type" && setOnce(&card.Brand, f.value),
			typ == TypeCard && f.id == "ccnum" && setOnce(&card.Number, f.value),
			typ == TypeCard && f.id == "cvv" && setOnce(&card.Code, f.value):
			continue
		case typ == TypeCard && f.id == "expiry" && len(f.value) == 6:
			card.ExpYear, card.ExpMonth = ptr(f.value[:4]), ptr(strings.TrimLeft(f.value[4:], "0"))
			continue
		case typ == TypeIdentity && f.address != nil:
			identity.Address1, identity.City, identity.State = ptr(f.address.Street), ptr(f.address.City), ptr(f.address.State)
			identity.PostalCode, identity.Country = ptr(f.address.Zip), ptr(strings.ToUpper(f.address.Country))
			continue
		case typ == TypeIdentity && onePasswordIdentity(identity, x.category, f.id, f.value):
			continue
		case typ == TypeSSHKey && f.sshKey != nil:
			key.PrivateKey, key.PublicKey, key.Fingerprint = ptr(f.sshKey.PrivateKey), ptr(f.sshKey.Metadata.PublicKey), ptr(f.sshKey.Metadata.Fingerprint)
			continue
		}
		r.field(name, f.value, f.kind == "concealed" || f.kind == "totp")
	}
	switch typ {
	case TypeCard:
		r.in.Card = card
	case TypeIdentity:
		r.in.Identity = identity
	case TypeSSHKey:
		r.in.SSHKey = key
	}
	if n := strings.TrimSpace(x.notes); n != "" {
		r.note(n)
	}
	r.noteIfEmpty()
	return r, true
}

// onePasswordIdentity puts an identity's field where Beacon keeps it; false for one it has no place for.
func onePasswordIdentity(id *Identity, category, field, value string) bool {
	if strings.TrimSpace(value) == "" {
		return false
	}
	v := ptr(strings.TrimSpace(value))
	switch field {
	case "firstname":
		id.FirstName = v
	case "initial":
		id.MiddleName = v
	case "lastname":
		id.LastName = v
	case "company":
		id.Company = v
	case "email":
		id.Email = v
	case "defphone", "cellphone", "homephone":
		if id.Phone != nil {
			return false
		}
		id.Phone = v
	case "username":
		id.Username = v
	case "fullname", "name":
		id.FirstName, id.MiddleName, id.LastName = nil, nil, nil
		first, middle, last := splitName(value)
		id.FirstName, id.MiddleName, id.LastName = ptr(first), ptr(middle), ptr(last)
	case "number":
		switch category {
		case "103":
			id.LicenseNumber = v
		case "106":
			id.PassportNumber = v
		case "108":
			id.SSN = v
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// ---- 1PUX: the zip from 1Password 8, or its export.data

type onePux struct {
	Accounts []struct {
		Vaults []struct {
			Attrs struct {
				Name string `json:"name"`
			} `json:"attrs"`
			Items []struct {
				FavIndex     int    `json:"favIndex"`
				Trashed      bool   `json:"trashed"`
				State        string `json:"state"`
				CategoryUUID string `json:"categoryUuid"`
				Details      struct {
					LoginFields []struct {
						Value       string `json:"value"`
						Designation string `json:"designation"`
					} `json:"loginFields"`
					NotesPlain string `json:"notesPlain"`
					Password   string `json:"password"`
					Sections   []struct {
						Fields []struct {
							Title string                     `json:"title"`
							ID    string                     `json:"id"`
							Value map[string]json.RawMessage `json:"value"`
						} `json:"fields"`
					} `json:"sections"`
					PasswordHistory []struct {
						Value string `json:"value"`
						Time  int64  `json:"time"`
					} `json:"passwordHistory"`
				} `json:"details"`
				Overview struct {
					Title string `json:"title"`
					URL   string `json:"url"`
					URLs  []struct {
						URL string `json:"url"`
					} `json:"urls"`
					Tags []string `json:"tags"`
				} `json:"overview"`
			} `json:"items"`
		} `json:"vaults"`
	} `json:"accounts"`
}

func parseOnePux(content string) ([]importRecord, []ImportProblem, error) {
	data := []byte(content)
	if files, ok, err := zipped(content, func(n string) bool { return n == "export.data" }); err != nil {
		return nil, nil, err
	} else if ok {
		if data = files["export.data"]; data == nil {
			return nil, nil, inputErr("the zip file is not a 1PUX export: it holds no export.data")
		}
	}
	var x onePux
	if json.Unmarshal(data, &x) != nil || len(x.Accounts) == 0 {
		return nil, nil, inputErr("the file is not a 1PUX export from 1Password")
	}
	var out []importRecord
	var problems []ImportProblem
	n := 0
	for _, a := range x.Accounts {
		for _, v := range a.Vaults {
			for _, it := range v.Items {
				n++
				if it.Trashed || it.State == "deleted" {
					continue
				}
				item := onePasswordItem{category: it.CategoryUUID, title: it.Overview.Title, notes: it.Details.NotesPlain,
					password: it.Details.Password, favourite: it.FavIndex == 1, archived: it.State == "archived", tags: it.Overview.Tags}
				for _, u := range it.Overview.URLs {
					item.urls = append(item.urls, u.URL)
				}
				if len(item.urls) == 0 && it.Overview.URL != "" {
					item.urls = []string{it.Overview.URL}
				}
				for _, f := range it.Details.LoginFields {
					switch f.Designation {
					case "username":
						item.username = cmp.Or(item.username, f.Value)
					case "password":
						item.password = cmp.Or(item.password, f.Value)
					}
				}
				for _, s := range it.Details.Sections {
					for _, f := range s.Fields {
						item.sections = append(item.sections, onePuxValue(f.ID, f.Title, f.Value))
					}
				}
				for _, h := range it.Details.PasswordHistory {
					if h.Value != "" {
						item.history = append(item.history, PasswordHistory{Password: h.Value, LastUsed: time.Unix(h.Time, 0).UTC()})
					}
				}
				r, ok := item.record()
				if !ok {
					problems = append(problems, ImportProblem{Record: n, Name: it.Overview.Title, Message: "a 1Password document's file stays in 1Password"})
					continue
				}
				r.collection = v.Attrs.Name
				out = append(out, r)
			}
		}
	}
	return out, problems, nil
}

// onePuxValue reads a field's value, an object with one key naming its kind.
func onePuxValue(id, title string, value map[string]json.RawMessage) onePasswordField {
	f := onePasswordField{id: id, title: title}
	for kind, raw := range value {
		f.kind = kind
		switch kind {
		case "address":
			var a onePasswordAddress
			if json.Unmarshal(raw, &a) == nil {
				f.address = &a
				f.value = strings.Join(nonEmpty(a.Street, a.City, a.State, a.Zip, a.Country), ", ")
			}
		case "email":
			var e struct {
				Address string `json:"email_address"`
			}
			if json.Unmarshal(raw, &e) == nil {
				f.value = e.Address
			} else {
				_ = json.Unmarshal(raw, &f.value)
			}
		case "sshKey":
			if json.Unmarshal(raw, &f.sshKey) == nil && f.sshKey != nil {
				f.value = f.sshKey.PrivateKey
			}
		case "date":
			var secs int64
			if json.Unmarshal(raw, &secs) == nil && secs != 0 {
				f.value = time.Unix(secs, 0).UTC().Format(time.DateOnly)
			}
		case "monthYear":
			var ym int
			if json.Unmarshal(raw, &ym) == nil && ym != 0 {
				f.value = strconv.Itoa(ym)
			}
		default:
			if json.Unmarshal(raw, &f.value) != nil {
				var n json.Number
				if json.Unmarshal(raw, &n) == nil {
					f.value = n.String()
				}
			}
		}
	}
	if f.kind == "monthYear" && f.id != "expiry" && len(f.value) == 6 {
		f.value = f.value[4:] + "/" + f.value[:4]
	}
	return f
}

func nonEmpty(vs ...string) []string {
	var out []string
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// ---- 1PIF: 1Password 7's export, JSON records between ***…*** lines

type onePIF struct {
	Title        string `json:"title"`
	Location     string `json:"location"`
	TypeName     string `json:"typeName"`
	Trashed      bool   `json:"trashed"`
	FaveIndex    int    `json:"faveIndex"`
	OpenContents struct {
		Tags []string `json:"tags"`
	} `json:"openContents"`
	SecureContents struct {
		Fields []struct {
			Value       string `json:"value"`
			Designation string `json:"designation"`
		} `json:"fields"`
		URLs []struct {
			URL string `json:"url"`
		} `json:"URLs"`
		NotesPlain string `json:"notesPlain"`
		Password   string `json:"password"`
		Sections   []struct {
			Fields []struct {
				K string          `json:"k"`
				N string          `json:"n"`
				T string          `json:"t"`
				V json.RawMessage `json:"v"`
			} `json:"fields"`
		} `json:"sections"`
		PasswordHistory []struct {
			Value string `json:"value"`
			Time  int64  `json:"time"`
		} `json:"passwordHistory"`
	} `json:"secureContents"`
}

func parseOnePIF(content string) ([]importRecord, []ImportProblem, error) {
	var out []importRecord
	var problems []ImportProblem
	n, read := 0, 0
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue // the ***…*** separators
		}
		n++
		var x onePIF
		if json.Unmarshal([]byte(line), &x) != nil {
			problems = append(problems, ImportProblem{Record: n, Message: "the record is not readable"})
			continue
		}
		read++
		if x.Trashed || strings.HasPrefix(x.TypeName, "system.") {
			continue // folders and deleted items
		}
		item := onePasswordItem{category: onePIFTypes[x.TypeName], title: x.Title, notes: x.SecureContents.NotesPlain,
			password: x.SecureContents.Password, favourite: x.FaveIndex > 0, tags: x.OpenContents.Tags}
		for _, u := range x.SecureContents.URLs {
			item.urls = append(item.urls, u.URL)
		}
		if len(item.urls) == 0 && x.Location != "" {
			item.urls = []string{x.Location}
		}
		for _, f := range x.SecureContents.Fields {
			switch f.Designation {
			case "username":
				item.username = cmp.Or(item.username, f.Value)
			case "password":
				item.password = cmp.Or(item.password, f.Value)
			}
		}
		for _, s := range x.SecureContents.Sections {
			for _, f := range s.Fields {
				kind := f.K
				if strings.HasPrefix(f.N, "TOTP_") {
					kind = "totp"
				}
				pf := onePasswordField{id: f.N, title: f.T, kind: kind}
				if kind == "address" {
					var a onePasswordAddress
					if json.Unmarshal(f.V, &a) == nil {
						pf.address = &a
						pf.value = strings.Join(nonEmpty(a.Street, a.City, a.State, a.Zip, a.Country), ", ")
					}
				} else if json.Unmarshal(f.V, &pf.value) != nil {
					var num json.Number
					if json.Unmarshal(f.V, &num) == nil {
						pf.value = num.String()
					}
				}
				item.sections = append(item.sections, pf)
			}
		}
		for _, h := range x.SecureContents.PasswordHistory {
			if h.Value != "" {
				item.history = append(item.history, PasswordHistory{Password: h.Value, LastUsed: time.Unix(h.Time, 0).UTC()})
			}
		}
		if r, ok := item.record(); ok {
			out = append(out, r)
		}
	}
	if read == 0 {
		return nil, nil, inputErr("the file is not a 1PIF export from 1Password")
	}
	return out, problems, nil
}
