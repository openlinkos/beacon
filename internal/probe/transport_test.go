package probe

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// testProxy is an HTTP forward proxy: it tunnels CONNECT and forwards requests in absolute form, and
// notes what it was asked. With auth, it wants that Proxy-Authorization; with connectStatus, it answers
// CONNECT with that status instead of tunnelling.
type testProxy struct {
	srv           *httptest.Server
	auth          string
	connectStatus int

	mu   sync.Mutex
	seen []string
}

func newTestProxy(t *testing.T, tlsToo bool, auth string) *testProxy {
	t.Helper()
	tp := &testProxy{auth: auth}
	if tlsToo {
		tp.srv = httptest.NewTLSServer(http.HandlerFunc(tp.serve))
	} else {
		tp.srv = httptest.NewServer(http.HandlerFunc(tp.serve))
	}
	t.Cleanup(tp.srv.Close)
	return tp
}

func (tp *testProxy) saw() []string {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return append([]string(nil), tp.seen...)
}

func (tp *testProxy) serve(w http.ResponseWriter, r *http.Request) {
	tp.mu.Lock()
	tp.seen = append(tp.seen, r.Method+" "+r.RequestURI)
	tp.mu.Unlock()
	if tp.auth != "" && r.Header.Get("Proxy-Authorization") != tp.auth {
		w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		if tp.connectStatus != 0 {
			w.WriteHeader(tp.connectStatus)
			return
		}
		dst, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			_ = dst.Close()
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		relay(conn, buf, dst)
		return
	}
	out, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out.Header = r.Header.Clone()
	out.Header.Del("Proxy-Authorization")
	out.Header.Set("Via", "1.1 test-proxy")
	resp, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// relay copies between a client and the target until either closes.
func relay(client net.Conn, from io.Reader, dst net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(dst, from); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, dst); done <- struct{}{} }()
	<-done
	_ = client.Close()
	_ = dst.Close()
}

// socksProxy is a SOCKS 5 server (RFC 1928, with RFC 1929's user and password when user is set). It
// resolves names itself, mapping names to addresses through hosts, and notes the targets it was asked
// for.
func socksProxy(t *testing.T, user, pass string, hosts map[string]string) (addr string, seen func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var asked []string
	handle := func(c net.Conn) {
		defer func() { _ = c.Close() }()
		rd := bufio.NewReader(c)
		read := func(n int) []byte {
			b := make([]byte, n)
			if _, err := io.ReadFull(rd, b); err != nil {
				return nil
			}
			return b
		}
		hello := read(2)
		if hello == nil || hello[0] != 5 {
			return
		}
		methods := read(int(hello[1]))
		if user == "" {
			_, _ = c.Write([]byte{5, 0})
		} else {
			if !strings.ContainsRune(string(methods), 2) {
				_, _ = c.Write([]byte{5, 0xff})
				return
			}
			_, _ = c.Write([]byte{5, 2})
			v := read(2)
			if v == nil {
				return
			}
			u := read(int(v[1]))
			pl := read(1)
			if pl == nil {
				return
			}
			p := read(int(pl[0]))
			if string(u) != user || string(p) != pass {
				_, _ = c.Write([]byte{1, 1})
				return
			}
			_, _ = c.Write([]byte{1, 0})
		}
		req := read(4)
		if req == nil || req[1] != 1 {
			return
		}
		var host string
		switch req[3] {
		case 1:
			host = net.IP(read(4)).String()
		case 4:
			host = net.IP(read(16)).String()
		case 3:
			n := read(1)
			if n == nil {
				return
			}
			host = string(read(int(n[0])))
		}
		port := binary.BigEndian.Uint16(read(2))
		mu.Lock()
		asked = append(asked, host)
		mu.Unlock()
		if a, ok := hosts[host]; ok {
			host = a
		}
		dst, err := net.Dial("tcp", net.JoinHostPort(host, itoa(int(port))))
		if err != nil {
			_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0}) // connection refused
			return
		}
		_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		relay(c, rd, dst)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(c)
		}
	}()
	return ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), asked...)
	}
}

func itoa(n int) string { return big.NewInt(int64(n)).String() }

// closedAddr is an address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func httpModule(h HTTPModule) *Module {
	m := &Module{Prober: "http", Timeout: Duration(5 * time.Second), HTTP: h}
	if err := m.check(); err != nil {
		panic(err)
	}
	return m
}

func writeSecret(t *testing.T, dir, name, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestHTTPProxy: a monitor reaches its target through an HTTP, HTTPS or SOCKS 5 proxy, signing in to it
// with a password from the secrets directory; what goes wrong with the proxy is the reason proxy, and the
// password is in no result.
func TestHTTPProxy(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, dir, "proxy-password", "pr0xy-s3cret\n")
	writeSecret(t, dir, "wrong-password", "not-it")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via "+r.Header.Get("Via"))
	}))
	t.Cleanup(target.Close)
	tlsTarget, p := tlsEnv(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secure") })
	p.SecretsDir = dir

	// plain HTTP is forwarded, HTTPS tunnelled with CONNECT
	plain := newTestProxy(t, false, "")
	r := p.runT(httpModule(HTTPModule{ProxyURL: plain.srv.URL, FailIfBodyNotMatchesRegexp: []string{"test-proxy"}}), target.URL+"/a")
	if !r.Success {
		t.Fatalf("through an HTTP proxy: %+v", r)
	}
	r = p.runT(httpModule(HTTPModule{ProxyURL: plain.srv.URL}), tlsTarget.URL+"/b")
	if !r.Success {
		t.Fatalf("HTTPS through an HTTP proxy: %+v", r)
	}
	if seen := plain.saw(); len(seen) != 2 || seen[0] != "GET "+target.URL+"/a" || seen[1] != "CONNECT "+tlsTarget.Listener.Addr().String() {
		t.Fatalf("the proxy saw %v", seen)
	}

	// a proxy that wants a password; the password is a file, and never in a result
	authed := newTestProxy(t, false, "Basic "+base64.StdEncoding.EncodeToString([]byte("probe:pr0xy-s3cret")))
	auth := func(file string) *BasicAuth { return &BasicAuth{Username: "probe", PasswordFile: file} }
	for _, to := range []string{target.URL, tlsTarget.URL} {
		if r := p.runT(httpModule(HTTPModule{ProxyURL: authed.srv.URL, ProxyAuth: auth("proxy-password")}), to); !r.Success {
			t.Errorf("signed in to the proxy, %s: %+v", to, r)
		}
		r := p.runT(httpModule(HTTPModule{ProxyURL: authed.srv.URL, ProxyAuth: auth("wrong-password")}), to)
		if r.Success || r.Reason != ReasonProxy || strings.Contains(r.Detail, "not-it") || !strings.Contains(r.Detail, "407") {
			t.Errorf("a wrong proxy password, %s: %+v", to, r)
		}
		if r := p.runT(httpModule(HTTPModule{ProxyURL: authed.srv.URL}), to); r.Success || r.Reason != ReasonProxy {
			t.Errorf("no proxy password, %s: %+v", to, r)
		}
	}
	if r := p.runT(httpModule(HTTPModule{ProxyURL: authed.srv.URL, ProxyAuth: auth("missing")}), target.URL); r.Reason != ReasonConfig {
		t.Errorf("a proxy password file that is not there: %+v", r)
	}

	// a proxy that is not there, or cannot reach the target
	if r := p.runT(httpModule(HTTPModule{ProxyURL: "http://" + closedAddr(t)}), tlsTarget.URL); r.Reason != ReasonProxy {
		t.Errorf("no proxy listening: %+v", r)
	}
	plain.connectStatus = http.StatusBadGateway
	if r := p.runT(httpModule(HTTPModule{ProxyURL: plain.srv.URL}), tlsTarget.URL); r.Reason != ReasonConnect || !strings.Contains(r.Detail, "502") {
		t.Errorf("the proxy cannot reach the target: %+v", r)
	}
	plain.connectStatus = http.StatusForbidden
	if r := p.runT(httpModule(HTTPModule{ProxyURL: plain.srv.URL}), tlsTarget.URL); r.Reason != ReasonProxy || !strings.Contains(r.Detail, "403") {
		t.Errorf("the proxy refuses the tunnel: %+v", r)
	}

	// an HTTPS proxy is checked against the probe's roots, never with the target's TLS settings
	secure := newTestProxy(t, true, "")
	m := httpModule(HTTPModule{ProxyURL: secure.srv.URL, TLSConfig: &TLSConfig{ServerName: "example.com"}})
	if r := p.runT(m, tlsTarget.URL); !r.Success || len(secure.saw()) != 1 {
		t.Errorf("through an HTTPS proxy, the target's server name the target's alone: %+v %v", r, secure.saw())
	}
	if r := (&Prober{}).runT(httpModule(HTTPModule{ProxyURL: secure.srv.URL}), target.URL); r.Reason != ReasonProxy {
		t.Errorf("an HTTPS proxy whose certificate the probe does not trust: %+v", r)
	}

	// SOCKS 5: the proxy resolves the target's name, with socks5 as with socks5h
	socks, asked := socksProxy(t, "probe", "pr0xy-s3cret", map[string]string{"shop.example.test": "127.0.0.1"})
	_, port, _ := net.SplitHostPort(target.Listener.Addr().String())
	for _, scheme := range []string{"socks5", "socks5h"} {
		m := httpModule(HTTPModule{ProxyURL: scheme + "://" + socks, ProxyAuth: auth("proxy-password")})
		if r := p.runT(m, "http://shop.example.test:"+port+"/"); !r.Success {
			t.Errorf("%s: %+v", scheme, r)
		}
	}
	if r := p.runT(httpModule(HTTPModule{ProxyURL: "socks5://" + socks, ProxyAuth: auth("proxy-password")}), tlsTarget.URL); !r.Success {
		t.Errorf("HTTPS over SOCKS 5: %+v", r)
	}
	if got := asked(); len(got) != 3 || got[0] != "shop.example.test" || got[2] != "127.0.0.1" {
		t.Errorf("the SOCKS proxy was asked for %v", got)
	}
	r = p.runT(httpModule(HTTPModule{ProxyURL: "socks5://" + socks, ProxyAuth: auth("wrong-password")}), target.URL)
	if r.Reason != ReasonProxy || strings.Contains(r.Detail, "not-it") {
		t.Errorf("a wrong SOCKS password: %+v", r)
	}
	r = p.runT(httpModule(HTTPModule{ProxyURL: "socks5://" + socks, ProxyAuth: auth("proxy-password")}), "http://"+closedAddr(t))
	if r.Reason != ReasonConnect {
		t.Errorf("a SOCKS proxy whose target refuses the connection: %+v", r)
	}
}

// testCA makes a certificate authority, and certificates it signs.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return &testCA{cert: cert, key: key, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}
}

// issue signs a certificate for a server (with names) or a client; it gives the pair and its PEM.
func (ca *testCA) issue(t *testing.T, serial int64, client bool, names ...string) (tls.Certificate, string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	usage := x509.ExtKeyUsageServerAuth
	if client {
		usage = x509.ExtKeyUsageClientAuth
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "probe"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{usage},
		KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	return pair, certPEM, keyPEM
}

// TestHTTPClientCertificate: a server that wants a client certificate, with a certificate from a CA of
// its own for a name other than the address the probe connects to.
func TestHTTPClientCertificate(t *testing.T) {
	ca := newTestCA(t)
	serverPair, _, _ := ca.issue(t, 2, false, "api.example.test")
	_, clientCert, clientKey := ca.issue(t, 3, true)
	clientCAs := x509.NewCertPool()
	clientCAs.AddCert(ca.cert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "hello "+r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{serverPair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientCAs, MinVersion: tls.VersionTLS12}
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the handshakes refused on purpose
	srv.StartTLS()
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	writeSecret(t, dir, "ca.pem", ca.pem)
	writeSecret(t, dir, "client.pem", clientCert)
	writeSecret(t, dir, "client-key.pem", clientKey)
	writeSecret(t, dir, "client-both.pem", clientCert+clientKey)
	writeSecret(t, dir, "garbage.pem", "rubbish-in-the-file")
	p := &Prober{SecretsDir: dir} // the system's roots: only the CA file makes the server's certificate good
	full := TLSConfig{CAFile: "ca.pem", CertFile: "client.pem", KeyFile: "client-key.pem", ServerName: "api.example.test"}
	try := func(c TLSConfig) Result {
		t.Helper()
		m := httpModule(HTTPModule{TLSConfig: &c, FailIfBodyNotMatchesRegexp: []string{"hello probe"}})
		if m.Protocol() != 5 {
			t.Errorf("a module with a CA, a client certificate or a server name is of protocol 5: %d", m.Protocol())
		}
		return p.runT(m, srv.URL)
	}
	if r := try(full); !r.Success {
		t.Fatalf("with the client certificate, the CA and the server name: %+v", r)
	}
	both := full
	both.CertFile, both.KeyFile = "client-both.pem", "client-both.pem"
	if r := try(both); !r.Success {
		t.Errorf("the certificate and key in one file: %+v", r)
	}
	for what, c := range map[string]TLSConfig{
		"no client certificate": {CAFile: "ca.pem", ServerName: "api.example.test"},
		"no CA":                 {CertFile: "client.pem", KeyFile: "client-key.pem", ServerName: "api.example.test"},
		"no server name":        {CAFile: "ca.pem", CertFile: "client.pem", KeyFile: "client-key.pem"},
		"another server name":   {CAFile: "ca.pem", CertFile: "client.pem", KeyFile: "client-key.pem", ServerName: "www.example.test"},
	} {
		if r := try(c); r.Success || r.Reason != ReasonTLS {
			t.Errorf("%s: %+v", what, r)
		}
	}
	for what, c := range map[string]TLSConfig{
		"a missing CA":         {CAFile: "missing.pem"},
		"a CA that is not PEM": {CAFile: "garbage.pem"},
		"a key of another":     {CertFile: "client.pem", KeyFile: "garbage.pem"},
		"a path":               {CAFile: "/etc/ssl/cert.pem"},
	} {
		r := try(c)
		if r.Success || r.Reason != ReasonConfig || strings.Contains(r.Detail, "PRIVATE KEY") || strings.Contains(r.Detail, "rubbish") {
			t.Errorf("%s: %+v", what, r)
		}
	}
}

// TestHTTPOAuth2: the probe gets a token with the client-credentials grant, keeps it while it is good,
// and gets a new one when it expires or the target stops taking it. What goes wrong at the token
// endpoint is the reason oauth2, the target untouched.
func TestHTTPOAuth2(t *testing.T) {
	var mu sync.Mutex
	issued, valid, life := 0, "", 3600
	asked := []string{}
	tokenSrv, p := tlsEnv(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = r.ParseForm()
		id, secret, ok := r.BasicAuth()
		id, _ = url.QueryUnescape(id) // RFC 6749, 2.3.1: form-encoded, then Basic
		secret, _ = url.QueryUnescape(secret)
		if r.URL.Path == "/body-only" {
			id, secret, ok = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), r.Header.Get("Authorization") == ""
		}
		asked = append(asked, r.URL.Path+" "+r.PostForm.Get("scope")+" "+r.PostForm.Get("audience"))
		if r.Method != http.MethodPost || r.PostForm.Get("grant_type") != "client_credentials" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !ok || id != "monitor/1" || secret != "c1ient-s3cret" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"the secret was c1ient-s3cret"}`)
			return
		}
		issued++
		valid = "tok-" + itoa(issued)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"`+valid+`","token_type":"bearer","expires_in":`+itoa(life)+`}`)
	})
	calls := 0
	api, _ := tlsEnv(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if r.Header.Get("Authorization") != "Bearer "+valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	dir := t.TempDir()
	writeSecret(t, dir, "client-secret", "c1ient-s3cret\n")
	writeSecret(t, dir, "wrong-secret", "wr0ng")
	p.SecretsDir = dir
	oauth := func(path, file string) *OAuth2 {
		return &OAuth2{ClientID: "monitor/1", ClientSecretFile: file, TokenURL: tokenSrv.URL + path, Scopes: []string{"health:read", "status"},
			EndpointParams: map[string]string{"audience": "https://api.example.com"}}
	}
	m := httpModule(HTTPModule{OAuth2: oauth("/token", "client-secret")})
	if m.Protocol() != 5 {
		t.Errorf("an OAuth 2 module is of protocol 5: %d", m.Protocol())
	}
	state := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return issued, calls
	}
	for i := range 3 {
		if r := p.runT(m, api.URL); !r.Success {
			t.Fatalf("check %d: %+v", i, r)
		}
	}
	if n, c := state(); n != 1 || c != 3 {
		t.Fatalf("one token for three checks: %d tokens, %d calls", n, c)
	}
	mu.Lock()
	if asked[0] != "/token health:read status https://api.example.com" {
		t.Errorf("the token request: %q", asked[0])
	}
	valid = "revoked" // the API no longer takes the token: a new one, and the call again
	mu.Unlock()
	if r := p.runT(m, api.URL); !r.Success {
		t.Fatalf("after a revoked token: %+v", r)
	}
	if n, c := state(); n != 2 || c != 5 {
		t.Fatalf("a new token, and the call again: %d tokens, %d calls", n, c)
	}

	// a token that expires within the margin is not kept
	mu.Lock()
	life = 10
	mu.Unlock()
	short := httpModule(HTTPModule{OAuth2: &OAuth2{ClientID: "monitor/1", ClientSecretFile: "client-secret", TokenURL: tokenSrv.URL + "/token"}})
	for range 2 {
		if r := p.runT(short, api.URL); !r.Success {
			t.Fatalf("a short-lived token: %+v", r)
		}
	}
	if n, _ := state(); n != 4 {
		t.Errorf("a short-lived token each time: %d tokens", n)
	}

	// a server that takes the client's credentials in the body only
	body := httpModule(HTTPModule{OAuth2: oauth("/body-only", "client-secret")})
	if r := p.runT(body, api.URL); !r.Success {
		t.Errorf("credentials in the body: %+v", r)
	}

	// failures at the token endpoint are oauth2, and the API is not called
	_, before := state()
	wrong := httpModule(HTTPModule{OAuth2: oauth("/token", "wrong-secret")})
	r := p.runT(wrong, api.URL)
	if r.Success || r.Reason != ReasonOAuth2 || !strings.Contains(r.Detail, "invalid_client") || strings.Contains(r.Detail, "s3cret") ||
		strings.Contains(r.Detail, "wr0ng") || r.Samples[0].Name != "probe_http_status_code" || r.Samples[0].Value != 0 {
		t.Errorf("a wrong secret: %+v", r)
	}
	gone := httpModule(HTTPModule{OAuth2: &OAuth2{ClientID: "monitor/1", ClientSecretFile: "client-secret", TokenURL: "https://" + closedAddr(t) + "/token"}})
	if r := p.runT(gone, api.URL); r.Reason != ReasonOAuth2 {
		t.Errorf("no token endpoint: %+v", r)
	}
	untrusted := httpModule(HTTPModule{OAuth2: oauth("/token", "client-secret")})
	if r := (&Prober{SecretsDir: dir}).runT(untrusted, api.URL); r.Reason != ReasonOAuth2 {
		t.Errorf("a token endpoint the probe does not trust: %+v", r)
	}
	if _, after := state(); after != before {
		t.Errorf("the API was called without a token: %d calls, %d before", after, before)
	}
	if r := p.runT(httpModule(HTTPModule{OAuth2: oauth("/token", "missing")}), api.URL); r.Reason != ReasonConfig {
		t.Errorf("a client secret file that is not there: %+v", r)
	}
}

// TestHTTPOAuth2ThroughProxy: the token endpoint is reached through the monitor's proxy, as the target is.
func TestHTTPOAuth2ThroughProxy(t *testing.T) {
	tokenSrv, p := tlsEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"t1","token_type":"bearer","expires_in":3600}`)
	})
	api, _ := tlsEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t1" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	dir := t.TempDir()
	writeSecret(t, dir, "client-secret", "c1ient-s3cret")
	p.SecretsDir = dir
	proxy := newTestProxy(t, false, "")
	o := &OAuth2{ClientID: "monitor", ClientSecretFile: "client-secret", TokenURL: tokenSrv.URL + "/token"}
	if r := p.runT(httpModule(HTTPModule{ProxyURL: proxy.srv.URL, OAuth2: o}), api.URL); !r.Success {
		t.Fatalf("OAuth 2 through a proxy: %+v", r)
	}
	if seen := proxy.saw(); len(seen) != 2 || seen[0] != "CONNECT "+tokenSrv.Listener.Addr().String() || seen[1] != "CONNECT "+api.Listener.Addr().String() {
		t.Errorf("the proxy saw %v", seen)
	}
}

func TestParseToken(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		contentType, body, auth string
		life                    time.Duration
	}{
		{"application/json", `{"access_token":"a","token_type":"Bearer","expires_in":3600}`, "Bearer a", time.Hour - tokenMargin},
		{"application/json; charset=utf-8", `{"access_token":"a","expires_in":"120"}`, "Bearer a", 90 * time.Second},
		{"", `{"access_token":"a"}`, "Bearer a", tokenUnstated - tokenMargin},
		{"application/json", `{"access_token":"a","token_type":"mac","expires_in":1e12}`, "mac a", tokenLongest - tokenMargin},
		{"application/x-www-form-urlencoded", "access_token=b&token_type=bearer&expires_in=60", "Bearer b", 30 * time.Second},
	} {
		tok, err := parseToken(c.contentType, []byte(c.body), now)
		if err != nil || tok.authorization != c.auth || tok.until.Sub(now) != c.life {
			t.Errorf("%s: %+v %v", c.body, tok, err)
		}
	}
	for _, bad := range []string{`{}`, `nonsense`, `{"access_token":"a\nb"}`, `{"access_token":"a","token_type":"x y"}`} {
		if _, err := parseToken("application/json", []byte(bad), now); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// TestFifthProtocolChecks: the module's checks of the proxy, the TLS files and OAuth 2, and the
// protocol they make a module of.
func TestFifthProtocolChecks(t *testing.T) {
	for _, c := range []struct {
		h    HTTPModule
		want string
	}{
		{HTTPModule{ProxyURL: "http://user:hunter2@proxy.example.com:3128"}, "without a user or password"},
		{HTTPModule{ProxyURL: "ftp://proxy.example.com"}, "socks5h://"},
		{HTTPModule{ProxyURL: "http://proxy.example.com/path"}, "nothing more"},
		{HTTPModule{ProxyURL: "http:// hunter2"}, "not a URL"},
		{HTTPModule{ProxyAuth: &BasicAuth{Username: "u"}}, "needs a proxy_url"},
		{HTTPModule{ProxyURL: "socks5://proxy.example.com", ProxyAuth: &BasicAuth{}}, "needs a username"},
		{HTTPModule{TLSConfig: &TLSConfig{CertFile: "c"}}, "go together"},
		{HTTPModule{TLSConfig: &TLSConfig{ServerName: "a b"}}, "server_name"},
		{HTTPModule{OAuth2: &OAuth2{TokenURL: "https://auth.example.com/token"}}, "client_id"},
		{HTTPModule{OAuth2: &OAuth2{ClientID: "c"}}, "token_url"},
		{HTTPModule{OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://id:secret@auth.example.com/token"}}, "token_url"},
		{HTTPModule{OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token", Scopes: []string{"a b"}}}, "scopes"},
		{HTTPModule{OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token", EndpointParams: map[string]string{"client_secret": "x"}}}, "client_secret_file"},
	} {
		m := &Module{Prober: "http", HTTP: c.h}
		err := m.check()
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: %v", c.h, err)
		}
	}
	tcp := &Module{Prober: "tcp", TCP: TCPModule{TLS: true, TLSConfig: &TLSConfig{CAFile: "ca.pem"}}}
	if err := tcp.check(); err == nil || !strings.Contains(err.Error(), "http prober only") {
		t.Errorf("a CA file on a tcp module: %v", err)
	}
	for want, h := range map[int]HTTPModule{
		2: {TLSConfig: &TLSConfig{InsecureSkipVerify: true}},
		5: {ProxyURL: "socks5h://proxy.example.com:1080"},
	} {
		if got := (&Module{Prober: "http", HTTP: h}).Protocol(); got != want {
			t.Errorf("%+v is of protocol %d, not %d", h, got, want)
		}
	}
	file := `modules:
  mtls:
    prober: http
    http:
      proxy_url: socks5://proxy.example.com:1080
      proxy_auth: {username: probe, password_file: proxy-password}
      tls_config: {ca_file: ca.pem, cert_file: /etc/ssl/client.pem, key_file: client-key.pem, server_name: api.example.com}
      oauth2:
        client_id: monitor
        client_secret_file: ../client-secret
        token_url: https://auth.example.com/oauth/token
        scopes: [health]
        endpoint_params: {audience: https://api.example.com}
`
	ms, err := ParseModules([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if ms.Modules["mtls"].Protocol() != 5 {
		t.Error("the file's module is of protocol 5")
	}
	err = CheckSecretFiles(ms)
	if err == nil || !strings.Contains(err.Error(), "http.tls_config.cert_file") || !strings.Contains(err.Error(), "http.oauth2.client_secret_file") ||
		strings.Contains(err.Error(), "ca_file") || strings.Contains(err.Error(), "proxy_auth") {
		t.Errorf("the secret files are checked: %v", err)
	}
}

// resetting is a listener of connections that end as Windows ends one whose server closed it with something
// unread: the client gets a reset, and nothing of the alert that was sent just before.
type resetting struct{ net.Listener }

func (l resetting) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	_ = c.(*net.TCPConn).SetLinger(0)
	return alertless{c}, nil
}

type alertless struct{ net.Conn }

func (c alertless) Write(p []byte) (int, error) {
	if len(p) <= alertSize {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// TestClientCertificateReset: a server that asks for a client certificate and does not get a good one is a TLS
// failure, though its alert is lost and the connection reset. A server that asked for none and resets the
// connection is a failed connection.
func TestClientCertificateReset(t *testing.T) {
	ca, other := newTestCA(t), newTestCA(t)
	pair, _, _ := ca.issue(t, 2, false, "api.example.test")
	_, cert, key := other.issue(t, 3, true)
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	dir := t.TempDir()
	writeSecret(t, dir, "client.pem", cert+key)
	p := &Prober{SecretsDir: dir, RootCAs: roots}
	serve := func(version uint16, h2 bool, auth tls.ClientAuthType) *httptest.Server {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
		srv.Listener, srv.EnableHTTP2 = resetting{srv.Listener}, h2
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: auth, ClientCAs: roots, MinVersion: tls.VersionTLS12, MaxVersion: version}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the handshakes refused on purpose
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv
	}
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		name := tls.VersionName(version)
		none, another := TLSConfig{ServerName: "api.example.test"}, TLSConfig{ServerName: "api.example.test", CertFile: "client.pem", KeyFile: "client.pem"}
		for _, h2 := range []bool{false, true} {
			srv := serve(version, h2, tls.RequireAndVerifyClientCert)
			r := p.runT(httpModule(HTTPModule{TLSConfig: &none}), srv.URL)
			if wantReason(t, name+", no certificate", r, ReasonTLS); !strings.Contains(r.Detail, "asked for a client certificate, got none") {
				t.Errorf("%s, no certificate: %s", name, r.Detail)
			}
			r = p.runT(httpModule(HTTPModule{TLSConfig: &another}), srv.URL)
			if wantReason(t, name+", another CA's certificate", r, ReasonTLS); !strings.Contains(r.Detail, "asked for a client certificate, got the probe's") {
				t.Errorf("%s, another CA's certificate: %s", name, r.Detail)
			}
		}
		insecure := ServiceTLS{TLS: true, TLSConfig: &TLSConfig{InsecureSkipVerify: true}}
		addr := serve(version, true, tls.RequireAnyClientCert).Listener.Addr().String()
		wantReason(t, name+", gRPC", runService(t, p, Module{Prober: "grpc", GRPC: GRPCModule{ServiceTLS: insecure}}, addr), ReasonTLS)
		wantReason(t, name+", Redis", runService(t, p, Module{Prober: "redis", Redis: RedisModule{ServiceTLS: insecure}}, addr), ReasonTLS)
		wantReason(t, name+", not asked for", p.runT(httpModule(HTTPModule{TLSConfig: &another}), serve(version, false, tls.NoClientCert).URL), ReasonConnect)
	}
}

// ending is a connection that sends n bytes and then fails with err.
type ending struct {
	net.Conn
	n   int
	err error
}

func (c *ending) Read(p []byte) (int, error) {
	n := min(c.n, len(p))
	if c.n -= n; n > 0 {
		return n, nil
	}
	return 0, c.err
}

func (c *ending) Write([]byte) (int, error) { return 0, c.err }

// TestCertConn: what a server does after it has asked for a client certificate, and what that makes of the
// connection's end.
func TestCertConn(t *testing.T) {
	reset := errors.New("connection reset by peer")
	for _, c := range []struct {
		name  string
		asked bool
		sent  int
		err   error
		want  string
	}{
		{"it did not ask", false, 0, reset, ReasonConnect},
		{"it said nothing", true, 0, reset, ReasonTLS},
		{"it closed", true, 0, io.EOF, ReasonTLS},
		{"it sent an alert", true, alertSize, reset, ReasonTLS},
		{"it went on, with a session ticket say", true, 200, reset, ReasonConnect},
		{"it did not answer in time", true, 0, os.ErrDeadlineExceeded, ReasonTimeout},
		{"the probe closed", true, 0, net.ErrClosed, ReasonConnect},
	} {
		conn := &certConn{Conn: &ending{n: c.sent, err: c.err}}
		if c.asked {
			if _, err := conn.answer(&tls.CertificateRequestInfo{}, nil); err != nil {
				t.Fatal(err)
			}
		}
		_, err := io.Copy(io.Discard, struct{ io.Reader }{conn})
		if errors.Is(c.err, io.EOF) && err == nil {
			err = c.err
		}
		if got := classify(context.Background(), err); got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: reading, %s (%v), want %s", c.name, got, err, c.want)
		}
		if _, err = conn.Write([]byte("GET")); classify(context.Background(), err) != c.want {
			t.Errorf("%s: writing, %v, want %s", c.name, err, c.want)
		}
	}
}
