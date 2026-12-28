package mail

import (
	"bytes"
	"context"
	"html/template"
	"regexp"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// letter is what one message says, written once for its plain text and its HTML: a subject, which is
// also its heading; paragraphs; a code to enter, shown large; facts (what, when, from where); at most one
// action, a link with what it does; more paragraphs; and a footer saying where it comes from.
type letter struct {
	Lang    i18n.Lang
	Subject string
	Lines   []string
	Code    string
	Facts   []fact
	Action  *action
	After   []string
	Footer  []string
}

type fact struct{ Label, Value string }

type action struct{ Label, URL string }

// page is the HTML part. html/template escapes every value, and keeps the action's address to http and
// https.
var page = template.Must(template.New("mail").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:24px 12px;background:#f5f5f4;color:#1c1917;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,'PingFang SC','Microsoft YaHei',sans-serif;font-size:15px;line-height:1.5">
<div style="max-width:560px;margin:0 auto;background:#ffffff;border:1px solid #e7e5e4;border-radius:8px;padding:24px">
<h1 style="margin:0 0 16px;font-size:19px;line-height:1.3">{{.Subject}}</h1>
{{range .Lines}}<p style="margin:0 0 12px">{{.}}</p>
{{end}}{{with .Code}}<p style="margin:4px 0 16px;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:28px;font-weight:700;letter-spacing:6px">{{.}}</p>
{{end}}{{if .Facts}}<table role="presentation" style="border-collapse:collapse;margin:4px 0 16px">
{{range .Facts}}<tr><td style="padding:2px 16px 2px 0;color:#57534e;vertical-align:top;white-space:nowrap">{{.Label}}</td><td style="padding:2px 0;word-break:break-word">{{.Value}}</td></tr>
{{end}}</table>
{{end}}{{with .Action}}<p style="margin:20px 0 8px"><a href="{{.URL}}" style="display:inline-block;background:#1c1917;color:#ffffff;text-decoration:none;font-weight:600;padding:10px 18px;border-radius:6px">{{.Label}}</a></p>
<p style="margin:0 0 16px;font-size:13px;color:#57534e;word-break:break-all">{{.URL}}</p>
{{end}}{{range .After}}<p style="margin:0 0 12px">{{.}}</p>
{{end}}<hr style="border:0;border-top:1px solid #e7e5e4;margin:20px 0 12px">
{{range .Footer}}<p style="margin:0 0 6px;font-size:12px;color:#78716c">{{.}}</p>
{{end}}</div>
</body></html>
`))

// render writes the letter as plain text and as HTML.
func (l letter) render() (text, html string, err error) {
	var t strings.Builder
	t.WriteString(l.Subject + "\n\n")
	for _, p := range l.Lines {
		t.WriteString(p + "\n\n")
	}
	if l.Code != "" {
		t.WriteString("    " + l.Code + "\n\n")
	}
	if len(l.Facts) > 0 {
		for _, f := range l.Facts {
			t.WriteString(f.Label + ": " + f.Value + "\n")
		}
		t.WriteString("\n")
	}
	if l.Action != nil {
		t.WriteString(l.Action.Label + ":\n" + l.Action.URL + "\n\n")
	}
	for _, p := range l.After {
		t.WriteString(p + "\n\n")
	}
	t.WriteString("-- \n")
	for _, p := range l.Footer {
		t.WriteString(p + "\n")
	}
	var h bytes.Buffer
	if err := page.Execute(&h, struct {
		letter
		Lang string
	}{l, l.Lang.HTML()}); err != nil {
		return "", "", err
	}
	return t.String(), h.String(), nil
}

// when writes a time in Beacon's time zone, with its offset from UTC.
func when(t time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.UTC
	}
	return t.In(loc).Format("2006-01-02 15:04 (UTC-07:00)")
}

var (
	edgeRe    = regexp.MustCompile(`Edg(e|A|iOS)?/`)
	firefoxRe = regexp.MustCompile(`Firefox/|FxiOS/`)
	chromeRe  = regexp.MustCompile(`Chrome/|CriOS/`)
	safariRe  = regexp.MustCompile(`Safari/`)
)

// browser says a user agent in a few words, the browser and the system, as the console does.
func browser(ua string) string {
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return ""
	}
	name := strings.FieldsFunc(ua, func(r rune) bool { return r == ' ' || r == '/' })[0]
	switch {
	case edgeRe.MatchString(ua):
		name = "Edge"
	case firefoxRe.MatchString(ua):
		name = "Firefox"
	case chromeRe.MatchString(ua):
		name = "Chrome"
	case safariRe.MatchString(ua):
		name = "Safari"
	}
	system := ""
	switch {
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		system = "iOS"
	case strings.Contains(ua, "Android"):
		system = "Android"
	case strings.Contains(ua, "Mac OS X"):
		system = "macOS"
	case strings.Contains(ua, "Windows"):
		system = "Windows"
	case strings.Contains(ua, "Linux"):
		system = "Linux"
	}
	if len(name) > 40 {
		name = name[:40]
	}
	if system == "" {
		return name
	}
	return name + " · " + system
}

// sentBy is the footer of a message an owner chose to send, or of the test.
func sentBy(set Settings, lang i18n.Lang) []string {
	if set.PublicURL != "" {
		return []string{i18n.T(lang, "Sent by %s at %s.", set.Title, set.PublicURL)}
	}
	return []string{i18n.T(lang, "Sent by %s.", set.Title)}
}

func (s *Service) testLetter(set Settings, lang i18n.Lang, by string) letter {
	return letter{Lang: lang, Subject: i18n.T(lang, "Test email from %s", set.Title),
		Lines: []string{
			i18n.T(lang, "%s can send email: this test reached you.", set.Title),
			i18n.T(lang, "%s sent it from System settings › Email.", by),
		},
		Facts:  []fact{{i18n.T(lang, "Time"), when(s.d.Now(), set.Location)}},
		Footer: sentBy(set, lang)}
}

// absolute is a link on Beacon's own pages at public_url: a message cannot follow a path.
func absolute(set Settings, u string) string {
	if strings.HasPrefix(u, "/") {
		return strings.TrimSuffix(set.PublicURL, "/") + u
	}
	return u
}

// roleName says a role in lang, as the console does.
func roleName(lang i18n.Lang, role string) string {
	switch role {
	case "viewer":
		return i18n.T(lang, "Viewer")
	case "auditor":
		return i18n.T(lang, "Auditor")
	case "oncall":
		return i18n.T(lang, "User")
	case "operator":
		return i18n.T(lang, "Operator")
	case "owner":
		return i18n.T(lang, "Owner")
	}
	return role
}

// Invitation is an invitation to send: to whom, who made it, the role it gives, its note, the link and
// when the link expires.
type Invitation struct {
	To, By, Role, Note, URL string
	Expires                 time.Time
}

// Invite queues an invitation, in Beacon's language: the person has no account yet.
func (s *Service) Invite(inv Invitation) error {
	if !s.Enabled() {
		return ErrOff
	}
	set := s.settings()
	lang := set.Lang
	l := letter{Lang: lang, Subject: i18n.T(lang, "%s invites you to %s", inv.By, set.Title),
		Lines:  []string{i18n.T(lang, "%s invites you to join %s at %s as %s.", inv.By, set.Title, set.PublicURL, roleName(lang, inv.Role))},
		Action: &action{Label: i18n.T(lang, "Join %s", set.Title), URL: absolute(set, inv.URL)},
		After: []string{
			i18n.T(lang, "The link works once, until %s. Open it to choose your username and password.", when(inv.Expires, set.Location)),
			i18n.T(lang, "If you did not expect this, ignore this message: nothing happens unless the link is used."),
		},
		Footer: sentBy(set, lang)}
	if inv.Note != "" {
		l.Facts = []fact{{i18n.T(lang, "Note"), inv.Note}}
	}
	return s.queue("invitation", inv.To, l)
}

// language is the person's language, or Beacon's.
func language(a store.Account, set Settings) i18n.Lang {
	if l, ok := i18n.Parse(a.Language); ok {
		return l
	}
	return set.Lang
}

// ResetLink queues a password reset link for a person, to their confirmed address only: by is who made
// it.
func (s *Service) ResetLink(a store.Account, by, url string, expires time.Time) error {
	if !s.Enabled() {
		return ErrOff
	}
	if !Confirmed(a) {
		return ErrNoAddress
	}
	set := s.settings()
	lang := language(a, set)
	l := letter{Lang: lang, Subject: i18n.T(lang, "Choose a new password for %s", set.Title),
		Lines:  []string{i18n.T(lang, "%s made a link for you, %s, to choose a new password for %s.", by, a.Username, set.Title)},
		Action: &action{Label: i18n.T(lang, "Choose a new password"), URL: absolute(set, url)},
		After: []string{
			i18n.T(lang, "The link works once, until %s. A new password signs you out everywhere and removes your SSH keys and passkeys.", when(expires, set.Location)),
			i18n.T(lang, "If you did not ask for this, ignore it and tell an owner."),
		},
		Footer: sentBy(set, lang)}
	return s.queue("reset", a.Email, l)
}

// InputRequest is a call an agent prepared that waits for a value from a person: who asks, why, the page to
// fill it in on, and until when.
type InputRequest struct {
	By, Reason, URL string
	Expires         time.Time
}

// InputAsked tells the person asked for a value, at their confirmed address.
func (s *Service) InputAsked(a store.Account, r InputRequest) error {
	if !s.Enabled() || a.Disabled || !Confirmed(a) {
		return nil
	}
	set := s.settings()
	lang := language(a, set)
	return s.queue("input", a.Email, letter{Lang: lang, Subject: i18n.T(lang, "%s asks you to fill in a value", r.By),
		Facts:  []fact{{i18n.T(lang, "Reason"), r.Reason}},
		Action: &action{Label: i18n.T(lang, "Open the request"), URL: absolute(set, r.URL)},
		After: []string{
			i18n.T(lang, "The request is open until %s. Check where each value goes before you fill it in.", when(r.Expires, set.Location)),
		},
		Footer: sentBy(set, lang)})
}

// AccessRequest is a request for access: who asks, for what (in the reader's language), why, its page and until when
// it is open; and once it was answered, by whom, how and with what note.
type AccessRequest struct {
	From, Reason, URL string
	What              func(i18n.Lang) string
	Expires           time.Time
	By, Note          string
	Granted           bool
}

// AccessAsked tells a person who may give what someone asks for, at their confirmed address.
func (s *Service) AccessAsked(a store.Account, r AccessRequest) error {
	if !s.Enabled() || a.Disabled || !Confirmed(a) {
		return nil
	}
	set := s.settings()
	lang := language(a, set)
	return s.queue("access", a.Email, letter{Lang: lang, Subject: i18n.T(lang, "%s asks for access", r.From),
		Facts:  []fact{{i18n.T(lang, "Access"), r.What(lang)}, {i18n.T(lang, "Reason"), r.Reason}},
		Action: &action{Label: i18n.T(lang, "Open the access request"), URL: absolute(set, r.URL)},
		After:  []string{i18n.T(lang, "The request is open until %s.", when(r.Expires, set.Location))},
		Footer: sentBy(set, lang)})
}

// AccessAnswered tells the person who asked for access what became of it.
func (s *Service) AccessAnswered(a store.Account, r AccessRequest) error {
	if !s.Enabled() || a.Disabled || !Confirmed(a) {
		return nil
	}
	set := s.settings()
	lang := language(a, set)
	l := letter{Lang: lang, Subject: i18n.T(lang, "%s refused the access you asked for", r.By), Facts: []fact{{i18n.T(lang, "Access"), r.What(lang)}},
		Action: &action{Label: i18n.T(lang, "Open the access request"), URL: absolute(set, r.URL)}, Footer: sentBy(set, lang)}
	if r.Granted {
		l.Subject = i18n.T(lang, "%s granted the access you asked for", r.By)
	}
	if r.Note != "" {
		l.Facts = append(l.Facts, fact{i18n.T(lang, "Note"), r.Note})
	}
	return s.queue("access", a.Email, l)
}

// Verification queues the link that confirms a person's address, to that address.
func (s *Service) Verification(a store.Account, url string, expires time.Time) error {
	if !s.Enabled() {
		return ErrOff
	}
	if a.Email == "" {
		return ErrNoAddress
	}
	set := s.settings()
	lang := language(a, set)
	l := letter{Lang: lang, Subject: i18n.T(lang, "Confirm your email address for %s", set.Title),
		Lines: []string{
			i18n.T(lang, "Confirm that %s is the address of %s on %s.", a.Email, a.Username, set.Title),
		},
		Action: &action{Label: i18n.T(lang, "Confirm the address"), URL: absolute(set, url)},
		After: []string{
			i18n.T(lang, "The link works once, until %s.", when(expires, set.Location)),
			i18n.T(lang, "If you did not expect this, ignore this message: the address stays unconfirmed."),
		},
		Footer: sentBy(set, lang)}
	return s.queue("verify", a.Email, l)
}

// Confirmed reports whether a person has an address they confirmed, which notices may go to.
func Confirmed(a store.Account) bool { return a.Email != "" && !a.EmailVerified.IsZero() }

// Client is where a request came from: its address and its browser's user agent, for the notices it
// causes.
type Client struct{ Address, UserAgent string }

type clientKey struct{}

// WithClient keeps where a request came from in its context, for the notices it causes.
func WithClient(ctx context.Context, c Client) context.Context {
	return context.WithValue(ctx, clientKey{}, c)
}

// ClientOf is where the request of ctx came from, if it says.
func ClientOf(ctx context.Context) Client {
	c, _ := ctx.Value(clientKey{}).(Client)
	return c
}
