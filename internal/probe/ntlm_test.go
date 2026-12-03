package probe

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/md4" //nolint:staticcheck // SA1019: the NT hash is MD4
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The NTLMv2 pieces against the example of MS-NLMP, section 4.2.4 (NTLMv2 authentication): user "User"
// of domain "Domain" with password "Password", server challenge 0123456789abcdef, client challenge
// aaaaaaaaaaaaaaaa, time 0, and target information naming domain "Domain" and server "Server".
func TestNTLMv2KnownAnswers(t *testing.T) {
	nt := md4.New()
	nt.Write(utf16le("Password"))
	if got := hex.EncodeToString(nt.Sum(nil)); got != "a4f49c406510bdcab6824ee7c30fd852" { // 4.2.2.1.2, NTOWFv1
		t.Errorf("NT hash: %s", got)
	}
	key := ntowfv2("User", "Password", "Domain")
	if got := hex.EncodeToString(key); got != "0c868a403bfd7a93a3001ef22ef02e3f" { // 4.2.4.1.1
		t.Errorf("NTOWFv2: %s", got)
	}
	var server, client [8]byte
	copy(server[:], unhex(t, "0123456789abcdef"))
	copy(client[:], unhex(t, "aaaaaaaaaaaaaaaa"))
	ti := unhex(t, "02000c00 44006f006d00610069006e00 01000c00 530065007200760065007200 00000000")
	if got := hex.EncodeToString(lmv2Response(key, server, client)); got != "86c35097ac9cec102554764a57cccc19aaaaaaaaaaaaaaaa" { // 4.2.4.2.1
		t.Errorf("LMv2 response: %s", got)
	}
	resp := ntlmv2Response(key, server, 0, client, ti)
	if got := hex.EncodeToString(resp[:16]); got != "68cd0ab851e51c96aabc927bebef6a1c" { // 4.2.4.2.2, NTProofStr
		t.Errorf("NTProofStr: %s", got)
	}
	// 4.2.4.1.3: the blob ("temp") the proof covers
	blob := unhex(t, "0101 0000 00000000 0000000000000000 aaaaaaaaaaaaaaaa 00000000"+
		"02000c00 44006f006d00610069006e00 01000c00 530065007200760065007200 00000000 00000000")
	if !bytes.Equal(resp[16:], blob) {
		t.Errorf("blob: %x", resp[16:])
	}
	if got := hex.EncodeToString(hmacMD5(key, resp[:16])); got != "8de40ccadbc14a82f15cb0ad0de95ca3" { // 4.2.4.1.2, session base key
		t.Errorf("session base key: %s", got)
	}
}

// ntlmServer is the server side of NTLMv2, as Windows authentication in IIS does it: a challenge per
// connection, kept for the answer on that connection alone, and the answer checked by computing the
// expected NTProofStr from the password it knows.
type ntlmServer struct {
	srv      *httptest.Server
	password string
	// offer is the WWW-Authenticate a request without NTLM gets; closeAfterChallenge closes the
	// connection after the challenge; then sends where /away redirects to.
	offer               string
	closeAfterChallenge bool
	away                string

	mu   sync.Mutex
	seen []string // what each request was: negotiate, answer, answer-ok, answer-refused
	who  string   // domain\user@workstation of the last good answer
	body string   // the body the last good answer carried
	conn []string // the remote address of each NTLM message
}

type ntlmConnKey struct{}

// ntlmConn is what a connection remembers between the challenge and the answer.
type ntlmConn struct {
	server     []byte
	targetInfo []byte
	timestamp  []byte
}

func newNTLMServer(t *testing.T, tls bool, password string) *ntlmServer {
	t.Helper()
	s := &ntlmServer{password: password, offer: "NTLM"}
	s.srv = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, ntlmConnKey{}, &ntlmConn{})
	}
	if tls {
		s.srv.EnableHTTP2 = true
		s.srv.StartTLS()
	} else {
		s.srv.Start()
	}
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ntlmServer) note(what, addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, what)
	s.conn = append(s.conn, addr)
}

func (s *ntlmServer) saw() ([]string, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...), append([]string(nil), s.conn...)
}

// set changes the server between checks.
func (s *ntlmServer) set(f func(s *ntlmServer)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

func (s *ntlmServer) last() (who, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.who, s.body
}

func avPair(id uint16, v []byte) []byte {
	b := binary.LittleEndian.AppendUint16(nil, id)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(v)))
	return append(b, v...)
}

// field reads an AUTHENTICATE message's field whose length and offset are at at.
func field(msg []byte, at int) []byte {
	n, off := int(binary.LittleEndian.Uint16(msg[at:])), int(binary.LittleEndian.Uint32(msg[at+4:]))
	if off+n > len(msg) {
		return nil
	}
	return msg[off : off+n]
}

func fromUTF16(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func (s *ntlmServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor != 1 {
		http.Error(w, "NTLM needs HTTP/1.1", http.StatusHTTPVersionNotSupported)
		return
	}
	c := r.Context().Value(ntlmConnKey{}).(*ntlmConn)
	s.mu.Lock()
	offer, closeAfterChallenge, away := s.offer, s.closeAfterChallenge, s.away
	s.mu.Unlock()
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	msg, err := base64.StdEncoding.DecodeString(token)
	if !strings.Contains(offer, "NTLM") || scheme != "NTLM" || err != nil || len(msg) < 12 || !bytes.Equal(msg[:8], []byte("NTLMSSP\x00")) {
		w.Header().Set("WWW-Authenticate", offer)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	refuse := func() {
		s.note("answer-refused", r.RemoteAddr)
		w.Header().Set("WWW-Authenticate", "NTLM")
		w.WriteHeader(http.StatusUnauthorized)
	}
	switch binary.LittleEndian.Uint32(msg[8:]) {
	case 1:
		s.note("negotiate", r.RemoteAddr)
		if binary.LittleEndian.Uint32(msg[12:])&ntlmNTLM == 0 {
			refuse()
			return
		}
		c.server = make([]byte, 8)
		_, _ = rand.Read(c.server)
		c.timestamp = binary.LittleEndian.AppendUint64(nil, uint64(time.Now().UnixNano()/100)+filetimeEpoch)
		c.targetInfo = bytes.Join([][]byte{avPair(2, utf16le("TESTDOM")), avPair(1, utf16le("WEB01")), avPair(7, c.timestamp), avPair(0, nil)}, nil)
		name := utf16le("TESTDOM")
		ch := make([]byte, 48)
		copy(ch, "NTLMSSP\x00")
		binary.LittleEndian.PutUint32(ch[8:], 2)
		binary.LittleEndian.PutUint16(ch[12:], uint16(len(name)))
		binary.LittleEndian.PutUint16(ch[14:], uint16(len(name)))
		binary.LittleEndian.PutUint32(ch[16:], 48)
		binary.LittleEndian.PutUint32(ch[20:], ntlmUnicode|ntlmNTLM|ntlmRequestTarget|ntlmTargetInfo|ntlmExtended|ntlm128|ntlm56)
		copy(ch[24:], c.server)
		binary.LittleEndian.PutUint16(ch[40:], uint16(len(c.targetInfo)))
		binary.LittleEndian.PutUint16(ch[42:], uint16(len(c.targetInfo)))
		binary.LittleEndian.PutUint32(ch[44:], uint32(48+len(name)))
		ch = append(append(ch, name...), c.targetInfo...)
		w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString(ch))
		if closeAfterChallenge {
			w.Header().Set("Connection", "close")
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, strings.Repeat("Sign in, please. ", 100)) // a body the client must read past
	case 3:
		if c.server == nil || len(msg) < 64 {
			refuse() // no challenge on this connection
			return
		}
		lm, nt := field(msg, 12), field(msg, 20)
		domain, user, ws := fromUTF16(field(msg, 28)), fromUTF16(field(msg, 36)), fromUTF16(field(msg, 44))
		if len(nt) < 16+28 || !bytes.Equal(lm, make([]byte, 24)) || !bytes.Equal(nt[16+8:16+16], c.timestamp) ||
			!bytes.Contains(nt[16:], c.targetInfo) {
			refuse()
			return
		}
		mac := hmac.New(md5.New, ntowfv2(user, s.password, domain))
		mac.Write(c.server)
		mac.Write(nt[16:])
		if !hmac.Equal(mac.Sum(nil), nt[:16]) {
			refuse()
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.note("answer-ok", r.RemoteAddr)
		s.mu.Lock()
		s.who, s.body = domain+`\`+user+"@"+ws, string(body)
		s.mu.Unlock()
		switch r.URL.Path {
		case "/old":
			http.Redirect(w, r, "/new", http.StatusFound)
		case "/away":
			http.Redirect(w, r, away, http.StatusFound)
		default:
			_, _ = io.WriteString(w, "welcome")
		}
	default:
		refuse()
	}
}

// An HTTP monitor signs in with NTLMv2: NEGOTIATE, the server's CHALLENGE and AUTHENTICATE on one
// connection, the password from the secrets directory and in no result; a wrong password and a server
// that offers no NTLM are auth, each with a detail that says which.
func TestHTTPNTLM(t *testing.T) {
	const password = "S3cret-Pässwort"
	dir := t.TempDir()
	writeSecret(t, dir, "ntlm-password", password+"\n")
	writeSecret(t, dir, "wrong-password", "not-it")
	s := newNTLMServer(t, false, password)
	p := &Prober{SecretsDir: dir}
	ntlm := func(user, domain, file string) *Module {
		return httpModule(HTTPModule{Method: http.MethodPost, Body: `{"ping":1}`, NTLM: &NTLM{Username: user, PasswordFile: file, Domain: domain, Workstation: "PROBE-FRA"}})
	}
	noSecret := func(r Result) {
		t.Helper()
		if strings.Contains(r.Detail, password) || strings.Contains(r.Detail, "not-it") {
			t.Errorf("the password is in the result: %s", r.Detail)
		}
	}

	m := ntlm("probe", "TESTDOM", "ntlm-password")
	if m.Protocol() != 5 {
		t.Errorf("an NTLM module is of protocol 5: %d", m.Protocol())
	}
	r := p.runT(m, s.srv.URL+"/health")
	wantReason(t, "the right password", r, "")
	seen, conns := s.saw()
	if strings.Join(seen, " ") != "negotiate answer-ok" || conns[0] != conns[1] {
		t.Errorf("one handshake on one connection: %v %v", seen, conns)
	}
	if who, body := s.last(); who != `TESTDOM\probe@PROBE-FRA` || body != `{"ping":1}` {
		t.Errorf("the server saw %q with %q", who, body)
	}

	// DOMAIN\user names both; a redirect on the same host signs in again
	s.set(func(s *ntlmServer) { s.seen, s.conn, s.who = nil, nil, "" })
	wantReason(t, `DOMAIN\user`, p.runT(ntlm(`TESTDOM\probe`, "", "ntlm-password"), s.srv.URL+"/old"), "")
	if seen, _ := s.saw(); strings.Join(seen, " ") != "negotiate answer-ok negotiate answer-ok" {
		t.Errorf("a redirect on the same host: %v", seen)
	}
	if who, _ := s.last(); who != `TESTDOM\probe@PROBE-FRA` {
		t.Errorf("DOMAIN\\user: the server saw %q", who)
	}

	// the wrong password: refused, and said so
	r = p.runT(ntlm("probe", "TESTDOM", "wrong-password"), s.srv.URL)
	wantReason(t, "the wrong password", r, ReasonAuth)
	if !strings.Contains(r.Detail, "refused the NTLM credentials") || strings.Contains(r.Detail, "closed the connection") {
		t.Errorf("the wrong password: %s", r.Detail)
	}
	noSecret(r)

	// a server that closes the connection after its challenge cannot be answered, and the detail says why
	s.set(func(s *ntlmServer) { s.closeAfterChallenge = true })
	r = p.runT(m, s.srv.URL)
	wantReason(t, "a connection closed mid-handshake", r, ReasonAuth)
	if !strings.Contains(r.Detail, "closed the connection") {
		t.Errorf("a connection closed mid-handshake: %s", r.Detail)
	}
	s.set(func(s *ntlmServer) { s.closeAfterChallenge = false })

	// a server that offers no NTLM
	s.set(func(s *ntlmServer) { s.offer = `Basic realm="intranet, staff", charset="UTF-8"` })
	r = p.runT(m, s.srv.URL)
	wantReason(t, "no NTLM offered", r, ReasonAuth)
	if r.Detail != "the server does not offer NTLM authentication; it offers Basic" {
		t.Errorf("no NTLM offered: %s", r.Detail)
	}
	s.set(func(s *ntlmServer) { s.offer = "NTLM" })
	basic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(basic.Close)
	if r := p.runT(m, basic.URL); r.Reason != ReasonAuth || !strings.Contains(r.Detail, "no WWW-Authenticate: NTLM") {
		t.Errorf("a 401 without a challenge: %+v", r)
	}

	// a page that asks for no sign-in is judged as it is
	open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "public") }))
	t.Cleanup(open.Close)
	wantReason(t, "a public page", p.runT(m, open.URL), "")

	// a challenge that is not one is a protocol error
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", "NTLM "+base64.StdEncoding.EncodeToString([]byte("NTLMSSP\x00\x02\x00\x00\x00short")))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(bad.Close)
	wantReason(t, "a malformed challenge", p.runT(m, bad.URL), ReasonProtocol)

	// a redirect to another host is followed without signing in there
	other := newNTLMServer(t, false, password)
	s.set(func(s *ntlmServer) { s.away = other.srv.URL + "/elsewhere" })
	r = p.runT(m, s.srv.URL+"/away")
	wantReason(t, "a redirect to another host", r, ReasonHTTPStatus)
	if seen, _ := other.saw(); len(seen) != 0 {
		t.Errorf("the other host was answered: %v", seen)
	}

	// over TLS to a server that speaks HTTP/2, the probe signs in on HTTP/1.1
	tlsSrv := newNTLMServer(t, true, password)
	pool := x509.NewCertPool()
	pool.AddCert(tlsSrv.srv.Certificate())
	tp := &Prober{SecretsDir: dir, RootCAs: pool}
	wantReason(t, "over TLS", tp.runT(m, tlsSrv.srv.URL), "")
	if seen, conns := tlsSrv.saw(); strings.Join(seen, " ") != "negotiate answer-ok" || conns[0] != conns[1] {
		t.Errorf("over TLS: %v %v", seen, conns)
	}

	// a missing password file is the module's fault
	wantReason(t, "a missing file", p.runT(ntlm("probe", "TESTDOM", "no-such-file"), s.srv.URL), ReasonConfig)
}

// NTLM's settings are checked: a username, one line each, and no other way to sign in beside it; its
// password file is a name in the secrets directory.
func TestNTLMChecks(t *testing.T) {
	for _, c := range []struct {
		h    HTTPModule
		want string
	}{
		{HTTPModule{NTLM: &NTLM{Domain: "TESTDOM"}}, "ntlm needs a username"},
		{HTTPModule{NTLM: &NTLM{Username: "probe", Workstation: "A\nB"}}, "on one line"},
		{HTTPModule{NTLM: &NTLM{Username: "probe"}, BasicAuth: &BasicAuth{Username: "u"}}, "on its own"},
		{HTTPModule{NTLM: &NTLM{Username: "probe"}, BearerTokenFile: "token"}, "on its own"},
		{HTTPModule{NTLM: &NTLM{Username: "probe"}, OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token"}}, "on its own"},
	} {
		m := &Module{Prober: "http", HTTP: c.h}
		if err := m.check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c.h.NTLM, err)
		}
	}
	ms, err := ParseModules([]byte("modules:\n  iis:\n    prober: http\n    http:\n      ntlm: {username: probe, password_file: /etc/shadow, domain: TESTDOM, workstation: PROBE}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ms.Modules["iis"].Protocol() != 5 {
		t.Error("the file's module is of protocol 5")
	}
	if err := CheckSecretFiles(ms); err == nil || !strings.Contains(err.Error(), "http.ntlm.password_file") {
		t.Errorf("the password file is checked: %v", err)
	}
}

// The schemes of a 401: NTLM's token found among others, parameters with commas not taken for schemes.
func TestNTLMOffer(t *testing.T) {
	h := http.Header{}
	h.Add("WWW-Authenticate", `Negotiate, NTLM`)
	h.Add("WWW-Authenticate", `Basic realm="a, b", charset="UTF-8"`)
	if token, offered, schemes := ntlmOffer(h); token != "" || !offered || strings.Join(schemes, " ") != "Negotiate NTLM Basic" {
		t.Errorf("%q %v %v", token, offered, schemes)
	}
	h = http.Header{"Www-Authenticate": {"Negotiate", "NTLM TlRMTVNTUAACAAAA"}}
	if token, offered, _ := ntlmOffer(h); token != "TlRMTVNTUAACAAAA" || !offered {
		t.Errorf("%q %v", token, offered)
	}
}
