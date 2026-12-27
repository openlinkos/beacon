package api

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// The vault's links (vault.Link): the places that take their credential from an item, and the list of every
// credential Beacon keeps for its own use. A place's own route takes vault_item in place of the typed secret; these
// link and unlink a place that is there already, of any kind.

func vaultLinks(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	q := r.URL.Query()
	links, err := v.Links(p, vault.LinkFilter{Item: q.Get("item"), Kind: q.Get("kind"), Place: q.Get("place")})
	vaultAnswer(w, http.StatusOK, map[string]any{"links": links}, err)
}

func vaultCreateLink(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	var in vault.LinkInput
	if !readJSON(w, r, &in) {
		return
	}
	l, err := v.Link(r.Context(), p, viaOf(r), in, nil)
	vaultAnswer(w, http.StatusCreated, l, err)
}

func vaultEndLink(w http.ResponseWriter, r *http.Request, p store.Principal, v *vault.Service) {
	vaultAnswer(w, http.StatusNoContent, nil, v.EndLink(r.Context(), p, viaOf(r), r.PathValue("id")))
}

func vaultCredentials(w http.ResponseWriter, _ *http.Request, p store.Principal, v *vault.Service) {
	all, err := v.Credentials(p)
	vaultAnswer(w, http.StatusOK, map[string]any{"credentials": all}, err)
}
