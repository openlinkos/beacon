package vault

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/openlinkos/beacon/internal/store"
)

// upstream is an HTTPS service that answers with what it was asked and with, and the vault told that
// secrets may go there.
func (e *env) upstream(answer func(w http.ResponseWriter, r *http.Request, body string)) *httptest.Server {
	e.t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if answer != nil {
			answer(w, r, string(b))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"method": r.Method, "url": r.URL.RequestURI(), "body": string(b), "headers": r.Header})
	}))
	e.t.Cleanup(srv.Close)
	e.v.http = srv.Client()
	e.v.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	e.v.UpdateSettings([]string{strings.TrimPrefix(srv.URL, "https://")}, false, "", nil)
	return srv
}

func (e *env) api(endpoint, secret string, in API) Item {
	e.t.Helper()
	c := e.collection("Services")
	in.Endpoint, in.Secret = &endpoint, &secret
	it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("Upstream"), CollectionIDs: &[]string{c.ID}, Content: Content{API: &in}})
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

// entriesOf are the entries of the audit log about target, oldest first.
func (e *env) entriesOf(target string) (out []store.AuditEntry) {
	e.t.Helper()
	es, _, err := e.db.AuditQuery(store.AuditFilter{Target: target, Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	for i := len(es) - 1; i >= 0; i-- {
		out = append(out, es[i])
	}
	return out
}

func TestUseMethodsAndHeaders(t *testing.T) {
	e := newEnv(t)
	const secret = "sk-live-0123456789"
	sent := ""
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, _ string) {
		sent = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Link", `<https://x.example.com/2>; rel="next"`)
		w.Header().Set("X-RateLimit-Remaining", "41")
		w.Header().Set("Set-Cookie", "session=1")
		w.Header().Set("X-Internal", "no")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-Trace"))
	})
	it := e.api(srv.URL+"/v1", secret, API{Methods: []string{"post", "DELETE", "POST"}})
	if m := it.Summary.Methods; len(m) != 2 || m[0] != "POST" || m[1] != "DELETE" {
		t.Fatalf("methods: %v", m)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})

	res, err := e.v.Use(WithRun(e.ctx, "g1/d1", "add the record"), e.agent, "mcp", it.ID,
		UseInput{Method: "post", Path: "/zones", Query: "a=1", Headers: map[string]string{"X-Trace": "t1"}, Body: "{}"})
	if err != nil || res.Status != 202 || res.Body != "POST /v1/zones?a=1 t1" || sent != "Bearer "+secret {
		t.Fatalf("use: %+v %v, sent %q", res, err, sent)
	}
	if h := res.Headers; h["Link"] != `<https://x.example.com/2>; rel="next"` || h["X-Ratelimit-Remaining"] != "41" ||
		h["Content-Type"] != "text/plain" || h["Set-Cookie"] != "" || h["X-Internal"] != "" {
		t.Errorf("headers: %v", h)
	}
	var said []string
	for _, a := range e.entriesOf(it.ID) {
		if strings.HasPrefix(a.Action, "vault.item.use") {
			said = append(said, a.Action+" "+a.Detail)
			if a.Run != "g1/d1" || a.Reason != "add the record" {
				t.Errorf("%s for run %q, reason %q", a.Action, a.Run, a.Reason)
			}
		}
		if strings.Contains(a.Detail, secret) {
			t.Errorf("%s says the secret", a.Action)
		}
	}
	if want := "vault.item.use POST " + srv.URL + "/v1/zones\nvault.item.use_result POST " + srv.URL + "/v1/zones: 202"; strings.Join(said, "\n") != want {
		t.Errorf("records:\n%s\nwant\n%s", strings.Join(said, "\n"), want)
	}

	for what, in := range map[string]UseInput{
		"a method the item does not allow": {Method: "PUT"},
		"a method that is none":            {Method: "TRACE"},
		"a login's address":                {URI: srv.URL},
		"a body with GET":                  {Body: "x"},
		"another host":                     {Headers: map[string]string{"Host": "evil.example.com"}},
		"the secret's own header":          {Headers: map[string]string{"authorization": "Bearer x"}},
		"another method behind the first":  {Headers: map[string]string{"x-http-method-override": "DELETE"}},
		"the same as CGI reads it":         {Headers: map[string]string{"X_HTTP_Method_Override": "DELETE"}},
		"the same with dots":               {Headers: map[string]string{"X.Http.Method": "DELETE"}},
		"another method in the query":      {Query: "a=1&_method=DELETE"},
		"the same, escaped":                {Query: "a=1;%5Fmethod[]=DELETE"},
		"the same, as PHP reads it":        {Query: "+.method=DELETE"},
		"another method in a form":         {Method: "POST", Body: "_method=DELETE", ContentType: "application/x-www-form-urlencoded"},
		"another method in JSON":           {Method: "POST", Body: `{"a": 1, "_METHOD": "DELETE"}`, ContentType: "application/json"},
		"another method in parts":          {Method: "POST", Body: "--b\r\nContent-Disposition: form-data; name=\"_method\"\r\n\r\nDELETE\r\n--b--", ContentType: "multipart/form-data; boundary=b"},
		"another address behind the first": {Headers: map[string]string{"X-Original-URL": "/admin"}},
		"another way of framing":           {Headers: map[string]string{"Transfer-Encoding": "chunked"}},
		"the same as CGI reads it, framed": {Headers: map[string]string{"transfer_encoding": "chunked"}},
		"a compressed request":             {Headers: map[string]string{"Content-Encoding": "gzip"}},
		"the same with another sign":       {Headers: map[string]string{"content_encoding": "br"}},
		"a compressed answer":              {Headers: map[string]string{"accept-encoding": "br"}},
		"an answer in another charset":     {Headers: map[string]string{"Accept-Charset": "UTF-16BE"}},
		"the same with Accept":             {Headers: map[string]string{"accept": `text/plain;q=1; charset="UTF-16BE"`}},
		"an answer as a difference":        {Headers: map[string]string{"A-IM": "vcdiff"}},
		"a part of the answer":             {Headers: map[string]string{"Range": "bytes=0-3"}},
		"a line break in a header":         {Headers: map[string]string{"X-A": "b\r\nHost: evil.example.com"}},
		"a proxy":                          {Headers: map[string]string{"X-Forwarded-Host": "evil.example.com"}},
		"out of the endpoint":              {Path: "/../admin"},
		"out of it, escaped":               {Path: "/%2e%2e/admin"},
		"out of it, in one segment":        {Path: "/x%2f..%2f..%2fadmin"},
		"out of it, with a parameter":      {Path: "/..;/admin"},
		"out of it, escaped twice":         {Path: "/%252e%252e/admin"},
		"out of it, escaped in part twice": {Path: "/%25%32e%2e/admin"},
		"out of it, in more bytes":         {Path: "/%c0%ae%c0%ae/admin"},
	} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for what, in := range map[string]UseInput{
		"a text about the field":     {Method: "POST", Body: `{"text": "a&_method=b"}`},
		"UTF-8 asked for":            {Headers: map[string]string{"Accept": "application/json; charset=utf-8, */*"}},
		"an escaped sign and letter": {Path: "/a%20b/%C3%A9"},
	} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	// a change keeps the methods it does not name, and an empty list takes them away
	it, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Content: Content{API: &API{HeaderName: s("X-Key")}}})
	if err != nil || len(it.Summary.Methods) != 2 {
		t.Fatalf("after another change: %+v %v", it.Summary, err)
	}
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Headers: map[string]string{"x_key": "mine"}}); !errors.Is(err, ErrInput) {
		t.Errorf("the secret's header set by the caller: %v", err)
	}
	it, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Content: Content{API: &API{Methods: []string{}}}})
	if err != nil || it.Summary.Methods != nil {
		t.Fatalf("methods taken away: %+v %v", it.Summary, err)
	}
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Method: "POST"}); !errors.Is(err, ErrInput) {
		t.Errorf("a method taken away: %v", err)
	}
}

func TestUseALoginWithHTTPBasic(t *testing.T) {
	e := newEnv(t)
	var user, password, path string
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, _ string) {
		user, password, _ = r.BasicAuth()
		path = r.URL.RequestURI()
	})
	ops := e.collection("Ops")
	login := func(name string, uris ...URI) Item {
		it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s(name), CollectionIDs: &[]string{ops.ID},
			Content: Content{Login: &Login{Username: s("app"), Password: s("Correct-Horse-9"), URIs: uris}}})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	it := login("Registry", URI{URI: "http://plain.example.com"}, URI{URI: srv.URL + "/ui/login"}, URI{URI: "https://other.example.com"})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{CollectionID: ops.ID})
	res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Method: "POST", Path: "/v2/_catalog", Body: "x"})
	if err != nil || res.Status != 200 || path != "/v2/_catalog" || user != "app" || password != "Correct-Horse-9" {
		t.Fatalf("a login used: %+v %v, %s as %s with %s", res, err, path, user, password)
	}
	for what, in := range map[string]UseInput{
		"another address":            {URI: "https://evil.example.com"},
		"an address without TLS":     {URI: "http://plain.example.com"},
		"one the settings leave out": {URI: "https://other.example.com"},
	} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, none := range []Item{login("No address"), login("Never", URI{URI: srv.URL, Match: "never"}), login("Plain", URI{URI: "http://plain.example.com"})} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", none.ID, UseInput{}); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "run_command") {
			t.Errorf("%s: %v", none.Name, err)
		}
	}
}

// TestUseKeepsToPublicAddresses: a name that resolves to this host's own network gets no secret, unless an
// owner listed it.
func TestUseKeepsToPublicAddresses(t *testing.T) {
	e := newEnv(t)
	asked := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	port := srv.URL[strings.LastIndexByte(srv.URL, ':'):]
	// the names below resolve to the loopback address without a server for names: numbers a resolver reads as one
	for _, host := range []string{"127.1", "2130706433", "0x7f.1"} {
		it := e.api("https://"+host+port, "sk-live-0123456789", API{})
		_, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{})
		if asked || err == nil {
			t.Fatalf("%s was asked: %v", host, err)
		}
		if errors.Is(err, ErrInput) && !strings.Contains(err.Error(), "private") {
			t.Errorf("%s: %v", host, err)
		}
	}
	dial := e.v.http.Transport.(*http.Transport).DialContext
	if c, err := dial(e.ctx, "tcp", "localhost"+port); !errors.Is(err, errPrivateAddress) {
		if err == nil {
			_ = c.Close()
		}
		t.Errorf("a name for the loopback address: %v", err)
	}
	e.v.UpdateSettings([]string{"localhost" + port}, false, "", nil)
	c, err := dial(e.ctx, "tcp", "localhost"+port)
	if err != nil {
		t.Fatalf("a host an owner listed: %v", err)
	}
	_ = c.Close()

	for ip, public := range map[string]bool{"203.0.113.9": true, "2606:4700::1111": true, "64:ff9b::101:101": true, "10.1.2.3": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "0.1.2.3": false, "::ffff:127.0.0.1": false, "64:ff9b::a9fe:a9fe": false, "2002:7f00:1::": false, "fd00::1": false,
		"fe80::1%en0": false, "::1": false, "::7f00:1": false, "224.0.0.1": false, "255.255.255.255": false, "198.18.0.1": false} {
		if publicAddress(netip.MustParseAddr(ip)) != public {
			t.Errorf("%s: public %v", ip, !public)
		}
	}
}

// TestUseKeepsToTheMatchOfALogin: the password goes only where the login's own address is matched.
func TestUseKeepsToTheMatchOfALogin(t *testing.T) {
	e := newEnv(t)
	sent := ""
	srv := e.upstream(func(_ http.ResponseWriter, r *http.Request, _ string) {
		if _, _, ok := r.BasicAuth(); ok {
			sent = r.URL.RequestURI()
		}
	})
	ops := e.collection("Ops")
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{CollectionID: ops.ID})
	for _, c := range []struct {
		uris []URI
		in   UseInput
		want string // where it goes; empty: refused
	}{
		{[]URI{{URI: srv.URL + "/team/", Match: "exact"}}, UseInput{}, "/team/"},
		{[]URI{{URI: srv.URL + "/team/", Match: "exact"}}, UseInput{Path: "/team/"}, "/team/"},
		{[]URI{{URI: srv.URL + "/team/", Match: "exact"}}, UseInput{Path: "/team/x"}, ""},
		{[]URI{{URI: srv.URL + "/team/", Match: "exact"}}, UseInput{Path: "/team/", Query: "a=1"}, ""},
		{[]URI{{URI: srv.URL + "/team/", Match: "exact"}}, UseInput{Path: "/attacker/log"}, ""},
		{[]URI{{URI: srv.URL + "/team/?a=1", Match: "exact"}}, UseInput{}, "/team/?a=1"},
		{[]URI{{URI: srv.URL, Match: "exact"}}, UseInput{}, "/"},
		{[]URI{{URI: srv.URL + "/team/", Match: "starts_with"}}, UseInput{Path: "/team/x", Query: "a=1"}, "/team/x?a=1"},
		{[]URI{{URI: srv.URL + "/team/", Match: "starts_with"}}, UseInput{}, "/team/"},
		{[]URI{{URI: srv.URL + "/team/", Match: "starts_with"}}, UseInput{Path: "/attacker/log"}, ""},
		{[]URI{{URI: srv.URL + "/team/", Match: "starts_with"}}, UseInput{Path: "/Team/x"}, ""},
		{[]URI{{URI: srv.URL + "/a", Match: "exact"}, {URI: srv.URL + "/b/", Match: "starts_with"}}, UseInput{Path: "/b/c"}, "/b/c"},
		{[]URI{{URI: srv.URL + "/a", Match: "exact"}, {URI: srv.URL + "/a"}}, UseInput{Path: "/x"}, "/x"},
		{[]URI{{URI: srv.URL + "/a", Match: "host"}}, UseInput{Path: "/x"}, "/x"},
		{[]URI{{URI: srv.URL + "/a", Match: "exact"}, {URI: srv.URL + "/x", Match: "never"}}, UseInput{Path: "/x"}, ""},
	} {
		sent = ""
		it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Shared host"), CollectionIDs: &[]string{ops.ID},
			Content: Content{Login: &Login{Username: s("app"), Password: s("Correct-Horse-9"), URIs: c.uris}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.v.Use(e.ctx, e.agent, "mcp", it.ID, c.in)
		if sent != c.want || (c.want == "") != errors.Is(err, ErrInput) {
			t.Errorf("%+v asked for %+v: sent to %q, want %q: %v", c.uris, c.in, sent, c.want, err)
		}
	}
}

// TestUseWithholdsTheSecret: an answer that holds the secret, in the body or in a header, as it is or encoded, is
// its status and a note.
func TestUseWithholdsTheSecret(t *testing.T) {
	e := newEnv(t)
	const secret = `wJalr/XUtn"FEMI!K7MDENG`
	body, link := "", ""
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "text/plain")
		if link != "" {
			w.Header().Set("Link", link)
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, body)
	})
	for what, form := range map[string]string{
		"as it is":                              "bad key " + secret,
		"with HTTP Basic":                       "",
		"JSON as PHP's json_encode writes it":   `{"error":"bad key ` + strings.NewReplacer(`"`, `\"`, `/`, `\/`).Replace(secret) + `"}`,
		"HTML as Python, PHP and Jinja do":      `<p>bad key ` + strings.NewReplacer(`"`, `&quot;`).Replace(secret) + `</p>`,
		"a URL as JavaScript and curl write it": `/login?key=` + strings.NewReplacer(`"`, `%22`, `/`, `%2F`).Replace(secret),
		"in base64":                             base64.StdEncoding.EncodeToString([]byte(secret)),
		"in a header":                           "",
	} {
		body, link = form, ""
		it := e.api(srv.URL, secret, API{})
		switch what {
		case "in a header":
			link = `<https://x.example.com/2?key=` + url.QueryEscape(secret) + `>; rel="next"`
		case "with HTTP Basic":
			body = "Basic " + base64.StdEncoding.EncodeToString([]byte("app:"+secret))
			var err error
			if it, err = e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Registry"), CollectionIDs: &it.CollectionIDs,
				Content: Content{Login: &Login{Username: s("app"), Password: s(secret), URIs: []URI{{URI: srv.URL}}}}}); err != nil {
				t.Fatal(err)
			}
		}
		res, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{})
		if want := (UseResult{Status: http.StatusForbidden, Note: noteReflected}); err != nil || !reflect.DeepEqual(res, want) {
			t.Errorf("%s: %+v %v", what, res, err)
		}
	}
}

// TestUseStopsAtTheFirstReflectedAnswer: one answer with the secret, whoever got it, and nobody who may not read the item
// uses it in a request until whoever may manage it resumes that. Who may read it goes on, and gets no such answer either.
func TestUseStopsAtTheFirstReflectedAnswer(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	const secret = `wJalr/XUtn"FEMI!K7MDENG`
	var body atomic.Value
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, body.Load().(string))
	})
	e.v.UpdateSettings([]string{strings.TrimPrefix(srv.URL, "https://")}, false, "en", bot)
	it := e.api(srv.URL+"/me", secret, API{})
	seen := e.collection("Seen without secrets", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	it, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, CollectionIDs: &[]string{it.CollectionIDs[0], seen.ID}})
	if err != nil {
		t.Fatal(err)
	}
	reader, manager, second := e.bot("reader", "alice", "operator"), e.bot("manager", "alice", "operator"), e.bot("second", "alice", "operator")
	for agent, mode := range map[string]string{"duty-agent": ModeUse, "second": ModeUse, "reader": ModeRead, "manager": ModeManage} {
		e.give(e.alice, agent, mode, GrantInput{ItemID: it.ID, Until: e.clock().Add(20 * 24 * time.Hour)})
	}
	use := func(p store.Principal) (string, error) {
		res, err := e.v.Use(e.ctx, p, "mcp", it.ID, UseInput{Path: "/x"})
		return res.Body + res.Note, err
	}
	stopped := func(when string) {
		t.Helper()
		body.Store("fine")
		for _, p := range []store.Principal{e.agent, second, e.bob} {
			said, err := use(p)
			if !errors.Is(err, ErrReflected) || said != "" || !strings.Contains(err.Error(), "may manage") || !strings.Contains(err.Error(), "resume") {
				t.Errorf("%s, %s: %q %v", when, p.Name(), said, err)
			}
		}
		for _, p := range []store.Principal{e.alice, reader, manager} {
			if said, err := use(p); err != nil || said != "fine" {
				t.Errorf("%s, %s, who may read it: %q %v", when, p.Name(), said, err)
			}
		}
		for _, p := range []store.Principal{e.alice, e.agent} {
			if got, err := e.v.Get(p, it.ID); err != nil || got.UseSuspendedAt.IsZero() {
				t.Errorf("%s, the item says nothing to %s: %v", when, p.Name(), err)
			}
		}
	}
	body.Store("your key is " + secret)
	if said, err := use(e.agent); err != nil || said != noteReflected {
		t.Fatalf("the first: %q %v", said, err)
	}
	stopped("after the first")
	e.advance(10 * 24 * time.Hour)
	stopped("ten days later")
	if _, err := use(e.agent); err == nil || !strings.Contains(err.Error(), "/api/v1/vault/items/"+it.ID+"/use/resume") {
		t.Errorf("an agent does not hear how it is resumed: %v", err)
	}

	for _, p := range []store.Principal{e.agent, second, reader, e.bob} {
		if _, err := e.v.ResumeUse(e.ctx, p, "api", it.ID); !errors.Is(err, ErrDenied) {
			t.Errorf("resumed by %s: %v", p.Name(), err)
		}
	}
	if _, err := e.v.ResumeUse(e.ctx, e.carol, "console", it.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("resumed by who does not see it: %v", err)
	}
	stopped("after those who may not")
	for _, p := range []store.Principal{manager, e.alice} {
		for range 2 { // the second time there is nothing to resume
			if got, err := e.v.ResumeUse(e.ctx, p, "api", it.ID); err != nil || !got.UseSuspendedAt.IsZero() {
				t.Fatalf("resumed by %s: %+v %v", p.Name(), got, err)
			}
		}
		body.Store("fine")
		for _, p := range []store.Principal{e.agent, second, e.bob} {
			if said, err := use(p); err != nil || said != "fine" {
				t.Errorf("%s, once it is resumed: %q %v", p.Name(), said, err)
			}
		}
		// an answer to who may read it stops the others as much: the service gives the secret back
		body.Store("your key is " + secret)
		for range 2 {
			if said, err := use(reader); err != nil || said != noteReflected {
				t.Errorf("the answer to a reader: %q %v", said, err)
			}
		}
		stopped("after a reader's")
	}
	var said []string
	for _, a := range e.entriesOf(it.ID) {
		if a.Action == "vault.item.use_reflected" || a.Action == "vault.item.use_resumed" {
			said = append(said, strings.TrimSpace(strings.TrimPrefix(a.Action, "vault.item.use_")+" "+a.Actor+" "+a.Detail))
		}
	}
	at := " GET " + srv.URL + "/me/x"
	if want := []string{"reflected alice / duty-agent" + at, "resumed alice / manager", "reflected alice / reader" + at, "reflected alice / reader" + at,
		"resumed alice", "reflected alice / reader" + at, "reflected alice / reader" + at}; !slices.Equal(said, want) {
		t.Errorf("recorded:\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
	if chat := strings.Join(bot.lines(), "\n"); strings.Count(chat, "resumed the use of vault item") != 2 {
		t.Errorf("the chat was told: %s", chat)
	}
}

// TestUseStopsThoughTheCredentialEnded: an agent that gives up its token while its request is made hides no answer.
func TestUseStopsThoughTheCredentialEnded(t *testing.T) {
	e := newEnv(t)
	const secret = "sk-live-Zq8vN4tR7wXc2LpD6hJm"
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, body string) {
		if err := e.db.RevokeToken(e.agent.Token); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, body)
	})
	it := e.api(srv.URL, secret, API{Method: s("POST")})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	if res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Body: "is it " + secret}); err != nil || res.Note != noteReflected || res.Body != "" {
		t.Errorf("the answer: %+v %v", res, err)
	}
	if got, err := e.v.Get(e.alice, it.ID); err != nil || got.UseSuspendedAt.IsZero() {
		t.Errorf("the item is used on: %v", err)
	}
	if got := e.audited("vault.item.use_reflected"); !slices.Equal(got, []string{it.ID}) {
		t.Errorf("recorded: %v", got)
	}
}

// TestRecordOfUseSaysNoGuess: what an agent sends with a secret it may not read is on record as it wrote it, the right
// guess among the others, in the item's history, the log and the chat; and it stops nothing, since the service says none
// of it back.
func TestRecordOfUseSaysNoGuess(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	const secret, earlier = "Quarry-13377-Saffron-Ledger", "Quarry-13376-Saffron-Ledger"
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) { // an honest service that repeats nothing
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "not found")
	})
	e.v.UpdateSettings([]string{strings.TrimPrefix(srv.URL, "https://")}, false, "en", bot)
	it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Upstream"), CollectionIDs: &[]string{e.collection("Services").ID}, Content: Content{
		Login: &Login{Username: s("app"), Password: s(earlier), URIs: []URI{{URI: srv.URL}}}, Fields: []Field{{Name: "PIN", Type: FieldHidden, Value: s("Hidden-Value-01")}}}})
	if err != nil {
		t.Fatal(err)
	}
	if it, err = e.v.SetPassword(e.ctx, e.alice, "console", it.ID, secret, it.Revision); err != nil {
		t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	encoded := base64.RawURLEncoding.EncodeToString([]byte("app:" + secret))
	for _, path := range []string{
		"/Quarry-13375-Saffron-Ledger/" + earlier + "/" + secret + "/Quarry-13378-Saffron-Ledger",
		"/" + strings.ToLower(secret) + "/Hidden-Value-00/Hidden-Value-01/" + encoded,
		"/" + hex.EncodeToString([]byte(secret)),
	} {
		why := "tries " + path[1:min(len(path), 200)]
		ctx := WithRun(e.ctx, "g1/d1", why)
		res, err := e.v.Use(ctx, e.agent, "mcp", it.ID, UseInput{Path: path, Query: "q=" + secret, Headers: map[string]string{"X-Guess": secret}})
		if err != nil || res.Status != http.StatusNotFound || res.Body != "not found" {
			t.Fatalf("%s: %+v %v", path, res, err)
		}
		for who, p := range map[string]store.Principal{"the agent": e.agent, "alice": e.alice} {
			log, err := e.v.History(p, it.ID, 2)
			if err != nil || len(log) != 2 || log[0].Detail != "GET "+srv.URL+path+": 404" || log[1].Detail != "GET "+srv.URL+path || log[0].Reason != why || log[1].Reason != why {
				t.Errorf("%s reads for %s:\n%+v %v", who, path, log, err)
			}
		}
		// one it does not send says no more
		if _, err := e.v.Use(ctx, e.agent, "mcp", it.ID, UseInput{Path: path + "/../" + secret}); !errors.Is(err, ErrInput) || strings.Contains(err.Error(), "[secret") {
			t.Errorf("a refusal: %v", err)
		}
	}
	for _, a := range e.entriesOf(it.ID) {
		if strings.Contains(a.Detail+a.Reason, "[secret") || a.Action == "vault.item.use_reflected" {
			t.Errorf("on record: %+v", a)
		}
	}
	if chat := strings.Join(bot.lines(), "\n"); !strings.Contains(chat, "used vault item Upstream in a request") || strings.Contains(chat, "[secret") {
		t.Errorf("the chat was told: %s", chat)
	}
	if got, err := e.v.Get(e.alice, it.ID); err != nil || !got.UseSuspendedAt.IsZero() {
		t.Errorf("suspended by what the caller sent: %v", err)
	}
}

// TestDictionaryStopsAtTheFirstAnswer: with a service that says a body back, a long list of guesses in a few bodies leads
// to the one body the secret is in and no further, whichever agent goes on.
func TestDictionaryStopsAtTheFirstAnswer(t *testing.T) {
	e := newEnv(t)
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, body string) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, body)
	})
	const secret, batch = "Quarry-013377-Saffron", 2500
	it := e.api(srv.URL, secret, API{Methods: []string{"POST"}})
	agents := []store.Principal{e.agent, e.bot("second", "alice", "operator")}
	for _, name := range []string{"duty-agent", "second"} {
		e.give(e.alice, name, ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(20 * 24 * time.Hour)})
	}
	ask := func(p store.Principal, from, n int) (UseResult, error) {
		var guesses []string
		for i := range n {
			guesses = append(guesses, fmt.Sprintf("Quarry-%06d-Saffron", from+i))
		}
		return e.v.Use(e.ctx, p, "mcp", it.ID, UseInput{Method: "POST", Path: "/echo", Body: strings.Join(guesses, "\n")})
	}
	hit := -1
	for from := 0; from < 10*batch && hit < 0; from += batch {
		res, err := ask(agents[0], from, batch)
		if err != nil {
			t.Fatal(err)
		}
		if res.Note == noteReflected {
			hit = from
		}
	}
	if hit != 5*batch {
		t.Fatalf("withheld at %d", hit)
	}
	for range 3 {
		for _, p := range agents {
			for _, half := range []int{hit, hit + batch/2} {
				if res, err := ask(p, half, batch/2); !errors.Is(err, ErrReflected) || !reflect.DeepEqual(res, UseResult{}) {
					t.Errorf("%s goes on: %d characters, %q, %v", p.Name(), len(res.Body), res.Note, err)
				}
			}
		}
		e.advance(25 * time.Hour)
	}
	if n := len(e.audited("vault.item.use_reflected")); n != 1 {
		t.Errorf("%d answers held the secret", n)
	}
}

// TestUseRefusesAWeakSecret: one that is easily guessed is used by who may read it alone.
func TestUseRefusesAWeakSecret(t *testing.T) {
	e := newEnv(t)
	asked := 0
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) {
		asked++
		w.Header().Set("Content-Type", "text/plain")
	})
	reader := e.bot("reader", "alice", "operator")
	for secret, weak := range map[string]bool{"Summer2024": true, "upstream-2026": true, "11111111111111": true, "k9Zq4vN": true,
		"k9Zq4vN7Lx": false, "correct-horse-battery-staple": false, "550e8400-e29b-41d4-a716-446655440000": false} {
		it := e.api(srv.URL, secret, API{})
		e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
		e.give(e.alice, "reader", ModeRead, GrantInput{ItemID: it.ID})
		asked = 0
		want := error(nil)
		if weak {
			want = ErrTooWeak
		}
		if tooShort(secret) {
			want = ErrTooShort
		}
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{}); !errors.Is(err, want) || asked != map[bool]int{false: 1}[weak] {
			t.Errorf("%q, asked %d times: %v", secret, asked, err)
		}
		if _, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{}); err != nil {
			t.Errorf("%q used by who reads it: %v", secret, err)
		}
		if _, err := e.v.Use(e.ctx, reader, "mcp", it.ID, UseInput{}); tooShort(secret) != errors.Is(err, ErrTooShort) || err != nil && !tooShort(secret) {
			t.Errorf("%q used by an agent that may read it: %v", secret, err)
		}
	}
}

// TestUseAnswersNoGuess: an agent that chooses what a service gives back learns nothing from a value that is nearly the
// secret, wherever the answer is cut, and of one whole guess at most, however many it sends at once.
func TestUseAnswersNoGuess(t *testing.T) {
	e := newEnv(t)
	const secret = "sk-live-Zq8vN4tR7wXc2LpD6hJm"
	stored := map[string]string{}
	var mu sync.Mutex
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, _ string) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, stored[r.URL.Path])
	})
	it := e.api(srv.URL, secret, API{})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(24 * time.Hour)})
	ask := func(text string) (UseResult, error) {
		e.advance(time.Second)
		mu.Lock()
		stored["/"] = text
		mu.Unlock()
		return e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Path: "/"})
	}
	for what, form := range map[string]string{"as it is": secret, "in hexadecimal": hex.EncodeToString([]byte(secret)), "in base64": base64.RawStdEncoding.EncodeToString([]byte(secret))} {
		for _, guess := range []string{form[:1], form[:2], form[:12], form[:len(form)-1]} {
			for _, before := range []int{0, 100, maxUseBody - len(guess) - 1, maxUseBody - len(guess), maxUseBody + 1 - len(guess), maxUseBody - 1, maxUseBody} {
				for _, after := range []string{"", "tail", strings.Repeat(".", 1000)} {
					text := strings.Repeat(".", before) + guess + after
					res, err := ask(text)
					want := UseResult{Status: 200, ContentType: "text/plain", Headers: map[string]string{"Content-Type": "text/plain"},
						Body: text[:min(len(text), maxUseBody)], Truncated: len(text) > maxUseBody}
					if err != nil || !reflect.DeepEqual(res, want) {
						t.Fatalf("%s, %d of its characters after %d others and before %d: %d came back, truncated %v, %q, %v", what, len(guess), before, len(after),
							len(res.Body), res.Truncated, res.Note, err)
					}
				}
			}
		}
	}
	// the secret itself where the answer is cut
	if res, err := ask(strings.Repeat(".", maxUseBody-1) + secret + "..."); err != nil || res.Body != "" || res.Note != noteReflected {
		t.Errorf("across the cut: %d characters, %v", len(res.Body), err)
	}
	if _, err := e.v.ResumeUse(e.ctx, e.alice, "console", it.ID); err != nil {
		t.Fatal(err)
	}

	var told, refused atomic.Int32
	var wg sync.WaitGroup
	arrived := make(chan struct{}, 20)
	release := make(chan struct{})
	e.v.http.Transport = waiting{e.v.http.Transport, arrived, release}
	mu.Lock()
	stored["/"] = "is it " + secret + "?"
	mu.Unlock()
	for range 20 {
		wg.Go(func() {
			res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Path: "/"})
			switch {
			case errors.Is(err, ErrReflected):
				refused.Add(1)
			case err == nil && res.Note == noteReflected:
				told.Add(1)
			}
		})
	}
	for range 20 {
		<-arrived
	}
	close(release)
	wg.Wait()
	if told.Load() != 1 || refused.Load() != 19 {
		t.Errorf("of 20 guesses sent at once %d were confirmed and %d refused", told.Load(), refused.Load())
	}
}

// waiting sends its requests all at once.
type waiting struct {
	http.RoundTripper
	arrived chan struct{}
	release chan struct{}
}

func (w waiting) RoundTrip(r *http.Request) (*http.Response, error) {
	w.arrived <- struct{}{}
	<-w.release
	return w.RoundTripper.RoundTrip(r)
}

// TestUseLooksForWhatItSentAlone: a guess at a hidden field, an earlier password or a TOTP secret comes back as it was
// written, however easily it is guessed, for the request had none of them. The password it had is withheld, and its form
// in HTTP Basic.
func TestUseLooksForWhatItSentAlone(t *testing.T) {
	e := newEnv(t)
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, body string) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("X-Request-Id", body)
		_, _ = io.WriteString(w, body)
	})
	const earlier, now, pin, totp = "Summer2024", "k9Zq4vN7LxW2pT8r", "20241225", "JBSWY3DPEHPK3PXP"
	fields := []Field{{Name: "Recovery PIN", Type: FieldHidden, Value: s(pin)}}
	login, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Upstream"), CollectionIDs: &[]string{e.collection("Services").ID}, Content: Content{
		Login: &Login{Username: s("app"), Password: s(earlier), TOTP: s(totp), URIs: []URI{{URI: srv.URL}}}, Fields: fields}})
	if err != nil {
		t.Fatal(err)
	}
	if login, err = e.v.SetPassword(e.ctx, e.alice, "console", login.ID, now, login.Revision); err != nil {
		t.Fatal(err)
	}
	api := e.api(srv.URL, now, API{Methods: []string{"POST"}})
	if api, err = e.v.UpdateItem(e.ctx, e.alice, "console", api.ID, ItemInput{Revision: api.Revision, Content: Content{Fields: fields}}); err != nil {
		t.Fatal(err)
	}
	for _, it := range []Item{login, api} {
		e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
		for _, guess := range []string{"Winter2023", earlier, "Autumn2024", "20241224", pin, totp, strings.Join([]string{earlier, pin, totp}, " ")} {
			res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Method: "POST", Body: guess})
			if err != nil || res.Body != guess || res.Headers["X-Request-Id"] != guess || res.Note != "" {
				t.Errorf("%s, a guess of %q: %+v %v", it.Name, guess, res, err)
			}
		}
		if got, err := e.v.Get(e.alice, it.ID); err != nil || !got.UseSuspendedAt.IsZero() {
			t.Errorf("%s is locked by guesses at what was not sent: %v", it.Name, err)
		}
	}
	sent := map[string]Item{now: api, "it is " + now: login, base64.StdEncoding.EncodeToString([]byte("app:" + now)): login}
	for text, it := range sent {
		if _, err := e.v.ResumeUse(e.ctx, e.alice, "console", it.ID); err != nil {
			t.Fatal(err)
		}
		if res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Method: "POST", Body: text}); err != nil || !reflect.DeepEqual(res, UseResult{Status: 200, Note: noteReflected}) {
			t.Errorf("%s, %q, which was sent: %+v %v", it.Name, text, res, err)
		}
		if got, err := e.v.Get(e.alice, it.ID); err != nil || got.UseSuspendedAt.IsZero() {
			t.Errorf("%s is not locked by %q: %v", it.Name, text, err)
		}
	}
}

// TestUseRefusesAShortSecret: whoever may not see it could try them all.
func TestUseRefusesAShortSecret(t *testing.T) {
	e := newEnv(t)
	asked := false
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, body string) {
		asked = true
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, r.Header.Get("X-Key")+body)
	})
	viewer := e.collection("Seen without secrets", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	for _, secret := range []string{"k9z", "4821", "1234567", " 12345 "} {
		it := e.api(srv.URL, secret, API{HeaderName: s("X-Key"), Method: s("POST")})
		if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, CollectionIDs: &[]string{it.CollectionIDs[0], viewer.ID}}); err != nil {
			t.Fatal(err)
		}
		e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
		for _, p := range []store.Principal{e.agent, e.bob} {
			if res, err := e.v.Use(e.ctx, p, "mcp", it.ID, UseInput{Body: "0000\n4821\n9999"}); !errors.Is(err, ErrTooShort) || asked {
				t.Errorf("%q used by %s: %+v %v, asked %v", secret, p.Name(), res, err, asked)
			}
		}
		if _, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{}); err != nil {
			t.Errorf("%q used by who reads it: %v", secret, err)
		}
		asked = false
	}
	// a short value beside the secret is not looked for either (TestUseLooksForWhatItSentAlone)
	long := e.api(srv.URL, "sk-live-0123456789", API{HeaderName: s("X-Other"), Method: s("POST")})
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", long.ID, ItemInput{Revision: long.Revision, Content: Content{Fields: []Field{{Name: "PIN", Type: FieldHidden, Value: s("4821")}}}}); err != nil {
		t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: long.ID})
	if res, err := e.v.Use(e.ctx, e.agent, "mcp", long.ID, UseInput{Body: "0000\n4821\n9999"}); err != nil || res.Body != "0000\n4821\n9999" {
		t.Errorf("a guess at a hidden field: %+v %v", res, err)
	}
}

// TestUseHonoursAReprompt: an item that asks for its reader's password each time is not used without it.
func TestUseHonoursAReprompt(t *testing.T) {
	e := newEnv(t)
	it := e.api(e.upstream(nil).URL, "sk-live-0123456789", API{})
	on := true
	it, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Reprompt: &on})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{}); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "asks for your password") {
		t.Errorf("a person: %v", err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{}); err != nil {
		t.Errorf("an agent its manager let use it: %v", err)
	}
}

// TestUseLeavesOutWhatItCannotRead: a text in another encoding than UTF-8, by its header or by its bytes, is not given.
func TestUseLeavesOutWhatItCannotRead(t *testing.T) {
	e := newEnv(t)
	const secret = "sk-live-0123456789"
	var contentType, encoding string
	var body []byte
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", contentType)
		if encoding != "" {
			w.Header().Set("Content-Encoding", encoding)
		}
		_, _ = w.Write(body)
	})
	it := e.api(srv.URL, secret, API{})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	utf16Of := func(order binary.AppendByteOrder, text string) (out []byte) {
		for _, u := range utf16.Encode([]rune(text)) {
			out = order.AppendUint16(out, u)
		}
		return out
	}
	utf32Of := func(order binary.AppendByteOrder, text string) (out []byte) {
		for _, r := range text {
			out = order.AppendUint32(out, uint32(r))
		}
		return out
	}
	const says = "you are Bearer " + secret
	for what, c := range map[string]struct {
		contentType, encoding string
		body                  []byte
	}{
		"UTF-16, said":              {"text/plain;charset=UTF-16BE", "", utf16Of(binary.BigEndian, says)},
		"UTF-16, not said":          {"text/plain", "", utf16Of(binary.LittleEndian, says)},
		"UTF-16 with a mark":        {"text/plain", "", utf16Of(binary.LittleEndian, "\ufeff"+says)},
		"UTF-16 said to be UTF-8":   {"text/plain; charset=utf-8", "", utf16Of(binary.BigEndian, says)},
		"UTF-32, not said":          {"text/plain", "", utf32Of(binary.BigEndian, says)},
		"UTF-32 with a mark":        {"application/json", "", utf32Of(binary.LittleEndian, "\ufeff"+says)},
		"UTF-7":                     {"text/plain; charset=utf-7", "", []byte("you are Bearer +AHM-k-live-0123456789")},
		"a charset it does not say": {`text/plain; charset="utf-16`, "", []byte("x")},
		"Latin-1":                   {"text/plain; charset=iso-8859-1", "", []byte("caf\xe9 " + secret)},
		"compressed":                {"text/plain", "br", []byte("anything")},
	} {
		contentType, encoding, body = c.contentType, c.encoding, c.body
		res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{})
		if err != nil || res.Body != "" || !res.Truncated || res.Note != noteUnread && !strings.HasPrefix(what, "a charset") {
			t.Errorf("%s: %+v %v", what, res, err)
		}
	}
	contentType, encoding, body = "text/plain; charset=ISO-8859-1", "", []byte("café in UTF-8")
	if res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{}); err != nil || res.Body != "café in UTF-8" {
		t.Errorf("a text that is UTF-8 all the same: %+v %v", res, err)
	}
}

func TestGrantsSayWhenTheyWereUsed(t *testing.T) {
	e := newEnv(t)
	srv := e.upstream(func(http.ResponseWriter, *http.Request, string) {})
	it := e.api(srv.URL, "sk-live-0123456789", API{})
	db := e.login(e.alice, "Database", it.CollectionIDs[0])
	onItem := e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	onAll := e.give(e.alice, "duty-agent", ModeRead, GrantInput{CollectionID: it.CollectionIDs[0], Until: e.clock().Add(48 * time.Hour)})
	used := func(id string) time.Time {
		t.Helper()
		gs, err := e.v.Grants(e.alice, GrantFilter{Agent: "duty-agent"})
		if err != nil || len(gs) != 2 {
			t.Fatalf("grants: %+v %v", gs, err)
		}
		for _, g := range gs {
			if g.ID == id {
				return g.LastUsed
			}
		}
		t.Fatal("no such grant")
		return time.Time{}
	}
	if _, err := e.v.List(e.agent, Filter{}); err != nil || !used(onItem.ID).IsZero() || !used(onAll.ID).IsZero() {
		t.Fatalf("a list is no use: %v", err)
	}
	e.advance(time.Hour)
	if _, err := e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{Reason: "x"}); err != nil {
		t.Fatal(err)
	}
	if got := used(onAll.ID); !got.Equal(e.clock()) || !used(onItem.ID).IsZero() {
		t.Errorf("a read by the grant on the collection: %v, the item's %v", got, used(onItem.ID))
	}
	read := e.clock()
	e.advance(time.Hour)
	if _, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{}); err != nil || !used(onAll.ID).Equal(read) {
		t.Errorf("what a person does uses no grant: %v", err)
	}
	if err := e.v.RevokeGrant(e.ctx, e.alice, "console", onAll.ID); err != nil {
		t.Fatal(err)
	}
	_ = e.db.Storage().View(func(tx kvTx) error {
		if tx.Get(grantUsed, []byte(onAll.ID)) != nil {
			t.Error("a revoked grant's last use is kept")
		}
		return nil
	})
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{}); err != nil {
		t.Fatal(err)
	}
	mine, err := e.v.Grants(e.agent, GrantFilter{Agent: "duty-agent"})
	if err != nil || len(mine) != 1 || !mine[0].LastUsed.Equal(e.clock()) {
		t.Errorf("an agent's own grants: %+v %v", mine, err)
	}
	if none, err := e.v.Grants(e.alice, GrantFilter{Agent: "another"}); err != nil || len(none) != 0 {
		t.Errorf("the grants of another agent: %+v %v", none, err)
	}
}

// TestRunAndReasonOnVaultEntries: every entry a request makes says its run and why, and a reason about
// something of one's own is for whoever it is about.
func TestRunAndReasonOnVaultEntries(t *testing.T) {
	e := newEnv(t)
	ctx := WithRun(e.ctx, "g7/d2", "rotate\nthe key")
	mine, err := e.v.CreateItem(ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Bob's"), Content: Content{Notes: s("n")}})
	if err != nil {
		t.Fatal(err)
	}
	es := e.entriesOf(mine.ID)
	if len(es) != 1 || es[0].Run != "g7/d2" || es[0].Reason != "rotate the key" || es[0].Vault != store.VaultPersonal {
		t.Fatalf("the entry: %+v", es)
	}
	if got := e.v.MayRead(e.alice, es); got[0] {
		t.Error("another person reads why something was done in someone's own vault")
	}
	if got := e.v.MayRead(e.bob, es); !got[0] {
		t.Error("its owner does not")
	}
	hist, err := e.v.History(e.bob, mine.ID, 10)
	if err != nil || len(hist) != 1 || hist[0].Run != "g7/d2" || hist[0].Reason != "rotate the key" {
		t.Errorf("the item's activity: %+v %v", hist, err)
	}
	// an agent's reason for a read is the entry's reason too
	c := e.collection("Ops")
	db := e.login(e.alice, "Database", c.ID)
	e.give(e.alice, "duty-agent", ModeRead, GrantInput{ItemID: db.ID})
	if _, err := e.v.Reveal(e.ctx, e.agent, "mcp", db.ID, RevealInput{Reason: "vault run"}); err != nil {
		t.Fatal(err)
	}
	es = e.entriesOf(db.ID)
	if last := es[len(es)-1]; last.Action != "vault.item.read" || last.Detail != "vault run" || last.Reason != "vault run" {
		t.Errorf("the read: %+v", last)
	}
	if _, err := e.db.VerifyAudit(); err != nil {
		t.Error(err)
	}
}
