package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const keySize = 32

var errKey = errors.New("the team's credential key is invalid or does not match the database")

// ReadKey reads a 256-bit key from path, encoded as 64 hexadecimal digits.
func ReadKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // controlled key path inside data directory
	if err != nil {
		return nil, errors.New("cannot read encryption key file")
	}
	defer clear(raw)
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != keySize {
		clear(key)
		return nil, errKey
	}
	return key, nil
}

// LoadOrCreateKey loads the 256-bit master key from path, or creates it atomically with mode 0600 on first start.
func LoadOrCreateKey(path string) ([]byte, error) {
	if _, err := os.Stat(path); err == nil {
		return ReadKey(path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	encoded := []byte(hex.EncodeToString(key) + "\n")
	defer clear(encoded)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		clear(key)
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		clear(key)
		return nil, err
	}
	return key, nil
}

// DeriveAEAD derives a domain-separated AES-256-GCM cipher from a 256-bit root key.
func DeriveAEAD(key []byte, domain string) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, errKey
	}
	enc, err := hkdf.Key(sha256.New, key, nil, domain, keySize)
	if err != nil {
		return nil, errKey
	}
	defer clear(enc)
	block, err := aes.NewCipher(enc)
	if err != nil {
		return nil, errKey
	}
	return cipher.NewGCM(block)
}

// DeriveKey derives a domain-separated 256-bit key from a 256-bit root key.
func DeriveKey(key []byte, domain string) ([]byte, error) {
	if len(key) != keySize {
		return nil, errKey
	}
	k, err := hkdf.Key(sha256.New, key, nil, domain, keySize)
	if err != nil {
		return nil, errKey
	}
	return k, nil
}

// SealValue encrypts plain with AES-256-GCM and binds context as additional authenticated data.
func SealValue(a cipher.AEAD, plain []byte, context string) ([]byte, error) {
	return seal(a, plain, context)
}

// UnsealValue decrypts box with AES-256-GCM and verifies context as additional authenticated data.
func UnsealValue(a cipher.AEAD, box []byte, context string) ([]byte, error) {
	return unseal(a, box, context)
}

// The AES-GCM envelope and separated HKDF policy key follow the vault's existing key design.
func derives(key []byte) (cipher.AEAD, []byte, error) {
	if len(key) != keySize {
		return nil, nil, errKey
	}
	a, err := DeriveAEAD(key, "beacon/team-credential/encryption/v1")
	if err != nil {
		return nil, nil, err
	}
	mac, err := hkdf.Key(sha256.New, key, nil, "beacon/team-credential/policy/v1", keySize)
	if err != nil {
		return nil, nil, errKey
	}
	return a, mac, err
}

func seal(a cipher.AEAD, value []byte, context string) ([]byte, error) {
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return a.Seal(nonce, nonce, value, []byte(context)), nil
}

func unseal(a cipher.AEAD, box []byte, context string) ([]byte, error) {
	if len(box) < a.NonceSize()+a.Overhead() {
		return nil, errKey
	}
	p, err := a.Open(nil, box[:a.NonceSize()], box[a.NonceSize():], []byte(context))
	if err != nil {
		return nil, errKey
	}
	return p, nil
}
