package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

const sitePassword = `Correct"Horse&9+x`

// siteLogin is a login of alice's for srv with a TOTP secret and a hidden field, which duty-agent may use.
func (e *env) siteLogin(uris ...URI) Item {
	e.t.Helper()
	ops := e.collection("Ops")
	it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Shop admin"), CollectionIDs: &[]string{ops.ID},
		Content: Content{Login: &Login{Username: s("app@example.com"), Password: s(sitePassword), TOTP: s("JBSWY3DPEHPK3PXP"), URIs: uris},
			Fields: []Field{{Name: "tenant key", Type: FieldHidden, Value: s("Tenant-Key-7f3a91")}, {Name: "region", Type: FieldText, Value: s("eu")}}}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	return it
}

func secretAt(field string) map[string]any { return map[string]any{"$secret": field} }

// TestUseSignsInToAWebsite: with a use grant an agent fetches a sign-in form, signs in with it and goes on with the
// cookie, and the password is in nothing it reads and nothing anybody reads later.
func TestUseSignsInToAWebsite(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, body string) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("%s %s has the secret in a header", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.Method + " " + r.URL.Path {
		case "GET /login":
			http.SetCookie(w, &http.Cookie{Name: "before", Value: "b1"})
			_, _ = io.WriteString(w, `<form method="post"><input type="hidden" name="csrf" value="c-77"></form>`)
		case "POST /login":
			form, err := url.ParseQuery(body)
			if c, _ := r.Cookie("before"); err != nil || c == nil || c.Value != "b1" || r.Header.Get("Content-Type") != formType ||
				form.Get("csrf") != "c-77" || form.Get("email") != "app@example.com" || form.Get("password") != sitePassword || len(form.Get("code")) != 6 {
				t.Errorf("signed in with %q %v", body, r.Header)
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "s-1234", HttpOnly: true})
			w.Header().Set("Location", "/orders")
			w.WriteHeader(http.StatusSeeOther)
			_, _ = io.WriteString(w, "the code "+form.Get("code")+" was used")
		case "GET /orders":
			if c, _ := r.Cookie("session"); c == nil || c.Value != "s-1234" {
				t.Errorf("not signed in: %v", r.Header)
			}
			_, _ = io.WriteString(w, "3 orders")
		default:
			t.Errorf("asked %s %s", r.Method, r.URL)
		}
	})
	e.v.UpdateSettings([]string{strings.TrimPrefix(srv.URL, "https://")}, false, "en", bot)
	it := e.siteLogin(URI{URI: srv.URL + "/login"})
	told := len(bot.lines())

	var answers []UseResult
	use := func(in UseInput) UseResult {
		t.Helper()
		res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		answers = append(answers, res)
		return res
	}
	form := use(UseInput{Path: "/login", WithoutSecret: true})
	if !strings.Contains(form.Body, `value="c-77"`) || !slices.Equal(form.SetCookie, []string{"before=b1"}) {
		t.Fatalf("the form: %+v", form)
	}
	in := use(UseInput{Path: "/login", ContentType: formType, Headers: map[string]string{"Cookie": "before=b1"},
		Body: map[string]any{"csrf": "c-77", "email": secretAt("username"), "password": secretAt("password"), "code": secretAt("totp")}})
	if in.Status != http.StatusSeeOther || in.Headers["Location"] != "/orders" || !slices.Equal(in.SetCookie, []string{"session=s-1234; HttpOnly"}) ||
		in.Body != "the code [secret:Shop admin] was used" {
		t.Fatalf("signed in: %+v", in)
	}
	if res := use(UseInput{Path: "/orders", WithoutSecret: true, Headers: map[string]string{"Cookie": "session=s-1234"}}); res.Body != "3 orders" {
		t.Fatalf("with the session: %+v", res)
	}

	var said []string
	for _, a := range e.entriesOf(it.ID) {
		if strings.HasPrefix(a.Action, "vault.item.use") || a.Action == "vault.item.request" {
			said = append(said, a.Action+" "+a.Detail)
		}
	}
	if want := []string{
		"vault.item.request GET " + srv.URL + "/login", "vault.item.use_result GET " + srv.URL + "/login: 200",
		"vault.item.use POST " + srv.URL + "/login with password, totp, username in the body", "vault.item.use_result POST " + srv.URL + "/login: 303",
		"vault.item.request GET " + srv.URL + "/orders", "vault.item.use_result GET " + srv.URL + "/orders: 200"}; !slices.Equal(said, want) {
		t.Errorf("recorded:\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(want, "\n"))
	}
	if chat := bot.lines()[told:]; len(chat) != 1 || !strings.Contains(chat[0], "used vault item Shop admin in a request") {
		t.Errorf("the chat was told %q", chat)
	}
	everything := fmt.Sprintf("%+v %q %q", answers, said, bot.lines())
	for _, form := range []string{"Correct", "Horse", url.QueryEscape(sitePassword)} {
		if strings.Contains(everything, form) {
			t.Errorf("the password is told: %s", everything)
		}
	}
}

func mustJSON(v string) string {
	var out strings.Builder
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSpace(out.String())
}

// TestUseSignsInWithJSON: the marker works at any depth of a JSON body, given as an object or as its text, and for an
// API credential, whose header then stays empty; what else the body has goes as it was written.
func TestUseSignsInWithJSON(t *testing.T) {
	e := newEnv(t)
	var body, contentType, auth string
	srv := e.upstream(func(w http.ResponseWriter, r *http.Request, b string) {
		body, contentType, auth = b, r.Header.Get("Content-Type"), r.Header.Get("Authorization")+r.Header.Get("X-Key")
		w.Header().Set("X-Auth-Token", "t-1")
		_, _ = io.WriteString(w, `{"token": "t-2"}`)
	})
	it := e.siteLogin(URI{URI: srv.URL})
	api := e.api(srv.URL, "Api-Secret-55e1", API{Method: s("POST"), HeaderName: s("X-Key")})
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: api.ID})
	quoted := mustJSON(sitePassword)
	for what, c := range map[string]struct {
		id, sent string
		in       UseInput
	}{
		"an object":  {it.ID, `{"n":12,"user":{"name":"app@example.com","password":` + quoted + `}}`, UseInput{Body: map[string]any{"n": float64(12), "user": map[string]any{"name": secretAt("username"), "password": secretAt("password")}}}},
		"a list":     {it.ID, `[` + quoted + `,"eu","Tenant-Key-7f3a91"]`, UseInput{Body: []any{secretAt(""), secretAt("region"), secretAt("tenant key")}}},
		"its text":   {it.ID, `{"id":12345678901234567890,"password":` + quoted + `}`, UseInput{Body: `{"id": 12345678901234567890, "password": {"$secret": "password"}}`}},
		"another +":  {it.ID, `{"password":` + quoted + `}`, UseInput{Method: "PUT", ContentType: "application/vnd.api+json", Body: map[string]any{"password": secretAt("password")}}},
		"credential": {api.ID, `{"client_secret":"Api-Secret-55e1"}`, UseInput{Path: "/oauth/token", Body: map[string]any{"client_secret": secretAt("secret")}}},
	} {
		res, err := e.v.Use(e.ctx, e.agent, "mcp", c.id, c.in)
		if err != nil || body != c.sent || auth != "" || contentType != firstOf(c.in.ContentType, "application/json") {
			t.Errorf("%s: sent %s as %s, with %q in a header, %v", what, body, contentType, auth, err)
		}
		if res.Headers["X-Auth-Token"] != "t-1" || res.Body != `{"token": "t-2"}` {
			t.Errorf("%s: the session is not answered: %+v", what, res)
		}
	}
	// an object without a marker goes as JSON too, and the secret where it always does
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{Body: map[string]any{"a": "b"}}); err != nil || body != `{"a":"b"}` || auth != "Api-Secret-55e1" {
		t.Errorf("without a marker: %s, %q, %v", body, auth, err)
	}
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", api.ID, UseInput{WithoutSecret: true, Headers: map[string]string{"X-Key": "mine"}}); err != nil || auth != "mine" {
		t.Errorf("without the secret: %q, %v", auth, err)
	}
}

func firstOf(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}
	return ""
}

// TestUseBodyKeepsTheRules: a body with a secret goes where the item's secret goes and nowhere else, and one that is not
// clear is refused before anything is recorded as a use or sent.
func TestUseBodyKeepsTheRules(t *testing.T) {
	e := newEnv(t)
	srv := e.upstream(func(_ http.ResponseWriter, r *http.Request, body string) {
		t.Errorf("sent %s %s: %s", r.Method, r.URL, body)
	})
	it := e.siteLogin(URI{URI: srv.URL + "/login", Match: "exact"})
	body := map[string]any{"password": secretAt("password")}
	many := []any{}
	for i := range 21 {
		many = append(many, secretAt(fmt.Sprint("field ", i)))
	}
	for what, c := range map[string]struct {
		in   UseInput
		says string
	}{
		"another address":            {UseInput{URI: "https://evil.example.com", Body: body}, "own https:// addresses"},
		"another path":               {UseInput{Path: "/other", Body: body}, "only"},
		"another path, no secret":    {UseInput{Path: "/other", WithoutSecret: true}, "only"},
		"another host's header":      {UseInput{Body: body, Headers: map[string]string{"Host": "evil.example.com"}}, "Host"},
		"another method":             {UseInput{Body: map[string]any{"_method": "DELETE", "password": secretAt("password")}}, "_method"},
		"a GET":                      {UseInput{Method: "GET", Body: body}, "takes no body"},
		"a marker with more":         {UseInput{Body: map[string]any{"password": map[string]any{"$secret": "password", "x": 1}}}, "nothing beside it"},
		"a marker of no text":        {UseInput{Body: map[string]any{"password": map[string]any{"$secret": 1}}}, "nothing beside it"},
		"a text that is no JSON":     {UseInput{ContentType: formType, Body: `password={"$secret": "password"}`}, "is JSON"},
		"two texts":                  {UseInput{Body: `{"a": {"$secret": "password"}} {}`}, "is JSON"},
		"another type":               {UseInput{ContentType: "text/xml", Body: body}, "as text"},
		"a form in a form":           {UseInput{ContentType: formType, Body: map[string]any{"a": map[string]any{"b": secretAt("password")}}}, "a form's field"},
		"a number":                   {UseInput{Body: float64(7)}, "JSON object"},
		"too large a number":         {UseInput{Body: map[string]any{"id": float64(1 << 60), "p": secretAt("")}}, "too large"},
		"too many":                   {UseInput{Body: many}, "at most 20"},
		"without the secret and one": {UseInput{WithoutSecret: true, Body: body}, "without_secret"},
		"a field it has not":         {UseInput{Body: map[string]any{"pin": secretAt("pin")}}, "it has password, username, totp, tenant key, region"},
	} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, c.in); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// an item without an address has nowhere to send it to
	key, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeSSHKey, Name: s("Key"), GenerateKey: true, CollectionIDs: &it.CollectionIDs})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Use(e.ctx, e.alice, "console", key.ID, UseInput{Body: map[string]any{"key": secretAt("")}}); !errors.Is(err, ErrInput) {
		t.Errorf("an SSH key: %v", err)
	}
	// and no grant is no use
	e.revoke(it.ID)
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{WithoutSecret: true}); !errors.Is(err, ErrNotFound) {
		t.Errorf("without a grant: %v", err)
	}
}

// revoke ends every grant on an item.
func (e *env) revoke(item string) {
	e.t.Helper()
	gs, err := e.v.Grants(e.alice, GrantFilter{Item: item})
	if err != nil {
		e.t.Fatal(err)
	}
	for _, g := range gs {
		if err := e.v.RevokeGrant(e.ctx, e.alice, "console", g.ID); err != nil {
			e.t.Fatal(err)
		}
	}
}

// TestUseWithholdsWhatABodyHad: an answer that gives back what the body had, in any of its forms, in a cookie, or to a
// later request without the secret, is withheld and stops the item, as with the secret in a header.
func TestUseWithholdsWhatABodyHad(t *testing.T) {
	for what, c := range map[string]struct {
		answer func(w http.ResponseWriter, body string)
		in     UseInput
	}{
		"the form":       {func(w http.ResponseWriter, body string) { _, _ = io.WriteString(w, body) }, UseInput{ContentType: formType, Body: map[string]any{"p": secretAt("password")}}},
		"the JSON":       {func(w http.ResponseWriter, body string) { _, _ = io.WriteString(w, body) }, UseInput{Body: map[string]any{"p": secretAt("password")}}},
		"a hidden field": {func(w http.ResponseWriter, body string) { _, _ = io.WriteString(w, body) }, UseInput{Body: map[string]any{"k": secretAt("tenant key")}}},
		"a cookie": {func(w http.ResponseWriter, _ string) {
			w.Header().Set("Set-Cookie", "remember="+url.QueryEscape(sitePassword))
		}, UseInput{Body: map[string]any{"p": secretAt("password")}}},
		"a session's header": {func(w http.ResponseWriter, _ string) { w.Header().Set("X-Auth-Token", sitePassword) }, UseInput{Body: map[string]any{"p": secretAt("password")}}},
		"without the secret": {func(w http.ResponseWriter, _ string) { _, _ = io.WriteString(w, "profile: "+sitePassword) }, UseInput{WithoutSecret: true}},
	} {
		t.Run(what, func(t *testing.T) {
			e := newEnv(t)
			srv := e.upstream(func(w http.ResponseWriter, _ *http.Request, body string) { c.answer(w, body) })
			it := e.siteLogin(URI{URI: srv.URL})
			res, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, c.in)
			if want := (UseResult{Status: http.StatusOK, Note: noteReflected}); err != nil || !reflect.DeepEqual(res, want) {
				t.Errorf("%+v %v", res, err)
			}
			for _, in := range []UseInput{c.in, {WithoutSecret: true}, {}} {
				if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); !errors.Is(err, ErrReflected) {
					t.Errorf("after it: %v", err)
				}
			}
			if !slices.ContainsFunc(e.entriesOf(it.ID), func(a store.AuditEntry) bool { return a.Action == "vault.item.use_reflected" }) {
				t.Error("not recorded, so nobody is told")
			}
		})
	}
}

// TestUseBodyTakesNoGuessableSecret: what a body has is as hard to guess as what a header has.
func TestUseBodyTakesNoGuessableSecret(t *testing.T) {
	e := newEnv(t)
	srv := e.upstream(func(_ http.ResponseWriter, _ *http.Request, body string) { t.Errorf("sent %s", body) })
	ops := e.collection("Ops")
	it, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Weak"), CollectionIDs: &[]string{ops.ID},
		Content: Content{Login: &Login{Username: s("app"), Password: s("password123"), URIs: []URI{{URI: srv.URL}}}, Fields: []Field{{Name: "pin", Type: FieldHidden, Value: s("4711")}}}})
	if err != nil {
		t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID})
	for _, in := range []UseInput{{Body: map[string]any{"p": secretAt("password")}}, {WithoutSecret: true}} {
		if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, in); !errors.Is(err, ErrTooWeak) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := e.v.SetPassword(e.ctx, e.alice, "console", it.ID, sitePassword, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Use(e.ctx, e.agent, "mcp", it.ID, UseInput{Body: map[string]any{"pin": secretAt("pin")}}); !errors.Is(err, ErrTooShort) {
		t.Errorf("a pin: %v", err)
	}
}

// TestLendProgram: a program on the caller's own computer gets the fields it asks for with a use grant, once each is on
// record with what it is for, and nobody else hears of the values or, of a personal item, its name.
func TestLendProgram(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", bot)
	it := e.siteLogin(URI{URI: "https://shop.example.com"})
	told := len(bot.lines())
	in := ProgramInput{Fields: []string{"", "username", "totp", "tenant key"}, Program: "node", Computer: "build-1"}
	out, err := e.v.LendProgram(WithRun(e.ctx, "g1/d1", "orders"), e.agent, "api", it.ID, in)
	if err != nil || len(out.Values) != 4 || out.Values[0] != sitePassword || out.Values[1] != "app@example.com" || len(out.Values[2]) != 6 || out.Values[3] != "Tenant-Key-7f3a91" {
		t.Fatalf("%+v %v", out, err)
	}
	for _, hidden := range []string{sitePassword, out.Values[2], "Tenant-Key-7f3a91", basicOf(&Login{Username: s("app@example.com"), Password: s(sitePassword)})} {
		if !slices.Contains(out.Hide, hidden) {
			t.Errorf("%q would be printed: %q", hidden, out.Hide)
		}
	}
	if slices.Contains(out.Hide, "app@example.com") {
		t.Error("a username is taken out")
	}
	es := e.entriesOf(it.ID)
	if a := es[len(es)-1]; a.Action != "vault.item.lend" || a.Detail != "password, username, totp, tenant key for node on build-1" || a.Run != "g1/d1" || a.Reason != "orders" ||
		a.Actor != "alice / duty-agent" {
		t.Errorf("recorded %+v", a)
	}
	if chat := bot.lines()[told:]; len(chat) != 1 || !strings.Contains(chat[0], "Shop admin") || !strings.Contains(chat[0], "on its own computer") || strings.Contains(chat[0], "build-1") {
		t.Errorf("the chat was told %q", chat)
	}

	n := len(es)
	refused := func(what string, p store.Principal, id string, in ProgramInput, target error) {
		t.Helper()
		if out, err := e.v.LendProgram(e.ctx, p, "api", id, in); !errors.Is(err, target) || out.Values != nil {
			t.Errorf("%s: %+v %v", what, out, err)
		}
	}
	refused("no field", e.agent, it.ID, ProgramInput{Program: "node", Computer: "build-1"}, ErrInput)
	refused("no program", e.agent, it.ID, ProgramInput{Fields: []string{""}, Computer: "build-1"}, ErrInput)
	refused("a computer of two lines", e.agent, it.ID, ProgramInput{Fields: []string{""}, Program: "node", Computer: "a\nb"}, ErrInput)
	refused("who does not see it", e.carol, it.ID, in, ErrNotFound)
	seen := e.collection("Seen without secrets", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	at, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: it.Revision, CollectionIDs: &[]string{it.CollectionIDs[0], seen.ID}})
	if err != nil {
		t.Fatal(err)
	}
	refused("a person who may not see the secret", e.bob, it.ID, in, ErrDenied)
	if got, err := e.v.LendProgram(e.ctx, e.alice, "api", it.ID, in); err != nil || got.Values[0] != sitePassword {
		t.Errorf("a person who may: %v", err)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Revision: at.Revision, Reprompt: b(true)}); err != nil {
		t.Fatal(err)
	}
	refused("a person, of an item that asks for the password", e.alice, it.ID, in, ErrInput)
	e.revoke(it.ID)
	refused("a grant that was ended", e.agent, it.ID, in, ErrNotFound)
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: it.ID, Until: e.clock().Add(time.Hour)})
	e.advance(2 * time.Hour)
	refused("a grant whose time is over", e.agent, it.ID, in, ErrNotFound)
	lent := 0
	for _, a := range e.entriesOf(it.ID)[n:] {
		if a.Action == "vault.item.lend" {
			lent++
		}
	}
	if lent != 1 {
		t.Errorf("%d entries of one", lent)
	}

	// of a personal item the record is its owner's alone, and the chat hears nothing
	mine, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Quokka"), Content: Content{Login: &Login{Password: s(sitePassword)}}})
	if err != nil {
		t.Fatal(err)
	}
	e.give(e.alice, "duty-agent", ModeUse, GrantInput{ItemID: mine.ID})
	before := len(bot.lines())
	if _, err := e.v.LendProgram(e.ctx, e.agent, "api", mine.ID, ProgramInput{Fields: []string{""}, Program: "node", Computer: "build-1"}); err != nil {
		t.Fatal(err)
	}
	es = e.entriesOf(mine.ID)
	if a := es[len(es)-1]; a.Action != "vault.item.lend" || a.Vault != store.VaultPersonal || e.v.MayRead(e.bob, es[len(es)-1:])[0] || len(bot.lines()) != before {
		t.Errorf("a personal item's: %+v, the chat %q", a, bot.lines()[before:])
	}
}
