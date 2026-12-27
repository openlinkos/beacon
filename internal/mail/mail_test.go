package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail/mailtest"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/atrest"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

// parsed is a message as a mail client reads it: its headers and its plain and HTML parts, decoded.
type parsed struct {
	header      netmail.Header
	text, html  string
	contentType string
}

func parse(t *testing.T, raw string) parsed {
	t.Helper()
	m, err := netmail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("not a message: %v\n%s", err, raw)
	}
	out := parsed{header: m.Header, contentType: m.Header.Get("Content-Type")}
	mt, params, err := mime.ParseMediaType(out.contentType)
	if err != nil {
		t.Fatal(err)
	}
	if mt != "multipart/alternative" {
		b, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
		out.text = string(b)
		return out
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := r.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
			t.Errorf("a part is not quoted-printable: %v", p.Header)
		}
		b, _ := io.ReadAll(quotedprintable.NewReader(p))
		switch {
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/plain; charset=utf-8"):
			out.text = string(b)
		case strings.HasPrefix(p.Header.Get("Content-Type"), "text/html; charset=utf-8"):
			out.html = string(b)
		default:
			t.Errorf("an unexpected part: %v", p.Header)
		}
	}
	return out
}

func decode(t *testing.T, s string) string {
	t.Helper()
	d, err := new(mime.WordDecoder).DecodeHeader(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestMessageHeadersAndParts(t *testing.T) {
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	m := Message{From: netmail.Address{Name: "Beacon at Example", Address: "beacon@example.com"}, To: []netmail.Address{{Address: "alice@example.com"}},
		Subject: "Grüße\r\nBcc: evil@example.com", Date: at, Text: "a line\n.starts with a dot\n", HTML: "<p>hello</p>"}
	b, err := m.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	p := parse(t, string(b))
	if from, err := netmail.ParseAddress(p.header.Get("From")); err != nil || from.Address != "beacon@example.com" || from.Name != "Beacon at Example" {
		t.Errorf("From: %q %v", p.header.Get("From"), err)
	}
	if p.header.Get("To") != "<alice@example.com>" {
		t.Errorf("To: %q", p.header.Get("To"))
	}
	if got := decode(t, p.header.Get("Subject")); got != "Grüße Bcc: evil@example.com" || p.header.Get("Bcc") != "" {
		t.Errorf("the subject is one line, encoded, and adds no header: %q, Bcc %q", got, p.header.Get("Bcc"))
	}
	if d, err := p.header.Date(); err != nil || !d.Equal(at) {
		t.Errorf("Date: %v %v", d, err)
	}
	if id := p.header.Get("Message-ID"); !regexp.MustCompile(`^<[0-9a-f]{32}@example\.com>$`).MatchString(id) {
		t.Errorf("Message-ID: %q", id)
	}
	if !strings.HasPrefix(p.contentType, "multipart/alternative; boundary=") || p.header.Get("MIME-Version") != "1.0" {
		t.Errorf("Content-Type: %q", p.contentType)
	}
	if p.text != "a line\r\n.starts with a dot\r\n" || p.html != "<p>hello</p>\r\n" {
		t.Errorf("parts: %q %q", p.text, p.html)
	}
	// a bad address is refused before anything is written
	m.To = []netmail.Address{{Address: "alice@example.com\r\nBcc: evil@example.com"}}
	if _, err := m.Bytes(); err == nil {
		t.Error("an address with a line break was written")
	}
}

// fixture is a mailer with a store, a test mail server and a clock of its own.
type fixture struct {
	t      *testing.T
	st     *store.Store
	srv    *mailtest.Server
	m      *Service
	logs   *bytes.Buffer
	mu     sync.Mutex
	now    time.Time
	secret string // the mail server's password
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &fixture{t: t, st: st, srv: mailtest.NewServer(t), logs: &bytes.Buffer{}, now: time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC),
		secret: "smtp-password-not-for-anyone"}
	var lmu sync.Mutex
	log := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { lmu.Lock(); defer lmu.Unlock(); return f.logs.Write(p) }), nil))
	f.m, err = New(Deps{Store: st, Key: bytes.Repeat([]byte{7}, 32), Log: log, Now: f.clock})
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	f.m.Configure(Settings{Server: Server{Host: f.srv.Host, Port: f.srv.Port, Security: None, Username: "beacon", Password: f.secret},
		From: "beacon@example.com", Lang: i18n.EN, Location: loc, Title: "Beacon Example", PublicURL: "https://beacon.example.com"})
	return f
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

// person makes an account with an address, confirmed or not, and a language.
func (f *fixture) person(name, email string, confirmed bool, lang string) store.Account {
	f.t.Helper()
	if !f.st.HasAccounts() {
		code, _, err := f.st.CreateSetupLink()
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.st.Join(code, name, "", "correct horse battery"); err != nil {
			f.t.Fatal(err)
		}
	} else {
		code, _, err := f.st.CreateInvitation("viewer", "", store.LinkMaker{Name: "root", Key: store.LinkCLI})
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.st.Join(code, name, "", "correct horse battery"); err != nil {
			f.t.Fatal(err)
		}
	}
	if _, _, err := f.st.SetEmail(name, email, nil); err != nil {
		f.t.Fatal(err)
	}
	if confirmed {
		code, _, err := f.st.CreateVerifyLink(name)
		if err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.st.VerifyEmail(code, nil); err != nil {
			f.t.Fatal(err)
		}
	}
	if lang != "" {
		if _, err := f.st.UpdateAccount(name, func(a *store.Account) error { a.Language = lang; return nil }); err != nil {
			f.t.Fatal(err)
		}
	}
	a, _ := f.st.Account(name)
	return a
}

func TestQueueRetriesAndKeepsNoSecret(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const code = "invitation-code-only-for-the-mailbox"
	url := "https://beacon.example.com/workspace/join?code=" + code
	f.srv.Refuse(1)
	note := `For <b>Bob</b> & "friends"`
	if err := f.m.Invite(Invitation{To: "bob@example.com", By: "Alice (alice)", Role: "oncall", Note: note, URL: url, Expires: f.now.Add(24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// the queue holds the message sealed: neither the link nor the address is in the database in the clear
	q := f.st.QueuedMail()
	if len(q) != 1 || q[0].Kind != "invitation" {
		t.Fatalf("queued: %+v", q)
	}
	for _, secret := range []string{code, "bob@example.com"} {
		if raw, _ := json.Marshal(q); atrest.Holds(raw, secret) {
			t.Fatalf("the queue holds %q in the clear", secret)
		}
	}

	f.m.Deliver(ctx)
	if got := f.srv.Messages(); len(got) != 0 {
		t.Fatalf("the server refused the first try: %d", len(got))
	}
	st := f.m.Status()
	if st.Queued != 1 || st.LastError != "the mail server refused the message" || st.LastErrorAt.IsZero() || !st.LastSent.IsZero() {
		t.Fatalf("after a failure: %+v", st)
	}
	if q := f.st.QueuedMail(); len(q) != 1 || q[0].Attempts != 1 || !q[0].NextAt.Equal(f.now.Add(time.Minute)) {
		t.Fatalf("waits a minute: %+v", q)
	}
	f.m.Deliver(ctx) // not due yet
	if len(f.srv.Messages()) != 0 {
		t.Fatal("sent before its time")
	}
	f.advance(time.Minute)
	f.m.Deliver(ctx)
	msgs := f.srv.Wait(1, 30*time.Second)
	if len(msgs) != 1 {
		t.Fatalf("sent on the second try: %d", len(msgs))
	}
	if st := f.m.Status(); st.Queued != 0 || st.LastSent.IsZero() {
		t.Fatalf("after the retry: %+v", st)
	}
	got := msgs[0]
	if got.From != "beacon@example.com" || len(got.To) != 1 || got.To[0] != "bob@example.com" || got.Username != "beacon" || got.Password != f.secret {
		t.Fatalf("envelope and sign-in: %+v", got)
	}
	if strings.Contains(got.Data, f.secret) {
		t.Fatal("the message holds the mail server's password")
	}
	p := parse(t, got.Data)
	if decode(t, p.header.Get("Subject")) != "Alice (alice) invites you to Beacon Example" {
		t.Errorf("subject: %q", p.header.Get("Subject"))
	}
	if from, _ := netmail.ParseAddress(p.header.Get("From")); from == nil || from.Name != "Beacon Example" {
		t.Errorf("the sender is named after the Beacon: %q", p.header.Get("From"))
	}
	for _, want := range []string{"Alice (alice) invites you to join Beacon Example at https://beacon.example.com as User.", url,
		"until 2026-12-04 17:00 (UTC+08:00)", note} {
		if !strings.Contains(p.text, want) {
			t.Errorf("the text lacks %q:\n%s", want, p.text)
		}
	}
	if strings.Contains(p.html, "<b>Bob</b>") || !strings.Contains(p.html, "For &lt;b&gt;Bob&lt;/b&gt; &amp; &#34;friends&#34;") ||
		!strings.Contains(p.html, `href="`+url+`"`) {
		t.Errorf("the HTML escapes what it is given and links the invitation:\n%s", p.html)
	}
	// the log tells of the failure without the password, the link or the address
	logs := f.logs.String()
	if !strings.Contains(logs, "trying again") {
		t.Errorf("the failure is logged: %s", logs)
	}
	for _, secret := range []string{f.secret, code, "bob@example.com"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log holds %q: %s", secret, logs)
		}
	}
}

func TestGivenUpAfterADay(t *testing.T) {
	f := newFixture(t)
	f.srv.Refuse(1000)
	if err := f.m.Invite(Invitation{To: "bob@example.com", By: "alice", Role: "viewer", URL: "https://beacon.example.com/workspace/join?code=x", Expires: f.now}); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		f.m.Deliver(context.Background())
		f.advance(time.Hour)
	}
	if q := f.st.QueuedMail(); len(q) != 0 {
		t.Fatalf("still queued after a day: %+v", q)
	}
}

func TestNoticesGoOnlyToConfirmedAddresses(t *testing.T) {
	f := newFixture(t)
	ctx := WithClient(context.Background(), Client{Address: "203.0.113.7", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"})
	f.person("alice", "alice@example.com", false, "")
	f.person("bob", "bob@example.com", true, "zh")
	f.person("carol", "", false, "")

	f.m.Notify(ctx, "alice", Notice{Kind: NoticePassword})
	f.m.Notify(ctx, "carol", Notice{Kind: NoticePassword})
	f.m.Notify(ctx, "nobody", Notice{Kind: NoticePassword})
	if q := f.st.QueuedMail(); len(q) != 0 {
		t.Fatalf("an unconfirmed address, or none, gets no notice: %d queued", len(q))
	}

	f.m.Notify(ctx, "bob", Notice{Kind: NoticeKeyAdded, Name: "YubiKey <5>"})
	f.m.Deliver(ctx)
	msgs := f.srv.Wait(1, 30*time.Second)
	if len(msgs) != 1 || msgs[0].To[0] != "bob@example.com" {
		t.Fatalf("the confirmed address is told: %+v", msgs)
	}
	p := parse(t, msgs[0].Data)
	// in Bob's language
	if got, want := decode(t, p.header.Get("Subject")), i18n.T(i18n.ZH, "A passkey was added to your account on %s", "Beacon Example"); got != want {
		t.Errorf("subject in Chinese: %q, want %q", got, want)
	}
	for _, want := range []string{
		i18n.T(i18n.ZH, "A passkey named %s was added to your account %s on %s.", "YubiKey <5>", "bob", "Beacon Example"),
		i18n.T(i18n.ZH, "If you did not add it, remove it on My account, change your password, and tell an owner."),
		"2026-12-03 17:00 (UTC+08:00)", "203.0.113.7", "Chrome · macOS",
	} {
		if !strings.Contains(p.text, want) {
			t.Errorf("the notice lacks %q:\n%s", want, p.text)
		}
	}
	if !strings.Contains(p.html, `lang="zh-CN"`) || !strings.Contains(p.html, "YubiKey &lt;5&gt;") {
		t.Errorf("the HTML is Chinese and escaped:\n%s", p.html)
	}
	urls := regexp.MustCompile(`https?://[^\s]+`).FindAllString(p.text, -1)
	if len(urls) != 1 || strings.TrimSuffix(urls[0], ".") != "https://beacon.example.com" {
		t.Errorf("a notice names Beacon's address and no other: %q", urls)
	}
	if strings.Contains(p.html, "<a ") {
		t.Errorf("a notice has no link:\n%s", p.html)
	}

	// a disabled person is told nothing; nor is anyone without a mail server
	if _, err := f.st.UpdateAccount("bob", func(a *store.Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	f.m.Notify(ctx, "bob", Notice{Kind: NoticePassword})
	f.m.Configure(Settings{})
	f.m.Notify(ctx, "bob", Notice{Kind: NoticePassword})
	if q := f.st.QueuedMail(); len(q) != 0 {
		t.Fatalf("queued for a disabled person or without a mail server: %d", len(q))
	}
	if err := f.m.Invite(Invitation{To: "x@example.com"}); !errors.Is(err, ErrOff) {
		t.Error("without a mail server nothing is sent")
	}
}

func TestEveryNoticeIsWritten(t *testing.T) {
	set := Settings{Title: "Beacon", PublicURL: "https://beacon.example.com", Location: time.UTC}
	for _, kind := range []string{NoticeSignIn, NoticePassword, NoticeTwoFactorOff, NoticeKeyAdded, NoticeKeyRemoved, NoticeEmergencyRequested,
		NoticeEmergencyApproved, NoticeEmergencyGranted, NoticeEmergencyLapsed, NoticeEmailChanged, NoticeEmailCodesOn, NoticeEmailCodesOff} {
		for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
			l, ok := notice(set, lang, "alice", Notice{Kind: kind, NewBrowser: true, Name: "bob", WaitDays: 7, At: time.Now(), Email: "new@example.com"})
			if !ok || l.Subject == "" || len(l.Lines) == 0 || len(l.After) != 1 || l.Action != nil {
				t.Errorf("%s in %s: %+v", kind, lang, l)
			}
			text, html, err := l.render()
			if err != nil || !strings.Contains(text, l.Subject) || !strings.Contains(html, "<h1") {
				t.Errorf("%s in %s does not render: %v", kind, lang, err)
			}
		}
	}
	if _, ok := notice(set, i18n.EN, "alice", Notice{Kind: NoticeSignIn}); ok {
		t.Error("a sign-in from a known browser, not remembered, is no notice")
	}
}

// TestEmailCodeMessages: a code goes only to a confirmed address, in the person's language, saying the
// code, what it is for, when it expires and who asked, with no link; sealed in the queue, and dropped
// undelivered once it expired.
func TestEmailCodeMessages(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := f.person("alice", "alice@example.com", false, "")
	bob := f.person("bob", "bob@example.com", true, "")
	code := Code{Purpose: CodeSignIn, Code: "407193", Expires: f.now.Add(10 * time.Minute), Address: "203.0.113.7",
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"}
	if err := f.m.SendCode(alice, code); !errors.Is(err, ErrNoAddress) {
		t.Fatalf("an unconfirmed address: %v", err)
	}
	if err := f.m.SendCode(bob, Code{Purpose: "other", Code: "1"}); !errors.Is(err, ErrNoAddress) {
		t.Errorf("an unknown purpose: %v", err)
	}
	if err := f.m.SendCode(bob, code); err != nil {
		t.Fatal(err)
	}
	q := f.st.QueuedMail()
	if len(q) != 1 || q[0].Kind != "code:sign_in" || !q[0].Until.Equal(code.Expires) {
		t.Fatalf("queued until it expires: %+v", q)
	}
	kept := q[0]
	kept.ID = "" // hexadecimal and of chance, so it may have the six digits
	if raw, _ := json.Marshal(kept); atrest.Holds(raw, code.Code) {
		t.Fatalf("the queue holds the code in the clear: %s", raw)
	}
	f.m.Deliver(ctx)
	msgs := f.srv.Wait(1, 30*time.Second)
	if len(msgs) != 1 || msgs[0].To[0] != "bob@example.com" {
		t.Fatalf("to the confirmed address: %+v", msgs)
	}
	p := parse(t, msgs[0].Data)
	if got := decode(t, p.header.Get("Subject")); got != "Your code to sign in to Beacon Example" || strings.Contains(got, "407193") {
		t.Errorf("the subject, without the code: %q", got)
	}
	for _, want := range []string{"Enter this code to finish signing in to your account bob on Beacon Example:", "    407193",
		"Expires: 2026-12-03 17:10 (UTC+08:00)", "203.0.113.7", "Firefox · Linux", "Give this code to nobody"} {
		if !strings.Contains(p.text, want) {
			t.Errorf("the text lacks %q:\n%s", want, p.text)
		}
	}
	if !strings.Contains(p.html, ">407193</p>") || strings.Contains(p.html, "<a ") {
		t.Errorf("the HTML shows the code and has no link:\n%s", p.html)
	}
	urls := regexp.MustCompile(`https?://[^\s]+`).FindAllString(p.text, -1)
	if len(urls) != 1 || strings.TrimSuffix(urls[0], ".") != "https://beacon.example.com" {
		t.Errorf("a code names Beacon's address and no other: %q", urls)
	}
	// every purpose is written, in both languages
	for _, purpose := range []string{CodeSignIn, CodeEnable, CodeConfirm} {
		for _, lang := range []i18n.Lang{i18n.EN, i18n.ZH} {
			l, ok := codeLetter(f.m.settings(), lang, "bob", Code{Purpose: purpose, Code: "123456", Expires: f.now})
			if !ok || l.Subject == "" || l.Code != "123456" || l.Action != nil {
				t.Errorf("%s in %s: %+v", purpose, lang, l)
			}
		}
	}
	// a code the server does not take in time is dropped
	f.srv.Refuse(1000)
	if err := f.m.SendCode(bob, code); err != nil {
		t.Fatal(err)
	}
	f.m.Deliver(ctx)
	f.advance(10 * time.Minute)
	f.m.Deliver(ctx)
	if q := f.st.QueuedMail(); len(q) != 0 {
		t.Fatalf("an expired code still queued: %+v", q)
	}
}

func TestSendTest(t *testing.T) {
	f := newFixture(t)
	if err := f.m.SendTest(context.Background(), "alice@example.com", "alice", i18n.EN); err != nil {
		t.Fatal(err)
	}
	msgs := f.srv.Wait(1, 30*time.Second)
	if len(msgs) != 1 {
		t.Fatal("the test was not sent")
	}
	p := parse(t, msgs[0].Data)
	if decode(t, p.header.Get("Subject")) != "Test email from Beacon Example" || !strings.Contains(p.text, "alice sent it from System settings › Email.") {
		t.Errorf("the test message: %q\n%s", p.header.Get("Subject"), p.text)
	}
	// a server that cannot be reached is said plainly, and kept for System settings › Email
	f.m.Configure(Settings{Server: Server{Host: "127.0.0.1", Port: 1, Security: None}, From: "beacon@example.com", PublicURL: "https://beacon.example.com"})
	err := f.m.SendTest(context.Background(), "alice@example.com", "alice", i18n.EN)
	if err == nil || err.Error() != "cannot connect to the mail server" {
		t.Fatalf("an unreachable server: %v", err)
	}
	if st := f.m.Status(); st.LastError != "cannot connect to the mail server" {
		t.Errorf("status: %+v", st)
	}
	// STARTTLS that the server does not offer is refused rather than skipped
	f.m.Configure(Settings{Server: Server{Host: f.srv.Host, Port: f.srv.Port, Security: StartTLS}, From: "beacon@example.com", PublicURL: "https://beacon.example.com"})
	if err := f.m.SendTest(context.Background(), "alice@example.com", "alice", i18n.EN); err == nil || err.Error() != "the mail server does not offer STARTTLS" {
		t.Fatalf("no STARTTLS: %v", err)
	}
}

func TestBrowser(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0":           "Edge · Windows",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0":                                                                  "Firefox · Linux",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1": "Safari · iOS",
		"curl/8.7.1": "curl",
		"":           "",
	} {
		if got := browser(ua); got != want {
			t.Errorf("%q: %q, want %q", ua, got, want)
		}
	}
}
