// Package scramtest is the server's side of SCRAM (RFC 5802) for fake servers in tests: it knows one
// user's password, checks the client's proof and proves the password back, or, with BadSignature,
// proves something else. It depends on the standard library only, so that it checks the client in
// package scram rather than sharing its code.
package scramtest

import (
	"bytes"
	"crypto/hmac"
	"crypto/pbkdf2"
	"encoding/base64"
	"hash"
	"strings"
)

// Server is one conversation, the server's side.
type Server struct {
	// BadSignature has the server answer with a signature that does not prove the password.
	BadSignature bool

	hash               func() hash.Hash
	user, password     string // user "" takes any name (PostgreSQL's)
	salt               []byte
	clientFirstBare    string
	serverFirst        string
	salted, storedKey  []byte
	authMessage, nonce string
}

// NewServer begins a conversation for user ("" for any) with password, hashing with h.
func NewServer(h func() hash.Hash, user, password string) *Server {
	return &Server{hash: h, user: user, password: password, salt: []byte("salt-of-the-earth"), nonce: "server-nonce"}
}

// name is a user name as SCRAM writes it, with = and , escaped.
var name = strings.NewReplacer("=", "=3D", ",", "=2C")

func (s *Server) mac(key []byte, msg string) []byte {
	m := hmac.New(s.hash, key)
	m.Write([]byte(msg))
	return m.Sum(nil)
}

// First answers the client's first message; false when it names another user.
func (s *Server) First(clientFirst string) (string, bool) {
	bare, ok := strings.CutPrefix(clientFirst, "n,,")
	if !ok {
		return "", false
	}
	a := map[byte]string{}
	for part := range strings.SplitSeq(bare, ",") {
		if len(part) >= 2 && part[1] == '=' {
			a[part[0]] = part[2:]
		}
	}
	if s.user != "" && a['n'] != name.Replace(s.user) {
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

// Started reports whether the server has answered a client's first message.
func (s *Server) Started() bool { return s.serverFirst != "" }

// Final checks the client's proof and answers with the server's signature; false when the proof is
// wrong.
func (s *Server) Final(clientFinal string) (string, bool) {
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
	if s.BadSignature {
		v[0] ^= 1
	}
	return "v=" + base64.StdEncoding.EncodeToString(v), true
}
