package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestVaultBulkREST(t *testing.T) {
	t.Parallel()
	srv, _, agent := vaultServer(t)
	_, coll := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/collections", `{"name":"Ops","members":[{"kind":"person","name":"bob","permission":"view_without_secrets"}]}`)
	cid := coll["id"].(string)
	_, shared := vaultDo(t, srv, "alice", "POST", "/api/v1/vault/items", `{"type":"note","name":"Runbook","collection_ids":["`+cid+`"]}`)
	_, own := vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items", `{"type":"note","name":"Bob's"}`)
	ids := `"` + shared["id"].(string) + `","` + own["id"].(string) + `"`

	// Bob may trash his own item, not the one he only views: each answers as it would alone.
	code, out := vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/bulk", `{"action":"trash","ids":[`+ids+`]}`)
	results, _ := out["results"].([]any)
	if code != http.StatusOK || out["done"] != float64(1) || out["failed"] != float64(1) || len(results) != 2 {
		t.Fatalf("bulk trash: %d %v", code, out)
	}
	refused, done := results[0].(map[string]any), results[1].(map[string]any)
	if refused["id"] != shared["id"] || refused["code"] != "vault.denied" || refused["error"] == nil || refused["item"] != nil ||
		done["code"] != nil || done["item"].(map[string]any)["deleted_at"] == nil {
		t.Fatalf("results: %v", results)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/bulk", `{"action":"move","ids":[`+ids+`]}`)
	if code != http.StatusBadRequest || out["code"] != "bad_input" {
		t.Fatalf("an unknown action: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, "bob", "POST", "/api/v1/vault/items/bulk", `{"action":"collections","ids":[`+ids+`],"add_collection_ids":["`+strings.Repeat("0", 32)+`"]}`)
	if code != http.StatusNotFound || out["code"] != "vault.not_found" {
		t.Fatalf("an unknown collection: %d %v", code, out)
	}
	code, out = vaultDo(t, srv, agent, "POST", "/api/v1/vault/items/bulk", `{"action":"trash","ids":[`+ids+`]}`)
	results = out["results"].([]any)
	if code != http.StatusOK || out["failed"] != float64(len(results)) || results[0].(map[string]any)["code"] != "vault.not_found" {
		t.Fatalf("an agent without a grant: %d %v", code, out)
	}
}
