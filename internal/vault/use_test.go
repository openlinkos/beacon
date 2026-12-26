package vault

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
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
// its status and a note, recorded as such, and after three of them the caller uses the item no more for a day.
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

	it := e.api(srv.URL+"/me", secret, API{})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(72 * time.Hour)})
	use := func(p store.Principal) error {
		t.Helper()
		_, err := e.v.Use(e.ctx, p, "mcp", it.ID, UseInput{Path: "/x"})
		return err
	}
	body, link = "your key is "+secret, ""
	for range 2 {
		if err := use(e.agent); err != nil {
			t.Fatal(err)
		}
	}
	e.advance(time.Hour)
	body = "fine"
	if err := use(e.agent); err != nil {
		t.Fatal(err)
	}
	body = "your key is " + secret
	if err := use(e.agent); err != nil {
		t.Fatal(err)
	}
	body = "fine"
	if err := use(e.agent); !errors.Is(err, ErrReflected) {
		t.Errorf("after three answers with the secret: %v", err)
	}
	if err := use(e.alice); err != nil {
		t.Errorf("another caller: %v", err)
	}
	var said []string
	for _, a := range e.entriesOf(it.ID) {
		if a.Action == "vault.item.use_reflected" {
			said = append(said, a.Actor+": "+a.Detail)
		}
	}
	if want := strings.Repeat("alice / duty-agent: GET "+srv.URL+"/me/x\n", 3); strings.Join(said, "\n")+"\n" != want {
		t.Errorf("recorded:\n%s\nwant\n%s", strings.Join(said, "\n"), want)
	}
	e.advance(22 * time.Hour)
	if err := use(e.agent); !errors.Is(err, ErrReflected) {
		t.Errorf("23 hours after the first: %v", err)
	}
	e.advance(time.Hour)
	if err := use(e.agent); err != nil {
		t.Errorf("a day after the first two: %v", err)
	}
}

// TestUseAnswersNoGuess: an agent that chooses what a service gives back learns nothing from a value that is nearly the
// secret, wherever the answer is cut, and three of its whole guesses at most, however many it sends at once.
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
	if told.Load() != maxReflected-1 || refused.Load() != 21-maxReflected {
		t.Errorf("of 20 guesses sent at once %d were confirmed, after one before, and %d refused", told.Load(), refused.Load())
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
	// a short value beside the secret is not looked for: it would confirm a guess, and is in many an answer by chance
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
	srv := e.upstream(nil)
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
