package api

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/passwords"
	"github.com/openlinkos/beacon/internal/store"
)

// fakeHIBP is Have I Been Pwned's range API knowing one breached password; down makes it fail. It
// keeps the prefixes it was asked for.
type fakeHIBP struct {
	mu    sync.Mutex
	down  bool
	asked []string
}

func (f *fakeHIBP) serve(t *testing.T, breached string) *httptest.Server {
	t.Helper()
	sum := sha1.Sum([]byte(breached))
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, strings.TrimPrefix(r.URL.Path, "/range/"))
		down := f.down
		f.mu.Unlock()
		if down || r.Header.Get("Add-Padding") != "true" {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintf(w, "%s:7\r\n%s:0\r\n", h[5:], strings.Repeat("0", 35))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeHIBP) setDown(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

// TestPasswordRules: each of the owner's rules refuses a new password with its own code and words,
// when a password is changed, chosen with an invitation or a reset link, or set by an owner; the
// breach check sends five hex digits and refuses rather than lets a password through unchecked.
func TestPasswordRules(t *testing.T) {
	e, c, pol, srv := signInEnv(t)
	srv.Console = cookieConsole{srv}
	people(t, e)
	const breached = "Tumble-Orbit-Velvet-41"
	var hibp fakeHIBP
	api := hibp.serve(t, breached)
	srv.Auth.Breaches = &passwords.Breaches{Base: api.URL, Client: api.Client()}

	b := signInAs(t, c, "bob", firefox)
	change := func(next string) (int, map[string]any) {
		t.Helper()
		return b.do("PUT", "/api/v1/me/password", fmt.Sprintf(`{"current_password": "correct horse battery", "new_password": %q}`, next))
	}
	refused := func(next, code, words string) {
		t.Helper()
		got, out := change(next)
		if got != http.StatusBadRequest || out["code"] != code || !strings.Contains(fmt.Sprint(out["error"]), words) {
			t.Errorf("%q: %d %v, want %s", next, got, out, code)
		}
	}
	// without rules, Beacon's own
	refused("too short", "password.weak", "shorter than 10 characters")
	if _, out := b.do("GET", "/api/v1/me", ""); fmt.Sprint(out["password_rules"]) != "map[min_character_kinds:0 min_length:10 min_strength:0 refuse_breached:false]" {
		t.Errorf("the rules shown: %v", out["password_rules"])
	}
	// each rule
	pol.Password = passwords.Rules{MinLength: 14}
	refused("too short", "password.too_short", "the 14 characters")
	refused("thirteen char", "password.too_short", "the 14 characters")
	pol.Password = passwords.Rules{MinLength: 12, MinKinds: 3}
	refused("all lower case words", "password.too_few_kinds", "has 2 of the four kinds")
	pol.Password = passwords.Rules{MinLength: 12, MinStrength: 3}
	refused("Password12345!", "password.too_guessable", "strength is 0 of 4")
	refused("bob-bob-bob-2024", "password.too_guessable", "too easy to guess")
	pol.Password = passwords.Rules{MinLength: 12, RefuseBreached: true}
	refused(breached, "password.breached", "known data breaches")
	hibp.mu.Lock()
	for _, prefix := range hibp.asked {
		if len(prefix) != 5 {
			t.Errorf("more than five hex digits left Beacon: %q", prefix)
		}
	}
	hibp.mu.Unlock()
	hibp.setDown(true)
	if got, out := change("a fine long passphrase"); got != http.StatusServiceUnavailable || out["code"] != "password.check_unavailable" {
		t.Errorf("the breach check down: %d %v", got, out)
	}
	hibp.setDown(false)
	if _, out := b.do("GET", "/api/v1/me", ""); out["password_rules"].(map[string]any)["refuse_breached"] != true {
		t.Errorf("the rules shown: %v", out["password_rules"])
	}

	// an invitation, its page showing the rules
	pol.Password = passwords.Rules{MinLength: 12, MinKinds: 3, RefuseBreached: true}
	inv, err := e.Bridge.Invite(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, "viewer", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	code := u.Query().Get("code")
	if got, out := c.do("GET", "/api/v1/links/"+code, "", ""); got != http.StatusOK || out["password_rules"].(map[string]any)["min_character_kinds"] != float64(3) {
		t.Fatalf("the invitation's page: %d %v", got, out)
	}
	if got, out := c.do("POST", "/api/v1/links/"+code, "", `{"username": "carol", "password": "all lower case words"}`); got != http.StatusBadRequest || out["code"] != "password.too_few_kinds" {
		t.Errorf("joining: %d %v", got, out)
	}
	if got, out := c.do("POST", "/api/v1/links/"+code, "", `{"username": "carol", "password": "`+breached+`"}`); got != http.StatusBadRequest || out["code"] != "password.breached" {
		t.Errorf("joining with a breached password: %d %v", got, out)
	}
	if got, out := c.do("POST", "/api/v1/links/"+code, "", `{"username": "carol", "password": "Carol's own 7 words"}`); got != http.StatusOK {
		t.Errorf("joining: %d %v", got, out)
	}
	// a reset link
	reset, _, err := e.Store.CreateResetLink("alice", store.LinkMaker{Name: "test", Key: store.LinkCLI})
	if err != nil {
		t.Fatal(err)
	}
	if got, out := c.do("GET", "/api/v1/links/"+reset, "", ""); got != http.StatusOK || out["password_rules"] == nil {
		t.Errorf("the reset page: %d %v", got, out)
	}
	if got, out := c.do("POST", "/api/v1/links/"+reset, "", `{"password": "short Pass1"}`); got != http.StatusBadRequest || out["code"] != "password.too_short" {
		t.Errorf("a reset: %d %v", got, out)
	}
	// set by an owner, or anyone else, through the store
	var re *passwords.RuleError
	if err := e.Store.SetPassword("alice", "all lower case words", ""); !errors.As(err, &re) || re.Rule != passwords.RuleKinds {
		t.Errorf("set by an owner: %v", err)
	}
	// a password that meets them all
	if got, out := change("Another 7 horses, battery"); got != http.StatusOK {
		t.Errorf("a good password: %d %v", got, out)
	}
}

// TestPasswordBelowRulesNote: a password that no longer meets the rules is noted at sign-in, while the
// same rules stand, and the note goes with a new password.
func TestPasswordBelowRulesNote(t *testing.T) {
	e, c, pol, srv := signInEnv(t)
	srv.Console = cookieConsole{srv}
	people(t, e)
	var hibp fakeHIBP
	api := hibp.serve(t, "correct horse battery")
	srv.Auth.Breaches = &passwords.Breaches{Base: api.URL, Client: api.Client()}
	below := func(b *browser) any {
		t.Helper()
		_, out := b.do("GET", "/api/v1/me", "")
		return out["password_below_rules"]
	}
	b := signInAs(t, c, "bob", firefox)
	if below(b) != nil {
		t.Fatal("a note without rules")
	}
	pol.Password = passwords.Rules{MinLength: 10, MinKinds: 3}
	if below(b) != nil {
		t.Error("the note before the next sign-in")
	}
	b = signInAs(t, c, "bob", firefox) // "correct horse battery": lower case and spaces
	if below(b) != true {
		t.Fatal("no note after signing in")
	}
	if a, _ := e.Store.Account("bob"); a.PasswordUnmet != pol.Password.Fingerprint() || strings.Contains(fmt.Sprint(a), "horse") {
		t.Errorf("kept: %q", a.PasswordUnmet)
	}
	pol.Password = passwords.Rules{MinLength: 10, MinKinds: 2}
	if below(b) != nil {
		t.Error("the note under other rules")
	}
	pol.Password = passwords.Rules{MinLength: 10, MinKinds: 3}
	if below(b) != true {
		t.Error("the note under the same rules again")
	}
	// breached: told at sign-in too
	pol.Password = passwords.Rules{MinLength: 10, RefuseBreached: true}
	b = signInAs(t, c, "bob", firefox)
	if below(b) != true {
		t.Error("a breached password not noted")
	}
	// the breach check down: what was found before stays
	hibp.setDown(true)
	b = signInAs(t, c, "bob", firefox)
	if below(b) != true {
		t.Error("the note went while the check was down")
	}
	hibp.setDown(false)
	// a new password clears it
	pol.Password = passwords.Rules{MinLength: 10, MinKinds: 3}
	b = signInAs(t, c, "bob", firefox)
	if got, out := b.do("PUT", "/api/v1/me/password", `{"current_password": "correct horse battery", "new_password": "Correct horse battery 9"}`); got != http.StatusOK {
		t.Fatalf("a new password: %d %v", got, out)
	}
	if below(b) != nil {
		t.Error("the note stays after a new password")
	}
}

func TestPolicyOfPasswordRules(t *testing.T) {
	c := &config.Config{}
	c.Security.Password = passwords.Rules{MinLength: 16, MinKinds: 2, MinStrength: 3, RefuseBreached: true}
	if p := PolicyOf(c); p.Password != c.Security.Password {
		t.Errorf("the rules: %+v", p.Password)
	}
	if p := PolicyOf(nil); !p.Password.IsDefault() {
		t.Errorf("without settings: %+v", p.Password)
	}
}
