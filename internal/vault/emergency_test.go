package vault

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

const day = 24 * time.Hour

// recordingBot keeps what the vault echoes to the chat.
type recordingBot struct {
	mu   sync.Mutex
	sent []string
}

func (b *recordingBot) Send(_ context.Context, text string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent = append(b.sent, text)
	return nil
}

func (b *recordingBot) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.sent)
}

// contact makes carol bob's emergency contact at level, waiting days, accepted.
func (e *env) contact(level string, days int) EmergencyAccess {
	e.t.Helper()
	r, err := e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "carol", Level: level, WaitDays: days})
	if err != nil {
		e.t.Fatal(err)
	}
	if r, err = e.v.AcceptEmergencyInvitation(e.ctx, e.carol, "console", r.ID); err != nil {
		e.t.Fatal(err)
	}
	return r
}

// fresh signs p's password in again, as the console does after a long wait.
// fresh enters p's password again, which counts as a recent sign-in, and unlocks the vault in p's
// console session as the API's unlock does: the env's own principal of that person gets the browser's
// new unlock cookie, which the returned principal holds too.
func (e *env) fresh(p store.Principal) store.Principal {
	e.t.Helper()
	if _, err := e.v.Verify(p, "password-of-"+p.User); err != nil {
		e.t.Fatal(err)
	}
	key, _, err := e.v.Unlock(p)
	if err != nil {
		e.t.Fatal(err)
	}
	p = p.WithVaultKey(key)
	for _, own := range []*store.Principal{&e.alice, &e.bob, &e.carol} {
		if own.User == p.User && own.SessionProof() == p.SessionProof() {
			*own = p
		}
	}
	return p
}

func (e *env) emergencyOf(p store.Principal, id string) EmergencyAccess {
	e.t.Helper()
	l, err := e.v.EmergencyAccessList(p)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, x := range append(append(l.Trusted, l.Designated...), l.All...) {
		if x.ID == id {
			return x
		}
	}
	e.t.Fatalf("%s does not see %s", p.Name(), id)
	return EmergencyAccess{}
}

func TestEmergencyAccessLifecycle(t *testing.T) {
	e := newEnv(t)
	secret := e.login(e.bob, "Bob's bank")
	inv, err := e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "carol", WaitDays: 2})
	if err != nil || inv.Status != EmergencyInvited || inv.Level != EmergencyView || !inv.Valid {
		t.Fatal(inv, err)
	}
	// Before accepting, before asking, while waiting: nothing.
	_, err = e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", inv.ID)
	want(t, err, ErrEmergency, "asking before accepting")
	_, err = e.v.AcceptEmergencyInvitation(e.ctx, e.bob, "console", inv.ID)
	want(t, err, ErrNotFound, "the grantor accepting for the contact")
	_, err = e.v.AcceptEmergencyInvitation(e.ctx, e.alice, "console", inv.ID)
	want(t, err, ErrNotFound, "someone else accepting")
	if _, err := e.v.AcceptEmergencyInvitation(e.ctx, e.carol, "console", inv.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.EmergencyItems(e.ctx, e.carol, "console", inv.ID)
	want(t, err, ErrEmergency, "items before asking")
	r, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", inv.ID)
	if err != nil || r.Status != EmergencyRequested || !r.GrantsAt.Equal(e.clock().Add(2*day)) {
		t.Fatal(r, err)
	}
	if got := e.emergencyOf(e.bob, inv.ID); got.Status != EmergencyRequested || got.GrantsAt.IsZero() {
		t.Fatalf("the grantor sees the request: %+v", got)
	}
	_, err = e.v.Get(e.carol, secret.ID)
	want(t, err, ErrNotFound, "an item while the wait runs")
	_, err = e.v.ApproveEmergencyAccess(e.ctx, e.carol, "console", inv.ID)
	want(t, err, ErrDenied, "the contact approving")

	// The grantor rejects; the contact asks again, and the wait runs out.
	if r, err = e.v.RejectEmergencyAccess(e.ctx, e.bob, "console", inv.ID); err != nil || r.Status != EmergencyAccepted {
		t.Fatal(r, err)
	}
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", inv.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(2*day - time.Second)
	_, err = e.v.Get(e.carol, secret.ID)
	want(t, err, ErrNotFound, "a second before the wait ends")
	e.advance(time.Second)
	got := e.emergencyOf(e.carol, inv.ID)
	if got.Status != EmergencyApproved || !got.Automatic || got.ApprovedBy != "" {
		t.Fatalf("granted by the wait: %+v", got)
	}
	it, err := e.v.Get(e.carol, secret.ID)
	if err != nil || it.Permission != PermView || it.Owner != "bob" {
		t.Fatal(it, err)
	}
	items, err := e.v.EmergencyItems(e.ctx, e.carol, "console", inv.ID)
	if err != nil || len(items) != 1 || items[0].ID != secret.ID {
		t.Fatal(items, err)
	}
	if !hasAction(e.actions(inv.ID), "beacon vault.emergency.auto_approve carol to bob's vault") || !hasAction(e.actions(inv.ID), "carol vault.emergency.view") {
		t.Fatalf("audit: %v", e.actions(inv.ID))
	}
	// Reading needs the contact's own vault unlocked; it is recorded as emergency access.
	_, err = e.v.Reveal(e.ctx, e.carol, "console", secret.ID, RevealInput{})
	want(t, err, ErrLocked, "reveal with the vault locked")
	e.fresh(e.carol)
	rv, err := e.v.Reveal(e.ctx, e.carol, "console", secret.ID, RevealInput{Field: "password"})
	if err != nil || str(rv.Login.Password) != "Correct-Horse-9" {
		t.Fatal(rv, err)
	}
	if !hasAction(e.actions(secret.ID), "carol vault.item.reveal password (emergency access to bob's vault)") {
		t.Fatalf("audit: %v", e.actions(secret.ID))
	}
	if _, err := e.v.ItemTOTP(e.ctx, e.carol, "console", secret.ID, ""); err != nil {
		t.Fatal(err)
	}
	// ... and only reading.
	_, err = e.v.UpdateItem(e.ctx, e.carol, "console", secret.ID, ItemInput{Name: s("mine"), Revision: it.Revision})
	want(t, err, ErrDenied, "the contact editing")
	_, err = e.v.UpdateItem(e.ctx, e.carol, "console", secret.ID, ItemInput{Favourite: b(true)})
	want(t, err, ErrDenied, "the contact marking a favourite")
	_, err = e.v.Trash(e.ctx, e.carol, "console", secret.ID)
	want(t, err, ErrDenied, "the contact trashing")
	_, err = e.v.AddAttachment(e.ctx, e.carol, "console", secret.ID, "x.txt", 1, nil)
	want(t, err, ErrDenied, "the contact attaching")
	_, err = e.v.TakeOver(e.ctx, e.carol, "console", inv.ID, TakeoverInput{Password: "password-of-carol"})
	want(t, err, ErrDenied, "a takeover with view access")
	// The borrowed items stay out of the contact's own vault, folders and reports.
	if list, _ := e.v.List(e.carol, Filter{}); len(list) != 0 {
		t.Fatalf("the contact's own list: %v", list)
	}
	if rep, _ := e.v.Reports(e.ctx, e.carol, "console", ReportInput{}); len(rep.Old)+len(rep.Weak)+len(rep.Unsecured) != 0 {
		t.Fatalf("the contact's reports: %+v", rep)
	}
	// Owners see the relationship but get nothing from it; agents never do.
	if a := e.emergencyOf(e.alice, inv.ID); a.Grantee != "carol" {
		t.Fatal(a)
	}
	_, err = e.v.Get(e.alice, secret.ID)
	want(t, err, ErrNotFound, "an owner")
	_, err = e.v.RejectEmergencyAccess(e.ctx, e.alice, "console", inv.ID)
	want(t, err, ErrNotFound, "an owner rejecting")
	_, err = e.v.Get(e.agent, secret.ID)
	want(t, err, ErrNotFound, "an agent")

	// The grantor revokes at any time; asked again and approved, access is at once.
	if r, err = e.v.RejectEmergencyAccess(e.ctx, e.bob, "console", inv.ID); err != nil || r.Status != EmergencyAccepted {
		t.Fatal(r, err)
	}
	_, err = e.v.Get(e.carol, secret.ID)
	want(t, err, ErrNotFound, "after the revocation")
	if !hasAction(e.actions(inv.ID), "bob vault.emergency.revoke carol") {
		t.Fatalf("audit: %v", e.actions(inv.ID))
	}
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", inv.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.ApproveEmergencyAccess(e.ctx, e.bob, "console", inv.ID)
	want(t, err, ErrReauth, "approving without a recent sign-in")
	e.fresh(e.bob)
	if r, err = e.v.ApproveEmergencyAccess(e.ctx, e.bob, "console", inv.ID); err != nil || r.Status != EmergencyApproved || r.ApprovedBy != "bob" || r.Automatic {
		t.Fatal(r, err)
	}
	if _, err := e.v.Get(e.carol, secret.ID); err != nil {
		t.Fatal(err)
	}
	// A level cannot change while access is asked for or granted; removing ends it.
	_, err = e.v.UpdateEmergencyContact(e.ctx, e.bob, "console", inv.ID, EmergencyInput{Level: EmergencyTakeover, Revision: r.Revision})
	want(t, err, ErrEmergency, "a new level while granted")
	if err := e.v.RemoveEmergencyContact(e.ctx, e.carol, "console", inv.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.Get(e.carol, secret.ID)
	want(t, err, ErrNotFound, "after the contact removed it")
	if l, _ := e.v.EmergencyAccessList(e.bob); len(l.Trusted) != 0 {
		t.Fatal(l)
	}
}

func TestEmergencyAccessInvitations(t *testing.T) {
	e := newEnv(t)
	for _, in := range []EmergencyInput{
		{Grantee: "bob"}, {Grantee: "nobody"}, {Grantee: "carol", WaitDays: 91}, {Grantee: "carol", WaitDays: -1}, {Grantee: "carol", Level: "owner"},
	} {
		_, err := e.v.InviteEmergencyContact(e.ctx, e.bob, "console", in)
		want(t, err, ErrInput, "invite "+in.Grantee+" "+in.Level)
	}
	r, err := e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "carol", Level: EmergencyTakeover})
	if err != nil || r.WaitDays != 7 {
		t.Fatal(r, err)
	}
	_, err = e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "carol"})
	want(t, err, ErrInput, "the same contact twice")
	_, err = e.v.InviteEmergencyContact(e.ctx, e.agent, "console", EmergencyInput{Grantee: "carol"})
	want(t, err, ErrDenied, "an agent")
	r, err = e.v.UpdateEmergencyContact(e.ctx, e.bob, "console", r.ID, EmergencyInput{WaitDays: 30, Revision: r.Revision})
	if err != nil || r.WaitDays != 30 || r.Level != EmergencyTakeover {
		t.Fatal(r, err)
	}
	_, err = e.v.UpdateEmergencyContact(e.ctx, e.carol, "console", r.ID, EmergencyInput{WaitDays: 1, Revision: r.Revision})
	want(t, err, ErrDenied, "the contact shortening the wait")
	_, err = e.v.UpdateEmergencyContact(e.ctx, e.bob, "console", r.ID, EmergencyInput{WaitDays: 1, Revision: 1})
	want(t, err, ErrConflict, "a stale revision")
	if l, _ := e.v.EmergencyAccessList(e.carol); len(l.Designated) != 1 || l.All != nil {
		t.Fatalf("the contact sees the invitation, and not everyone's: %+v", l)
	}
	e.advance(RecentWindow + time.Minute)
	_, err = e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "alice"})
	want(t, err, ErrReauth, "naming a contact long after sign-in")
	_, err = e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID)
	want(t, err, ErrReauth, "asking long after sign-in")
}

func TestEmergencyTakeover(t *testing.T) {
	e := newEnv(t)
	if _, err := e.db.CreateAgent(store.Agent{Name: "bob-agent", Owner: "bob", Preset: store.PresetCustom,
		Scopes: []string{"status:read", UseScope}, CreatedBy: "bob"}); err != nil {
		t.Fatal(err)
	}
	mail := e.login(e.bob, "Bob's mail")
	file := e.attach(e.bob, mail.ID, "recovery-codes.txt", []byte("1234 5678"))
	old := e.login(e.bob, "Bob's old")
	if _, err := e.v.Trash(e.ctx, e.bob, "console", old.ID); err != nil {
		t.Fatal(err)
	}
	g, err := e.v.CreateGrant(e.ctx, e.bob, "console", GrantInput{Agent: "bob-agent", ItemID: mail.ID, Mode: ModeRead, Until: e.clock().Add(day)})
	if err != nil {
		t.Fatal(err)
	}
	ops := e.collection("Ops", Member{Kind: MemberPerson, Name: "carol", Permission: PermView})
	r := e.contact(EmergencyTakeover, 1)
	_, err = e.v.TakeOver(e.ctx, e.carol, "console", r.ID, TakeoverInput{Password: "password-of-carol"})
	want(t, err, ErrEmergency, "a takeover before access is granted")
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(day)
	_, err = e.v.TakeOver(e.ctx, e.carol, "console", r.ID, TakeoverInput{Password: "wrong"})
	want(t, err, ErrPassword, "a takeover with a wrong password")
	_, err = e.v.TakeOver(e.ctx, e.carol, "console", r.ID, TakeoverInput{CollectionID: ops.ID, Password: "password-of-carol"})
	want(t, err, ErrDenied, "a takeover into a collection the contact only views")
	out, err := e.v.TakeOver(e.ctx, e.carol, "console", r.ID, TakeoverInput{Password: "password-of-carol"})
	if err != nil || out.Items != 2 {
		t.Fatal(out, err)
	}
	// The items are carol's now, with their files and history; bob and his agent lose them.
	got, err := e.v.Get(e.carol, mail.ID)
	if err != nil || got.Owner != "carol" || got.Permission != PermManage || len(got.Attachments) != 1 {
		t.Fatal(got, err)
	}
	e.fresh(e.carol)
	if data, err := e.download(e.carol, mail.ID, file.ID, "password-of-carol"); err != nil || string(data) != "1234 5678" {
		t.Fatal(string(data), err)
	}
	if list, _ := e.v.List(e.carol, Filter{Trash: true}); len(list) != 1 || list[0].ID != old.ID {
		t.Fatalf("the trashed item stays in the trash: %v", list)
	}
	_, err = e.v.Get(e.bob, mail.ID)
	want(t, err, ErrNotFound, "the grantor after the takeover")
	if gs, _ := e.v.Grants(e.bob, GrantFilter{}); len(gs) != 0 {
		t.Fatalf("the grantor's agent keeps %v (was %s)", gs, g.ID)
	}
	acts := e.actions(r.ID)
	if !hasAction(acts, "carol vault.emergency.takeover 2 items of bob's vault to their own vault; 1 agents' grants on them ended") {
		t.Fatalf("audit: %v", acts)
	}
	if !hasAction(e.actions(mail.ID), "carol vault.item.takeover from bob's vault to their own vault") {
		t.Fatalf("audit: %v", e.actions(mail.ID))
	}
	if x := e.emergencyOf(e.bob, r.ID); x.TakenOverItems != 2 || x.TakenOverAt.IsZero() {
		t.Fatal(x)
	}

	// Into a collection the contact edits: the items are shared there.
	more := e.login(e.bob, "Bob's new")
	cur, _ := e.v.Collection(e.alice, ops.ID)
	if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", ops.ID, CollectionInput{Revision: cur.Revision,
		Members: &[]Member{{Kind: MemberPerson, Name: "carol", Permission: PermEdit}}}); err != nil {
		t.Fatal(err)
	}
	if out, err := e.v.TakeOver(e.ctx, e.carol, "console", r.ID, TakeoverInput{CollectionID: ops.ID, Password: "password-of-carol"}); err != nil || out.Items != 1 {
		t.Fatal(out, err)
	}
	if got, err := e.v.Get(e.alice, more.ID); err != nil || got.Owner != "" || len(got.CollectionIDs) != 1 || got.CollectionIDs[0] != ops.ID {
		t.Fatal(got, err)
	}
}

func TestEmergencyAccessBindsAccounts(t *testing.T) {
	e := newEnv(t)
	secret := e.login(e.bob, "Bob's")
	r := e.contact(EmergencyView, 1)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(day)
	if _, err := e.v.Get(e.carol, secret.ID); err != nil {
		t.Fatal(err)
	}
	// carol's account is removed and a new one made under the same name: the new carol gets nothing.
	if _, _, err := e.db.DeleteAccount("carol", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	e.advance(time.Minute)
	carol2 := person(t, e.db, "carol", "viewer")
	_, err := e.v.Get(carol2, secret.ID)
	want(t, err, ErrNotFound, "a new account of the same name")
	_, err = e.v.EmergencyItems(e.ctx, carol2, "console", r.ID)
	want(t, err, ErrNotFound, "the new account's items")
	if l, _ := e.v.EmergencyAccessList(carol2); len(l.Designated) != 0 {
		t.Fatalf("the new account sees the old relationship: %+v", l)
	}
	if x := e.emergencyOf(e.bob, r.ID); x.Valid {
		t.Fatalf("the grantor sees it as no longer valid: %+v", x)
	}
	// The grantor names the new carol; with the grantor's account gone, she still reaches what is
	// left of the grantor's vault.
	e.fresh(e.bob)
	r2, err := e.v.InviteEmergencyContact(e.ctx, e.bob, "console", EmergencyInput{Grantee: "carol", WaitDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.AcceptEmergencyInvitation(e.ctx, carol2, "console", r2.ID); err != nil {
		t.Fatal(err)
	}
	e.fresh(carol2)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, carol2, "console", r2.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.db.DeleteAccount("bob", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
		t.Fatal(err)
	}
	e.advance(day)
	if items, err := e.v.EmergencyItems(e.ctx, carol2, "console", r2.ID); err != nil || len(items) != 1 || items[0].ID != secret.ID {
		t.Fatal(items, err)
	}
	if res, err := e.v.Sweep(e.ctx); err != nil {
		t.Fatal(res, err)
	}
}

func TestEmergencySweepTellsTheGrantor(t *testing.T) {
	e := newEnv(t)
	bot := &recordingBot{}
	e.v.UpdateSettings(nil, false, "en", bot)
	r := e.contact(EmergencyView, 3)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(3 * day)
	if _, err := e.v.Sweep(e.ctx); err != nil {
		t.Fatal(err)
	}
	if !hasAction(e.actions(r.ID), "beacon vault.emergency.auto_approve") {
		t.Fatalf("the sweep records the grant: %v", e.actions(r.ID))
	}
	if !hasAction(bot.lines(), "carol asked for emergency access to the vault of bob") ||
		!hasAction(bot.lines(), "carol's emergency access to the vault of bob is granted: the wait of 3 days ran out") {
		t.Fatalf("chat: %v", bot.lines())
	}
	if x := e.emergencyOf(e.bob, r.ID); x.Status != EmergencyApproved || !x.Automatic {
		t.Fatal(x)
	}
}

// TestEmergencyEventsForEmail: the steps the people of an emergency access hear of by email are told
// once each, after they are committed: the request, the approval, and the wait running out.
func TestEmergencyEventsForEmail(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var got []EmergencyEvent
	e.v.d.OnEmergency = func(_ context.Context, ev EmergencyEvent) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, ev)
	}
	r := e.contact(EmergencyTakeover, 3)
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.fresh(e.bob)
	if _, err := e.v.ApproveEmergencyAccess(e.ctx, e.bob, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.RejectEmergencyAccess(e.ctx, e.bob, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.RequestEmergencyAccess(e.ctx, e.carol, "console", r.ID); err != nil {
		t.Fatal(err)
	}
	e.advance(3 * day)
	for range 2 { // the wait runs out once, however often the vault looks
		if _, err := e.v.Sweep(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	var kinds []string
	for _, ev := range got {
		if ev.Grantor != "bob" || ev.Grantee != "carol" || ev.Level != EmergencyTakeover || ev.WaitDays != 3 {
			t.Errorf("an event: %+v", ev)
		}
		kinds = append(kinds, ev.Kind)
	}
	if !slices.Equal(kinds, []string{EmergencyAsked, EmergencyAllowed, EmergencyAsked, EmergencyLapsed}) {
		t.Fatalf("events: %v", kinds)
	}
	if !got[2].GrantsAt.Equal(got[2].At.Add(3 * day)) {
		t.Errorf("a request says when it is granted by itself: %+v", got[2])
	}
}
