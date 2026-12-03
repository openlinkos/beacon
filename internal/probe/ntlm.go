package probe

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // G501: NTLMv2 (MS-NLMP) is built on HMAC-MD5; the probe speaks it, it does not choose it
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck,gosec // SA1019, G506: NTLM's NT hash is MD4 (MS-NLMP), as above
)

// NTLM for the http prober, of the fifth protocol: NTLMv2 as Microsoft's servers (IIS, Exchange,
// SharePoint and the like with Windows authentication) ask for it, by hand with the standard library and
// golang.org/x/crypto/md4. The probe sends NEGOTIATE, reads the server's CHALLENGE from its 401's
// WWW-Authenticate: NTLM, and answers with AUTHENTICATE, all on one kept-alive connection, since NTLM
// signs in the connection rather than a request. The password never crosses the network, is read from
// the secrets directory at each check, and is in no error, log or result.

// NTLM is NTLM authentication: Username, with the password in PasswordFile (a file in the probe's
// secrets directory), of Domain (DOMAIN\user in Username when Domain is empty is read as both), naming
// the probe's machine Workstation. Of the fifth protocol, and on its own: not with basic_auth,
// bearer_token_file or oauth2.
type NTLM struct {
	Username     string `yaml:"username"`
	PasswordFile string `yaml:"password_file,omitempty"`
	Domain       string `yaml:"domain,omitempty"`
	Workstation  string `yaml:"workstation,omitempty"`
}

func (n *NTLM) check(h *HTTPModule) error {
	switch {
	case n.Username == "" || strings.ContainsFunc(n.Username+n.Domain+n.Workstation, isControl):
		return errors.New("ntlm needs a username, and its username, domain and workstation each on one line")
	case len(n.Username) > 256 || len(n.Domain) > 256 || len(n.Workstation) > 256:
		return errors.New("ntlm: username, domain and workstation of at most 256 bytes each")
	case h.BasicAuth != nil || h.BearerTokenFile != "" || h.OAuth2 != nil:
		return errors.New("ntlm signs in on its own: not with basic_auth, bearer_token_file or oauth2")
	}
	return nil
}

// account is the user and domain to sign in as: DOMAIN\user in the username names both when the domain
// is not given.
func (n *NTLM) account() (user, domain string) {
	user, domain = n.Username, n.Domain
	if d, u, ok := strings.Cut(user, `\`); ok && domain == "" {
		user, domain = u, d
	}
	return user, domain
}

// The negotiate flags (MS-NLMP 2.2.2.5) the probe asks for: Unicode or OEM strings, the server's target
// information, NTLM with extended session security, and 128-bit and 56-bit keys. It asks for no signing,
// sealing or key exchange: HTTP needs none.
const (
	ntlmUnicode       uint32 = 0x00000001
	ntlmOEM           uint32 = 0x00000002
	ntlmRequestTarget uint32 = 0x00000004
	ntlmNTLM          uint32 = 0x00000200
	ntlmAlwaysSign    uint32 = 0x00008000
	ntlmExtended      uint32 = 0x00080000
	ntlmTargetInfo    uint32 = 0x00800000
	ntlm128           uint32 = 0x20000000
	ntlm56            uint32 = 0x80000000

	ntlmFlags = ntlmUnicode | ntlmOEM | ntlmRequestTarget | ntlmNTLM | ntlmAlwaysSign | ntlmExtended | ntlmTargetInfo | ntlm128 | ntlm56
)

const (
	// avEOL and avTimestamp are the AV pairs (MS-NLMP 2.2.2.1) the probe reads in the target information.
	avEOL       = 0
	avTimestamp = 7
	// maxTargetInfo bounds the target information a challenge may carry (a server's is well under 1 KB).
	maxTargetInfo = 16 << 10
	// maxChallengeBody is how much of a challenge's body is read so that its connection can carry the
	// answer; a longer body closes the connection, and the server then refuses the answer.
	maxChallengeBody = 64 << 10
	// filetimeEpoch is 1970-01-01 in FILETIME: 100-nanosecond ticks since 1601-01-01.
	filetimeEpoch = 116444736000000000
)

var ntlmSignature = []byte("NTLMSSP\x00")

// ntlmNegotiate is the NEGOTIATE message (MS-NLMP 2.2.1.1), without a domain or workstation.
func ntlmNegotiate() []byte {
	b := make([]byte, 32)
	copy(b, ntlmSignature)
	binary.LittleEndian.PutUint32(b[8:], 1)
	binary.LittleEndian.PutUint32(b[12:], ntlmFlags)
	binary.LittleEndian.PutUint32(b[20:], 32) // the empty domain and workstation are at the end
	binary.LittleEndian.PutUint32(b[28:], 32)
	return b
}

// ntlmChallenge is what the probe reads of a CHALLENGE message (MS-NLMP 2.2.1.2).
type ntlmChallenge struct {
	flags      uint32
	server     [8]byte
	targetInfo []byte
}

func parseNTLMChallenge(b []byte) (ntlmChallenge, error) {
	var c ntlmChallenge
	if len(b) < 32 || !bytes.Equal(b[:8], ntlmSignature) || binary.LittleEndian.Uint32(b[8:]) != 2 {
		return c, errors.New("not an NTLM challenge message")
	}
	c.flags = binary.LittleEndian.Uint32(b[20:])
	copy(c.server[:], b[24:32])
	if len(b) >= 48 {
		n, off := int(binary.LittleEndian.Uint16(b[40:])), int(binary.LittleEndian.Uint32(b[44:]))
		switch {
		case n == 0:
		case off < 0 || off > len(b) || n > len(b)-off:
			return c, errors.New("its target information lies outside the message")
		case n > maxTargetInfo:
			return c, errors.New("its target information is too long")
		default:
			c.targetInfo = b[off : off+n]
		}
	}
	if _, _, err := avPairs(c.targetInfo); err != nil {
		return c, err
	}
	return c, nil
}

// avPairs reads the target information's AV pairs: its timestamp, if it has one, and whether it is
// well formed (pairs that end with MsvAvEOL).
func avPairs(ti []byte) (ts uint64, found bool, err error) {
	for len(ti) > 0 {
		if len(ti) < 4 {
			return 0, false, errors.New("its target information is cut short")
		}
		id, n := binary.LittleEndian.Uint16(ti), int(binary.LittleEndian.Uint16(ti[2:]))
		if len(ti) < 4+n {
			return 0, false, errors.New("its target information is cut short")
		}
		switch {
		case id == avEOL:
			return ts, found, nil
		case id == avTimestamp && n == 8:
			ts, found = binary.LittleEndian.Uint64(ti[4:]), true
		}
		ti = ti[4+n:]
	}
	return ts, found, nil
}

// ntowfv2 is NTOWFv2 (MS-NLMP 3.3.2), the key of NTLMv2 and LMv2: HMAC-MD5, keyed with the NT hash (MD4
// of the password in UTF-16LE), of the user in capitals and the domain as given.
func ntowfv2(user, password, domain string) []byte {
	nt := md4.New() //nolint:gosec // G406: the NT hash, as MS-NLMP defines it
	_, _ = nt.Write(utf16le(password))
	return hmacMD5(nt.Sum(nil), utf16le(strings.ToUpper(user)+domain))
}

// ntlmv2Response is the NTLMv2 response (MS-NLMP 3.3.2): NTProofStr, the HMAC-MD5 of the server's
// challenge and the client's blob, followed by the blob, which holds the time, the client's challenge
// and the server's target information.
func ntlmv2Response(key []byte, server [8]byte, ts uint64, client [8]byte, targetInfo []byte) []byte {
	blob := make([]byte, 28, 28+len(targetInfo)+4)
	blob[0], blob[1] = 1, 1 // Responserversion, HiResponserversion
	binary.LittleEndian.PutUint64(blob[8:], ts)
	copy(blob[16:], client[:])
	blob = append(blob, targetInfo...)
	blob = append(blob, 0, 0, 0, 0)
	return append(hmacMD5(key, server[:], blob), blob...)
}

// lmv2Response is the LMv2 response (MS-NLMP 3.3.2): the HMAC-MD5 of both challenges, and the client's.
func lmv2Response(key []byte, server, client [8]byte) []byte {
	return append(hmacMD5(key, server[:], client[:]), client[:]...)
}

// ntlmAuthenticate is the AUTHENTICATE message (MS-NLMP 2.2.1.3) that answers c with NTLMv2, without a
// version or MIC. With the server's timestamp in its target information, that is the time the blob
// carries, and the LMv2 response is left empty (zeros), as MS-NLMP 3.1.5.1.2 asks.
func ntlmAuthenticate(c ntlmChallenge, user, password, domain, workstation string, now time.Time, client [8]byte) []byte {
	key := ntowfv2(user, password, domain)
	ts, serverTime, _ := avPairs(c.targetInfo)
	lm := make([]byte, 24)
	if !serverTime {
		ts = uint64(now.UnixNano()/100) + filetimeEpoch
		lm = lmv2Response(key, c.server, client)
	}
	nt := ntlmv2Response(key, c.server, ts, client, c.targetInfo)
	flags := c.flags & ntlmFlags
	encode := utf16le
	if flags&ntlmUnicode != 0 {
		flags &^= ntlmOEM
	} else {
		encode = func(s string) []byte { return []byte(s) }
	}
	fields := [][]byte{lm, nt, encode(domain), encode(user), encode(workstation), nil}
	b := make([]byte, 64)
	copy(b, ntlmSignature)
	binary.LittleEndian.PutUint32(b[8:], 3)
	off := len(b)
	for i, f := range fields {
		at := 12 + 8*i
		binary.LittleEndian.PutUint16(b[at:], uint16(len(f)))
		binary.LittleEndian.PutUint16(b[at+2:], uint16(len(f)))
		binary.LittleEndian.PutUint32(b[at+4:], uint32(off))
		off += len(f)
	}
	binary.LittleEndian.PutUint32(b[60:], flags)
	for _, f := range fields {
		b = append(b, f...)
	}
	return b
}

func hmacMD5(key []byte, parts ...[]byte) []byte {
	mac := hmac.New(md5.New, key)
	for _, p := range parts {
		_, _ = mac.Write(p)
	}
	return mac.Sum(nil)
}

func utf16le(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, r := range u {
		binary.LittleEndian.PutUint16(b[2*i:], r)
	}
	return b
}

// authScheme is an authentication scheme's name, as a WWW-Authenticate header begins a challenge with.
var authScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*$`)

// ntlmOffer reads a 401's WWW-Authenticate headers: the NTLM challenge's token, whether NTLM is offered
// at all, and the schemes offered, for the error when it is not.
func ntlmOffer(h http.Header) (token string, offered bool, schemes []string) {
	for _, v := range h.Values("WWW-Authenticate") {
		for _, part := range strings.Split(v, ",") {
			scheme, rest, _ := strings.Cut(strings.TrimSpace(part), " ")
			if !authScheme.MatchString(scheme) || strings.HasPrefix(strings.TrimSpace(rest), "=") {
				continue // a parameter of the challenge before, not a scheme
			}
			if strings.EqualFold(scheme, "NTLM") {
				offered = true
				if rest = strings.TrimSpace(rest); rest != "" {
					token = rest
				}
			}
			if len(schemes) < 5 && !slices.Contains(schemes, scheme) {
				schemes = append(schemes, scheme)
			}
		}
	}
	return token, offered, schemes
}

// ntlmTransport signs every request to the target's own host in with NTLM, the whole handshake inside
// one round trip: the client above it follows redirects only between handshakes, and a redirect to
// another host is followed without signing in, as a client drops a password there. Its base keeps the
// connection alive between the challenge and the answer, and speaks HTTP/1.1 only: NTLM cannot sign in
// an HTTP/2 connection.
type ntlmTransport struct {
	base                                *http.Transport
	host                                string // the target's host and port
	user, password, domain, workstation string

	// refusal says why the last answer is a 401 of NTLM's: the server offers no NTLM, or refused the
	// credentials; empty for any other answer, or one from another host.
	refusal string
}

func (p *Prober) ntlm(tr *http.Transport, host string, n *NTLM) (*ntlmTransport, error) {
	password, err := p.secret("http.ntlm.password_file", n.PasswordFile)
	if err != nil {
		return nil, err
	}
	tr.DisableKeepAlives, tr.ForceAttemptHTTP2, tr.MaxIdleConnsPerHost = false, false, 1
	tr.Protocols = new(http.Protocols)
	tr.Protocols.SetHTTP1(true)
	user, domain := n.account()
	return &ntlmTransport{base: tr, host: host, user: user, password: password, domain: domain, workstation: n.Workstation}, nil
}

func (t *ntlmTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.refusal = ""
	if !strings.EqualFold(req.URL.Host, t.host) {
		return t.base.RoundTrip(req)
	}
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
	}
	var conns [2]net.Conn
	resp, err := t.leg(req, ntlmNegotiate(), &conns[0])
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err // the server asks for no sign-in here
	}
	token, offered, schemes := ntlmOffer(resp.Header)
	switch {
	case token == "" && offered:
		t.refusal = "the server refused the NTLM negotiation: its 401 carries no challenge"
		return resp, nil
	case !offered && len(schemes) > 0:
		t.refusal = "the server does not offer NTLM authentication; it offers " + strings.Join(schemes, ", ")
		return resp, nil
	case !offered:
		t.refusal = "the server does not offer NTLM authentication: its 401 has no WWW-Authenticate: NTLM"
		return resp, nil
	}
	// the body read to its end, so that the connection is free for the answer
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxChallengeBody))
	_ = resp.Body.Close()
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return nil, &stepError{ReasonProtocol, errors.New("the server's NTLM challenge is not base64")}
	}
	c, err := parseNTLMChallenge(raw)
	if err != nil {
		return nil, &stepError{ReasonProtocol, fmt.Errorf("the server's NTLM challenge: %w", err)}
	}
	var client [8]byte
	_, _ = rand.Read(client[:])
	resp, err = t.leg(req, ntlmAuthenticate(c, t.user, t.password, t.domain, t.workstation, time.Now(), client), &conns[1])
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		t.refusal = "the server refused the NTLM credentials"
		if conns[0] != conns[1] {
			t.refusal += " (it closed the connection between its challenge and the answer, which NTLM needs kept open)"
		}
	}
	return resp, err
}

// leg sends req once more with an NTLM message, noting the connection it goes on.
func (t *ntlmTransport) leg(req *http.Request, msg []byte, conn *net.Conn) (*http.Response, error) {
	ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { *conn = i.Conn }})
	r := req.Clone(ctx)
	if req.GetBody != nil { // the prober's requests, and the client's redirects, can always send their body again
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		r.Body = body
	}
	r.Header.Set("Authorization", "NTLM "+base64.StdEncoding.EncodeToString(msg))
	return t.base.RoundTrip(r)
}
