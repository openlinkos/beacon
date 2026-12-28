package ctl

import (
	"context"
	"net/http"
	"net/url"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// GroupMembersRequest puts people in a user group and takes others out.
type GroupMembersRequest struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// GroupRequest makes a user group.
type GroupRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// RemovedUser says which agents went with a person.
type RemovedUser struct {
	Agents []string `json:"agents,omitempty"`
}

// SignedOut says how many console sessions of a person ended.
type SignedOut struct {
	Sessions int `json:"sessions"`
}

// groupPeople serves `beacon user group …`, and `beacon user remove`, `sign-out` and `withdraw`.
func groupPeople(mux *http.ServeMux, p People, who func(*http.Request) bridge.Actor, decode func(http.ResponseWriter, *http.Request, any) bool,
	peopleFail func(http.ResponseWriter, error)) {
	answer := func(w http.ResponseWriter, v any, err error) {
		if err != nil {
			peopleFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	mux.HandleFunc("DELETE /v1/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		agents, err := p.DeleteUser(r.Context(), who(r), r.PathValue("name"))
		answer(w, RemovedUser{Agents: agents}, err)
	})
	mux.HandleFunc("DELETE /v1/users/{name}/sessions", func(w http.ResponseWriter, r *http.Request) {
		n, err := p.EndUserSessions(r.Context(), who(r), r.PathValue("name"))
		answer(w, SignedOut{Sessions: n}, err)
	})
	mux.HandleFunc("DELETE /v1/invitations/{id}", func(w http.ResponseWriter, r *http.Request) {
		l, err := p.WithdrawLink(r.Context(), who(r), r.PathValue("id"))
		answer(w, l, err)
	})
	mux.HandleFunc("GET /v1/user-groups", func(w http.ResponseWriter, _ *http.Request) { answer(w, p.UserGroups(), nil) })
	mux.HandleFunc("POST /v1/user-groups", func(w http.ResponseWriter, r *http.Request) {
		var in GroupRequest
		if !decode(w, r, &in) {
			return
		}
		g, err := p.CreateUserGroup(r.Context(), who(r), in.Name, in.Description, nil)
		answer(w, g, err)
	})
	mux.HandleFunc("DELETE /v1/user-groups/{name}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, map[string]bool{"ok": true}, p.DeleteUserGroup(r.Context(), who(r), r.PathValue("name")))
	})
	mux.HandleFunc("POST /v1/user-groups/{name}/members", func(w http.ResponseWriter, r *http.Request) {
		var in GroupMembersRequest
		if !decode(w, r, &in) {
			return
		}
		var g store.UserGroup
		var err error
		if len(in.Add) > 0 || len(in.Remove) == 0 {
			g, err = p.AddGroupMembers(r.Context(), who(r), r.PathValue("name"), in.Add)
		}
		for _, u := range in.Remove {
			if err == nil {
				g, err = p.RemoveGroupMember(r.Context(), who(r), r.PathValue("name"), u)
			}
		}
		answer(w, g, err)
	})
}

// RemoveUser removes a person with their agents.
func (c *Client) RemoveUser(ctx context.Context, name string) (RemovedUser, error) {
	var out RemovedUser
	err := c.do(ctx, http.MethodDelete, "/v1/users/"+url.PathEscape(name), nil, &out)
	return out, err
}

// SignOutUser ends a person's console sessions.
func (c *Client) SignOutUser(ctx context.Context, name string) (SignedOut, error) {
	var out SignedOut
	err := c.do(ctx, http.MethodDelete, "/v1/users/"+url.PathEscape(name)+"/sessions", nil, &out)
	return out, err
}

// WithdrawInvitation takes back an invitation nobody used yet.
func (c *Client) WithdrawInvitation(ctx context.Context, id string) (bridge.LinkView, error) {
	var out bridge.LinkView
	err := c.do(ctx, http.MethodDelete, "/v1/invitations/"+url.PathEscape(id), nil, &out)
	return out, err
}

// UserGroups lists the user groups.
func (c *Client) UserGroups(ctx context.Context) ([]store.UserGroup, error) {
	var out []store.UserGroup
	err := c.do(ctx, http.MethodGet, "/v1/user-groups", nil, &out)
	return out, err
}

// AddUserGroup makes a user group.
func (c *Client) AddUserGroup(ctx context.Context, in GroupRequest) (store.UserGroup, error) {
	var out store.UserGroup
	err := c.do(ctx, http.MethodPost, "/v1/user-groups", in, &out)
	return out, err
}

// RemoveUserGroup deletes a user group; its people stay.
func (c *Client) RemoveUserGroup(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/user-groups/"+url.PathEscape(name), nil, nil)
}

// SetGroupMembers puts people in a user group and takes others out.
func (c *Client) SetGroupMembers(ctx context.Context, name string, in GroupMembersRequest) (store.UserGroup, error) {
	var out store.UserGroup
	err := c.do(ctx, http.MethodPost, "/v1/user-groups/"+url.PathEscape(name)+"/members", in, &out)
	return out, err
}
