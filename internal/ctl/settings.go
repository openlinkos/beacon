package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// Settings is what the admin socket needs from config.Manager.
type Settings interface {
	View() config.SettingsView
	Update(ctx context.Context, actor, via string, in config.SettingsInput) (*config.Config, config.SettingsView, error)
	Chatless() []string
	RulesToken() string
	RotateRulesToken(ctx context.Context, actor, via string, why store.Cause) (string, error)
}

// RulesTokenResponse carries the rule engine's bearer token over the local Unix admin socket.
type RulesTokenResponse struct {
	Token string `json:"token"`
}

// Recipient sets a recipient's IDs in the chats: nil leaves one as it is, "" takes it away.
type Recipient struct {
	OpenID     *string `json:"open_id,omitempty"`
	TelegramID *string `json:"telegram_id,omitempty"`
	SlackID    *string `json:"slack_id,omitempty"`
}

// Recipients are who is notified and may act on alerts in the chat. Chatless says which of their IDs are for a
// chat that is not there yet.
type Recipients struct {
	Recipients []config.OnCaller `json:"recipients"`
	Chatless   []string          `json:"chatless,omitempty"`
}

var (
	errNoRecipient    = errors.New("no such recipient")
	errSameRecipients = errors.New("more than one recipient has this name; change them in the console")
)

// withRecipient is people with the recipient called name changed as r says, or added.
func withRecipient(people []config.OnCaller, name string, r Recipient) ([]config.OnCaller, error) {
	i, err := recipient(people, name)
	switch {
	case errors.Is(err, errNoRecipient):
		i, people = len(people), append(people, config.OnCaller{Name: name})
	case err != nil:
		return nil, err
	}
	p := &people[i]
	for _, id := range []struct {
		given *string
		into  *string
	}{{r.OpenID, &p.OpenID}, {r.TelegramID, &p.TelegramID}, {r.SlackID, &p.SlackID}} {
		if id.given != nil {
			*id.into = strings.TrimSpace(*id.given)
		}
	}
	return people, nil
}

// recipient finds the one called name.
func recipient(people []config.OnCaller, name string) (int, error) {
	named := func(p config.OnCaller) bool { return p.Name == name }
	i := slices.IndexFunc(people, named)
	switch {
	case i < 0:
		return 0, fmt.Errorf("%w: %q", errNoRecipient, name)
	case slices.ContainsFunc(people[i+1:], named):
		return 0, fmt.Errorf("%w: %q", errSameRecipients, name)
	}
	return i, nil
}

// SettingsHandler serves /v1/settings, /v1/settings/recipients and /v1/settings/rules-token on the admin
// socket. announce tells the alert chat of a change, as the API does (bridge.AnnounceSettingsChange).
func SettingsHandler(s Settings, announce func(ctx context.Context, who bridge.Actor, version int64)) http.Handler {
	mux := http.NewServeMux()
	update := func(w http.ResponseWriter, r *http.Request, in config.SettingsInput) (config.SettingsView, bool) {
		who := bridge.Actor{Name: cliActor(r), Via: "cli"}
		_, view, err := s.Update(r.Context(), who.Name, who.Via, in)
		if err != nil {
			code := http.StatusBadRequest
			switch {
			case errors.Is(err, config.ErrSettingsConflict):
				code = http.StatusConflict
			case errors.Is(err, store.ErrUnrecorded):
				code, err = http.StatusServiceUnavailable, errUnrecorded
			}
			fail(w, code, err)
			return view, false
		}
		announce(r.Context(), who, view.Version)
		return view, true
	}
	recipients := func(v config.SettingsView) Recipients {
		return Recipients{Recipients: v.Settings.Feishu.OnCall, Chatless: s.Chatless()}
	}
	// The recipients say who acts on an alert in the chat, so a token does not change them (config.ErrRecipients):
	// the host's root does, who holds the installation. They may come before the chat they are in, or a script
	// could set up neither: the Feishu app is refused without a recipient.
	change := func(w http.ResponseWriter, r *http.Request, what string, to func([]config.OnCaller) ([]config.OnCaller, error)) {
		view := s.View()
		people, err := to(slices.Clone(view.Settings.Feishu.OnCall))
		if err != nil {
			code := http.StatusConflict
			if errors.Is(err, errNoRecipient) {
				code = http.StatusNotFound
			}
			fail(w, code, err)
			return
		}
		if slices.Equal(people, view.Settings.Feishu.OnCall) { // a script run again
			writeJSON(w, http.StatusOK, recipients(view))
			return
		}
		view.Settings.Feishu.OnCall = people
		if v, ok := update(w, r, config.SettingsInput{IfVersion: view.Version, Settings: &view.Settings, Note: what, ChatsLater: true}); ok {
			writeJSON(w, http.StatusOK, recipients(v))
		}
	}
	mux.HandleFunc("GET /v1/settings/recipients", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, recipients(s.View()))
	})
	mux.HandleFunc("PUT /v1/settings/recipients/{name}", func(w http.ResponseWriter, r *http.Request) {
		var in Recipient
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		name := strings.TrimSpace(r.PathValue("name"))
		change(w, r, "recipient "+name, func(people []config.OnCaller) ([]config.OnCaller, error) {
			return withRecipient(people, name, in)
		})
	})
	mux.HandleFunc("DELETE /v1/settings/recipients/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		change(w, r, "without recipient "+name, func(people []config.OnCaller) ([]config.OnCaller, error) {
			i, err := recipient(people, name)
			if err != nil {
				return nil, err
			}
			return slices.Delete(people, i, i+1), nil
		})
	})
	mux.HandleFunc("GET /v1/settings", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.View())
	})
	mux.HandleFunc("PUT /v1/settings", func(w http.ResponseWriter, r *http.Request) {
		var in config.SettingsInput
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		if view, ok := update(w, r, in); ok {
			writeJSON(w, http.StatusOK, view)
		}
	})
	mux.HandleFunc("GET /v1/settings/rules-token", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, RulesTokenResponse{Token: s.RulesToken()})
	})
	mux.HandleFunc("POST /v1/settings/rules-token", func(w http.ResponseWriter, r *http.Request) {
		tok, err := s.RotateRulesToken(r.Context(), cliActor(r), "cli", store.Cause{})
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, RulesTokenResponse{Token: tok})
	})
	return mux
}

// MachineURL is the address machines use, "" while Beacon's own address is not set.
func (c *Client) MachineURL(ctx context.Context) (string, error) {
	var out config.SettingsView
	err := c.do(ctx, http.MethodGet, "/v1/settings", nil, &out)
	return out.Settings.MachineURL(), err
}

// Recipients lists who is notified and may act on alerts in the chat.
func (c *Client) Recipients(ctx context.Context) (Recipients, error) {
	var out Recipients
	err := c.do(ctx, http.MethodGet, "/v1/settings/recipients", nil, &out)
	return out, err
}

// SetRecipient adds a recipient, or changes the one with this name.
func (c *Client) SetRecipient(ctx context.Context, name string, in Recipient) (Recipients, error) {
	var out Recipients
	err := c.do(ctx, http.MethodPut, "/v1/settings/recipients/"+url.PathEscape(name), in, &out)
	return out, err
}

// RemoveRecipient takes a recipient away.
func (c *Client) RemoveRecipient(ctx context.Context, name string) (Recipients, error) {
	var out Recipients
	err := c.do(ctx, http.MethodDelete, "/v1/settings/recipients/"+url.PathEscape(name), nil, &out)
	return out, err
}

// RulesToken reads or rotates the rule engine's bearer token over the admin socket.
func (c *Client) RulesToken(ctx context.Context, rotate bool) (string, error) {
	var out RulesTokenResponse
	method := http.MethodGet
	if rotate {
		method = http.MethodPost
	}
	err := c.do(ctx, method, "/v1/settings/rules-token", nil, &out)
	return out.Token, err
}
