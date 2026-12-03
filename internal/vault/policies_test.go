package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

// TestPolicies: the owners' policies hold on the server. Without a personal vault, new items, clones and
// imports go into collections; a removed item type cannot be made, cloned or imported; with Send off no
// Send is made or changed, though one may still be deleted; a vault timeout longer than the policy's is
// refused and an earlier one counts as the policy's; and the default match decides addresses that say
// nothing.
func TestPolicies(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermEdit})
	mine, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeLogin, Name: s("Shop"),
		Content: Content{Login: &Login{Username: s("bob"), Password: s("x7#Kq9!vR2$mPz-long"), URIs: []URI{{URI: "https://www.shop.example.com"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	ct, iv := sendBlob(t)
	snd, err := e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Ciphertext: s(ct), IV: s(iv)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s("4h")}); err != nil {
		t.Fatal(err)
	}

	e.v.SetPolicies(Policies{NoPersonalVault: true, NoSend: true, MaxLockTimeout: "1h", RemovedTypes: []string{TypeCard}, DefaultMatch: "host"})
	isPolicy := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrPolicy) {
			t.Errorf("%s: %v, want a policy refusal", what, err)
		}
	}
	_, err = e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Mine"), Content: Content{Notes: s("x")}})
	isPolicy("a new item in the personal vault", err)
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Ours"), CollectionIDs: &[]string{c.ID}, Content: Content{Notes: s("x")}}); err != nil {
		t.Errorf("a new item in a collection: %v", err)
	}
	_, err = e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeCard, Name: s("Card"), CollectionIDs: &[]string{c.ID}, Content: Content{Card: &Card{Number: s("4111111111111111")}}})
	isPolicy("a removed item type", err)
	_, err = e.v.Clone(e.ctx, e.bob, "console", mine.ID, CloneInput{})
	isPolicy("a clone into the personal vault", err)
	if _, err := e.v.Clone(e.ctx, e.bob, "console", mine.ID, CloneInput{CollectionIDs: &[]string{c.ID}}); err != nil {
		t.Errorf("a clone into a collection: %v", err)
	}
	bw := `{"encrypted":false,"items":[{"type":1,"name":"Imported","login":{"username":"u","password":"p"}}]}`
	_, err = e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: bw}, false)
	isPolicy("an import into the personal vault", err)
	card := `{"encrypted":false,"items":[{"type":3,"name":"Card","card":{"number":"4111111111111111"}}]}`
	_, err = e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenJSON, Content: card, CollectionID: c.ID}, false)
	isPolicy("an import of a removed type", err)
	if _, err := e.v.Get(e.bob, mine.ID); err != nil {
		t.Errorf("an item already in the personal vault stays: %v", err)
	}

	_, err = e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Ciphertext: s(ct), IV: s(iv)})
	isPolicy("a new Send", err)
	_, err = e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Name: s("renamed"), Revision: snd.Revision})
	isPolicy("a changed Send", err)
	if err := e.v.DeleteSend(e.ctx, e.bob, "console", snd.ID); err != nil {
		t.Errorf("deleting a Send: %v", err)
	}

	_, err = e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s("4h")})
	isPolicy("a vault timeout beyond the policy's", err)
	_, err = e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s(LockOnRestart)})
	isPolicy("on restart, which has no limit", err)
	if tm, err := e.v.timeoutOf(e.bob); err != nil || tm != "1h" {
		t.Errorf("an earlier 4h counts as the policy's 1h: %s %v", tm, err)
	}
	if _, err := e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s("30m")}); err != nil {
		t.Errorf("a shorter timeout: %v", err)
	}

	list := func() int {
		t.Helper()
		l, err := e.v.List(e.bob, Filter{URI: "https://shop.example.com/sign-in"})
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	if n := list(); n != 0 {
		t.Errorf("by host, www.shop.example.com is not shop.example.com: %d", n)
	}
	e.v.SetPolicies(Policies{})
	if n := list(); n != 2 { // the login and its clone in Ops
		t.Errorf("by the base domain again: %d", n)
	}
}

func TestPoliciesCheck(t *testing.T) {
	for _, bad := range []Policies{
		{MaxLockTimeout: LockOnRestart}, {MaxLockTimeout: "2h"}, {RemovedTypes: []string{"car"}}, {RemovedTypes: Types},
		{DefaultMatch: "regex"}, {Generator: &GeneratorPolicy{MinLength: 129}}, {Generator: &GeneratorPolicy{MinDigits: 10}},
	} {
		if bad.Check() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
	if err := (Policies{MaxLockTimeout: "15m", RemovedTypes: []string{TypeCard}, DefaultMatch: "never", NoSend: true,
		Generator: &GeneratorPolicy{MinLength: 20, Digits: true, MinDigits: 2}}).Check(); err != nil {
		t.Errorf("a good one: %v", err)
	}
}

// sendBlob is a text Send's ciphertext and IV, base64url, as a browser makes them.
func sendBlob(t *testing.T) (ct, iv string) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	sealed := gcm.Seal(nil, nonce, []byte(`{"text":"x"}`), nil)
	return base64.RawURLEncoding.EncodeToString(sealed), base64.RawURLEncoding.EncodeToString(nonce)
}

// The generator policy raises what is asked for: length, kinds of character and the least digits and
// symbols; a passphrase is as asked.
func TestGeneratorPolicy(t *testing.T) {
	no := false
	p := Policies{Generator: &GeneratorPolicy{MinLength: 24, Symbols: true, MinDigits: 3}}
	in := p.ApplyGenerator(GeneratorInput{Length: 12, Symbols: &no, Digits: &no})
	if in.Length != 24 || !on(in.Symbols) || !on(in.Digits) || in.MinDigits != 3 {
		t.Fatalf("raised: %+v", in)
	}
	g, err := Generate(in)
	if err != nil || len(g.Value) != 24 || !strings.ContainsAny(g.Value, symbolSet) {
		t.Fatalf("generated: %+v %v", g, err)
	}
	if n := strings.Count(strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return 'd'
		}
		return -1
	}, g.Value), "d"); n < 3 {
		t.Errorf("%d digits", n)
	}
	if pp := p.ApplyGenerator(GeneratorInput{Type: "passphrase", Words: 4}); pp.Length != 0 || pp.Words != 4 {
		t.Errorf("a passphrase: %+v", pp)
	}
}

// TestVaultAdmins: a person named a vault admin, or in a group so named, manages every collection and
// creates collections without being one of Beacon's owners; dropped from the list, they manage only
// what their collections give them. Agents never become admins by their owner's place on the list.
func TestVaultAdmins(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "alice", Permission: PermManage})
	if e.v.Manages(e.bob) {
		t.Fatal("bob manages the vault before being named")
	}
	_, err := e.v.CreateCollection(e.ctx, e.bob, "console", CollectionInput{Name: s("Bob's")})
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("bob creates a collection: %v", err)
	}
	e.v.SetAdmins([]string{"bob"})
	if !e.v.Manages(e.bob) {
		t.Fatal("bob does not manage the vault once named")
	}
	if _, err := e.v.CreateCollection(e.ctx, e.bob, "console", CollectionInput{Name: s("Bob's")}); err != nil {
		t.Fatalf("an admin creates a collection: %v", err)
	}
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("In Ops"), CollectionIDs: &[]string{c.ID}, Content: Content{Notes: s("x")}}); err != nil {
		t.Fatalf("an admin edits a collection they are not in: %v", err)
	}
	e.v.SetAdmins(nil)
	if _, err := e.v.CreateItem(e.ctx, e.bob, "console", ItemInput{Type: TypeNote, Name: s("Again"), CollectionIDs: &[]string{c.ID}, Content: Content{Notes: s("x")}}); err == nil {
		t.Fatal("bob still edits Ops once dropped")
	}
	if e.v.Manages(e.agent) {
		t.Error("an agent manages the vault")
	}
	for _, bad := range [][]string{{"Bob"}, {"group:"}, {"bob smith"}} {
		if CheckAdmins(bad) == nil {
			t.Errorf("%v passed", bad)
		}
	}
	if CheckAdmins([]string{"bob", "group:ops"}) != nil {
		t.Error("a good list refused")
	}
}
