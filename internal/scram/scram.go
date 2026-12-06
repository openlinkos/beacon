// Package scram is the client's side of SCRAM (RFC 5802; SHA-256 in RFC 7677), as PostgreSQL, Kafka
// and MongoDB speak it: without channel binding (the gs2 header n,,), and with the hash the mechanism
// names (SHA-1, SHA-256 or SHA-512). The server's final message is checked: a server that does not
// prove it knows the password too fails as ErrAuth. The password is never in an error.
package scram

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"
)

// The kinds of error a conversation ends with. Every error from Final and Verify wraps one of them,
// except a failure of PBKDF2 itself, which is returned as it is.
var (
	// ErrAuth is a conversation the credentials failed: the server refused them, its nonce does not
	// extend the client's, or it could not prove it knows the password.
	ErrAuth = errors.New("SCRAM: authentication failed")
	// ErrProtocol is a server's message that cannot be read, or that comes out of turn.
	ErrProtocol = errors.New("SCRAM: an unreadable message")
)

// failure is an error of a kind (ErrAuth or ErrProtocol) with its own text.
type failure struct {
	kind error
	msg  string
}

func (f *failure) Error() string { return f.msg }
func (f *failure) Unwrap() error { return f.kind }

// Client is one conversation, the client's side.
type Client struct {
	hash                                                func() hash.Hash
	user, password, nonce, clientFirstBare, authMessage string
	salted                                              []byte
}

// New begins a conversation as user ("" where the protocol names the user elsewhere, as PostgreSQL's
// startup message does) with password, hashing with h.
func New(h func() hash.Hash, user, password string) *Client {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return &Client{hash: h, user: user, password: password, nonce: base64.RawStdEncoding.EncodeToString(b)}
}

// name is a user name as SCRAM writes it, with = and , escaped.
var name = strings.NewReplacer("=", "=3D", ",", "=2C")

// First is the client's first message.
func (c *Client) First() string {
	c.clientFirstBare = "n=" + name.Replace(c.user) + ",r=" + c.nonce
	return "n,," + c.clientFirstBare
}

func attrs(msg string) map[byte]string {
	out := map[byte]string{}
	for part := range strings.SplitSeq(msg, ",") {
		if len(part) >= 2 && part[1] == '=' {
			out[part[0]] = part[2:]
		}
	}
	return out
}

func (c *Client) mac(key []byte, msg string) []byte {
	h := hmac.New(c.hash, key)
	h.Write([]byte(msg))
	return h.Sum(nil)
}

// Final answers the server's first message with the client's final one, which proves the password.
func (c *Client) Final(serverFirst string) (string, error) {
	a := attrs(serverFirst)
	salt, err := base64.StdEncoding.DecodeString(a['s'])
	iter, ierr := strconv.Atoi(a['i'])
	switch {
	case a['e'] != "":
		return "", &failure{ErrAuth, fmt.Sprintf("SCRAM: %.200s", a['e'])}
	case !strings.HasPrefix(a['r'], c.nonce) || len(a['r']) == len(c.nonce):
		return "", &failure{ErrAuth, "SCRAM: the server's nonce does not extend the client's"}
	case err != nil || len(salt) == 0 || ierr != nil || iter < 1 || iter > 1<<20:
		return "", &failure{ErrProtocol, "SCRAM: an unreadable salt or iteration count"}
	}
	size := c.hash().Size()
	c.salted, err = pbkdf2.Key(c.hash, c.password, salt, iter, size)
	if err != nil {
		return "", err
	}
	withoutProof := "c=biws,r=" + a['r']
	c.authMessage = c.clientFirstBare + "," + serverFirst + "," + withoutProof
	clientKey := c.mac(c.salted, "Client Key")
	h := c.hash()
	h.Write(clientKey)
	sig := c.mac(h.Sum(nil), c.authMessage)
	for i := range clientKey {
		clientKey[i] ^= sig[i]
	}
	return withoutProof + ",p=" + base64.StdEncoding.EncodeToString(clientKey), nil
}

// Verify checks the server's final message, its signature: the server knew the password too.
func (c *Client) Verify(serverFinal string) error {
	a := attrs(serverFinal)
	if e, ok := a['e']; ok {
		return &failure{ErrAuth, fmt.Sprintf("SCRAM: %.200s", e)}
	}
	if c.salted == nil {
		return &failure{ErrProtocol, "SCRAM: the server's final message before its first"}
	}
	got, err := base64.StdEncoding.DecodeString(a['v'])
	want := c.mac(c.mac(c.salted, "Server Key"), c.authMessage)
	if err != nil || !hmac.Equal(got, want) {
		return &failure{ErrAuth, "SCRAM: the server's signature does not match"}
	}
	return nil
}
