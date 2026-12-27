package api

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// loginPlaces is a kind of place for the tests: databases' logins, which operators may change.
type loginPlaces struct {
	mu     sync.Mutex
	open   bool // to anyone
	at     map[string]vault.At
	values map[string]string
}

func (l *loginPlaces) Describe(id string) (vault.At, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at, ok := l.at[id]; ok {
		return at, nil
	}
	return vault.At{}, vault.ErrNoPlace
}

func (l *loginPlaces) List() ([]vault.At, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Collect(maps.Values(l.at)), nil
}

func (l *loginPlaces) Takes(_, _ string, asked map[string]string) ([]vault.LinkField, error) {
	return vault.LinkFields(asked, vault.LinkField{To: "user", From: "username", Optional: true}, vault.LinkField{To: "password", Sealed: true})
}

func (l *loginPlaces) MayChange(p store.Principal, id string) error {
	if _, err := l.Describe(id); err != nil {
		return err
	}
	if !l.open && !p.Has("machines:write") {
		return vault.ErrNoPlace
	}
	return nil
}

func (l *loginPlaces) Apply(_ context.Context, id string, v vault.LinkValue) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.at[id]
	if err := v.Fits(at); err != nil {
		return err
	}
	at.Link, at.SetBy, at.SetAt = v.Link, v.By, time.Now()
	l.at[id], l.values[id] = at, v.Fields["password"]
	return nil
}

func (l *loginPlaces) Clear(_ context.Context, id, link string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at := l.at[id]; at.Link == link {
		at.Link = ""
		l.at[id] = at
	}
	return nil
}

// A place is linked, listed, brought up to date and unlinked over the API; what each reader is told follows from what
// they see of the item and may change of the place, and never holds the value.
func TestVaultLinksREST(t *testing.T) {
	t.Parallel()
	srv, _, agent, v := vaultServerWith(t)
	places := &loginPlaces{at: map[string]vault.At{
		"orders/app": {ID: "orders/app", Name: "orders / app", Destination: "db.example.com:5432", Registration: "1", SetBy: "alice", SetAt: time.Now()},
		"shop/app":   {ID: "shop/app", Name: "shop / app", Destination: "shop.example.com:5432", Registration: "2"},
	}, values: map[string]string{}}
	v.RegisterPlace("database", places)
	do := func(who, method, path, body string, status int, errorCode string) map[string]any {
		t.Helper()
		code, out := vaultDo(t, srv, who, method, "/api/v1/vault/"+path, body)
		if got, _ := out["code"].(string); code != status || got != errorCode {
			t.Fatalf("%s %s %s: %d %v, want %d %s", who, method, path, code, out, status, errorCode)
		}
		if strings.Contains(fmt.Sprint(out), "Hunter") {
			t.Fatalf("%s %s %s answers the value: %v", who, method, path, out)
		}
		return out
	}
	ops := do("alice", "POST", "collections", `{"name":"Ops"}`, http.StatusCreated, "")["id"].(string)
	item := do("alice", "POST", "items", `{"type":"login","name":"Orders","collection_ids":["`+ops+`"],"login":{"username":"app","password":"Hunter-22-x"}}`, http.StatusCreated, "")["id"].(string)
	link := func(place string) string {
		return `{"item_id":"` + item + `","kind":"database","place":"` + place + `","destination":"` + places.at[place].Destination + `"}`
	}

	// an agent that may use the item does not say where its value goes
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	do("alice", "POST", "grants", `{"agent":"duty-agent","item_id":"`+item+`","mode":"use","until":"`+until+`"}`, http.StatusCreated, "")
	do(agent, "POST", "links", link("orders/app"), http.StatusBadRequest, "bad_input") // it may not change the place either
	places.open = true
	do(agent, "POST", "links", link("orders/app"), http.StatusForbidden, "vault.use_only")
	places.open = false
	do("alice", "POST", "links", link("nowhere/app"), http.StatusBadRequest, "bad_input")
	do("alice", "POST", "links", `{"item_id":"`+item+`","kind":"drawer","place":"a"}`, http.StatusBadRequest, "bad_input")
	do("alice", "POST", "links", `{"item_id":"`+item+`","kind":"database","place":"orders/app","value":"x"}`, http.StatusBadRequest, "bad_input")
	if len(places.values) != 0 {
		t.Fatalf("a refused link stored: %v", places.values)
	}

	made := do("alice", "POST", "links", link("orders/app"), http.StatusCreated, "")
	if made["state"] != "current" || made["item_name"] != "Orders" || made["destination"] != "db.example.com:5432" || places.values["orders/app"] != "Hunter-22-x" {
		t.Fatalf("made: %v, %v", made, places.values)
	}
	links := func(out map[string]any) []any { return out["links"].([]any) }
	if got := links(do("alice", "GET", "links?item="+item, "", http.StatusOK, "")); len(got) != 1 {
		t.Fatalf("the item's links: %v", got)
	}
	if got := links(do("alice", "GET", "links?kind=cluster", "", http.StatusOK, "")); len(got) != 0 {
		t.Fatalf("another kind's: %v", got)
	}
	if got := links(do("alice", "GET", "items/"+item, "", http.StatusOK, "")); len(got) != 1 {
		t.Fatalf("the item's answer: %v", got)
	}

	changed := do("alice", "PATCH", "items/"+item, `{"revision":1,"login":{"password":"Hunter-23-x"}}`, http.StatusOK, "")
	if l := links(changed)[0].(map[string]any); l["state"] != "current" || places.values["orders/app"] != "Hunter-23-x" {
		t.Fatalf("after a change: %v, %v", l, places.values)
	}
	do("alice", "DELETE", "items/"+item, "", http.StatusConflict, "vault.linked")

	// the credentials, each with where it comes from; none for who may change no place
	creds := do("alice", "GET", "credentials", "", http.StatusOK, "")["credentials"].([]any)
	if len(creds) != 2 {
		t.Fatalf("the credentials: %v", creds)
	}
	first, second := creds[0].(map[string]any), creds[1].(map[string]any)
	if first["name"] != "orders / app" || first["link"].(map[string]any)["item_name"] != "Orders" || first["set_by"] != "alice" || second["link"] != nil || second["set_by"] != nil {
		t.Fatalf("the credentials: %v", creds)
	}
	if got := do(agent, "GET", "credentials", "", http.StatusOK, "")["credentials"].([]any); len(got) != 0 {
		t.Fatalf("for an agent that may change none: %v", got)
	}

	id := made["id"].(string)
	do(agent, "DELETE", "links/"+id, "", http.StatusForbidden, "vault.denied")
	do("alice", "DELETE", "links/"+id, "", http.StatusNoContent, "")
	do("alice", "DELETE", "links/"+id, "", http.StatusNotFound, "vault.not_found")
	do("alice", "PATCH", "items/"+item, `{"revision":2,"login":{"password":"Hunter-24-x"}}`, http.StatusOK, "")
	if places.values["orders/app"] != "Hunter-23-x" {
		t.Fatalf("an unlinked place got the new value: %v", places.values)
	}
	do("alice", "DELETE", "items/"+item, "", http.StatusOK, "")
}

// Whoever fills in a new value for an item is shown the places it goes on to, and a place linked after they looked
// gets nothing of what they give.
func TestAValueFilledInShowsWhereItGoesOn(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	places := &loginPlaces{open: true, at: map[string]vault.At{"orders/app": {ID: "orders/app", Name: "orders / app", Destination: "db.example.com:5432", Registration: "1"}}, values: map[string]string{}}
	x.s.Vault.RegisterPlace("database", places)
	item := x.must(201, x.alice, "POST", "vault/items", `{"type": "login", "name": "Orders", "collection_ids": ["`+x.ops+`"], "login": {"username": "app", "password": "Hunter-22-x"}}`)["id"].(string)
	id := x.ask("PUT", "vault/items/"+item+"/password", `{"password": {"$input": "v"}}`)
	before, facts := x.target(x.alice, id)
	if _, said := facts["Used by"]; said {
		t.Errorf("an item without links: %v", facts)
	}
	if code, out := x.c.do("POST", "/api/v1/vault/links", x.root, `{"item_id": "`+item+`", "kind": "database", "place": "orders/app", "destination": "db.example.com:5432"}`); code != 201 {
		t.Fatalf("the agent links it: %d %v", code, out)
	}
	if code, out := x.alice.fillFor(id, before["version"].(string), "v", "Hunter-23-x"); code != 409 || out["code"] != "input.changed" || places.values["orders/app"] != "Hunter-22-x" {
		t.Errorf("filled in for the item as it was: %d %v, %v", code, out, places.values)
	}
	now, facts := x.target(x.alice, id)
	if facts["Used by"] != "orders / app (db.example.com:5432)" {
		t.Errorf("what alice is shown: %v", facts)
	}
	if code, out := x.alice.fillFor(id, now["version"].(string), "v", "Hunter-23-x"); code != 200 || places.values["orders/app"] != "Hunter-23-x" {
		t.Errorf("filled in: %d %v, %v", code, out, places.values)
	}
}
