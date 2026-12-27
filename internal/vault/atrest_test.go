package vault

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil/atrest"
)

// Whoever has the database alone reads the names of the vault's items there, and what a list shows of them, but
// no value an item keeps: of every type, one replaced by another too, and none in the operation log.
func TestTheDatabaseGivesNoValueAway(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops")
	kept := map[string]string{}
	add := func(in ItemInput) Item {
		t.Helper()
		in.CollectionIDs = &[]string{ops.ID}
		it, err := e.v.CreateItem(e.ctx, e.alice, "console", in)
		if err != nil {
			t.Fatalf("%s: %v", str(in.Name), err)
		}
		return it
	}
	value := func(what, v string) *string { kept[what] = v; return &v }

	login := add(ItemInput{Type: TypeLogin, Name: s("Database"), Content: Content{Notes: value("a login's notes", "ask the night shift first"),
		Login: &Login{Username: s("app"), Password: value("a password", "Correct-Horse-9"), TOTP: value("a TOTP secret", "JBSWY3DPEHPK3PXP")},
		Fields: []Field{{Name: "PIN", Type: FieldHidden, Value: value("a hidden field", "pin-of-the-safe")},
			{Name: "Host", Type: FieldText, Value: value("a text field", "rack-seven-below")}}}})
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", login.ID, ItemInput{Revision: login.Revision,
		Content: Content{Login: &Login{Password: value("the password after it", "Battery-Staple-8")}}}); err != nil {
		t.Fatal(err)
	}
	if r, err := e.v.Reveal(e.ctx, e.alice, "console", login.ID, RevealInput{}); err != nil || len(r.PasswordHistory) != 1 || r.PasswordHistory[0].Password != kept["a password"] {
		t.Fatalf("the replaced password is kept: %+v %v", r.PasswordHistory, err)
	}
	add(ItemInput{Type: TypeNote, Name: s("Plan"), Content: Content{Notes: value("a note", "the plan is in the drawer")}})
	add(ItemInput{Type: TypeCard, Name: s("Card"), Content: Content{Card: &Card{Brand: s("Visa"), Number: value("a card's number", "4111111111111111")}}})
	add(ItemInput{Type: TypeIdentity, Name: s("Me"), Content: Content{Identity: &Identity{FirstName: s("Alice"), SSN: value("a social security number", "000-12-3456-789"),
		PassportNumber: value("a passport's number", "X0123456789"), LicenseNumber: value("a licence's number", "L-9876543210")}}})
	add(ItemInput{Type: TypeAPI, Name: s("Upstream"), Content: Content{API: &API{Endpoint: s("https://api.example.com"), Secret: value("an API's secret", "sk-live-Zq8vN4tR7w")}}})
	key := add(ItemInput{Type: TypeSSHKey, Name: s("Deploy key"), GenerateKey: true})
	r, err := e.v.Reveal(e.ctx, e.alice, "console", key.ID, RevealInput{})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(str(r.SSHKey.PrivateKey), "\n")
	value("a private key", lines[len(lines)/2])

	log, err := json.Marshal(e.db.AuditLog(1000))
	if err != nil {
		t.Fatal(err)
	}
	for what, v := range kept {
		if len(v) < 10 {
			t.Fatalf("%s is %q: too short to look for", what, v)
		}
		if found := atrest.Database(t, e.db.Storage(), v); len(found) != 0 {
			t.Errorf("%s is in the clear in %q", what, found)
		}
		if atrest.Holds(log, v) {
			t.Errorf("%s is in the operation log", what)
		}
	}
	if found := atrest.Database(t, e.db.Storage(), "Deploy key"); len(found) == 0 {
		t.Error("the items' names are not found either: the search looks in the wrong place")
	}
}
