package vault

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

func TestCloneOwnItem(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Mail")
	f, err := e.v.CreateFolder(e.ctx, e.bob, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &f.ID}); err != nil {
		t.Fatal(err)
	}
	cur, _ := e.v.Get(e.bob, it.ID)
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{Revision: cur.Revision, Content: Content{Login: &Login{Password: s("Second-Horse-10")},
		Fields: []Field{{Name: "pin", Type: FieldHidden, Value: s("4321")}}}}); err != nil {
		t.Fatal(err)
	}
	e.attach(e.bob, it.ID, "codes.txt", []byte("recovery"))

	cl, err := e.v.Clone(e.ctx, e.bob, "console", it.ID, CloneInput{})
	if err != nil {
		t.Fatal(err)
	}
	if cl.ID == it.ID || cl.Name != "Mail - Clone" || cl.Owner != "bob" || cl.FolderID != f.ID || len(cl.Attachments) != 0 || cl.Revision != 1 {
		t.Fatalf("the clone: %+v", cl)
	}
	r, err := e.v.Reveal(e.ctx, e.bob, "console", cl.ID, RevealInput{})
	if err != nil {
		t.Fatal(err)
	}
	if str(r.Login.Password) != "Second-Horse-10" || str(r.Login.TOTP) != "JBSWY3DPEHPK3PXP" || str(r.Login.Username) != "app" || str(r.Notes) != "primary database" ||
		len(r.Fields) != 1 || str(r.Fields[0].Value) != "4321" || len(r.PasswordHistory) != 0 || len(r.Login.URIs) != 1 {
		t.Fatalf("the clone's content: %+v %+v", r.Content, r.Login)
	}
	// The original is unchanged, keeps its history and its file; both say what happened.
	orig, _ := e.v.Get(e.bob, it.ID)
	if orig.PasswordHistoryCount != 1 || len(orig.Attachments) != 1 {
		t.Fatalf("the original: %+v", orig)
	}
	if a := e.actions(it.ID); !hasAction(a, "bob vault.item.clone Mail - Clone ("+cl.ID+")") {
		t.Errorf("the original's record: %v", a)
	}
	if a := e.actions(cl.ID); !hasAction(a, "bob vault.item.create Mail - Clone (a clone of Mail)") {
		t.Errorf("the clone's record: %v", a)
	}

	// A name and a folder of one's choosing; a name too long for " - Clone" is cut.
	cl2, err := e.v.Clone(e.ctx, e.bob, "console", it.ID, CloneInput{Name: s("  Mail, second  "), FolderID: s("")})
	if err != nil || cl2.Name != "Mail, second" || cl2.FolderID != "" {
		t.Fatalf("named: %+v %v", cl2, err)
	}
	_, err = e.v.Clone(e.ctx, e.bob, "console", it.ID, CloneInput{Name: s(" ")})
	want(t, err, ErrInput, "an empty name")
	_, err = e.v.Clone(e.ctx, e.bob, "console", it.ID, CloneInput{FolderID: s("0123456789abcdef0123456789abcdef")})
	want(t, err, ErrNotFound, "someone else's or no folder")
	if got := cloneName(strings.Repeat("é", 200)); len([]rune(got)) != 200 || !strings.HasSuffix(got, " - Clone") {
		t.Errorf("a long name: %d runes", len([]rune(got)))
	}

	// Nobody else reaches a personal item to clone it; an agent and the trash never.
	for _, p := range []store.Principal{e.alice, e.carol} {
		_, err := e.v.Clone(e.ctx, p, "console", it.ID, CloneInput{})
		want(t, err, ErrNotFound, "clone by "+p.Name())
	}
	_, err = e.v.Clone(e.ctx, e.agent, "api", it.ID, CloneInput{})
	want(t, err, ErrDenied, "an agent's clone")
	if _, err := e.v.Trash(e.ctx, e.bob, "console", cl2.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Clone(e.ctx, e.bob, "console", cl2.ID, CloneInput{})
	want(t, err, ErrInput, "a clone of a trashed item")
}

func TestCloneAsksWhatARevealAsks(t *testing.T) {
	e := newEnv(t)
	bank, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Bank"), Reprompt: b(true),
		Content: Content{Login: &Login{Username: s("bob"), Password: s("bank-pass-123")}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Clone(e.ctx, e.bob, "console", bank.ID, CloneInput{})
	want(t, err, ErrPassword, "a reprompt item without the password")
	_, err = e.v.Clone(e.ctx, e.bob, "console", bank.ID, CloneInput{Password: "wrong"})
	want(t, err, ErrPassword, "a reprompt item with a wrong password")
	cl, err := e.v.Clone(e.ctx, e.bob, "console", bank.ID, CloneInput{Password: "password-of-bob"})
	if err != nil || !cl.Reprompt {
		t.Fatalf("a reprompt clone: %+v %v", cl, err)
	}

	mail := e.login(e.bob, "Mail")
	note, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Plan"), Content: Content{Notes: s("no secret here")}})
	if err != nil {
		t.Fatal(err)
	}
	e.advance(RecentWindow + time.Minute)
	_, err = e.v.Clone(e.ctx, e.bob, "console", mail.ID, CloneInput{})
	want(t, err, ErrLocked, "secrets long after the sign-in")
	// what holds no secret needs no recent sign-in
	if cl, err := e.v.Clone(e.ctx, e.bob, "console", note.ID, CloneInput{}); err != nil || cl.Type != TypeNote {
		t.Fatalf("a note: %+v %v", cl, err)
	}
	e.fresh(e.bob)
	if _, err := e.v.Clone(e.ctx, e.bob, "console", mail.ID, CloneInput{}); err != nil {
		t.Fatal(err)
	}
}

func TestCloneSharedItems(t *testing.T) {
	e := newEnv(t)
	hidden := e.collection("Hidden", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	viewed := e.collection("Viewed", Member{Kind: MemberPerson, Name: "bob", Permission: PermView})
	edited := e.collection("Edited", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	a := e.login(e.alice, "Database", hidden.ID)
	api, err := e.v.CreateItem(e.ctx, e.alice, "console", ItemInput{Type: TypeAPI, Name: s("Status API"), CollectionIDs: &[]string{viewed.ID},
		Content: Content{API: &API{Endpoint: s("https://api.example.com/v1"), Secret: s("sk-live-0123456789")}}})
	if err != nil {
		t.Fatal(err)
	}

	// view without secrets: a copy without them, and no sign-in asked for
	e.advance(RecentWindow + time.Minute)
	cl, err := e.v.Clone(e.ctx, e.bob, "console", a.ID, CloneInput{})
	if err != nil || cl.Owner != "bob" || cl.Summary.HasPassword || cl.Summary.HasTOTP || cl.Summary.Username != "app" {
		t.Fatalf("a clone without secrets: %+v %v", cl, err)
	}
	e.fresh(e.bob)
	r, err := e.v.Reveal(e.ctx, e.bob, "console", cl.ID, RevealInput{})
	if err != nil || r.Login.Password != nil || r.Login.TOTP != nil || str(r.Notes) != "primary database" || !r.PasswordChangedAt.IsZero() {
		t.Fatalf("its content: %+v %v", r.Login, err)
	}
	if acts := e.actions(a.ID); !hasAction(acts, "without secrets") {
		t.Errorf("the record says the secrets stayed: %v", acts)
	}

	// view: with its secrets, into the person's own vault or a collection they edit, never one they only view
	cl, err = e.v.Clone(e.ctx, e.bob, "console", api.ID, CloneInput{})
	if err != nil || cl.Owner != "bob" || !cl.Summary.HasPassword {
		t.Fatalf("a clone with secrets: %+v %v", cl, err)
	}
	if r, _ := e.v.Reveal(e.ctx, e.bob, "console", cl.ID, RevealInput{}); r.API == nil || str(r.API.Secret) != "sk-live-0123456789" {
		t.Fatalf("its secret: %+v", r.API)
	}
	_, err = e.v.Clone(e.ctx, e.bob, "console", api.ID, CloneInput{CollectionIDs: &[]string{viewed.ID}})
	want(t, err, ErrDenied, "into a collection bob only views")
	_, err = e.v.Clone(e.ctx, e.bob, "console", api.ID, CloneInput{CollectionIDs: &[]string{"0123456789abcdef0123456789abcdef"}})
	want(t, err, ErrNotFound, "into no collection")
	cl, err = e.v.Clone(e.ctx, e.bob, "console", api.ID, CloneInput{CollectionIDs: &[]string{edited.ID}})
	if err != nil || cl.Owner != "" || len(cl.CollectionIDs) != 1 || cl.CollectionIDs[0] != edited.ID || cl.Permission != PermEdit {
		t.Fatalf("into a collection bob edits: %+v %v", cl, err)
	}

	// carol sees none of them; an agent with a grant still may not clone
	_, err = e.v.Clone(e.ctx, e.carol, "console", api.ID, CloneInput{})
	want(t, err, ErrNotFound, "carol")
	e.fresh(e.alice)
	if _, err := e.v.CreateGrant(e.ctx, e.alice, "console", GrantInput{Agent: "duty-agent", ItemID: api.ID, Mode: ModeRead, Until: e.clock().Add(day)}); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Clone(e.ctx, e.agent, "api", api.ID, CloneInput{})
	want(t, err, ErrDenied, "an agent with a read grant")
}

func TestCloneNotThroughEmergencyAccess(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Mail")
	r := e.contact(EmergencyView, 1)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.ApproveEmergencyAccess(e.ctx, e.bob, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Reveal(e.ctx, e.carol, "console", it.ID, RevealInput{}); err != nil {
		t.Fatalf("carol reads bob's item: %v", err)
	}
	_, err := e.v.Clone(e.ctx, e.carol, "console", it.ID, CloneInput{})
	want(t, err, ErrDenied, "a clone through emergency access")
}
