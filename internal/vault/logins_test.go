package vault

import (
	"testing"
	"time"
)

func TestSaveLoginFromAPage(t *testing.T) {
	e := newEnv(t)
	it, err := e.v.SaveLogin(e.ctx, e.bob, "extension", LoginInput{URI: "https://www.Example.com:8443/sign-in?next=/home#top", Username: " bob@example.com ", Password: "Fresh-Pass-1"})
	if err != nil || it.Type != TypeLogin || it.Owner != "bob" || it.Name != "example.com" || len(it.CollectionIDs) != 0 || it.Summary.Username != "bob@example.com" {
		t.Fatalf("saved: %+v %v", it, err)
	}
	if len(it.Summary.URIs) != 1 || it.Summary.URIs[0].URI != "https://www.example.com:8443" {
		t.Fatalf("the address is the page's origin: %+v", it.Summary.URIs)
	}
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", it.ID, RevealInput{})
	if str(r.Login.Password) != "Fresh-Pass-1" {
		t.Fatalf("the password: %+v", r.Login)
	}
	if a := e.actions(it.ID); !hasAction(a, "bob vault.item.create") || hasAction(a, "example.com") {
		t.Errorf("recorded: %v", a)
	}
	if it, err := e.v.SaveLogin(e.ctx, e.bob, "extension", LoginInput{Name: "Mail", URI: "http://mail.example.com/", Password: "p"}); err != nil || it.Name != "Mail" || it.Summary.Username != "" {
		t.Fatalf("named, without a username: %+v %v", it, err)
	}
	for _, bad := range []LoginInput{
		{URI: "https://example.com"},
		{URI: "ftp://example.com", Password: "p"},
		{URI: "javascript:alert(1)", Password: "p"},
		{URI: "https://user:pw@example.com", Password: "p"},
		{URI: "example.com", Password: "p"},
	} {
		if _, err := e.v.SaveLogin(e.ctx, e.bob, "extension", bad); err == nil {
			t.Errorf("%+v saved", bad)
		}
	}
	_, err = e.v.SaveLogin(e.ctx, e.agent, "api", LoginInput{URI: "https://example.com", Password: "p"})
	want(t, err, ErrDenied, "an agent without a grant on its owner's vault saves a login")
}

func TestSetAndComparePassword(t *testing.T) {
	e := newEnv(t)
	own := e.login(e.bob, "Mail")
	bank, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Bank"), Reprompt: b(true),
		Content: Content{Login: &Login{Username: s("bob"), Password: s("bank-pass-123")}}})
	if err != nil {
		t.Fatal(err)
	}
	note, _ := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Note"), Content: Content{Notes: s("x")}})
	view := e.collection("Viewed", Member{Kind: MemberPerson, Name: "bob", Permission: PermView})
	edit := e.collection("Edited", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	hidden := e.collection("Hidden", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	viewed := e.login(e.alice, "Viewed DB", view.ID)
	edited := e.login(e.alice, "Edited DB", edit.ID)
	secret := e.login(e.alice, "Hidden DB", hidden.ID)

	// compare: under a reveal's rules, nothing recorded
	if changed, err := e.v.ComparePassword(e.bob, own.ID, "Correct-Horse-9"); err != nil || changed {
		t.Fatalf("the same password: %v %v", changed, err)
	}
	if changed, err := e.v.ComparePassword(e.bob, own.ID, "Correct-Horse-10"); err != nil || !changed {
		t.Fatalf("another password: %v %v", changed, err)
	}
	if changed, err := e.v.ComparePassword(e.bob, viewed.ID, "x"); err != nil || !changed {
		t.Fatalf("a login bob views: %v %v", changed, err)
	}
	_, err = e.v.ComparePassword(e.bob, secret.ID, "Correct-Horse-9")
	want(t, err, ErrDenied, "a login bob sees without secrets")
	_, err = e.v.ComparePassword(e.bob, bank.ID, "bank-pass-123")
	want(t, err, ErrPassword, "a reprompt login")
	_, err = e.v.ComparePassword(e.bob, note.ID, "x")
	want(t, err, ErrInput, "a note")
	_, err = e.v.ComparePassword(e.carol, own.ID, "x")
	want(t, err, ErrNotFound, "someone else's login")
	_, err = e.v.ComparePassword(e.agent, own.ID, "x")
	want(t, err, ErrNotFound, "an agent without a grant")
	for _, a := range e.actions(own.ID) {
		if !hasAction([]string{a}, "vault.item.create") {
			t.Errorf("a comparison was recorded: %s", a)
		}
	}
	e.advance(RecentWindow + time.Minute)
	if changed, err := e.v.ComparePassword(e.bob, own.ID, "x"); err != nil || !changed {
		t.Fatalf("long after the sign-in: %v %v", changed, err)
	}

	// set: with edit, keeping the old password in the history
	got, err := e.v.SetPassword(e.ctx, e.bob, "extension", own.ID, "Correct-Horse-10", 0)
	if err != nil || got.Revision != 2 {
		t.Fatalf("set: %+v %v", got, err)
	}
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", own.ID, RevealInput{})
	if str(r.Login.Password) != "Correct-Horse-10" || len(r.PasswordHistory) != 1 || r.PasswordHistory[0].Password != "Correct-Horse-9" ||
		str(r.Login.Username) != "app" || str(r.Notes) != "primary database" || len(r.Login.URIs) != 1 {
		t.Fatalf("after: %+v %+v", r.Login, r.PasswordHistory)
	}
	if _, err := e.v.SetPassword(e.ctx, e.bob, "extension", edited.ID, "Edited-Pass-2", 0); err != nil {
		t.Fatalf("a login bob edits: %v", err)
	}
	_, err = e.v.SetPassword(e.ctx, e.bob, "extension", viewed.ID, "x", 0)
	want(t, err, ErrDenied, "a login bob only views")
	_, err = e.v.SetPassword(e.ctx, e.bob, "extension", note.ID, "x", 0)
	want(t, err, ErrInput, "a note's password")
	_, err = e.v.SetPassword(e.ctx, e.bob, "extension", own.ID, "", 0)
	want(t, err, ErrInput, "an empty password")
	_, err = e.v.SetPassword(e.ctx, e.carol, "extension", own.ID, "x", 0)
	want(t, err, ErrNotFound, "someone else's login")
	_, err = e.v.SetPassword(e.ctx, e.agent, "api", own.ID, "x", 0)
	want(t, err, ErrNotFound, "an agent without a grant")
	// in the console, a reprompt login changes as any other
	if _, err := e.v.SetPassword(e.ctx, e.bob, "console", bank.ID, "bank-pass-456", 0); err != nil {
		t.Fatalf("a reprompt login from the console: %v", err)
	}
	if _, err := e.v.Trash(e.ctx, e.bob, "console", own.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.SetPassword(e.ctx, e.bob, "extension", own.ID, "x", 0)
	want(t, err, ErrInput, "a login in the trash")
}
