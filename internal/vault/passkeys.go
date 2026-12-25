package vault

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/webauthn"
)

// Passkeys kept in logins, as Bitwarden keeps them: when a site calls navigator.credentials.create() or
// get(), Beacon's browser extension may answer in place of the browser's own authenticator, as the person
// chooses, and Beacon is the authenticator. It makes the key pair and keeps the private key sealed apart
// from the item's content (itemRow.Keys), so that nothing that answers with the content (a reveal, an
// agent's read, an emergency contact's look, a clone) can carry it; it signs each assertion itself, after
// checking that the site is the passkey's, and records the use first. The key leaves Beacon only in a
// password-protected export.
//
// Beacon answers what an authenticator and its browser give a site: a registration with an attestation
// of format "none" and authenticator data with Beacon's AAGUID, the person present and verified, and the
// credential backed up (it lives in Beacon, not on one device); an assertion signed with ES256, its
// counter one more each time. Beacon writes the client data itself, from the page's origin the extension
// reports and the site's challenge, and signs only for a relying party ID that is the origin's host or a
// registrable suffix of it, as a browser allows, so that each signature names the site it is for.
//
// Making and using a passkey asks for a sign-in, or the password entered again, within the last 15
// minutes, in the console as in the browser extension, and for the password every time for a reprompt
// login (vouch). That is the user verification Beacon reports to the site.

// AAGUID is Beacon's authenticator AAGUID, 6d094b3d-4673-465d-8f5a-7ca3d2f4a387, in every passkey it makes.
var AAGUID = [16]byte{0x6d, 0x09, 0x4b, 0x3d, 0x46, 0x73, 0x46, 0x5d, 0x8f, 0x5a, 0x7c, 0xa3, 0xd2, 0xf4, 0xa3, 0x87}

// maxPasskeys is how many passkeys a login keeps.
const maxPasskeys = 20

// passkeyFlags are the flags of Beacon's authenticator data: the person present and verified, the
// credential eligible for backup and backed up.
const passkeyFlags = webauthn.FlagUserPresent | webauthn.FlagUserVerified | webauthn.FlagBackupEligible | webauthn.FlagBackedUp

// ErrPasskeyExists means the site asked for a new passkey for an account Beacon already keeps one for.
var ErrPasskeyExists = errors.New("the site already has a passkey in Beacon for this account")

// Passkey is a passkey (a FIDO2 discoverable credential) in a login, as Bitwarden's fido2Credentials:
// everything of it but the private key. IDs and the user handle are base64url without padding.
type Passkey struct {
	CredentialID    string    `json:"credential_id"`
	RPID            string    `json:"rp_id"`
	RPName          string    `json:"rp_name,omitempty"`
	UserHandle      string    `json:"user_handle,omitempty"`
	UserName        string    `json:"user_name,omitempty"`
	UserDisplayName string    `json:"user_display_name,omitempty"`
	Counter         uint32    `json:"counter"`
	Created         time.Time `json:"created"`
	Discoverable    bool      `json:"discoverable"`
}

// PasskeySummary is a passkey as a list shows it.
type PasskeySummary struct {
	CredentialID string `json:"credential_id"`
	RPID         string `json:"rp_id"`
	UserName     string `json:"user_name,omitempty"`
}

// withoutPasskeys is a new item's login without the passkeys its input names: only a site's ceremony
// (through the browser extension) and an import make passkeys, as a change of an item leaves them as
// they are (merge never takes them), so that what a detail answers can be sent back unchanged.
func withoutPasskeys(l *Login) *Login {
	if l == nil || l.Passkeys == nil {
		return l
	}
	out := *l
	out.Passkeys = nil
	return &out
}

// ---- the private keys, sealed apart

// passkeyKeys are a login's passkeys' private keys (PKCS #8), by credential ID.
type passkeyKeys map[string][]byte

func keysContext(id string) string { return "beacon/vault/passkey-keys/v1\x00" + id }

func (s *Service) sealKeys(it *itemRow, keys passkeyKeys) error {
	if len(keys) == 0 {
		it.Keys = nil
		return nil
	}
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	defer clear(b)
	it.Keys, err = secrets.SealValue(s.aead, b, keysContext(it.ID))
	return err
}

func (s *Service) unsealKeys(it *itemRow) (passkeyKeys, error) {
	keys := passkeyKeys{}
	if len(it.Keys) == 0 {
		return keys, nil
	}
	b, err := secrets.UnsealValue(s.aead, it.Keys, keysContext(it.ID))
	if err != nil {
		return nil, ErrState
	}
	defer clear(b)
	if json.Unmarshal(b, &keys) != nil {
		return nil, ErrState
	}
	return keys, nil
}

// es256Key reads a PKCS #8 private key that must be ECDSA on P-256.
func es256Key(der []byte) (*ecdsa.PrivateKey, error) {
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, webauthn.ErrNotES256
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, webauthn.ErrNotES256
	}
	return ec, nil
}

// ---- checks

var rpIDRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// validRPID reports whether id is a relying party ID: a lower-case domain name (IDNs as punycode).
func validRPID(id string) bool {
	if len(id) > 253 || !rpIDRE.MatchString(id) {
		return false
	}
	_, err := netip.ParseAddr(id)
	return err != nil
}

// pageOriginOf is a page's origin as a browser writes it in the client data, and its host: https, or
// http on localhost, with a domain name (WebAuthn takes no IP address), and nothing but the origin.
func pageOriginOf(raw string) (origin, host string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Opaque != "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false
	}
	host = strings.ToLower(u.Hostname())
	local := host == "localhost" || strings.HasSuffix(host, ".localhost")
	if !validRPID(host) || u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", "", false
	}
	origin = u.Scheme + "://" + host
	if p := u.Port(); p != "" && (u.Scheme != "https" || p != "443") && (u.Scheme != "http" || p != "80") {
		origin += ":" + p
	}
	return origin, host, true
}

// rpFits reports whether a page on host may use relying party ID rpID, as a browser allows: rpID is the
// host, or a suffix of it on a label boundary that is a registrable domain, never a public suffix (a
// page on alice.github.io may not use github.io).
func rpFits(host, rpID string) bool {
	if !validRPID(rpID) {
		return false
	}
	if host == rpID {
		return true
	}
	if !strings.HasSuffix(host, "."+rpID) {
		return false
	}
	_, err := publicsuffix.EffectiveTLDPlusOne(rpID)
	return err == nil
}

// decode64 reads base64url or base64, with or without padding, as sites and exports write it.
func decode64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// clip cuts a name a site gives to 200 characters, and drops control characters, as an authenticator
// may.
func clip(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")))
	for utf8.RuneCountInString(s) > 200 {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// validPasskeys checks a login's passkeys as they are stored.
func validPasskeys(ks []Passkey) error {
	if len(ks) > maxPasskeys {
		return inputErr("a login keeps at most 20 passkeys")
	}
	seen := map[string]bool{}
	for _, k := range ks {
		id, err := base64.RawURLEncoding.DecodeString(k.CredentialID)
		if err != nil || len(id) == 0 || len(id) > 1023 || seen[k.CredentialID] {
			return inputErr("a passkey's credential ID is 1 to 1023 bytes in base64url, once in a login")
		}
		seen[k.CredentialID] = true
		if handle, err := base64.RawURLEncoding.DecodeString(k.UserHandle); err != nil || len(handle) > 64 {
			return inputErr("a passkey's user handle is at most 64 bytes in base64url")
		}
		if !validRPID(k.RPID) || !lines(500, &k.RPName, &k.UserName, &k.UserDisplayName) {
			return inputErr("a passkey's relying party ID is a domain name, and its names are at most 500 characters")
		}
	}
	return nil
}

// newCredentialID is a random credential ID: a version 4 UUID's 16 bytes, as Bitwarden makes them, so
// that an export writes it as Bitwarden writes its own.
func newCredentialID() []byte {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return id
}

// ---- making a passkey

// PasskeyRP is the relying party a site names; PasskeyUser the account the passkey is for, its ID the
// user handle (base64url).
type PasskeyRP struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// PasskeyUser is the account a new passkey is for.
type PasskeyUser struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

// PasskeyInput is a site's navigator.credentials.create(), as the browser extension hands it on: the
// page's origin (the browser's word, never the page's), the relying party, the user, the challenge
// (base64url), the algorithms the site takes (none: any), the credentials it already has for the
// account, and whether it asked for credProps; and where Beacon keeps the passkey: a login of the
// person's (ItemID), or a new login in their own vault named Name (none: the site's name). A person
// gives their password for a reprompt login.
type PasskeyInput struct {
	Origin     string      `json:"origin"`
	RP         PasskeyRP   `json:"rp"`
	User       PasskeyUser `json:"user"`
	Challenge  string      `json:"challenge"`
	Algorithms []int64     `json:"algorithms,omitempty"`
	Exclude    []string    `json:"exclude_credentials,omitempty"`
	CredProps  bool        `json:"cred_props,omitempty"`
	ItemID     string      `json:"item_id,omitempty"`
	Name       string      `json:"name,omitempty"`
	Password   string      `json:"password,omitempty"`
}

// PasskeyRegistration is what navigator.credentials.create() answers the site, in WebAuthn's JSON form
// (RegistrationResponseJSON), from which the browser extension makes the page's PublicKeyCredential.
type PasskeyRegistration struct {
	ID                      string                     `json:"id"`
	RawID                   webauthn.Bytes             `json:"rawId"`
	Type                    string                     `json:"type"`
	AuthenticatorAttachment string                     `json:"authenticatorAttachment"`
	Response                PasskeyAttestationResponse `json:"response"`
	ClientExtensionResults  map[string]map[string]bool `json:"clientExtensionResults"`
}

// PasskeyAttestationResponse is a registration's response: the client data, the attestation object, and
// what the attestation object holds, ready to read (the authenticator data, the public key in SPKI DER
// and its COSE algorithm).
type PasskeyAttestationResponse struct {
	ClientDataJSON     webauthn.Bytes `json:"clientDataJSON"`
	AttestationObject  webauthn.Bytes `json:"attestationObject"`
	AuthenticatorData  webauthn.Bytes `json:"authenticatorData"`
	PublicKey          webauthn.Bytes `json:"publicKey"`
	PublicKeyAlgorithm int64          `json:"publicKeyAlgorithm"`
	Transports         []string       `json:"transports"`
}

// PasskeyCreated is a new passkey: the login it is in, and the site's answer.
type PasskeyCreated struct {
	Item       Item                `json:"item"`
	Credential PasskeyRegistration `json:"credential"`
}

// ceremony is what both ceremonies read from a request: the page's origin, the relying party ID it may
// use and the challenge.
func ceremony(origin, rpID, challenge string) (string, string, []byte, error) {
	origin, host, ok := pageOriginOf(origin)
	if !ok {
		return "", "", nil, inputErr("origin is the page's https origin (http on localhost), with a domain name")
	}
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if rpID == "" {
		rpID = host
	}
	if !rpFits(host, rpID) {
		return "", "", nil, inputErr("the relying party ID is neither the page's host nor a registrable domain it is under")
	}
	c, err := decode64(challenge)
	if err != nil || len(c) == 0 || len(c) > 1024 {
		return "", "", nil, inputErr("challenge is the site's challenge in base64url, at most 1024 bytes")
	}
	return origin, rpID, c, nil
}

// CreatePasskey makes a passkey for a site and keeps it in a login: one the person may edit, or a new one
// in their own vault with the account's name and the page's origin. It asks what a reveal asks; an
// account the site already has one of Beacon's passkeys for (its exclude list) is refused with
// ErrPasskeyExists. Recorded as a change of the login.
func (s *Service) CreatePasskey(ctx context.Context, p store.Principal, via string, in PasskeyInput) (PasskeyCreated, error) {
	if err := personOnly(p); err != nil {
		return PasskeyCreated{}, err
	}
	origin, rpID, challenge, err := ceremony(in.Origin, in.RP.ID, in.Challenge)
	if err != nil {
		return PasskeyCreated{}, err
	}
	user, err := decode64(in.User.ID)
	if err != nil || len(user) == 0 || len(user) > 64 {
		return PasskeyCreated{}, inputErr("user.id is the account's user handle in base64url, 1 to 64 bytes")
	}
	if len(in.Algorithms) > 0 && !slices.Contains(in.Algorithms, webauthn.AlgES256) {
		return PasskeyCreated{}, inputErr("the site takes no ES256 passkey, the only kind Beacon makes; use the browser's own authenticator")
	}
	var exclude []string
	for _, e := range in.Exclude {
		if id, err := decode64(e); err == nil && len(id) > 0 {
			exclude = append(exclude, webauthn.Encode(id))
		}
	}
	if err := s.limits.take("reveal:"+p.Key(), 60, 10*time.Minute); err != nil {
		return PasskeyCreated{}, err
	}
	if err := s.vouch(p, in.ItemID, in.Password); err != nil {
		return PasskeyCreated{}, err
	}

	key, err := webauthn.NewES256Key()
	if err != nil {
		return PasskeyCreated{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return PasskeyCreated{}, err
	}
	defer clear(der)
	cose, err := webauthn.ES256COSE(&key.PublicKey)
	if err != nil {
		return PasskeyCreated{}, err
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return PasskeyCreated{}, err
	}
	credID := newCredentialID()
	pk := Passkey{CredentialID: webauthn.Encode(credID), RPID: rpID, RPName: clip(in.RP.Name), UserHandle: webauthn.Encode(user),
		UserName: clip(in.User.Name), UserDisplayName: clip(in.User.DisplayName), Discoverable: true}

	var out PasskeyCreated
	err = s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		pk.Created = st.now
		var held bool
		st.eachItem(func(it *itemRow) {
			if it.Type == TypeLogin && st.visible(w, it) && slices.ContainsFunc(it.Summary.Passkeys, func(k PasskeySummary) bool {
				return k.RPID == rpID && slices.Contains(exclude, k.CredentialID)
			}) {
				held = true
			}
		})
		if held {
			return ErrPasskeyExists
		}
		var next *itemRow
		var c Content
		keys := passkeyKeys{}
		if in.ItemID == "" {
			name := clip(in.Name)
			if name == "" {
				name = pk.RPName
			}
			if name == "" {
				name = rpID
			}
			next = &itemRow{ID: newID(), Schema: schema, Type: TypeLogin, Name: name, Owner: w.user, Created: st.now, CreatedBy: w.name(),
				Updated: st.now, UpdatedBy: w.name(), Version: 1}
			c = Content{Login: &Login{Username: ptr(pk.UserName), URIs: []URI{{URI: origin}}}}
			st.record(w.itemEvent(via, "vault.item.create", next, next.Name, ""))
		} else {
			it := st.item(in.ItemID)
			switch {
			case it == nil || !st.visible(w, it):
				return ErrNotFound
			case it.Type != TypeLogin:
				return inputErr("a passkey is kept in a login")
			case st.borrowed(w, it) || !st.itemAccess(w, it).canEdit():
				return ErrDenied
			case !it.Deleted.IsZero():
				return inputErr("restore the login from the trash first")
			}
			if c, err = s.unseal(it); err != nil {
				return err
			}
			if keys, err = s.unsealKeys(it); err != nil {
				return err
			}
			copied := *it
			next = &copied
			next.Version++
			next.Updated, next.UpdatedBy = st.now, w.name()
		}
		if c.Login == nil {
			c.Login = &Login{}
		}
		c.Login.Passkeys = append(slices.Clone(c.Login.Passkeys), pk)
		if err := s.validate(TypeLogin, &c); err != nil {
			return err
		}
		keys[pk.CredentialID] = der
		if err := s.sealKeys(next, keys); err != nil {
			return err
		}
		if err := st.finish(next, &c); err != nil {
			return err
		}
		st.record(w.itemEvent(via, "vault.passkey.create", next, rpID, ""))
		st.echo(w, "vault.passkey.create", next, via)
		out.Item = st.view(w, next)
		return nil
	})
	if err != nil {
		return PasskeyCreated{}, err
	}
	auth := webauthn.AuthenticatorData(rpID, passkeyFlags, 0, &webauthn.AttestedCredential{AAGUID: AAGUID, ID: credID, PublicKey: cose})
	out.Credential = PasskeyRegistration{ID: pk.CredentialID, RawID: credID, Type: "public-key", AuthenticatorAttachment: "platform",
		Response: PasskeyAttestationResponse{ClientDataJSON: webauthn.ClientDataJSON("webauthn.create", challenge, origin, false, ""),
			AttestationObject: webauthn.NoneAttestation(auth), AuthenticatorData: auth, PublicKey: spki, PublicKeyAlgorithm: webauthn.AlgES256,
			Transports: []string{"internal"}},
		ClientExtensionResults: map[string]map[string]bool{}}
	if in.CredProps {
		out.Credential.ClientExtensionResults["credProps"] = map[string]bool{"rk": true}
	}
	return out, nil
}

// ---- using a passkey

// PasskeySignInput is a site's navigator.credentials.get(), as the browser extension hands it on for one
// passkey: the page's origin, the relying party ID (none: the page's host) and the challenge. A person
// gives their password for a reprompt login.
type PasskeySignInput struct {
	Origin    string `json:"origin"`
	RPID      string `json:"rp_id,omitempty"`
	Challenge string `json:"challenge"`
	Password  string `json:"password,omitempty"`
}

// PasskeyAssertion is what navigator.credentials.get() answers the site, in WebAuthn's JSON form
// (AuthenticationResponseJSON).
type PasskeyAssertion struct {
	ID                      string                   `json:"id"`
	RawID                   webauthn.Bytes           `json:"rawId"`
	Type                    string                   `json:"type"`
	AuthenticatorAttachment string                   `json:"authenticatorAttachment"`
	Response                PasskeyAssertionResponse `json:"response"`
	ClientExtensionResults  map[string]any           `json:"clientExtensionResults"`
}

// vouch checks what Beacon tells a site when it answers for a passkey, that the person was verified: what a
// reveal of the login asks (none: a new login), and a recent sign-in, which a console session left open is
// not.
func (s *Service) vouch(p store.Principal, id, password string) error {
	if id != "" {
		if err := s.gate(p, id, password); err != nil {
			return err
		}
	}
	if !s.recent(p) {
		return ErrReauth
	}
	return nil
}

// PasskeyAssertionResponse is an assertion's response.
type PasskeyAssertionResponse struct {
	ClientDataJSON    webauthn.Bytes `json:"clientDataJSON"`
	AuthenticatorData webauthn.Bytes `json:"authenticatorData"`
	Signature         webauthn.Bytes `json:"signature"`
	UserHandle        webauthn.Bytes `json:"userHandle,omitempty"`
}

// SignPasskey signs a site's assertion with a login's passkey: the person may see the login's secrets,
// the passkey is for the relying party the page may use, and they prove what a reveal asks. The use is
// recorded, and the counter moved on, in the commit before the signature leaves.
func (s *Service) SignPasskey(ctx context.Context, p store.Principal, via, id, credentialID string, in PasskeySignInput) (PasskeyAssertion, error) {
	if err := personOnly(p); err != nil {
		return PasskeyAssertion{}, err
	}
	origin, rpID, challenge, err := ceremony(in.Origin, in.RPID, in.Challenge)
	if err != nil {
		return PasskeyAssertion{}, err
	}
	if err := s.limits.take("reveal:"+p.Key(), 60, 10*time.Minute); err != nil {
		return PasskeyAssertion{}, err
	}
	if err := s.vouch(p, id, in.Password); err != nil {
		return PasskeyAssertion{}, err
	}
	var out PasskeyAssertion
	err = s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		switch {
		case !w.person() || it == nil || !st.visible(w, it):
			return ErrNotFound
		case it.Type != TypeLogin:
			return inputErr("a passkey is kept in a login")
		case st.borrowed(w, it) || !st.itemAccess(w, it).canSecrets():
			return ErrDenied
		case !it.Deleted.IsZero():
			return inputErr("restore the login from the trash first")
		}
		c, err := s.unseal(it)
		if err != nil {
			return err
		}
		i := -1
		if c.Login != nil {
			i = slices.IndexFunc(c.Login.Passkeys, func(k Passkey) bool { return k.CredentialID == credentialID })
		}
		if i < 0 {
			return ErrNotFound
		}
		pk := &c.Login.Passkeys[i]
		if pk.RPID != rpID {
			return inputErr("the passkey is for another site than the page's")
		}
		keys, err := s.unsealKeys(it)
		if err != nil {
			return err
		}
		key, err := es256Key(keys[credentialID])
		for _, k := range keys {
			clear(k)
		}
		if err != nil {
			return ErrState
		}
		pk.Counter++
		auth := webauthn.AuthenticatorData(rpID, passkeyFlags, pk.Counter, nil)
		clientData := webauthn.ClientDataJSON("webauthn.get", challenge, origin, false, "")
		sig, err := webauthn.SignES256(key, auth, clientData)
		if err != nil {
			return err
		}
		rawID, _ := base64.RawURLEncoding.DecodeString(pk.CredentialID)
		handle, _ := base64.RawURLEncoding.DecodeString(pk.UserHandle)
		out = PasskeyAssertion{ID: pk.CredentialID, RawID: rawID, Type: "public-key", AuthenticatorAttachment: "platform",
			Response:               PasskeyAssertionResponse{ClientDataJSON: clientData, AuthenticatorData: auth, Signature: sig, UserHandle: handle},
			ClientExtensionResults: map[string]any{}}
		// The counter is no edit of the login: its revision stays, so that an editor open on it saves.
		next := *it
		if err := st.finish(&next, &c); err != nil {
			return err
		}
		st.uses = true
		st.record(w.itemEvent(via, "vault.passkey.sign", it, rpID, ""))
		return nil
	})
	if err != nil {
		return PasskeyAssertion{}, err
	}
	return out, nil
}

// DeletePasskey removes a passkey from a login p may edit, with its private key. Recorded as a change of
// the login. Making one and signing with one are a person's alone; an agent never holds a private key.
func (s *Service) DeletePasskey(ctx context.Context, p store.Principal, via, id, credentialID string) (Item, error) {
	if p.Device() {
		return Item{}, ErrDenied
	}
	var out Item
	err := s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		switch {
		case it == nil || !st.visible(w, it):
			return w.notFound()
		case st.borrowed(w, it):
			return ErrDenied
		case !st.itemAccess(w, it).canEdit():
			return w.lacks(PermEdit)
		case !it.Deleted.IsZero():
			return inputErr("restore the login from the trash first")
		}
		c, err := s.unseal(it)
		if err != nil {
			return err
		}
		i := -1
		if c.Login != nil {
			i = slices.IndexFunc(c.Login.Passkeys, func(k Passkey) bool { return k.CredentialID == credentialID })
		}
		if i < 0 {
			return ErrNotFound
		}
		rp := c.Login.Passkeys[i].RPID
		c.Login.Passkeys = slices.Delete(slices.Clone(c.Login.Passkeys), i, i+1)
		keys, err := s.unsealKeys(it)
		if err != nil {
			return err
		}
		delete(keys, credentialID)
		next := *it
		next.Version++
		next.Updated, next.UpdatedBy = st.now, w.name()
		if err := s.sealKeys(&next, keys); err != nil {
			return err
		}
		if err := st.finish(&next, &c); err != nil {
			return err
		}
		st.record(w.itemEvent(via, "vault.passkey.delete", it, rp, ""))
		st.echo(w, "vault.passkey.delete", &next, via)
		out = st.view(w, &next)
		return nil
	})
	return out, err
}

// ---- Bitwarden's fido2Credentials, in a JSON export

// bwFido2 is a passkey in Bitwarden's JSON: every value a string, the private key (keyValue) PKCS #8 in
// base64url, the credential ID a GUID or "b64." and base64url.
type bwFido2 struct {
	CredentialID    string    `json:"credentialId"`
	KeyType         string    `json:"keyType"`
	KeyAlgorithm    string    `json:"keyAlgorithm"`
	KeyCurve        string    `json:"keyCurve"`
	KeyValue        string    `json:"keyValue"`
	RPID            string    `json:"rpId"`
	UserHandle      *string   `json:"userHandle"`
	UserName        *string   `json:"userName"`
	Counter         bwText    `json:"counter"`
	RPName          *string   `json:"rpName"`
	UserDisplayName *string   `json:"userDisplayName"`
	Discoverable    bwText    `json:"discoverable"`
	CreationDate    time.Time `json:"creationDate"`
}

// bwText reads a string, a number or a boolean as its text, as exports write these values either way.
type bwText string

func (t *bwText) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = bwText(s)
		return nil
	}
	*t = bwText(strings.TrimSpace(string(b)))
	return nil
}

var guidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// bwCredentialID writes a credential ID as Bitwarden does: a GUID when it is a UUID's 16 bytes,
// otherwise "b64." and base64url.
func bwCredentialID(id []byte) string {
	if len(id) == 16 && id[6]>>4 >= 1 && id[6]>>4 <= 5 && id[8]>>6 == 2 {
		return uuidOf(hex.EncodeToString(id))
	}
	return "b64." + webauthn.Encode(id)
}

func parseBWCredentialID(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if guidRE.MatchString(s) {
		return hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	}
	return decode64(strings.TrimPrefix(s, "b64."))
}

// toBWFido2 writes a passkey with its private key.
func toBWFido2(k Passkey, der []byte) bwFido2 {
	id, _ := base64.RawURLEncoding.DecodeString(k.CredentialID)
	discoverable := "false"
	if k.Discoverable {
		discoverable = "true"
	}
	return bwFido2{CredentialID: bwCredentialID(id), KeyType: "public-key", KeyAlgorithm: "ECDSA", KeyCurve: "P-256",
		KeyValue: base64.RawURLEncoding.EncodeToString(der), RPID: k.RPID, UserHandle: ptr(k.UserHandle), UserName: ptr(k.UserName),
		Counter: bwText(itoa(int(k.Counter))), RPName: ptr(k.RPName), UserDisplayName: ptr(k.UserDisplayName),
		Discoverable: bwText(discoverable), CreationDate: k.Created.UTC()}
}

// fromBWFido2 reads a passkey and its private key; an error says why it cannot be kept.
func fromBWFido2(f bwFido2, now time.Time) (Passkey, []byte, error) {
	id, err := parseBWCredentialID(f.CredentialID)
	if err != nil || len(id) == 0 || len(id) > 1023 {
		return Passkey{}, nil, errors.New("its credential ID cannot be read")
	}
	if f.KeyType != "" && f.KeyType != "public-key" || f.KeyAlgorithm != "" && f.KeyAlgorithm != "ECDSA" || f.KeyCurve != "" && f.KeyCurve != "P-256" {
		return Passkey{}, nil, errors.New("it is not an ECDSA P-256 passkey, the only kind Beacon keeps")
	}
	raw, err := decode64(f.KeyValue)
	if err != nil {
		return Passkey{}, nil, errors.New("its private key cannot be read")
	}
	key, err := es256Key(raw)
	clear(raw)
	if err != nil {
		return Passkey{}, nil, errors.New("its private key is not an ECDSA P-256 key")
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Passkey{}, nil, err
	}
	rp := strings.ToLower(strings.TrimSpace(f.RPID))
	if !validRPID(rp) {
		return Passkey{}, nil, errors.New("its relying party ID is not a domain name")
	}
	var handle []byte
	if f.UserHandle != nil && *f.UserHandle != "" {
		if handle, err = decode64(*f.UserHandle); err != nil || len(handle) > 64 {
			return Passkey{}, nil, errors.New("its user handle cannot be read")
		}
	}
	var counter uint32
	if n, err := strconv.ParseUint(string(f.Counter), 10, 32); err == nil {
		counter = uint32(n)
	}
	created := f.CreationDate
	if created.IsZero() {
		created = now
	}
	pk := Passkey{CredentialID: webauthn.Encode(id), RPID: rp, RPName: clip(str(f.RPName)), UserHandle: webauthn.Encode(handle),
		UserName: clip(str(f.UserName)), UserDisplayName: clip(str(f.UserDisplayName)), Counter: counter, Created: created.UTC(),
		Discoverable: f.Discoverable != "false"}
	return pk, der, nil
}
