package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
)

// The http prober's transport, of the fifth protocol: a proxy between the probe and the target, and the
// TLS files in the probe's secrets directory, a CA of the server's own and a client certificate. The
// module's TLS settings are the target's: TLS to an https:// proxy is checked against the probe's own
// roots, and the proxy is never shown the client certificate.

// ProxySchemes are the kinds of proxy an HTTP module may name. Go's transport speaks them all; with
// socks5 as with socks5h, the proxy resolves the target's name.
var ProxySchemes = []string{"http", "https", "socks5", "socks5h"}

// checkFifth checks the HTTP fields of the fifth protocol. Its errors never repeat the proxy's URL,
// which may hold a password the check is about to refuse.
func (h *HTTPModule) checkFifth() error {
	if h.ProxyURL != "" {
		if err := CheckProxyURL(h.ProxyURL); err != nil {
			return err
		}
	}
	if a := h.ProxyAuth; a != nil {
		switch {
		case h.ProxyURL == "":
			return errors.New("proxy_auth needs a proxy_url")
		case a.Username == "" || strings.ContainsFunc(a.Username, isControl):
			return errors.New("proxy_auth needs a username, on one line")
		}
	}
	if c := h.TLSConfig; c != nil {
		if (c.CertFile == "") != (c.KeyFile == "") {
			return errors.New("tls_config: cert_file and key_file go together (they may name the same file)")
		}
		if c.ServerName != "" && !validServerName(c.ServerName) {
			return fmt.Errorf("tls_config.server_name %q: a host name such as api.example.com", c.ServerName)
		}
	}
	if o := h.OAuth2; o != nil {
		if err := o.check(); err != nil {
			return err
		}
	}
	if n := h.NTLM; n != nil {
		return n.check(h)
	}
	return nil
}

// CheckProxyURL checks a proxy's URL: a scheme of ProxySchemes, a host and perhaps a port, without a
// user or password (those are proxy_auth's) and nothing else. The error does not repeat the URL.
func CheckProxyURL(s string) error {
	u, err := url.Parse(s)
	switch {
	case err != nil || strings.ContainsFunc(s, func(r rune) bool { return r == ' ' || isControl(r) }):
		return errors.New("proxy_url: not a URL such as http://proxy.example.com:3128")
	case !slices.Contains(ProxySchemes, u.Scheme):
		return errors.New("proxy_url: http://, https://, socks5:// or socks5h://")
	case u.User != nil:
		return errors.New("proxy_url: without a user or password; give the user in proxy_auth.username and the password " +
			"in a file in the probe's secrets directory, named in proxy_auth.password_file")
	case u.Hostname() == "" || u.Opaque != "":
		return errors.New("proxy_url: name the proxy's host, such as http://proxy.example.com:3128")
	case u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "":
		return errors.New("proxy_url: a scheme, a host and a port, and nothing more")
	}
	return nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// validServerName is a name a server's certificate may carry, or an address.
func validServerName(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	if len(s) > 253 || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if r != '.' && r != '-' && r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// tlsFiles are what a module's TLS files hold: the CA (nil for the probe's roots) and the client
// certificate.
type tlsFiles struct {
	ca    *x509.CertPool
	caPEM []byte
	certs []tls.Certificate
}

// readTLSFiles reads the module's TLS files from the secrets directory; field is where they are in the
// module, such as http.tls_config. Its errors are the module's (reason config), and never hold what the
// files hold.
func (p *Prober) readTLSFiles(field string, c *TLSConfig) (tlsFiles, error) {
	var f tlsFiles
	if c == nil {
		return f, nil
	}
	if c.CAFile != "" {
		b, err := p.secret(field+".ca_file", c.CAFile)
		if err != nil {
			return f, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(b)) {
			return f, errors.New(field + ".ca_file: no certificate in PEM in it")
		}
		f.ca, f.caPEM = pool, []byte(b)
	}
	if c.CertFile != "" || c.KeyFile != "" {
		cert, err := p.secret(field+".cert_file", c.CertFile)
		if err != nil {
			return f, err
		}
		key, err := p.secret(field+".key_file", c.KeyFile)
		if err != nil {
			return f, err
		}
		pair, err := tls.X509KeyPair([]byte(cert), []byte(key))
		if err != nil {
			// The standard library's errors say what is wrong, never what the files hold.
			return f, fmt.Errorf("%s: cert_file and key_file are not a certificate and its key in PEM: %w", field, err)
		}
		f.certs = []tls.Certificate{pair}
	}
	return f, nil
}

// targetTLS is how the probe speaks TLS to the target: against the module's CA (or the probe's roots),
// with its client certificate, expecting its server name, or unchecked when it says so.
func (p *Prober) targetTLS(c *TLSConfig, f tlsFiles) *tls.Config {
	conf := &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, Certificates: f.certs}
	if c != nil {
		conf.InsecureSkipVerify, conf.ServerName = c.InsecureSkipVerify, c.ServerName // unchecked only when the module asks
	}
	if f.ca != nil {
		conf.RootCAs = f.ca
	}
	return conf
}

// certConn is a connection to a server that may ask for a client certificate. A server that does not get a good
// one says so in an alert, and from TLS 1.3 on only after the client has finished the handshake and sent its
// request. The alert may be lost then: the server closes with that request unread, its system resets the
// connection, and a write fails, or on Windows a read too, with the alert waiting to be read. What is left
// says as much: the server asked for a certificate, and hung up without another word. That is the reason tls.
type certConn struct {
	net.Conn
	asked atomic.Pointer[string] // what the server was answered; nil while it has not asked
	since atomic.Int64           // the bytes it has sent after that
}

// alertSize is how long an alert is at most when it answers a certificate. What a server sends that goes on is
// longer: a session ticket, the end of a handshake.
const alertSize = 5 + 2 + 1 + 16

// answer is GetClientCertificate: it chooses among certs as the standard library does without it, and an empty
// certificate says that there is none.
func (c *certConn) answer(cri *tls.CertificateRequestInfo, certs []tls.Certificate) (*tls.Certificate, error) {
	cert, what := new(tls.Certificate), "got none"
	for i := range certs {
		if cri.SupportsCertificate(&certs[i]) == nil {
			cert, what = &certs[i], "got the probe's"
			break
		}
	}
	c.since.Store(0)
	c.asked.Store(&what)
	return cert, nil
}

func (c *certConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.since.Add(int64(n))
	return n, c.refused(err)
}

func (c *certConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	return n, c.refused(err)
}

// refused is err as the server's refusal of the client certificate, when it is that.
func (c *certConn) refused(err error) error {
	what := c.asked.Load()
	var ne net.Error
	if err == nil || what == nil || c.since.Load() > alertSize || errors.Is(err, net.ErrClosed) || errors.As(err, &ne) && ne.Timeout() {
		return err
	}
	return &stepError{ReasonTLS, fmt.Errorf("the server asked for a client certificate, %s and closed the connection: %w", *what, err)}
}

// certTransport is a transport whose connections are certConns. It is one check's, which makes its requests one
// after another: the last connection is the one that a request failed on.
type certTransport struct {
	*http.Transport
	last atomic.Pointer[certConn]
}

func newCertTransport(tr *http.Transport) *certTransport {
	t := &certTransport{Transport: tr}
	dial, certs := tr.DialContext, tr.TLSClientConfig.Certificates
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		c := &certConn{Conn: conn}
		t.last.Store(c)
		return c, nil
	}
	tr.TLSClientConfig.GetClientCertificate = func(cri *tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return t.last.Load().answer(cri, certs)
	}
	return t
}

// RoundTrip is the transport's. Over HTTP/2, a server that hangs up before the request is sent shows as a
// connection that could not be established, the alert that it sent unsaid.
func (t *certTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.Transport.RoundTrip(req)
	if c := t.last.Load(); err != nil && c != nil && classify(req.Context(), err) == ReasonConnect {
		err = c.refused(err)
	}
	return resp, err
}

// proxy is the module's proxy with the user and password it signs in with, the password read from the
// secrets directory; nil for none. The URL is never put in an error or a log.
func (p *Prober) proxy(m HTTPModule) (*url.URL, error) {
	if m.ProxyURL == "" {
		return nil, nil
	}
	if err := CheckProxyURL(m.ProxyURL); err != nil {
		return nil, err
	}
	u, _ := url.Parse(m.ProxyURL)
	if a := m.ProxyAuth; a != nil {
		password, err := p.secret("http.proxy_auth.password_file", a.PasswordFile)
		if err != nil {
			return nil, err
		}
		u.User = url.UserPassword(a.Username, password)
	}
	return u, nil
}

// transport is an HTTP transport that dials through dial, speaks TLS to servers with conf and keeps no
// connection open between probes; with proxy, it goes through the proxy. What fails on the way to the
// proxy, or the proxy refusing the probe, is the reason proxy; a proxy that cannot reach the target is
// the target's failure (connect), as a direct connection's would be.
func (p *Prober) transport(ip IPConfig, conf *tls.Config, proxy *url.URL) *certTransport {
	tr := newCertTransport(&http.Transport{DialContext: p.dial(ip), TLSClientConfig: conf, DisableKeepAlives: true, ForceAttemptHTTP2: true})
	if proxy == nil {
		return tr
	}
	dial := tr.DialContext
	tr.Proxy = http.ProxyURL(proxy)
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, &stepError{ReasonProxy, fmt.Errorf("the proxy %s: %w", addr, err)}
		}
		return c, nil
	}
	if proxy.Scheme == "https" {
		tr.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := tr.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			host, _, _ := net.SplitHostPort(addr)
			tc := tls.Client(c, &tls.Config{ServerName: host, RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12})
			if err := tc.HandshakeContext(ctx); err != nil {
				_ = c.Close()
				return nil, &stepError{ReasonProxy, fmt.Errorf("TLS to the proxy %s: %w", addr, err)}
			}
			return tc, nil
		}
	}
	tr.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		switch resp.StatusCode {
		case http.StatusOK:
			return nil
		case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return &stepError{ReasonConnect, fmt.Errorf("the proxy could not reach the target: %s", resp.Status)}
		}
		return &stepError{ReasonProxy, fmt.Errorf("the proxy refused the tunnel: %s", resp.Status)}
	}
	return tr
}

// socksReason is the reason of a SOCKS proxy's failure: the target's when the proxy could not reach it,
// the proxy's otherwise (it refused the probe's credentials or the connection).
func socksReason(err error) string {
	if err != nil {
		for _, s := range []string{"connection refused", "host unreachable", "network unreachable", "TTL expired"} {
			if strings.HasSuffix(err.Error(), s) {
				return ReasonConnect
			}
		}
	}
	return ReasonProxy
}

// redirecting is a client of tr that follows redirects, at most maxRedirects (0: 10) of them, or none.
func redirecting(tr http.RoundTripper, follow bool, maxRedirects int) *http.Client {
	c := &http.Client{Transport: tr}
	switch {
	case !follow:
		c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	case maxRedirects > 0:
		c.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errTooManyRedirects
			}
			return nil
		}
	}
	return c
}
