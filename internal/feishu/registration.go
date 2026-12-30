package feishu

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Creating the app by scanning is what Feishu calls one-click app creation: a device flow as RFC 8628 has it, at
// Feishu's accounts host. Beacon asks for a page's address (Begin); a person opens it in Feishu, or in a browser
// signed in to Feishu, and confirms; Feishu creates the app in their organisation, publishes its first version, and
// answers Beacon's question (Wait) with the app's ID and secret and the person's open ID in it. The calls are spoken
// by hand, as the official SDK's scene/registration speaks them. What the app may do goes into the page's address, and
// the person sees it there before they confirm.

// Scopes are what the app needs: to send a card to a person or a group, to change it, and to buzz about it.
var Scopes = []string{"im:message:send_as_bot", "im:message:update", "im:message.urgent"}

// SendScope is the one without which nothing reaches anybody.
const SendScope = "im:message:send_as_bot"

var (
	// ErrDenied means the person refused on Feishu's page.
	ErrDenied = errors.New("the creation of the app was refused in Feishu")
	// ErrExpired means nobody confirmed while the page was open.
	ErrExpired = errors.New("nobody confirmed in Feishu in time")
	// ErrUnreachable means Feishu's accounts host gave no answer.
	ErrUnreachable = errors.New("no answer from Feishu")
	// ErrUnexpected means Feishu answered what Beacon does not know: the flow has changed, or it was refused in a way of
	// its own. Nothing is guessed from such an answer.
	ErrUnexpected = errors.New("an unexpected answer from Feishu")
)

// The accounts hosts of Feishu and Lark, two services with the same calls.
var (
	feishuAccounts = "https://accounts.feishu.cn"
	larkAccounts   = "https://accounts.larksuite.com"
)

const (
	registrationPath  = "/oauth/v1/app/registration"
	registrationReply = 64 << 10 // the longest answer read
	registrationCall  = 10 * time.Second

	defaultInterval = 5 * time.Second
	longestInterval = time.Minute
	defaultOpen     = 10 * time.Minute // when Feishu does not say how long the page is open
	longestOpen     = time.Hour
)

// Registrar asks Feishu for an app. The zero value speaks to Feishu and Lark themselves.
type Registrar struct {
	Accounts func(domain string) string                              // the accounts host of feishu or lark; nil: their own
	Pause    func(ctx context.Context, d time.Duration) error        // between two questions; nil: a timer
	Do       func(req *http.Request) (res *http.Response, err error) // nil: a client of its own that follows no redirect
}

// Registration is an app being created: the page where a person confirms it, for as long as it is open.
type Registration struct {
	URL      string
	Open     time.Duration
	Answered func(answer string) // told, by Wait, of each answer that leaves it waiting: one of the words below; nil: nobody

	device   string // what the answer is asked for with; whoever has it gets the app's secret
	domain   string
	interval time.Duration
}

// What Feishu answers while it is waited for, in one word. Nothing else of an answer is told, as answers hold secrets.
const (
	AnswerPending     = "pending"     // nobody has confirmed yet
	AnswerSlowDown    = "slow_down"   // nor yet, and Beacon asks too often
	AnswerUnreachable = "unreachable" // there was none, or only that Feishu is busy
	AnswerEmpty       = "empty"       // a success without the app, which says nothing of why
)

// NewApp is the app a person created. Domain is feishu or lark, as their organisation is on one or the other.
type NewApp struct {
	ID, Secret, Domain string
	OpenID             string // of whoever confirmed, in this app
}

// noRedirect answers a redirect as it came: an answer from anywhere but the accounts host is none.
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// AppURL is the page of an app on its open platform: auth (its permissions), version (its versions and who may use it)
// or baseinfo (its credentials).
func AppURL(domain, appID, page string) string {
	return BaseURL(domain) + "/app/" + url.PathEscape(appID) + "/" + page
}

// ScopesURL is the page of an app's permissions with those named chosen, as Feishu's own errors link to it.
func ScopesURL(domain, appID string, scopes []string) string {
	q := url.Values{"q": {strings.Join(scopes, ",")}, "op_from": {"openapi"}, "token_type": {"tenant"}}
	return AppURL(domain, appID, "auth") + "?" + q.Encode()
}

// Begin asks for a page that creates an app called name, with about below it, in domain (feishu or lark).
func (r *Registrar) Begin(ctx context.Context, domain, name, about string) (*Registration, error) {
	var out struct {
		refusal
		DeviceCode string `json:"device_code"`
		Page       string `json:"verification_uri_complete"`
		ExpiresIn  int    `json:"expires_in"`
		ExpireIn   int    `json:"expire_in"` // as the SDK reads it
		Interval   int    `json:"interval"`
	}
	status, err := r.ask(ctx, domain, url.Values{"action": {"begin"}, "archetype": {"PersonalAgent"},
		"auth_method": {"client_secret"}, "request_user_info": {"open_id"}}, &out)
	switch {
	case err != nil:
		return nil, err
	case out.Error != "":
		return nil, unexpected(status, out.refusal)
	case out.DeviceCode == "" || out.Page == "":
		return nil, fmt.Errorf("%w: HTTP %d without a page to confirm on", ErrUnexpected, status)
	}
	page, err := confirmPage(out.Page, name, about)
	if err != nil {
		return nil, err
	}
	reg := &Registration{URL: page, device: out.DeviceCode, domain: domain, interval: defaultInterval, Open: defaultOpen}
	if s := cmp.Or(out.ExpiresIn, out.ExpireIn); s > 0 {
		reg.Open = time.Duration(min(s, int(longestOpen/time.Second))) * time.Second
	}
	if s := out.Interval; s > 0 {
		reg.interval = time.Duration(min(s, int(longestInterval/time.Second))) * time.Second
	}
	return reg, nil
}

// Wait asks at Feishu's interval until the person has confirmed or refused, or ctx is over: ErrDenied, ErrExpired and
// ErrUnexpected end it, and an answer that does not come is asked for again. An organisation on Lark is answered by
// Lark's accounts host, whichever the page was from. With ErrUnexpected the app may have been made all the same: its ID
// is answered then, for whoever goes on by hand.
func (r *Registrar) Wait(ctx context.Context, reg *Registration) (NewApp, error) {
	domain, interval, moved := reg.domain, reg.interval, reg.domain == "lark"
	told := func(answer string) {
		if reg.Answered != nil {
			reg.Answered(answer)
		}
	}
	for {
		if err := r.Rest(ctx, interval); err != nil {
			return NewApp{}, err
		}
		var out answered
		status, err := r.ask(ctx, domain, url.Values{"action": {"poll"}, "device_code": {reg.device}}, &out)
		if err == nil && out.User.Brand == "lark" && !moved { // at once, as the SDK does
			domain, moved = "lark", true
			status, err = r.ask(ctx, domain, url.Values{"action": {"poll"}, "device_code": {reg.device}}, &out)
		}
		switch {
		case ctx.Err() != nil:
			return NewApp{}, ctx.Err()
		case errors.Is(err, ErrUnreachable):
			told(AnswerUnreachable)
			interval = min(interval*2, longestInterval)
			continue
		case err != nil:
			return NewApp{}, err
		}
		switch out.Error {
		case "authorization_pending":
			told(AnswerPending)
		case "slow_down":
			told(AnswerSlowDown)
			interval = min(interval+5*time.Second, longestInterval)
		case "access_denied":
			return NewApp{}, ErrDenied
		case "expired_token":
			return NewApp{}, ErrExpired
		case "":
			if out.ID == "" && out.Secret == "" && status/100 == 2 {
				told(AnswerEmpty)
				continue // nothing yet, which the SDKs take for pending as well
			}
			app := NewApp{ID: out.ID, Secret: out.Secret, OpenID: out.User.OpenID, Domain: domain}
			if out.User.Brand == "feishu" || out.User.Brand == "lark" {
				app.Domain = out.User.Brand
			}
			switch {
			case !strings.HasPrefix(app.ID, "cli_"):
				return NewApp{}, fmt.Errorf("%w: HTTP %d without the app's ID", ErrUnexpected, status)
			case app.Secret == "":
				return NewApp{ID: app.ID, Domain: app.Domain}, fmt.Errorf("%w: the app %s without its secret", ErrUnexpected, app.ID)
			case !strings.HasPrefix(app.OpenID, "ou_"):
				return NewApp{ID: app.ID, Domain: app.Domain}, fmt.Errorf("%w: the app %s without the open ID of whoever confirmed", ErrUnexpected, app.ID)
			}
			return app, nil
		default:
			return NewApp{}, unexpected(status, out.refusal)
		}
	}
}

type refusal struct {
	Error string `json:"error"`
	Why   string `json:"error_description"`
}

type answered struct {
	refusal
	ID     string `json:"client_id"`
	Secret string `json:"client_secret"`
	User   struct {
		OpenID string `json:"open_id"`
		Brand  string `json:"tenant_brand"`
	} `json:"user_info"`
}

func unexpected(status int, no refusal) error {
	text := printable(no.Error)
	if why := printable(no.Why); why != "" {
		text += ": " + why
	}
	return fmt.Errorf("%w: HTTP %d, %s", ErrUnexpected, status, text)
}

// printable is a short text of Feishu's, in one line.
func printable(text string) string {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)), " ")
	if r := []rune(text); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return text
}

// ask makes one of the flow's calls. An error never has what was sent or answered: both hold secrets.
func (r *Registrar) ask(ctx context.Context, domain string, form url.Values, out any) (status int, err error) {
	ctx, cancel := context.WithTimeout(ctx, registrationCall)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.accounts(domain)+registrationPath, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	do := r.Do
	if do == nil {
		do = noRedirect.Do
	}
	res, err := do(req)
	if err != nil {
		var at *url.Error
		if errors.As(err, &at) {
			err = at.Err
		}
		return 0, fmt.Errorf("%w at %s: %w", ErrUnreachable, req.URL.Host, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return res.StatusCode, fmt.Errorf("%w at %s: HTTP %d", ErrUnreachable, req.URL.Host, res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, registrationReply))
	if err != nil {
		return res.StatusCode, fmt.Errorf("%w at %s: the answer broke off", ErrUnreachable, req.URL.Host)
	}
	if json.Unmarshal(body, out) != nil {
		return res.StatusCode, fmt.Errorf("%w at %s: HTTP %d", ErrUnexpected, req.URL.Host, res.StatusCode)
	}
	return res.StatusCode, nil
}

func (r *Registrar) accounts(domain string) string {
	switch {
	case r.Accounts != nil:
		return r.Accounts(domain)
	case domain == "lark":
		return larkAccounts
	}
	return feishuAccounts
}

// Rest lets d go by, or answers why ctx is over.
func (r *Registrar) Rest(ctx context.Context, d time.Duration) error {
	if r.Pause != nil {
		return r.Pause(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// confirmPage is Feishu's page with what the app is to be: its name and description, which the person may change there,
// the permissions and the callback Beacon needs in place of the page's own long list, and always a new app. A page
// anywhere but at Feishu or Lark is none a person is sent to.
func confirmPage(page, name, about string) (string, error) {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !feishuHost(u.Hostname()) {
		return "", fmt.Errorf("%w: a page to confirm on that is not Feishu's", ErrUnexpected)
	}
	wants, err := addons()
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("from", "sdk")
	q.Set("tp", "sdk")
	q.Set("source", "go-sdk/beacon")
	q.Set("name", name)
	q.Set("desc", about)
	q.Set("addons", wants)
	q.Set("createOnly", "true")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func feishuHost(host string) bool {
	host = strings.ToLower(host)
	return strings.HasSuffix(host, ".feishu.cn") || strings.HasSuffix(host, ".larksuite.com")
}

// addons says what the app may do and hears of, as the page reads it: JSON, gzip, base64url. Without preset false the
// page would add its template's permissions, to read messages, documents and more.
func addons() (string, error) {
	b, err := json.Marshal(map[string]any{
		"preset":    false,
		"scopes":    map[string]any{"tenant": Scopes},
		"callbacks": map[string]any{"items": []string{"card.action.trigger"}},
	})
	if err != nil {
		return "", err
	}
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	if _, err := w.Write(b); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(packed.Bytes()), nil
}
