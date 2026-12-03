package monitor

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/probe"
)

// An HTTP monitor's proxy, TLS files, OAuth 2 client and NTLM, of the fifth probe protocol: tidied here,
// checked here and by the probe's own checks of the module they make (package probe), so that the
// centre refuses what a probe would.

const (
	maxScopes = 20
	maxParams = 20
)

// normalizeFifth tidies the proxy, TLS files, OAuth 2 client and NTLM, and drops the parts left empty.
func (h *HTTP) normalizeFifth() {
	h.ProxyURL = strings.TrimSpace(h.ProxyURL)
	if a := h.ProxyAuth; a != nil {
		a.Username = strings.TrimSpace(a.Username)
		if *a == (BasicAuth{}) {
			h.ProxyAuth = nil
		}
	}
	if c := h.TLSConfig; c != nil {
		c.ServerName = strings.ToLower(strings.TrimSpace(c.ServerName))
		if *c == (TLSFiles{}) {
			h.TLSConfig = nil
		}
	}
	if o := h.OAuth2; o != nil {
		o.ClientID, o.TokenURL = strings.TrimSpace(o.ClientID), strings.TrimSpace(o.TokenURL)
		var scopes []string
		for _, s := range o.Scopes {
			if s = strings.TrimSpace(s); s != "" && !slices.Contains(scopes, s) {
				scopes = append(scopes, s)
			}
		}
		o.Scopes = scopes
		if len(o.EndpointParams) == 0 {
			o.EndpointParams = nil
		}
		if o.ClientID == "" && o.TokenURL == "" && o.ClientSecretFile == "" && o.Scopes == nil && o.EndpointParams == nil {
			h.OAuth2 = nil
		}
	}
	if n := h.NTLM; n != nil {
		n.Username, n.Domain, n.Workstation = strings.TrimSpace(n.Username), strings.TrimSpace(n.Domain), strings.TrimSpace(n.Workstation)
		if *n == (NTLM{}) {
			h.NTLM = nil
		}
	}
}

// checkFifth checks the proxy, TLS files, OAuth 2 client and NTLM. No message repeats the proxy's URL,
// which may hold a password being refused.
func (h *HTTP) checkFifth(bad func(string, ...any)) {
	oneLine := func(field, s string, n int) {
		if utf8.RuneCountInString(s) > n || strings.ContainsFunc(s, unicode.IsControl) {
			bad("%s: at most %d characters, on one line", field, n)
		}
	}
	if len(h.ProxyURL) > 2048 {
		bad("http.proxy_url: at most 2048 characters")
	}
	pm := probe.Module{Prober: "http", HTTP: probe.HTTPModule{ProxyURL: h.ProxyURL}}
	if a := h.ProxyAuth; a != nil {
		oneLine("http.proxy_auth.username", a.Username, 128)
		pm.HTTP.ProxyAuth = &probe.BasicAuth{Username: a.Username, PasswordFile: a.PasswordFile}
		if err := probe.SecretName("http.proxy_auth.password_file", a.PasswordFile); err != nil {
			bad("%v", err)
		}
	}
	if c := h.TLSConfig; c != nil {
		pm.HTTP.TLSConfig = &probe.TLSConfig{CAFile: c.CAFile, CertFile: c.CertFile, KeyFile: c.KeyFile, ServerName: c.ServerName}
		for _, f := range []struct{ field, name string }{
			{"http.tls_config.ca_file", c.CAFile}, {"http.tls_config.cert_file", c.CertFile}, {"http.tls_config.key_file", c.KeyFile},
		} {
			if err := probe.SecretName(f.field, f.name); err != nil {
				bad("%v", err)
			}
		}
	}
	if o := h.OAuth2; o != nil {
		oneLine("http.oauth2.client_id", o.ClientID, 256)
		if len(o.TokenURL) > 2048 {
			bad("http.oauth2.token_url: at most 2048 characters")
		}
		if len(o.Scopes) > maxScopes {
			bad("http.oauth2.scopes: at most %d", maxScopes)
		}
		for _, s := range o.Scopes {
			oneLine("http.oauth2.scopes", s, 200)
		}
		if len(o.EndpointParams) > maxParams {
			bad("http.oauth2.endpoint_params: at most %d", maxParams)
		}
		for _, k := range slices.Sorted(maps.Keys(o.EndpointParams)) {
			oneLine("http.oauth2.endpoint_params", k, 128)
			oneLine("http.oauth2.endpoint_params."+k, o.EndpointParams[k], 1024)
		}
		if err := probe.SecretName("http.oauth2.client_secret_file", o.ClientSecretFile); err != nil {
			bad("%v", err)
		}
		pm.HTTP.OAuth2 = &probe.OAuth2{ClientID: o.ClientID, ClientSecretFile: o.ClientSecretFile, TokenURL: o.TokenURL, Scopes: o.Scopes,
			EndpointParams: o.EndpointParams}
	}
	if n := h.NTLM; n != nil {
		oneLine("http.ntlm.username", n.Username, 256)
		oneLine("http.ntlm.domain", n.Domain, 256)
		oneLine("http.ntlm.workstation", n.Workstation, 256)
		if err := probe.SecretName("http.ntlm.password_file", n.PasswordFile); err != nil {
			bad("%v", err)
		}
		// with the other ways to sign in, which the probe's check refuses beside it
		pm.HTTP.NTLM = &probe.NTLM{Username: n.Username, PasswordFile: n.PasswordFile, Domain: n.Domain, Workstation: n.Workstation}
		if a := h.BasicAuth; a != nil && a.Username != "" { // one without a username is refused above
			pm.HTTP.BasicAuth = &probe.BasicAuth{Username: a.Username}
		}
		pm.HTTP.BearerTokenFile = h.BearerTokenFile
	}
	if err := pm.Check(); err != nil {
		bad("http.%v", err)
	}
}

// fifth puts the proxy, TLS files, OAuth 2 client and NTLM in the module.
func (h *HTTP) fifth(hm *probe.HTTPModule) {
	hm.ProxyURL = h.ProxyURL
	if a := h.ProxyAuth; a != nil {
		hm.ProxyAuth = &probe.BasicAuth{Username: a.Username, PasswordFile: a.PasswordFile}
	}
	if c := h.TLSConfig; c != nil {
		if hm.TLSConfig == nil {
			hm.TLSConfig = &probe.TLSConfig{}
		}
		hm.TLSConfig.CAFile, hm.TLSConfig.CertFile, hm.TLSConfig.KeyFile, hm.TLSConfig.ServerName = c.CAFile, c.CertFile, c.KeyFile, c.ServerName
	}
	if o := h.OAuth2; o != nil {
		hm.OAuth2 = &probe.OAuth2{ClientID: o.ClientID, ClientSecretFile: o.ClientSecretFile, TokenURL: o.TokenURL,
			Scopes: slices.Clone(o.Scopes), EndpointParams: maps.Clone(o.EndpointParams)}
	}
	if n := h.NTLM; n != nil {
		hm.NTLM = &probe.NTLM{Username: n.Username, PasswordFile: n.PasswordFile, Domain: n.Domain, Workstation: n.Workstation}
	}
}

// fifthFromModule is fifth the other way round, for a module file from before monitors.
func fifthFromModule(h probe.HTTPModule, s *HTTP) {
	s.ProxyURL = h.ProxyURL
	if a := h.ProxyAuth; a != nil {
		s.ProxyAuth = &BasicAuth{Username: a.Username, PasswordFile: a.PasswordFile}
	}
	if c := h.TLSConfig; c != nil && (c.CAFile != "" || c.CertFile != "" || c.KeyFile != "" || c.ServerName != "") {
		s.TLSConfig = &TLSFiles{CAFile: c.CAFile, CertFile: c.CertFile, KeyFile: c.KeyFile, ServerName: c.ServerName}
	}
	if o := h.OAuth2; o != nil {
		s.OAuth2 = &OAuth2{ClientID: o.ClientID, ClientSecretFile: o.ClientSecretFile, TokenURL: o.TokenURL, Scopes: slices.Clone(o.Scopes),
			EndpointParams: maps.Clone(o.EndpointParams)}
	}
	if n := h.NTLM; n != nil {
		s.NTLM = &NTLM{Username: n.Username, PasswordFile: n.PasswordFile, Domain: n.Domain, Workstation: n.Workstation}
	}
}
