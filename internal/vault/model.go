package vault

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Item types. The model follows Bitwarden's so that its exports round-trip; TypeAPI is Beacon's own: a
// service secret an agent can use in a request without seeing it.
const (
	TypeLogin    = "login"
	TypeNote     = "note"
	TypeCard     = "card"
	TypeIdentity = "identity"
	TypeSSHKey   = "ssh_key"
	TypeAPI      = "api"
)

// Types are the item types.
var Types = []string{TypeLogin, TypeNote, TypeCard, TypeIdentity, TypeSSHKey, TypeAPI}

// Custom field types. A linked field, as Bitwarden's, is a login's: its name is a page's field and its
// value names the login's own field (LinkedUsername or LinkedPassword) that a browser extension fills
// there, for sites whose fields have odd names. It carries no secret of its own.
const (
	FieldText    = "text"
	FieldHidden  = "hidden"
	FieldBoolean = "boolean"
	FieldLinked  = "linked"
)

// The login fields a linked field may name.
const (
	LinkedUsername = "username"
	LinkedPassword = "password"
)

// URI match types, as Bitwarden's.
var matchTypes = []string{"", "domain", "host", "starts_with", "exact", "regex", "never"}

// Field is a custom field. A hidden field's value is a secret; a linked field's value is
// LinkedUsername or LinkedPassword.
type Field struct {
	Name  string  `json:"name"`
	Type  string  `json:"type"`
	Value *string `json:"value,omitempty"`
}

// URI is one of a login's addresses, with how a browser would match it.
type URI struct {
	URI   string `json:"uri"`
	Match string `json:"match,omitempty"`
}

// Login is a login's fields. Password and TOTP are secrets. Passkeys are kept without their private
// keys, which an item's content never holds (passkeys.go).
type Login struct {
	Username *string   `json:"username,omitempty"`
	Password *string   `json:"password,omitempty"`
	TOTP     *string   `json:"totp,omitempty"`
	URIs     []URI     `json:"uris,omitempty"`
	Passkeys []Passkey `json:"passkeys,omitempty"`
}

// Card is a payment card's fields. Number and code are secrets.
type Card struct {
	CardholderName *string `json:"cardholder_name,omitempty"`
	Brand          *string `json:"brand,omitempty"`
	Number         *string `json:"number,omitempty"`
	ExpMonth       *string `json:"exp_month,omitempty"`
	ExpYear        *string `json:"exp_year,omitempty"`
	Code           *string `json:"code,omitempty"`
}

// Identity is a person's details. The document numbers are secrets.
type Identity struct {
	Title          *string `json:"title,omitempty"`
	FirstName      *string `json:"first_name,omitempty"`
	MiddleName     *string `json:"middle_name,omitempty"`
	LastName       *string `json:"last_name,omitempty"`
	Address1       *string `json:"address1,omitempty"`
	Address2       *string `json:"address2,omitempty"`
	Address3       *string `json:"address3,omitempty"`
	City           *string `json:"city,omitempty"`
	State          *string `json:"state,omitempty"`
	PostalCode     *string `json:"postal_code,omitempty"`
	Country        *string `json:"country,omitempty"`
	Company        *string `json:"company,omitempty"`
	Email          *string `json:"email,omitempty"`
	Phone          *string `json:"phone,omitempty"`
	Username       *string `json:"username,omitempty"`
	SSN            *string `json:"ssn,omitempty"`
	PassportNumber *string `json:"passport_number,omitempty"`
	LicenseNumber  *string `json:"license_number,omitempty"`
}

// SSHKey is a key pair. The private key is a secret.
type SSHKey struct {
	PrivateKey  *string `json:"private_key,omitempty"`
	PublicKey   *string `json:"public_key,omitempty"`
	Fingerprint *string `json:"fingerprint,omitempty"`
}

// API is a service secret and the HTTPS requests it may be sent in: to the endpoint and what is under it,
// with Method (GET when there is none) or, when the caller asks for it, one of Methods. The secret is a
// secret.
type API struct {
	Endpoint   *string  `json:"endpoint,omitempty"`
	Method     *string  `json:"method,omitempty"`
	Methods    []string `json:"methods,omitempty"`
	HeaderName *string  `json:"header_name,omitempty"`
	Secret     *string  `json:"secret,omitempty"`
}

// PasswordHistory is a login password that was replaced, and when.
type PasswordHistory struct {
	Password string    `json:"password"`
	LastUsed time.Time `json:"last_used"`
}

// Content is an item's whole content, sealed in its row. Pointer fields let a change say "keep".
type Content struct {
	Notes           *string           `json:"notes,omitempty"`
	Fields          []Field           `json:"fields,omitempty"`
	Login           *Login            `json:"login,omitempty"`
	Card            *Card             `json:"card,omitempty"`
	Identity        *Identity         `json:"identity,omitempty"`
	SSHKey          *SSHKey           `json:"ssh_key,omitempty"`
	API             *API              `json:"api,omitempty"`
	PasswordHistory []PasswordHistory `json:"password_history,omitempty"`
}

// Summary is what a list shows of an item without opening its sealed content: never a secret.
type Summary struct {
	Username     string `json:"username,omitempty"`
	URIs         []URI  `json:"uris,omitempty"`
	CardBrand    string `json:"card_brand,omitempty"`
	CardLast4    string `json:"card_last4,omitempty"`
	IdentityName string `json:"identity_name,omitempty"`
	Fingerprint  string `json:"fingerprint,omitempty"`
	Endpoint     string `json:"endpoint,omitempty"`
	Method       string `json:"method,omitempty"`
	// Methods are the methods an API credential may be used with besides Method.
	Methods     []string `json:"methods,omitempty"`
	HeaderName  string   `json:"header_name,omitempty"`
	HasPassword bool     `json:"has_password,omitempty"`
	HasTOTP     bool     `json:"has_totp,omitempty"`
	// Passkeys are a login's passkeys as a list names them: for which site and which account.
	Passkeys []PasskeySummary `json:"passkeys,omitempty"`
	// EmptySecrets are a card's or an identity's secret fields that hold nothing (number, code, ssn,
	// passport_number, license_number), so that a view leaves them out. An item last saved by an
	// earlier version lists none.
	EmptySecrets []string `json:"empty_secrets,omitempty"`
}

// secretField is a secret field's name, as a reveal names it, and its value.
type secretField struct {
	name  string
	value *string
}

// emptyOf names the fields that hold nothing, in the order given.
func emptyOf(fields ...secretField) []string {
	var out []string
	for _, f := range fields {
		if str(f.value) == "" {
			out = append(out, f.name)
		}
	}
	return out
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func summarise(typ string, c *Content) Summary {
	var s Summary
	switch typ {
	case TypeLogin:
		if c.Login != nil {
			s.Username = str(c.Login.Username)
			s.URIs = slices.Clone(c.Login.URIs)
			s.HasPassword = str(c.Login.Password) != ""
			s.HasTOTP = str(c.Login.TOTP) != ""
			for _, k := range c.Login.Passkeys {
				s.Passkeys = append(s.Passkeys, PasskeySummary{CredentialID: k.CredentialID, RPID: k.RPID, UserName: k.UserName})
			}
		}
	case TypeCard:
		if c.Card != nil {
			s.CardBrand = str(c.Card.Brand)
			if n := digitsOnly(str(c.Card.Number)); len(n) >= 4 {
				s.CardLast4 = n[len(n)-4:]
			}
			s.EmptySecrets = emptyOf(secretField{"number", c.Card.Number}, secretField{"code", c.Card.Code})
		}
	case TypeIdentity:
		if c.Identity != nil {
			s.IdentityName = strings.TrimSpace(strings.Join(slices.DeleteFunc([]string{str(c.Identity.FirstName), str(c.Identity.LastName)}, func(x string) bool { return x == "" }), " "))
			s.EmptySecrets = emptyOf(secretField{"ssn", c.Identity.SSN}, secretField{"passport_number", c.Identity.PassportNumber},
				secretField{"license_number", c.Identity.LicenseNumber})
		}
	case TypeSSHKey:
		if c.SSHKey != nil {
			s.Fingerprint = str(c.SSHKey.Fingerprint)
		}
	case TypeAPI:
		if c.API != nil {
			s.Endpoint = str(c.API.Endpoint)
			s.Method = str(c.API.Method)
			s.Methods = slices.Clone(c.API.Methods)
			s.HeaderName = str(c.API.HeaderName)
			s.HasPassword = str(c.API.Secret) != ""
		}
	}
	return s
}

func digitsOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// withoutSecrets is c with every secret removed: what a list, a detail without reveal and the
// view-without-secrets permission show.
func withoutSecrets(c Content) Content {
	out := Content{Notes: c.Notes}
	for _, f := range c.Fields {
		if f.Type == FieldHidden {
			f.Value = nil
		}
		out.Fields = append(out.Fields, f)
	}
	if c.Login != nil {
		out.Login = &Login{Username: c.Login.Username, URIs: c.Login.URIs, Passkeys: c.Login.Passkeys}
	}
	if c.Card != nil {
		cc := *c.Card
		cc.Number, cc.Code = nil, nil
		out.Card = &cc
	}
	if c.Identity != nil {
		id := *c.Identity
		id.SSN, id.PassportNumber, id.LicenseNumber = nil, nil, nil
		out.Identity = &id
	}
	if c.SSHKey != nil {
		out.SSHKey = &SSHKey{PublicKey: c.SSHKey.PublicKey, Fingerprint: c.SSHKey.Fingerprint}
	}
	if c.API != nil {
		out.API = &API{Endpoint: c.API.Endpoint, Method: c.API.Method, Methods: c.API.Methods, HeaderName: c.API.HeaderName}
	}
	return out
}

// secretsOf lists the secret values in c, to keep them out of names, notes and URIs, and for the
// redaction of what a service answers to a use.
func secretsOf(c *Content) []string {
	var out []string
	add := func(p *string) {
		if v := str(p); v != "" {
			out = append(out, v)
		}
	}
	for _, f := range c.Fields {
		if f.Type == FieldHidden {
			add(f.Value)
		}
	}
	if c.Login != nil {
		add(c.Login.Password)
		add(c.Login.TOTP)
	}
	if c.Card != nil {
		add(c.Card.Number)
		add(c.Card.Code)
	}
	if c.Identity != nil {
		add(c.Identity.SSN)
		add(c.Identity.PassportNumber)
		add(c.Identity.LicenseNumber)
	}
	if c.SSHKey != nil {
		add(c.SSHKey.PrivateKey)
	}
	if c.API != nil {
		add(c.API.Secret)
	}
	return out
}

// ---- validation

func lineOK(s string, maxRunes int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxRunes && !strings.ContainsFunc(s, unicode.IsControl)
}

func textOK(s string, maxBytes int) bool {
	return utf8.ValidString(s) && len(s) <= maxBytes && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f
	})
}

func lines(maxRunes int, ps ...*string) bool {
	for _, p := range ps {
		if p != nil && !lineOK(*p, maxRunes) {
			return false
		}
	}
	return true
}

// tidy trims single-line values and drops empty ones, so a stored content has no empty pointers.
func tidy(ps ...**string) {
	for _, p := range ps {
		if *p == nil {
			continue
		}
		v := strings.TrimSpace(**p)
		if v == "" {
			*p = nil
		} else {
			*p = &v
		}
	}
}

func dropEmpty(ps ...**string) {
	for _, p := range ps {
		if *p != nil && **p == "" {
			*p = nil
		}
	}
}

// validate checks and tidies c for an item of typ; s (the service) checks an API item's endpoint.
func (s *Service) validate(typ string, c *Content) error {
	dropEmpty(&c.Notes)
	if c.Notes != nil && !textOK(*c.Notes, 10000) {
		return inputErr("notes are at most 10000 bytes of text")
	}
	if len(c.Fields) > 50 {
		return inputErr("an item has at most 50 custom fields")
	}
	for i := range c.Fields {
		f := &c.Fields[i]
		f.Name = strings.TrimSpace(f.Name)
		if f.Type == "" {
			f.Type = FieldText
		}
		if !slices.Contains([]string{FieldText, FieldHidden, FieldBoolean, FieldLinked}, f.Type) || !lineOK(f.Name, 200) {
			return inputErr("a custom field has a name of at most 200 characters and the type text, hidden, boolean or linked")
		}
		if f.Value != nil && !textOK(*f.Value, 5000) {
			return inputErr("a custom field's value is at most 5000 bytes of text")
		}
		if f.Type == FieldBoolean && f.Value != nil && *f.Value != "true" && *f.Value != "false" {
			return inputErr("a boolean field's value is true or false")
		}
		if f.Type == FieldLinked {
			if typ != TypeLogin {
				return inputErr("a linked field is a login's")
			}
			if v := str(f.Value); v != LinkedUsername && v != LinkedPassword || f.Name == "" {
				return inputErr("a linked field names the page's field and links it to the login's username or password")
			}
		}
	}
	// Only the section of the item's type is kept.
	login, card, identity, key, api := c.Login, c.Card, c.Identity, c.SSHKey, c.API
	c.Login, c.Card, c.Identity, c.SSHKey, c.API = nil, nil, nil, nil, nil
	var ok bool
	switch typ {
	case TypeLogin:
		if login == nil {
			login = &Login{}
		}
		tidy(&login.Username, &login.TOTP)
		dropEmpty(&login.Password)
		if !lines(500, login.Username) || login.Password != nil && !lineOK(*login.Password, 5000) || !lines(2000, login.TOTP) {
			return inputErr("a login's username, password or TOTP is too long or has control characters")
		}
		if login.TOTP != nil {
			if _, err := ParseTOTP(*login.TOTP); err != nil {
				return inputErr("the TOTP is neither a base32 secret nor an otpauth:// URI")
			}
		}
		if len(login.URIs) > 50 {
			return inputErr("a login has at most 50 URIs")
		}
		uris := login.URIs[:0]
		for _, u := range login.URIs {
			u.URI = strings.TrimSpace(u.URI)
			if u.URI == "" {
				continue
			}
			if !lineOK(u.URI, 2000) || !slices.Contains(matchTypes, u.Match) {
				return inputErr("a URI is at most 2000 characters, with the match domain, host, starts_with, exact, regex or never")
			}
			uris = append(uris, u)
		}
		login.URIs = uris
		if err := validPasskeys(login.Passkeys); err != nil {
			return err
		}
		c.Login = login
	case TypeCard:
		if card == nil {
			card = &Card{}
		}
		tidy(&card.CardholderName, &card.Brand, &card.Number, &card.ExpMonth, &card.ExpYear, &card.Code)
		if !lines(200, card.CardholderName, card.Brand, card.Number, card.ExpMonth, card.ExpYear, card.Code) {
			return inputErr("a card's fields are at most 200 characters each")
		}
		c.Card = card
	case TypeIdentity:
		if identity == nil {
			identity = &Identity{}
		}
		i := identity
		tidy(&i.Title, &i.FirstName, &i.MiddleName, &i.LastName, &i.Address1, &i.Address2, &i.Address3, &i.City, &i.State,
			&i.PostalCode, &i.Country, &i.Company, &i.Email, &i.Phone, &i.Username, &i.SSN, &i.PassportNumber, &i.LicenseNumber)
		if !lines(300, i.Title, i.FirstName, i.MiddleName, i.LastName, i.Address1, i.Address2, i.Address3, i.City, i.State,
			i.PostalCode, i.Country, i.Company, i.Email, i.Phone, i.Username, i.SSN, i.PassportNumber, i.LicenseNumber) {
			return inputErr("an identity's fields are at most 300 characters each")
		}
		c.Identity = i
	case TypeSSHKey:
		if key == nil {
			key = &SSHKey{}
		}
		dropEmpty(&key.PrivateKey)
		tidy(&key.PublicKey, &key.Fingerprint)
		if key.PrivateKey != nil && !textOK(*key.PrivateKey, 32768) || !lines(16384, key.PublicKey) {
			return inputErr("an SSH key is at most 32 KiB of text")
		}
		if err := completeSSHKey(key); err != nil {
			return err
		}
		c.SSHKey = key
	case TypeAPI:
		if api == nil {
			api = &API{}
		}
		tidy(&api.Endpoint, &api.Method, &api.HeaderName)
		dropEmpty(&api.Secret)
		if api.Secret != nil && (len(*api.Secret) > 8192 || strings.ContainsFunc(*api.Secret, func(r rune) bool { return r < ' ' || r == 0x7f })) {
			return inputErr("an API secret is at most 8 KiB, without control characters")
		}
		if api.Method != nil {
			m := strings.ToUpper(*api.Method)
			if !slices.Contains(methods, m) {
				return inputErr("the method is GET, HEAD, POST, PUT, PATCH or DELETE")
			}
			api.Method = &m
		}
		if api.Methods, ok = tidyMethods(api.Methods); !ok {
			return inputErr("the methods are among GET, HEAD, POST, PUT, PATCH and DELETE")
		}
		if api.HeaderName != nil {
			lower := strings.ToLower(*api.HeaderName)
			if !headerRE.MatchString(*api.HeaderName) || lower == "host" || lower == "content-length" || lower == "transfer-encoding" {
				return inputErr("the header name is not one a secret may be sent in")
			}
		}
		if api.Endpoint != nil {
			if !s.allowedTarget(*api.Endpoint) {
				return inputErr("the endpoint is a fixed https:// address without a query, fragment or credentials, on an allowed host")
			}
		}
		c.API = api
	case TypeNote:
	default:
		return inputErr("the type is login, note, card, identity, ssh_key or api")
	}
	return nil
}

// tidyMethods are the methods named, each once and in the order Beacon lists them; none for an empty list,
// and false when one is none of them.
func tidyMethods(named []string) ([]string, bool) {
	upper := make([]string, 0, len(named))
	for _, m := range named {
		m = strings.ToUpper(strings.TrimSpace(m))
		if !slices.Contains(methods, m) {
			return nil, false
		}
		upper = append(upper, m)
	}
	var out []string
	for _, m := range methods {
		if slices.Contains(upper, m) {
			out = append(out, m)
		}
	}
	return out, true
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !lineOK(name, 200) {
		return "", inputErr("the name is 1 to 200 characters")
	}
	return name, nil
}

// secretsInPlainSight reports whether a secret of c appears in what a list shows (name, summary).
func secretsInPlainSight(name string, sum Summary, c *Content) bool {
	plain := name + "\x00" + sum.Username + "\x00" + sum.Endpoint
	for _, u := range sum.URIs {
		plain += "\x00" + u.URI
	}
	for _, v := range secretsOf(c) {
		if len(v) >= 6 && strings.Contains(plain, v) {
			return true
		}
	}
	return false
}
