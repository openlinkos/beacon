package web

import (
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/totp"
)

var (
	challengeRe = regexp.MustCompile(`name="challenge" value="([^"]+)"`)
	secretRe    = regexp.MustCompile(`name="secret" value="([^"]+)"`)
)

func sealKey(t *testing.T) cipher.AEAD {
	t.Helper()
	b, _ := aes.NewCipher(make([]byte, 32))
	a, err := cipher.NewGCM(b)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// codeStep posts the second step of the console's sign-in from the page a.
func (b *browser) codeStep(page answer, code string) answer {
	b.e.t.Helper()
	ch, form := challengeRe.FindStringSubmatch(page.body), formRe.FindStringSubmatch(page.body)
	if ch == nil || form == nil {
		b.e.t.Fatalf("no second step: %d %s", page.code, page.body)
	}
	fields := url.Values{"challenge": {ch[1]}, "form": {form[1]}, "code": {code}, "next": {"/console/alerts"}}
	if s := secretRe.FindStringSubmatch(page.body); s != nil {
		fields.Set("secret", s[1])
	}
	return b.do(http.MethodPost, "/console/sign-in", fields)
}

func TestConsoleTwoFactorSignIn(t *testing.T) {
	e := newEnv(t, i18n.EN)
	e.st.SetTwoFactorKey(sealKey(t))
	alice := e.owner()
	bob := e.invite(alice, "bob", "oncall")
	_ = bob
	setup, err := e.st.BeginTwoFactor("alice", "Beacon")
	if err != nil {
		t.Fatal(err)
	}
	now := e.now
	if _, err := e.st.ConfirmTwoFactor("alice", setup.Key.Code(now), nil); err != nil {
		t.Fatal(err)
	}

	b := e.browser()
	page := b.signInAs("alice", password)
	if page.code != http.StatusOK || !strings.Contains(page.body, "authenticator app") || b.cookies[sessionCookie] != nil {
		t.Fatalf("the second step: %d %s", page.code, page.body)
	}
	wrong := b.codeStep(page, "000000")
	if wrong.code != http.StatusUnauthorized || !strings.Contains(wrong.body, "The code is wrong") {
		t.Fatalf("a wrong code: %d %s", wrong.code, wrong.body)
	}
	k := setup.Key
	a := b.codeStep(wrong, k.At(k.Step(now)+1))
	if a.code != http.StatusSeeOther || a.header.Get("Location") != "/console/alerts" || b.cookies[sessionCookie] == nil {
		t.Fatalf("signing in with the code: %d %s", a.code, a.body)
	}
	got, _, _ := e.st.SignIns(store.SignInFilter{Username: "alice"})
	if len(got) < 2 || got[0].Result != store.SignInSuccess || got[0].Method != store.MethodTOTP || got[1].Result != store.SignInWrongCode {
		t.Fatalf("the sign-in log: %+v", got)
	}

	// the owner requires two-factor sign-in: bob sets it up as he signs in, and sees his recovery codes
	e.srv.Auth.Policy = func() api.SignInPolicy { p := api.DefaultPolicy; p.RequireTwoFactor = true; return p }
	c := e.browser()
	page = c.signInAs("bob", password)
	s := secretRe.FindStringSubmatch(page.body)
	if page.code != http.StatusOK || s == nil || !strings.Contains(page.body, "The owner requires two-factor sign-in") {
		t.Fatalf("setting up at sign-in: %d %s", page.code, page.body)
	}
	secret, err := totp.Decode(s[1])
	if err != nil {
		t.Fatal(err)
	}
	a = c.codeStep(page, totp.New(secret, "", "").Code(now))
	if a.code != http.StatusOK || !strings.Contains(a.body, "Keep these recovery codes somewhere safe") || c.cookies[sessionCookie] == nil {
		t.Fatalf("the recovery codes: %d %s", a.code, a.body)
	}
	if acc, _ := e.st.Account("bob"); !acc.TwoFactorEnabled() || acc.RecoveryCodesLeft() != store.RecoveryCodes {
		t.Fatal("bob's second factor is not on")
	}
}
