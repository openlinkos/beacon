package vault

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

func httpClient(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout: 4 * time.Second,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConns:        8,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       15 * time.Second,
	}
}

func parseAllowedHosts(hosts []string) (map[string]bool, error) {
	allowed := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			continue
		}
		u, err := url.Parse("https://" + host)
		if err != nil || u.Host != host || u.Hostname() == "" || u.User != nil || strings.ContainsAny(host, "/?#*%") {
			return nil, ErrInput
		}
		allowed[host] = true
	}
	return allowed, nil
}

// allowedTarget reports whether an API item may have endpoint: a fixed https:// address on an allowed
// host (any public host when the list is empty, never a loopback, private or link-local one; what a name
// resolves to is checked as it is connected to, useClient).
func (s *Service) allowedTarget(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || len(endpoint) > 2000 {
		return false
	}
	s.smu.RLock()
	allowed := s.allowed
	s.smu.RUnlock()
	if len(allowed) > 0 {
		return allowed[strings.ToLower(u.Host)]
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || publicAddress(ip)
}

// useClient is the client Use sends an item's secret with. Without a list of allowed hosts it connects to
// public addresses only, whatever a name resolves to, so each request asks for the address afresh and
// checks the one it connects to: allowedTarget sees only the name.
func (s *Service) useClient(roots *x509.CertPool) *http.Client {
	c := httpClient(roots)
	t := c.Transport.(*http.Transport)
	t.DisableKeepAlives = true
	t.DialContext = (&net.Dialer{Timeout: 4 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		s.smu.RLock()
		listed := len(s.allowed) > 0
		s.smu.RUnlock()
		if ap, err := netip.ParseAddrPort(address); !listed && (err != nil || !publicAddress(ap.Addr())) {
			return errPrivateAddress
		}
		return nil
	}}).DialContext
	return c
}

var errPrivateAddress = inputErr("the address resolves to a private one, where a secret goes only when an owner lists the host " +
	"in the vault's settings (the hosts secrets may be sent to)")

// notPublic are the ranges that are no host's on the Internet besides those netip knows: this network, the
// addresses carriers share, protocol assignments, benchmarks, the reserved ones, the site's own of IPv6, and
// the tunnels in whose addresses an IPv4 one is.
var notPublic = func() (out []netip.Prefix) {
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// nat64 is where a network without IPv4 has the Internet's IPv4 addresses, in the last four bytes.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// publicAddress reports whether ip may be a host's on the Internet.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if b := ip.As16(); nat64.Contains(ip) {
		ip = netip.AddrFrom4([4]byte(b[12:]))
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// UseInput adds to the request an item is used in: a method of those the item allows, a path under its
// address, a query, headers and a body. URI chooses among a login's own addresses.
type UseInput struct {
	Method      string            `json:"method,omitempty"`
	URI         string            `json:"uri,omitempty"`
	Path        string            `json:"path,omitempty"`
	Query       string            `json:"query,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
	ContentType string            `json:"content_type,omitempty"`
}

// UseResult is what the service answered, with the item's secrets taken out: the status, the headers a
// caller goes on from (answerHeaders) and the body.
type UseResult struct {
	Status      int               `json:"status"`
	ContentType string            `json:"content_type,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
}

const (
	maxUseBody    = 64 << 10
	maxUseHeaders = 20
)

// refusedHeaders are the headers a caller may not add to a request with a secret: those that say where it
// goes or how it is framed, those that have a server take it for another method or address than the item
// allows, and those that have the answer come in a form or in pieces the secret would not be found in.
var refusedHeaders = []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade", "Expect",
	"X-Http-Method", "X-Http-Method-Override", "X-Method-Override", "X-Original-Url", "X-Rewrite-Url", "X-Original-Host", "X-Host", "Forwarded",
	"Accept-Encoding", "Range", "If-Range"}

func (in UseInput) check() error {
	switch {
	case in.Path != "" && (!strings.HasPrefix(in.Path, "/") || len(in.Path) > 1000 || strings.ContainsAny(in.Path, "?#\\") || climbs(in.Path) || !lineOK(in.Path, 1000)):
		return inputErr("path starts with / and stays under the item's address, without ?, # or ..")
	case strings.Contains(in.Query, "#") || !lineOK(in.Query, 2000):
		return inputErr("query is at most 2000 characters, without #")
	case len(in.Body) > maxUseBody:
		return inputErr("body is at most 64 KiB")
	case !lineOK(in.ContentType, 200):
		return inputErr("content_type is a media type")
	case len(in.Headers) > maxUseHeaders:
		return inputErr("a request takes at most 20 headers")
	}
	for name, value := range in.Headers {
		key := http.CanonicalHeaderKey(name)
		if !headerRE.MatchString(name) || len(value) > 2000 || !lineOK(value, 2000) {
			return inputErr("a header has a name and a value of one line, at most 2000 characters")
		}
		if slices.Contains(refusedHeaders, key) || strings.HasPrefix(key, "Proxy-") || strings.HasPrefix(key, "X-Forwarded-") {
			return inputErr("the header " + key + " cannot be added to a request with a secret")
		}
		if key == "Authorization" {
			return inputErr("the item's secret goes in its own header: leave Authorization out")
		}
	}
	return nil
}

// climbs reports whether a server might read path as leaving the address it is put under: a segment that is
// . or .., written plainly or escaped, also with parameters after it (..;x).
func climbs(path string) bool {
	plain, err := url.PathUnescape(path)
	if err != nil {
		return true
	}
	for _, seg := range strings.FieldsFunc(plain, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg, _, _ = strings.Cut(seg, ";"); seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

// useOf is the request in asks for with an item: its method and its address, without the query, both within
// what the item allows. A login's goes to the origin of one of its own https addresses.
func (in UseInput) useOf(it *itemRow) (method, address string, err error) {
	if !it.usable() {
		return "", "", inputErr("only an API credential with an endpoint and a login with a password and an https:// address can be used in a request; " +
			"run_command and write_file put other secrets into a command or a file")
	}
	method = strings.ToUpper(strings.TrimSpace(in.Method))
	if it.Type == TypeLogin {
		if method == "" {
			method = http.MethodGet
		}
		if !slices.Contains(methods, method) {
			return "", "", inputErr("the method is GET, HEAD, POST, PUT, PATCH or DELETE")
		}
		origins := originsOf(it)
		origin := origins[0]
		if in.URI != "" {
			if origin = originOf(in.URI); origin == "" || !slices.Contains(origins, origin) {
				return "", "", inputErr("uri is one of the login's own https:// addresses: " + strings.Join(origins, ", "))
			}
		}
		address = origin + in.Path
	} else {
		if in.URI != "" {
			return "", "", inputErr("uri chooses among a login's addresses; an API credential has its endpoint")
		}
		if method == "" {
			method = methodOf(it)
		}
		if method != methodOf(it) && !slices.Contains(it.Summary.Methods, method) {
			return "", "", inputErr("this item is used with " + strings.Join(methodsOf(it), ", ") + " only; whoever may edit it can allow other methods")
		}
		address = it.Summary.Endpoint
		if in.Path != "" {
			address = strings.TrimSuffix(address, "/") + in.Path
		}
	}
	if in.Body != "" && (method == http.MethodGet || method == http.MethodHead) {
		return "", "", inputErr("the method " + method + " takes no body")
	}
	return method, address, nil
}

// usable reports whether an item can be used in a request without being seen.
func (it *itemRow) usable() bool {
	return it.Type == TypeAPI && it.Summary.Endpoint != "" || it.Type == TypeLogin && it.Summary.HasPassword && len(originsOf(it)) > 0
}

// originsOf are the origins of a login's https addresses, in its order, without those it never fills on.
func originsOf(it *itemRow) []string {
	var out []string
	for _, u := range it.Summary.URIs {
		if o := originOf(u.URI); o != "" && u.Match != "never" && u.Match != "regex" && !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out
}

// originOf is https://HOST[:PORT] of an https address; "" for any other.
func originOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return "https://" + strings.ToLower(u.Host)
}

// Use sends a request with an item's secret and returns the answer without it: an API credential's in its
// header, to its endpoint; a login's username and password as HTTP Basic, to one of its own addresses. A
// person needs to see the item; an agent a live grant, in any mode. The audit record is committed before
// the secret is unsealed, and the status in another once there is an answer.
func (s *Service) Use(ctx context.Context, p store.Principal, via, id string, in UseInput) (UseResult, error) {
	if err := s.limits.take("use:"+p.Key(), 120, time.Minute); err != nil {
		return UseResult{}, err
	}
	if err := in.check(); err != nil {
		return UseResult{}, err
	}
	var row itemRow
	var method, address string
	err := s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) || !it.Deleted.IsZero() {
			return w.notFound()
		}
		var err error
		if method, address, err = in.useOf(it); err != nil {
			return err
		}
		if !s.allowedTarget(address) {
			return inputErr("the address's host is not allowed in the settings now")
		}
		st.uses = true
		st.record(w.innerEvent(via, "vault.item.use", it, method+" "+address))
		if w.agent != nil {
			st.echo(w, "vault.item.use", it, via)
		}
		row = *it
		return nil
	})
	if err != nil {
		return UseResult{}, err
	}
	out, err := s.request(ctx, &row, method, address, in)
	outcome := "no answer"
	switch {
	case err == nil:
		outcome = strconv.Itoa(out.Status)
	case !errors.Is(err, ErrUpstream):
		outcome = "not sent"
	}
	// the record of the use is kept already: that its outcome could not be is for the log alone
	if werr := s.write(context.WithoutCancel(ctx), &p, func(st *state, w who) error {
		if it := st.item(id); it != nil {
			st.record(w.innerEvent(via, "vault.item.use_result", it, method+" "+address+": "+outcome))
		}
		return nil
	}); werr != nil {
		s.d.Log.WarnContext(ctx, "could not record what a use of a secret was answered", "err", werr)
	}
	return out, err
}

// request sends the request with row's secret and reads its answer.
func (s *Service) request(ctx context.Context, row *itemRow, method, address string, in UseInput) (UseResult, error) {
	c, err := s.unseal(row)
	if err != nil {
		return UseResult{}, err
	}
	if in.Query != "" {
		address += "?" + in.Query
	}
	var body io.Reader
	if in.Body != "" {
		body = strings.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return UseResult{}, inputErr("the request address is not valid")
	}
	for name, value := range in.Headers {
		if strings.EqualFold(name, row.Summary.HeaderName) {
			return UseResult{}, inputErr("the item's secret goes in the header " + row.Summary.HeaderName + ": leave it out")
		}
		req.Header.Set(name, value)
	}
	if in.ContentType != "" {
		req.Header.Set("Content-Type", in.ContentType)
	}
	switch h := row.Summary.HeaderName; {
	case row.Type == TypeLogin:
		user, password := str(c.Login.Username), str(c.Login.Password)
		if strings.Contains(user, ":") {
			return UseResult{}, inputErr("HTTP Basic takes no username with a colon")
		}
		req.SetBasicAuth(user, password)
	case c.API == nil || str(c.API.Secret) == "":
		return UseResult{}, inputErr("the item has no secret to send")
	case h == "" || strings.EqualFold(h, "Authorization"):
		req.Header.Set("Authorization", "Bearer "+str(c.API.Secret))
	default:
		req.Header.Set(h, str(c.API.Secret))
	}
	res, err := s.http.Do(req)
	if errors.Is(err, errPrivateAddress) {
		return UseResult{}, errPrivateAddress
	}
	if err != nil {
		return UseResult{}, ErrUpstream
	}
	defer func() { _ = res.Body.Close() }()
	masks := mask.New(maskOf(labelOf(row), &c)...)
	out := UseResult{Status: res.StatusCode, ContentType: masks.String(res.Header.Get("Content-Type")), Headers: answerHeaders(res.Header, masks)}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxUseBody+1))
	out.Truncated = len(raw) > maxUseBody
	if !textual(res.Header.Get("Content-Type")) || !utf8.Valid(whole(raw)) {
		out.Truncated = out.Truncated || len(raw) > 0
		return out, nil
	}
	found := masks.Stream()
	text := found.Next(raw)
	if !out.Truncated { // of a longer answer, what may begin a secret at the cut stays out
		text = append(text, found.Rest()...)
	}
	if len(text) > maxUseBody {
		text = text[:maxUseBody]
	}
	out.Body = string(whole(text))
	return out, nil
}

// whole is b without the beginning of a character its end may have cut.
func whole(b []byte) []byte {
	for n := 1; n < utf8.UTFMax && n <= len(b); n++ {
		if c := b[len(b)-n]; utf8.RuneStart(c) {
			if !utf8.FullRune(b[len(b)-n:]) {
				return b[:len(b)-n]
			}
			break
		}
	}
	return b
}

// answerHeaders are the headers of an answer a caller goes on from: what it holds, where the next page is,
// how much may still be asked. Cookies and the rest stay out.
func answerHeaders(h http.Header, masks *mask.Masker) map[string]string {
	out := map[string]string{}
	for name, values := range h {
		lower := strings.ToLower(name)
		if !slices.Contains([]string{"link", "content-type", "location", "etag", "last-modified", "retry-after", "x-total-count", "x-request-id"}, lower) &&
			!strings.HasPrefix(lower, "ratelimit") && !strings.HasPrefix(lower, "x-ratelimit") && !strings.HasPrefix(lower, "x-rate-limit") {
			continue
		}
		out[name] = store.CleanText(masks.String(strings.Join(values, ", ")), 2000, false)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func methodOf(it *itemRow) string {
	if it.Summary.Method == "" {
		return http.MethodGet
	}
	return it.Summary.Method
}

// methodsOf are the methods an API credential may be used with, its own first.
func methodsOf(it *itemRow) []string {
	out := []string{methodOf(it)}
	for _, m := range it.Summary.Methods {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func textual(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ct == ""
	}
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "json") || strings.HasSuffix(mt, "xml") ||
		mt == "application/x-www-form-urlencoded" || mt == "application/javascript"
}
