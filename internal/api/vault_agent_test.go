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
