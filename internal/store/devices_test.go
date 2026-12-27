package store

import (
	"strings"
	"testing"
	"time"
)

func TestDeviceCredential(t *testing.T) {
	s, _ := open(t)
	defer func() { _ = s.Close() }()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	code, _, err := s.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Join(code, "alice", "Alice", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	consoleID, _, err := s.CreateAccountSession(alice, time.Hour, SessionInfo{UserAgent: "Firefox"})
	if err != nil {
		t.Fatal(err)
	}

	secret, cs, err := s.CreateDeviceSession(alice, "Chrome on macOS", SessionInfo{Address: "192.0.2.1", UserAgent: "Chrome"}, "code-hash")
	if err != nil || !strings.HasPrefix(secret, DevicePrefix) || cs.Kind != SessionExtension || !cs.Expires.Equal(now.Add(DeviceLifetime)) {
		t.Fatalf("issuing: %q %+v %v", secret, cs, err)
	}
	if strings.Contains(cs.Hash, secret) || cs.Hash == secret {
		t.Fatal("the secret is stored in the clear")
	}
	p, _, ok := s.AuthenticateDevice(secret)
	if !ok || p.User != "alice" || !p.Device() || !p.Person() || p.Agent != "" || len(p.Scopes) != 0 || p.Owner() {
		t.Fatalf("the device's principal: %+v %v", p, ok)
	}
	if p.SessionProof() == "" {
		t.Fatal("the device has no proof for the vault's recent sign-in")
	}

	// it is never a console session, nor a token or an OAuth sign-in
	if _, err := s.ConsoleSessionByID(secret); err == nil {
		t.Fatal("the device credential works as the console's cookie")
	}
	if _, ok := s.Authenticate(secret); ok {
		t.Fatal("the device credential works as a token")
	}
	if !s.Issued(secret) || s.Issued(DevicePrefix+"guessed") {
		t.Fatal("Issued does not tell the device credential from a guess")
	}
	if _, _, ok := s.AuthenticateDevice(DevicePrefix + consoleID); ok {
		t.Fatal("a console session's id works as a device credential")
	}
	if _, _, ok := s.AuthenticateDevice(consoleID); ok {
		t.Fatal("a console session's id works as a device credential")
	}

	// listed with the sessions; used within its lifetime, it is renewed
	if len(s.AccountSessions("alice")) != 2 || len(s.Devices("alice")) != 1 {
		t.Fatalf("sessions %d, devices %d", len(s.AccountSessions("alice")), len(s.Devices("alice")))
	}
	now = now.Add(29 * 24 * time.Hour)
	if p, _, ok := s.AuthenticateDevice(secret); !ok || !p.Expires.Equal(now.Add(DeviceLifetime)) {
		t.Fatalf("a use within its lifetime does not renew it: %v %v", p.Expires, ok)
	}
	now = now.Add(DeviceLifetime + time.Minute)
	if _, _, ok := s.AuthenticateDevice(secret); ok {
		t.Fatal("the device credential outlives 30 days without use")
	}

	// a new password ends it, with the console sessions
	secret, _, _ = s.CreateDeviceSession(alice, "Chrome", SessionInfo{}, "")
	if _, _, ok := s.AuthenticateDevice(secret); !ok {
		t.Fatal("a new device credential does not work")
	}
	if err := s.SetPassword("alice", "another long password", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.AuthenticateDevice(secret); ok {
		t.Fatal("the device credential survives a new password")
	}

	// disabling the account refuses it; ending it by id and by itself
	alice, _ = s.Account("alice")
	secret, cs, _ = s.CreateDeviceSession(alice, "Edge", SessionInfo{}, "")
	if _, err := s.EndDevice("bob", cs.ID()); err == nil {
		t.Fatal("someone else ended alice's device")
	}
	if _, err := s.EndDevice("alice", cs.ID()); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.AuthenticateDevice(secret); ok {
		t.Fatal("an ended device still works")
	}
	secret, _, _ = s.CreateDeviceSession(alice, "Firefox", SessionInfo{}, "the-code")
	p, _, _ = s.AuthenticateDevice(secret)
	if _, ok := s.RevokeDeviceCode("the-code"); !ok {
		t.Fatal("revoking by the code found nothing")
	}
	if _, _, ok := s.AuthenticateDevice(secret); ok {
		t.Fatal("a device revoked by its code still works")
	}
	if _, err := s.EndOwnDevice(p); err == nil {
		t.Fatal("ending a revoked device again worked")
	}
}
