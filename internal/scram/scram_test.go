package scram

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"hash"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/scram/scramtest"
)

// The client against the server, with each hash: the right password signs in, a wrong one is refused,
// and a server that cannot prove the password is refused by the client.
func TestSCRAM(t *testing.T) {
	for name, h := range map[string]func() hash.Hash{"SHA-1": sha1.New, "SHA-256": sha256.New, "SHA-512": sha512.New} {
		run := func(password string, bad bool) (serverOK bool, clientErr error) {
			srv := scramtest.NewServer(h, "probe,=user", "s3cret")
			srv.BadSignature = bad
			c := New(h, "probe,=user", password)
			first := c.First()
			if !strings.Contains(first, "n=probe=2C=3Duser,") {
				t.Errorf("%s: the user name unescaped: %s", name, first)
			}
			serverFirst, ok := srv.First(first)
			if !ok {
				t.Fatalf("%s: the server does not know the user", name)
			}
			final, err := c.Final(serverFirst)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			serverFinal, ok := srv.Final(final)
			if !ok {
				return false, nil
			}
			return true, c.Verify(serverFinal)
		}
		if ok, err := run("s3cret", false); !ok || err != nil {
			t.Errorf("%s: %v %v", name, ok, err)
		}
		if ok, _ := run("guess", false); ok {
			t.Errorf("%s: a wrong password signed in", name)
		}
		if _, err := run("s3cret", true); !errors.Is(err, ErrAuth) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: a wrong server signature: %v", name, err)
		}
	}
	c := New(sha256.New, "u", "pw")
	c.First()
	for bad, kind := range map[string]error{
		"r=other,s=c2FsdA==,i=4096":                ErrAuth,
		"r=" + c.nonce + ",s=c2FsdA==,i=4096":      ErrAuth,
		"r=" + c.nonce + "x,s=!,i=4096":            ErrProtocol,
		"r=" + c.nonce + "x,s=c2FsdA==,i=0":        ErrProtocol,
		"r=" + c.nonce + "x,s=c2FsdA==,i=99999999": ErrProtocol,
		"e=unknown-user":                           ErrAuth,
	} {
		if _, err := c.Final(bad); !errors.Is(err, kind) {
			t.Errorf("server-first %q: %v, not %v", bad, err, kind)
		}
	}
	if err := New(sha256.New, "u", "pw").Verify("v=AAAA"); !errors.Is(err, ErrProtocol) {
		t.Errorf("a final message before the first: %v", err)
	}
	if err := New(sha256.New, "u", "pw").Verify("e=other-error"); !errors.Is(err, ErrAuth) || err.Error() != "SCRAM: other-error" {
		t.Errorf("the server's error: %v", err)
	}
}

// TestSCRAMVector checks the client's side of SCRAM-SHA-256 with RFC 7677's example.
func TestSCRAMVector(t *testing.T) {
	s := &Client{hash: sha256.New, password: "pencil", nonce: "rOprNGfwEbeRWgbNEkqO", clientFirstBare: "n=user,r=rOprNGfwEbeRWgbNEkqO"}
	final, err := s.Final("r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,s=W22ZaJ0SNY7soEsUEjb6gQ==,i=4096")
	if err != nil || final != "c=biws,r=rOprNGfwEbeRWgbNEkqO%hvYDpWUa2RaTCAfuxFIlj)hNlF$k0,p=dHzbZapWIk4jUhN+Ute9ytag9zjfMHgsqmmiz7AndVQ=" {
		t.Fatalf("client final: %v %s", err, final)
	}
	if err := s.Verify("v=6rriTRBi23WpRR/wtup+mMhUZUn/dB5nLTJRsjl95G4="); err != nil {
		t.Error(err)
	}
	if err := s.Verify("v=AAAA"); err == nil {
		t.Error("a wrong server signature")
	}
	if _, err := (&Client{hash: sha256.New, nonce: "abc"}).Final("r=xyz,s=c2FsdA==,i=1"); err == nil {
		t.Error("a nonce that does not extend the client's")
	}
}

// TestSCRAMSHA1Vector checks the client's side of SCRAM-SHA-1 with RFC 5802's example.
func TestSCRAMSHA1Vector(t *testing.T) {
	s := &Client{hash: sha1.New, password: "pencil", nonce: "fyko+d2lbbFgONRv9qkxdawL", clientFirstBare: "n=user,r=fyko+d2lbbFgONRv9qkxdawL"}
	final, err := s.Final("r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,s=QSXCR+Q6sek8bf92,i=4096")
	if err != nil || final != "c=biws,r=fyko+d2lbbFgONRv9qkxdawL3rfcNHYJY1ZVvWVs7j,p=v0X8v3Bz2T0CJGbJQyF0X+HI4Ts=" {
		t.Fatalf("client final: %v %s", err, final)
	}
	if err := s.Verify("v=rmF9pqV8S7suAoZWja4dJRkFsKQ="); err != nil {
		t.Error(err)
	}
}
