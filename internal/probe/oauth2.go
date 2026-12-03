package probe

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OAuth 2 for the http prober, of the fifth protocol: the client-credentials grant (RFC 6749, section
// 4.4), with the standard library alone. The probe asks the token endpoint for a token, sends it as the
// bearer token, and keeps it until shortly before it expires, so that a check every minute does not
// ask for a token every minute. Whatever goes wrong at the token endpoint is the reason oauth2, never
// one of the target's: the target was not asked. The client secret and the token are never in an error,
// a log or a result.

const (
	// tokenMargin is how long before it expires a token is renewed.
	tokenMargin = 30 * time.Second
	// tokenUnstated is how long a token is kept whose answer did not say when it expires.
	tokenUnstated = 5 * time.Minute
	// tokenLongest is the longest a token is kept, whatever its answer said.
	tokenLongest = 24 * time.Hour
	// maxTokenAnswer bounds what is read of the token endpoint's answer.
	maxTokenAnswer = 64 << 10
)

// reservedParams are the token request's own parameters, which endpoint_params may not set.
var reservedParams = []string{"grant_type", "client_id", "client_secret", "scope"}

func (o *OAuth2) check() error {
	switch {
	case o.ClientID == "" || strings.ContainsFunc(o.ClientID, isControl):
		return errors.New("oauth2 needs a client_id, on one line")
	case o.TokenURL == "":
		return errors.New("oauth2 needs a token_url")
	}
	u, err := url.Parse(o.TokenURL)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.Fragment != "" ||
		strings.ContainsFunc(o.TokenURL, func(r rune) bool { return r == ' ' || isControl(r) }) {
		return errors.New("oauth2.token_url: an http:// or https:// URL without credentials or a fragment, such as https://auth.example.com/oauth/token")
	}
	for _, s := range o.Scopes {
		if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r == ' ' || isControl(r) }) {
			return fmt.Errorf("oauth2.scopes: %q is not one scope; list each on its own, without spaces", s)
		}
	}
	for k, v := range o.EndpointParams {
		switch {
		case slices.Contains(reservedParams, k):
			return fmt.Errorf("oauth2.endpoint_params: %s is the probe's to send; the secret goes in client_secret_file", k)
		case k == "" || strings.ContainsFunc(k+v, isControl):
			return errors.New("oauth2.endpoint_params: each needs a name, and both on one line")
		}
	}
	return nil
}

// tokens are the tokens a Prober got, by tokenKey, until they are due for renewal.
type tokens struct {
	mu sync.Mutex
	m  map[string]token
}

// token is a token as the target is sent it, and when it is due for renewal.
type token struct {
	authorization string // the Authorization header: Bearer and the token
	until         time.Time
}

func (c *tokens) get(key string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.m[key]
	if !ok || !now.Before(t.until) {
		return "", false
	}
	return t.authorization, true
}

// put keeps t, and forgets the tokens that are due; one already due is not kept.
func (c *tokens) put(key string, t token, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.m, func(_ string, t token) bool { return !now.Before(t.until) })
	if !now.Before(t.until) {
		return
	}
	if c.m == nil {
		c.m = map[string]token{}
	}
	c.m[key] = t
}

func (c *tokens) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, key)
}

// tokenKey names the token of one client: everything that makes the token endpoint give another, the
// secret included, so that a changed secret gets a new token. It is a hash, held in memory only.
func tokenKey(o *OAuth2, secret string, c *TLSConfig) string {
	h := sha256.New()
	put := func(s string) { _, _ = h.Write([]byte(s + "\x00")) }
	put(o.TokenURL)
	put(o.ClientID)
	put(secret)
	put(strings.Join(o.Scopes, " "))
	for _, k := range slices.Sorted(maps.Keys(o.EndpointParams)) {
		put(k + "=" + o.EndpointParams[k])
	}
	if c != nil {
		put(c.CertFile)
		put(c.KeyFile)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// oauth2Token is the Authorization header for the module's OAuth 2 client: the token kept from before,
// unless renew, or a new one from the token endpoint. The endpoint is reached as the target is, through
// the module's proxy (with the user and password p.proxy gave it) and address family, and is shown the
// module's client certificate when it asks for one; its own certificate is checked against the probe's
// roots and the module's CA, without the module's server name, which is the target's. reason is config
// when the secret file cannot be read, oauth2 for everything else.
func (p *Prober) oauth2Token(ctx context.Context, m HTTPModule, files tlsFiles, proxy *url.URL, renew bool) (auth string, kept bool, reason string, err error) {
	o := m.OAuth2
	secret, err := p.secret("http.oauth2.client_secret_file", o.ClientSecretFile)
	if err != nil {
		return "", false, ReasonConfig, err
	}
	key := tokenKey(o, secret, m.TLSConfig)
	if renew {
		p.tokens.forget(key)
	} else if a, ok := p.tokens.get(key, time.Now()); ok {
		return a, true, "", nil
	}
	client := &http.Client{Transport: p.transport(m.IPConfig, p.tokenTLS(files), proxy),
		// a token endpoint's redirect is not followed, and so fails: the secret would go with it
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t, err := p.requestToken(ctx, client, o, secret)
	if err != nil {
		return "", false, ReasonOAuth2, err
	}
	p.tokens.put(key, t, time.Now())
	return t.authorization, false, "", nil
}

// tokenTLS is how the probe speaks TLS to the token endpoint: against its own roots and the module's
// CA, with the module's client certificate.
func (p *Prober) tokenTLS(f tlsFiles) *tls.Config {
	conf := &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12, Certificates: f.certs}
	if f.caPEM != nil {
		pool := x509.NewCertPool()
		if p.RootCAs != nil {
			pool = p.RootCAs.Clone()
		} else if sys, err := x509.SystemCertPool(); err == nil {
			pool = sys
		}
		pool.AppendCertsFromPEM(f.caPEM)
		conf.RootCAs = pool
	}
	return conf
}

// requestToken asks the token endpoint for a token. The client authenticates with HTTP Basic, its id
// and secret form-encoded first (RFC 6749, section 2.3.1); a server that refuses that is asked once more
// with them in the body, as golang.org/x/oauth2 does. A client without a secret sends its id in the
// body.
func (p *Prober) requestToken(ctx context.Context, c *http.Client, o *OAuth2, secret string) (token, error) {
	form := url.Values{}
	for k, v := range o.EndpointParams {
		form.Set(k, v)
	}
	form.Set("grant_type", "client_credentials")
	if len(o.Scopes) > 0 {
		form.Set("scope", strings.Join(o.Scopes, " "))
	}
	if secret == "" {
		form.Set("client_id", o.ClientID)
		return p.postToken(ctx, c, o.TokenURL, form, "")
	}
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape(o.ClientID)+":"+url.QueryEscape(secret)))
	t, err := p.postToken(ctx, c, o.TokenURL, form, basic)
	var refused *tokenRefused
	if errors.As(err, &refused) && (refused.status == http.StatusBadRequest || refused.status == http.StatusUnauthorized) {
		form.Set("client_id", o.ClientID)
		form.Set("client_secret", secret)
		if t, again := p.postToken(ctx, c, o.TokenURL, form, ""); again == nil {
			return t, nil
		}
	}
	return t, err
}

// tokenRefused is a token endpoint's answer other than a token: its status, and the OAuth error code
// when it gave one.
type tokenRefused struct {
	status int
	text   string
	code   string
}

func (e *tokenRefused) Error() string {
	s := "the token endpoint answered " + e.text
	if e.code != "" {
		s += " (" + e.code + ")"
	}
	return s
}

// isWord says whether s is a short word such as an OAuth error code (invalid_client) or a token type:
// what else a token endpoint's answer holds is the server's, and stays out of the probe's log. Checked
// by hand rather than with a regular expression, which would cost memory from the start.
func isWord(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if r != '_' && r != '.' && r != '-' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func (p *Prober) postToken(ctx context.Context, c *http.Client, tokenURL string, form url.Values, authorization string) (token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if p.UserAgent != "" {
		req.Header.Set("User-Agent", p.UserAgent)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := c.Do(req) //nolint:bodyclose // drain closes the body
	if err != nil {
		return token{}, err
	}
	body := drain(resp.Body, maxTokenAnswer)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		e := &tokenRefused{status: resp.StatusCode, text: resp.Status}
		var answer struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &answer) == nil && isWord(answer.Error) {
			e.code = answer.Error
		}
		return token{}, e
	}
	return parseToken(resp.Header.Get("Content-Type"), body, time.Now())
}

// parseToken reads a token endpoint's answer: JSON, or a form as some servers send it.
func parseToken(contentType string, body []byte, now time.Time) (token, error) {
	var access, kind, expires string
	if mt, _, _ := mime.ParseMediaType(contentType); mt == "application/x-www-form-urlencoded" || mt == "text/plain" {
		v, err := url.ParseQuery(string(body))
		if err != nil {
			return token{}, errors.New("the token endpoint's answer is not a form")
		}
		access, kind, expires = v.Get("access_token"), v.Get("token_type"), v.Get("expires_in")
	} else {
		var a struct {
			AccessToken string      `json:"access_token"`
			TokenType   string      `json:"token_type"`
			ExpiresIn   json.Number `json:"expires_in"`
		}
		if err := json.Unmarshal(body, &a); err != nil {
			return token{}, errors.New("the token endpoint's answer is not JSON")
		}
		access, kind, expires = a.AccessToken, a.TokenType, a.ExpiresIn.String()
	}
	switch {
	case access == "":
		return token{}, errors.New("the token endpoint's answer has no access_token")
	case strings.ContainsFunc(access, func(r rune) bool { return r < 0x20 || r > 0x7e }):
		return token{}, errors.New("the token endpoint's access_token is not printable ASCII")
	}
	scheme := "Bearer"
	if kind != "" && !strings.EqualFold(kind, "bearer") {
		if !isWord(kind) {
			return token{}, errors.New("the token endpoint's token_type is not a word")
		}
		scheme = kind
	}
	life := tokenUnstated
	if n, err := strconv.ParseFloat(expires, 64); err == nil && n > 0 {
		life = time.Duration(min(n, tokenLongest.Seconds()) * float64(time.Second))
	}
	return token{authorization: scheme + " " + access, until: now.Add(life - tokenMargin)}, nil
}
