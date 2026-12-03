package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// confirmAddress gives username a confirmed address.
func confirmAddress(t *testing.T, s *Store, username, email string) {
	t.Helper()
	if _, _, err := s.SetEmail(username, email, nil); err != nil {
		t.Fatal(err)
	}
	code, _, err := s.CreateVerifyLink(username)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyEmail(code, nil); err != nil {
		t.Fatal(err)
	}
}

// TestEmailCodes: turning them on needs a confirmed address; a code is six digits, kept as a hash bound
// to its sign-in and address, works once and for ten minutes; the limits hold; a reset takes them off.
func TestEmailCodes(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	if _, err := s.EnableEmailCodes("alice", nil); !errors.Is(err, ErrEmailUnconfirmed) {
		t.Fatalf("without a confirmed address: %v", err)
	}
	confirmAddress(t, s, "alice", "alice@example.com")
	a, err := s.EnableEmailCodes("alice", nil)
	if err != nil || !a.EmailCodesOn() || !a.HasSecondFactor() {
		t.Fatalf("on: %+v %v", a, err)
	}
	if _, err := s.EnableEmailCodes("alice", nil); !errors.Is(err, ErrEmailCodesOn) {
		t.Errorf("on twice: %v", err)
	}
	if _, _, err := s.SetEmail("alice", "", nil); !errors.Is(err, ErrEmailCodesNeedAddress) {
		t.Errorf("the address removed under email codes: %v", err)
	}

	code, c, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com")
	if err != nil || len(code) != EmailCodeDigits || strings.Trim(code, "0123456789") != "" || c.Sent != 1 || !c.Expires.Equal(now.Add(EmailCodeTTL)) {
		t.Fatalf("a code: %q %+v %v", code, c, err)
	}
	if strings.Contains(c.Hash, code) || !LooksLikeEmailCode(code[:3]+" "+code[3:]) {
		t.Fatalf("the code is kept as a hash: %+v", c)
	}
	if !s.PendingEmailCode("alice", EmailCodeSignIn, "challenge-a") || s.PendingEmailCode("alice", EmailCodeSignIn, "challenge-b") {
		t.Error("pending")
	}
	// another sign-in, another address, another account: wrong
	if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-b", "alice@example.com", code); !errors.Is(err, ErrEmailCodeExpired) {
		t.Errorf("a code of another sign-in: %v", err)
	}
	if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@elsewhere.example.com", code); !errors.Is(err, ErrBadCode) {
		t.Errorf("a code sent to another address: %v", err)
	}
	if err := s.CheckEmailCode("bob", EmailCodeSignIn, "challenge-a", "alice@example.com", code); !errors.Is(err, ErrEmailCodeExpired) {
		t.Errorf("another account: %v", err)
	}
	// a resend waits 30 seconds, and the new code replaces the old
	if _, c, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com"); !errors.Is(err, ErrEmailCodeTooSoon) || !c.NextAt().Equal(now.Add(EmailCodeEvery)) {
		t.Errorf("a resend at once: %+v %v", c, err)
	}
	*now = now.Add(EmailCodeEvery)
	second, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if code != second {
		if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com", code); !errors.Is(err, ErrBadCode) {
			t.Errorf("the code before the latest: %v", err)
		}
	}
	if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com", " "+second[:3]+" "+second[3:]); err != nil {
		t.Fatalf("the latest code, typed with spaces: %v", err)
	}
	if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com", second); !errors.Is(err, ErrEmailCodeExpired) {
		t.Errorf("a code works once: %v", err)
	}
	// at most five for a sign-in
	for i := 3; i <= MaxEmailCodes; i++ {
		*now = now.Add(EmailCodeEvery)
		if _, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com"); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
	}
	*now = now.Add(EmailCodeEvery)
	if _, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-a", "alice@example.com"); !errors.Is(err, ErrEmailCodeLimit) {
		t.Errorf("a sixth code for one sign-in: %v", err)
	}
	// expired after ten minutes
	last, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "challenge-c", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(EmailCodeTTL)
	if err := s.CheckEmailCode("alice", EmailCodeSignIn, "challenge-c", "alice@example.com", last); !errors.Is(err, ErrEmailCodeExpired) {
		t.Errorf("an expired code: %v", err)
	}
	// five wrong tries end a code
	*now = now.Add(time.Hour)
	right, _, err := s.NewEmailCode("alice", EmailCodeConfirm, "session", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if right == wrong {
		wrong = "000001"
	}
	for range emailCodeAttempts {
		if err := s.CheckEmailCode("alice", EmailCodeConfirm, "session", "alice@example.com", wrong); !errors.Is(err, ErrBadCode) {
			t.Fatalf("a wrong code: %v", err)
		}
	}
	if err := s.CheckEmailCode("alice", EmailCodeConfirm, "session", "alice@example.com", right); !errors.Is(err, ErrEmailCodeExpired) {
		t.Errorf("the right code after five wrong ones: %v", err)
	}
	// ten codes an account in ten minutes, whatever they are for
	*now = now.Add(time.Hour)
	for i := range 10 {
		*now = now.Add(time.Second)
		if _, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "flood-"+string(rune('a'+i/MaxEmailCodes))+string(rune('a'+i)), "alice@example.com"); err != nil {
			t.Fatalf("code %d: %v", i, err)
		}
	}
	if _, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "flood-z", "alice@example.com"); !errors.Is(err, ErrEmailCodeLimit) {
		t.Errorf("an eleventh code in ten minutes: %v", err)
	}
	*now = now.Add(EmailCodeWindow)
	if _, _, err := s.NewEmailCode("alice", EmailCodeSignIn, "flood-z", "alice@example.com"); err != nil {
		t.Errorf("after the window: %v", err)
	}

	// off: not the last second factor while the owner requires one; then a reset takes them off
	if _, err := s.DisableEmailCodes("alice", true, nil); !errors.Is(err, ErrSecondFactorRequired) {
		t.Errorf("the last factor off under the requirement: %v", err)
	}
	if _, err := s.DisableEmailCodes("alice", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DisableEmailCodes("alice", false, nil); !errors.Is(err, ErrEmailCodesOff) {
		t.Errorf("off twice: %v", err)
	}
	if _, err := s.EnableEmailCodes("alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAccount("alice", func(a *Account) error { a.EmailCodes = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.Account("alice"); !a.EmailCodesOn() {
		t.Error("UpdateAccount turned email codes off")
	}
	before, _, err := s.ResetSecondFactors("alice", nil)
	if a, _ := s.Account("alice"); err != nil || !before.EmailCodesOn() || a.EmailCodesOn() || a.HasSecondFactor() {
		t.Errorf("a reset: %+v %v", a, err)
	}
}

// TestNewPasswordCheck: the owner's check is asked when a password is set, and says a short password's
// least length; the note at sign-in is kept and goes with a new password.
func TestNewPasswordCheck(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	errRule := errors.New("the rule")
	var asked []string
	s.SetPasswordCheck(func(username, password string) error {
		asked = append(asked, username)
		if len(password) < 14 {
			return errRule
		}
		return nil
	})
	if err := s.SetPassword("alice", "a horse battery", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword("alice", "short horse", ""); !errors.Is(err, errRule) {
		t.Errorf("the rule: %v", err)
	}
	if err := s.SetPassword("alice", "tiny", ""); !errors.Is(err, errRule) {
		t.Errorf("a short password is told by the rule: %v", err)
	}
	if err := s.SetPassword("alice", "alice", ""); !errors.Is(err, errRule) {
		t.Errorf("short and the username: %v", err)
	}
	if err := s.SetPassword("alice", "password1234", ""); !errors.Is(err, ErrPasswordCommon) {
		t.Errorf("Beacon's own rules come first: %v", err)
	}
	code, _, err := s.CreateInvitation("viewer", "", LinkMaker{Name: "test", Key: LinkCLI})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Join(code, "bob", "", "short horse"); !errors.Is(err, errRule) {
		t.Errorf("joining: %v", err)
	}
	n := len(asked)
	if _, err := s.Join("not-a-link", "carol", "", "short horse"); !errors.Is(err, ErrBadLink) || len(asked) != n {
		t.Errorf("a bad link is refused before the check: %v, asked %v", err, asked)
	}
	reset, _, err := s.CreateResetLink("alice", LinkMaker{Name: "test", Key: LinkCLI})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reset(reset, "short horse"); !errors.Is(err, errRule) {
		t.Errorf("a reset: %v", err)
	}
	if err := s.NotePasswordRules("alice", "length=14"); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.Account("alice"); a.PasswordUnmet != "length=14" {
		t.Fatalf("the note: %+v", a)
	}
	if _, err := s.Reset(reset, "a long horse battery"); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.Account("alice"); a.PasswordUnmet != "" {
		t.Errorf("a new password clears the note: %q", a.PasswordUnmet)
	}
	s.SetPasswordCheck(nil)
	if err := s.SetPassword("alice", "short horse", ""); err != nil {
		t.Errorf("without the check: %v", err)
	}
}
