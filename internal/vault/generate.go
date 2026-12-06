package vault

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 TOTP and the HIBP range API are defined over SHA-1
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"hash"
	"math"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/passwords"
)

// randN is a uniform random number in [0, n) from crypto/rand.
func randN(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return int(v.Int64())
}

// GeneratorInput says what to generate. Nil switches mean on.
type GeneratorInput struct {
	Type           string  `json:"type,omitempty"` // password (default), passphrase or username
	Length         int     `json:"length,omitempty"`
	Uppercase      *bool   `json:"uppercase,omitempty"`
	Lowercase      *bool   `json:"lowercase,omitempty"`
	Digits         *bool   `json:"digits,omitempty"`
	Symbols        *bool   `json:"symbols,omitempty"`
	AvoidAmbiguous bool    `json:"avoid_ambiguous,omitempty"`
	MinDigits      int     `json:"min_digits,omitempty"`
	MinSymbols     int     `json:"min_symbols,omitempty"`
	Words          int     `json:"words,omitempty"`
	Separator      *string `json:"separator,omitempty"`
	Capitalise     bool    `json:"capitalise,omitempty"`
	IncludeNumber  bool    `json:"include_number,omitempty"`
	// A username, as Bitwarden's generator makes them: a random word (UsernameWord, the default, with
	// Capitalise and IncludeNumber), Email with +random before its @ (UsernamePlusEmail), a random
	// address at Domain (UsernameCatchAll), or a new alias at the person's email forwarding service
	// (UsernameForwarded: Forwarder, and the Website it is for, if any; Service.GenerateFor).
	UsernameType string `json:"username_type,omitempty"`
	Email        string `json:"email,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Forwarder    string `json:"forwarder,omitempty"`
	Website      string `json:"website,omitempty"`
}

// The kinds of username.
const (
	UsernameWord      = "word"
	UsernamePlusEmail = "plus_email"
	UsernameCatchAll  = "catch_all"
)

// Generated is a new password or passphrase, and its entropy in bits.
type Generated struct {
	Value       string  `json:"value"`
	EntropyBits float64 `json:"entropy_bits"`
}

const symbolSet = "!@#$%^&*-_=+?"

func on(b *bool) bool { return b == nil || *b }

// Generate makes a password or a passphrase with crypto/rand.
func Generate(in GeneratorInput) (Generated, error) {
	switch in.Type {
	case "", "password":
		return generatePassword(in)
	case "passphrase":
		return generatePassphrase(in)
	case "username":
		return generateUsername(in)
	}
	return Generated{}, inputErr("type is password, passphrase or username")
}

func generatePassword(in GeneratorInput) (Generated, error) {
	if in.Length == 0 {
		in.Length = 20
	}
	upper, lower, digits := "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz", "0123456789"
	if in.AvoidAmbiguous {
		upper, lower, digits = "ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnopqrstuvwxyz", "23456789"
	}
	var sets []string
	var required []string
	if on(in.Uppercase) {
		sets, required = append(sets, upper), append(required, upper)
	}
	if on(in.Lowercase) {
		sets, required = append(sets, lower), append(required, lower)
	}
	if on(in.Digits) {
		sets = append(sets, digits)
		for range max(in.MinDigits, 1) {
			required = append(required, digits)
		}
	}
	if on(in.Symbols) {
		sets = append(sets, symbolSet)
		for range max(in.MinSymbols, 1) {
			required = append(required, symbolSet)
		}
	}
	switch {
	case in.Length < 5 || in.Length > 128:
		return Generated{}, inputErr("length is 5 to 128")
	case len(sets) == 0:
		return Generated{}, inputErr("switch on at least one kind of character")
	case in.MinDigits < 0 || in.MinSymbols < 0 || in.MinDigits > 0 && !on(in.Digits) || in.MinSymbols > 0 && !on(in.Symbols):
		return Generated{}, inputErr("minimums are for kinds of character that are switched on")
	case len(required) > in.Length:
		return Generated{}, inputErr("the minimums add up to more than the length")
	}
	all := strings.Join(sets, "")
	out := make([]byte, 0, in.Length)
	for _, set := range required {
		out = append(out, set[randN(len(set))])
	}
	for len(out) < in.Length {
		out = append(out, all[randN(len(all))])
	}
	for i := len(out) - 1; i > 0; i-- { // Fisher-Yates
		j := randN(i + 1)
		out[i], out[j] = out[j], out[i]
	}
	return Generated{Value: string(out), EntropyBits: round1(float64(in.Length) * math.Log2(float64(len(all))))}, nil
}

func generatePassphrase(in GeneratorInput) (Generated, error) {
	if in.Words == 0 {
		in.Words = 6
	}
	sep := "-"
	if in.Separator != nil {
		sep = *in.Separator
	}
	if in.Words < 3 || in.Words > 20 || len(sep) > 3 || !lineOK(sep, 3) {
		return Generated{}, inputErr("a passphrase has 3 to 20 words and a separator of at most 3 characters")
	}
	list := passphraseWords(sep)
	if len(list) == 0 {
		return Generated{}, inputErr("every word holds the separator: choose another")
	}
	parts := make([]string, in.Words)
	for i := range parts {
		w := list[randN(len(list))]
		if in.Capitalise {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		parts[i] = w
	}
	bits := float64(in.Words) * math.Log2(float64(len(list)))
	if in.IncludeNumber {
		i := randN(len(parts))
		parts[i] += strconv.Itoa(randN(10))
		bits += math.Log2(10 * float64(in.Words))
	}
	return Generated{Value: strings.Join(parts, sep), EntropyBits: round1(bits)}, nil
}

// passphraseWords are the words a passphrase with separator sep draws from: those that do not hold it,
// so that the passphrase splits back into its words ("t-shirt" is left out when the separator is "-").
func passphraseWords(sep string) []string {
	list := passwords.Words()
	if sep == "" {
		return list
	}
	kept := make([]string, 0, len(list))
	for _, w := range list {
		if !strings.Contains(w, sep) {
			kept = append(kept, w)
		}
	}
	return kept
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

// The random part of an email username: Bitwarden's eight lower-case letters and digits.
const (
	emailRandomSet = "abcdefghijklmnopqrstuvwxyz1234567890"
	emailRandomLen = 8
)

var domainRE = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// emailDomain is a domain an address may be at: a host name of two labels or more, in lower case.
func emailDomain(d string) (string, bool) {
	d = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(d), "@"), "."))
	return d, len(d) <= 253 && domainRE.MatchString(d)
}

func randomFrom(set string, n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = set[randN(len(set))]
	}
	return string(out)
}

func generateUsername(in GeneratorInput) (Generated, error) {
	random := float64(emailRandomLen) * math.Log2(float64(len(emailRandomSet)))
	switch in.UsernameType {
	case "", UsernameWord:
		list := passwords.Words()
		w := list[randN(len(list))]
		bits := math.Log2(float64(len(list)))
		if in.Capitalise {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		if in.IncludeNumber {
			w += fmt.Sprintf("%04d", randN(10000))
			bits += math.Log2(10000)
		}
		return Generated{Value: w, EntropyBits: round1(bits)}, nil
	case UsernamePlusEmail:
		email := strings.TrimSpace(in.Email)
		at := strings.LastIndexByte(email, '@')
		local := ""
		if at > 0 {
			local = email[:at]
		}
		domain, ok := emailDomain(email[at+1:])
		if !ok || local == "" || len(local) > 64 || !lineOK(local, 64) || strings.ContainsAny(local, " @\"<>()[],;:") {
			return Generated{}, inputErr("email is an address such as name@example.com")
		}
		return Generated{Value: local + "+" + randomFrom(emailRandomSet, emailRandomLen) + "@" + domain, EntropyBits: round1(random)}, nil
	case UsernameCatchAll:
		domain, ok := emailDomain(in.Domain)
		if !ok {
			return Generated{}, inputErr("domain is a domain such as example.com")
		}
		return Generated{Value: randomFrom(emailRandomSet, emailRandomLen) + "@" + domain, EntropyBits: round1(random)}, nil
	case UsernameForwarded:
		return Generated{}, inputErr("a forwarded email alias comes from the person's own forwarding service")
	}
	return Generated{}, inputErr("username_type is word, plus_email, catch_all or forwarded")
}

// ---- SSH keys

func generateSSHKey() (*SSHKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	private := string(pem.EncodeToMemory(block))
	public := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	fp := ssh.FingerprintSHA256(sp)
	return &SSHKey{PrivateKey: &private, PublicKey: &public, Fingerprint: &fp}, nil
}

// completeSSHKey fills in the public key and fingerprint it can work out.
func completeSSHKey(k *SSHKey) error {
	if k.PublicKey == nil && k.PrivateKey != nil {
		if raw, err := ssh.ParseRawPrivateKey([]byte(*k.PrivateKey)); err == nil {
			if signer, err := ssh.NewSignerFromKey(raw); err == nil {
				pub := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
				k.PublicKey = &pub
			}
		}
	}
	if k.PublicKey != nil {
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*k.PublicKey))
		if err != nil {
			return inputErr("the public key is not in the authorized_keys form")
		}
		fp := ssh.FingerprintSHA256(pk)
		k.Fingerprint = &fp
	}
	return nil
}

// ---- TOTP (RFC 6238)

// TOTP is a parsed TOTP secret.
type TOTP struct {
	Secret    []byte
	Algorithm string // SHA1, SHA256 or SHA512
	Digits    int
	Period    int
}

// TOTPCode is a current code and how long it lasts.
type TOTPCode struct {
	Code      string `json:"code"`
	Period    int    `json:"period"`
	Remaining int    `json:"remaining"`
	Digits    int    `json:"digits"`
}

// ParseTOTP reads a base32 secret or an otpauth://totp/ URI.
func ParseTOTP(s string) (TOTP, error) {
	t := TOTP{Algorithm: "SHA1", Digits: 6, Period: 30}
	secret := s
	if strings.HasPrefix(strings.ToLower(s), "otpauth://") {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Host, "totp") {
			return TOTP{}, fmt.Errorf("not an otpauth://totp/ URI")
		}
		q := u.Query()
		secret = q.Get("secret")
		if a := strings.ToUpper(q.Get("algorithm")); a != "" {
			t.Algorithm = a
		}
		if d := q.Get("digits"); d != "" {
			t.Digits, _ = strconv.Atoi(d)
		}
		if p := q.Get("period"); p != "" {
			t.Period, _ = strconv.Atoi(p)
		}
	}
	clean := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(secret))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
	switch {
	case err != nil || len(key) == 0:
		return TOTP{}, fmt.Errorf("the secret is not base32")
	case t.Algorithm != "SHA1" && t.Algorithm != "SHA256" && t.Algorithm != "SHA512":
		return TOTP{}, fmt.Errorf("unknown algorithm")
	case t.Digits < 6 || t.Digits > 10 || t.Period < 1 || t.Period > 300:
		return TOTP{}, fmt.Errorf("digits are 6 to 10 and the period 1 to 300 seconds")
	}
	t.Secret = key
	return t, nil
}

// At is the code for time now.
func (t TOTP) At(now time.Time) TOTPCode {
	counter := uint64(now.Unix()) / uint64(t.Period)
	var h func() hash.Hash
	switch t.Algorithm {
	case "SHA256":
		h = sha256.New
	case "SHA512":
		h = sha512.New
	default:
		h = sha1.New
	}
	mac := hmac.New(h, t.Secret)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint64(sum[off])&0x7f)<<24 | uint64(sum[off+1])<<16 | uint64(sum[off+2])<<8 | uint64(sum[off+3])
	code := strconv.FormatUint(bin%uint64(math.Pow10(t.Digits)), 10)
	code = strings.Repeat("0", t.Digits-len(code)) + code
	return TOTPCode{Code: code, Period: t.Period, Remaining: t.Period - int(uint64(now.Unix())%uint64(t.Period)), Digits: t.Digits}
}

func (s *Service) totpNow(secret string) (TOTPCode, error) {
	t, err := ParseTOTP(secret)
	if err != nil {
		return TOTPCode{}, err
	}
	return t.At(s.d.Now()), nil
}
