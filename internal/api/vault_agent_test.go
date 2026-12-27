package api

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// An agent refused a read is told what its grant allows and what a read would take; one asking for an
// item no grant gives it is told how to get one, in the same words whether the item exists or not.
func TestVaultAgentRefusals(t *testing.T) {
	t.Parallel()
	srv, _, agent := vaultServer(t)
	_, coll := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/collections", `{"name":"Ops"}`)
	_, item := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items", `{"type":"login","name":"DB","collection_ids":["`+coll["id"].(string)+`"],
		"login":{"username":"app","password":"Hunter-22-x"}}`)
	id := item["id"].(string)

	code, ungranted := vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/"+id+"/reveal", `{"reason":"rotate"}`)
	if code != http.StatusNotFound || ungranted["code"] != "vault.not_found" || !strings.Contains(ungranted["error"].(string), "list_secrets") {
		t.Fatalf("an ungranted item: %d %v", code, ungranted)
	}
	code, none := vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/"+strings.Repeat("0", 32)+"/reveal", `{"reason":"rotate"}`)
	if code != http.StatusNotFound || !reflect.DeepEqual(none, ungranted) {
		t.Fatalf("no item is told apart from an ungranted one: %d %v", code, none)
	}

	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if code, out := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/grants", `{"agent":"duty-agent","item_id":"`+id+`","mode":"use","until":"`+until+`"}`); code != http.StatusCreated {
		t.Fatalf("grant: %d %v", code, out)
	}
	code, out := vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/"+id+"/reveal", `{"reason":"rotate"}`)
	msg, _ := out["error"].(string)
	if code != http.StatusForbidden || out["code"] != "vault.use_only" || !strings.HasPrefix(msg, "this item is granted to you for use only") ||
		!strings.Contains(msg, "a read grant from a person who manages the item") || strings.Contains(msg, "Hunter") {
		t.Fatalf("a read with a use grant: %d %v", code, out)
	}
}

// An agent whose grant allows it changes the vault over the API as a person does; what its grant does not
// allow, and what stays a person's own, is refused with a code of its own.
func TestVaultAgentWrites(t *testing.T) {
	t.Parallel()
	srv, _, agent := vaultServer(t)
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	_, coll := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/collections", `{"name":"Ops"}`)
	ops := coll["id"].(string)
	item := `{"type":"login","name":"DB","collection_ids":["` + ops + `"],"login":{"username":"app","password":"Hunter-22-x"}}`
	do := func(who, method, path, body string, status int, errorCode string) map[string]any {
		t.Helper()
		code, out := vaultDo(t, srv, who, method, path, body)
		if got, _ := out["code"].(string); code != status || got != errorCode {
			t.Fatalf("%s %s: %d %v, want %d %s", method, path, code, out, status, errorCode)
		}
		return out
	}
	grant := func(who, target, mode string, status int, errorCode string) map[string]any {
		t.Helper()
		return do(who, "POST", "/api/v1/vault/grants", `{"agent":"duty-agent",`+target+`,"mode":"`+mode+`","until":"`+until+`"}`, status, errorCode)
	}
	onOps, personal := `"collection_id":"`+ops+`"`, `"personal":true`

	do(agent, "POST", "/api/v1/vault/items", item, http.StatusForbidden, "vault.denied")
	grant("alice", onOps, "read", http.StatusCreated, "")
	do(agent, "POST", "/api/v1/vault/items", item, http.StatusForbidden, "vault.denied")
	grant("alice", onOps, "edit", http.StatusCreated, "")
	made := do(agent, "POST", "/api/v1/vault/items", item, http.StatusCreated, "")
	if made["created_by"] != "alice / duty-agent" || made["permission"] != "edit" || made["login"] != nil {
		t.Fatalf("made: %v", made)
	}
	one := "/api/v1/vault/items/" + made["id"].(string)
	do(agent, "PATCH", one, `{"revision":1,"name":"Database"}`, http.StatusOK, "")
	do(agent, "DELETE", one, "", http.StatusOK, "")
	do(agent, "POST", one+"/purge", "", http.StatusForbidden, "vault.denied")
	grant(agent, onOps, "manage", http.StatusForbidden, "vault.denied")
	grant("alice", onOps, "manage", http.StatusCreated, "")
	grant(agent, onOps, "manage", http.StatusForbidden, "vault.denied")
	do(agent, "POST", one+"/purge", "", http.StatusNoContent, "")

	// the owner's own vault, by a grant of its own
	private := `{"type":"note","name":"Mine","notes":"n"}`
	do(agent, "POST", "/api/v1/vault/items", private, http.StatusForbidden, "vault.denied")
	g := grant("alice", personal, "edit", http.StatusCreated, "")
	if g["personal"] != true || g["mode"] != "edit" || g["item_id"] != nil || g["collection_id"] != nil {
		t.Fatalf("the grant: %v", g)
	}
	if mine := do(agent, "POST", "/api/v1/vault/items", private, http.StatusCreated, ""); mine["owner"] != "alice" {
		t.Fatalf("mine: %v", mine)
	}
	if list := do("alice", "GET", "/api/v1/vault/grants?personal=true", "", http.StatusOK, ""); len(list["grants"].([]any)) != 1 {
		t.Fatalf("the grants on alice's vault: %v", list)
	}
	grant("alice", personal+","+onOps, "edit", http.StatusBadRequest, "bad_input")
	grant("alice", personal, "own", http.StatusBadRequest, "bad_input")

	// a person's own, whatever the grants
	for _, path := range []string{"preferences", "sends", "emergency-access"} {
		do(agent, "GET", "/api/v1/vault/"+path, "", http.StatusForbidden, "auth.person_required")
	}
}
