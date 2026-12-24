// Package mysqlwire is what a client of MySQL's (and MariaDB's) protocol reads and writes the same way
// whatever it signs in for, with the standard library alone: packets, the server's greeting, the
// proofs of a password, and length-encoded integers. The probe (MySQL monitors) and Beacon (MySQL
// databases it keeps the logins of) share it; each has its own exchange with the server, its own limits
// and its own errors.
package mysqlwire

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // G505: mysql_native_password and the RSA padding MySQL uses are SHA-1 by definition
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"slices"
)

// The capability flags a server offers and a client asks for.
const (
	ClientLongPassword     uint32 = 1 << 0
	ClientFoundRows        uint32 = 1 << 1
	ClientConnectWithDB    uint32 = 1 << 3
	ClientCompress         uint32 = 1 << 5
	ClientLocalFiles       uint32 = 1 << 7
	ClientProtocol41       uint32 = 1 << 9
	ClientSSL              uint32 = 1 << 11
	ClientTransactions     uint32 = 1 << 13
	ClientSecureConnection uint32 = 1 << 15
	ClientMultiStatements  uint32 = 1 << 16
	ClientMultiResults     uint32 = 1 << 17
	ClientPSMultiResults   uint32 = 1 << 18
	ClientPluginAuth       uint32 = 1 << 19
	ClientConnectAttrs     uint32 = 1 << 20
	ClientPluginAuthLenenc uint32 = 1 << 21
	ClientSessionTrack     uint32 = 1 << 23
	ClientDeprecateEOF     uint32 = 1 << 24
	ClientOptionalMetadata uint32 = 1 << 25 // results without their columns' definitions, which the reader of a relay counts on
	ClientZstdCompression  uint32 = 1 << 26
	ClientQueryAttributes  uint32 = 1 << 27
	ClientMultiFactorAuth  uint32 = 1 << 28
)

// The authentication plugins the package's users speak.
const (
	NativePassword = "mysql_native_password" //nolint:gosec // G101: a plugin's name, not a credential
	CachingSHA2    = "caching_sha2_password"
	ClearPassword  = "mysql_clear_password" // the password itself, for a connection over TLS alone
)

const (
	// MaxPayload is the most a packet carries; a payload that long or longer goes on in the next packet.
	MaxPayload = 1<<24 - 1
	// GreetingVersion is the first byte of a server's greeting (Handshake v10).
	GreetingVersion = 10
)

// Packets is payload as the packets that carry it, numbered from *seq on: each a 3-byte length, a
// sequence number and its part of the payload.
func Packets(seq *byte, payload []byte) (b []byte) {
	for {
		n := min(len(payload), MaxPayload)
		b = append(b, byte(n), byte(n>>8), byte(n>>16), *seq)
		b = append(b, payload[:n]...)
		*seq++
		payload = payload[n:]
		if n < MaxPayload {
			return b
		}
	}
}

// Greeting is a server's greeting.
type Greeting struct {
	Version string
	ConnID  uint32
	Caps    uint32
	Charset byte
	Status  uint16
	Nonce   []byte
	Plugin  string
}

// ParseGreeting reads a server's greeting, whose first byte is GreetingVersion: the server's version ended
// by a NUL, the connection's ID, the first 8 bytes of the nonce, a filler, the lower 2 bytes of the
// capabilities, the character set, the status flags, the upper 2 bytes of the capabilities, the nonce's
// length, 10 reserved bytes, the rest of the nonce, and the authentication plugin's name. It reports false
// for one too short.
func ParseGreeting(b []byte) (Greeting, bool) {
	var g Greeting
	if len(b) == 0 {
		return g, false
	}
	version, rest, ok := bytes.Cut(b[1:], []byte{0})
	if !ok || len(rest) < 4+8+1+2 {
		return g, false
	}
	g.Version = string(version)
	g.ConnID = binary.LittleEndian.Uint32(rest)
	g.Nonce = bytes.Clone(rest[4:12])
	g.Caps = uint32(binary.LittleEndian.Uint16(rest[13:]))
	rest = rest[15:]
	if len(rest) < 16 { // a server of before 4.1 ends here
		return g, true
	}
	g.Charset = rest[0]
	g.Status = binary.LittleEndian.Uint16(rest[1:])
	g.Caps |= uint32(binary.LittleEndian.Uint16(rest[3:])) << 16
	n := max(13, int(rest[5])-8)
	rest = rest[16:]
	if g.Caps&ClientSecureConnection != 0 && len(rest) >= n {
		g.Nonce = append(g.Nonce, bytes.TrimSuffix(rest[:n], []byte{0})...)
		rest = rest[n:]
	}
	if g.Caps&ClientPluginAuth != 0 {
		plugin, _, _ := bytes.Cut(rest, []byte{0})
		g.Plugin = string(plugin)
	}
	return g, true
}

// Scramble is the answer to the server's nonce that proves the password, for plugin: NativePassword or
// CachingSHA2. It reports false for any other. No password has an empty answer.
func Scramble(plugin, password string, nonce []byte) ([]byte, bool) {
	if password == "" {
		return nil, true
	}
	var a, b []byte
	switch plugin {
	case NativePassword:
		s1 := sha1.Sum([]byte(password))                      //nolint:gosec // G401: the protocol's
		s2 := sha1.Sum(s1[:])                                 //nolint:gosec // G401: the protocol's
		s3 := sha1.Sum(append(slices.Clone(nonce), s2[:]...)) //nolint:gosec // G401: the protocol's
		a, b = s1[:], s3[:]
	case CachingSHA2:
		m1 := sha256.Sum256([]byte(password))
		m2 := sha256.Sum256(m1[:])
		m3 := sha256.Sum256(append(m2[:], nonce...))
		a, b = m1[:], m3[:]
	default:
		return nil, false
	}
	for i := range a {
		a[i] ^= b[i]
	}
	return a, true
}

// KeyError is why the key a server sent for the password is not one to encrypt it with.
type KeyError string

func (e KeyError) Error() string { return string(e) }

// EncryptPassword encrypts the password, with a NUL and mixed with the nonce, to the server's RSA key in
// PEM, as CachingSHA2's full authentication asks without TLS. What is no such key fails as a KeyError; a
// key too small for the password with crypto/rsa's own error.
func EncryptPassword(key []byte, password string, nonce []byte) ([]byte, error) {
	block, _ := pem.Decode(key)
	if block == nil || len(nonce) == 0 {
		return nil, KeyError("the server's RSA key is not PEM")
	}
	var pub *rsa.PublicKey
	if k, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		pub, _ = k.(*rsa.PublicKey)
	} else if k, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		pub = k
	}
	if pub == nil {
		return nil, KeyError("the server's key is not an RSA public key")
	}
	plain := append([]byte(password), 0)
	for i := range plain {
		plain[i] ^= nonce[i%len(nonce)]
	}
	return rsa.EncryptOAEP(sha1.New(), rand.Reader, pub, plain, nil) //nolint:gosec // G401: MySQL's padding is OAEP with SHA-1
}

// Lenenc reads a length-encoded integer: its value, and what follows it; false for NULL (0xfb), an
// error's mark (0xff) or too few bytes.
func Lenenc(b []byte) (uint64, []byte, bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	var size int
	switch b[0] {
	case 0xfc:
		size = 2
	case 0xfd:
		size = 3
	case 0xfe:
		size = 8
	case 0xfb, 0xff: // NULL and an error's mark: not lengths
		return 0, nil, false
	default:
		return uint64(b[0]), b[1:], true
	}
	if len(b) < 1+size {
		return 0, nil, false
	}
	var n uint64
	for i := size; i >= 1; i-- {
		n = n<<8 | uint64(b[i])
	}
	return n, b[1+size:], true
}
