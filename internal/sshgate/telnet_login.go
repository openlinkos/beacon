package sshgate

// Beacon signs in to a Telnet device. A device knows nothing of Beacon's certificates: it asks for its
// own user name and password at its prompts. Beacon keeps that login for one of the device's accounts
// (store/machine_logins.go), sealed and never shown, and types it at the prompts for whoever connects,
// a person or an agent, before they may type anything: so agents reach a Telnet device without holding
// its password, as they reach any machine without its keys. Without a kept login, whoever opens its shell
// types the device's login at its prompt (telnet.go); for a command, which nobody types, and for a token
// of its own, Beacon waits for the device's shell prompt and stops at a login prompt.
//
// Beacon reads the device's current line (what it printed since its last line ended, escape sequences
// out) and matches it against three prompts, regular expressions set with the login or the defaults: the
// login prompt (Beacon types the user name), the password prompt (the password) and the shell prompt
// (signed in). A prompt counts once the device has printed nothing more for a moment (promptSettle), so
// that a line still being printed is not taken for one. The recording shows what the device printed, the
// prompts included, and says where Beacon typed the password, which it does not record; and it says that
// Beacon signed in, and as whom. The password is taken out of what the device prints for the whole
// session, wherever it shows: a device that echoes it, or prints it in its configuration (deviceOutput).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The prompts Beacon waits for when a login does not say otherwise.
const (
	DefaultLoginPrompt    = `(?i)(login|username|user name)\s*:\s*$`
	DefaultPasswordPrompt = `(?i)password\s*:\s*$`
	DefaultShellPrompt    = `[>#$%]\s*$`
)

// maxPromptPattern bounds a prompt's regular expression. Go's expressions run in time linear in what
// they read, and what they read is one line of at most maxPromptTail bytes.
const maxPromptPattern = 200

// maxLoginField bounds a device's user name and password.
const maxLoginField = 256

// How long Beacon waits: for the whole sign-in, for a prompt to settle, and for more of what a device
// prints before the last of it, which the password could be in, passes. Tests shorten them.
var (
	telnetSignInWait = 20 * time.Second
	promptSettle     = 150 * time.Millisecond
	scrubWait        = 50 * time.Millisecond
)

// ErrTelnetSignIn is a Telnet device Beacon could not sign in to; the message says why.
var ErrTelnetSignIn = errors.New("Beacon could not sign in to the Telnet device") //nolint:staticcheck // Beacon is a name

// TelnetLoginInput is the login Beacon keeps for a Telnet device's account. A user name or password left
// out keeps the one kept, and in their place the vault item they come from may be given; the prompts are
// regular expressions matched against the device's current line, left out to keep them and empty for the
// default.
type TelnetLoginInput struct {
	Username       *string `json:"username,omitempty"`
	Password       *string `json:"password,omitempty"`
	LoginPrompt    *string `json:"login_prompt,omitempty"`
	PasswordPrompt *string `json:"password_prompt,omitempty"`
	ShellPrompt    *string `json:"shell_prompt,omitempty"`
	vault.FromItem
	// IfVersion is the metadata version the device was read at, if it matters.
	IfVersion int64 `json:"if_version,omitempty"`
}

// checkPrompt reads a prompt as given: a regular expression of at most maxPromptPattern characters that
// does not match an empty line (it would match before the device printed anything).
func checkPrompt(name, p string) error {
	if p == "" {
		return nil
	}
	if len(p) > maxPromptPattern {
		return fmt.Errorf("%w: %s is a regular expression of at most %d characters", ErrBadInput, name, maxPromptPattern)
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return fmt.Errorf("%w: %s does not compile: %v", ErrBadInput, name, err) //nolint:errorlint // one wrapped error is enough
	}
	if re.MatchString("") {
		return fmt.Errorf("%w: %s matches an empty line, so it would match before the device printed anything", ErrBadInput, name)
	}
	return nil
}

// checkTelnetLogin reads a user name and a password as given, or nil: each one line of at most maxLoginField
// bytes, without control characters, which Beacon types followed by Enter.
func checkTelnetLogin(username, password *string) error {
	for _, f := range []struct {
		name string
		v    *string
	}{{"username", username}, {"password", password}} {
		if v := f.v; v != nil && (len(*v) > maxLoginField || !utf8.ValidString(*v) || strings.ContainsFunc(*v, unicode.IsControl)) {
			return fmt.Errorf("%w: %s is one line of at most %d bytes, without control characters", ErrBadInput, f.name, maxLoginField)
		}
	}
	return nil
}

// mayKeepLogin reports whether who may give Beacon a device's login: a person or an agent who may change
// the machine, or beacon on the host, as for setting a machine up with a login (setup.go).
func (g *Gate) mayKeepLogin(who Actor, m store.Machine) error {
	if !g.givesLogins(who) {
		return fmt.Errorf("%w: a token of its own does not give Beacon a device's login", ErrForbidden)
	}
	return g.mayChange(who, machineChange{critical: m.Critical})
}

// loginError turns the store's errors about a kept login into the channel's.
func loginError(name string, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w called %q", ErrNoMachine, name)
	case errors.Is(err, store.ErrMachineLogin):
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return err
}

// SetTelnetLogin keeps a login for the Telnet device machine's account (none: its default one), or
// changes the one kept, for Beacon to sign in with, or has it come from a vault item. The audit log and the
// chat say that it was set, and by whom: never the login.
func (g *Gate) SetTelnetLogin(ctx context.Context, who Actor, machine, account string, in TelnetLoginInput) (MachineView, error) {
	if g == nil {
		return MachineView{}, ErrDisabled
	}
	for _, p := range []struct {
		name string
		v    *string
	}{{"login_prompt", in.LoginPrompt}, {"password_prompt", in.PasswordPrompt}, {"shell_prompt", in.ShellPrompt}} {
		if p.v != nil {
			if err := checkPrompt(p.name, *p.v); err != nil {
				return MachineView{}, err
			}
		}
	}
	m, ok := g.d.Store.Machine(machine)
	if !ok {
		return MachineView{}, fmt.Errorf("%w called %q", ErrNoMachine, machine)
	}
	if account == "" {
		account = m.User
	}
	if in.Set() {
		if err := g.linkTelnetLogin(ctx, who, m, account, in); err != nil {
			return MachineView{}, err
		}
		return g.machineView(who, machine)
	}
	after := g.endLinks(ctx, who)
	_, err := g.keepTelnetLogin(ctx, who, m, account, store.MachineLoginChange{Username: in.Username, Password: in.Password, By: who.Name}, in)
	after()
	if err != nil {
		return MachineView{}, err
	}
	if !store.Rehearsing(ctx) {
		g.post(ctx, i18n.T(g.lang(), "%s set the login Beacon keeps for account %s on Telnet device %s", who.Name, account, machine))
	}
	return g.machineView(who, machine)
}

// linkTelnetLogin has the login of m's account come from the vault item in names, with the prompts in gives.
func (g *Gate) linkTelnetLogin(ctx context.Context, who Actor, m store.Machine, account string, in TelnetLoginInput) error {
	if err := checkFrom(who, in.FromItem, in.Username, in.Password); err != nil {
		return err
	}
	if err := g.takesLogin(who, m, account); err != nil { // before the vault is asked for anything
		return err
	}
	if err := sameVersion(m, in.IfVersion); err != nil {
		return err
	}
	return g.linkFrom(ctx, who, PlaceTelnet, m.Name, account, in.FromItem, func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
		c := telnetChange(v)
		c.If = func(now store.Machine, l *store.MachineLogin) error { return v.Fits(telnetAt(now, account, l)) }
		return g.keepTelnetLogin(ctx, who, m, account, c, in)
	})
}

// takesLogin reports whether who may give Beacon a login for m's account, and there can be one.
func (g *Gate) takesLogin(who Actor, m store.Machine, account string) error {
	if err := g.mayKeepLogin(who, m); err != nil {
		return err
	}
	if !m.Telnet() || !m.HasAccount(account) {
		return fmt.Errorf("%w: %s is not a Telnet device with an account %q", ErrBadInput, m.Name, account)
	}
	return nil
}

// sameVersion refuses a change for who read m at another version (0: any) than it has.
func sameVersion(m store.Machine, version int64) error {
	if version != 0 && version != m.MetadataVersion {
		return ErrMachineChanged
	}
	return nil
}

// keepTelnetLogin stores c as the login of m's account, with the prompts in gives, for who, with its audit
// entry, and returns the account as the vault knows it.
func (g *Gate) keepTelnetLogin(ctx context.Context, who Actor, m store.Machine, account string, c store.MachineLoginChange, in TelnetLoginInput) (vault.At, error) {
	if err := checkTelnetLogin(c.Username, c.Password); err != nil {
		return vault.At{}, err
	}
	if store.Rehearsing(ctx) {
		return telnetAt(m, account, nil), errors.Join(g.takesLogin(who, m, account), sameVersion(m, in.IfVersion))
	}
	c.LoginPrompt, c.PasswordPrompt, c.ShellPrompt = in.LoginPrompt, in.PasswordPrompt, in.ShellPrompt
	fits := c.If
	c.If = func(now store.Machine, l *store.MachineLogin) error {
		if m = now; fits == nil { // as it is stored for
			return nil
		}
		return fits(now, l)
	}
	check := func(cur store.Machine) error {
		if err := g.mayKeepLogin(who, cur); err != nil {
			return err
		}
		return sameVersion(cur, in.IfVersion)
	}
	l, err := g.d.Store.PutMachineLogin(m.Name, account, c, check, func(before *store.MachineLogin, _ store.MachineLogin) []store.AuditEntry {
		return []store.AuditEntry{{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_login_set", Target: m.Name, Detail: loginChangeText(account, in, before)}}
	})
	if err != nil {
		return vault.At{}, loginError(m.Name, err)
	}
	return telnetAt(m, account, &l), nil
}

// loginChangeText says what a change of a kept login changed, for the audit log: which parts, never
// their values, and the prompts, which are not secret.
func loginChangeText(account string, in TelnetLoginInput, before *store.MachineLogin) string {
	var parts []string
	switch {
	case in.Item != "":
		parts = append(parts, loginLinked)
	case before == nil:
		parts = append(parts, "kept a login")
	}
	if in.Username != nil && before != nil {
		parts = append(parts, "user name changed")
	}
	if in.Password != nil && before != nil {
		parts = append(parts, "password changed")
	}
	for _, p := range []struct {
		name string
		v    *string
	}{{"login prompt", in.LoginPrompt}, {"password prompt", in.PasswordPrompt}, {"shell prompt", in.ShellPrompt}} {
		switch {
		case p.v == nil:
		case *p.v == "":
			parts = append(parts, p.name+" default")
		default:
			parts = append(parts, fmt.Sprintf("%s %q", p.name, *p.v))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "kept as it was")
	}
	return "account " + account + ": " + strings.Join(parts, "; ")
}

// ClearTelnetLogin forgets the login Beacon keeps for the Telnet device machine's account (none: its
// default one). From then on whoever opens its shell types the device's login at its prompt, and commands
// run on it only if it asks for none.
func (g *Gate) ClearTelnetLogin(ctx context.Context, who Actor, machine, account string) (MachineView, error) {
	if g == nil {
		return MachineView{}, ErrDisabled
	}
	m, ok := g.d.Store.Machine(machine)
	if !ok {
		return MachineView{}, fmt.Errorf("%w called %q", ErrNoMachine, machine)
	}
	if err := g.mayKeepLogin(who, m); err != nil {
		return MachineView{}, err
	}
	if account == "" {
		account = m.User
	}
	defer g.endLinks(ctx, who)()
	found, err := g.d.Store.DeleteMachineLogin(machine, account)
	if err != nil {
		return MachineView{}, err
	}
	if found { // taking a login away gives nothing: recorded afterwards, as such changes are
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_login_clear", Target: machine, Detail: "account " + account})
		g.post(ctx, i18n.T(g.lang(), "%s removed the login Beacon kept for account %s on Telnet device %s", who.Name, account, machine))
	}
	return g.machineView(who, machine)
}

// machineView is the machine called name as who sees it now.
func (g *Gate) machineView(who Actor, name string) (MachineView, error) {
	m, ok := g.d.Store.Machine(name)
	if !ok {
		return MachineView{}, fmt.Errorf("%w called %q", ErrNoMachine, name)
	}
	t, _ := g.principal(who)
	return g.view(m, t, g.linksFor(who, PlaceTelnet)), nil
}

// telnetLogin is how Beacon signs in to a Telnet device as one of its accounts: the login it keeps (kept
// false: none) and the prompts it waits for.
type telnetLogin struct {
	kept                  bool
	user, password        string
	login, secret, prompt *regexp.Regexp // the login, password and shell prompts
}

// telnetLoginFor is how Beacon signs in to m as its account m.User. A kept login it cannot open is an
// error: Beacon never goes on as if none were kept.
func (g *Gate) telnetLoginFor(m store.Machine) (telnetLogin, error) {
	kept, secret, ok, err := g.d.Store.OpenMachineLogin(m.Name, m.User)
	if err != nil {
		return telnetLogin{}, fmt.Errorf("%w: %s: %v", ErrTelnetSignIn, m.Name, err) //nolint:errorlint // one wrapped error is enough
	}
	l := telnetLogin{kept: ok, user: secret.Username, password: secret.Password}
	pattern := func(p, def string) *regexp.Regexp {
		if re, err := regexp.Compile(p); p != "" && err == nil {
			return re
		}
		return regexp.MustCompile(def)
	}
	l.login = pattern(kept.LoginPrompt, DefaultLoginPrompt)
	l.secret = pattern(kept.PasswordPrompt, DefaultPasswordPrompt)
	l.prompt = pattern(kept.ShellPrompt, DefaultShellPrompt)
	return l, nil
}

// scrubbed is the password to take out of what the device prints: none without a kept login, or one too
// short to tell from ordinary output (a device's password of three characters would be found in any).
func (l telnetLogin) scrubbed() string {
	if !l.kept || len(l.password) < 4 {
		return ""
	}
	return l.password
}

// What a device's current line is.
const (
	promptNone = iota
	promptLogin
	promptPassword
	promptShell
)

// promptOf says which prompt line is: the password prompt first, then the login prompt, then the shell's.
func (l telnetLogin) promptOf(line string) int {
	switch {
	case l.secret.MatchString(line):
		return promptPassword
	case l.login.MatchString(line):
		return promptLogin
	case l.prompt.MatchString(line):
		return promptShell
	}
	return promptNone
}

// deviceLine is the line a device is printing: what it printed since its last line ended, at most
// maxPromptTail bytes of it. newline says a line ended since it was last reset.
type deviceLine struct {
	b       []byte
	newline bool
}

func (l *deviceLine) add(p []byte) {
	for _, c := range p {
		if c == '\n' {
			l.b, l.newline = l.b[:0], true
			continue
		}
		if len(l.b) >= maxPromptTail {
			l.b = append(l.b[:0], l.b[maxPromptTail/2:]...)
		}
		l.b = append(l.b, c)
	}
}

// text is the line as a terminal shows it: escape sequences out, a line redrawn in place as it stands.
func (l *deviceLine) text() string { return clean(string(l.b)) }

func (l *deviceLine) reset() { l.b, l.newline = l.b[:0], false }

// deviceOutput is what a Telnet device prints, read in the background so that Beacon can wait for a
// prompt with a deadline, for whoever follows the session next (a terminal, or run). The password
// Beacon keeps for the device (scrub) is taken out wherever the device prints it (scrubber).
type deviceOutput struct {
	ch    chan []byte
	quit  chan struct{}
	once  sync.Once
	err   error // why reading ended, once ch is closed
	rest  []byte
	scrub *scrubber
}

// readDevice starts reading tc; secret, when not empty, is taken out of what it reads.
func readDevice(tc *telnetConn, secret string) *deviceOutput {
	d := &deviceOutput{ch: make(chan []byte, 16), quit: make(chan struct{})}
	if secret != "" {
		d.scrub = &scrubber{secret: []byte(secret)}
	}
	go func() {
		defer close(d.ch)
		for {
			b := make([]byte, 32<<10)
			n, err := tc.Read(b)
			if n > 0 {
				select {
				case d.ch <- b[:n]:
				case <-d.quit:
					return
				}
			}
			if err != nil {
				d.err = err
				return
			}
		}
	}()
	return d
}

// stop ends the reading; the connection is its owner's to close.
func (d *deviceOutput) stop() { d.once.Do(func() { close(d.quit) }) }

// next is what the device printed next: nil and no error when until (zero: never) passed first, an
// error once the device's side ended.
func (d *deviceOutput) next(until time.Time) ([]byte, error) {
	for {
		var flush, deadline <-chan time.Time
		var timers []*time.Timer
		if d.scrub != nil && len(d.scrub.held) > 0 {
			t := time.NewTimer(scrubWait)
			timers, flush = append(timers, t), t.C
		}
		if !until.IsZero() {
			t := time.NewTimer(time.Until(until))
			timers, deadline = append(timers, t), t.C
		}
		var out []byte
		var err error
		passed := false
		select {
		case b, ok := <-d.ch:
			switch {
			case !ok && d.scrub != nil:
				out, err = d.scrub.flush(), d.ended()
			case !ok:
				err = d.ended()
			case d.scrub != nil:
				out = d.scrub.feed(b)
			default:
				out = b
			}
		case <-flush:
			out = d.scrub.flush()
		case <-deadline:
			passed = true
		}
		for _, t := range timers {
			t.Stop()
		}
		switch {
		case len(out) > 0:
			if err != nil {
				d.err = err // the rest held back comes first; the end the next time
			}
			return out, nil
		case err != nil:
			return nil, err
		case passed:
			return nil, nil
		}
	}
}

// ended is why reading ended: io.EOF when the device closed the connection.
func (d *deviceOutput) ended() error {
	if d.err == nil {
		return io.EOF
	}
	return d.err
}

// Read reads what the device prints, as a terminal's relay does.
func (d *deviceOutput) Read(p []byte) (int, error) {
	if len(d.rest) == 0 {
		b, err := d.next(time.Time{})
		if err != nil {
			return 0, err
		}
		d.rest = b
	}
	n := copy(p, d.rest)
	d.rest = d.rest[n:]
	return n, nil
}

// scrubber takes secret out of a stream, however it is split: what a device prints is held back until it
// pauses (scrubWait), and of more than scrubHeld bytes as much as the secret could begin in. Were it held back only
// where the secret does begin, whoever has the device print their guesses would see which are right so far.
type scrubber struct {
	secret []byte
	held   []byte
}

const scrubHeld = 512

// scrubbed is what stands in for the password where a device printed it.
var scrubbed = []byte("********")

func (s *scrubber) feed(b []byte) []byte {
	data := bytes.ReplaceAll(append(s.held, b...), s.secret, scrubbed)
	k := len(data)
	if k > max(scrubHeld, len(s.secret)) {
		const step = 16 // in steps, which do not tell its length
		k = (len(s.secret) + step - 1) / step * step
	}
	s.held = bytes.Clone(data[len(data)-k:])
	return data[:len(data)-k]
}

func (s *scrubber) flush() []byte {
	out := s.held
	s.held = nil
	return out
}

// signIn signs in to the device before anyone may type, unless they type the login (typist and no
// kept login): it answers the login and password prompts with the kept login and waits for the shell
// prompt; without a kept login it waits for the shell prompt and stops at a login prompt. What the device
// prints passes to show, which records it and shows it to whoever follows the session; the password does
// not, and the recording says where Beacon typed it. The session's record says whom Beacon signed in as.
func (g *Gate) signIn(m store.Machine, s *session, tc *telnetConn, out *deviceOutput, show func([]byte) error, l telnetLogin) error {
	end := time.Now().Add(telnetSignInWait)
	var line deviceLine
	step := promptNone // what Beacon typed last: nothing, the user name or the password
	var settle time.Time
	fail := func(err error) error {
		s.mark("beacon: " + strings.TrimPrefix(err.Error(), ErrTelnetSignIn.Error()+": "))
		return err
	}
	for {
		until := end
		if !settle.IsZero() && settle.Before(until) {
			until = settle
		}
		b, err := out.next(until)
		if err != nil {
			if step == promptNone {
				return fail(fmt.Errorf("%w: %s closed the connection before it asked for a login", ErrTelnetSignIn, where(m)))
			}
			return fail(fmt.Errorf("%w: %s refused the login Beacon keeps for its account %s and closed the connection", ErrTelnetSignIn, where(m), m.User))
		}
		if b != nil {
			if err := show(b); err != nil {
				return err
			}
			line.add(b)
			settle = time.Time{}
			if l.promptOf(line.text()) != promptNone {
				settle = time.Now().Add(promptSettle)
			}
			continue
		}
		what := l.promptOf(line.text())
		settle = time.Time{}
		switch {
		case what == promptNone && step == promptNone && l.kept:
			return fail(fmt.Errorf("%w: %s did not ask for a login within %s", ErrTelnetSignIn, where(m), telnetSignInWait))
		case what == promptNone:
			return fail(fmt.Errorf("%w: %s showed no shell prompt within %s", ErrTelnetSignIn, where(m), telnetSignInWait))
		case what == promptShell:
			switch {
			case step == promptNone:
				return s.markOK("beacon: " + m.Name + " asked for no login")
			case l.user == "":
				s.signedIn("")
				return s.markOK("beacon: signed in by Beacon with the password it keeps for account " + m.User)
			}
			s.signedIn(l.user)
			return s.markOK("beacon: signed in by Beacon as " + l.user)
		case !l.kept:
			return fail(fmt.Errorf("%w: %s asks for a login, and Beacon keeps none for its account %s; set one on the machine's page, or with beacon machine login",
				ErrTelnetSignIn, where(m), m.User))
		case what == promptLogin && step == promptNone && l.user == "":
			return fail(fmt.Errorf("%w: %s asks for a user name, and the login Beacon keeps for its account %s has none", ErrTelnetSignIn, where(m), m.User))
		case what == promptLogin && step == promptNone:
			if err := tc.send([]byte(l.user+"\r"), show); err != nil {
				return err
			}
			step = promptLogin
		case what == promptPassword && step != promptPassword:
			if !s.mark("beacon: Beacon typed the password it keeps for account " + m.User + "; not recorded") {
				return errUnrecorded
			}
			if err := tc.sendHidden([]byte(l.password+"\r"), show); err != nil {
				return err
			}
			step = promptPassword
		default: // asked again: the device did not take what Beacon typed
			return fail(fmt.Errorf("%w: %s refused the login Beacon keeps for its account %s", ErrTelnetSignIn, where(m), m.User))
		}
		line.reset()
	}
}

// mark adds a marker to the session's recording, and reports false (closing the session) when it could
// not be recorded.
func (s *session) mark(text string) bool {
	cast, _, _ := s.parts()
	if !cast.event("m", text) {
		s.halt()
		return false
	}
	return true
}

// markOK is mark as an error: errUnrecorded when the marker could not be recorded.
func (s *session) markOK(text string) error {
	if !s.mark(text) {
		return errUnrecorded
	}
	return nil
}

// signedIn notes on the session's record that Beacon signed in to the device as user.
func (s *session) signedIn(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec.SignedInAs = user
}
