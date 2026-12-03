package probe

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"encoding/base64"
	"hash"
	"strconv"
	"strings"
)

// ---- SCRAM (RFC 5802; SHA-256 in RFC 7677), the client's side, as PostgreSQL, Kafka and MongoDB
// speak it: without channel binding (the gs2 header n,,), and with the hash the mechanism names
// (SHA-1, SHA-256 or SHA-512). The server's final message is checked: a server that does not prove it
// knows the password too fails as auth. The password is never in an error.

type scram struct {
	hash                                                func() hash.Hash
	user, password, nonce, clientFirstBare, authMessage string
	salted                                              []byte
}

// newSCRAM begins a conversation as user ("" where the protocol names the user elsewhere, as
// PostgreSQL's startup message does) with password, hashing with h.
func newSCRAM(h func() hash.Hash, user, password string) *scram {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return &scram{hash: h, user: user, password: password, nonce: base64.RawStdEncoding.EncodeToString(b)}
}

// scramName is a user name as SCRAM writes it, with = and , escaped.
var scramName = strings.NewReplacer("=", "=3D", ",", "=2C")

func (s *scram) clientFirst() string {
	s.clientFirstBare = "n=" + scramName.Replace(s.user) + ",r=" + s.nonce
	return "n,," + s.clientFirstBare
}

func scramAttrs(msg string) map[byte]string {
	out := map[byte]string{}
	for part := range strings.SplitSeq(msg, ",") {
		if len(part) >= 2 && part[1] == '=' {
			out[part[0]] = part[2:]
		}
	}
	return out
}

func (s *scram) mac(key []byte, msg string) []byte {
	h := hmac.New(s.hash, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

func (s *scram) clientFinal(serverFirst string) (string, error) {
	a := scramAttrs(serverFirst)
	salt, err := base64.StdEncoding.DecodeString(a['s'])
	iter, ierr := strconv.Atoi(a['i'])
	switch {
	case a['e'] != "":
		return "", authError("SCRAM: %.200s", a['e'])
	case !strings.HasPrefix(a['r'], s.nonce) || len(a['r']) == len(s.nonce):
		return "", authError("SCRAM: the server's nonce does not extend the probe's")
	case err != nil || len(salt) == 0 || ierr != nil || iter < 1 || iter > 1<<20:
		return "", protocolError("SCRAM: an unreadable salt or iteration count")
	}
	size := s.hash().Size()
	s.salted, err = pbkdf2.Key(s.hash, s.password, salt, iter, size)
	if err != nil {
		return "", err
	}
	withoutProof := "c=biws,r=" + a['r']
	s.authMessage = s.clientFirstBare + "," + serverFirst + "," + withoutProof
	clientKey := s.mac(s.salted, "Client Key")
	h := s.hash()
	h.Write(clientKey)
	sig := s.mac(h.Sum(nil), s.authMessage)
	for i := range clientKey {
		clientKey[i] ^= sig[i]
	}
	return withoutProof + ",p=" + base64.StdEncoding.EncodeToString(clientKey), nil
}

// verify checks the server's signature: the server knew the password too.
func (s *scram) verify(serverFinal string) error {
	a := scramAttrs(serverFinal)
	if e, ok := a['e']; ok {
		return authError("SCRAM: %.200s", e)
	}
	if s.salted == nil {
		return protocolError("SCRAM: the server's final message before its first")
	}
	got, err := base64.StdEncoding.DecodeString(a['v'])
	want := s.mac(s.mac(s.salted, "Server Key"), s.authMessage)
	if err != nil || !hmac.Equal(got, want) {
		return authError("SCRAM: the server's signature does not match")
	}
	return nil
}
