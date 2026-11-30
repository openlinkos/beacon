package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/vault"
)

// Vault is what `beacon vault …` needs of the vault: work on a collection without the console, for an
// operator on the server, recorded as the command line's user. Personal vaults stay out of reach.
type Vault interface {
	CollectionByName(name string) (string, error)
	ImportAs(ctx context.Context, actor string, in vault.ImportInput) (vault.ImportPreview, error)
	ExportAs(ctx context.Context, actor, collection, exportPassword string) (vault.Exported, error)
	Sweep(ctx context.Context) (vault.SweepResult, error)
}

// VaultImportRequest imports a file into a collection, named or by id.
type VaultImportRequest struct {
	Collection string `json:"collection"`
	Format     string `json:"format"`
	Content    string `json:"content"`
	Password   string `json:"password,omitempty"`
}

// VaultExportRequest exports a collection, sealed with ExportPassword.
type VaultExportRequest struct {
	Collection     string `json:"collection"`
	ExportPassword string `json:"export_password"`
}

// VaultHandler serves /v1/vault/… beside Handler.
func VaultHandler(v Vault) http.Handler {
	mux := http.NewServeMux()
	failVault := func(w http.ResponseWriter, err error) {
		code := http.StatusInternalServerError
		switch {
		case errors.Is(err, vault.ErrNotFound):
			code = http.StatusNotFound
		case errors.Is(err, vault.ErrInput), errors.Is(err, vault.ErrPassword):
			code = http.StatusBadRequest
		}
		fail(w, code, err)
	}
	decode := func(w http.ResponseWriter, r *http.Request, in any) bool {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxImport+(64<<10))).Decode(in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return false
		}
		return true
	}
	mux.HandleFunc("POST /v1/vault/import", func(w http.ResponseWriter, r *http.Request) {
		var in VaultImportRequest
		if !decode(w, r, &in) {
			return
		}
		id, err := v.CollectionByName(in.Collection)
		if err != nil {
			failVault(w, err)
			return
		}
		out, err := v.ImportAs(r.Context(), cliActor(r), vault.ImportInput{Format: in.Format, Content: in.Content, Password: in.Password, CollectionID: id})
		if err != nil {
			failVault(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /v1/vault/export", func(w http.ResponseWriter, r *http.Request) {
		var in VaultExportRequest
		if !decode(w, r, &in) {
			return
		}
		id, err := v.CollectionByName(in.Collection)
		if err != nil {
			failVault(w, err)
			return
		}
		out, err := v.ExportAs(r.Context(), cliActor(r), id, in.ExportPassword)
		if err != nil {
			failVault(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /v1/vault/purge", func(w http.ResponseWriter, r *http.Request) {
		out, err := v.Sweep(r.Context())
		if err != nil {
			failVault(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	return mux
}

// VaultImport imports a file into a collection.
func (c *Client) VaultImport(ctx context.Context, in VaultImportRequest) (vault.ImportPreview, error) {
	var out vault.ImportPreview
	err := c.do(ctx, http.MethodPost, "/v1/vault/import", in, &out)
	return out, err
}

// VaultExport exports a collection, password-protected.
func (c *Client) VaultExport(ctx context.Context, in VaultExportRequest) (vault.Exported, error) {
	var out vault.Exported
	err := c.do(ctx, http.MethodPost, "/v1/vault/export", in, &out)
	return out, err
}

// VaultPurge deletes now what the hourly sweep would.
func (c *Client) VaultPurge(ctx context.Context) (vault.SweepResult, error) {
	var out vault.SweepResult
	err := c.do(ctx, http.MethodPost, "/v1/vault/purge", nil, &out)
	return out, err
}
