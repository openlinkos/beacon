package probe

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: RADIUS (RFC 2865) is built on MD5; the probe speaks it, it does not choose it
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf8"
)

// ---- radius

// RADIUS (RFC 2865): one Access-Request over UDP for Username, with the password hidden as the RFC
// says (PAP: padded to 16 bytes and XORed with MD5 of the shared secret and the Request
// Authenticator, chained), a NAS-Identifier (NASIdentifier, or beacon-probe), Called-Station-Id and
// Calling-Station-Id when set, and a
// Message-Authenticator (RFC 3579, HMAC-MD5 with the secret) first among the attributes, as servers
// hardened against Blast-RADIUS want. The answer must carry the request's identifier and a Response
// Authenticator made with the same secret (and its Message-Authenticator, when it has one, must
// check). Access-Accept is up. Failures: dns as for any name; connect when the port is closed (an ICMP
// port unreachable); timeout when nothing answers, which is also how a server that does not know the
// probe as a client, or drops a request whose Message-Authenticator does not check (a wrong shared
// secret), shows; auth for Access-Reject and for an answer whose authenticator does not check (the
// shared secret differs); banner for Access-Challenge (the server asks for more than a password);
// protocol for an answer of another kind. The password and the secret never reach a log.

// RADIUS codes and attributes the probe uses.
const (
	radiusAccessRequest   = 1
	radiusAccessAccept    = 2
	radiusAccessReject    = 3
	radiusAccessChallenge = 11

	radiusUserName       = 1
	radiusUserPassword   = 2
	radiusReplyMessage   = 18
	radiusCalledStation  = 30
	radiusCallingStation = 31
	radiusNASIdentifier  = 32
	radiusMessageAuth    = 80
	radiusMaxPassword    = 128
	radiusMaxPacket      = 4096
	radiusHeader         = 20
	radiusDefaultNASName = "beacon-probe"
)

func (r *RADIUSModule) check() error {
	for _, f := range []struct{ field, value string }{{"username", r.Username}, {"nas_identifier", r.NASIdentifier},
		{"called_station_id", r.CalledStationID}, {"calling_station_id", r.CallingStationID}} {
		if len(f.value) > 253 || !utf8.ValidString(f.value) || strings.ContainsFunc(f.value, isControl) {
			return fmt.Errorf("radius.%s: at most 253 bytes on one line", f.field)
		}
	}
	return nil
}

func (p *Prober) radius(ctx context.Context, m RADIUSModule, target string) Result {
	secret, err := p.secret("radius.secret_file", m.SecretFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	password, err := p.secret("radius.password_file", m.PasswordFile)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	switch {
	case secret == "":
		return fail(ReasonConfig, configError("radius.secret_file: the shared secret is empty"))
	case len(password) > radiusMaxPassword:
		return fail(ReasonConfig, configError("radius.password_file: a password of at most %d bytes", radiusMaxPassword))
	}
	req, auth, err := radiusRequest(m, password, secret)
	if err != nil {
		return fail(ReasonConfig, err)
	}
	conn, err := p.dialUDP(ctx, m.IPConfig, withPort(target, "1812"))
	if err != nil {
		return failed(ctx, Result{}, err)
	}
	defer func() { _ = conn.Close() }()
	answer, err := exchangeUDP(ctx, conn, req, func(b []byte) bool {
		return len(b) >= radiusHeader && b[1] == req[1]
	})
	if err != nil {
		return failed(ctx, Result{}, err)
	}
	if err := radiusAnswer(answer, auth, secret); err != nil {
		return failed(ctx, Result{}, err)
	}
	return Result{Success: true}
}

// radiusRequest is an Access-Request with a random identifier and Request Authenticator, which it
// returns too.
func radiusRequest(m RADIUSModule, password, secret string) (pkt, auth []byte, err error) {
	var head [radiusHeader]byte
	if _, err := rand.Read(head[1:]); err != nil {
		return nil, nil, err
	}
	head[0] = radiusAccessRequest
	auth = bytes.Clone(head[4:radiusHeader])
	pkt = head[:]
	attr := func(typ byte, v []byte) {
		pkt = append(pkt, typ, byte(2+len(v)))
		pkt = append(pkt, v...)
	}
	nas := m.NASIdentifier
	if nas == "" {
		nas = radiusDefaultNASName
	}
	attr(radiusMessageAuth, make([]byte, md5.Size))
	attr(radiusUserName, []byte(m.Username))
	attr(radiusUserPassword, radiusHide([]byte(password), []byte(secret), auth))
	attr(radiusNASIdentifier, []byte(nas))
	if m.CalledStationID != "" {
		attr(radiusCalledStation, []byte(m.CalledStationID))
	}
	if m.CallingStationID != "" {
		attr(radiusCallingStation, []byte(m.CallingStationID))
	}
	binary.BigEndian.PutUint16(pkt[2:], uint16(len(pkt)))
	mac := hmac.New(md5.New, []byte(secret))
	mac.Write(pkt)
	copy(pkt[radiusHeader+2:], mac.Sum(nil))
	return pkt, auth, nil
}

// radiusHide hides a User-Password (RFC 2865, section 5.2): padded with zeros to a multiple of 16 (at
// least 16), each block XORed with MD5 of the secret and the block before it, the Request
// Authenticator before the first.
func radiusHide(password, secret, auth []byte) []byte {
	n := max(16, (len(password)+15)/16*16)
	out := make([]byte, n)
	copy(out, password)
	prev := auth
	for i := 0; i < n; i += 16 {
		h := md5.New() //nolint:gosec // G401: as RFC 2865 defines it
		h.Write(secret)
		h.Write(prev)
		sum := h.Sum(nil)
		for j := range 16 {
			out[i+j] ^= sum[j]
		}
		prev = out[i : i+16]
	}
	return out
}

// radiusAnswer checks an answer to the request whose Request Authenticator is auth: its length and
// attributes, its Response Authenticator and Message-Authenticator, and its code.
func radiusAnswer(b, auth []byte, secret string) error {
	n := int(binary.BigEndian.Uint16(b[2:]))
	if n < radiusHeader || n > len(b) || n > radiusMaxPacket {
		return protocolError("a RADIUS answer of %d bytes says it has %d", len(b), n)
	}
	b = b[:n]
	attrs := map[byte][]byte{}
	var msgAuthAt int
	for i := radiusHeader; i < n; {
		if i+2 > n || b[i+1] < 2 || i+int(b[i+1]) > n {
			return protocolError("a RADIUS answer with a malformed attribute")
		}
		typ, v := b[i], b[i+2:i+int(b[i+1])]
		if _, seen := attrs[typ]; !seen {
			attrs[typ] = v
			if typ == radiusMessageAuth {
				msgAuthAt = i + 2
			}
		}
		i += int(b[i+1])
	}
	h := md5.New() //nolint:gosec // G401: the Response Authenticator is MD5, as RFC 2865 defines it
	h.Write(b[:4])
	h.Write(auth)
	h.Write(b[radiusHeader:])
	h.Write([]byte(secret))
	if !hmac.Equal(h.Sum(nil), b[4:radiusHeader]) {
		return authError("the answer's Response Authenticator does not check: the server's shared secret differs")
	}
	if got, ok := attrs[radiusMessageAuth]; ok {
		c := bytes.Clone(b)
		copy(c[4:radiusHeader], auth)
		clear(c[msgAuthAt : msgAuthAt+md5.Size])
		mac := hmac.New(md5.New, []byte(secret))
		mac.Write(c)
		if len(got) != md5.Size || !hmac.Equal(mac.Sum(nil), got) {
			return authError("the answer's Message-Authenticator does not check: the server's shared secret differs")
		}
	}
	reply := ""
	if v, ok := attrs[radiusReplyMessage]; ok {
		reply = fmt.Sprintf(": %.120q", v)
	}
	switch b[0] {
	case radiusAccessAccept:
		return nil
	case radiusAccessReject:
		return authError("Access-Reject%s", reply)
	case radiusAccessChallenge:
		return answerError("Access-Challenge: the server asks for more than a password%s", reply)
	}
	return protocolError("a RADIUS answer of code %d, not an answer to an Access-Request", b[0])
}
