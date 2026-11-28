package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/config"
)

// Settings is what the admin socket needs from config.Manager.
type Settings interface {
	View() config.SettingsView
	Update(ctx context.Context, actor, via string, in config.SettingsInput) (*config.Config, config.SettingsView, error)
	RulesToken() string
	RotateRulesToken(ctx context.Context, actor, via string) (string, error)
}

// RulesTokenResponse carries the rule engine's bearer token over the local Unix admin socket.
type RulesTokenResponse struct {
	Token string `json:"token"`
}

// SettingsHandler serves /v1/settings and /v1/settings/rules-token on the admin socket.
func SettingsHandler(s Settings) http.Handler {
	mux := http.NewServeMux()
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
		_, view, err := s.Update(r.Context(), cliActor(r), "cli", in)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, config.ErrSettingsConflict) {
				code = http.StatusConflict
			}
			fail(w, code, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
	mux.HandleFunc("GET /v1/settings/rules-token", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, RulesTokenResponse{Token: s.RulesToken()})
	})
	mux.HandleFunc("POST /v1/settings/rules-token", func(w http.ResponseWriter, r *http.Request) {
		tok, err := s.RotateRulesToken(r.Context(), cliActor(r), "cli")
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, RulesTokenResponse{Token: tok})
	})
	return mux
}

// GetSettings fetches the redacted system settings from the running service.
func (c *Client) GetSettings(ctx context.Context) (config.SettingsView, error) {
	var out config.SettingsView
	err := c.do(ctx, http.MethodGet, "/v1/settings", nil, &out)
	return out, err
}

// UpdateSettings updates system settings on the running service.
func (c *Client) UpdateSettings(ctx context.Context, in config.SettingsInput) (config.SettingsView, error) {
	var out config.SettingsView
	err := c.do(ctx, http.MethodPut, "/v1/settings", in, &out)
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
