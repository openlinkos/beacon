package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// away is a computer of its own, with nothing of Beacon's: a home without a sign-in, and no token.
func away(t *testing.T) (address string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	address = strings.TrimSuffix(os.Getenv("BEACON_URL"), "/")
	t.Setenv("BEACON_URL", "")
	t.Setenv("BEACON_TOKEN", "")
	return address
}

var (
	hiddenField = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
	agentShown  = regexp.MustCompile(`name="as" value="([^"]*)" checked`)
	sentOn      = regexp.MustCompile(`<meta http-equiv="refresh" content="0; url=([^"]*)">`)
)

// allows is alice's browser: it signs her in, takes the page as it stands but for change, and goes where the answer
// sends it, or gives that address to back. The agent the page had chosen goes to chosen.
func allows(t *testing.T, change url.Values, chosen *string, back func(address string) error) func(string) error {
	return func(page string) error {
		jar := map[string]string{}
		do := func(method, address, contentType, body string) (*http.Response, string, error) {
			req, err := http.NewRequest(method, address, strings.NewReader(body))
			if err != nil {
				return nil, "", err
			}
			if contentType != "" {
				req.Header.Set("Content-Type", contentType)
			}
			for k, v := range jar {
				req.AddCookie(&http.Cookie{Name: k, Value: v})
			}
			res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
			if err != nil {
				return nil, "", err
			}
			defer func() { _ = res.Body.Close() }()
			for _, c := range res.Cookies() {
				jar[c.Name] = c.Value
			}
			b, err := io.ReadAll(res.Body)
			return res, string(b), err
		}
		u, _ := url.Parse(page)
		base := u.Scheme + "://" + u.Host
		if res, text, err := do(http.MethodPost, base+"/api/v1/sign-in", "application/json", `{"username": "alice", "password": "correct horse battery"}`); err != nil || res.StatusCode != http.StatusOK {
			t.Errorf("alice's sign-in: %v %s", err, text)
			return err
		}
		_, text, err := do(http.MethodGet, page, "", "")
		if err != nil {
			t.Error(err)
			return err
		}
		form := url.Values{"decision": {"allow"}, "duration": {"1"}}
		for _, m := range hiddenField.FindAllStringSubmatch(text, -1) {
			form.Set(m[1], html.UnescapeString(m[2]))
		}
		if m := agentShown.FindStringSubmatch(text); m != nil {
			form.Set("as", m[1])
			if chosen != nil {
				*chosen = m[1]
			}
		}
		for k, v := range change {
			form[k] = v
		}
		res, text, err := do(http.MethodPost, base+"/oauth/authorize", "application/x-www-form-urlencoded", form.Encode())
		if err != nil {
			t.Errorf("the consent: %v", err)
			return err
		}
		sent := sentOn.FindStringSubmatch(text)
		if res.StatusCode != http.StatusOK || sent == nil {
			t.Errorf("the consent: %d %s", res.StatusCode, text)
			return errors.New("the consent page sends the browser nowhere")
		}
		client := html.UnescapeString(sent[1])
		if back != nil {
			return back(client)
		}
		if _, text, err = do(http.MethodGet, client, "", ""); err != nil || !strings.Contains(text, "You can close this page") {
			t.Errorf("the page at the end: %v %s", err, text)
		}
		return err
	}
}

func signsIn(t *testing.T, open func(string) error, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer // both: what a person, or an agent, sees
	code := login(args, strings.NewReader(""), &out, &out, open)
	return code, out.String()
}

func keptFile(t *testing.T) (path string, kept map[string]signIn) {
	t.Helper()
	path, err := signInsPath()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	return path, kept
}

// ages has the access token of the sign-in run out.
func ages(t *testing.T) {
	t.Helper()
	if err := changeSignIns(t.Context(), func(all map[string]signIn) error {
		for base, in := range all {
			in.Until = time.Now().Add(-time.Minute)
			all[base] = in
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestLogin: an agent's command line signs in through the browser, as the agent it says it is, and vault run then
// works without a token in the environment, until logout. The tokens are in no output, and in a file of the user's alone.
func TestLogin(t *testing.T) {
	s, v, alice, item, _ := vaultRunSetup(t)
	grantRunner(t, v, alice, item, vault.ModeUse)
	if _, err := s.CreateAgent(store.Agent{Name: "newer", Owner: "alice", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	token := os.Getenv("BEACON_TOKEN")
	base := away(t)

	if status, _, errs := runVault(t, "-env", "PW="+item, "true"); status != 2 || !strings.Contains(errs, "beacon login") {
		t.Fatalf("before the sign-in: exit %d, %s", status, errs)
	}
	var chosen string
	status, said := signsIn(t, allows(t, nil, &chosen, nil), base+"/mcp", "-agent", "runner")
	if status != 0 || chosen != "runner" || !strings.Contains(said, "signed in to "+base+" as agent runner of alice") {
		t.Fatalf("exit %d, the page had chosen %q: %s", status, chosen, said)
	}
	path, kept := keptFile(t)
	in := kept[base]
	if in.Agent != "runner" || in.Access == "" || in.Refresh == "" || strings.Contains(said, in.Access) || strings.Contains(said, in.Refresh) {
		t.Errorf("kept %+v, said %s", in, said)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", p, st.Mode(), err)
		}
	}
	works := func(when string) {
		t.Helper()
		if status, out, errs := runVault(t, "-env", "PW="+item, "sh", "-c", `echo "$PW"`); status != 0 || out != "[secret:db: backup]\n" {
			t.Errorf("%s: exit %d, %q %s", when, status, out, errs)
		}
	}
	works("signed in")
	t.Setenv("BEACON_URL", base+"/")
	works("with the address")

	// a token in the environment comes first
	t.Setenv("BEACON_TOKEN", "bcn_nobodys")
	if status, _, errs := runVault(t, "-env", "PW="+item, "true"); status != 1 || strings.Contains(errs, "beacon login") {
		t.Errorf("with a token nobody has: exit %d, %s", status, errs)
	}
	t.Setenv("BEACON_TOKEN", token)
	works("with the agent's token")
	t.Setenv("BEACON_TOKEN", "")
	t.Setenv("BEACON_URL", "https://other.example.com")
	if status, _, errs := runVault(t, "-env", "PW="+item, "true"); status != 2 || !strings.Contains(errs, "not signed in to https://other.example.com") {
		t.Errorf("for another Beacon: exit %d, %s", status, errs)
	}
	t.Setenv("BEACON_URL", "")

	// a new sign-in has the agent chosen, and ends the one before it
	if status, said := signsIn(t, allows(t, nil, &chosen, nil), base); status != 0 || chosen != "runner" || len(s.Grants("runner")) != 1 {
		t.Errorf("again: exit %d, chosen %q, %d sign-ins, %s", status, chosen, len(s.Grants("runner")), said)
	}
	var out, errs bytes.Buffer
	if status := logout(nil, &out, &errs); status != 0 || len(s.Grants("runner")) != 0 {
		t.Errorf("logout: exit %d, %d sign-ins left, %s%s", status, len(s.Grants("runner")), &out, &errs)
	}
	if _, kept := keptFile(t); len(kept) != 0 {
		t.Errorf("kept after logout: %+v", kept)
	}
	if status := logout(nil, &out, &errs); status != 1 {
		t.Errorf("logout of nothing: exit %d", status)
	}
}

// TestLoginLasts: when its access token runs out the sign-in gets another, once however many programs start at the same
// moment, since a refresh token that is used twice ends it.
func TestLoginLasts(t *testing.T) {
	s, v, alice, item, _ := vaultRunSetup(t)
	grantRunner(t, v, alice, item, vault.ModeUse)
	base := away(t)
	if status, said := signsIn(t, allows(t, nil, nil, nil), base, "-agent", "runner"); status != 0 {
		t.Fatal(said)
	}
	_, before := keptFile(t)
	ages(t)
	got := make([]string, 8)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			_, token, err := signedIn(t.Context(), "", "")
			if err != nil {
				t.Error(err)
			}
			got[i] = token
		})
	}
	wg.Wait()
	_, after := keptFile(t)
	for _, token := range got {
		if token != after[base].Access || token == before[base].Access {
			t.Errorf("not the one new token: %q", got)
			break
		}
	}
	if after[base].Agent != "runner" || len(s.Grants("runner")) != 1 {
		t.Errorf("kept %+v, %d sign-ins", after[base], len(s.Grants("runner")))
	}
	if status, _, errs := runVault(t, "-env", "PW="+item, "true"); status != 0 {
		t.Errorf("exit %d: %s", status, errs)
	}
}

// TestLoginEnds: a sign-in that was ended on the agent's page, or whose time is over, is said to be, and its tokens go
// from the file; the next one still has the agent chosen.
func TestLoginEnds(t *testing.T) {
	s, v, alice, item, _ := vaultRunSetup(t)
	grantRunner(t, v, alice, item, vault.ModeUse)
	base := away(t)
	over := func(what string) {
		t.Helper()
		for range 2 {
			if status, _, errs := runVault(t, "-env", "PW="+item, "true"); status == 0 || !strings.Contains(errs, "has ended: run beacon login "+base) {
				t.Errorf("%s: exit %d, %s", what, status, errs)
			}
		}
		if _, kept := keptFile(t); kept[base].Access != "" || kept[base].Refresh != "" {
			t.Errorf("%s: kept %+v", what, kept)
		}
	}
	again := func() {
		t.Helper()
		var chosen string
		if status, said := signsIn(t, allows(t, nil, &chosen, nil), base, "-agent", "runner"); status != 0 || chosen != "runner" {
			t.Fatalf("exit %d, chosen %q: %s", status, chosen, said)
		}
	}
	again()
	if err := s.RevokeGrant(s.Grants("runner")[0].ID); err != nil {
		t.Fatal(err)
	}
	over("ended on the agent's page")

	again()
	s.SetClock(func() time.Time { return time.Now().Add(100 * 24 * time.Hour) }) // the longest it can be allowed for is 90 days
	defer s.SetClock(time.Now)
	over("its time is over")
}

// TestLoginRefused: nothing is kept when the person says no, and an answer that is not to this sign-in is none.
func TestLoginRefused(t *testing.T) {
	vaultRunSetup(t)
	base := away(t)
	status, said := signsIn(t, func(page string) error {
		u, _ := url.Parse(page)
		q := u.Query()
		for _, forged := range []url.Values{{"code": {"x"}, "iss": {base}}, {"code": {"x"}, "state": {"guess"}, "iss": {base}}, {"code": {"x"}, "state": {q.Get("state")}, "iss": {"https://other.example.com"}}} {
			res, err := http.Get(q.Get("redirect_uri") + "?" + forged.Encode())
			if err != nil {
				t.Error(err)
				return err
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("an answer from elsewhere, %v: %s", forged, res.Status)
			}
		}
		return allows(t, url.Values{"decision": {"deny"}}, nil, nil)(page)
	}, base)
	if status != 1 || !strings.Contains(said, "access_denied") {
		t.Errorf("exit %d: %s", status, said)
	}
	if path, _ := signInsPath(); path != "" {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("something is kept: %v", err)
		}
	}
	for _, args := range [][]string{{}, {"ftp://beacon.example.com"}, {base, "more"}, {"https://a:b@beacon.example.com"}} {
		if status, _ := signsIn(t, nil, args...); status != 2 {
			t.Errorf("%q: exit %d", args, status)
		}
	}
}

// TestLoginPasted: a browser on another computer cannot reach this one, and the person pastes the address it ended on.
func TestLoginPasted(t *testing.T) {
	vaultRunSetup(t)
	base := away(t)
	typed, types := io.Pipe()
	defer func() { _ = types.Close() }()
	var out bytes.Buffer
	in, person, err := newSignIn(t.Context(), base, "runner", typed, &out, allows(t, nil, nil, func(address string) error {
		_, err := fmt.Fprintf(types, "what now?\n%s\n", address)
		return err
	}))
	if err != nil || in.Agent != "runner" || person != "alice" || !strings.Contains(out.String(), "That is not the address") {
		t.Errorf("%+v of %s, %v: %s", in, person, err, &out)
	}
}

// TestLoginElsewhere: what is not Beacon, or says it is another one, is sent nothing more.
func TestLoginElsewhere(t *testing.T) {
	away(t)
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, `{"issuer": "https://beacon.example.com"}`)
	}))
	defer srv.Close()
	if status, said := signsIn(t, nil, srv.URL); status != 1 || !strings.Contains(said, "is https://beacon.example.com: sign in there") || len(asked) != 1 {
		t.Errorf("exit %d, asked %q: %s", status, asked, said)
	}
}

// TestSignInsOthersRead: a file others on the computer may read is not used, and not made good in silence.
func TestSignInsOthersRead(t *testing.T) {
	vaultRunSetup(t)
	base := away(t)
	if status, said := signsIn(t, allows(t, nil, nil, nil), base, "-agent", "runner"); status != 0 {
		t.Fatal(said)
	}
	path, _ := keptFile(t)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := signedIn(context.Background(), "", ""); err == nil || !strings.Contains(err.Error(), "others on this computer may read") {
		t.Errorf("%v", err)
	}
}
