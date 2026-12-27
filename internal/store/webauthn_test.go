package store

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

func key(id string) WebAuthnCredential {
	return WebAuthnCredential{ID: id, Name: "Key " + id, PublicKey: []byte{0xa1, 0x01, 0x02}, Discoverable: true}
}

func TestWebAuthnCredentials(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "bob", "viewer")

	// the user handle is random, kept, and never the username
	h1, err := s.WebAuthnUserHandle("alice")
	if err != nil || len(h1) != 32 || bytes.Contains(h1, []byte("alice")) {
		t.Fatalf("a user handle: %x %v", h1, err)
	}
	if h2, _ := s.WebAuthnUserHandle("alice"); !bytes.Equal(h1, h2) {
		t.Fatal("the user handle changed")
	}
	if hb, _ := s.WebAuthnUserHandle("bob"); bytes.Equal(h1, hb) {
		t.Fatal("two accounts share a user handle")
	}
	if a, _ := s.Account("alice"); !a.SameUserHandle(h1) || a.SameUserHandle(nil) || a.SameUserHandle([]byte("x")) {
		t.Fatal("SameUserHandle")
	}

	recorded := 0
	c, err := s.AddWebAuthnCredential("alice", key("k1"), func(before, after Account) []AuditEntry {
		recorded++
		if len(before.WebAuthn) != 0 || len(after.WebAuthn) != 1 {
			t.Errorf("the record: %d then %d", len(before.WebAuthn), len(after.WebAuthn))
		}
		return []AuditEntry{{Actor: "alice", Action: "webauthn_add", Target: "alice"}}
	})
	if err != nil || recorded != 1 || !c.Created.Equal(*now) {
		t.Fatalf("adding: %+v %v", c, err)
	}
	if !hasAudit(s, "webauthn_add") {
		t.Error("not in the audit log")
	}
	if _, err := s.AddWebAuthnCredential("bob", key("k1"), nil); !errors.Is(err, ErrExists) {
		t.Errorf("a key another account holds: %v", err)
	}
	if _, err := s.AddWebAuthnCredential("alice", key("k1"), nil); !errors.Is(err, ErrExists) {
		t.Errorf("the same key twice: %v", err)
	}
	if _, err := s.AddWebAuthnCredential("alice", WebAuthnCredential{ID: "k2", Name: "two\nlines", PublicKey: []byte{1}}, nil); !errors.Is(err, ErrBadKeyName) {
		t.Errorf("a name on two lines: %v", err)
	}
	a, c2, ok := s.AccountByWebAuthn("k1")
	if !ok || a.Username != "alice" || c2.Name != "Key k1" {
		t.Fatalf("found by its ID: %v %+v", ok, c2)
	}
	if _, _, ok := s.AccountByWebAuthn("nope"); ok {
		t.Error("an unknown key is found")
	}

	// an account change leaves the keys and the handle as they are
	if _, err := s.UpdateAccount("alice", func(a *Account) error { a.WebAuthn, a.WebAuthnUser, a.DisplayName = nil, "", "Alice"; return nil }); err != nil {
		t.Fatal(err)
	}
	if a, _ := s.Account("alice"); len(a.WebAuthn) != 1 || !a.SameUserHandle(h1) || !a.HasSecondFactor() {
		t.Fatalf("an account change took the keys: %+v", a.WebAuthn)
	}

	// the counter: it moves on; one that does not is refused and changes nothing; zero is taken
	*now = now.Add(time.Minute)
	if got, err := s.UseWebAuthnCredential("alice", "k1", 5); err != nil || got.SignCount != 5 || !got.LastUsed.Equal(*now) {
		t.Fatalf("using it: %+v %v", got, err)
	}
	for _, back := range []uint32{5, 4, 1} {
		if _, err := s.UseWebAuthnCredential("alice", "k1", back); !errors.Is(err, ErrSignCount) {
			t.Errorf("the counter at %d after 5: %v", back, err)
		}
	}
	if got, err := s.UseWebAuthnCredential("alice", "k1", 0); err != nil || got.SignCount != 5 {
		t.Errorf("a zero counter: %+v %v", got, err)
	}
	if got, err := s.UseWebAuthnCredential("alice", "k1", 6); err != nil || got.SignCount != 6 {
		t.Errorf("the counter on: %+v %v", got, err)
	}
	if _, err := s.UseWebAuthnCredential("bob", "k1", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's key: %v", err)
	}

	// at most MaxWebAuthnCredentials
	for i := 2; i <= MaxWebAuthnCredentials; i++ {
		if _, err := s.AddWebAuthnCredential("alice", key(fmt.Sprint("k", i)), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddWebAuthnCredential("alice", key("one-too-many"), nil); !errors.Is(err, ErrTooManyKeys) {
		t.Errorf("one key too many: %v", err)
	}

	// removing: not the last second factor while it is required; the remembered devices go with the last
	for i := 2; i <= MaxWebAuthnCredentials; i++ {
		if _, err := s.RemoveWebAuthnCredential("alice", fmt.Sprint("k", i), false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.RememberDevice("alice", SessionInfo{UserAgent: "Firefox"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveWebAuthnCredential("alice", "k1", true); !errors.Is(err, ErrSecondFactorRequired) {
		t.Errorf("the last second factor while required: %v", err)
	}
	if _, err := s.RemoveWebAuthnCredential("alice", "nope", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown key: %v", err)
	}
	if gone, err := s.RemoveWebAuthnCredential("alice", "k1", false); err != nil || gone.ID != "k1" {
		t.Fatalf("removing the last: %+v %v", gone, err)
	}
	if a, _ := s.Account("alice"); a.HasSecondFactor() || len(s.RememberedDevices("alice")) != 0 {
		t.Errorf("after the last key: %v, %d remembered", a.HasSecondFactor(), len(s.RememberedDevices("alice")))
	}
	if _, _, ok := s.AccountByWebAuthn("k1"); ok {
		t.Error("a removed key is still found")
	}
}

func hasAudit(s *Store, action string) bool {
	for _, e := range s.AuditLog(50) {
		if e.Action == action {
			return true
		}
	}
	return false
}

func TestWebAuthnChallenges(t *testing.T) {
	s, now := openTest(t)
	challenge, c, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyRegister, User: "alice", Bound: "session", Passkey: true})
	if err != nil || len(challenge) != 32 || c.Hash != HashWebAuthnChallenge(challenge) || !c.Expires.Equal(now.Add(WebAuthnChallengeTTL)) {
		t.Fatalf("a challenge: %x %+v %v", challenge, c, err)
	}
	// only its hash is kept
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketWebAuthnChallenges, kv.Range{}, func(k, v []byte) bool {
			if bytes.Contains(v, challenge) || bytes.Contains(v, []byte(base64.RawURLEncoding.EncodeToString(challenge))) || string(k) != c.Hash {
				t.Errorf("the challenge is stored: %s %s", k, v)
			}
			return true
		})
		return nil
	})
	got, err := s.TakeWebAuthnChallenge(challenge)
	if err != nil || got.Kind != CeremonyRegister || got.User != "alice" || got.Bound != "session" || !got.Passkey {
		t.Fatalf("taking it: %+v %v", got, err)
	}
	if _, err := s.TakeWebAuthnChallenge(challenge); !errors.Is(err, ErrWebAuthnChallenge) {
		t.Errorf("taken twice: %v", err)
	}
	if _, err := s.TakeWebAuthnChallenge(nil); !errors.Is(err, ErrWebAuthnChallenge) {
		t.Errorf("no challenge: %v", err)
	}
	// expired: refused, and gone
	old, _, _ := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyPasskey})
	*now = now.Add(WebAuthnChallengeTTL)
	if _, err := s.TakeWebAuthnChallenge(old); !errors.Is(err, ErrWebAuthnChallenge) {
		t.Errorf("expired: %v", err)
	}
	*now = now.Add(-WebAuthnChallengeTTL)
	if _, err := s.TakeWebAuthnChallenge(old); !errors.Is(err, ErrWebAuthnChallenge) {
		t.Errorf("an expired challenge was kept: %v", err)
	}
}

func TestPasskeyChallengesAreBounded(t *testing.T) {
	s, now := openTest(t)
	_, first, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyPasskey})
	if err != nil {
		t.Fatal(err)
	}
	// as many more as there may be but one, each kept as the first is
	if err := s.db.Update(func(tx kv.Tx) error {
		kept := tx.Get(bucketPasskeyChallenges, []byte(first.Hash))
		if kept == nil {
			return errors.New("the first is not kept")
		}
		for i := range maxPasskeyChallenges - 2 {
			hash := HashWebAuthnChallenge([]byte{byte(i >> 8), byte(i)})
			if err := tx.Put(bucketPasskeyChallenges, []byte(hash), bytes.ReplaceAll(kept, []byte(first.Hash), []byte(hash))); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyPasskey}); err != nil {
		t.Fatalf("the last there is room for: %v", err)
	}
	if _, _, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyPasskey}); !errors.Is(err, ErrWebAuthnBusy) {
		t.Fatalf("one more: %v", err)
	}
	// a person's own ceremonies still begin
	if _, _, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonySecondStep, User: "alice"}); err != nil {
		t.Errorf("a second step: %v", err)
	}
	// once they expire, there is room again
	*now = now.Add(WebAuthnChallengeTTL)
	if _, _, err := s.CreateWebAuthnChallenge(WebAuthnChallenge{Kind: CeremonyPasskey}); err != nil {
		t.Errorf("after they expired: %v", err)
	}
}

func TestRememberedDevices(t *testing.T) {
	s, now := openTest(t)
	s.SetTwoFactorKey(testKey(t))
	owner(t, s, "alice")
	invite(t, s, "bob", "viewer")

	if _, _, err := s.RememberDevice("alice", SessionInfo{}, nil); !errors.Is(err, ErrTwoFactorOff) {
		t.Fatalf("without a second factor: %v", err)
	}
	if _, err := s.AddWebAuthnCredential("alice", key("k1"), nil); err != nil {
		t.Fatal(err)
	}
	token, d, err := s.RememberDevice("alice", SessionInfo{Address: "192.0.2.1", UserAgent: "Firefox/140"}, func(d RememberedDevice) []AuditEntry {
		return []AuditEntry{{Actor: "alice", Action: "remembered_device_add", Target: "alice", Detail: d.ID()}}
	})
	if err != nil || token == "" || d.User != "alice" || !d.Expires.Equal(now.Add(RememberFor)) || strings.Contains(d.Hash, token) || d.Hash == token {
		t.Fatalf("remembering: %q %+v %v", token, d, err)
	}
	if RememberedID(token) != d.ID() || !hasAudit(s, "remembered_device_add") {
		t.Error("its ID, or its record")
	}
	if _, ok := s.RememberedDeviceFor(token, "alice"); !ok {
		t.Fatal("not remembered")
	}
	if _, ok := s.RememberedDeviceFor(token, "bob"); ok {
		t.Error("remembered for another account")
	}
	if _, ok := s.RememberedDeviceFor("wrong", "alice"); ok {
		t.Error("a wrong token")
	}
	*now = now.Add(RememberFor)
	if _, ok := s.RememberedDeviceFor(token, "alice"); ok {
		t.Error("remembered after 30 days")
	}
	*now = now.Add(-RememberFor)

	// listing and forgetting one, or all
	t2, _, _ := s.RememberDevice("alice", SessionInfo{UserAgent: "Safari"}, nil)
	list := s.RememberedDevices("alice")
	if len(list) != 2 || len(s.RememberedDevices("bob")) != 0 {
		t.Fatalf("the list: %+v", list)
	}
	if _, err := s.ForgetRememberedDevice("bob", d.ID()); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else forgets it: %v", err)
	}
	if gone, err := s.ForgetRememberedDevice("alice", d.ID()); err != nil || gone.ID() != d.ID() {
		t.Fatalf("forgetting: %+v %v", gone, err)
	}
	if _, ok := s.RememberedDeviceFor(token, "alice"); ok {
		t.Error("forgotten, still remembered")
	}
	if n, err := s.ForgetRememberedDevices("alice"); err != nil || n != 1 {
		t.Errorf("forgetting all: %d %v", n, err)
	}
	if _, ok := s.RememberedDeviceFor(t2, "alice"); ok {
		t.Error("forgotten, still remembered")
	}

	// at most maxRemembered: the oldest goes
	first, _, _ := s.RememberDevice("alice", SessionInfo{}, nil)
	for range maxRemembered {
		*now = now.Add(time.Second)
		if _, _, err := s.RememberDevice("alice", SessionInfo{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.RememberedDevices("alice")) != maxRemembered {
		t.Errorf("%d remembered", len(s.RememberedDevices("alice")))
	}
	if _, ok := s.RememberedDeviceFor(first, "alice"); ok {
		t.Error("the oldest is still remembered")
	}
}

// A new password, a reset, two-factor sign-in turned off or reset, and the account removed: each
// forgets the remembered devices.
func TestRememberedDevicesEnd(t *testing.T) {
	s, now := openTest(t)
	s.SetTwoFactorKey(testKey(t))
	owner(t, s, "alice")
	remembered := func(who string) string {
		t.Helper()
		token, _, err := s.RememberDevice(who, SessionInfo{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	gone := func(what, token, who string) {
		t.Helper()
		if _, ok := s.RememberedDeviceFor(token, who); ok {
			t.Errorf("%s: still remembered", what)
		}
	}
	if _, err := s.AddWebAuthnCredential("alice", key("k1"), nil); err != nil {
		t.Fatal(err)
	}

	token := remembered("alice")
	if err := s.ChangePassword("alice", "correct horse battery", "another fine password", ""); err != nil {
		t.Fatal(err)
	}
	gone("a new password", token, "alice")

	token = remembered("alice")
	code, _, _ := s.CreateResetLink("alice", LinkMaker{Name: "cli", Key: LinkCLI})
	a, _, passkeys, err := s.ResetAccount(code, "a third fine password")
	if err != nil || len(passkeys) != 1 || len(a.WebAuthn) != 0 {
		t.Fatalf("a reset: %d keys removed, %d left, %v", len(passkeys), len(a.WebAuthn), err)
	}
	gone("a reset", token, "alice")

	// two-factor sign-in turned off
	setup, _ := s.BeginTwoFactor("alice", "Beacon")
	if _, err := s.ConfirmTwoFactor("alice", codeAt(t, setup.Secret, *now), nil); err != nil {
		t.Fatal(err)
	}
	token = remembered("alice")
	if _, err := s.RemoveTwoFactor("alice", nil); err != nil {
		t.Fatal(err)
	}
	gone("two-factor sign-in off", token, "alice")

	// reset by an owner: the app, the keys and the devices
	*now = now.Add(time.Minute)
	setup, _ = s.BeginTwoFactor("alice", "Beacon")
	if _, err := s.ConfirmTwoFactor("alice", codeAt(t, setup.Secret, *now), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWebAuthnCredential("alice", key("k2"), nil); err != nil {
		t.Fatal(err)
	}
	token = remembered("alice")
	before, keys, err := s.ResetSecondFactors("alice", nil)
	if err != nil || keys != 1 || !before.HasSecondFactor() {
		t.Fatalf("resetting: %d %v", keys, err)
	}
	if a, _ := s.Account("alice"); a.HasSecondFactor() || a.TwoFactor != nil {
		t.Errorf("after the reset: %+v", a.WebAuthn)
	}
	gone("a two-factor reset", token, "alice")
	if _, _, err := s.ResetSecondFactors("alice", nil); !errors.Is(err, ErrTwoFactorOff) {
		t.Errorf("nothing to reset: %v", err)
	}

	// the account removed
	invite(t, s, "bob", "viewer")
	if _, err := s.AddWebAuthnCredential("bob", key("k3"), nil); err != nil {
		t.Fatal(err)
	}
	token = remembered("bob")
	if _, _, err := s.DeleteAccount("bob", nil); err != nil {
		t.Fatal(err)
	}
	invite(t, s, "bob", "viewer")
	if _, err := s.AddWebAuthnCredential("bob", key("k4"), nil); err != nil {
		t.Fatal(err)
	}
	gone("the account removed and made again", token, "bob")
}
