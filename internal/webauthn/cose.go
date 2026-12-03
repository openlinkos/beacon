package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
)

// Credential public keys, as authenticators give them: COSE_Key maps (RFC 9052, RFC 9053). Beacon takes
// the three algorithms browsers ask for by default: ES256 (ECDSA on P-256 with SHA-256), EdDSA (Ed25519)
// and RS256 (RSASSA-PKCS1-v1_5 with SHA-256, keys of 2048 to 8192 bits).

// The COSE algorithms Beacon takes.
const (
	AlgES256 int64 = -7
	AlgEdDSA int64 = -8
	AlgRS256 int64 = -257
)

// Algorithms are the algorithms Beacon asks authenticators for, in its order of preference.
var Algorithms = []int64{AlgES256, AlgEdDSA, AlgRS256}

// COSE_Key labels and values.
const (
	coseKty = 1
	coseAlg = 3
	// EC2 and OKP: the curve and the coordinates; RSA: the modulus and the exponent.
	coseCrv = -1
	coseX   = -2
	coseY   = -3
	coseN   = -1
	coseE   = -2

	ktyOKP = 1
	ktyEC2 = 2
	ktyRSA = 3

	crvP256    = 1
	crvEd25519 = 6
)

// Errors about keys and signatures.
var (
	// ErrKey means a credential public key is malformed, or of a kind or an algorithm Beacon does not take.
	ErrKey = errors.New("the credential public key is malformed or of an algorithm Beacon does not take (ES256, EdDSA, RS256)")
	// ErrSignature means a signature does not verify.
	ErrSignature = errors.New("the signature does not verify")
)

// PublicKey is a credential public key, ready to check signatures.
type PublicKey struct {
	Alg int64
	key crypto.PublicKey
}

// ParsePublicKey reads a COSE_Key, the whole of cose.
func ParsePublicKey(cose []byte) (PublicKey, error) {
	v, err := DecodeAll(cose)
	if err != nil {
		return PublicKey{}, fmt.Errorf("%w: %w", ErrKey, err)
	}
	return publicKey(v)
}

func intOf(m Value, label int64) (int64, bool) {
	v, ok := m.Get(label)
	if !ok || v.Kind != KindInt {
		return 0, false
	}
	return v.Int, true
}

func bytesOf(m Value, label int64) ([]byte, bool) {
	v, ok := m.Get(label)
	if !ok || v.Kind != KindBytes {
		return nil, false
	}
	return v.Bytes, true
}

// publicKey reads a decoded COSE_Key. WebAuthn requires the algorithm in it.
func publicKey(m Value) (PublicKey, error) {
	bad := func(why string) (PublicKey, error) { return PublicKey{}, fmt.Errorf("%w: %s", ErrKey, why) }
	if m.Kind != KindMap {
		return bad("not a map")
	}
	kty, ok1 := intOf(m, coseKty)
	alg, ok2 := intOf(m, coseAlg)
	if !ok1 || !ok2 {
		return bad("no key type or algorithm")
	}
	switch {
	case kty == ktyEC2 && alg == AlgES256:
		crv, ok := intOf(m, coseCrv)
		x, okX := bytesOf(m, coseX)
		y, okY := bytesOf(m, coseY)
		if !ok || crv != crvP256 || !okX || !okY || len(x) != 32 || len(y) != 32 {
			return bad("not a P-256 point")
		}
		point := make([]byte, 0, 65)
		point = append(append(append(point, 4), x...), y...)
		k, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
		if err != nil {
			return bad("not a point on P-256")
		}
		return PublicKey{Alg: alg, key: k}, nil
	case kty == ktyOKP && alg == AlgEdDSA:
		crv, ok := intOf(m, coseCrv)
		x, okX := bytesOf(m, coseX)
		if !ok || crv != crvEd25519 || !okX || len(x) != ed25519.PublicKeySize {
			return bad("not an Ed25519 key")
		}
		return PublicKey{Alg: alg, key: ed25519.PublicKey(x)}, nil
	case kty == ktyRSA && alg == AlgRS256:
		n, okN := bytesOf(m, coseN)
		e, okE := bytesOf(m, coseE)
		if !okN || !okE || len(e) == 0 || len(e) > 4 {
			return bad("not an RSA key")
		}
		mod := new(big.Int).SetBytes(n)
		if bits := mod.BitLen(); bits < 2048 || bits > 8192 {
			return bad("an RSA key of 2048 to 8192 bits")
		}
		exp := 0
		for _, b := range e {
			exp = exp<<8 | int(b)
		}
		if exp < 3 || exp%2 == 0 {
			return bad("an RSA exponent that is odd and at least 3")
		}
		return PublicKey{Alg: alg, key: &rsa.PublicKey{N: mod, E: exp}}, nil
	}
	return bad(fmt.Sprintf("key type %d with algorithm %d", kty, alg))
}

// Verify checks sig over data with the key, by its algorithm.
func (k PublicKey) Verify(data, sig []byte) error {
	ok := false
	switch pub := k.key.(type) {
	case *ecdsa.PublicKey:
		sum := sha256.Sum256(data)
		ok = ecdsa.VerifyASN1(pub, sum[:], sig)
	case ed25519.PublicKey:
		ok = ed25519.Verify(pub, data, sig)
	case *rsa.PublicKey:
		sum := sha256.Sum256(data)
		ok = rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) == nil
	}
	if !ok {
		return ErrSignature
	}
	return nil
}
