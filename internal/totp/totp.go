// Package totp implements time-based one-time passwords (RFC 6238 over RFC 4226's HOTP) with the
// parameters authenticator apps take by default: HMAC-SHA1, six digits, a 30-second step. It also reads
// and writes the otpauth:// URIs those apps scan. It uses the standard library only.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // G505: RFC 6238's default and what authenticator apps compute; HMAC-SHA1 is not broken as a MAC
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Defaults are the parameters a new secret is used with.
const (
	Digits    = 6
	Period    = 30 * time.Second
	SecretLen = 20 // bytes: 160 bits, RFC 4226's recommendation
)

// Key is a secret with its parameters, as an otpauth URI carries them.
type Key struct {
	Secret    []byte
	Issuer    string
	Account   string
	Algorithm string // SHA1, SHA256 or SHA512
	Digits    int
	Period    time.Duration
}

// ErrBadKey means a secret or an otpauth URI cannot be read.
var ErrBadKey = errors.New("not a TOTP secret or otpauth URI")

// NewSecret makes a random secret of SecretLen bytes.
func NewSecret() ([]byte, error) {
	b := make([]byte, SecretLen)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Encode writes a secret in base32 without padding, as authenticator apps take it.
func Encode(secret []byte) string { return b32.EncodeToString(secret) }

// Decode reads a base32 secret, ignoring spaces, dashes, case and padding.
func Decode(s string) ([]byte, error) {
	s = strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(strings.TrimSpace(s)))
	b, err := b32.DecodeString(s)
	if err != nil || len(b) < 10 {
		return nil, ErrBadKey
	}
	return b, nil
}

// New is a Key with the default parameters.
func New(secret []byte, issuer, account string) Key {
	return Key{Secret: secret, Issuer: issuer, Account: account, Algorithm: "SHA1", Digits: Digits, Period: Period}
}

func (k Key) normal() Key {
	if k.Algorithm == "" {
		k.Algorithm = "SHA1"
	}
	if k.Digits == 0 {
		k.Digits = Digits
	}
	if k.Period <= 0 {
		k.Period = Period
	}
	return k
}

// URI is the key as an otpauth://totp/ URI, for a QR code.
func (k Key) URI() string {
	k = k.normal()
	label := url.PathEscape(k.Account)
	if k.Issuer != "" {
		label = url.PathEscape(k.Issuer) + ":" + label
	}
	q := url.Values{}
	q.Set("secret", Encode(k.Secret))
	if k.Issuer != "" {
		q.Set("issuer", k.Issuer)
	}
	q.Set("algorithm", k.Algorithm)
	q.Set("digits", strconv.Itoa(k.Digits))
	q.Set("period", strconv.Itoa(int(k.Period/time.Second)))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// Parse reads an otpauth://totp/ URI, or a bare base32 secret.
func Parse(s string) (Key, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(strings.ToLower(s), "otpauth://") {
		secret, err := Decode(s)
		if err != nil {
			return Key{}, err
		}
		return New(secret, "", ""), nil
	}
	u, err := url.Parse(s)
	if err != nil || !strings.EqualFold(u.Host, "totp") {
		return Key{}, ErrBadKey
	}
	q := u.Query()
	secret, err := Decode(q.Get("secret"))
	if err != nil {
		return Key{}, err
	}
	k := Key{Secret: secret, Issuer: q.Get("issuer"), Algorithm: strings.ToUpper(q.Get("algorithm"))}
	label := strings.TrimPrefix(u.Path, "/")
	if issuer, account, ok := strings.Cut(label, ":"); ok {
		k.Account = strings.TrimSpace(account)
		if k.Issuer == "" {
			k.Issuer = issuer
		}
	} else {
		k.Account = label
	}
	if d := q.Get("digits"); d != "" {
		if k.Digits, err = strconv.Atoi(d); err != nil || k.Digits < 6 || k.Digits > 10 {
			return Key{}, ErrBadKey
		}
	}
	if p := q.Get("period"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 600 {
			return Key{}, ErrBadKey
		}
		k.Period = time.Duration(n) * time.Second
	}
	switch k.Algorithm {
	case "", "SHA1", "SHA256", "SHA512":
	default:
		return Key{}, ErrBadKey
	}
	return k.normal(), nil
}

// Step is the time step t falls in.
func (k Key) Step(t time.Time) int64 { return t.Unix() / int64(k.normal().Period/time.Second) }

// Remaining is how long the code for t stays current.
func (k Key) Remaining(t time.Time) time.Duration {
	p := k.normal().Period
	return p - time.Duration(t.UnixNano()%int64(p))
}

// At is the code for time step step.
func (k Key) At(step int64) string {
	k = k.normal()
	var h func() hash.Hash
	switch k.Algorithm {
	case "SHA256":
		h = sha256.New
	case "SHA512":
		h = sha512.New
	default:
		h = sha1.New
	}
	mac := hmac.New(h, k.Secret)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for range k.Digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", k.Digits, code%mod)
}

// Code is the code current at t.
func (k Key) Code(t time.Time) string { return k.At(k.Step(t)) }

// Verify checks code against the steps from skew before t to skew after it, and returns the step it
// matched. Spaces in the code are ignored. Every step is compared in constant time, so the answer does
// not say which step came close.
func (k Key) Verify(code string, t time.Time, skew int) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	k = k.normal()
	if len(code) != k.Digits {
		return 0, false
	}
	now := k.Step(t)
	var found int64
	ok := false
	for d := -skew; d <= skew; d++ {
		if subtle.ConstantTimeCompare([]byte(k.At(now+int64(d))), []byte(code)) == 1 && !ok {
			found, ok = now+int64(d), true
		}
	}
	return found, ok
}
