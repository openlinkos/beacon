package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/matcher"
	"github.com/openlinkos/beacon/internal/store"
)

// Silences is the bridge as the socket serves it for `beacon silence …`: the methods the API and
// MCP call, so that a silence made on the command line is audited and echoed like theirs.
type Silences interface {
	Silence(ctx context.Context, id string, d time.Duration, who bridge.Actor, comment string) (bridge.GroupView, error)
	SilenceLabels(ctx context.Context, labels map[string]string, d time.Duration, who bridge.Actor, comment string) (alertmanager.Silence, error)
	SilenceMatchers(ctx context.Context, in bridge.SilenceInput, who bridge.Actor) (alertmanager.Silence, error)
	ExpireSilence(ctx context.Context, id string, who bridge.Actor) error
	Silences(ctx context.Context) ([]alertmanager.Silence, error)
}

// SilenceRequest creates a silence for one firing alert group (Alert, its id), for every alert that matches
// all of Match (matchers as texts, with =, !=, =~ or !~, as the API takes them) or, as a command line of
// before sends it, for every alert whose labels equal all of Matchers; one of the three. Duration is like
// 4h; with Alert at most 24h, or "resolved": until the alert resolves. Comment says why.
type SilenceRequest struct {
	Alert    string            `json:"alert,omitempty"`
	Match    []string          `json:"match,omitempty"`
	Matchers map[string]string `json:"matchers,omitempty"`
	Duration string            `json:"duration"`
	Comment  string            `json:"comment"`
}

// SilenceResponse is the silence made and, when it was made for one alert group, that group.
type SilenceResponse struct {
	Silence alertmanager.Silence `json:"silence"`
	Group   *bridge.GroupView    `json:"group,omitempty"`
}

// SilenceHandler serves the silences' routes under /v1/silences, beside Handler.
func SilenceHandler(s Silences) http.Handler {
	mux := http.NewServeMux()
	who := func(r *http.Request) bridge.Actor { return bridge.Actor{Name: cliActor(r), Via: "cli"} }
	bridgeFail := func(w http.ResponseWriter, err error) {
		code := http.StatusInternalServerError
		switch {
		case errors.Is(err, bridge.ErrNotFound), errors.Is(err, store.ErrNotFound):
			code = http.StatusNotFound
		case errors.Is(err, bridge.ErrNotFiring):
			code = http.StatusConflict
		case errors.Is(err, bridge.ErrBadInput):
			code = http.StatusBadRequest
		}
		fail(w, code, err)
	}
	mux.HandleFunc("GET /v1/silences", func(w http.ResponseWriter, r *http.Request) {
		list, err := s.Silences(r.Context())
		if err != nil {
			bridgeFail(w, err)
			return
		}
		if list == nil {
			list = []alertmanager.Silence{}
		}
		writeJSON(w, http.StatusOK, list)
	})
	mux.HandleFunc("POST /v1/silences", func(w http.ResponseWriter, r *http.Request) {
		var in SilenceRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
		given := 0
		for _, is := range []bool{in.Alert != "", len(in.Match) > 0, len(in.Matchers) > 0} {
			if is {
				given++
			}
		}
		if given != 1 {
			fail(w, http.StatusBadRequest, errors.New("give either an alert group's id or matchers"))
			return
		}
		if in.Alert == "" {
			d, err := time.ParseDuration(in.Duration)
			if err != nil || d <= 0 {
				fail(w, http.StatusBadRequest, errors.New("duration is like 30m or 4h"))
				return
			}
			var sil alertmanager.Silence
			if len(in.Match) > 0 {
				ms, perr := matcher.ParseAll(in.Match)
				if perr != nil {
					fail(w, http.StatusBadRequest, perr)
					return
				}
				sil, err = s.SilenceMatchers(r.Context(), bridge.SilenceInput{Matchers: ms, Duration: d, Comment: in.Comment}, who(r))
			} else {
				sil, err = s.SilenceLabels(r.Context(), in.Matchers, d, who(r), in.Comment)
			}
			if err != nil {
				bridgeFail(w, err)
				return
			}
			writeJSON(w, http.StatusCreated, SilenceResponse{Silence: sil})
			return
		}
		d, err := bridge.SilenceTime(in.Duration)
		if err != nil {
			bridgeFail(w, err)
			return
		}
		g, err := s.Silence(r.Context(), in.Alert, d, who(r), in.Comment)
		if err != nil {
			bridgeFail(w, err)
			return
		}
		out := SilenceResponse{Group: &g}
		if g.Silence != nil {
			out.Silence = alertmanager.Silence{ID: g.Silence.ID, EndsAt: g.Silence.Until, CreatedBy: g.Silence.By, Comment: in.Comment}
			if g.Silence.UntilResolved {
				out.Silence.UntilResolved = g.ID
			}
			if list, err := s.Silences(r.Context()); err == nil {
				for _, x := range list {
					if x.ID == g.Silence.ID {
						out.Silence = x
					}
				}
			}
		}
		writeJSON(w, http.StatusCreated, out)
	})
	mux.HandleFunc("DELETE /v1/silences/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.ExpireSilence(r.Context(), r.PathValue("id"), who(r)); err != nil {
			bridgeFail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// CreateSilence silences an alert group or every alert matching the request's matchers.
func (c *Client) CreateSilence(ctx context.Context, in SilenceRequest) (SilenceResponse, error) {
	var out SilenceResponse
	err := c.do(ctx, http.MethodPost, "/v1/silences", in, &out)
	return out, err
}

// ListSilences lists the silences, active and pending first as the bridge sorts them.
func (c *Client) ListSilences(ctx context.Context) ([]alertmanager.Silence, error) {
	var out []alertmanager.Silence
	err := c.do(ctx, http.MethodGet, "/v1/silences", nil, &out)
	return out, err
}

// ExpireSilence ends a silence now.
func (c *Client) ExpireSilence(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/silences/"+urlQuery(id), nil, nil)
}
