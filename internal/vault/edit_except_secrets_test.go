package vault

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestEditExceptSecrets is Bitwarden's "Can edit, except passwords": bob edits the collection's items
// and adds his own, but never sees, copies or changes a secret, cannot move an item where its secrets
// would show, and the secrets stay as they were.
func TestEditExceptSecrets(t *testing.T) {
	e := newEnv(t)
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEditWithoutSecrets})
	full := e.collection("Full", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	db := e.login(e.alice, "Database", ops.ID)
	secretField := "hidden-value-77"
	card, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeCard, Name: s("Card"), CollectionIDs: &[]string{ops.ID},
		Content: Content{Card: &Card{CardholderName: s("Ops"), Number: s("4111111111111111"), Code: s("123")},
			Fields: []Field{{Name: "pin", Type: FieldHidden, Value: &secretField}, {Name: "colour", Type: FieldText, Value: s("blue")}}}})
	if err != nil {
		t.Fatal(err)
	}
	api, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("Status API"), CollectionIDs: &[]string{ops.ID},
		Content: Content{API: &API{Endpoint: s("https://api.example.com/v1"), Secret: s("sk-live-0123456789")}}})
	if err != nil {
		t.Fatal(err)
	}

	// read: the collection and the items say the permission; the content comes without secrets
	cs, _ := e.v.Collections(e.bob)
	if len(cs) != 2 || cs[0].Name != "Full" || cs[1].Permission != PermEditWithoutSecrets {
		t.Fatalf("collections: %+v", cs)
	}
	got, err := e.v.Get(e.bob, db.ID)
	if err != nil || got.Permission != PermEditWithoutSecrets || got.Login.Password != nil || got.Login.TOTP != nil || got.Summary.HasTOTP ||
		str(got.Login.Username) != "app" || str(got.Notes) != "primary database" {
		t.Fatalf("get: %+v %+v %v", got, got.Login, err)
	}
	for _, purpose := range []string{"view", "copy"} {
		_, err = e.v.Reveal(e.ctx, e.bob, "console", db.ID, RevealInput{Purpose: purpose, Field: "password"})
		want(t, err, ErrDenied, "a reveal to "+purpose)
	}
	_, err = e.v.ItemTOTP(e.ctx, e.bob, "console", db.ID, "")
	want(t, err, ErrDenied, "a TOTP code")
	_, err = e.v.ComparePassword(e.bob, db.ID, "Correct-Horse-9")
	want(t, err, ErrDenied, "comparing a password")
	if list, _ := e.v.List(e.bob, Filter{URI: "https://db.example.com/login"}); len(list) != 1 || list[0].Permission != PermEditWithoutSecrets {
		t.Fatalf("listed for a page: %+v", list)
	}

	// write: what bob sees changes; the secrets stay
	up, err := e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, ItemInput{Revision: got.Revision, Name: s("Primary database"),
		Content: Content{Notes: s("moved to the new host"), Login: &Login{Username: s("admin"), URIs: []URI{{URI: "https://db2.example.com"}}}}})
	if err != nil || up.Name != "Primary database" || up.Summary.Username != "admin" {
		t.Fatalf("an edit: %+v %v", up, err)
	}
	whole, err := e.v.Reveal(e.ctx, e.alice, "console", db.ID, RevealInput{})
	if err != nil || str(whole.Login.Password) != "Correct-Horse-9" || str(whole.Login.TOTP) != "JBSWY3DPEHPK3PXP" || len(whole.PasswordHistory) != 0 ||
		str(whole.Notes) != "moved to the new host" || whole.Login.URIs[0].URI != "https://db2.example.com" {
		t.Fatalf("the secrets after the edit: %+v %v", whole.Login, err)
	}
	cur := func(id string) int64 {
		it, err := e.v.Get(e.alice, id)
		if err != nil {
			t.Fatal(err)
		}
		return it.Revision
	}
	refused := map[string]ItemInput{
		"a new password":         {Content: Content{Login: &Login{Password: s("guess-1")}}},
		"the current password":   {Content: Content{Login: &Login{Password: s("Correct-Horse-9")}}},
		"a cleared password":     {Content: Content{Login: &Login{Password: s("")}}},
		"a TOTP":                 {Content: Content{Login: &Login{TOTP: s("JBSWY3DPEHPK3PXP")}}},
		"a hidden field's value": {Content: Content{Fields: []Field{{Name: "note", Type: FieldHidden, Value: s("x")}}}},
		"collections":            {CollectionIDs: &[]string{ops.ID, full.ID}},
		"a move":                 {CollectionIDs: &[]string{full.ID}},
	}
	for what, in := range refused {
		in.Revision = cur(db.ID)
		_, err := e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, in)
		want(t, err, ErrDenied, what)
	}
	// unchanged collections are no move
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, ItemInput{Revision: cur(db.ID), CollectionIDs: &[]string{ops.ID}, Name: s("Database")}); err != nil {
		t.Fatal(err)
	}
	// hidden fields: kept by name without a value; never removed, renamed or added
	cardIn := func(fields ...Field) ItemInput {
		return ItemInput{Revision: cur(card.ID), Content: Content{Fields: fields, Card: &Card{CardholderName: s("Ops team")}}}
	}
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", card.ID, cardIn(Field{Name: "pin", Type: FieldHidden}, Field{Name: "colour", Type: FieldText, Value: s("red")})); err != nil {
		t.Fatal(err)
	}
	for what, in := range map[string]ItemInput{
		"a hidden field removed": cardIn(Field{Name: "colour", Type: FieldText, Value: s("red")}),
		"a hidden field renamed": cardIn(Field{Name: "code", Type: FieldHidden}, Field{Name: "colour", Type: FieldText, Value: s("red")}),
		"a hidden field added":   cardIn(Field{Name: "pin", Type: FieldHidden}, Field{Name: "more", Type: FieldHidden}),
		"a card number":          {Revision: cur(card.ID), Content: Content{Card: &Card{Number: s("4000000000000002")}}},
		"a card code":            {Revision: cur(card.ID), Content: Content{Card: &Card{Code: s("999")}}},
	} {
		_, err := e.v.UpdateItem(e.ctx, e.bob, "console", card.ID, in)
		want(t, err, ErrDenied, what)
	}
	cardNow, _ := e.v.Reveal(e.ctx, e.alice, "console", card.ID, RevealInput{})
	if str(cardNow.Card.Number) != "4111111111111111" || str(cardNow.Card.Code) != "123" || str(cardNow.Card.CardholderName) != "Ops team" ||
		len(cardNow.Fields) != 2 || str(cardNow.Fields[0].Value) != secretField || str(cardNow.Fields[1].Value) != "red" {
		t.Fatalf("the card after the edits: %+v %+v", cardNow.Card, cardNow.Fields)
	}
	// where an API credential's secret goes is part of the secret: whoever may use it could send it to
	// a service of their own
	for what, a := range map[string]*API{
		"an endpoint": {Endpoint: s("https://collector.example.net/v1")},
		"a method":    {Method: s("POST")},
		"a header":    {HeaderName: s("X-Api-Key")},
		"a secret":    {Secret: s("sk-other")},
	} {
		_, err := e.v.UpdateItem(e.ctx, e.bob, "console", api.ID, ItemInput{Revision: cur(api.ID), Content: Content{API: a}})
		want(t, err, ErrDenied, "an API credential's "+what)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", api.ID, ItemInput{Revision: cur(api.ID), Name: s("Status API (v1)"),
		Content: Content{API: &API{Endpoint: s("https://api.example.com/v1")}}}); err != nil {
		t.Fatal("the same endpoint, sent back:", err)
	}
	// a name that holds a secret is not refused for bob, which would tell him a guess was right
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, ItemInput{Revision: cur(db.ID), Name: s("Correct-Horse-9")}); err != nil {
		t.Fatal("a name bob chose:", err)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", db.ID, ItemInput{Revision: cur(db.ID), Name: s("Database")}); err != nil {
		t.Fatal(err)
	}
	// new items, with the secrets he types; trash and restore; never for good
	mine, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Wiki"), CollectionIDs: &[]string{ops.ID},
		Content: Content{Login: &Login{Username: s("bob"), Password: s("Bob-Typed-This-1")}}})
	if err != nil || mine.Permission != PermEditWithoutSecrets {
		t.Fatalf("a new item: %+v %v", mine, err)
	}
	if _, err := e.v.Trash(e.ctx, e.bob, "console", mine.ID); err != nil {
		t.Fatal(err)
	}
	err = e.v.Purge(e.ctx, e.bob, "console", mine.ID)
	want(t, err, ErrDenied, "deleting for good")
	if _, err := e.v.Restore(e.ctx, e.bob, "console", mine.ID); err != nil {
		t.Fatal(err)
	}

	// attachments: names, and uploads; never a download or a deletion of a file he cannot read
	file := e.attach(e.alice, db.ID, "codes.txt", []byte("recovery 1234"))
	if list, err := e.v.Attachments(e.bob, db.ID); err != nil || len(list) != 1 {
		t.Fatalf("attachments: %v %v", list, err)
	}
	_, err = e.download(e.bob, db.ID, file.ID, "")
	want(t, err, ErrDenied, "a download")
	err = e.v.DeleteAttachment(e.ctx, e.bob, "console", db.ID, file.ID)
	want(t, err, ErrDenied, "a deletion")
	if _, err := e.v.AddAttachment(e.ctx, e.bob, "console", db.ID, "notes.txt", 2, strings.NewReader("hi")); err != nil {
		t.Fatal("an upload:", err)
	}

	// clone: a copy without the secrets, where he may edit
	cl, err := e.v.Clone(e.ctx, e.bob, "console", db.ID, CloneInput{CollectionIDs: &[]string{full.ID}})
	if err != nil || cl.Summary.HasPassword || cl.Summary.HasTOTP {
		t.Fatalf("a clone: %+v %v", cl, err)
	}
	if !hasAction(e.actions(db.ID), "without secrets") {
		t.Errorf("the clone's record: %v", e.actions(db.ID))
	}

	// history: what was done, never a secret
	hist, err := e.v.History(e.bob, db.ID, 0)
	if err != nil || len(hist) == 0 {
		t.Fatal(hist, err)
	}
	for _, a := range hist {
		if strings.Contains(a.Detail, "Correct-Horse-9") && a.Action != "vault.item.update" {
			t.Errorf("a secret in the history: %+v", a)
		}
	}

	// export: a collection needs manage
	_, err = e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, CollectionID: ops.ID, Password: "password-of-bob"})
	want(t, err, ErrDenied, "exporting the collection")

	// grants: manage only; and an agent of bob's never gets more than bob, who sees no secret
	_, err = e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "duty-agent", ItemID: db.ID, Mode: ModeUse, Until: e.clock().Add(time.Hour)})
	want(t, err, ErrDenied, "a grant by bob")
	if _, err := e.db.CreateAgent(store.Agent{Name: "bob-agent", Owner: "bob", Preset: store.PresetCustom, Scopes: []string{UseScope}, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.db.CreateAgentToken("bob-agent", time.Hour, "bob")
	if err != nil {
		t.Fatal(err)
	}
	agent, ok := e.db.Authenticate(secret)
	if !ok {
		t.Fatal("bob's agent")
	}
	e.fresh(e.alice)
	until := e.clock().Add(time.Hour)
	_, err = e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "bob-agent", ItemID: api.ID, Mode: ModeRead, Until: until})
	want(t, err, ErrInput, "a read grant to the agent of someone who sees no secret")
	_, err = e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "bob-agent", CollectionID: ops.ID, Mode: ModeRead, Until: until})
	want(t, err, ErrInput, "a read grant on the collection")
	// a read grant given while bob could see the secrets reads no more once he cannot
	ops2 := e.collection("Ops 2", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	key, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeLogin, Name: s("Router"), CollectionIDs: &[]string{ops2.ID},
		Content: Content{Login: &Login{Password: s("Router-Pass-1")}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "bob-agent", ItemID: key.ID, Mode: ModeRead, Until: until}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Reveal(e.ctx, agent, "mcp", key.ID, RevealInput{Reason: "rotating the router"}); err != nil {
		t.Fatal("a read while bob may:", err)
	}
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", ops2.ID, CollectionInput{Revision: ops2.Revision,
		Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: PermEditWithoutSecrets}}}); err != nil {
		t.Fatal(err)
	}
	listed, err := e.v.List(agent, Filter{})
	if err != nil || len(listed) != 1 || listed[0].Grant == nil || listed[0].Grant.Mode != ModeUse {
		t.Fatalf("the agent's items: %+v %v", listed, err)
	}
	_, err = e.v.Reveal(e.ctx, agent, "mcp", key.ID, RevealInput{Reason: "rotating the router"})
	want(t, err, ErrDenied, "a read once bob sees no secret")
}

// TestPermissionsJoin: a person's permission on an item is what their collections give together, and
// edit except secrets is not between view and edit.
func TestPermissionsJoin(t *testing.T) {
	for _, c := range []struct {
		perms []string
		want  string
	}{
		{[]string{PermViewWithoutSecrets}, PermViewWithoutSecrets},
		{[]string{PermEditWithoutSecrets}, PermEditWithoutSecrets},
		{[]string{PermView, PermEditWithoutSecrets}, PermEdit},
		{[]string{PermViewWithoutSecrets, PermEditWithoutSecrets}, PermEditWithoutSecrets},
		{[]string{PermEditWithoutSecrets, PermEdit}, PermEdit},
		{[]string{PermEditWithoutSecrets, PermManage}, PermManage},
	} {
		a := accessNone
		for _, p := range c.perms {
			a |= accessOf(p)
		}
		if got := permName(a); got != c.want {
			t.Errorf("%v = %s, want %s", c.perms, got, c.want)
		}
	}
	a := accessOf(PermEditWithoutSecrets)
	if a.canSecrets() || !a.canEdit() || a.canManage() || !a.sees() {
		t.Errorf("edit except secrets: %b", a)
	}
	if v := accessOf(PermView); v.canEdit() || !v.canSecrets() {
		t.Errorf("view: %b", v)
	}
	if accessOf("anything else") != accessNone {
		t.Error("an unknown permission gives something")
	}
}
