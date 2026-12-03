package monitor

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// An HTTP monitor's proxy, TLS files and OAuth 2 client: checked, compiled to a module of the fifth
// probe protocol with the Blackbox Exporter's fields, and carried over from a module file from before
// monitors.
func TestHTTPProxyTLSAndOAuth2(t *testing.T) {
	full := Monitor{ID: "api", Type: TypeHTTP, Target: "https://10.0.0.5/health", HTTP: &HTTP{
		IgnoreTLS: true,
		ProxyURL:  " socks5h://proxy.example.com:1080 ",
		ProxyAuth: &BasicAuth{Username: "probe", PasswordFile: "proxy-password"},
		TLSConfig: &TLSFiles{CAFile: "internal-ca.pem", CertFile: "probe.pem", KeyFile: "probe-key.pem", ServerName: "API.example.com"},
		OAuth2: &OAuth2{ClientID: "beacon", ClientSecretFile: "oauth-secret", TokenURL: "https://auth.example.com/oauth/token",
			Scopes: []string{" health:read ", "", "health:read", "status"}, EndpointParams: map[string]string{"audience": "https://api.example.com"}},
	}}
	full.Normalize()
	if err := full.Check(Known{}); err != nil {
		t.Fatal(err)
	}
	mod, err := full.Module()
	if err != nil {
		t.Fatal(err)
	}
	h := mod.HTTP
	if mod.Protocol() != 5 || h.ProxyURL != "socks5h://proxy.example.com:1080" || h.ProxyAuth.PasswordFile != "proxy-password" ||
		!h.TLSConfig.InsecureSkipVerify || h.TLSConfig.CAFile != "internal-ca.pem" || h.TLSConfig.KeyFile != "probe-key.pem" ||
		h.TLSConfig.ServerName != "api.example.com" || h.OAuth2.ClientSecretFile != "oauth-secret" || strings.Join(h.OAuth2.Scopes, " ") != "health:read status" {
		t.Fatalf("module: protocol %d, %+v %+v %+v", mod.Protocol(), h.TLSConfig, h.ProxyAuth, h.OAuth2)
	}
	out, err := yaml.Marshal(&probe.Modules{Modules: map[string]*probe.Module{"m": mod}})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"proxy_url:", "proxy_auth:", "ca_file:", "cert_file:", "key_file:", "server_name:", "oauth2:", "client_id:",
		"client_secret_file:", "token_url:", "scopes:", "endpoint_params:"} {
		if !strings.Contains(string(out), field) {
			t.Errorf("the module file has no %s\n%s", field, out)
		}
	}
	if ms, err := probe.ParseModules(out); err != nil || probe.CheckSecretFiles(ms) != nil || ms.Modules["m"].Protocol() != 5 {
		t.Errorf("a probe reads the module back: %v", err)
	}

	// a clone shares nothing
	c := full.Clone()
	c.HTTP.OAuth2.Scopes[0], c.HTTP.OAuth2.EndpointParams["audience"], c.HTTP.TLSConfig.CAFile, c.HTTP.ProxyAuth.Username = "x", "x", "x", "x"
	if full.HTTP.OAuth2.Scopes[0] != "health:read" || full.HTTP.OAuth2.EndpointParams["audience"] == "x" || full.HTTP.TLSConfig.CAFile == "x" ||
		full.HTTP.ProxyAuth.Username == "x" {
		t.Error("a clone shares the settings")
	}

	// a monitor without them stays of the protocol it was, and empty parts are dropped
	plain := Monitor{ID: "plain", Type: TypeHTTP, Target: "https://example.com", HTTP: &HTTP{IgnoreTLS: true, ProxyAuth: &BasicAuth{},
		TLSConfig: &TLSFiles{}, OAuth2: &OAuth2{Scopes: []string{" "}}}}
	plain.Normalize()
	if plain.HTTP.ProxyAuth != nil || plain.HTTP.TLSConfig != nil || plain.HTTP.OAuth2 != nil {
		t.Errorf("empty parts are dropped: %+v", plain.HTTP)
	}
	if mod, err := plain.Module(); err != nil || mod.Protocol() != 2 {
		t.Errorf("ignoring the certificate alone is still protocol 2: %v", err)
	}

	for want, h := range map[string]*HTTP{
		"http.proxy_url: without a user or password": {ProxyURL: "http://probe:hunter2@proxy.example.com:3128"},
		"http.proxy_url: http://, https://":          {ProxyURL: "ftp://proxy.example.com"},
		"http.proxy_auth needs a proxy_url":          {ProxyAuth: &BasicAuth{Username: "probe"}},
		"http.proxy_auth.password_file":              {ProxyURL: "http://proxy.example.com", ProxyAuth: &BasicAuth{Username: "probe", PasswordFile: "/etc/shadow"}},
		"http.tls_config: cert_file and key_file":    {TLSConfig: &TLSFiles{CertFile: "probe.pem"}},
		"http.tls_config.key_file":                   {TLSConfig: &TLSFiles{CertFile: "probe.pem", KeyFile: "../probe-key.pem"}},
		"http.tls_config.ca_file":                    {TLSConfig: &TLSFiles{CAFile: "/etc/ssl/certs/ca.pem"}},
		"http.tls_config.server_name":                {TLSConfig: &TLSFiles{ServerName: "api example"}},
		"http.oauth2 needs a client_id":              {OAuth2: &OAuth2{TokenURL: "https://auth.example.com/token"}},
		"http.oauth2.token_url":                      {OAuth2: &OAuth2{ClientID: "c", TokenURL: "auth.example.com/token"}},
		"http.oauth2.client_secret_file":             {OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token", ClientSecretFile: "/etc/passwd"}},
		"http.oauth2.endpoint_params":                {OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token", EndpointParams: map[string]string{"client_secret": "s"}}},
		"http.oauth2.scopes":                         {OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token", Scopes: []string{"a b"}}},
	} {
		m := Monitor{ID: "a", Type: TypeHTTP, Target: "https://api.example.com", HTTP: h}
		m.Normalize()
		err := m.Check(Known{})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", want, err)
		}
	}

	// a Blackbox Exporter module file from before monitors keeps them
	file := []byte(`modules:
  api:
    prober: http
    http:
      proxy_url: http://proxy.example.com:3128
      tls_config: {cert_file: probe.pem, key_file: probe-key.pem}
      oauth2: {client_id: beacon, client_secret_file: oauth-secret, token_url: "https://auth.example.com/token", scopes: [health]}
`)
	ms, err := probe.ParseModules(file)
	if err != nil {
		t.Fatal(err)
	}
	legacy, _, _ := FromLegacy(Legacy{Modules: ms, Sets: map[string][]targets.Group{"all": {{Targets: []string{"https://api.example.com/health"},
		Labels: map[string]string{"module": "api", "service": "api"}}}}}, nil)
	if len(legacy) != 1 || legacy[0].HTTP == nil || legacy[0].HTTP.ProxyURL != "http://proxy.example.com:3128" || legacy[0].HTTP.TLSConfig == nil ||
		legacy[0].HTTP.TLSConfig.KeyFile != "probe-key.pem" || legacy[0].HTTP.OAuth2 == nil || legacy[0].HTTP.OAuth2.Scopes[0] != "health" {
		t.Errorf("from a module file: %+v", legacy)
	}
}

// An HTTP monitor's NTLM: tidied, checked (a username, its password file by name, and no other way to
// sign in beside it), compiled to a module of the fifth probe protocol, and carried over from a module
// file from before monitors.
func TestHTTPNTLM(t *testing.T) {
	m := Monitor{ID: "intranet", Type: TypeHTTP, Target: "https://intranet.example.com/health", HTTP: &HTTP{
		NTLM: &NTLM{Username: " probe ", PasswordFile: "ntlm-password", Domain: " EXAMPLE ", Workstation: "PROBE-FRA"}}}
	m.Normalize()
	if err := m.Check(Known{}); err != nil {
		t.Fatal(err)
	}
	mod, err := m.Module()
	if err != nil {
		t.Fatal(err)
	}
	if n := mod.HTTP.NTLM; mod.Protocol() != 5 || n == nil || n.Username != "probe" || n.Domain != "EXAMPLE" || n.PasswordFile != "ntlm-password" ||
		n.Workstation != "PROBE-FRA" {
		t.Fatalf("module: protocol %d, %+v", mod.Protocol(), mod.HTTP.NTLM)
	}
	out, err := yaml.Marshal(&probe.Modules{Modules: map[string]*probe.Module{"m": mod}})
	if err != nil {
		t.Fatal(err)
	}
	ms, err := probe.ParseModules(out)
	if err != nil || probe.CheckSecretFiles(ms) != nil || ms.Modules["m"].HTTP.NTLM == nil {
		t.Errorf("a probe reads the module back: %v\n%s", err, out)
	}
	c := m.Clone()
	c.HTTP.NTLM.Username = "x"
	if m.HTTP.NTLM.Username != "probe" {
		t.Error("a clone shares NTLM")
	}
	empty := Monitor{ID: "e", Type: TypeHTTP, Target: "https://example.com", HTTP: &HTTP{NTLM: &NTLM{Username: " "}}}
	empty.Normalize()
	if empty.HTTP.NTLM != nil {
		t.Error("an empty NTLM is dropped")
	}

	for want, h := range map[string]*HTTP{
		"http.ntlm needs a username":              {NTLM: &NTLM{PasswordFile: "ntlm-password", Domain: "EXAMPLE"}},
		"http.ntlm.password_file":                 {NTLM: &NTLM{Username: "probe", PasswordFile: "/etc/shadow"}},
		"http.ntlm.workstation":                   {NTLM: &NTLM{Username: "probe", Workstation: strings.Repeat("w", 300)}},
		"http.ntlm signs in on its own":           {NTLM: &NTLM{Username: "probe"}, BasicAuth: &BasicAuth{Username: "u"}},
		"http.ntlm signs in on its own: not with": {NTLM: &NTLM{Username: "probe"}, BearerTokenFile: "token"},
		"signs in on its own":                     {NTLM: &NTLM{Username: "probe"}, OAuth2: &OAuth2{ClientID: "c", TokenURL: "https://auth.example.com/token"}},
	} {
		m := Monitor{ID: "a", Type: TypeHTTP, Target: "https://intranet.example.com", HTTP: h}
		m.Normalize()
		if err := m.Check(Known{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}

	file := []byte("modules:\n  iis:\n    prober: http\n    http:\n      ntlm: {username: probe, password_file: ntlm-password, domain: EXAMPLE}\n")
	ms, err = probe.ParseModules(file)
	if err != nil {
		t.Fatal(err)
	}
	legacy, _, _ := FromLegacy(Legacy{Modules: ms, Sets: map[string][]targets.Group{"all": {{Targets: []string{"https://intranet.example.com/"},
		Labels: map[string]string{"module": "iis", "service": "intranet"}}}}}, nil)
	if len(legacy) != 1 || legacy[0].HTTP == nil || legacy[0].HTTP.NTLM == nil || legacy[0].HTTP.NTLM.Domain != "EXAMPLE" {
		t.Errorf("from a module file: %+v", legacy)
	}
}
