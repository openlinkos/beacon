package ctl

import (
	"context"
	"net/http"
	"net/url"

	"github.com/openlinkos/beacon/internal/bridge"
)

// DisabledRequest disables an agent, or enables it.
type DisabledRequest struct {
	Disabled bool `json:"disabled"`
}

// DirectoryRequest shows an agent the names of what its owner has and it was not given, or no longer.
type DirectoryRequest struct {
	Directory bool `json:"directory"`
}

// superviseAgents serves `beacon agent disable`, `enable`, `directory` and `callback`.
func superviseAgents(mux *http.ServeMux, p People, who func(*http.Request) bridge.Actor, decode func(http.ResponseWriter, *http.Request, any) bool,
	peopleFail func(http.ResponseWriter, error)) {
	mux.HandleFunc("PUT /v1/agents/{name}/disabled", func(w http.ResponseWriter, r *http.Request) {
		var in DisabledRequest
		if !decode(w, r, &in) {
			return
		}
		out, err := p.UpdateAgent(r.Context(), who(r), r.PathValue("name"), bridge.AgentUpdate{Disabled: &in.Disabled})
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("PUT /v1/agents/{name}/directory", func(w http.ResponseWriter, r *http.Request) {
		var in DirectoryRequest
		if !decode(w, r, &in) {
			return
		}
		out, err := p.UpdateAgent(r.Context(), who(r), r.PathValue("name"), bridge.AgentUpdate{Directory: &in.Directory})
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("PUT /v1/agents/{name}/callback", func(w http.ResponseWriter, r *http.Request) {
		var in bridge.CallbackInput
		if !decode(w, r, &in) {
			return
		}
		out, err := p.SetCallback(r.Context(), who(r), r.PathValue("name"), in)
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("DELETE /v1/agents/{name}/callback", func(w http.ResponseWriter, r *http.Request) {
		if err := p.RemoveCallback(r.Context(), who(r), r.PathValue("name")); err != nil {
			peopleFail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/agents/{name}/callback/test", func(w http.ResponseWriter, r *http.Request) {
		out, err := p.TestCallback(r.Context(), who(r), r.PathValue("name"))
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
}

func (c *Client) agent(name, rest string) string { return "/v1/agents/" + url.PathEscape(name) + rest }

// DisableAgent disables an agent, or enables it.
func (c *Client) DisableAgent(ctx context.Context, name string, disabled bool) (bridge.AgentView, error) {
	var out bridge.AgentView
	err := c.do(ctx, http.MethodPut, c.agent(name, "/disabled"), DisabledRequest{Disabled: disabled}, &out)
	return out, err
}

// ShowDirectory shows an agent the names of what its owner has and it was not given, or no longer.
func (c *Client) ShowDirectory(ctx context.Context, name string, show bool) (bridge.AgentView, error) {
	var out bridge.AgentView
	err := c.do(ctx, http.MethodPut, c.agent(name, "/directory"), DirectoryRequest{Directory: show}, &out)
	return out, err
}

// SetCallback sets an agent's activity callback.
func (c *Client) SetCallback(ctx context.Context, name string, in bridge.CallbackInput) (bridge.CallbackSet, error) {
	var out bridge.CallbackSet
	err := c.do(ctx, http.MethodPut, c.agent(name, "/callback"), in, &out)
	return out, err
}

// RemoveCallback takes an agent's activity callback away.
func (c *Client) RemoveCallback(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, c.agent(name, "/callback"), nil, nil)
}

// TestCallback calls an agent's activity callback once.
func (c *Client) TestCallback(ctx context.Context, name string) (bridge.CallbackTest, error) {
	var out bridge.CallbackTest
	err := c.do(ctx, http.MethodPost, c.agent(name, "/callback/test"), nil, &out)
	return out, err
}
