package store

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/atrest"
	"github.com/openlinkos/beacon/internal/totp"
)

// TestKey is a two-factor sealing key for tests.
func testKey(t *testing.T) cipher.AEAD {
	t.Helper()
	b, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, err := cipher.NewGCM(b)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	b, err := totp.Decode(secret)
	if err != nil {
		t.Fatal(err)
	}
	return totp.New(b, "", "").Code(at)
}

func TestTwoFactor(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	if _, err := s.BeginTwoFactor("alice", "Beacon"); !errors.Is(err, ErrTwoFactorUnavailable) {
		t.Fatalf("without a key: %v", err)
	}
	s.SetTwoFactorKey(testKey(t))
	setup, err := s.BeginTwoFactor("alice", "Beacon")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(setup.Key.URI(), "otpauth://totp/Beacon:alice?") {
		t.Errorf("uri %s", setup.Key.URI())
	}
	a, _ := s.Account("alice")
	if a.TwoFactorEnabled() {
		t.Fatal("enabled before it was confirmed")
	}
	for _, secret := range []string{setup.Secret, string(setup.Key.Secret)} {
		if found := atrest.Database(t, s.db, secret); len(found) != 0 {
			t.Fatalf("the secret is stored in the clear: %q", found)
		}
	}
	if _, err := s.ConfirmTwoFactor("alice", "000000", nil); !errors.Is(err, ErrBadCode) {
		t.Fatalf("a wrong code confirmed: %v", err)
	}
	var recorded []AuditEntry
	codes, err := s.ConfirmTwoFactor("alice", codeAt(t, setup.Secret, *now), func(_, after Account) []AuditEntry {
		recorded = TwoFactorAudit(*now, "alice", "console", "two_factor_enable", after.Username, "")
		return recorded
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != RecoveryCodes || len(recorded) != 1 {
		t.Fatalf("codes %d, recorded %d", len(codes), len(recorded))
	}
	a, _ = s.Account("alice")
	if !a.TwoFactorEnabled() || a.RecoveryCodesLeft() != RecoveryCodes {
		t.Fatalf("after confirming: %+v", a.TwoFactor)
	}
	for _, c := range codes {
		if found := atrest.Database(t, s.db, c); len(found) != 0 {
			t.Fatalf("a recovery code is stored in the clear: %q", found)
		}
	}

	// The code that confirmed is used: it does not sign in again.
	if _, err := s.CheckSecondFactor("alice", codeAt(t, setup.Secret, *now)); !errors.Is(err, ErrBadCode) {
		t.Fatalf("the confirming code replayed: %v", err)
	}
	*now = now.Add(30 * time.Second)
	code := codeAt(t, setup.Secret, *now)
	if m, err := s.CheckSecondFactor("alice", code); err != nil || m != MethodTOTP {
		t.Fatalf("the next code: %q %v", m, err)
	}
	if _, err := s.CheckSecondFactor("alice", code); !errors.Is(err, ErrBadCode) {
		t.Fatalf("a code twice: %v", err)
	}

	// A recovery code works once, in any case and with or without its dash.
	rc := strings.ToUpper(strings.ReplaceAll(codes[3], "-", " "))
	if m, err := s.CheckSecondFactor("alice", rc); err != nil || m != MethodRecoveryCode {
		t.Fatalf("recovery code: %q %v", m, err)
	}
	if _, err := s.CheckSecondFactor("alice", codes[3]); !errors.Is(err, ErrBadCode) {
		t.Fatalf("a recovery code twice: %v", err)
	}
	a, _ = s.Account("alice")
	if a.RecoveryCodesLeft() != RecoveryCodes-1 {
		t.Fatalf("left %d", a.RecoveryCodesLeft())
	}

	// Changing the account otherwise leaves the second factor alone.
	if _, err := s.UpdateAccount("alice", func(a *Account) error { a.TwoFactor = nil; a.DisplayName = "Alice"; return nil }); err != nil {
		t.Fatal(err)
	}
	if a, _ = s.Account("alice"); !a.TwoFactorEnabled() || a.DisplayName != "Alice" {
		t.Fatal("UpdateAccount touched the second factor")
	}

	fresh, err := s.NewRecoveryCodes("alice", nil)
	if err != nil || len(fresh) != RecoveryCodes {
		t.Fatal(err)
	}
	if _, err := s.CheckSecondFactor("alice", codes[0]); !errors.Is(err, ErrBadCode) {
		t.Fatal("an old recovery code still works")
	}

	if _, err := s.RemoveTwoFactor("alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckSecondFactor("alice", fresh[0]); !errors.Is(err, ErrTwoFactorOff) {
		t.Fatalf("after removing: %v", err)
	}
	if _, err := s.RemoveTwoFactor("alice", nil); !errors.Is(err, ErrTwoFactorOff) {
		t.Fatalf("removing twice: %v", err)
	}

	// A new authenticator waits half an hour for its first code.
	setup, err = s.BeginTwoFactor("alice", "Beacon")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(31 * time.Minute)
	if _, err := s.ConfirmTwoFactor("alice", codeAt(t, setup.Secret, *now), nil); !errors.Is(err, ErrNoPendingTwoFactor) {
		t.Fatalf("a stale setup confirmed: %v", err)
	}
}

func TestSignInChallenge(t *testing.T) {
	s, now := openTest(t)
	id, c, err := s.CreateSignInChallenge("alice", SignInConsole, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.Hash, id) || !c.Setup {
		t.Fatalf("challenge %+v", c)
	}
	if got, err := s.Challenge(id); err != nil || got.User != "alice" {
		t.Fatalf("challenge: %+v %v", got, err)
	}
	for i := range challengeAttempts - 1 {
		if !s.FailChallenge(id) {
			t.Fatalf("out of attempts after %d", i+1)
		}
	}
	if s.FailChallenge(id) {
		t.Fatal("a fifth wrong code left it open")
	}
	if _, err := s.Challenge(id); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("after five wrong codes: %v", err)
	}
	open := func(user, kind string) string {
		t.Helper()
		id, _, err := s.CreateSignInChallenge(user, kind, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Challenge(id); err != nil {
			t.Fatalf("a new challenge: %v", err)
		}
		return id
	}
	id = open("alice", SignInConsole)
	*now = now.Add(challengeTTL)
	if _, err := s.Challenge(id); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("expired: %v", err)
	}
	id = open("bob", SignInOAuth)
	s.EndChallenge(id)
	if _, err := s.Challenge(id); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("ended: %v", err)
	}
}

func TestSignInLog(t *testing.T) {
	s, now := openTest(t)
	s.SetClock(func() time.Time { return *now })
	for _, e := range []SignIn{
		{Username: "Alice", Kind: SignInConsole, Method: MethodPassword, Result: SignInWrongPassword, Address: "192.0.2.1", UserAgent: "Firefox\nx"},
		{Username: "alice", Kind: SignInConsole, Method: MethodTOTP, Result: SignInSuccess, Address: "192.0.2.1"},
		{Username: "alice", Agent: "bot", Kind: SignInSSH, Method: "public_key", Result: SignInRefused, Detail: "web-1: no access"},
		{Username: "bob", Kind: SignInOAuth, Method: MethodPassword, Result: SignInLocked},
	} {
		if err := s.RecordSignIn(e); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Minute)
	}
	all, total, err := s.SignIns(SignInFilter{})
	if err != nil || total != 4 || len(all) != 4 {
		t.Fatalf("all: %d %d %v", len(all), total, err)
	}
	if all[0].Username != "bob" || all[3].Username != "alice" || all[3].UserAgent != "Firefox x" {
		t.Fatalf("order or cleaning: %+v", all)
	}
	mine, total, _ := s.SignIns(SignInFilter{Username: "alice"})
	if total != 3 || mine[0].Agent != "bot" || mine[0].Detail != "web-1: no access" {
		t.Fatalf("alice's: %+v", mine)
	}
	failed, _, _ := s.SignIns(SignInFilter{Result: SignInWrongPassword})
	if len(failed) != 1 || failed[0].Method != MethodPassword || failed[0].Address != "192.0.2.1" {
		t.Fatalf("failed: %+v", failed)
	}
	ssh, _, _ := s.SignIns(SignInFilter{Kind: SignInSSH})
	if len(ssh) != 1 {
		t.Fatalf("ssh: %+v", ssh)
	}
	if res, err := s.VerifySignIns(); err != nil {
		t.Fatalf("verify: %+v %v", res, err)
	}
}

func TestAccountSessions(t *testing.T) {
	s, now := openTest(t)
	a := owner(t, s, "alice")
	one, cs1, err := s.CreateAccountSession(a, time.Hour, SessionInfo{Address: "192.0.2.1", UserAgent: "Firefox", Method: MethodPassword})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	two, _, _ := s.CreateAccountSession(a, time.Hour, SessionInfo{Address: "192.0.2.2", UserAgent: "Safari", Method: MethodTOTP})
	list := s.AccountSessions("alice")
	if len(list) != 2 || list[0].UserAgent != "Safari" || list[1].ID() != cs1.ID() {
		t.Fatalf("sessions %+v", list)
	}
	if !cs1.ConfirmedWithin(*now, 10*time.Minute) {
		t.Error("a fresh sign-in counts as a confirmation")
	}
	*now = now.Add(20 * time.Minute)
	got, _ := s.ConsoleSessionByID(one)
	if got.ConfirmedWithin(*now, 10*time.Minute) {
		t.Error("twenty minutes on, still confirmed")
	}
	s.TouchConsoleSession(got)
	if _, err := s.ConfirmConsoleSession(one); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ConsoleSessionByID(one)
	if !got.LastSeen.Equal(*now) || !got.ConfirmedWithin(*now, time.Minute) {
		t.Fatalf("touched and confirmed: %+v", got)
	}
	if err := s.EndAccountSession("bob", cs1.ID()); !errors.Is(err, ErrNotFound) {
		t.Fatal("ended someone else's session")
	}
	if err := s.EndAccountSession("alice", cs1.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsoleSessionByID(one); !errors.Is(err, ErrNoSession) {
		t.Fatal("the ended session still works")
	}
	if _, err := s.ConsoleSessionByID(two); err != nil {
		t.Fatal("the other session ended too")
	}
}
