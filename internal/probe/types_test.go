package probe

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestHTTPProtocol2(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pw"), []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tok"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, p := tlsEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/basic":
			if u, pw, ok := r.BasicAuth(); !ok || u != "u" || pw != "s3cret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		case "/bearer":
			if r.Header.Get("Authorization") != "Bearer abc" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			_, _ = w.Write(b)
			return
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok","data":{"items":[{"n":3}]},"note":"maintenance soon"}`)
	})
	p.SecretsDir = dir
	try := func(h HTTPModule, path string) Result {
		t.Helper()
		m := &Module{Prober: "http", Timeout: Duration(5 * time.Second), HTTP: h}
		if err := m.check(); err != nil {
			t.Fatal(err)
		}
		if m.Protocol() != 2 && (h.Body != "" || h.JSONQuery != nil) {
			t.Errorf("a module with protocol 2 fields says %d", m.Protocol())
		}
		return p.Run(context.Background(), m, srv.URL+path)
	}
	if r := try(HTTPModule{BasicAuth: &BasicAuth{Username: "u", PasswordFile: "pw"}}, "/basic"); !r.Success {
		t.Errorf("basic auth: %+v", r)
	}
	if r := try(HTTPModule{BearerTokenFile: "tok"}, "/bearer"); !r.Success {
		t.Errorf("bearer: %+v", r)
	}
	if r := try(HTTPModule{Method: "POST", Body: `{"ping":1}`, FailIfBodyNotMatchesRegexp: []string{`"ping"`}}, "/echo"); !r.Success {
		t.Errorf("body: %+v", r)
	}
	if r := try(HTTPModule{FailIfBodyMatchesRegexp: []string{"maintenance"}}, "/"); r.Success || r.Reason != ReasonKeyword {
		t.Errorf("keyword absent: %+v", r)
	}
	for q, ok := range map[JSONQuery]bool{
		{Path: "status", Value: "ok"}:                                  true,
		{Path: "$.data.items[0].n", Operator: ">=", Value: "3"}:        true,
		{Path: "data.items[0].n", Operator: "<", Value: "3"}:           false,
		{Path: "data.missing", Value: "x"}:                             false,
		{Path: "note", Operator: "contains", Value: "soon"}:            true,
		{Path: `data["items"][0].n`, Operator: "!=", Value: "4"}:       true,
		{Path: "status", Operator: "==", Value: "degraded"}:            false,
		{Path: "data.items[1]", Operator: "==", Value: "nothing here"}: false,
	} {
		r := try(HTTPModule{JSONQuery: &q}, "/")
		if r.Success != ok || (!ok && r.Reason != ReasonJSON) {
			t.Errorf("%+v: %+v", q, r)
		}
	}
	if r := try(HTTPModule{MaxRedirects: 3}, "/loop"); r.Success || r.Reason != ReasonRedirects {
		t.Errorf("redirects: %+v", r)
	}
	// a certificate nobody trusts, unless told not to check
	plain := &Prober{}
	m := &Module{Prober: "http", Timeout: Duration(5 * time.Second)}
	_ = m.check()
	if r := plain.Run(context.Background(), m, srv.URL); r.Success || r.Reason != ReasonTLS {
		t.Errorf("untrusted: %+v", r)
	}
	m.HTTP.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
	if r := plain.Run(context.Background(), m, srv.URL); !r.Success {
		t.Errorf("ignore TLS: %+v", r)
	}
}

func TestProtocolAndLenientParse(t *testing.T) {
	file := `modules:
  old: {prober: http, http: {method: HEAD, valid_status_codes: [200]}}
  ping: {prober: icmp, icmp: {packets: 2}}
  dns: {prober: dns, dns: {query_type: mx}}
  future: {prober: http, http: {method: GET, fail_if_header_matches: []}}
  ldap: {prober: ldap}
`
	if _, err := ParseModules([]byte(file)); err == nil {
		t.Fatal("the strict parse takes unknown fields")
	}
	ms, errs := ParseModulesLenient([]byte(file))
	if len(errs) != 2 || len(ms.Modules) != 3 {
		t.Fatalf("lenient: %d modules, %v", len(ms.Modules), errs)
	}
	if ms.Modules["old"].Protocol() != 1 || ms.Modules["ping"].Protocol() != 2 || ms.Modules["dns"].Protocol() != 2 {
		t.Error("protocols")
	}
	if ms.Modules["dns"].DNS.QueryType != "MX" {
		t.Error("query type is upper case")
	}
	// what the centre writes, an older probe reads (no protocol 2 fields when none are set)
	out, err := yaml.Marshal(&Modules{Modules: map[string]*Module{"old": ms.Modules["old"]}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseModules(out); err != nil || strings.Contains(string(out), "icmp") || strings.Contains(string(out), "dns") {
		t.Fatalf("round trip: %v\n%s", err, out)
	}
}

func TestDNSAndPing(t *testing.T) {
	p := &Prober{}
	m := &Module{Prober: "dns", Timeout: Duration(5 * time.Second), DNS: DNSModule{Expect: []string{"127.0.0.1"}}}
	if err := m.check(); err != nil {
		t.Fatal(err)
	}
	if r := p.Run(context.Background(), m, "localhost"); !r.Success {
		t.Errorf("localhost: %+v", r)
	}
	m.DNS.Expect = []string{"192.0.2.1"}
	if r := p.Run(context.Background(), m, "localhost"); r.Success || r.Reason != ReasonDNSAnswer {
		t.Errorf("unexpected answer: %+v", r)
	}
	if r := p.Run(context.Background(), m, "bad name/"); r.Reason != ReasonConfig {
		t.Errorf("bad name: %+v", r)
	}

	ping := &Module{Prober: "icmp", Timeout: Duration(3 * time.Second), ICMP: ICMPModule{IPConfig: IPConfig{PreferredIPProtocol: "ip4"}}}
	if err := ping.check(); err != nil {
		t.Fatal(err)
	}
	if c, err := listenICMP(false); err != nil {
		if !errors.Is(err, errPingUnavailable) {
			t.Fatal(err)
		}
		r := p.Run(context.Background(), ping, "127.0.0.1")
		if r.Success || r.Reason != ReasonConfig {
			t.Errorf("no socket: %+v", r)
		}
		t.Skip("no ICMP socket here:", err)
	} else {
		_ = c.Close()
	}
	if r := p.Run(context.Background(), ping, "127.0.0.1"); !r.Success {
		t.Errorf("ping 127.0.0.1: %+v", r)
	}
}

func TestEchoChecksum(t *testing.T) {
	b := echoRequest(false, 0x1234, 1)
	if checksum(b) != 0 {
		t.Error("a request's checksum checks out to zero")
	}
	reply := append([]byte{}, b...)
	reply[0] = icmpEchoReply4
	if !isReply(reply, false, 0x1234, 1, false) || isReply(reply, false, 0x1235, 1, false) || !isReply(reply, false, 0x9999, 1, true) {
		t.Error("matching replies")
	}
	withHeader := append(make([]byte, 20), reply...)
	withHeader[0] = 0x45
	if !isReply(withHeader, false, 0x1234, 1, true) {
		t.Error("an IPv4 header in front is skipped")
	}
}
