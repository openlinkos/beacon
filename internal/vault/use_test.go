package vault

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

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
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, _ string) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Link", `<https://x.example.com/2?key=`+secret+`>; rel="next"`)
		w.Header().Set("X-RateLimit-Remaining", "41")
		w.Header().Set("Set-Cookie", "session=1")
		w.Header().Set("X-Internal", "no")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-Trace")+" "+r.Header.Get("Authorization"))
	})
	it := e.api(srv.URL+"/v1", secret, API{Methods: []string{"post", "DELETE", "POST"}})
	if m := it.Summary.Methods; len(m) != 2 || m[0] != "POST" || m[1] != "DELETE" {
		t.Fatalf("methods: %v", m)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})

	res, err := e.v.Use(WithRun(e.ctx, "g1/d1", "add the record"), e.agent, "mcp", it.ID,
		UseInput{Method: "post", Path: "/zones", Query: "a=1", Headers: map[string]string{"X-Trace": "t1"}, Body: "{}"})
	if err != nil || res.Status != 202 || res.Body != "POST /v1/zones?a=1 t1 Bearer [secret:Upstream]" {
		t.Fatalf("use: %+v %v", res, err)
	}
	if h := res.Headers; h["Link"] != `<https://x.example.com/2?key=[secret:Upstream]>; rel="next"` || h["X-Ratelimit-Remaining"] != "41" ||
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
		"another address behind the first": {Headers: map[string]string{"X-Original-URL": "/admin"}},
		"another way of framing":           {Headers: map[string]string{"Transfer-Encoding": "chunked"}},
		"a compressed answer":              {Headers: map[string]string{"accept-encoding": "br"}},
		"a part of the answer":             {Headers: map[string]string{"Range": "bytes=0-3"}},
		"a line break in a header":         {Headers: map[string]string{"X-A": "b\r\nHost: evil.example.com"}},
		"a proxy":                          {Headers: map[string]string{"X-Forwarded-Host": "evil.example.com"}},
		"out of the endpoint":              {Path: "/../admin"},
		"out of it, escaped":               {Path: "/%2e%2e/admin"},
		"out of it, in one segment":        {Path: "/x%2f..%2f..%2fadmin"},
		"out of it, with a parameter":      {Path: "/..;/admin"},
	} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// a change keeps the methods it does not name, and an empty list takes them away
	it, err = e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, Content: Content{API: &API{HeaderName: s("X-Key")}}})
	if err != nil || len(it.Summary.Methods) != 2 {
		t.Fatalf("after another change: %+v %v", it.Summary, err)
	}
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Headers: map[string]string{"x-key": "mine"}}); !errors.Is(err, ErrInput) {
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
	srv := e.upstream(nil)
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
	basic := base64.StdEncoding.EncodeToString([]byte("app:Correct-Horse-9"))
	if err != nil || res.Status != 200 || !strings.Contains(res.Body, `"url":"/v2/_catalog"`) || !strings.Contains(res.Body, "Basic [secret:Registry]") ||
		strings.Contains(res.Body, basic) || strings.Contains(res.Body, "Correct-Horse-9") {
		t.Fatalf("a login used: %+v %v", res, err)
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

// TestUseCutsNoSecretInHalf: an answer longer than what is returned does not end with the beginning of the
// secret, which a caller who chooses how much comes before it would read a character at a time.
func TestUseCutsNoSecretInHalf(t *testing.T) {
	e := newEnv(t)
	const secret = "sk-live-0123456789"
	pad := 0
	srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, strings.Repeat(".", pad)+secret+strings.Repeat(".", 100))
	})
	it := e.api(srv.URL, secret, API{})
	for n := range len(secret) + 1 {
		pad = maxUseBody - n
		res, err := e.v.Use(e.ctx, e.alice, "console", it.ID, UseInput{})
		if err != nil || !res.Truncated || len(res.Body) > maxUseBody || strings.Contains(res.Body, "sk") {
			t.Fatalf("%d of its characters in the bound: %v, the end is %q", n, err, res.Body[max(0, len(res.Body)-30):])
		}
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
