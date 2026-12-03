// Package softkey is a software authenticator for tests: it makes passkeys and security keys from keys
// generated in the test (ECDSA P-256, Ed25519, RSA), and answers WebAuthn registrations and assertions
// the way a browser and an authenticator would, building the client data, the authenticator data and
// the attestation object itself and signing them. Every field a relying party checks can be set wrong
// on purpose. It depends on the standard library only, so that it checks Beacon's decoder rather than
// sharing it.
package softkey

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"sort"
)

// The COSE algorithms a key may use.
const (
	ES256 int64 = -7
	EdDSA int64 = -8
	RS256 int64 = -257
)

// Key is one credential on a software authenticator.
type Key struct {
	Alg        int64
	ID         []byte
	UserHandle []byte // set when it is registered, as an authenticator keeps user.id
	Count      uint32 // the sign counter: each assertion adds one, unless the ceremony gives its own
	AAGUID     [16]byte
	signer     crypto.Signer
}

// New makes a key of the algorithm with a random credential ID.
func New(alg int64) *Key {
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	k := &Key{Alg: alg, ID: id}
	copy(k.AAGUID[:], "beacon-softkey!!")
	var err error
	switch alg {
	case ES256:
		k.signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case EdDSA:
		_, k.signer, err = ed25519.GenerateKey(rand.Reader)
	case RS256:
		k.signer, err = rsa.GenerateKey(rand.Reader, 2048)
	default:
		panic("softkey: unknown algorithm")
	}
	if err != nil {
		panic(err)
	}
	return k
}

// Ceremony is how an authenticator and its browser answer: for which relying party and origin, with
// which flags. The zero values of the flags' opposites are the honest answer: Absent drops the user
// presence flag.
type Ceremony struct {
	RPID, Origin string
	Type         string // the client data's type; empty for the right one
	Challenge    []byte // the challenge to answer
	UV           bool   // the person verified
	Absent       bool   // the person not present (no UP flag)
	CrossOrigin  bool
	Count        *uint32 // the sign counter to report, instead of the next one
	Packed       bool    // packed self-attestation, rather than none
	BadSignature bool    // spoil the signature (the assertion's, or the self-attestation's)
	Discoverable *bool   // what credProps reports, if anything
	Transports   []string
	UserHandle   []byte // the assertion's user handle; nil for the key's own
	NoUserHandle bool   // an assertion without a user handle, as for a key that is not discoverable
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (c Ceremony) clientData(typ string) []byte {
	if c.Type != "" {
		typ = c.Type
	}
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": b64(c.Challenge), "origin": c.Origin, "crossOrigin": c.CrossOrigin})
	return b
}

func (c Ceremony) flags() byte {
	f := byte(0)
	if !c.Absent {
		f |= flagUP
	}
	if c.UV {
		f |= flagUV
	}
	return f
}

func (k *Key) sign(data []byte) []byte {
	var sig []byte
	var err error
	switch k.Alg {
	case EdDSA:
		sig, err = k.signer.Sign(rand.Reader, data, crypto.Hash(0))
	default:
		sum := sha256.Sum256(data)
		var opts crypto.SignerOpts = crypto.SHA256
		sig, err = k.signer.Sign(rand.Reader, sum[:], opts)
	}
	if err != nil {
		panic(err)
	}
	return sig
}

// COSE is the key's public key as a COSE_Key.
func (k *Key) COSE() []byte {
	m := map[any]any{1: nil, 3: k.Alg}
	switch pub := k.signer.Public().(type) {
	case *ecdsa.PublicKey:
		raw, _ := pub.Bytes() // 0x04 || x || y
		m[1], m[-1], m[-2], m[-3] = int64(2), int64(1), raw[1:33], raw[33:65]
	case ed25519.PublicKey:
		m[1], m[-1], m[-2] = int64(1), int64(6), []byte(pub)
	case *rsa.PublicKey:
		e := make([]byte, 4)
		binary.BigEndian.PutUint32(e, uint32(pub.E))
		for len(e) > 1 && e[0] == 0 {
			e = e[1:]
		}
		m[1], m[-1], m[-2] = int64(3), pub.N.Bytes(), e
	}
	return Encode(m)
}

func (k *Key) authData(c Ceremony, attested bool) []byte {
	rp := sha256.Sum256([]byte(c.RPID))
	out := append([]byte{}, rp[:]...)
	f := c.flags()
	if attested {
		f |= flagAT
	}
	out = append(out, f)
	count := k.Count
	if c.Count != nil {
		count = *c.Count
	}
	out = binary.BigEndian.AppendUint32(out, count)
	if attested {
		out = append(out, k.AAGUID[:]...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(k.ID)))
		out = append(out, k.ID...)
		out = append(out, k.COSE()...)
	}
	return out
}

// Register answers a registration with this key, as RegistrationResponseJSON. user is the user handle
// the options gave, which the key keeps.
func (k *Key) Register(c Ceremony, user []byte) []byte {
	k.UserHandle = append([]byte(nil), user...)
	cd := c.clientData("webauthn.create")
	ad := k.authData(c, true)
	stmt := map[any]any{}
	format := "none"
	if c.Packed {
		format = "packed"
		sum := sha256.Sum256(cd)
		sig := k.sign(append(append([]byte{}, ad...), sum[:]...))
		if c.BadSignature {
			sig[len(sig)-1] ^= 1
		}
		stmt = map[any]any{"alg": k.Alg, "sig": sig}
	}
	att := Encode(map[any]any{"fmt": format, "attStmt": stmt, "authData": ad})
	resp := map[string]any{"clientDataJSON": b64(cd), "attestationObject": b64(att)}
	if c.Transports != nil {
		resp["transports"] = c.Transports
	}
	ext := map[string]any{}
	if c.Discoverable != nil {
		ext["credProps"] = map[string]any{"rk": *c.Discoverable}
	}
	out, _ := json.Marshal(map[string]any{"id": b64(k.ID), "rawId": b64(k.ID), "type": "public-key", "response": resp, "clientExtensionResults": ext})
	return out
}

// Assert answers an assertion with this key, as AuthenticationResponseJSON, and moves its counter on
// (unless the ceremony gives a counter of its own).
func (k *Key) Assert(c Ceremony) []byte {
	if c.Count == nil {
		k.Count++
	}
	cd := c.clientData("webauthn.get")
	ad := k.authData(c, false)
	sum := sha256.Sum256(cd)
	sig := k.sign(append(append([]byte{}, ad...), sum[:]...))
	if c.BadSignature {
		sig[len(sig)-1] ^= 1
	}
	user := c.UserHandle
	if user == nil {
		user = k.UserHandle
	}
	resp := map[string]any{"clientDataJSON": b64(cd), "authenticatorData": b64(ad), "signature": b64(sig)}
	if !c.NoUserHandle {
		resp["userHandle"] = b64(user)
	}
	out, _ := json.Marshal(map[string]any{"id": b64(k.ID), "rawId": b64(k.ID), "type": "public-key", "response": resp})
	return out
}

// Encode writes CBOR for the kinds WebAuthn uses: integers (int, int64, uint32), byte strings, text
// strings, and maps of them with integer or text keys, in CTAP2's canonical key order.
func Encode(v any) []byte {
	switch x := v.(type) {
	case int:
		return encodeInt(int64(x))
	case int64:
		return encodeInt(x)
	case uint32:
		return encodeInt(int64(x))
	case []byte:
		return append(Head(2, uint64(len(x))), x...)
	case string:
		return append(Head(3, uint64(len(x))), x...)
	case map[any]any:
		type entry struct{ k, v []byte }
		var es []entry
		for k, val := range x {
			es = append(es, entry{Encode(k), Encode(val)})
		}
		sort.Slice(es, func(i, j int) bool {
			if len(es[i].k) != len(es[j].k) {
				return len(es[i].k) < len(es[j].k)
			}
			return string(es[i].k) < string(es[j].k)
		})
		out := Head(5, uint64(len(es)))
		for _, e := range es {
			out = append(append(out, e.k...), e.v...)
		}
		return out
	case []any:
		out := Head(4, uint64(len(x)))
		for _, e := range x {
			out = append(out, Encode(e)...)
		}
		return out
	}
	panic("softkey: cannot encode this")
}

func encodeInt(n int64) []byte {
	if n >= 0 {
		return Head(0, uint64(n))
	}
	return Head(1, uint64(-1-n))
}

// Head is a CBOR item's initial bytes: its major type and its argument.
func Head(major byte, arg uint64) []byte {
	m := major << 5
	switch {
	case arg < 24:
		return []byte{m | byte(arg)}
	case arg <= 0xff:
		return []byte{m | 24, byte(arg)}
	case arg <= 0xffff:
		return binary.BigEndian.AppendUint16([]byte{m | 25}, uint16(arg))
	case arg <= 0xffffffff:
		return binary.BigEndian.AppendUint32([]byte{m | 26}, uint32(arg))
	}
	return binary.BigEndian.AppendUint64([]byte{m | 27}, arg)
}
