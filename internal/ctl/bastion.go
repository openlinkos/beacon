package ctl

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The bastion's administration on the socket, for beacon machine, beacon access and beacon ssh: as
// beacon on the host, which may do all of it (critical machines and rules included).

// Bastion is what the SSH channel offers the socket beyond Machines.
type Bastion interface {
	Update(ctx context.Context, who sshgate.Actor, name string, in sshgate.MachineUpdate) (sshgate.MachineView, error)
	SetTelnetLogin(ctx context.Context, who sshgate.Actor, machine, account string, in sshgate.TelnetLoginInput) (sshgate.MachineView, error)
	ClearTelnetLogin(ctx context.Context, who sshgate.Actor, machine, account string) (sshgate.MachineView, error)
	MachineGroups() []sshgate.MachineGroupView
	SaveMachineGroup(ctx context.Context, who sshgate.Actor, g store.MachineGroup) (sshgate.MachineGroupView, error)
	DeleteMachineGroup(ctx context.Context, who sshgate.Actor, id string) error
	SetGroupMachines(ctx context.Context, who sshgate.Actor, id string, add, remove []string) (sshgate.MachineGroupView, error)
	AccessRules() []sshgate.AccessRuleView
	AccessRule(id string) (sshgate.AccessRuleView, error)
	SaveAccessRule(ctx context.Context, who sshgate.Actor, r store.AccessRule, ifVersion int64) (sshgate.AccessRuleView, error)
	DeleteAccessRule(ctx context.Context, who sshgate.Actor, id string) error
	Access(who sshgate.Actor, key string) (sshgate.SubjectAccess, error)
	Reachers(name string) ([]sshgate.Reacher, error)
	CommandRules() []store.CommandRule
	SaveCommandRule(ctx context.Context, who sshgate.Actor, r store.CommandRule, ifVersion int64) (store.CommandRule, error)
	DeleteCommandRule(ctx context.Context, who sshgate.Actor, id string) error
	Terminate(ctx context.Context, who sshgate.Actor, id, reason string) error
	Lock(ctx context.Context, who sshgate.Actor, id, reason string) (sshgate.SessionLock, error)
	Unlock(ctx context.Context, who sshgate.Actor, id string) error
}

// GroupMachinesRequest puts machines in a group and takes others out.
type GroupMachinesRequest struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

// EnableRequest switches a rule on or off.
type EnableRequest struct {
	Enabled bool `json:"enabled"`
}

// TerminateRequest ends or locks a session, saying why.
type TerminateRequest struct {
	Reason string `json:"reason"`
}

func bastionRoutes(mux *http.ServeMux, m Machines, actor func(*http.Request) string, decode func(http.ResponseWriter, *http.Request, any) bool) {
	b, ok := m.(Bastion)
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
		case errors.Is(err, sshgate.ErrNoMachine), errors.Is(err, sshgate.ErrNoGroup), errors.Is(err, sshgate.ErrNoRule), errors.Is(err, sshgate.ErrNoSession),
			errors.Is(err, sshgate.ErrNoSubject):
			code = http.StatusNotFound
		case errors.Is(err, sshgate.ErrRuleChanged), errors.Is(err, sshgate.ErrDirectRule), errors.Is(err, sshgate.ErrNotLive):
			code = http.StatusConflict
		case errors.Is(err, store.ErrUnrecorded):
			code, err = http.StatusServiceUnavailable, errUnrecorded
		}
		fail(w, code, err)
	}
	mux.HandleFunc("PATCH /v1/machines/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in sshgate.MachineUpdate
		if !decode(w, r, &in) {
			return
		}
		v, err := b.Update(r.Context(), who(r), r.PathValue("name"), in)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("PUT /v1/machines/{name}/accounts/{account}/login", func(w http.ResponseWriter, r *http.Request) {
		var in sshgate.TelnetLoginInput
		if !decode(w, r, &in) {
			return
		}
		v, err := b.SetTelnetLogin(r.Context(), who(r), r.PathValue("name"), defaultAccount(r.PathValue("account")), in)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/machines/{name}/accounts/{account}/login", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.ClearTelnetLogin(r.Context(), who(r), r.PathValue("name"), defaultAccount(r.PathValue("account")))
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("GET /v1/machines/{name}/access", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Reachers(r.PathValue("name"))
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("GET /v1/machine-groups", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, b.MachineGroups()) })
	mux.HandleFunc("POST /v1/machine-groups", func(w http.ResponseWriter, r *http.Request) {
		var in store.MachineGroup
		if !decode(w, r, &in) {
			return
		}
		v, err := b.SaveMachineGroup(r.Context(), who(r), in)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/machine-groups/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]bool{"ok": true}, b.DeleteMachineGroup(r.Context(), who(r), r.PathValue("id")))
	})
	mux.HandleFunc("POST /v1/machine-groups/{id}/machines", func(w http.ResponseWriter, r *http.Request) {
		var in GroupMachinesRequest
		if !decode(w, r, &in) {
			return
		}
		v, err := b.SetGroupMachines(r.Context(), who(r), r.PathValue("id"), in.Add, in.Remove)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("GET /v1/access-rules", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, b.AccessRules()) })
	mux.HandleFunc("POST /v1/access-rules", func(w http.ResponseWriter, r *http.Request) {
		var in store.AccessRule
		if !decode(w, r, &in) {
			return
		}
		v, err := b.SaveAccessRule(r.Context(), who(r), in, 0)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("PATCH /v1/access-rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in EnableRequest
		if !decode(w, r, &in) {
			return
		}
		rule, err := b.AccessRule(r.PathValue("id"))
		if err != nil {
			answer(w, 0, nil, err)
			return
		}
		rule.Disabled = !in.Enabled
		v, err := b.SaveAccessRule(r.Context(), who(r), rule.AccessRule, rule.Version)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/access-rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]bool{"ok": true}, b.DeleteAccessRule(r.Context(), who(r), r.PathValue("id")))
	})
	mux.HandleFunc("GET /v1/access", func(w http.ResponseWriter, r *http.Request) {
		v, err := b.Access(who(r), r.URL.Query().Get("subject"))
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("GET /v1/command-rules", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, b.CommandRules()) })
	mux.HandleFunc("POST /v1/command-rules", func(w http.ResponseWriter, r *http.Request) {
		var in store.CommandRule
		if !decode(w, r, &in) {
			return
		}
		v, err := b.SaveCommandRule(r.Context(), who(r), in, 0)
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("DELETE /v1/command-rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]bool{"ok": true}, b.DeleteCommandRule(r.Context(), who(r), r.PathValue("id")))
	})
	mux.HandleFunc("POST /v1/sessions/{id}/terminate", func(w http.ResponseWriter, r *http.Request) {
		var in TerminateRequest
		if !decode(w, r, &in) {
			return
		}
		answer(w, http.StatusOK, map[string]bool{"ok": true}, b.Terminate(r.Context(), who(r), r.PathValue("id"), in.Reason))
	})
	mux.HandleFunc("POST /v1/sessions/{id}/lock", func(w http.ResponseWriter, r *http.Request) {
		var in TerminateRequest
		if !decode(w, r, &in) {
			return
		}
		l, err := b.Lock(r.Context(), who(r), r.PathValue("id"), in.Reason)
		answer(w, http.StatusOK, l, err)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/unlock", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]bool{"ok": true}, b.Unlock(r.Context(), who(r), r.PathValue("id")))
	})
}

// UpdateMachine changes a machine's settings.
func (c *Client) UpdateMachine(ctx context.Context, name string, in sshgate.MachineUpdate) (sshgate.MachineView, error) {
	var out sshgate.MachineView
	err := c.do(ctx, http.MethodPatch, "/v1/machines/"+name, in, &out)
	return out, err
}

// SetTelnetLogin keeps the login Beacon signs in to a Telnet device's account with (account "": the
// default one), or changes it.
func (c *Client) SetTelnetLogin(ctx context.Context, machine, account string, in sshgate.TelnetLoginInput) (sshgate.MachineView, error) {
	var out sshgate.MachineView
	err := c.do(ctx, http.MethodPut, loginPath(machine, account), in, &out)
	return out, err
}

// ClearTelnetLogin forgets the login Beacon keeps for a Telnet device's account.
func (c *Client) ClearTelnetLogin(ctx context.Context, machine, account string) (sshgate.MachineView, error) {
	var out sshgate.MachineView
	err := c.do(ctx, http.MethodDelete, loginPath(machine, account), nil, &out)
	return out, err
}

// defaultAccount reads an account in a path: "-" is the machine's default one.
func defaultAccount(a string) string {
	if a == "-" {
		return ""
	}
	return a
}

// loginPath is where a Telnet device's kept login is on the socket; "-" stands for its default account.
func loginPath(machine, account string) string {
	if account == "" {
		account = "-"
	}
	return "/v1/machines/" + url.PathEscape(machine) + "/accounts/" + url.PathEscape(account) + "/login"
}

// MachineReachers lists who reaches a machine.
func (c *Client) MachineReachers(ctx context.Context, name string) ([]sshgate.Reacher, error) {
	var out []sshgate.Reacher
	err := c.do(ctx, http.MethodGet, "/v1/machines/"+name+"/access", nil, &out)
	return out, err
}

// MachineGroups lists the machine groups.
func (c *Client) MachineGroups(ctx context.Context) ([]sshgate.MachineGroupView, error) {
	var out []sshgate.MachineGroupView
	err := c.do(ctx, http.MethodGet, "/v1/machine-groups", nil, &out)
	return out, err
}

// SaveMachineGroup adds (no ID) or changes a machine group.
func (c *Client) SaveMachineGroup(ctx context.Context, g store.MachineGroup) (sshgate.MachineGroupView, error) {
	var out sshgate.MachineGroupView
	err := c.do(ctx, http.MethodPost, "/v1/machine-groups", g, &out)
	return out, err
}

// DeleteMachineGroup removes a machine group.
func (c *Client) DeleteMachineGroup(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/machine-groups/"+url.PathEscape(id), nil, nil)
}

// SetGroupMachines puts machines in a group and takes others out.
func (c *Client) SetGroupMachines(ctx context.Context, id string, add, remove []string) (sshgate.MachineGroupView, error) {
	var out sshgate.MachineGroupView
	err := c.do(ctx, http.MethodPost, "/v1/machine-groups/"+url.PathEscape(id)+"/machines", GroupMachinesRequest{Add: add, Remove: remove}, &out)
	return out, err
}

// AccessRules lists the access rules.
func (c *Client) AccessRules(ctx context.Context) ([]sshgate.AccessRuleView, error) {
	var out []sshgate.AccessRuleView
	err := c.do(ctx, http.MethodGet, "/v1/access-rules", nil, &out)
	return out, err
}

// AddAccessRule adds an access rule.
func (c *Client) AddAccessRule(ctx context.Context, r store.AccessRule) (sshgate.AccessRuleView, error) {
	var out sshgate.AccessRuleView
	err := c.do(ctx, http.MethodPost, "/v1/access-rules", r, &out)
	return out, err
}

// EnableAccessRule switches an access rule on or off.
func (c *Client) EnableAccessRule(ctx context.Context, id string, enabled bool) (sshgate.AccessRuleView, error) {
	var out sshgate.AccessRuleView
	err := c.do(ctx, http.MethodPatch, "/v1/access-rules/"+url.PathEscape(id), EnableRequest{Enabled: enabled}, &out)
	return out, err
}

// DeleteAccessRule removes an access rule.
func (c *Client) DeleteAccessRule(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/access-rules/"+url.PathEscape(id), nil, nil)
}

// Access is what a subject reaches.
func (c *Client) Access(ctx context.Context, subject string) (sshgate.SubjectAccess, error) {
	var out sshgate.SubjectAccess
	err := c.do(ctx, http.MethodGet, "/v1/access?subject="+url.QueryEscape(subject), nil, &out)
	return out, err
}

// CommandRules lists the command rules.
func (c *Client) CommandRules(ctx context.Context) ([]store.CommandRule, error) {
	var out []store.CommandRule
	err := c.do(ctx, http.MethodGet, "/v1/command-rules", nil, &out)
	return out, err
}

// AddCommandRule adds a command rule.
func (c *Client) AddCommandRule(ctx context.Context, r store.CommandRule) (store.CommandRule, error) {
	var out store.CommandRule
	err := c.do(ctx, http.MethodPost, "/v1/command-rules", r, &out)
	return out, err
}

// DeleteCommandRule removes a command rule.
func (c *Client) DeleteCommandRule(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/command-rules/"+url.PathEscape(id), nil, nil)
}

// Terminate ends a live session.
func (c *Client) Terminate(ctx context.Context, id, reason string) error {
	return c.do(ctx, http.MethodPost, "/v1/sessions/"+url.PathEscape(id)+"/terminate", TerminateRequest{Reason: reason}, nil)
}

// Lock locks a live session with a terminal, saying why (reason may be empty), and returns its lock.
func (c *Client) Lock(ctx context.Context, id, reason string) (sshgate.SessionLock, error) {
	var out sshgate.SessionLock
	err := c.do(ctx, http.MethodPost, "/v1/sessions/"+url.PathEscape(id)+"/lock", TerminateRequest{Reason: reason}, &out)
	return out, err
}

// Unlock lets a locked session go on.
func (c *Client) Unlock(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/sessions/"+url.PathEscape(id)+"/unlock", nil, nil)
}
