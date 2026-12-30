package ctl

import (
	"context"
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// RoleRequest gives an agent another role, or with the role custom the scopes named.
type RoleRequest struct {
	Role   string   `json:"role"`
	Scopes []string `json:"scopes,omitempty"`
}

// UntilRequest says when an agent ends, as the command line writes it (parseUntil).
type UntilRequest struct {
	Until string `json:"until"`
}

// TokenLifetime is how long an agent's token lasts from now (ParseTTL).
type TokenLifetime struct {
	TTL string `json:"ttl"`
}

// parseUntil reads when an agent ends (store.ParseEnd); never, or nothing, is without an end.
func parseUntil(s string) (time.Time, error) {
	if s == "" || s == "never" {
		return time.Time{}, nil
	}
	return store.ParseEnd(s, time.Now())
}

// equipAgents serves `beacon agent role`, `until`, `token` and `ssh-key`, and `beacon token expires`: what an agent
// there is may do, until when, and what it signs in with.
func equipAgents(mux *http.ServeMux, p People, who func(*http.Request) bridge.Actor, decode func(http.ResponseWriter, *http.Request, any) bool,
	peopleFail func(http.ResponseWriter, error)) {
	change := func(w http.ResponseWriter, r *http.Request, up bridge.AgentUpdate) {
		out, err := p.UpdateAgent(r.Context(), who(r), r.PathValue("name"), up)
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
	mux.HandleFunc("PUT /v1/agents/{name}/role", func(w http.ResponseWriter, r *http.Request) {
		var in RoleRequest
		if decode(w, r, &in) {
			change(w, r, bridge.AgentUpdate{Preset: &in.Role, Scopes: in.Scopes})
		}
	})
	mux.HandleFunc("PUT /v1/agents/{name}/until", func(w http.ResponseWriter, r *http.Request) {
		var in UntilRequest
		if !decode(w, r, &in) {
			return
		}
		until, err := parseUntil(in.Until)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		change(w, r, bridge.AgentUpdate{Until: &until})
	})
	mux.HandleFunc("POST /v1/agents/{name}/tokens", func(w http.ResponseWriter, r *http.Request) {
		var in TokenLifetime
		if !decode(w, r, &in) {
			return
		}
		ttl, err := ParseTTL(in.TTL)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		out, err := p.NewAgentToken(r.Context(), who(r), r.PathValue("name"), ttl)
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, out)
	})
	mux.HandleFunc("PUT /v1/tokens/{name}/lifetime", func(w http.ResponseWriter, r *http.Request) {
		var in TokenLifetime
		if !decode(w, r, &in) {
			return
		}
		ttl, err := ParseTTL(in.TTL)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		out, err := p.SetTokenLifetime(r.Context(), who(r), r.PathValue("name"), ttl)
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /v1/agents/{name}/ssh-keys", func(w http.ResponseWriter, r *http.Request) {
		var in SSHKeyRequest
		if !decode(w, r, &in) {
			return
		}
		out, err := p.AddSSHKey(r.Context(), who(r), r.PathValue("name"), in.Key, "")
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, out)
	})
	mux.HandleFunc("DELETE /v1/agents/{name}/ssh-keys", func(w http.ResponseWriter, r *http.Request) {
		if err := p.RemoveSSHKey(r.Context(), who(r), r.PathValue("name"), r.URL.Query().Get("fingerprint")); err != nil {
			peopleFail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// SetAgentRole gives an agent another role; its credentials follow it.
func (c *Client) SetAgentRole(ctx context.Context, name string, in RoleRequest) (bridge.AgentView, error) {
	var out bridge.AgentView
	err := c.do(ctx, http.MethodPut, c.agent(name, "/role"), in, &out)
	return out, err
}

// SetAgentUntil says when an agent ends, with every credential it has, or that it does not (never).
func (c *Client) SetAgentUntil(ctx context.Context, name, until string) (bridge.AgentView, error) {
	var out bridge.AgentView
	err := c.do(ctx, http.MethodPut, c.agent(name, "/until"), UntilRequest{Until: until}, &out)
	return out, err
}

// NewAgentToken gives an agent another token.
func (c *Client) NewAgentToken(ctx context.Context, name, ttl string) (bridge.AgentCreated, error) {
	var out bridge.AgentCreated
	err := c.do(ctx, http.MethodPost, c.agent(name, "/tokens"), TokenLifetime{TTL: ttl}, &out)
	return out, err
}

// SetTokenLifetime gives an agent's token another lifetime from now; its secret stays.
func (c *Client) SetTokenLifetime(ctx context.Context, name, ttl string) (bridge.TokenListView, error) {
	var out bridge.TokenListView
	err := c.do(ctx, http.MethodPut, "/v1/tokens/"+name+"/lifetime", TokenLifetime{TTL: ttl}, &out)
	return out, err
}

// AddAgentSSHKey gives an agent a public key for the SSH channel.
func (c *Client) AddAgentSSHKey(ctx context.Context, name, key string) (bridge.SSHKeyView, error) {
	var out bridge.SSHKeyView
	err := c.do(ctx, http.MethodPost, c.agent(name, "/ssh-keys"), SSHKeyRequest{Key: key}, &out)
	return out, err
}

// RemoveAgentSSHKey takes a key, by its fingerprint, from an agent.
func (c *Client) RemoveAgentSSHKey(ctx context.Context, name, fingerprint string) error {
	return c.do(ctx, http.MethodDelete, c.agent(name, "/ssh-keys?fingerprint="+urlQuery(fingerprint)), nil, nil)
}
