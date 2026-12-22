package vault

import (
	"testing"
	"time"
)

// TestRepromptOff: an item that asks for the password every time asks for it to stop asking too, so that a
// console left open cannot turn that off and reveal it. Turning it on asks for nothing.
func TestRepromptOff(t *testing.T) {
	e := newEnv(t)
	bank := e.login(e.bob, "Bank")
	set := func(on bool, password string) error {
		cur, err := e.v.Get(e.bob, bank.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.v.UpdateItem(e.ctx, e.bob, "console", bank.ID, ItemInput{Reprompt: b(on), Password: password, Revision: cur.Revision})
		return err
	}
	e.advance(5 * time.Hour)
	if err := set(false, ""); err != nil {
		t.Fatalf("off, where it was off: %v", err)
	}
	if err := set(true, ""); err != nil {
		t.Fatalf("on: %v", err)
	}
	want(t, set(false, ""), ErrPassword, "off without the password")
	want(t, set(false, "wrong"), ErrPassword, "off with a wrong password")
	_, err := e.v.Reveal(e.ctx, e.bob, "console", bank.ID, RevealInput{Field: "password", Purpose: "copy"})
	want(t, err, ErrPassword, "a reveal without the password")
	cur, err := e.v.Get(e.bob, bank.ID)
	if err != nil || !cur.Reprompt {
		t.Fatalf("the item still asks: %+v %v", cur, err)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", bank.ID, ItemInput{Name: s("The bank"), Reprompt: b(true), Revision: cur.Revision}); err != nil {
		t.Fatalf("its name, still asking: %v", err)
	}
	if err := set(false, "password-of-bob"); err != nil {
		t.Fatalf("off with the password: %v", err)
	}
	if _, err := e.v.Reveal(e.ctx, e.bob, "console", bank.ID, RevealInput{Field: "password", Purpose: "copy"}); err != nil {
		t.Fatalf("a reveal afterwards: %v", err)
	}
}

// TestPasskeyNeedsRecentSignIn: Beacon tells a site the person was verified, so a passkey is made and used
// only soon after a sign-in or the password, in the console too, where a reveal needs neither.
func TestPasskeyNeedsRecentSignIn(t *testing.T) {
	e := newEnv(t)
	db := e.login(e.bob, "DB")
	made, cred := e.passkeyFor(e.bob, db.ID)
	id := made.Credential.ID
	if _, err := e.signs(e.bob, db.ID, id, cred.PublicKey); err != nil {
		t.Fatalf("after signing in: %v", err)
	}
	e.advance(16 * time.Minute)
	if _, err := e.v.Reveal(e.ctx, e.bob, "console", db.ID, RevealInput{Field: "password", Purpose: "copy"}); err != nil {
		t.Fatalf("a reveal later: %v", err)
	}
	_, err := e.signs(e.bob, db.ID, id, cred.PublicKey)
	want(t, err, ErrReauth, "a signature later")
	for _, item := range []string{db.ID, ""} {
		_, err = e.v.CreatePasskey(e.ctx, e.bob, "console", PasskeyInput{Origin: "https://shop.example.com", RP: PasskeyRP{ID: "shop.example.com"},
			User: PasskeyUser{ID: "dXNlcg", Name: "bob"}, Challenge: "AQEBAQEBAQEBAQEBAQEBAQ", ItemID: item})
		want(t, err, ErrReauth, "a passkey later")
	}
	e.fresh(e.bob)
	if _, err := e.signs(e.bob, db.ID, id, cred.PublicKey); err != nil {
		t.Fatalf("after the password: %v", err)
	}
}
