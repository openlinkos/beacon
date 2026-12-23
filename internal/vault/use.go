package vault

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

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

// target checks an API item's endpoint: a fixed https:// address on an allowed host (any public host
// when the list is empty, never a loopback, private or link-local one).
func (s *Service) target(endpoint string) (*url.URL, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") || len(endpoint) > 2000 {
		return nil, false
	}
	s.smu.RLock()
	allowed := s.allowed
	s.smu.RUnlock()
	if len(allowed) > 0 {
		return u, allowed[strings.ToLower(u.Host)]
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return nil, false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, false
		}
	}
	return u, true
}

// UseInput adds to an API item's fixed request: a path under its endpoint, a query and a body.
type UseInput struct {
	Path        string `json:"path,omitempty"`
	Query       string `json:"query,omitempty"`
	Body        string `json:"body,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

// UseResult is what the service answered, with the secret taken out of the body.
type UseResult struct {
	Status      int    `json:"status"`
	ContentType string `json:"content_type,omitempty"`
	Body        string `json:"body,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

const maxUseBody = 64 << 10

func (in UseInput) check(method string) error {
	switch {
	case in.Path != "" && (!strings.HasPrefix(in.Path, "/") || len(in.Path) > 1000 || strings.ContainsAny(in.Path, "?#\\") ||
		strings.Contains("/"+in.Path+"/", "/../") || strings.Contains("/"+in.Path+"/", "/./") || !lineOK(in.Path, 1000)):
		return inputErr("path starts with / and stays under the endpoint, without ?, # or ..")
	case strings.Contains(in.Query, "#") || !lineOK(in.Query, 2000):
		return inputErr("query is at most 2000 characters, without #")
	case len(in.Body) > maxUseBody:
		return inputErr("body is at most 64 KiB")
	case in.Body != "" && (method == http.MethodGet || method == http.MethodHead):
		return inputErr("this item's method takes no body")
	case !lineOK(in.ContentType, 200):
		return inputErr("content_type is a media type")
	}
	return nil
}

// Use sends an API item's request with its secret in the configured header, and returns the
// answer without the secret. A person needs to see the item; an agent a live grant in either mode.
// The audit record is committed before the secret is unsealed.
func (s *Service) Use(ctx context.Context, p store.Principal, via, id string, in UseInput) (UseResult, error) {
	if err := s.limits.take("use:"+p.Key(), 120, time.Minute); err != nil {
		return UseResult{}, err
	}
	var row itemRow
	err := s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) || !it.Deleted.IsZero() {
			return w.notFound()
		}
		if it.Type != TypeAPI || it.Summary.Endpoint == "" {
			return inputErr("only an API credential with an endpoint can be used; ask for a read grant to see other secrets")
		}
		if err := in.check(methodOf(it)); err != nil {
			return err
		}
		if _, ok := s.target(it.Summary.Endpoint + in.Path); !ok {
			return inputErr("the endpoint's host is not allowed in the settings now")
		}
		st.uses = true
		st.record(w.innerEvent(via, "vault.item.use", it, methodOf(it)+" "+it.Summary.Endpoint+in.Path))
		if w.agent != nil {
			st.echo(w, "vault.item.use", it, via)
		}
		row = *it
		return nil
	})
	if err != nil {
		return UseResult{}, err
	}
	c, err := s.unseal(&row)
	if err != nil {
		return UseResult{}, err
	}
	secret := ""
	if c.API != nil {
		secret = str(c.API.Secret)
	}
	if secret == "" {
		return UseResult{}, inputErr("the item has no secret to send")
	}
	address := strings.TrimSuffix(row.Summary.Endpoint, "/") + in.Path
	if in.Path == "" {
		address = row.Summary.Endpoint
	}
	if in.Query != "" {
		address += "?" + in.Query
	}
	var body io.Reader
	if in.Body != "" {
		body = strings.NewReader(in.Body)
	}
	req, err := http.NewRequestWithContext(ctx, methodOf(&row), address, body)
	if err != nil {
		return UseResult{}, inputErr("the request address is not valid")
	}
	if in.ContentType != "" {
		req.Header.Set("Content-Type", in.ContentType)
	}
	if h := row.Summary.HeaderName; h == "" || strings.EqualFold(h, "Authorization") {
		req.Header.Set("Authorization", "Bearer "+secret)
	} else {
		req.Header.Set(h, secret)
	}
	res, err := s.http.Do(req)
	if err != nil {
		return UseResult{}, ErrUpstream
	}
	defer func() { _ = res.Body.Close() }()
	out := UseResult{Status: res.StatusCode, ContentType: res.Header.Get("Content-Type")}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxUseBody+1))
	if len(raw) > maxUseBody {
		raw, out.Truncated = raw[:maxUseBody], true
	}
	if textual(out.ContentType) && utf8.Valid(raw) {
		out.Body = string(redact(raw, secret))
	} else if len(raw) > 0 {
		out.Body, out.Truncated = "", true
	}
	return out, nil
}

func methodOf(it *itemRow) string {
	if it.Summary.Method == "" {
		return http.MethodGet
	}
	return it.Summary.Method
}

func textual(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ct == ""
	}
	return strings.HasPrefix(mt, "text/") || strings.HasSuffix(mt, "json") || strings.HasSuffix(mt, "xml") ||
		mt == "application/x-www-form-urlencoded" || mt == "application/javascript"
}

// redact takes the secret out of b in the forms a service might echo it in.
func redact(b []byte, secret string) []byte {
	if len(secret) < 4 {
		return b
	}
	forms := []string{secret, base64.StdEncoding.EncodeToString([]byte(secret)), base64.RawURLEncoding.EncodeToString([]byte(secret)),
		hex.EncodeToString([]byte(secret)), url.QueryEscape(secret), url.PathEscape(secret)}
	for _, f := range forms {
		b = bytes.ReplaceAll(b, []byte(f), []byte("[redacted]"))
	}
	return b
}
