package mysqlwire

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
)

func TestPackets(t *testing.T) {
	seq := byte(255)
	if b := Packets(&seq, []byte("ab")); !bytes.Equal(b, []byte{2, 0, 0, 255, 'a', 'b'}) || seq != 0 {
		t.Errorf("%v, then %d", b, seq)
	}
	b := Packets(&seq, make([]byte, MaxPayload)) // a full packet is followed by another, here an empty one
	if len(b) != 4+MaxPayload+4 || !bytes.Equal(b[:4], []byte{0xff, 0xff, 0xff, 0}) || !bytes.Equal(b[4+MaxPayload:], []byte{0, 0, 0, 1}) || seq != 2 {
		t.Errorf("%d bytes, then %d", len(b), seq)
	}
}

func TestParseGreeting(t *testing.T) {
	old := append([]byte{GreetingVersion}, "4.0.1\x00\x07\x00\x00\x00abcdefgh\x00\x05\x00"...)
	g, ok := ParseGreeting(old)
	if !ok || g.Version != "4.0.1" || g.ConnID != 7 || string(g.Nonce) != "abcdefgh" || g.Caps != 5 || g.Plugin != "" {
		t.Errorf("a server of before 4.1: %+v %v", g, ok)
	}
	for n := range old {
		if g, ok := ParseGreeting(old[:n]); ok {
			t.Errorf("%d bytes: %+v", n, g)
		}
	}
	full := append(bytes.Clone(old), "\x21\x02\x00\x08\x00\x15"...) // PLUGIN_AUTH, a nonce of 20 bytes and a NUL
	full[len(old)-1] = 0x80                                         // SECURE_CONNECTION
	full = append(append(full, make([]byte, 10)...), "ijklmnopqrst\x00caching_sha2_password\x00"...)
	g, ok = ParseGreeting(full)
	if !ok || g.Charset != 0x21 || g.Status != 2 || g.Caps != 0x88005 || string(g.Nonce) != "abcdefghijklmnopqrst" || g.Plugin != CachingSHA2 {
		t.Errorf("%+v %v", g, ok)
	}
}

func TestScramble(t *testing.T) {
	nonce := []byte{10, 47, 74, 111, 75, 73, 34, 48, 88, 76, 114, 74, 37, 13, 3, 80, 82, 2, 23, 21}
	for _, c := range []struct{ plugin, password, want string }{
		{CachingSHA2, "secret", "f490e76f66d9d86665ce54d98c78d0acfe2fb0b08b423da807144873d30b312c"},
		{NativePassword, "secret", "6a149bdd80bda1ebf0fa2bd2cf2e9717fecc34bb"},
		{CachingSHA2, "", ""},
		{"auth_gssapi_client", "", ""},
	} {
		if got, ok := Scramble(c.plugin, c.password, nonce); !ok || hex.EncodeToString(got) != c.want {
			t.Errorf("%s of %q: %x %v", c.plugin, c.password, got, ok)
		}
	}
	if _, ok := Scramble("auth_gssapi_client", "secret", nonce); ok {
		t.Error("a plugin it does not speak had an answer")
	}
}

func TestEncryptPasswordKeys(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der := x509.MarshalPKCS1PublicKey(&key.PublicKey)
	good := pem.EncodeToMemory(&pem.Block{Type: "RSA PUBLIC KEY", Bytes: der})
	nonce := []byte("abcdefghij0123456789")
	if _, err := EncryptPassword(good, "s3cret", nonce); err != nil {
		t.Error(err)
	}
	var bad KeyError
	for name, k := range map[string][]byte{"not PEM": der, "another key": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der[:20]})} {
		if _, err := EncryptPassword(k, "s3cret", nonce); !errors.As(err, &bad) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := EncryptPassword(good, "s3cret", nil); !errors.As(err, &bad) {
		t.Errorf("no nonce: %v", err)
	}
	if _, err := EncryptPassword(good, strings.Repeat("x", 300), nonce); err == nil || errors.As(err, &bad) {
		t.Errorf("a password longer than the key takes: %v", err)
	}
}

func TestLenenc(t *testing.T) {
	for _, c := range []struct {
		in   []byte
		n    uint64
		rest int
		ok   bool
	}{
		{[]byte{0xfa, 9}, 0xfa, 1, true},
		{[]byte{0xfc, 1, 2}, 0x201, 0, true},
		{[]byte{0xfd, 1, 2, 3, 9, 9}, 0x30201, 2, true},
		{[]byte{0xfe, 1, 0, 0, 0, 0, 0, 0, 0x80}, 1<<63 + 1, 0, true},
		{nil, 0, 0, false},
		{[]byte{0xfb}, 0, 0, false},
		{[]byte{0xff, 1, 2}, 0, 0, false},
		{[]byte{0xfc, 1}, 0, 0, false},
		{[]byte{0xfe, 1, 0, 0, 0, 0, 0, 0}, 0, 0, false},
	} {
		if n, rest, ok := Lenenc(c.in); n != c.n || len(rest) != c.rest || ok != c.ok {
			t.Errorf("% x: %#x, %d bytes after, %v", c.in, n, len(rest), ok)
		}
	}
}
