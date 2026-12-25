package vault

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

func TestTOTPFoldersAndKeys(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Mail")
	code, err := e.v.ItemTOTP(e.ctx, e.bob, "console", it.ID, "")
	if err != nil || len(code.Code) != 6 || code.Remaining < 1 || code.Remaining > 30 {
		t.Fatal(code, err)
	}
	if _, err := e.v.ItemTOTP(e.ctx, e.bob, "console", it.ID, ""); err != nil {
		t.Fatal(err)
	}
	looks := 0
	for _, a := range e.db.AuditLog(50) {
		if a.Action == "vault.item.totp" {
			looks++
		}
	}
	if looks != 1 {
		t.Fatalf("TOTP looks within ten minutes are recorded once, got %d", looks)
	}
	_, err = e.v.ItemTOTP(e.ctx, e.agent, "mcp", it.ID, "")
	want(t, err, ErrNotFound, "the TOTP of an item no grant gives the agent")

	// folders: deleting one leaves its items in no folder
	f, _ := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &f.ID}); err != nil {
		t.Fatal(err)
	}
	if fs, _ := e.v.Folders(e.bob); len(fs) != 1 || fs[0].Items != 1 {
		t.Fatalf("folders: %+v", fs)
	}
	if list, _ := e.v.List(e.bob, Filter{Folder: f.ID}); len(list) != 1 {
		t.Fatal("folder filter")
	}
	if _, err := e.v.RenameFolder(e.ctx, e.alice, "console", f.ID, "Mine"); !errors.Is(err, ErrNotFound) {
		t.Fatal("folders are their owner's")
	}
	if err := e.v.DeleteFolder(e.ctx, e.bob, "console", f.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.v.Get(e.bob, it.ID); got.FolderID != "" {
		t.Fatal("the item stays in a deleted folder")
	}
	other := "nope"
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &other})
	want(t, err, ErrNotFound, "an unknown folder")

	// an SSH key generated on request, its private half a secret
	key, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeSSHKey, Name: s("deploy"), GenerateKey: true})
	if err != nil || !strings.HasPrefix(key.Summary.Fingerprint, "SHA256:") {
		t.Fatal(key, err)
	}
	got, _ := e.v.Get(e.bob, key.ID)
	if got.SSHKey == nil || got.SSHKey.PrivateKey != nil || !strings.HasPrefix(str(got.SSHKey.PublicKey), "ssh-ed25519 ") {
		t.Fatalf("ssh key detail: %+v", got.SSHKey)
	}
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", key.ID, RevealInput{})
	if !strings.Contains(str(r.SSHKey.PrivateKey), "OPENSSH PRIVATE KEY") {
		t.Fatal("private key")
	}
	_, err = e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("x"), GenerateKey: true})
	want(t, err, ErrInput, "generate a key for a login")
}

// TestEmptySecrets: a card's and an identity's summary name the secret fields that hold nothing, for a
// view to leave out, and a change that fills one takes it off the list.
func TestEmptySecrets(t *testing.T) {
	e := newEnv(t)
	card, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeCard, Name: s("Visa"),
		Content: Content{Card: &Card{Number: s("4111 1111 1111 1111")}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := card.Summary.EmptySecrets; !slices.Equal(got, []string{"code"}) || card.Summary.CardLast4 != "1111" {
		t.Fatalf("the card's empty secrets: %v", got)
	}
	id, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeIdentity, Name: s("Me"),
		Content: Content{Identity: &Identity{FirstName: s("Bob"), PassportNumber: s("P123456")}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := id.Summary.EmptySecrets; !slices.Equal(got, []string{"ssn", "license_number"}) {
		t.Fatalf("the identity's empty secrets: %v", got)
	}
	upd, err := e.v.UpdateItem(e.ctx, e.bob, "console", card.ID, ItemInput{Revision: card.Revision, Content: Content{Card: &Card{Code: s("123")}}})
	if err != nil || len(upd.Summary.EmptySecrets) != 0 {
		t.Fatalf("a code given: %v %v", upd.Summary.EmptySecrets, err)
	}
	// the other types list none
	if it := e.login(e.bob, "Mail"); len(it.Summary.EmptySecrets) != 0 {
		t.Fatalf("a login: %v", it.Summary.EmptySecrets)
	}
}

// TestSearchCardDigits: a card is found by the last four digits of its number, as its row shows them.
func TestSearchCardDigits(t *testing.T) {
	e := newEnv(t)
	card, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeCard, Name: s("Visa"),
		Content: Content{Card: &Card{Brand: s("Visa"), Number: s("4111 1111 1111 4242")}}})
	if err != nil {
		t.Fatal(err)
	}
	e.login(e.bob, "Mail")
	if found, err := e.v.List(e.bob, Filter{Search: "4242"}); err != nil || len(found) != 1 || found[0].ID != card.ID {
		t.Fatalf("search by the last four digits: %+v %v", found, err)
	}
	if found, _ := e.v.List(e.bob, Filter{Search: "4111"}); len(found) != 0 {
		t.Fatalf("the rest of the number is no part of a search: %+v", found)
	}
}

func TestHiddenFieldsAndValidation(t *testing.T) {
	e := newEnv(t)
	it, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("DB"),
		Content: Content{Fields: []Field{{Name: "pin", Type: FieldHidden, Value: s("4711")}, {Name: "env", Value: s("prod")}}}})
	if err != nil {
		t.Fatal(err)
	}
	// a change that sends the hidden field without its value keeps the value
	upd, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Revision: it.Revision,
		Content: Content{Fields: []Field{{Name: "pin", Type: FieldHidden}, {Name: "env", Value: s("staging")}}}})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.v.Reveal(e.ctx, e.bob, "console", upd.ID, RevealInput{})
	if str(r.Fields[0].Value) != "4711" || str(r.Fields[1].Value) != "staging" {
		t.Fatalf("fields: %+v", r.Fields)
	}
	for name, in := range map[string]ItemInput{
		"no name":        {Type: TypeNote},
		"bad type":       {Type: "wallet", Name: s("x")},
		"bad totp":       {Type: TypeLogin, Name: s("x"), Content: Content{Login: &Login{TOTP: s("not!base32")}}},
		"bad match":      {Type: TypeLogin, Name: s("x"), Content: Content{Login: &Login{URIs: []URI{{URI: "https://a.example.com", Match: "fuzzy"}}}}},
		"secret in name": {Type: TypeLogin, Name: s("pw Secret-12345"), Content: Content{Login: &Login{Password: s("Secret-12345")}}},
		"private host":   {Type: TypeAPI, Name: s("x"), Content: Content{API: &API{Endpoint: s("https://10.0.0.1/"), Secret: s("k-0123456789")}}},
		"plain http":     {Type: TypeAPI, Name: s("x"), Content: Content{API: &API{Endpoint: s("http://api.example.com/"), Secret: s("k-0123456789")}}},
		"bad boolean":    {Type: TypeNote, Name: s("x"), Content: Content{Fields: []Field{{Name: "b", Type: FieldBoolean, Value: s("maybe")}}}},
	} {
		if _, err := e.v.CreateItem(e.ctx, e.bob, "console", in); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a standalone token (no person, no agent) has no vault
	_, err = e.v.List(store.Principal{Token: "ci", Scopes: []string{UseScope}}, Filter{})
	want(t, err, ErrDenied, "a token of its own")
	// the type of an item never changes
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Type: TypeCard, Revision: upd.Revision})
	want(t, err, ErrInput, "type change")
	// trashed items are not changed until restored
	if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Name: s("y"), Revision: upd.Revision + 1})
	want(t, err, ErrInput, "change a trashed item")
	e.advance(time.Minute)
}
