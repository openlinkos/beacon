package probe

import (
	"bytes"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"hash"
	"strings"
	"testing"
)

// scramServer is the server's side of SCRAM (RFC 5802) for the fake servers: it knows one user's
// password, checks the client's proof and proves the password back, or, with badSignature, proves
// something else.
type scramServer struct {
	hash               func() hash.Hash
	user, password     string // user "" takes any name (PostgreSQL's)
	badSignature       bool
	salt               []byte
	clientFirstBare    string
	serverFirst        string
	salted, storedKey  []byte
	authMessage, nonce string
}

func newSCRAMServer(h func() hash.Hash, user, password string) *scramServer {
	return &scramServer{hash: h, user: user, password: password, salt: []byte("salt-of-the-earth"), nonce: "server-nonce"}
}

func (s *scramServer) mac(key []byte, msg string) []byte {
	m := hmac.New(s.hash, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// first answers the client's first message; false when it names another user.
func (s *scramServer) first(clientFirst string) (string, bool) {
	bare, ok := strings.CutPrefix(clientFirst, "n,,")
	if !ok {
		return "", false
	}
	a := scramAttrs(bare)
	if s.user != "" && a['n'] != scramName.Replace(s.user) {
		return "", false
	}
	s.clientFirstBare = bare
	s.serverFirst = "r=" + a['r'] + s.nonce + ",s=" + base64.StdEncoding.EncodeToString(s.salt) + ",i=4096"
	s.salted, _ = pbkdf2.Key(s.hash, s.password, s.salt, 4096, s.hash().Size())
	h := s.hash()
	h.Write(s.mac(s.salted, "Client Key"))
	s.storedKey = h.Sum(nil)
	return s.serverFirst, true
}

// final checks the client's proof and answers with the server's signature; false when the proof is
// wrong.
func (s *scramServer) final(clientFinal string) (string, bool) {
	withoutProof, proof, _ := strings.Cut(clientFinal, ",p=")
	s.authMessage = s.clientFirstBare + "," + s.serverFirst + "," + withoutProof
	sig := s.mac(s.storedKey, s.authMessage)
	got, err := base64.StdEncoding.DecodeString(proof)
	if err != nil || len(got) != len(sig) || s.salted == nil {
		return "", false
	}
	for i := range got {
		got[i] ^= sig[i]
	}
	h := s.hash()
	h.Write(got)
	if !bytes.Equal(h.Sum(nil), s.storedKey) {
		return "", false
	}
	v := s.mac(s.mac(s.salted, "Server Key"), s.authMessage)
	if s.badSignature {
		v[0] ^= 1
	}
	return "v=" + base64.StdEncoding.EncodeToString(v), true
}

// The client against the server, with each hash: the right password signs in, a wrong one is refused,
// and a server that cannot prove the password is refused by the client.
func TestSCRAM(t *testing.T) {
	for name, h := range map[string]func() hash.Hash{"SHA-1": sha1.New, "SHA-256": sha256.New, "SHA-512": sha512.New} {
		run := func(password string, bad bool) (serverOK bool, clientErr error) {
			srv := newSCRAMServer(h, "probe,=user", "s3cret")
			srv.badSignature = bad
			c := newSCRAM(h, "probe,=user", password)
			first := c.clientFirst()
			if !strings.Contains(first, "n=probe=2C=3Duser,") {
				t.Errorf("%s: the user name unescaped: %s", name, first)
			}
			serverFirst, ok := srv.first(first)
			if !ok {
				t.Fatalf("%s: the server does not know the user", name)
			}
			final, err := c.clientFinal(serverFirst)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			serverFinal, ok := srv.final(final)
			if !ok {
				return false, nil
			}
			return true, c.verify(serverFinal)
		}
		if ok, err := run("s3cret", false); !ok || err != nil {
			t.Errorf("%s: %v %v", name, ok, err)
		}
		if ok, _ := run("guess", false); ok {
			t.Errorf("%s: a wrong password signed in", name)
		}
		if _, err := run("s3cret", true); err == nil || classify(t.Context(), err) != ReasonAuth || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: a wrong server signature: %v", name, err)
		}
	}
	c := newSCRAM(sha256.New, "u", "pw")
	c.clientFirst()
	for _, bad := range []string{"r=other,s=c2FsdA==,i=4096", "r=" + c.nonce + ",s=c2FsdA==,i=4096", "r=" + c.nonce + "x,s=!,i=4096",
		"r=" + c.nonce + "x,s=c2FsdA==,i=0", "e=unknown-user"} {
		if _, err := c.clientFinal(bad); err == nil {
			t.Errorf("server-first %q: no error", bad)
		}
	}
	if err := newSCRAM(sha256.New, "u", "pw").verify("v=AAAA"); err == nil {
		t.Error("a final message before the first: no error")
	}
}

// TestSCRAMSHA1Vector checks the client's side of SCRAM-SHA-1 with RFC 5802's example.
func TestSCRAMSHA1Vector(t *testing.T) {
	s := &scram{hash: sha1.New, password: "pencil", nonce: "fyko+d2lbbFgONRv9qkxdawL", clientFirstBare: "n=user,r=fyko+d2lbbFgONRv9qkxdawL"}
	final, err := s.clientFinal("r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,s=QSXCR+Q6sek8bf92,i=4096")
	if err != nil || final != "c=biws,r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,p=v0X8v3Bz2T0CJGbJQyF0X+HI4Ts=" {
		t.Fatalf("client final: %v %s", err, final)
	}
	if err := s.verify("v=rmF9pqV8S7suAoZWja4dJRkFsKQ="); err != nil {
		t.Error(err)
	}
}
