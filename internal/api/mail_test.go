package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/clientip"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/mail/mailtest"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// mailEnv is the API with the settings, the system mailer and a test mail server: alice an owner, bob
// on call.
type mailEnv struct {
	e   *testutil.Env
	c   client
	m   *mail.Service
	srv *mailtest.Server
	mgr *config.Manager
}

func newMailEnv(t *testing.T) mailEnv {
	t.Helper()
	e := testutil.New(t)
	people(t, e)
	master := bytes.Repeat([]byte{0x5a}, 32)
	mgr, err := config.OpenManager(e.Store, master, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.New(mail.Deps{Store: e.Store, Key: master})
	if err != nil {
		t.Fatal(err)
	}
	configure := func(c *config.Config) {
		m.Configure(mail.Settings{Server: mail.Server{Host: c.Email.Host, Port: c.Email.Port, Security: c.Email.Security, Username: c.Email.Username,
			Password: c.Secrets.EmailPassword}, From: c.Email.From, Lang: i18n.EN, Location: time.UTC, Title: c.Branding.Name(), PublicURL: c.PublicURL})
	}
	cur, _ := mgr.Current()
	configure(cur)
	mgr.OnChange(configure)
	e.Bridge.SetMailer(m)
	mux := http.NewServeMux()
	api := &Server{Bridge: e.Bridge, Auth: &Auth{Store: e.Store, IP: clientip.New(nil)}, Log: slog.Default(), Settings: mgr, Mail: m}
	api.Console = cookieConsole{api}
	api.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return mailEnv{e: e, c: client{t, srv}, m: m, srv: mailtest.NewServer(t), mgr: mgr}
}

// setMailServer saves System settings › Email with the test mail server, as an owner's token.
func (env mailEnv) setMailServer(t *testing.T, admin string) {
	t.Helper()
	ver := env.mgr.View().Version
	code, out := env.c.do("PATCH", "/api/v1/settings/email", admin, fmt.Sprintf(`{"if_version": %d, "settings": {"email": {"host": %q, "port": %d,
		"security": "none", "username": "beacon", "from": "beacon@example.com"}}, "secrets": {"email_password": "smtp-password-not-for-anyone"}}`,
		ver, env.srv.Host, env.srv.Port))
	if code != http.StatusOK {
		t.Fatalf("save the mail server: %d %v", code, out)
	}
}

// delivered delivers what is queued and returns the messages the server has taken, at least n.
func (env mailEnv) delivered(t *testing.T, n int) []mailtest.Message {
	t.Helper()
	env.m.Deliver(context.Background())
	got := env.srv.Wait(n, 5*time.Second)
	if len(got) < n {
		t.Fatalf("%d messages, want %d", len(got), n)
	}
	return got
}

// textOf is the plain-text part of a message, decoded.
func textOf(t *testing.T, raw string) (subject, text string) {
	t.Helper()
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := multipart.NewReader(m.Body, params["boundary"]).NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(quotedprintable.NewReader(p))
	return subject, string(b)
}

var linkCode = regexp.MustCompile(`https://beacon\.example\.com/workspace/(join|reset|verify)\?code=([A-Za-z0-9_-]+)`)

// codeIn is the one-time link's code in a message's text.
func codeIn(t *testing.T, text, page string) string {
	t.Helper()
	m := linkCode.FindStringSubmatch(text)
	if m == nil || m[1] != page {
		t.Fatalf("no %s link in:\n%s", page, text)
	}
	return m[2]
}

func TestEmailSettingsAndTest(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	c := env.c
	admin := env.e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	reader := env.e.Token(t, "reader", "status:read")
	alice := signIn(t, env.e.Store, "alice")

	code, out := c.do("GET", "/api/v1/settings/email", admin, "")
	email, _ := out["settings"].(map[string]any)["email"].(map[string]any)
	if code != http.StatusOK || email["port"] != float64(587) || email["security"] != "starttls" || email["host"] != "" ||
		out["configured_secrets"].(map[string]any)["email_password"] != false || out["mail"].(map[string]any)["configured"] != false {
		t.Fatalf("the email section: %d %v", code, out)
	}
	if code, _ := c.do("GET", "/api/v1/settings/email", reader, ""); code != http.StatusForbidden {
		t.Errorf("a reader reads the email section: %d", code)
	}
	// a mail server needs a sender
	if code, out := c.do("PATCH", "/api/v1/settings/email", admin, `{"settings": {"email": {"host": "smtp.example.com"}}}`); code != http.StatusUnprocessableEntity ||
		!strings.Contains(out["error"].(string), "email.from is required") {
		t.Errorf("a host without a sender: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/email", admin, `{"settings": {"email": {"host": "smtp.example.com", "from": "Beacon <beacon@example.com>"}}}`); code != http.StatusUnprocessableEntity ||
		!strings.Contains(out["error"].(string), "email.from is one address") {
		t.Errorf("a sender with a name: %d %v", code, out)
	}
	if code, out := c.do("PATCH", "/api/v1/settings/email", admin, `{"secrets": {"hibp_api_key": "x"}}`); code != http.StatusBadRequest || out["code"] != "settings.not_in_section" {
		t.Errorf("another section's secret: %d %v", code, out)
	}
	// the test needs a mail server, a person and their address
	if code, out := c.as(alice, "POST", "/api/v1/settings/email/test", ""); code != http.StatusConflict || out["code"] != "mail.off" {
		t.Errorf("the test without a mail server: %d %v", code, out)
	}
	env.setMailServer(t, admin)
	code, out = c.do("GET", "/api/v1/settings/email", admin, "")
	raw := fmt.Sprint(out)
	if code != http.StatusOK || out["configured_secrets"].(map[string]any)["email_password"] != true || out["mail"].(map[string]any)["configured"] != true ||
		strings.Contains(raw, "smtp-password-not-for-anyone") {
		t.Fatalf("the password is set and never shown: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/settings/email/test", admin, ""); code != http.StatusForbidden || out["code"] != "auth.scope" {
		t.Errorf("a token has no address to test: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", "/api/v1/settings/email/test", ""); code != http.StatusConflict || out["code"] != "mail.no_address" {
		t.Errorf("the test without an address: %d %v", code, out)
	}
	agent, _, without, fallen := adminAgents(t, env.e)
	if code, out := c.do("POST", "/api/v1/settings/email/test", agent, ""); code != http.StatusConflict || out["code"] != "mail.no_address" || !strings.Contains(out["error"].(string), "alice has no email address") {
		t.Errorf("an agent's test while its person has no address: %d %v", code, out)
	}
	if code, out := c.as(alice, "PATCH", "/api/v1/me", `{"email": "alice@example.com"}`); code != http.StatusOK || out["email"] != "alice@example.com" || out["email_verified"] != false {
		t.Fatalf("alice gives her address: %d %v", code, out)
	}
	env.delivered(t, 1) // the link that confirms it
	code, out = c.as(alice, "POST", "/api/v1/settings/email/test", "")
	if code != http.StatusOK || out["to"] != "alice@example.com" {
		t.Fatalf("the test: %d %v", code, out)
	}
	msgs := env.srv.Messages()
	if len(msgs) != 2 || msgs[1].To[0] != "alice@example.com" || msgs[1].Password != "smtp-password-not-for-anyone" {
		t.Fatalf("the test reached alice: %+v", msgs)
	}
	subject, text := textOf(t, msgs[1].Data)
	if subject != "Test email from Beacon" || !strings.Contains(text, "alice sent it from System settings › Email.") || strings.Contains(msgs[1].Data, "smtp-password") {
		t.Errorf("the test message: %q\n%s", subject, text)
	}
	if code, out := c.do("GET", "/api/v1/audit?action=mail_test", admin, ""); code != http.StatusOK || out["total"] != float64(1) {
		t.Errorf("the test is audited: %d %v", code, out)
	}
	// an agent that may change the settings has it sent to its person, never elsewhere
	if code, out := c.do("POST", "/api/v1/settings/email/test", agent, `{"to": "mallory@example.com"}`); code != http.StatusOK || out["to"] != "alice@example.com" {
		t.Errorf("an agent's test: %d %v", code, out)
	}
	if msgs = env.srv.Messages(); len(msgs) != 3 || !slices.Equal(msgs[2].To, []string{"alice@example.com"}) {
		t.Errorf("an agent's test reached %+v", msgs)
	} else if _, text := textOf(t, msgs[2].Data); !strings.Contains(text, "alice / root sent it from System settings › Email.") {
		t.Errorf("an agent's test message: %s", text)
	}
	for who, token := range map[string]string{"without config:write": without, "of a former owner": fallen} {
		if code, out := c.do("POST", "/api/v1/settings/email/test", token, ""); code != http.StatusForbidden || out["code"] != "auth.scope" {
			t.Errorf("an agent %s: %d %v", who, code, out)
		}
	}
	// a server that does not take it is said, and the section shows the failure
	env.srv.Close()
	if code, out := c.as(alice, "POST", "/api/v1/settings/email/test", ""); code != http.StatusBadGateway || out["code"] != "mail.failed" ||
		!strings.Contains(out["error"].(string), "cannot connect to the mail server") {
		t.Errorf("an unreachable server: %d %v", code, out)
	}
	_, out = c.do("GET", "/api/v1/settings/email", admin, "")
	if st := out["mail"].(map[string]any); st["last_error"] != "cannot connect to the mail server" || st["last_error_at"] == nil {
		t.Errorf("the last failure is shown: %v", st)
	}
	// only owners change it
	bob := signIn(t, env.e.Store, "bob")
	if code, _ := c.as(bob, "PATCH", "/api/v1/settings/email", `{"settings": {"email": {"host": ""}}}`); code != http.StatusForbidden {
		t.Errorf("someone on call changed the mail server: %d", code)
	}
}

func TestInvitationByEmail(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	c := env.c
	admin := env.e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	alice := signIn(t, env.e.Store, "alice")
	if code, out := c.as(alice, "POST", "/api/v1/invitations", `{"role": "viewer", "email": "carol@example.com"}`); code != http.StatusConflict || out["code"] != "mail.off" {
		t.Fatalf("an invitation by email without a mail server: %d %v", code, out)
	}
	env.setMailServer(t, admin)
	if code, out := c.as(alice, "POST", "/api/v1/invitations", `{"role": "viewer", "email": "not an address"}`); code != http.StatusBadRequest {
		t.Errorf("a bad address: %d %v", code, out)
	}
	code, out := c.as(alice, "POST", "/api/v1/invitations", `{"role": "viewer", "note": "Carol, from <Monday>", "email": "carol@example.com"}`)
	if code != http.StatusCreated || out["url"] != nil || out["email"] != "carol@example.com" {
		t.Fatalf("the invitation by email shows no link: %d %v", code, out)
	}
	msg := env.delivered(t, 1)[0]
	subject, text := textOf(t, msg.Data)
	if msg.To[0] != "carol@example.com" || subject != "alice invites you to Beacon" ||
		!strings.Contains(text, "alice invites you to join Beacon at https://beacon.example.com as Viewer.") || !strings.Contains(text, "The link works once, until ") {
		t.Fatalf("the invitation: %q\n%s", subject, text)
	}
	code2 := codeIn(t, text, "join")
	if code, out := c.do("GET", "/api/v1/links/"+code2, "", ""); code != http.StatusOK || out["kind"] != "invite" || out["email"] != "carol@example.com" || out["invited_by"] != "alice" {
		t.Fatalf("the link: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/links/"+code2, "", `{"username": "carol", "password": "correct horse battery"}`); code != http.StatusOK || out["status"] != "signed_in" {
		t.Fatalf("carol joins: %d %v", code, out)
	}
	if a, _ := env.e.Store.Account("carol"); a.Email != "carol@example.com" || a.EmailVerified.IsZero() {
		t.Errorf("joining with the invitation sent there confirms the address: %+v", a)
	}
	if code, out := c.do("POST", "/api/v1/links/"+code2, "", `{"username": "carol2", "password": "correct horse battery"}`); code != http.StatusNotFound || out["code"] != "link.not_found" {
		t.Errorf("the link works once: %d %v", code, out)
	}
	if code, out := c.do("GET", "/api/v1/audit?action=user_invite", admin, ""); code != http.StatusOK ||
		!strings.Contains(fmt.Sprint(out["entries"]), "sent by email to carol@example.com") {
		t.Errorf("the invitation by email is audited: %d %v", code, out)
	}
}

func TestAddressesConfirmedBeforeNotices(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	c := env.c
	admin := env.e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	env.setMailServer(t, admin)
	alice := signIn(t, env.e.Store, "alice")
	bob := signIn(t, env.e.Store, "bob")

	// an owner gives bob an address: unconfirmed, with the link that confirms it sent there
	code, out := c.as(alice, "PATCH", "/api/v1/users/bob", `{"email": "bob@example.com"}`)
	if code != http.StatusOK || out["email"] != "bob@example.com" || out["email_verified"] != false {
		t.Fatalf("an owner sets bob's address: %d %v", code, out)
	}
	msgs := env.delivered(t, 1)
	_, text := textOf(t, msgs[0].Data)
	verify := codeIn(t, text, "verify")
	// unconfirmed, it gets no notice, and no reset link
	if code, out := c.as(bob, "PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "another horse battery"}`); code != http.StatusOK {
		t.Fatalf("bob changes his password: %d %v", code, out)
	}
	if code, out := c.as(alice, "POST", "/api/v1/users/bob/reset", `{"send": true}`); code != http.StatusConflict || out["code"] != "mail.no_address" {
		t.Errorf("a reset link to an unconfirmed address: %d %v", code, out)
	}
	env.m.Deliver(context.Background())
	if got := env.srv.Messages(); len(got) != 1 {
		t.Fatalf("an unconfirmed address was told: %d messages", len(got))
	}
	if code, out := c.as(bob, "POST", "/api/v1/me/email/verify", ""); code != http.StatusTooManyRequests || out["code"] != "mail.too_soon" {
		t.Errorf("another link at once: %d %v", code, out)
	}
	// the link confirms it, once, without signing anyone in
	if code, out := c.do("GET", "/api/v1/links/"+verify, "", ""); code != http.StatusOK || out["kind"] != "verify" || out["email"] != "bob@example.com" || out["user"] != "bob" {
		t.Fatalf("the verify link: %d %v", code, out)
	}
	resp, err := c.srv.Client().Post(c.srv.URL+"/api/v1/links/"+verify, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) != 0 {
		t.Fatalf("confirming: %d, cookies %v", resp.StatusCode, resp.Cookies())
	}
	if code, _ := c.do("POST", "/api/v1/links/"+verify, "", `{}`); code != http.StatusNotFound {
		t.Errorf("the verify link works once: %d", code)
	}
	if code, out := c.as(bob, "GET", "/api/v1/me", ""); code != http.StatusOK || out["email_verified"] != true {
		t.Fatalf("confirmed: %d %v", code, out)
	}
	// confirmed, it is told: in bob's language, with where it came from
	if _, err := env.e.Store.UpdateAccount("bob", func(a *store.Account) error { a.Language = "zh"; return nil }); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("PUT", c.srv.URL+"/api/v1/me/password", strings.NewReader(`{"current_password": "another horse battery", "new_password": "a third horse battery"}`))
	req.AddCookie(&http.Cookie{Name: ConsoleCookie, Value: bob.id})
	req.Header.Set("X-CSRF-Token", bob.csrf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0")
	if resp, err := c.srv.Client().Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("bob changes his password again: %v %v", resp, err)
	}
	msgs = env.delivered(t, 2)
	subject, text := textOf(t, msgs[1].Data)
	if msgs[1].To[0] != "bob@example.com" || subject != i18n.T(i18n.ZH, "The password of your account on %s was changed", "Beacon") ||
		!strings.Contains(text, i18n.T(i18n.ZH, "The password of your account %s on %s was changed.", "bob", "Beacon")) ||
		!strings.Contains(text, "127.0.0.1") || !strings.Contains(text, "Firefox · Linux") || linkCode.MatchString(text) {
		t.Fatalf("the notice: %q\n%s", subject, text)
	}
	// an owner sends bob a reset link to his confirmed address: shown to nobody else
	code, out = c.as(alice, "POST", "/api/v1/users/bob/reset", `{"send": true}`)
	if code != http.StatusCreated || out["url"] != nil || out["email"] != "bob@example.com" {
		t.Fatalf("a reset link by email: %d %v", code, out)
	}
	msgs = env.delivered(t, 3)
	_, text = textOf(t, msgs[2].Data)
	reset := codeIn(t, text, "reset")
	if code, out := c.do("GET", "/api/v1/links/"+reset, "", ""); code != http.StatusOK || out["kind"] != "reset" || out["user"] != "bob" {
		t.Fatalf("the reset link works: %d %v", code, out)
	}
	// a new address is unconfirmed again, and the old one is told
	if code, out := c.as(bob, "PATCH", "/api/v1/me", `{"email": "bob@elsewhere.example.com"}`); code != http.StatusOK || out["email_verified"] != false {
		t.Fatalf("bob changes his address: %d %v", code, out)
	}
	msgs = env.delivered(t, 5)
	var toOld, toNew bool
	for _, m := range msgs[3:] {
		toOld = toOld || m.To[0] == "bob@example.com"
		toNew = toNew || m.To[0] == "bob@elsewhere.example.com"
	}
	if !toOld || !toNew {
		t.Errorf("the old address is told and the new one gets its link: %+v", msgs[3:])
	}
}

// TestSignInNotices: a sign-in from a kind of browser the account has not signed in from is told to
// the person's confirmed address; the same browser, after an update, is not; nor is the very first.
func TestSignInNotices(t *testing.T) {
	t.Parallel()
	env := newMailEnv(t)
	admin := env.e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	env.setMailServer(t, admin)
	if _, _, err := env.e.Store.SetEmail("bob", "bob@example.com", nil); err != nil {
		t.Fatal(err)
	}
	code, _, err := env.e.Store.CreateVerifyLink("bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.e.Store.VerifyEmail(code, nil); err != nil {
		t.Fatal(err)
	}
	firefox := func(v string) string {
		return "Mozilla/5.0 (X11; Linux x86_64; rv:" + v + ") Gecko/20100101 Firefox/" + v
	}
	chrome := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	for i, ua := range []string{firefox("133.0"), firefox("133.0"), firefox("134.0"), chrome} {
		b := &browser{c: env.c, agent: ua}
		if code, out := b.do(http.MethodPost, "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusOK {
			t.Fatalf("sign-in %d: %d %v", i, code, out)
		}
	}
	env.m.Deliver(context.Background()) // the server keeps a message before it answers, so all are in by now
	msgs := env.srv.Messages()
	if len(msgs) != 1 {
		t.Fatalf("one notice, for the new kind of browser: %d", len(msgs))
	}
	subject, text := textOf(t, msgs[0].Data)
	if subject != "New sign-in to your account on Beacon" || !strings.Contains(text, "from a new browser") ||
		!strings.Contains(text, "Chrome · macOS") || !strings.Contains(text, "127.0.0.1") {
		t.Errorf("the notice: %q\n%s", subject, text)
	}
}
