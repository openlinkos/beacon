// Package webauthn checks passkeys and security keys (Web Authentication, Level 3) for people's sign-in:
// the options a browser passes to navigator.credentials.create() and get(), and the answers it sends
// back. It depends on nothing outside the standard library: the CBOR it needs is decoded in cbor.go,
// the keys in cose.go.
//
// A registration is checked for its client data (type webauthn.create, the challenge Beacon issued, the
// one origin of public_url, not from a frame of another site), its authenticator data (the hash of the
// relying party ID, the user present, the user verified when asked for, a credential and its public key)
// and its attestation statement: "none" is taken as it is; "packed" self-attestation has its signature
// checked with the new key; any other format, or packed attestation with a certificate, is taken as
// "none". Certificate chains are not checked, so Beacon does not learn or trust who made an
// authenticator, as most relying parties do not. An assertion is checked the same way (type
// webauthn.get), and its signature over the authenticator data and the hash of the client data with the
// credential's stored key. Whether its sign counter went backwards is the caller's to judge against the
// counter it stored.
package webauthn

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Errors of a registration or an assertion. Each says what did not hold; none carries the challenge.
var (
	// ErrUnavailable means public_url does not name a host passkeys can be bound to.
	ErrUnavailable = errors.New("passkeys need public_url set to Beacon's https address with a domain name, such as https://beacon.example.com: its host is the relying party ID")
	// ErrMalformed means the browser's answer is not a WebAuthn credential Beacon can read.
	ErrMalformed = errors.New("the answer is not a WebAuthn credential Beacon can read")
	// ErrType means the client data is of the other ceremony.
	ErrType = errors.New("the client data is for another kind of request")
	// ErrChallenge means the client data answers another challenge.
	ErrChallenge = errors.New("the client data answers another challenge")
	// ErrOrigin means the client data comes from another origin, or from a frame of another site.
	ErrOrigin = errors.New("the request came from another origin than Beacon's public_url")
	// ErrRPID means the authenticator data is for another relying party ID.
	ErrRPID = errors.New("the authenticator signed for another relying party ID")
	// ErrUserPresence means the authenticator did not see the person.
	ErrUserPresence = errors.New("the authenticator did not confirm that the person was present")
	// ErrUserVerification means the authenticator did not verify the person (PIN, biometrics) where it must.
	ErrUserVerification = errors.New("the authenticator did not verify the person with a PIN or biometrics")
	// ErrNoCredential means a registration carries no credential.
	ErrNoCredential = errors.New("the authenticator data carries no new credential")
	// ErrAttestation means a packed self-attestation's signature does not verify.
	ErrAttestation = errors.New("the attestation statement does not verify")
)

// Bytes is binary data in WebAuthn's JSON forms: base64url without padding (padding is tolerated).
type Bytes []byte

// MarshalJSON writes base64url without padding.
func (b Bytes) MarshalJSON() ([]byte, error) {
	return json.Marshal(base64.RawURLEncoding.EncodeToString(b))
}

// UnmarshalJSON reads base64url, with or without padding; null is empty.
func (b *Bytes) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*b = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return fmt.Errorf("not base64url: %w", err)
	}
	*b = raw
	return nil
}

// Encode is b in base64url without padding: how a credential's ID is written.
func Encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// RelyingParty is Beacon as WebAuthn sees it: ID, the host of public_url, which credentials are bound
// to, and Origin, the one origin its pages are served from.
type RelyingParty struct {
	ID     string
	Origin string
	Name   string
}

// NewRelyingParty reads the relying party from public_url: an https URL whose host is a domain name, or
// http on localhost. An IP address cannot be a relying party ID.
func NewRelyingParty(publicURL string) (RelyingParty, error) {
	u, err := url.Parse(strings.TrimSpace(publicURL))
	if err != nil || u.Host == "" || u.User != nil {
		return RelyingParty{}, ErrUnavailable
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	secure := u.Scheme == "https" || u.Scheme == "http" && local
	if _, err := netip.ParseAddr(host); host == "" || err == nil || !secure {
		return RelyingParty{}, ErrUnavailable
	}
	origin := u.Scheme + "://" + host
	defaultPort := map[string]string{"https": "443", "http": "80"}[u.Scheme]
	if p := u.Port(); p != "" && p != defaultPort {
		origin += ":" + p
	}
	return RelyingParty{ID: host, Origin: origin, Name: "Beacon"}, nil
}

// ---- options for the browser

// Descriptor names a credential to the browser: one to exclude from a registration, or one an
// assertion may use.
type Descriptor struct {
	Type       string   `json:"type"`
	ID         Bytes    `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

// CredentialDescriptor is the descriptor of a credential with this ID and these transports.
func CredentialDescriptor(id []byte, transports []string) Descriptor {
	return Descriptor{Type: "public-key", ID: id, Transports: transports}
}

// CreationOptions are the options of navigator.credentials.create(), in WebAuthn's JSON form
// (PublicKeyCredentialCreationOptionsJSON).
type CreationOptions struct {
	Challenge              Bytes           `json:"challenge"`
	RP                     RPEntity        `json:"rp"`
	User                   UserEntity      `json:"user"`
	PubKeyCredParams       []CredParam     `json:"pubKeyCredParams"`
	Timeout                int64           `json:"timeout"`
	ExcludeCredentials     []Descriptor    `json:"excludeCredentials"`
	AuthenticatorSelection Selection       `json:"authenticatorSelection"`
	Attestation            string          `json:"attestation"`
	Extensions             map[string]bool `json:"extensions"`
}

// RPEntity names the relying party to the person.
type RPEntity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// UserEntity is the account a new credential is for: ID is its user handle, random and never the
// username.
type UserEntity struct {
	ID          Bytes  `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// CredParam is an algorithm a new credential may use.
type CredParam struct {
	Type string `json:"type"`
	Alg  int64  `json:"alg"`
}

// Selection is what kind of authenticator a registration asks for.
type Selection struct {
	ResidentKey        string `json:"residentKey"`
	RequireResidentKey bool   `json:"requireResidentKey"`
	UserVerification   string `json:"userVerification"`
}

// RequestOptions are the options of navigator.credentials.get(), in WebAuthn's JSON form
// (PublicKeyCredentialRequestOptionsJSON).
type RequestOptions struct {
	Challenge        Bytes        `json:"challenge"`
	Timeout          int64        `json:"timeout"`
	RPID             string       `json:"rpId"`
	AllowCredentials []Descriptor `json:"allowCredentials"`
	UserVerification string       `json:"userVerification"`
}

// Creation is the options to register a credential for the user: a passkey (a discoverable credential,
// the person verified) or a security key (any credential, verified when the key can). exclude are the
// account's credentials already, which the browser does not make again.
func (rp RelyingParty) Creation(challenge, userID []byte, name, displayName string, exclude []Descriptor, passkey bool, timeout time.Duration) CreationOptions {
	sel := Selection{ResidentKey: "discouraged", UserVerification: "preferred"}
	if passkey {
		sel = Selection{ResidentKey: "required", RequireResidentKey: true, UserVerification: "required"}
	}
	params := make([]CredParam, 0, len(Algorithms))
	for _, alg := range Algorithms {
		params = append(params, CredParam{Type: "public-key", Alg: alg})
	}
	if exclude == nil {
		exclude = []Descriptor{}
	}
	return CreationOptions{Challenge: challenge, RP: RPEntity{ID: rp.ID, Name: rp.Name}, User: UserEntity{ID: userID, Name: name, DisplayName: displayName},
		PubKeyCredParams: params, Timeout: timeout.Milliseconds(), ExcludeCredentials: exclude, AuthenticatorSelection: sel, Attestation: "none",
		Extensions: map[string]bool{"credProps": true}}
}

// Request is the options to sign in with a credential: allow empty for a discoverable credential the
// person picks (a passkey), or the account's credentials for the second step. userVerification is
// "required" or "preferred".
func (rp RelyingParty) Request(challenge []byte, allow []Descriptor, userVerification string, timeout time.Duration) RequestOptions {
	if allow == nil {
		allow = []Descriptor{}
	}
	return RequestOptions{Challenge: challenge, Timeout: timeout.Milliseconds(), RPID: rp.ID, AllowCredentials: allow, UserVerification: userVerification}
}

// ---- what the browser answers

// Registration is the browser's answer to create(), in WebAuthn's JSON form (RegistrationResponseJSON);
// fields it may add besides are ignored.
type Registration struct {
	ID       string `json:"id"`
	RawID    Bytes  `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    Bytes    `json:"clientDataJSON"`
		AttestationObject Bytes    `json:"attestationObject"`
		Transports        []string `json:"transports"`
	} `json:"response"`
	ClientExtensionResults struct {
		CredProps *struct {
			RK *bool `json:"rk"`
		} `json:"credProps"`
	} `json:"clientExtensionResults"`
}

// Assertion is the browser's answer to get(), in WebAuthn's JSON form (AuthenticationResponseJSON).
type Assertion struct {
	ID       string `json:"id"`
	RawID    Bytes  `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    Bytes `json:"clientDataJSON"`
		AuthenticatorData Bytes `json:"authenticatorData"`
		Signature         Bytes `json:"signature"`
		UserHandle        Bytes `json:"userHandle"`
	} `json:"response"`
}

// maxCredentialID is the longest credential ID WebAuthn allows.
const maxCredentialID = 1023

// ParseRegistration reads a registration from its JSON.
func ParseRegistration(raw []byte) (Registration, error) {
	var r Registration
	if err := json.Unmarshal(raw, &r); err != nil {
		return Registration{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := checkID(r.Type, r.ID, r.RawID); err != nil {
		return Registration{}, err
	}
	if len(r.Response.ClientDataJSON) == 0 || len(r.Response.AttestationObject) == 0 {
		return Registration{}, fmt.Errorf("%w: no client data or attestation object", ErrMalformed)
	}
	return r, nil
}

// ParseAssertion reads an assertion from its JSON.
func ParseAssertion(raw []byte) (Assertion, error) {
	var a Assertion
	if err := json.Unmarshal(raw, &a); err != nil {
		return Assertion{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := checkID(a.Type, a.ID, a.RawID); err != nil {
		return Assertion{}, err
	}
	if len(a.Response.ClientDataJSON) == 0 || len(a.Response.AuthenticatorData) == 0 || len(a.Response.Signature) == 0 {
		return Assertion{}, fmt.Errorf("%w: no client data, authenticator data or signature", ErrMalformed)
	}
	return a, nil
}

func checkID(typ, id string, raw []byte) error {
	switch {
	case typ != "public-key":
		return fmt.Errorf("%w: the type is not public-key", ErrMalformed)
	case len(raw) == 0 || len(raw) > maxCredentialID:
		return fmt.Errorf("%w: a credential ID of 1 to %d bytes", ErrMalformed, maxCredentialID)
	case id != Encode(raw):
		return fmt.Errorf("%w: id and rawId differ", ErrMalformed)
	}
	return nil
}

// ---- client data

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func parseClientData(raw []byte) (clientData, []byte, error) {
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return clientData{}, nil, fmt.Errorf("%w: the client data is not JSON", ErrMalformed)
	}
	challenge, err := base64.RawURLEncoding.DecodeString(c.Challenge)
	if err != nil || len(challenge) < 16 || len(challenge) > 64 {
		return clientData{}, nil, fmt.Errorf("%w: the client data's challenge", ErrMalformed)
	}
	return c, challenge, nil
}

// ClientChallenge is the challenge a clientDataJSON answers, so that the ceremony that issued it can be
// found. Nothing else in it is checked here.
func ClientChallenge(clientDataJSON []byte) ([]byte, error) {
	_, challenge, err := parseClientData(clientDataJSON)
	return challenge, err
}

// checkClientData checks the client data's type, challenge and origin.
func (rp RelyingParty) checkClientData(raw []byte, typ string, challenge []byte) error {
	c, got, err := parseClientData(raw)
	switch {
	case err != nil:
		return err
	case c.Type != typ:
		return ErrType
	case len(challenge) == 0 || subtle.ConstantTimeCompare(got, challenge) != 1:
		return ErrChallenge
	case rp.Origin == "" || c.Origin != rp.Origin || c.CrossOrigin:
		return ErrOrigin
	}
	return nil
}

// ---- authenticator data

// The flags of authenticator data.
const (
	flagUP = 0x01 // the user was present
	flagUV = 0x04 // the user was verified
	flagBE = 0x08 // the credential may be backed up (synced)
	flagBS = 0x10 // the credential is backed up
	flagAT = 0x40 // attested credential data follows
	flagED = 0x80 // extension outputs follow
)

type authData struct {
	rpIDHash  []byte
	flags     byte
	signCount uint32
	aaguid    []byte
	credID    []byte
	credKey   []byte // the COSE_Key, as the authenticator wrote it
	pubKey    PublicKey
}

func parseAuthData(b []byte) (authData, error) {
	bad := func(why string) (authData, error) {
		return authData{}, fmt.Errorf("%w: the authenticator data: %s", ErrMalformed, why)
	}
	if len(b) < 37 {
		return bad("too short")
	}
	a := authData{rpIDHash: b[:32], flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	rest := b[37:]
	if a.flags&flagBE == 0 && a.flags&flagBS != 0 {
		return bad("backed up without being eligible")
	}
	if a.flags&flagAT != 0 {
		if len(rest) < 18 {
			return bad("the credential data is cut short")
		}
		a.aaguid = rest[:16]
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n == 0 || n > maxCredentialID || len(rest) < n {
			return bad("the credential ID's length")
		}
		a.credID, rest = rest[:n], rest[n:]
		v, after, err := Decode(rest)
		if err != nil {
			return bad("the credential public key: " + err.Error())
		}
		a.credKey = rest[:len(rest)-len(after)]
		if a.pubKey, err = publicKey(v); err != nil {
			return authData{}, err
		}
		rest = after
	}
	if a.flags&flagED != 0 {
		v, after, err := Decode(rest)
		if err != nil || v.Kind != KindMap {
			return bad("the extension outputs")
		}
		rest = after
	}
	if len(rest) != 0 {
		return bad("bytes left over")
	}
	return a, nil
}

// check checks the relying party ID's hash and the flags every ceremony needs.
func (rp RelyingParty) check(a authData, requireUV bool) error {
	want := sha256.Sum256([]byte(rp.ID))
	switch {
	case subtle.ConstantTimeCompare(a.rpIDHash, want[:]) != 1:
		return ErrRPID
	case a.flags&flagUP == 0:
		return ErrUserPresence
	case requireUV && a.flags&flagUV == 0:
		return ErrUserVerification
	}
	return nil
}

// ---- registration

// Credential is a new credential, checked: what Beacon keeps of it.
type Credential struct {
	ID             []byte
	PublicKey      []byte // the COSE_Key
	Alg            int64
	SignCount      uint32
	AAGUID         []byte // 16 bytes, all zero when the authenticator does not say
	Transports     []string
	Discoverable   *bool // what the browser said (credProps), if it did
	UserVerified   bool
	BackupEligible bool
	Format         string // the attestation statement's format, as given
}

// transports are the transports a credential may name; others are dropped.
var transports = []string{"usb", "nfc", "ble", "smart-card", "hybrid", "internal"}

// VerifyRegistration checks a registration against the challenge Beacon issued for it. requireUV asks
// for the person verified, as a passkey must be.
func (rp RelyingParty) VerifyRegistration(reg Registration, challenge []byte, requireUV bool) (Credential, error) {
	if err := rp.checkClientData(reg.Response.ClientDataJSON, "webauthn.create", challenge); err != nil {
		return Credential{}, err
	}
	att, err := DecodeAll(reg.Response.AttestationObject)
	if err != nil || att.Kind != KindMap {
		return Credential{}, fmt.Errorf("%w: the attestation object", ErrMalformed)
	}
	format, ok1 := att.GetText("fmt")
	stmt, ok2 := att.GetText("attStmt")
	rawAuth, ok3 := att.GetText("authData")
	if !ok1 || !ok2 || !ok3 || format.Kind != KindText || stmt.Kind != KindMap || rawAuth.Kind != KindBytes {
		return Credential{}, fmt.Errorf("%w: the attestation object lacks fmt, attStmt or authData", ErrMalformed)
	}
	a, err := parseAuthData(rawAuth.Bytes)
	if err != nil {
		return Credential{}, err
	}
	if err := rp.check(a, requireUV); err != nil {
		return Credential{}, err
	}
	if a.flags&flagAT == 0 {
		return Credential{}, ErrNoCredential
	}
	if !bytes.Equal(a.credID, reg.RawID) {
		return Credential{}, fmt.Errorf("%w: the credential ID differs from rawId", ErrMalformed)
	}
	if format.Text == "packed" {
		if err := packedSelf(stmt, a, rawAuth.Bytes, reg.Response.ClientDataJSON); err != nil {
			return Credential{}, err
		}
	}
	c := Credential{ID: slices.Clone(a.credID), PublicKey: slices.Clone(a.credKey), Alg: a.pubKey.Alg, SignCount: a.signCount,
		AAGUID: slices.Clone(a.aaguid), UserVerified: a.flags&flagUV != 0, BackupEligible: a.flags&flagBE != 0, Format: format.Text}
	for _, t := range reg.Response.Transports {
		if slices.Contains(transports, t) && !slices.Contains(c.Transports, t) {
			c.Transports = append(c.Transports, t)
		}
	}
	if cp := reg.ClientExtensionResults.CredProps; cp != nil && cp.RK != nil {
		rk := *cp.RK
		c.Discoverable = &rk
	}
	return c, nil
}

// packedSelf checks a packed attestation statement made with the credential's own key (self
// attestation). One with a certificate (x5c) is taken as "none": Beacon checks no certificate chains.
func packedSelf(stmt Value, a authData, rawAuth, clientDataJSON []byte) error {
	if _, full := stmt.GetText("x5c"); full {
		return nil
	}
	alg, ok1 := stmt.GetText("alg")
	sig, ok2 := stmt.GetText("sig")
	if !ok1 || !ok2 || alg.Kind != KindInt || sig.Kind != KindBytes || alg.Int != a.pubKey.Alg {
		return ErrAttestation
	}
	if a.pubKey.Verify(signedData(rawAuth, clientDataJSON), sig.Bytes) != nil {
		return ErrAttestation
	}
	return nil
}

// signedData is what an authenticator signs: its data, then the hash of the client data.
func signedData(rawAuth, clientDataJSON []byte) []byte {
	sum := sha256.Sum256(clientDataJSON)
	out := make([]byte, 0, len(rawAuth)+len(sum))
	return append(append(out, rawAuth...), sum[:]...)
}

// ---- assertion

// Asserted is what a checked assertion says: the authenticator's sign counter, and whether it verified
// the person.
type Asserted struct {
	SignCount    uint32
	UserVerified bool
}

// VerifyAssertion checks an assertion against the challenge Beacon issued and the credential's stored
// public key (a COSE_Key). requireUV asks for the person verified, as signing in with a passkey alone
// must.
func (rp RelyingParty) VerifyAssertion(as Assertion, challenge, publicKey []byte, requireUV bool) (Asserted, error) {
	if err := rp.checkClientData(as.Response.ClientDataJSON, "webauthn.get", challenge); err != nil {
		return Asserted{}, err
	}
	a, err := parseAuthData(as.Response.AuthenticatorData)
	if err != nil {
		return Asserted{}, err
	}
	if a.flags&flagAT != 0 {
		return Asserted{}, fmt.Errorf("%w: an assertion carries no new credential", ErrMalformed)
	}
	if err := rp.check(a, requireUV); err != nil {
		return Asserted{}, err
	}
	key, err := ParsePublicKey(publicKey)
	if err != nil {
		return Asserted{}, err
	}
	if err := key.Verify(signedData(as.Response.AuthenticatorData, as.Response.ClientDataJSON), as.Response.Signature); err != nil {
		return Asserted{}, err
	}
	return Asserted{SignCount: a.signCount, UserVerified: a.flags&flagUV != 0}, nil
}
