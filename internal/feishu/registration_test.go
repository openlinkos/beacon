package feishu

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"

	"github.com/openlinkos/beacon/internal/testutil/fakefeishu"
)

// TestRegistration: a page is asked for as the official SDK asks, says what the app needs and no more, and once a
// person confirmed, the app's credentials and their open ID are answered.
func TestRegistration(t *testing.T) {
	t.Parallel()
	f := fakefeishu.New(t)
	r := &Registrar{Accounts: f.Address, Pause: f.Pause}
	reg, err := r.Begin(t.Context(), "feishu", "Beacon", "Alert cards")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(reg.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	wants := q.Get("addons")
	q.Del("addons")
	if got := u.Scheme + "://" + u.Host + u.Path + "?" + q.Encode(); got != "https://open.feishu.cn/page/launcher?createOnly=true&desc=Alert+cards&from=sdk&name=Beacon&source=go-sdk%2Fbeacon&tp=sdk&user_code=TEST-CODE" {
		t.Errorf("the page %s", got)
	}
	packed, err := base64.RawURLEncoding.DecodeString(wants)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(strings.NewReader(string(packed)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var got any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"preset": false, "scopes": map[string]any{"tenant": []any{"im:message:send_as_bot", "im:message:update", "im:message.urgent"}},
		"callbacks": map[string]any{"items": []any{"card.action.trigger"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the page asks for %s", b)
	}
	if reg.Open != time.Hour || reg.interval != 5*time.Second || strings.Contains(reg.URL, fakefeishu.DeviceCode) {
		t.Errorf("open for %s, asked every %s, %s", reg.Open, reg.interval, reg.URL)
	}
	f.Confirm(fakefeishu.App{ID: "cli_a1", Secret: "s3cret-a1", OpenID: "ou_alice", Brand: "feishu"})
	app, err := r.Wait(t.Context(), reg)
	if want := (NewApp{ID: "cli_a1", Secret: "s3cret-a1", Domain: "feishu", OpenID: "ou_alice"}); err != nil || app != want {
		t.Errorf("%+v %v", app, err)
	}
}

// TestRegistrationOnLark: whichever host the page was from, an organisation on Lark is answered by Lark's.
func TestRegistrationOnLark(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"feishu", "lark"} {
		f := fakefeishu.New(t)
		r := &Registrar{Accounts: f.Address, Pause: f.Pause}
		reg, err := r.Begin(t.Context(), from, "Beacon", "")
		if err != nil {
			t.Fatal(err)
		}
		f.Confirm(fakefeishu.App{ID: "cli_b2", Secret: "s3cret-b2", OpenID: "ou_bob", Brand: "lark"})
		app, err := r.Wait(t.Context(), reg)
		if err != nil || app.ID != "cli_b2" || app.Domain != "lark" {
			t.Errorf("from %s: %+v %v", from, app, err)
		}
		asked := f.Asked()
		if first, last := asked[0].Get("brand"), asked[len(asked)-1].Get("brand"); first != from || last != "lark" {
			t.Errorf("from %s: began at %s, ended at %s", from, first, last)
		}
	}
}

// TestRegistrationEnds: a refusal and an expiry have errors of their own, anything Beacon does not know ends the flow
// and says so, and no error shows what the flow is asked with or what it gave.
func TestRegistrationEnds(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-c3"
	json := func(status int, text string) func(string) (int, any) {
		return func(string) (int, any) { return status, text }
	}
	for name, x := range map[string]struct {
		answer func(string) (int, any)
		want   error
		says   string
		id     string
	}{
		"refused":           {json(400, `{"error": "access_denied"}`), ErrDenied, "", ""},
		"expired":           {json(400, `{"error": "expired_token"}`), ErrExpired, "", ""},
		"another error":     {json(400, `{"error": "tenant_blocked", "error_description": "not\nfor \u001b[1mtest tenants"}`), ErrUnexpected, "HTTP 400, tenant_blocked: not for [1mtest tenants", ""},
		"a page":            {json(200, `<html>moved</html>`), ErrUnexpected, "HTTP 200", ""},
		"gone":              {json(404, `{"code": 404, "msg": "no such path"}`), ErrUnexpected, "HTTP 404", ""},
		"another app's id":  {json(200, `{"client_id": "app_1", "client_secret": "`+secret+`", "user_info": {"open_id": "ou_c"}}`), ErrUnexpected, "without the app's ID", ""},
		"no secret":         {json(200, `{"client_id": "cli_c3", "user_info": {"open_id": "ou_c"}}`), ErrUnexpected, "cli_c3 without its secret", "cli_c3"},
		"nobody's open ID":  {json(200, `{"client_id": "cli_c3", "client_secret": "`+secret+`"}`), ErrUnexpected, "cli_c3 without the open ID", "cli_c3"},
		"a union ID for it": {json(200, `{"client_id": "cli_c3", "client_secret": "`+secret+`", "user_info": {"open_id": "on_c"}}`), ErrUnexpected, "cli_c3 without the open ID", "cli_c3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := fakefeishu.New(t)
			r := &Registrar{Accounts: f.Address, Pause: f.Pause}
			reg, err := r.Begin(t.Context(), "feishu", "Beacon", "")
			if err != nil {
				t.Fatal(err)
			}
			f.Answer(x.answer)
			app, err := r.Wait(t.Context(), reg)
			if !errors.Is(err, x.want) || !strings.Contains(err.Error(), x.says) || app.ID != x.id || app.Secret != "" {
				t.Errorf("%+v %v", app, err)
			}
			if text := err.Error(); strings.Contains(text, secret) || strings.Contains(text, fakefeishu.DeviceCode) {
				t.Errorf("the error shows a secret: %s", text)
			}
		})
	}
}

// TestRegistrationPace: the questions keep Feishu's interval, slower when it says so and while it does not answer, and
// end with their context.
func TestRegistrationPace(t *testing.T) {
	t.Parallel()
	f := fakefeishu.New(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var paused []time.Duration
	answers := []func() (int, any){
		func() (int, any) { return 400, map[string]any{"error": "authorization_pending"} },
		func() (int, any) { return 400, map[string]any{"error": "slow_down"} },
		func() (int, any) { return 200, map[string]any{} }, // which the SDKs take for pending
		func() (int, any) { return 503, "busy" },
		func() (int, any) { return 400, map[string]any{"error": "authorization_pending"} },
	}
	r := &Registrar{Accounts: f.Address, Pause: func(ctx context.Context, d time.Duration) error {
		paused = append(paused, d)
		if len(paused) > len(answers) {
			stop()
			return ctx.Err()
		}
		f.Answer(func(string) (int, any) { return answers[len(paused)-1]() })
		return nil
	}}
	reg, err := r.Begin(ctx, "feishu", "Beacon", "")
	if err != nil {
		t.Fatal(err)
	}
	if app, err := r.Wait(ctx, reg); !errors.Is(err, context.Canceled) || app != (NewApp{}) {
		t.Errorf("%+v %v", app, err)
	}
	if want := []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second, 20 * time.Second, 20 * time.Second}; !reflect.DeepEqual(paused, want) {
		t.Errorf("paused %v", paused)
	}
}

// TestRegistrationAnswers: each answer that leaves it waiting is told in one word, in order; the one that ends it is
// Wait's own to answer.
func TestRegistrationAnswers(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-d4"
	f := fakefeishu.New(t)
	is := func(status int, text string) func() {
		return func() { f.Answer(func(string) (int, any) { return status, text }) }
	}
	cut := false // no answer at all to the next question
	next := []func(){
		func() {}, // as it is before anybody confirms
		is(400, `{"error": "slow_down"}`),
		is(200, `{}`),
		is(200, `{"user_info": {"open_id": "ou_d", "tenant_brand": "feishu"}}`),
		is(503, `{"client_secret": "`+secret+`"}`),
		is(429, ``),
		func() { cut = true },
		func() { f.Again() },
		func() { f.Confirm(fakefeishu.App{ID: "cli_d4", Secret: secret, OpenID: "ou_d", Brand: "feishu"}) },
	}
	r := &Registrar{Accounts: f.Address,
		Pause: func(context.Context, time.Duration) error {
			cut = false
			next[0]()
			next = next[1:]
			return nil
		},
		Do: func(req *http.Request) (*http.Response, error) {
			if cut {
				return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: context.DeadlineExceeded}
			}
			return noRedirect.Do(req)
		}}
	reg, err := r.Begin(t.Context(), "feishu", "Beacon", "")
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	reg.Answered = func(answer string) { told = append(told, answer) }
	if app, err := r.Wait(t.Context(), reg); err != nil || app.ID != "cli_d4" {
		t.Errorf("%+v %v", app, err)
	}
	if want := []string{"pending", "slow_down", "empty", "empty", "unreachable", "unreachable", "unreachable", "pending"}; !reflect.DeepEqual(told, want) {
		t.Errorf("told %q", told)
	}

	// an organisation on Lark is asked about twice at once, which is one answer, Lark's
	told, next = nil, []func(){
		func() {
			f.Answer(func(brand string) (int, any) {
				if brand == "lark" {
					return 400, `{"error": "authorization_pending"}`
				}
				return 200, `{"user_info": {"tenant_brand": "lark"}}`
			})
		},
		is(400, `{"error": "access_denied"}`),
	}
	if _, err := r.Wait(t.Context(), reg); !errors.Is(err, ErrDenied) || !reflect.DeepEqual(told, []string{"pending"}) {
		t.Errorf("on Lark: told %q, %v", told, err)
	}
}

// TestRegistrationBegins: no page is shown that Feishu did not answer, or that is not at Feishu or Lark.
func TestRegistrationBegins(t *testing.T) {
	t.Parallel()
	page := func(at string) map[string]any {
		return map[string]any{"device_code": fakefeishu.DeviceCode, "verification_uri_complete": at, "expire_in": 60}
	}
	for name, x := range map[string]struct {
		status int
		answer any
		want   error
	}{
		"an error":        {400, map[string]any{"error": "invalid_client"}, ErrUnexpected},
		"a page":          {200, "<html></html>", ErrUnexpected},
		"a redirect":      {302, "", ErrUnexpected},
		"nothing":         {200, map[string]any{}, ErrUnexpected},
		"busy":            {502, "", ErrUnreachable},
		"too often":       {429, "", ErrUnreachable},
		"elsewhere":       {200, page("https://feishu.cn.example.com/page/launcher?user_code=X"), ErrUnexpected},
		"without TLS":     {200, page("http://open.feishu.cn/page/launcher?user_code=X"), ErrUnexpected},
		"with a user":     {200, page("https://open.feishu.cn@example.com/page?user_code=X"), ErrUnexpected},
		"a lark page":     {200, page("https://open.larksuite.com/page/launcher?user_code=X"), nil},
		"open for longer": {200, map[string]any{"device_code": "v1:x", "verification_uri_complete": "https://open.feishu.cn/page/cli?user_code=X", "expires_in": 1 << 40, "interval": 1 << 40}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := fakefeishu.New(t)
			f.AnswerBegin(func() (int, any) { return x.status, x.answer })
			reg, err := (&Registrar{Accounts: f.Address}).Begin(t.Context(), "feishu", "Beacon", "")
			if !errors.Is(err, x.want) || (err == nil) != (x.want == nil) {
				t.Fatalf("%+v %v", reg, err)
			}
			if err == nil && (reg.Open > time.Hour || reg.interval > time.Minute) {
				t.Errorf("open for %s, asked every %s", reg.Open, reg.interval)
			}
		})
	}
	gone := &Registrar{Do: func(*http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Post", URL: "https://accounts.feishu.cn/x", Err: errors.New("connection refused")}
	}}
	if _, err := gone.Begin(t.Context(), "feishu", "Beacon", ""); !errors.Is(err, ErrUnreachable) || err.Error() != "no answer from Feishu at accounts.feishu.cn: connection refused" {
		t.Error(err)
	}
	if _, err := gone.Begin(t.Context(), "lark", "Beacon", ""); err == nil || !strings.Contains(err.Error(), "accounts.larksuite.com") {
		t.Error(err)
	}
}

// TestGranted: the permissions the app asks for as itself, with whether each was granted.
func TestGranted(t *testing.T) {
	t.Parallel()
	f := fakefeishu.New(t)
	f.Grant(1, "im:message:send_as_bot")
	f.Grant(2, "im:message.urgent")
	c := &Client{c: lark.NewClient("cli_a1", "x", lark.WithOpenBaseUrl(f.Open())), count: func() {}}
	got, err := c.Granted(t.Context())
	if want := map[string]bool{"im:message:send_as_bot": true, "im:message.urgent": false}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%v %v", got, err)
	}
	if at := ScopesURL("lark", "cli_a1", []string{"im:message.urgent"}); at != "https://open.larksuite.com/app/cli_a1/auth?op_from=openapi&q=im%3Amessage.urgent&token_type=tenant" {
		t.Error(at)
	}
}
