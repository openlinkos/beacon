package vault

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Import formats.
const (
	FormatBitwardenJSON  = "bitwarden_json"
	FormatBitwardenCSV   = "bitwarden_csv"
	FormatOnePasswordCSV = "1password_csv"
	FormatChromeCSV      = "chrome_csv" // also Edge, Brave and other Chromium browsers
	FormatFirefoxCSV     = "firefox_csv"
	FormatKeePassXML     = "keepass_xml" //nolint:gosec // G101: a format name
)

// ImportFormats lists the formats Import reads.
var ImportFormats = []string{FormatBitwardenJSON, FormatBitwardenCSV, FormatOnePasswordCSV, FormatChromeCSV, FormatFirefoxCSV, FormatKeePassXML,
	FormatLastPassCSV, FormatAppleCSV, FormatDashlaneCSV, FormatProtonCSV, FormatNordPassCSV, FormatKeeperCSV, FormatKeePassXCCSV,
	FormatEnpassJSON, FormatRoboFormCSV, FormatZohoVaultCSV, FormatOnePassword1PUX, FormatOnePassword1PIF, FormatProtonJSON,
	FormatKeePass1XML, FormatSafeInCloudXML, FormatStickyXML, FormatPasswordDepotXML,
	FormatPassboltCSV, FormatMSecureCSV, FormatAviraCSV, FormatTrueKeyCSV, FormatMykiCSV, FormatButtercupCSV, FormatPadlockCSV,
	FormatPsonoJSON, FormatPasswordBossJSON, FormatKasperskyTXT,
	FormatDelineaCSV, FormatNetwrixCSV, FormatPasswordSafeXML, FormatCodebookCSV, FormatLogMeOnceCSV, FormatPassmanJSON}

// MaxImport is the largest file Import reads.
const MaxImport = 16 << 20

// ImportInput is a file to import, where to, and the password of a password-protected Bitwarden export.
type ImportInput struct {
	Format       string `json:"format"`
	Content      string `json:"content"`
	CollectionID string `json:"collection_id,omitempty"` // empty: the caller's own vault
	Password     string `json:"password,omitempty"`
}

// ImportProblem is a record that cannot be imported, and why.
type ImportProblem struct {
	Record  int    `json:"record"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message"`
}

// ImportPreview says what an import would do.
type ImportPreview struct {
	Total    int             `json:"total"`
	ByType   map[string]int  `json:"by_type"`
	Folders  []string        `json:"folders"`
	Names    []string        `json:"names"` // the first 50
	Problems []ImportProblem `json:"problems"`
	Imported int             `json:"imported,omitempty"`
	// Attachments is how many files the items bring (Bitwarden's zip).
	Attachments int `json:"attachments,omitempty"`
	// Collections are the collections nested under the one imported into that the file's vaults
	// (1Password's) go to, made when there is none of the name.
	Collections []string `json:"collections,omitempty"`
}

type importRecord struct {
	in        ItemInput
	folder    string
	favourite bool
	archived  bool // archived where it came from: it arrives in the archive
	history   []PasswordHistory
	keys      passkeyKeys // the private keys of the login's passkeys
	// source is the item's id in the file, by which Bitwarden's zip may name its attachments' folder.
	source string
	files  []importFile // its attachments (Bitwarden's zip)
	id     string       // the new item's id, chosen before the import when it has files
	// collection is the vault it was in (1Password's), which an import into a collection makes a
	// collection nested under that one (importCollections).
	collection string
}

func newRecord(typ, name string) importRecord {
	n := strings.TrimSpace(name)
	return importRecord{in: ItemInput{Type: typ, Name: &n}}
}

// parse reads a file into records; a record that cannot be read becomes a problem.
func parseImport(in ImportInput) ([]importRecord, []ImportProblem, error) {
	if len(in.Content) > MaxImport {
		return nil, nil, inputErr("the file is larger than 16 MiB")
	}
	switch in.Format {
	case FormatBitwardenJSON:
		return parseBitwardenImport(in.Content, in.Password)
	case FormatBitwardenCSV, FormatOnePasswordCSV, FormatChromeCSV, FormatFirefoxCSV:
		return parseCSV(in.Format, in.Content)
	case FormatKeePassXML:
		return parseKeePass(in.Content)
	case FormatLastPassCSV:
		return parseLastPass(in.Content)
	case FormatAppleCSV:
		return parseApple(in.Content)
	case FormatDashlaneCSV:
		return parseDashlane(in.Content)
	case FormatProtonCSV:
		return parseProton(in.Content)
	case FormatNordPassCSV:
		return parseNordPass(in.Content)
	case FormatKeeperCSV:
		return parseKeeper(in.Content)
	case FormatKeePassXCCSV:
		return parseKeePassXC(in.Content)
	case FormatEnpassJSON:
		return parseEnpass([]byte(in.Content))
	case FormatRoboFormCSV:
		return parseRoboForm(in.Content)
	case FormatZohoVaultCSV:
		return parseZohoVault(in.Content)
	case FormatOnePassword1PUX:
		return parseOnePux(in.Content)
	case FormatOnePassword1PIF:
		return parseOnePIF(in.Content)
	case FormatProtonJSON:
		return parseProtonJSON(in.Content)
	case FormatKeePass1XML:
		return parseKeePass1(in.Content)
	case FormatSafeInCloudXML:
		return parseSafeInCloud(in.Content)
	case FormatStickyXML:
		return parseStickyPassword(in.Content)
	case FormatPasswordDepotXML:
		return parsePasswordDepot(in.Content)
	case FormatPassboltCSV:
		return parseLastPass(in.Content)
	case FormatMSecureCSV:
		return parseMSecure(in.Content)
	case FormatAviraCSV:
		return parseAvira(in.Content)
	case FormatTrueKeyCSV:
		return parseTrueKey(in.Content)
	case FormatMykiCSV:
		return parseMyki(in.Content)
	case FormatButtercupCSV:
		return parseButtercup(in.Content)
	case FormatPadlockCSV:
		return parsePadlock(in.Content)
	case FormatPsonoJSON:
		return parsePsono(in.Content)
	case FormatPasswordBossJSON:
		return parsePasswordBoss(in.Content)
	case FormatKasperskyTXT:
		return parseKaspersky(in.Content)
	case FormatDelineaCSV:
		return parseDelinea(in.Content)
	case FormatNetwrixCSV:
		return parseNetwrix(in.Content)
	case FormatPasswordSafeXML:
		return parsePasswordSafe(in.Content)
	case FormatCodebookCSV:
		return parseCodebook(in.Content)
	case FormatLogMeOnceCSV:
		return parseLogMeOnce(in.Content)
	case FormatPassmanJSON:
		return parsePassman(in.Content)
	}
	return nil, nil, inputErr("format is one of " + strings.Join(ImportFormats, ", "))
}

// ---- Bitwarden JSON

type bwExport struct {
	Encrypted         bool           `json:"encrypted"`
	PasswordProtected bool           `json:"passwordProtected,omitempty"`
	Salt              string         `json:"salt,omitempty"`
	KdfType           *int           `json:"kdfType,omitempty"`
	KdfIterations     int            `json:"kdfIterations,omitempty"`
	KdfMemory         *int           `json:"kdfMemory,omitempty"`
	KdfParallelism    *int           `json:"kdfParallelism,omitempty"`
	EncKeyValidation  string         `json:"encKeyValidation_DO_NOT_EDIT,omitempty"`
	Data              string         `json:"data,omitempty"`
	Folders           []bwFolder     `json:"folders,omitempty"`
	Collections       []bwCollection `json:"collections,omitempty"`
	Items             []bwItem       `json:"items,omitempty"`
}

type bwFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type bwCollection struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organizationId"`
	Name           string  `json:"name"`
	ExternalID     *string `json:"externalId"`
}

type bwItem struct {
	ID              string        `json:"id,omitempty"`
	OrganizationID  *string       `json:"organizationId"`
	FolderID        *string       `json:"folderId"`
	Type            int           `json:"type"`
	Reprompt        int           `json:"reprompt"`
	Name            string        `json:"name"`
	Notes           *string       `json:"notes"`
	Favorite        bool          `json:"favorite"`
	Fields          []bwField     `json:"fields,omitempty"`
	Login           *bwLogin      `json:"login,omitempty"`
	SecureNote      *bwSecureNote `json:"secureNote,omitempty"`
	Card            *bwCard       `json:"card,omitempty"`
	IdentityRaw     *bwIdentity   `json:"identity,omitempty"`
	SSHKey          *bwSSHKey     `json:"sshKey,omitempty"`
	CollectionIDs   []string      `json:"collectionIds"`
	PasswordHistory []bwHistory   `json:"passwordHistory"`
	RevisionDate    *time.Time    `json:"revisionDate,omitempty"`
	CreationDate    *time.Time    `json:"creationDate,omitempty"`
	DeletedDate     *time.Time    `json:"deletedDate"`
	Beacon          *bwBeacon     `json:"beacon,omitempty"` // Beacon's API credential, which Bitwarden lacks
}

type bwBeacon struct {
	Type       string `json:"type"`
	Endpoint   string `json:"endpoint,omitempty"`
	Method     string `json:"method,omitempty"`
	HeaderName string `json:"headerName,omitempty"`
}

type bwField struct {
	Name     *string `json:"name"`
	Value    *string `json:"value"`
	Type     int     `json:"type"`
	LinkedID *int    `json:"linkedId"`
}

// A linked field's linkedId for a login's username and password, as Bitwarden's LoginLinkedId.
const (
	bwLinkedUsername = 100
	bwLinkedPassword = 101
)

type bwLogin struct {
	URIs     []bwURI `json:"uris"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	TOTP     *string `json:"totp"`
	// Fido2Credentials are the login's passkeys (passkeys.go); an export carries them only when it is
	// password-protected.
	Fido2Credentials []bwFido2 `json:"fido2Credentials,omitempty"`
}

type bwURI struct {
	Match *int   `json:"match"`
	URI   string `json:"uri"`
}

type bwSecureNote struct {
	Type int `json:"type"`
}

type bwCard struct {
	CardholderName *string `json:"cardholderName"`
	Brand          *string `json:"brand"`
	Number         *string `json:"number"`
	ExpMonth       *string `json:"expMonth"`
	ExpYear        *string `json:"expYear"`
	Code           *string `json:"code"`
}

type bwIdentity struct {
	Title          *string `json:"title"`
	FirstName      *string `json:"firstName"`
	MiddleName     *string `json:"middleName"`
	LastName       *string `json:"lastName"`
	Address1       *string `json:"address1"`
	Address2       *string `json:"address2"`
	Address3       *string `json:"address3"`
	City           *string `json:"city"`
	State          *string `json:"state"`
	PostalCode     *string `json:"postalCode"`
	Country        *string `json:"country"`
	Company        *string `json:"company"`
	Email          *string `json:"email"`
	Phone          *string `json:"phone"`
	SSN            *string `json:"ssn"`
	Username       *string `json:"username"`
	PassportNumber *string `json:"passportNumber"`
	LicenseNumber  *string `json:"licenseNumber"`
}

type bwSSHKey struct {
	PrivateKey     *string `json:"privateKey"`
	PublicKey      *string `json:"publicKey"`
	KeyFingerprint *string `json:"keyFingerprint"`
}

type bwHistory struct {
	LastUsedDate time.Time `json:"lastUsedDate"`
	Password     string    `json:"password"`
}

var bwMatches = []string{"domain", "host", "starts_with", "exact", "regex", "never"}

func parseBitwardenJSON(raw []byte, password string) ([]importRecord, []ImportProblem, error) {
	var ex bwExport
	if err := json.Unmarshal(raw, &ex); err != nil {
		return nil, nil, inputErr("the file is not a Bitwarden JSON export")
	}
	if ex.Encrypted && ex.PasswordProtected {
		if password == "" {
			return nil, nil, inputErr("the export is password-protected: give its password")
		}
		plain, err := decryptProtected(ex, password)
		if err != nil {
			return nil, nil, err
		}
		ex = bwExport{}
		if err := json.Unmarshal(plain, &ex); err != nil || ex.Encrypted {
			return nil, nil, inputErr("the protected export does not hold a Bitwarden JSON export")
		}
	} else if ex.Encrypted {
		return nil, nil, inputErr("an account-encrypted Bitwarden export cannot be read outside Bitwarden; export it unencrypted or password-protected")
	}
	folders := map[string]string{}
	for _, f := range ex.Folders {
		folders[f.ID] = f.Name
	}
	var out []importRecord
	var problems []ImportProblem
	for i, it := range ex.Items {
		if it.DeletedDate != nil {
			continue
		}
		var r importRecord
		switch it.Type {
		case 1:
			r = newRecord(TypeLogin, it.Name)
			l := &Login{}
			if it.Login != nil {
				l.Username, l.Password, l.TOTP = it.Login.Username, it.Login.Password, it.Login.TOTP
				for _, u := range it.Login.URIs {
					m := ""
					if u.Match != nil && *u.Match >= 0 && *u.Match < len(bwMatches) {
						m = bwMatches[*u.Match]
					}
					l.URIs = append(l.URIs, URI{URI: u.URI, Match: m})
				}
			}
			r.in.Login = l
			if it.Beacon != nil && it.Beacon.Type == TypeAPI {
				r.in.Type, r.in.Login = TypeAPI, nil
				r.in.API = &API{Endpoint: ptr(it.Beacon.Endpoint), Method: ptr(it.Beacon.Method), HeaderName: ptr(it.Beacon.HeaderName), Secret: l.Password}
			} else if it.Login != nil {
				for _, f := range it.Login.Fido2Credentials {
					pk, der, err := fromBWFido2(f, time.Now())
					if err == nil && len(l.Passkeys) >= maxPasskeys {
						err = errors.New("the login holds more than 20")
					}
					if err != nil {
						problems = append(problems, ImportProblem{Record: i + 1, Name: it.Name, Message: "a passkey was left out: " + err.Error()})
						continue
					}
					if r.keys == nil {
						r.keys = passkeyKeys{}
					}
					if _, dup := r.keys[pk.CredentialID]; dup {
						continue
					}
					l.Passkeys = append(l.Passkeys, pk)
					r.keys[pk.CredentialID] = der
				}
			}
		case 2:
			r = newRecord(TypeNote, it.Name)
		case 3:
			r = newRecord(TypeCard, it.Name)
			if c := it.Card; c != nil {
				r.in.Card = &Card{CardholderName: c.CardholderName, Brand: c.Brand, Number: c.Number, ExpMonth: c.ExpMonth, ExpYear: c.ExpYear, Code: c.Code}
			}
		case 4:
			r = newRecord(TypeIdentity, it.Name)
			if x := it.IdentityRaw; x != nil {
				r.in.Identity = &Identity{Title: x.Title, FirstName: x.FirstName, MiddleName: x.MiddleName, LastName: x.LastName,
					Address1: x.Address1, Address2: x.Address2, Address3: x.Address3, City: x.City, State: x.State, PostalCode: x.PostalCode,
					Country: x.Country, Company: x.Company, Email: x.Email, Phone: x.Phone, SSN: x.SSN, Username: x.Username,
					PassportNumber: x.PassportNumber, LicenseNumber: x.LicenseNumber}
			}
		case 5:
			r = newRecord(TypeSSHKey, it.Name)
			if k := it.SSHKey; k != nil {
				r.in.SSHKey = &SSHKey{PrivateKey: k.PrivateKey, PublicKey: k.PublicKey}
			}
		default:
			problems = append(problems, ImportProblem{Record: i + 1, Name: it.Name, Message: "unknown item type " + strconv.Itoa(it.Type)})
			continue
		}
		r.in.Notes = it.Notes
		reprompt := it.Reprompt == 1
		r.in.Reprompt = &reprompt
		for _, f := range it.Fields {
			ft, value := FieldText, f.Value
			switch f.Type {
			case 1:
				ft = FieldHidden
			case 2:
				ft = FieldBoolean
			case 3: // linked: Beacon keeps a login's links to its username and password
				if r.in.Type != TypeLogin || f.LinkedID == nil || *f.LinkedID != bwLinkedUsername && *f.LinkedID != bwLinkedPassword {
					continue
				}
				ft, value = FieldLinked, ptr(LinkedUsername)
				if *f.LinkedID == bwLinkedPassword {
					value = ptr(LinkedPassword)
				}
			}
			r.in.Fields = append(r.in.Fields, Field{Name: str(f.Name), Type: ft, Value: value})
		}
		for _, h := range it.PasswordHistory {
			r.history = append(r.history, PasswordHistory{Password: h.Password, LastUsed: h.LastUsedDate})
		}
		if it.FolderID != nil {
			r.folder = folders[*it.FolderID]
		}
		r.favourite, r.source = it.Favorite, it.ID
		out = append(out, r)
	}
	return out, problems, nil
}

// ---- CSV

func parseCSV(format, content string) ([]importRecord, []ImportProblem, error) {
	cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(content, "\ufeff")))
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	rows, err := cr.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, nil, inputErr("the file is not CSV")
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	get := func(row []string, names ...string) string {
		for _, n := range names {
			if i, ok := col[n]; ok && i < len(row) {
				return row[i]
			}
		}
		return ""
	}
	need := map[string][]string{
		FormatBitwardenCSV:   {"type", "name"},
		FormatOnePasswordCSV: {"title", "password"},
		FormatChromeCSV:      {"url", "username", "password"},
		FormatFirefoxCSV:     {"url", "username", "password"},
	}[format]
	for _, n := range need {
		if _, ok := col[n]; !ok && (n != "title" || !hasAny(col, "name")) {
			return nil, nil, inputErr("the CSV has no " + n + " column; is it the right format?")
		}
	}
	var out []importRecord
	var problems []ImportProblem
	for i, row := range rows[1:] {
		var r importRecord
		switch format {
		case FormatBitwardenCSV:
			typ := strings.ToLower(get(row, "type"))
			switch typ {
			case "login", "":
				r = newRecord(TypeLogin, get(row, "name"))
				r.in.Login = &Login{Username: ptr(get(row, "login_username")), Password: ptr(get(row, "login_password")), TOTP: ptr(get(row, "login_totp"))}
				for _, u := range strings.Split(get(row, "login_uri"), ",") {
					if u = strings.TrimSpace(u); u != "" {
						r.in.Login.URIs = append(r.in.Login.URIs, URI{URI: u})
					}
				}
			case "note":
				r = newRecord(TypeNote, get(row, "name"))
			default:
				problems = append(problems, ImportProblem{Record: i + 1, Name: get(row, "name"), Message: "unknown type " + typ})
				continue
			}
			r.in.Notes = ptr(get(row, "notes"))
			r.folder = get(row, "folder")
			r.favourite = get(row, "favorite") == "1"
			reprompt := get(row, "reprompt") == "1"
			r.in.Reprompt = &reprompt
			for _, line := range strings.Split(get(row, "fields"), "\n") {
				if name, value, ok := strings.Cut(line, ": "); ok {
					r.in.Fields = append(r.in.Fields, Field{Name: name, Type: FieldText, Value: &value})
				}
			}
		case FormatOnePasswordCSV:
			r = newRecord(TypeLogin, get(row, "title", "name"))
			r.in.Login = &Login{Username: ptr(get(row, "username")), Password: ptr(get(row, "password")), TOTP: ptr(get(row, "otpauth", "one-time password"))}
			if u := get(row, "url", "website"); u != "" {
				r.in.Login.URIs = []URI{{URI: u}}
			}
			r.in.Notes = ptr(get(row, "notes", "notesplain"))
			r.favourite = slices.Contains([]string{"true", "1"}, strings.ToLower(get(row, "favorite")))
			if tags := get(row, "tags"); tags != "" {
				r.folder = strings.TrimSpace(strings.Split(tags, ",")[0])
			}
			r.archived = strings.EqualFold(get(row, "archived"), "true")
		case FormatChromeCSV, FormatFirefoxCSV:
			u := get(row, "url")
			name := get(row, "name")
			if name == "" {
				if parsed, err := url.Parse(u); err == nil && parsed.Hostname() != "" {
					name = parsed.Hostname()
				} else {
					name = u
				}
			}
			r = newRecord(TypeLogin, name)
			r.in.Login = &Login{Username: ptr(get(row, "username")), Password: ptr(get(row, "password"))}
			if u != "" {
				r.in.Login.URIs = []URI{{URI: u}}
			}
			r.in.Notes = ptr(get(row, "note", "notes"))
		}
		out = append(out, r)
	}
	return out, problems, nil
}

func hasAny(m map[string]int, names ...string) bool {
	for _, n := range names {
		if _, ok := m[n]; ok {
			return true
		}
	}
	return false
}

// ---- KeePass 2 XML

type kpGroup struct {
	Name    string    `xml:"Name"`
	Entries []kpEntry `xml:"Entry"`
	Groups  []kpGroup `xml:"Group"`
}

type kpEntry struct {
	Strings []kpString `xml:"String"`
}

type kpString struct {
	Key   string `xml:"Key"`
	Value struct {
		Text      string `xml:",chardata"`
		Protected string `xml:"Protected,attr"`
	} `xml:"Value"`
}

func parseKeePass(content string) ([]importRecord, []ImportProblem, error) {
	var doc struct {
		XMLName xml.Name  `xml:"KeePassFile"`
		Root    []kpGroup `xml:"Root>Group"`
	}
	dec := xml.NewDecoder(io.LimitReader(bytes.NewReader([]byte(content)), MaxImport))
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, inputErr("the file is not a KeePass 2 XML export")
	}
	var out []importRecord
	var walk func(g kpGroup, path string)
	walk = func(g kpGroup, path string) {
		if g.Name == "Recycle Bin" {
			return
		}
		for _, e := range g.Entries {
			vals := map[string]string{}
			r := importRecord{folder: path}
			for _, s := range e.Strings {
				vals[s.Key] = s.Value.Text
			}
			r = newRecord(TypeLogin, vals["Title"])
			r.folder = path
			r.in.Login = &Login{Username: ptr(vals["UserName"]), Password: ptr(vals["Password"])}
			if u := vals["URL"]; u != "" {
				r.in.Login.URIs = []URI{{URI: u}}
			}
			r.in.Notes = ptr(vals["Notes"])
			if otp := vals["otp"]; otp != "" {
				r.in.Login.TOTP = &otp
			} else if b32 := vals["TimeOtp-Secret-Base32"]; b32 != "" {
				r.in.Login.TOTP = &b32
			}
			for _, s := range e.Strings {
				switch s.Key {
				case "Title", "UserName", "Password", "URL", "Notes", "otp", "TimeOtp-Secret-Base32":
					continue
				}
				ft := FieldText
				if strings.EqualFold(s.Value.Protected, "true") {
					ft = FieldHidden
				}
				v := s.Value.Text
				r.in.Fields = append(r.in.Fields, Field{Name: s.Key, Type: ft, Value: &v})
			}
			if str(r.in.Name) == "" && r.in.Login.URIs != nil {
				n := r.in.Login.URIs[0].URI
				r.in.Name = &n
			}
			out = append(out, r)
		}
		for _, sub := range g.Groups {
			next := sub.Name
			if path != "" {
				next = path + "/" + sub.Name
			}
			walk(sub, next)
		}
	}
	for _, root := range doc.Root {
		walk(kpGroup{Entries: root.Entries, Groups: root.Groups}, "")
	}
	return out, nil, nil
}

// ---- preview and commit

// keepOddTOTP moves a login's TOTP that is neither a base32 secret nor an otpauth:// URI (another
// manager's own form) to a hidden field, so that the login is still imported.
func keepOddTOTP(r *importRecord) {
	l := r.in.Login
	if l == nil || l.TOTP == nil || strings.TrimSpace(*l.TOTP) == "" {
		return
	}
	if _, err := ParseTOTP(strings.TrimSpace(*l.TOTP)); err != nil {
		v := *l.TOTP
		r.in.Fields = append(r.in.Fields, Field{Name: "TOTP", Type: FieldHidden, Value: &v})
		l.TOTP = nil
	}
}

// Import reads a file and, unless preview, adds what it holds to the caller's vault (an agent's: its
// owner's) or a collection they may edit, in one commit. Records that cannot be imported are listed and
// skipped.
func (s *Service) Import(ctx context.Context, p store.Principal, via string, in ImportInput, preview bool) (ImportPreview, error) {
	return s.importAs(ctx, func(st *state) (who, error) { return s.resolve(st.tx, p) }, via, in, preview)
}

func (s *Service) importAs(ctx context.Context, resolve func(*state) (who, error), via string, in ImportInput, preview bool) (ImportPreview, error) {
	recs, problems, err := parseImport(in)
	if err != nil {
		return ImportPreview{}, err
	}
	out := ImportPreview{ByType: map[string]int{}, Folders: []string{}, Names: []string{}, Problems: problems}
	if out.Problems == nil {
		out.Problems = []ImportProblem{}
	}
	var ok []importRecord
	for i, r := range recs {
		keepOddTOTP(&r)
		c := r.in.Content
		if _, err := validName(str(r.in.Name)); err != nil {
			out.Problems = append(out.Problems, ImportProblem{Record: i + 1, Message: "it has no name"})
			continue
		}
		if err := s.validate(r.in.Type, &c); err != nil {
			out.Problems = append(out.Problems, ImportProblem{Record: i + 1, Name: str(r.in.Name), Message: err.Error()})
			continue
		}
		r.in.Content = c
		ok = append(ok, r)
		out.ByType[r.in.Type]++
		if r.folder != "" && !slices.Contains(out.Folders, r.folder) {
			out.Folders = append(out.Folders, r.folder)
		}
		if len(out.Names) < 50 {
			out.Names = append(out.Names, str(r.in.Name))
		}
	}
	out.Total = len(ok)
	if len(ok) > 5000 {
		return ImportPreview{}, inputErr("an import has at most 5000 items")
	}
	out.Problems = append(out.Problems, s.fitFiles(ok)...)
	var written []string // the attachments' files, written before the transaction as an upload's are
	if !preview {
		if written, err = s.writeImportFiles(ok); err != nil {
			dropImportFiles(written, true)
			return ImportPreview{}, err
		}
	}
	err = s.writeWith(ctx, resolve, func(st *state, w who) error {
		var target *[]string
		if in.CollectionID != "" {
			target = &[]string{in.CollectionID}
		} else if w.user == "" {
			return inputErr("import into a collection")
		}
		probe := &itemRow{}
		if err := st.place(w, probe, target); err != nil {
			return err
		}
		// the file's folders, favourites and archive are kept in a personal vault, when w may write there
		mine := st.vaultAccess(w).canEdit()
		if !mine {
			out.Folders = []string{}
		}
		out.Problems = append(out.Problems, st.fitVault(probe.Owner, ok)...)
		for _, r := range ok {
			out.Attachments += len(r.files)
		}
		vaults, names, err := st.importCollections(w, via, in.CollectionID, ok, preview)
		if err != nil {
			return err
		}
		out.Collections = names
		if preview {
			return nil
		}
		folderIDs := map[string]string{}
		if mine {
			for _, f := range st.folders(w.user) {
				folderIDs[f.Name] = f.ID
			}
		}
		for _, r := range ok {
			it := &itemRow{ID: cmp.Or(r.id, newID()), Schema: schema, Type: r.in.Type, Name: strings.TrimSpace(str(r.in.Name)), Owner: probe.Owner,
				Collections: probe.Collections, Version: 1, Created: st.now, CreatedBy: w.name(), Updated: st.now, UpdatedBy: w.name()}
			if id := vaults[r.collection]; id != "" {
				it.Collections = []string{id}
			}
			if r.in.Reprompt != nil {
				it.Reprompt = *r.in.Reprompt
			}
			for _, f := range r.files {
				it.Attachments = append(it.Attachments, attachmentRow{ID: f.id, Name: f.name, Size: int64(len(f.data)), Key: f.key, Uploaded: st.now, UploadedBy: w.name()})
			}
			c := r.in.Content
			c.PasswordHistory = r.history[:min(len(r.history), historyKeep)]
			if secretOf(&c) != "" {
				it.PasswordChanged = st.now
			}
			it.Summary = summarise(it.Type, &c)
			if err := s.seal(it, &c); err != nil {
				return err
			}
			if err := s.sealKeys(it, r.keys); err != nil {
				return err
			}
			if err := st.saveItem(it); err != nil {
				return err
			}
			if !mine {
				continue
			}
			var pr prefs
			if w.person() { // an agent files and archives for its person, and leaves their favourites to them (mayMark)
				pr.Favourite = r.favourite
			}
			if r.archived {
				pr.Archived = st.now
			}
			if name, err := folderName(r.folder); err == nil {
				if folderIDs[name] == "" {
					f := Folder{ID: newID(), Name: name, CreatedAt: st.now, UpdatedAt: st.now}
					if err := st.putFolder(w.user, f); err != nil {
						return err
					}
					folderIDs[name] = f.ID
				}
				pr.Folder = folderIDs[name]
			}
			if err := st.setPrefs(w.user, it.ID, pr); err != nil {
				return err
			}
		}
		if err := s.nameImportFiles(ok); err != nil {
			return err
		}
		out.Imported = len(ok)
		detail := in.Format + ": " + itoa(len(ok)) + " items"
		if out.Attachments > 0 {
			detail += ", " + itoa(out.Attachments) + " attachments"
		}
		st.record(w.event(via, "vault.import", in.CollectionID, detail))
		if in.CollectionID != "" {
			st.tell(i18n.T(st.lang, "%s imported %d items into vault collection %s via %s", w.name(), len(ok), st.colls[in.CollectionID].Name, via))
		}
		return nil
	})
	// The files the import named stay; the others go, and all of them when it did not commit.
	dropImportFiles(written, err != nil && !errors.Is(err, ErrAnchorPending))
	if err != nil {
		return ImportPreview{}, err
	}
	return out, nil
}

// importCollections gives each vault the records came from (1Password's) a collection nested under
// parent, the collection imported into, named "<parent>/<vault>" as collections nest: one of that name
// w may edit, or for an owner, who may make collections, a new one with parent's members, so that the
// items reach whom the import would have given them to. A vault without one stays in parent. It
// returns each vault's collection, and the names of those the records go to; a preview makes none.
func (st *state) importCollections(w who, via, parent string, recs []importRecord, preview bool) (map[string]string, []string, error) {
	p := st.colls[parent]
	if p == nil {
		return nil, nil, nil
	}
	ids := map[string]string{}
	var names []string
	for _, r := range recs {
		vault := strings.TrimSpace(r.collection)
		if _, seen := ids[vault]; seen || vault == "" {
			continue
		}
		ids[vault] = ""
		name, err := validName(p.Name + "/" + vault)
		if err != nil {
			continue
		}
		var found *Collection
		for _, c := range st.colls {
			if c.Name == name && st.collAccess(w, c.ID).canEdit() && (found == nil || c.ID < found.ID) {
				found = c
			}
		}
		switch {
		case found != nil:
			ids[vault] = found.ID
		case !w.owner:
			continue
		case !preview:
			c := Collection{ID: newID(), Name: name, Members: slices.Clone(p.Members), Version: 1, Created: st.now, CreatedBy: w.name(), Updated: st.now}
			st.colls[c.ID] = &c
			if err := st.save(collectionKey+c.ID, c); err != nil {
				return nil, nil, err
			}
			st.record(w.event(via, "vault.collection.create", c.ID, c.Name))
			st.tell(i18n.T(st.lang, "%s created vault collection %s via %s", w.name(), c.Name, via))
			ids[vault] = c.ID
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return ids, names, nil
}
