package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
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

// codeEnv is the API with the system mailer, a test mail server and a sign-in policy the test may
// change: alice an owner, bob on call, bob's address confirmed.
type codeEnv struct {
	mailEnv
	pol   *SignInPolicy
	auth  *Auth
	admin string
}

func newCodeEnv(t *testing.T) codeEnv {
	t.Helper()
	e := testutil.New(t)
	e.Store.SetTwoFactorKey(twoFactorKey(t))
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
	pol := DefaultPolicy
	auth := &Auth{Store: e.Store, IP: clientip.New(nil), Policy: func() SignInPolicy { return pol }}
	mux := http.NewServeMux()
	srv := &Server{Bridge: e.Bridge, Auth: auth, Log: slog.Default(), Settings: mgr, Mail: m}
	srv.Console = cookieConsole{srv}
	srv.Register(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	env := codeEnv{mailEnv: mailEnv{e: e, c: client{t, hs}, m: m, srv: mailtest.NewServer(t), mgr: mgr}, pol: &pol, auth: auth}
	env.admin = e.Token(t, "admin", "status:read", "accounts:write", "config:write")
	env.setMailServer(t, env.admin)
	if _, _, err := e.Store.SetEmail("bob", "bob@example.com", nil); err != nil {
		t.Fatal(err)
	}
	code, _, err := e.Store.CreateVerifyLink("bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.VerifyEmail(code, nil); err != nil {
		t.Fatal(err)
	}
	return env
}

var emailCode = regexp.MustCompile(`(?m)^    ([0-9]{6})\r?$`)

// lastCode delivers what is queued and reads the code in the latest message, at least the nth, to bob.
func (env codeEnv) lastCode(t *testing.T, n int) (string, string, string) {
	t.Helper()
	msgs := env.delivered(t, n)
	msg := msgs[len(msgs)-1]
	if msg.To[0] != "bob@example.com" {
		t.Fatalf("a code to %v", msg.To)
	}
	subject, text := textOf(t, msg.Data)
	m := emailCode.FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no code in %q:\n%s", subject, text)
	}
	return m[1], subject, text
}

const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"

// turnOnEmailCodes turns email codes on for bob, signed in to b, through the console's routes, and
// answers the number of messages sent by then.
func (env codeEnv) turnOnEmailCodes(t *testing.T, b *browser, sent int) int {
	t.Helper()
	code, out := b.do("POST", "/api/v1/me/two-factor/email", "")
	if code != http.StatusOK || out["email"] != "bob@example.com" {
		t.Fatalf("begin: %d %v", code, out)
	}
	sent++
	right, _, _ := env.lastCode(t, sent)
	if code, out := b.do("POST", "/api/v1/me/two-factor/email/confirm", `{"code": "`+right+`"}`); code != http.StatusOK {
		t.Fatalf("confirm: %d %v", code, out)
	}
	return sent + 1 // and the notice
}

// TestEmailCodeSignIn: bob turns email codes on, proving the mailbox works; a sign-in then offers them,
// sends a code that says what it is for and who asked, without a link, and takes it once; a remembered
// browser skips the step.
func TestEmailCodeSignIn(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	code, out := b.do("GET", "/api/v1/me/two-factor", "")
	if code != http.StatusOK || out["email_codes"] != false || out["email_codes_available"] != true {
		t.Fatalf("the status: %d %v", code, out)
	}
	// turning on takes the code sent
	if code, out := b.do("POST", "/api/v1/me/two-factor/email/confirm", `{"code": "123456"}`); code != http.StatusUnauthorized || out["code"] != "auth.code_expired" {
		t.Errorf("a code before one was sent: %d %v", code, out)
	}
	if code, out := b.do("POST", "/api/v1/me/two-factor/email", ""); code != http.StatusOK || out["email"] != "bob@example.com" || out["left"] != float64(4) {
		t.Fatalf("begin: %d %v", code, out)
	}
	right, subject, text := env.lastCode(t, 1)
	if subject != "Your code to turn on email codes for Beacon" || !strings.Contains(text, "turn on email codes for your account bob on Beacon") ||
		!strings.Contains(text, "Expires: ") || !strings.Contains(text, "127.0.0.1") || !strings.Contains(text, "Firefox · Linux") ||
		strings.Contains(text, "code=") || linkCode.MatchString(text) {
		t.Fatalf("the message: %q\n%s", subject, text)
	}
	wrong := "000000"
	if right == wrong {
		wrong = "000001"
	}
	if code, out := b.do("POST", "/api/v1/me/two-factor/email/confirm", `{"code": "`+wrong+`"}`); code != http.StatusBadRequest || out["code"] != "auth.bad_code" {
		t.Errorf("a wrong code: %d %v", code, out)
	}
	if code, out := b.do("POST", "/api/v1/me/two-factor/email/confirm", `{"code": "`+right+`"}`); code != http.StatusOK {
		t.Fatalf("confirm: %d %v", code, out)
	}
	if _, out := b.do("GET", "/api/v1/me/two-factor", ""); out["email_codes"] != true || out["email_codes_since"] == nil {
		t.Errorf("on: %v", out)
	}
	if code, out := env.c.do("GET", "/api/v1/audit?action=two_factor_email_enable", env.admin, ""); code != http.StatusOK || out["total"] != float64(1) {
		t.Errorf("audited: %d %v", code, out)
	}
	msgs := env.delivered(t, 2)
	if subject, _ := textOf(t, msgs[1].Data); subject != "Email codes were turned on for your account on Beacon" {
		t.Errorf("the notice: %q", subject)
	}
	if !strings.Contains(strings.Join(env.e.Bot.Texts, "\n"), "bob turned email codes on via") {
		t.Errorf("echoed: %v", env.e.Bot.Texts)
	}

	// a sign-in offers them
	other := &browser{c: env.c, agent: firefox}
	code, out = other.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
	if code != http.StatusOK || out["status"] != "two_factor" || fmt.Sprint(out["methods"]) != "[email]" {
		t.Fatalf("the first step: %d %v", code, out)
	}
	challenge := out["challenge"].(string)
	code, out = other.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+challenge+`"}`)
	if code != http.StatusOK || out["email"] != "b•••@example.com" || out["expires"] == nil {
		t.Fatalf("the code sent: %d %v", code, out)
	}
	expires, _ := time.Parse(time.RFC3339Nano, out["expires"].(string))
	if d := time.Until(expires); d < 9*time.Minute || d > 10*time.Minute {
		t.Errorf("valid for %s", d)
	}
	signInCode, subject, text := env.lastCode(t, 3)
	if subject != "Your code to sign in to Beacon" || !strings.Contains(text, "finish signing in to your account bob on Beacon") ||
		!strings.Contains(text, "Expires: ") || !strings.Contains(text, "127.0.0.1") || !strings.Contains(text, "Firefox · Linux") ||
		!strings.Contains(text, "someone has your password") || strings.Contains(text, "code=") {
		t.Fatalf("the sign-in code: %q\n%s", subject, text)
	}
	if code, out := other.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+challenge+`"}`); code != http.StatusTooManyRequests ||
		out["code"] != "two_factor.email_too_soon" {
		t.Errorf("another at once: %d %v", code, out)
	}
	code, out = other.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "method": "email", "code": "`+signInCode+`", "remember": true}`)
	if code != http.StatusOK || out["status"] != "signed_in" || other.remember == "" {
		t.Fatalf("the second step: %d %v", code, out)
	}
	if got := lastSignIn(t, env.e, "bob"); got.Method != store.MethodEmailCode || got.Result != store.SignInSuccess {
		t.Errorf("the sign-in log: %+v", got)
	}
	if code, out := other.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "method": "email", "code": "`+signInCode+`"}`); code != http.StatusUnauthorized ||
		out["code"] != "auth.challenge_expired" {
		t.Errorf("used twice: %d %v", code, out)
	}
	// the remembered browser skips the step; the password is still asked
	again := &browser{c: env.c, agent: firefox, remember: other.remember}
	if code, out := again.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusOK || out["status"] != "signed_in" {
		t.Fatalf("a remembered browser: %d %v", code, out)
	}
	if got := lastSignIn(t, env.e, "bob"); got.Method != store.MethodRememberedDevice {
		t.Errorf("the sign-in log: %+v", got)
	}
	// without a method, an account without an authenticator takes the email code
	third := &browser{c: env.c, agent: firefox}
	_, out = third.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
	challenge = out["challenge"].(string)
	if code, out := third.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+challenge+`"}`); code != http.StatusOK {
		t.Fatalf("a code: %d %v", code, out)
	}
	n := len(env.delivered(t, 4))
	last, _, _ := env.lastCode(t, n)
	if code, out := third.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "code": "`+last+`"}`); code != http.StatusOK || out["status"] != "signed_in" {
		t.Fatalf("without a method: %d %v", code, out)
	}
}

// TestEmailCodeRefusals: a wrong code, an expired one, a sixth for one sign-in, and one of another
// sign-in are refused, and wrong ones count toward the lockout as wrong authenticator codes do.
func TestEmailCodeRefusals(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	sent := env.turnOnEmailCodes(t, b, 0)
	start := func() (*browser, string) {
		t.Helper()
		x := &browser{c: env.c, agent: firefox}
		code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
		if code != http.StatusOK || out["status"] != "two_factor" {
			t.Fatalf("the first step: %d %v", code, out)
		}
		return x, out["challenge"].(string)
	}
	send := func(x *browser, challenge string) string {
		t.Helper()
		if code, out := x.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+challenge+`"}`); code != http.StatusOK {
			t.Fatalf("a code: %d %v", code, out)
		}
		sent++
		c, _, _ := env.lastCode(t, sent)
		return c
	}
	second := func(x *browser, challenge, code string) (int, map[string]any) {
		t.Helper()
		return x.do("POST", "/api/v1/sign-in/two-factor", `{"challenge": "`+challenge+`", "method": "email", "code": "`+code+`"}`)
	}

	// a wrong code, then the right one
	x, ch := start()
	right := send(x, ch)
	wrong := "000000"
	if right == wrong {
		wrong = "000001"
	}
	if code, out := second(x, ch, wrong); code != http.StatusUnauthorized || out["code"] != "auth.bad_code" || !strings.Contains(out["error"].(string), "email") {
		t.Fatalf("a wrong code: %d %v", code, out)
	}
	if got := lastSignIn(t, env.e, "bob"); got.Method != store.MethodEmailCode || got.Result != store.SignInWrongCode {
		t.Errorf("the sign-in log: %+v", got)
	}
	if code, out := second(x, ch, right); code != http.StatusOK {
		t.Fatalf("the right code after a wrong one: %d %v", code, out)
	}

	// a code of another sign-in
	x1, ch1 := start()
	code1 := send(x1, ch1)
	x2, ch2 := start()
	_ = send(x2, ch2)
	if code, out := second(x2, ch2, code1); code != http.StatusUnauthorized || out["code"] != "auth.bad_code" {
		t.Errorf("a code of another sign-in: %d %v", code, out)
	}
	if code, out := second(x1, ch1, code1); code != http.StatusOK {
		t.Errorf("its own sign-in: %d %v", code, out)
	}

	// an expired code: the sign-in stays a minute more, to say so
	x3, ch3 := start()
	late := send(x3, ch3)
	env.e.Store.SetClock(func() time.Time { return time.Now().Add(store.EmailCodeTTL + time.Second) })
	if code, out := second(x3, ch3, late); code != http.StatusUnauthorized || out["code"] != "auth.code_expired" {
		t.Errorf("an expired code: %d %v", code, out)
	}
	env.e.Store.SetClock(nil)

	// five codes for one sign-in, and no more
	x4, ch4 := start()
	shift := time.Duration(0)
	for i := range store.MaxEmailCodes {
		shift = time.Duration(i) * store.EmailCodeEvery
		env.e.Store.SetClock(func() time.Time { return time.Now().Add(shift) })
		if code, out := x4.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+ch4+`"}`); code != http.StatusOK {
			t.Fatalf("code %d: %d %v", i+1, code, out)
		}
	}
	shift += store.EmailCodeEvery
	if code, out := x4.do("POST", "/api/v1/sign-in/two-factor/email", `{"challenge": "`+ch4+`"}`); code != http.StatusTooManyRequests || out["code"] != "two_factor.email_limit" {
		t.Errorf("a sixth code: %d %v", code, out)
	}
	env.e.Store.SetClock(nil)

	// wrong codes count toward the lockout, as wrong authenticator codes do: ten for the username
	// (three so far), and the password is refused from this address too
	for range 2 {
		x, ch := start()
		for range 5 {
			_, _ = second(x, ch, "999999")
		}
	}
	if code, out := (&browser{c: env.c, agent: firefox}).do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusTooManyRequests ||
		out["code"] != "auth.too_many_failures" {
		t.Errorf("wrong email codes did not count toward the lockout: %d %v", code, out)
	}
}

// TestEmailCodesUnderTheRequirement: email codes alone are two-factor sign-in when the owner requires
// it, and the last of them cannot be turned off then.
func TestEmailCodesUnderTheRequirement(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	env.turnOnEmailCodes(t, b, 0)
	env.pol.RequireTwoFactor = true
	x := &browser{c: env.c, agent: firefox}
	code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
	if code != http.StatusOK || out["status"] != "two_factor" || fmt.Sprint(out["methods"]) != "[email]" || out["secret"] != nil {
		t.Fatalf("no authenticator set up when email codes are on: %d %v", code, out)
	}
	if code, out := b.do("DELETE", "/api/v1/me/two-factor/email", ""); code != http.StatusConflict || out["code"] != "two_factor.required" {
		t.Errorf("the last factor off: %d %v", code, out)
	}
	env.pol.RequireTwoFactor = false
	if code, out := b.do("DELETE", "/api/v1/me/two-factor/email", ""); code != http.StatusOK {
		t.Fatalf("off: %d %v", code, out)
	}
	if code, out := env.c.do("GET", "/api/v1/audit?action=two_factor_email_disable", env.admin, ""); code != http.StatusOK || out["total"] != float64(1) {
		t.Errorf("audited: %d %v", code, out)
	}
	if code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusOK || out["status"] != "signed_in" {
		t.Errorf("the password alone again: %d %v", code, out)
	}
}

// TestEmailCodesWithoutAMailer: without a mail server they cannot be turned on and are not offered; a
// person whose only second factor they are is refused, clearly, until an owner resets it.
func TestEmailCodesWithoutAMailer(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	env.turnOnEmailCodes(t, b, 0)
	// the owner removes the mail server
	ver := env.mgr.View().Version
	if code, out := env.c.do("PATCH", "/api/v1/settings/email", env.admin, fmt.Sprintf(`{"if_version": %d, "settings": {"email": {"host": "", "from": ""}}}`, ver)); code != http.StatusOK {
		t.Fatalf("remove the mail server: %d %v", code, out)
	}
	if _, out := b.do("GET", "/api/v1/me/two-factor", ""); out["email_codes"] != true || out["email_codes_available"] != false {
		t.Errorf("the status: %v", out)
	}
	x := &browser{c: env.c, agent: firefox}
	code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`)
	if code != http.StatusServiceUnavailable || out["code"] != "two_factor.email_unavailable" || !strings.Contains(out["error"].(string), "ask an owner") {
		t.Fatalf("email codes alone, no mailer: %d %v", code, out)
	}
	if got := lastSignIn(t, env.e, "bob"); got.Result != store.SignInRefused || got.Method != store.MethodEmailCode {
		t.Errorf("the sign-in log: %+v", got)
	}
	// alice cannot turn them on, nor ask for one to confirm
	alice := signInAs(t, env.c, "alice", firefox)
	if _, out := alice.do("GET", "/api/v1/me/two-factor", ""); out["email_codes_available"] != false {
		t.Errorf("offered without a mailer: %v", out)
	}
	if code, out := alice.do("POST", "/api/v1/me/two-factor/email", ""); code != http.StatusConflict || out["code"] != "mail.off" {
		t.Errorf("turning on without a mailer: %d %v", code, out)
	}
	if code, out := b.do("POST", "/api/v1/sign-in/confirm/email", ""); code != http.StatusServiceUnavailable || out["code"] != "two_factor.email_unavailable" {
		t.Errorf("a code to confirm without a mailer: %d %v", code, out)
	}
	// with an authenticator too, only the authenticator is offered
	setup, err := env.e.Store.BeginTwoFactor("bob", "Beacon")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.e.Store.ConfirmTwoFactor("bob", codeFor(t, setup.Secret, nowStep()), nil); err != nil {
		t.Fatal(err)
	}
	if code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusOK || fmt.Sprint(out["methods"]) != "[totp]" {
		t.Errorf("an authenticator besides: %d %v", code, out)
	}
	// an owner resets two-factor sign-in, email codes with it
	if code, out := alice.do("DELETE", "/api/v1/users/bob/two-factor", ""); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("the reset: %d %v", code, out)
	}
	if a, _ := env.e.Store.Account("bob"); a.EmailCodesOn() || a.HasSecondFactor() {
		t.Errorf("after the reset: %+v", a)
	}
	if code, out := x.do("POST", "/api/v1/sign-in", `{"username": "bob", "password": "correct horse battery"}`); code != http.StatusOK || out["status"] != "signed_in" {
		t.Errorf("the password alone after the reset: %d %v", code, out)
	}
}

// TestReconfirmWithAnEmailCode: entering the password again takes an email code sent for the session,
// once, while it works; with email codes alone, a code is needed.
func TestReconfirmWithAnEmailCode(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	sent := env.turnOnEmailCodes(t, b, 0)
	if code, out := b.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery"}`); code != http.StatusUnauthorized || out["code"] != "auth.code_expired" {
		t.Errorf("no code: %d %v", code, out)
	}
	if code, out := b.do("POST", "/api/v1/sign-in/confirm/email", ""); code != http.StatusOK || out["email"] != "bob@example.com" {
		t.Fatalf("a code to confirm: %d %v", code, out)
	}
	sent++
	right, subject, text := env.lastCode(t, sent)
	if subject != "Your code to confirm a sensitive action on Beacon" || !strings.Contains(text, "to confirm a sensitive action as bob") {
		t.Errorf("the message: %q\n%s", subject, text)
	}
	if code, out := b.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery", "code": "`+right+`"}`); code != http.StatusOK || out["until"] == nil {
		t.Fatalf("confirmed with the email code: %d %v", code, out)
	}
	if code, out := b.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery", "code": "`+right+`"}`); code != http.StatusUnauthorized || out["code"] != "auth.code_expired" {
		t.Errorf("the code works once: %d %v", code, out)
	}
	// an expired one
	env.e.Store.SetClock(func() time.Time { return time.Now().Add(time.Minute) })
	if code, out := b.do("POST", "/api/v1/sign-in/confirm/email", ""); code != http.StatusOK {
		t.Fatalf("another: %d %v", code, out)
	}
	sent++
	late, _, _ := env.lastCode(t, sent)
	env.e.Store.SetClock(func() time.Time { return time.Now().Add(time.Minute + store.EmailCodeTTL) })
	if code, out := b.do("POST", "/api/v1/sign-in/confirm", `{"password": "correct horse battery", "code": "`+late+`"}`); code != http.StatusUnauthorized || out["code"] != "auth.code_expired" {
		t.Errorf("an expired code: %d %v", code, out)
	}
	env.e.Store.SetClock(nil)
}

// TestEmailAddressStaysWithEmailCodes: the address cannot be removed while email codes are on.
func TestEmailAddressStaysWithEmailCodes(t *testing.T) {
	t.Parallel()
	env := newCodeEnv(t)
	b := signInAs(t, env.c, "bob", firefox)
	env.turnOnEmailCodes(t, b, 0)
	if code, out := b.do("PATCH", "/api/v1/me", `{"email": ""}`); code != http.StatusConflict || out["code"] != "two_factor.email_on" {
		t.Errorf("removed: %d %v", code, out)
	}
	if code, out := b.do("PATCH", "/api/v1/me", `{"email": "bob@elsewhere.example.com"}`); code != http.StatusOK || out["email_verified"] != false {
		t.Errorf("changed: %d %v", code, out)
	}
	if _, out := b.do("GET", "/api/v1/me/two-factor", ""); out["email_codes"] != true || out["email_codes_available"] != false {
		t.Errorf("on, waiting for the new address: %v", out)
	}
}
