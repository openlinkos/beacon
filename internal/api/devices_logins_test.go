package api

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The device credential's allow-list is exactly this: anything added to it must be added here, on
// purpose, with a test of what it lets an extension do.
func TestDeviceRoutesAreFew(t *testing.T) {
	want := []string{
		"GET /api/v1/vault",
		"POST /api/v1/vault/verify",
		"GET /api/v1/vault/items",
		"POST /api/v1/vault/items/{id}/reveal",
		"GET /api/v1/devices/current",
		"DELETE /api/v1/devices/current",
		"POST /api/v1/vault/logins",
		"PUT /api/v1/vault/items/{id}/password",
		"POST /api/v1/vault/items/{id}/password/compare",
		"PUT /api/v1/vault/items/{id}/totp",
		"POST /api/v1/vault/passkeys",
		"POST /api/v1/vault/items/{id}/passkeys/{credential}/sign",
	}
	got := slices.Sorted(maps.Keys(deviceRoutes))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("the device credential reaches %v, want %v", got, want)
	}
}

func TestDeviceSavesAndUpdatesLogins(t *testing.T) {
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	token := d.connect(t, alice)

	acc := mustAccount(t, d.e.Store, "alice")
	sid, _, _ := d.e.Store.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	p, _ := d.e.Store.AccountPrincipal("alice")
	p = unlockedIn(t, d.e.Store, p.InConsoleSession(sid))
	add := func(in string) string {
		t.Helper()
		var item vault.ItemInput
		if err := json.Unmarshal([]byte(in), &item); err != nil {
			t.Fatal(err)
		}
		it, err := d.v.CreateItem(t.Context(), p, "console", item)
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	mail := add(`{"type": "login", "name": "Mail", "login": {"username": "alice", "password": "pw-mail-1", "uris": [{"uri": "https://mail.example.com"}]}}`)
	bank := add(`{"type": "login", "name": "Bank", "reprompt": true, "login": {"username": "alice", "password": "pw-bank-1", "uris": [{"uri": "https://bank.example.com"}]}}`)
	note := add(`{"type": "note", "name": "Note", "notes": "x"}`)

	// whether a typed password differs: yes or no, nothing else, under a reveal's rules
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+mail+"/password/compare", token, `{"password": "pw-mail-1"}`); code != 200 || out["changed"] != false || len(out) != 1 {
		t.Fatalf("the same password: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+mail+"/password/compare", token, `{"password": "pw-mail-2"}`); code != 200 || out["changed"] != true {
		t.Fatalf("a new password: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+bank+"/password/compare", token, `{"password": "pw-bank-1"}`); code != 403 || out["code"] != "vault.password_wrong" {
		t.Fatalf("a reprompt login: %d %v", code, out)
	}
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+note+"/password/compare", token, `{"password": "x"}`); code != 400 {
		t.Fatalf("a note: %d %v", code, out)
	}

	// an update: the password only, never a reprompt login, never anything else in the body
	code, out := d.c.do("PUT", "/api/v1/vault/items/"+mail+"/password", token, `{"password": "pw-mail-2"}`)
	if code != 200 || out["revision"] != float64(2) || out["login"] != nil {
		t.Fatalf("the update: %d %v", code, out)
	}
	if code, out := d.c.do("PUT", "/api/v1/vault/items/"+mail+"/password", token, `{"password": "pw-mail-3", "name": "Renamed"}`); code != 400 || out["code"] != "bad_input" {
		t.Fatalf("an update with a name: %d %v", code, out)
	}
	if code, out := d.c.do("PUT", "/api/v1/vault/items/"+bank+"/password", token, `{"password": "pw-bank-2"}`); code != 403 || out["code"] != "vault.denied" {
		t.Fatalf("a reprompt login's update: %d %v", code, out)
	}
	r, err := d.v.Reveal(t.Context(), p, "console", mail, vault.RevealInput{})
	if err != nil || r.Login.Password == nil || *r.Login.Password != "pw-mail-2" || len(r.PasswordHistory) != 1 || r.Name != "Mail" {
		t.Fatalf("after the update: %+v %v", r.Login, err)
	}
	entries, _, _ := d.e.Store.AuditQuery(store.AuditFilter{Target: mail})
	if !slices.ContainsFunc(entries, func(e store.AuditEntry) bool { return e.Action == "vault.item.update" && e.Via == "extension" }) {
		t.Fatalf("the update's record: %+v", entries)
	}

	// a save: a login in the person's own vault, nothing else
	code, out = d.c.do("POST", "/api/v1/vault/logins", token, `{"uri": "https://shop.example.com/account/login", "username": "alice@example.com", "password": "pw-shop-1"}`)
	if code != 201 || out["name"] != "shop.example.com" || out["owner"] != "alice" || out["type"] != "login" {
		t.Fatalf("the save: %d %v", code, out)
	}
	for _, body := range []string{
		`{"uri": "https://shop.example.com", "password": "p", "collection_ids": ["x"]}`,
		`{"uri": "https://shop.example.com", "password": "p", "type": "note"}`,
		`{"uri": "https://shop.example.com", "password": "p", "notes": "x"}`,
		`{"uri": "https://shop.example.com"}`,
	} {
		if code, out := d.c.do("POST", "/api/v1/vault/logins", token, body); code != 400 || out["code"] != "bad_input" {
			t.Errorf("saving %s: %d %v", body, code, out)
		}
	}
	// the general routes stay out of reach
	for _, req := range [][3]string{
		{"POST", "/api/v1/vault/items", `{"type": "note", "name": "x"}`},
		{"PATCH", "/api/v1/vault/items/" + mail, `{"name": "x"}`},
		{"POST", "/api/v1/vault/items/" + mail + "/clone", `{}`},
		{"DELETE", "/api/v1/vault/items/" + mail, ``},
	} {
		if code, out := d.c.do(req[0], req[1], token, req[2]); code != 403 || out["code"] != "auth.device_scope" {
			t.Errorf("%s %s with a device credential: %d %v", req[0], req[1], code, out)
		}
	}

	// long after its sign-in, a comparison needs the password again; an update does not
	*d.vaultNow = time.Hour
	if code, out := d.c.do("POST", "/api/v1/vault/items/"+mail+"/password/compare", token, `{"password": "x"}`); code != 403 || out["code"] != "vault.reauth_required" {
		t.Fatalf("an old comparison: %d %v", code, out)
	}
	if code, out := d.c.do("PUT", "/api/v1/vault/items/"+mail+"/password", token, `{"password": "pw-mail-4"}`); code != 200 {
		t.Fatalf("an old update: %d %v", code, out)
	}
}

// A TOTP secret the extension read from a QR code on the page goes into a login the person may edit:
// only the TOTP, never a reprompt login, recorded with via extension.
func TestDeviceKeepsTOTP(t *testing.T) {
	d := newDeviceEnv(t)
	alice := &browser{c: d.c, agent: "Firefox/140"}
	token := d.connect(t, alice)
	acc := mustAccount(t, d.e.Store, "alice")
	sid, _, _ := d.e.Store.CreateAccountSession(acc, time.Hour, store.SessionInfo{})
	p, _ := d.e.Store.AccountPrincipal("alice")
	p = unlockedIn(t, d.e.Store, p.InConsoleSession(sid))
	add := func(in string) string {
		t.Helper()
		var item vault.ItemInput
		if err := json.Unmarshal([]byte(in), &item); err != nil {
			t.Fatal(err)
		}
		it, err := d.v.CreateItem(t.Context(), p, "console", item)
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	mail := add(`{"type": "login", "name": "Mail", "login": {"username": "alice", "password": "pw-mail-1", "uris": [{"uri": "https://mail.example.com"}]}}`)
	bank := add(`{"type": "login", "name": "Bank", "reprompt": true, "login": {"username": "alice", "password": "pw-bank-1"}}`)
	note := add(`{"type": "note", "name": "Note", "notes": "x"}`)

	uri := "otpauth://totp/Mail:alice@example.com?secret=JBSWY3DPEHPK3PXP&issuer=Mail"
	code, out := d.c.do("PUT", "/api/v1/vault/items/"+mail+"/totp", token, `{"totp": "`+uri+`"}`)
	if code != 200 || out["summary"].(map[string]any)["has_totp"] != true || out["login"] != nil || out["revision"] != float64(2) {
		t.Fatalf("keeping a TOTP: %d %v", code, out)
	}
	r, err := d.v.Reveal(t.Context(), p, "console", mail, vault.RevealInput{})
	if err != nil || r.Login.TOTP == nil || *r.Login.TOTP != uri || *r.Login.Password != "pw-mail-1" {
		t.Fatalf("after it: %+v %v", r.Login, err)
	}
	for _, c := range []struct {
		id, body, code string
		status         int
	}{
		{bank, `{"totp": "JBSWY3DPEHPK3PXP"}`, "vault.denied", 403},
		{note, `{"totp": "JBSWY3DPEHPK3PXP"}`, "bad_input", 400},
		{mail, `{"totp": "not a secret!"}`, "bad_input", 400},
		{mail, `{"totp": ""}`, "bad_input", 400},
		{mail, `{"totp": "JBSWY3DPEHPK3PXP", "password": "x"}`, "bad_input", 400},
	} {
		if code, out := d.c.do("PUT", "/api/v1/vault/items/"+c.id+"/totp", token, c.body); code != c.status || out["code"] != c.code {
			t.Errorf("%s: %d %v", c.body, code, out)
		}
	}
	entries, _, _ := d.e.Store.AuditQuery(store.AuditFilter{Target: mail})
	if !slices.ContainsFunc(entries, func(e store.AuditEntry) bool { return e.Action == "vault.item.update" && e.Via == "extension" }) {
		t.Fatalf("the record: %+v", entries)
	}
}
