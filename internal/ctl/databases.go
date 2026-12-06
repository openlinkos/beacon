package ctl

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// Databases Beacon keeps the logins of, on the socket, for beacon database: as beacon on the host, which
// may add a database at this host's own address (as only beacon machine adds a machine there), change a
// critical one and keep an account's login, read from a file or standard input and never shown again.

// DatabaseAdmin is what the SSH channel offers the socket for databases.
type DatabaseAdmin interface {
	Databases(who sshgate.Actor) ([]sshgate.DatabaseView, error)
	AddDatabase(ctx context.Context, who sshgate.Actor, in sshgate.DatabaseInput) (sshgate.DatabaseView, error)
	UpdateDatabase(ctx context.Context, who sshgate.Actor, name string, in sshgate.DatabaseUpdate) (sshgate.DatabaseView, error)
	RemoveDatabase(ctx context.Context, who sshgate.Actor, name string) error
	SetDatabaseLogin(ctx context.Context, who sshgate.Actor, name, account string, in sshgate.DatabaseLoginInput) (sshgate.DatabaseView, error)
	ClearDatabaseLogin(ctx context.Context, who sshgate.Actor, name, account string) (sshgate.DatabaseView, error)
}

func databaseRoutes(mux *http.ServeMux, m Machines, actor func(*http.Request) string, decode func(http.ResponseWriter, *http.Request, any) bool) {
	d, ok := m.(DatabaseAdmin)
	if !ok {
		return
	}
	who := func(r *http.Request) sshgate.Actor { return sshgate.Actor{Name: actor(r), Via: "cli"} }
	answer := func(w http.ResponseWriter, status int, v any, err error) {
		if err == nil {
			writeJSON(w, status, v)
			return
		}
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, sshgate.ErrNoDatabase):
			code = http.StatusNotFound
		case errors.Is(err, sshgate.ErrDatabaseExists), errors.Is(err, sshgate.ErrDatabaseChanged):
			code = http.StatusConflict
		case errors.Is(err, sshgate.ErrForbidden):
			code = http.StatusForbidden
		case errors.Is(err, store.ErrUnrecorded):
			code, err = http.StatusServiceUnavailable, errUnrecorded
		}
		fail(w, code, err)
	}
	mux.HandleFunc("GET /v1/databases", func(w http.ResponseWriter, r *http.Request) {
		v, err := d.Databases(who(r))
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("POST /v1/databases", func(w http.ResponseWriter, r *http.Request) {
		var in sshgate.DatabaseInput
		if !decode(w, r, &in) {
			return
		}
		v, err := d.AddDatabase(r.Context(), who(r), in)
		answer(w, http.StatusCreated, v, err)
	})
	mux.HandleFunc("PATCH /v1/databases/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in sshgate.DatabaseUpdate
		if !decode(w, r, &in) {
			return
		}
		v, err := d.UpdateDatabase(r.Context(), who(r), r.PathValue("name"), in)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/databases/{name}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]bool{"ok": true}, d.RemoveDatabase(r.Context(), who(r), r.PathValue("name")))
	})
	mux.HandleFunc("PUT /v1/databases/{name}/accounts/{account}/login", func(w http.ResponseWriter, r *http.Request) {
		var in sshgate.DatabaseLoginInput
		if !decode(w, r, &in) {
			return
		}
		v, err := d.SetDatabaseLogin(r.Context(), who(r), r.PathValue("name"), r.PathValue("account"), in)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/databases/{name}/accounts/{account}/login", func(w http.ResponseWriter, r *http.Request) {
		v, err := d.ClearDatabaseLogin(r.Context(), who(r), r.PathValue("name"), r.PathValue("account"))
		answer(w, http.StatusOK, v, err)
	})
}

// Databases lists the databases Beacon keeps the logins of.
func (c *Client) Databases(ctx context.Context) ([]sshgate.DatabaseView, error) {
	var out []sshgate.DatabaseView
	err := c.do(ctx, http.MethodGet, "/v1/databases", nil, &out)
	return out, err
}

// AddDatabase adds a database, or adds it again in place of one of its name (Replace).
func (c *Client) AddDatabase(ctx context.Context, in sshgate.DatabaseInput) (sshgate.DatabaseView, error) {
	var out sshgate.DatabaseView
	err := c.do(ctx, http.MethodPost, "/v1/databases", in, &out)
	return out, err
}

// UpdateDatabase changes what in gives of a database.
func (c *Client) UpdateDatabase(ctx context.Context, name string, in sshgate.DatabaseUpdate) (sshgate.DatabaseView, error) {
	var out sshgate.DatabaseView
	err := c.do(ctx, http.MethodPatch, "/v1/databases/"+url.PathEscape(name), in, &out)
	return out, err
}

// RemoveDatabase removes a database with the logins Beacon keeps for it.
func (c *Client) RemoveDatabase(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/databases/"+url.PathEscape(name), nil, nil)
}

// SetDatabaseLogin keeps the login Beacon signs in to a database's account with, or changes it.
func (c *Client) SetDatabaseLogin(ctx context.Context, name, account string, in sshgate.DatabaseLoginInput) (sshgate.DatabaseView, error) {
	var out sshgate.DatabaseView
	err := c.do(ctx, http.MethodPut, databaseLoginPath(name, account), in, &out)
	return out, err
}

// ClearDatabaseLogin forgets the login Beacon keeps for a database's account.
func (c *Client) ClearDatabaseLogin(ctx context.Context, name, account string) (sshgate.DatabaseView, error) {
	var out sshgate.DatabaseView
	err := c.do(ctx, http.MethodDelete, databaseLoginPath(name, account), nil, &out)
	return out, err
}

func databaseLoginPath(name, account string) string {
	return "/v1/databases/" + url.PathEscape(name) + "/accounts/" + url.PathEscape(account) + "/login"
}
