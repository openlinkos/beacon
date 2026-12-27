package api

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// TestRemovedPersonsVault: a person's page says how many items their vault holds, for the question before
// they are removed; a person made later under the name has none of them, nor reads the other's sign-ins.
func TestRemovedPersonsVault(t *testing.T) {
	t.Parallel()
	d := newDeviceEnv(t)
	owner := d.e.Token(t, "owner-script", store.PeopleScopes...)
	ctx := context.Background()
	signedIn := func() store.Principal {
		t.Helper()
		a, _ := d.e.Store.Account("bob")
		session, _, err := d.e.Store.CreateAccountSession(a, time.Hour, store.SessionInfo{})
		if err != nil {
			t.Fatal(err)
		}
		p, _ := d.e.Store.AccountPrincipal("bob")
		return p.InConsoleSession(session)
	}
	bob, name := signedIn(), "Bank"
	for range 2 {
		if _, err := d.v.CreateItem(ctx, bob, "console", vault.ItemInput{Type: vault.TypeNote, Name: &name}); err != nil {
			t.Fatal(err)
		}
	}
	if code, out := d.c.do("GET", "/api/v1/users/bob", owner, ""); code != 200 || out["vault_items"] != float64(2) || out["username"] != "bob" {
		t.Fatalf("bob: %d %v", code, out)
	}
	if err := d.e.Store.RecordSignIn(store.SignIn{Username: "bob", Kind: store.SignInConsole, Method: store.MethodPassword, Result: store.SignInSuccess, Address: "192.0.2.7"}); err != nil {
		t.Fatal(err)
	}
	if code, out := d.c.do("DELETE", "/api/v1/users/bob", owner, ""); code != 200 {
		t.Fatalf("removing bob: %d %v", code, out)
	}
	time.Sleep(10 * time.Millisecond)
	inv, err := d.e.Bridge.Invite(ctx, bridge.Actor{Name: "cli:root", Via: "cli"}, "viewer", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	if _, err := d.e.Bridge.Join(ctx, u.Query().Get("code"), "bob", "", "another horse battery"); err != nil {
		t.Fatal(err)
	}
	if code, out := d.c.do("GET", "/api/v1/users/bob", owner, ""); code != 200 || out["vault_items"] != float64(0) {
		t.Errorf("the new bob: %d %v", code, out)
	}
	if items, err := d.v.List(signedIn(), vault.Filter{}); err != nil || len(items) != 0 {
		t.Errorf("the new bob's items: %+v %v", items, err)
	}
	if got, _, err := d.e.Bridge.SignIns(bridge.Actor{Name: "bob", Via: "console", Key: "user:bob"}, store.SignInFilter{}); err != nil || len(got) != 0 {
		t.Errorf("the new bob reads the other's sign-ins: %+v %v", got, err)
	}
}
