package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// Beacon as an authenticator, for the passkeys its vault keeps (internal/vault): the key pair stays in
// Beacon, which answers a site's navigator.credentials.create() and get() through the browser extension.
// These build what an authenticator and its browser give a relying party: the credential public key as a
// COSE_Key, the authenticator data, an attestation object of format "none", the client data, and an
// assertion's signature. Beacon makes ES256 keys only (ECDSA on P-256 with SHA-256), as Bitwarden does.

// The flags of authenticator data an authenticator sets.
const (
	FlagUserPresent    byte = flagUP
	FlagUserVerified   byte = flagUV
	FlagBackupEligible byte = flagBE
	FlagBackedUp       byte = flagBS
)

// ErrNotES256 means a key is not an ECDSA P-256 key.
var ErrNotES256 = errors.New("the key is not an ECDSA P-256 key")

// NewES256Key makes an ECDSA P-256 key pair.
func NewES256Key() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// ES256COSE is an ECDSA P-256 public key as a COSE_Key: kty EC2, alg ES256, crv P-256, x and y.
func ES256COSE(pub *ecdsa.PublicKey) ([]byte, error) {
	if pub == nil || pub.Curve != elliptic.P256() {
		return nil, ErrNotES256
	}
	raw, err := pub.Bytes() // 0x04 || x || y
	if err != nil || len(raw) != 65 {
		return nil, ErrNotES256
	}
	return EncodeCBOR(MapOf(
		Pair{Int(coseKty), Int(ktyEC2)},
		Pair{Int(coseAlg), Int(AlgES256)},
		Pair{Int(coseCrv), Int(crvP256)},
		Pair{Int(coseX), ByteString(raw[1:33])},
		Pair{Int(coseY), ByteString(raw[33:65])},
	)), nil
}

// AttestedCredential is the credential a registration's authenticator data carries: the authenticator's
// AAGUID, the credential ID and its public key as a COSE_Key.
type AttestedCredential struct {
	AAGUID    [16]byte
	ID        []byte
	PublicKey []byte
}

// AuthenticatorData is the authenticator data for rpID with these flags and sign counter, and, for a
// registration, the credential it makes (attested; nil for an assertion).
func AuthenticatorData(rpID string, flags byte, counter uint32, attested *AttestedCredential) []byte {
	hash := sha256.Sum256([]byte(rpID))
	out := make([]byte, 0, 37)
	out = append(out, hash[:]...)
	if attested != nil {
		flags |= flagAT
	}
	out = binary.BigEndian.AppendUint32(append(out, flags&^flagED), counter)
	if attested != nil {
		out = append(out, attested.AAGUID[:]...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(attested.ID)))
		out = append(out, attested.ID...)
		out = append(out, attested.PublicKey...)
	}
	return out
}

// NoneAttestation is an attestation object of format "none" around a registration's authenticator data.
func NoneAttestation(authData []byte) []byte {
	return EncodeCBOR(MapOf(
		Pair{TextString("fmt"), TextString("none")},
		Pair{TextString("attStmt"), MapOf()},
		Pair{TextString("authData"), ByteString(authData)},
	))
}

// ClientDataJSON is the client data a browser collects for a ceremony of typ ("webauthn.create" or
// "webauthn.get") at origin, written as WebAuthn's JSON-compatible serialisation writes it: type,
// challenge, origin and crossOrigin in that order, and topOrigin when the page is a frame of another
// origin, so that a relying party's limited verification reads it too.
func ClientDataJSON(typ string, challenge []byte, origin string, crossOrigin bool, topOrigin string) []byte {
	var b strings.Builder
	b.WriteString(`{"type":`)
	b.WriteString(ccdString(typ))
	b.WriteString(`,"challenge":`)
	b.WriteString(ccdString(Encode(challenge)))
	b.WriteString(`,"origin":`)
	b.WriteString(ccdString(origin))
	if crossOrigin {
		b.WriteString(`,"crossOrigin":true`)
		if topOrigin != "" {
			b.WriteString(`,"topOrigin":`)
			b.WriteString(ccdString(topOrigin))
		}
	} else {
		b.WriteString(`,"crossOrigin":false`)
	}
	b.WriteString("}")
	return []byte(b.String())
}

// ccdString is WebAuthn's CCDToString: a JSON string with only the quote and the backslash escaped by
// a backslash, the other code points below U+0020 as \u and four lower-case hex digits, the rest as
// they are.
func ccdString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// SignES256 signs what an assertion signs, the authenticator data and then the SHA-256 of the client
// data, with an ES256 key: an ASN.1 DER signature, as WebAuthn carries it.
func SignES256(key *ecdsa.PrivateKey, authData, clientDataJSON []byte) ([]byte, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return nil, ErrNotES256
	}
	sum := sha256.Sum256(signedData(authData, clientDataJSON))
	return ecdsa.SignASN1(rand.Reader, key, sum[:])
}
