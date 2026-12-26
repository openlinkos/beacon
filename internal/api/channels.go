package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/store"
)

// The notification channels' routes: list them with the providers and their fields, add, read, change
// and remove one, send a test through it or through its form before it is saved, and preview its
// message templates. Their secrets are written, never read back: a channel says which of its secrets
// are set, to people and agents alike. Changing channels takes config:write, and who administers for one
// whose buttons are pressed at another server than the chat's own (channels.ErrPresses).

var channelRoutes = []string{
	"GET /api/v1/notification-channels", "POST /api/v1/notification-channels",
	"GET /api/v1/notification-channels/{id}", "PUT /api/v1/notification-channels/{id}", "DELETE /api/v1/notification-channels/{id}",
	"POST /api/v1/notification-channels/{id}/test", "POST /api/v1/notification-channels/test", "POST /api/v1/notification-channels/preview",
}

func init() { Routes = append(Routes, channelRoutes...) }

func (s *Server) registerChannels(mux *http.ServeMux) {
	if s.Channels == nil {
		return
	}
	mux.Handle("GET /api/v1/notification-channels", s.with(monitorRead, s.listChannels))
	mux.Handle("POST /api/v1/notification-channels", s.withChannelActor(s.createChannel))
	mux.Handle("GET /api/v1/notification-channels/{id}", s.with(monitorRead, s.getChannel))
	mux.Handle("PUT /api/v1/notification-channels/{id}", s.withChannelActor(s.putChannel))
	mux.Handle("DELETE /api/v1/notification-channels/{id}", s.withChannelActor(s.deleteChannel))
	mux.Handle("POST /api/v1/notification-channels/{id}/test", s.withChannelActor(s.testChannel))
	mux.Handle("POST /api/v1/notification-channels/test", s.withChannelActor(s.testChannelForm))
	mux.Handle("POST /api/v1/notification-channels/preview", s.withChannelActor(s.previewChannel))
}

// previewChannel shows what a title and body template make of a firing and a recovery, from sample
// values, as the channel's form shows it before saving.
func (s *Server) previewChannel(w http.ResponseWriter, r *http.Request, _ channels.Actor) {
	var in struct {
		TitleTemplate string `json:"title_template"`
		BodyTemplate  string `json:"body_template"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.Channels.Preview(in.TitleTemplate, in.BodyTemplate)
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) withChannelActor(h func(w http.ResponseWriter, r *http.Request, who channels.Actor)) http.Handler {
	return s.withPrincipal("config:write", func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		b, ok := s.actorFor(w, r, p)
		if !ok {
			return
		}
		h(w, r, channels.Actor{Name: b.Name, Via: b.Via, Run: b.Run, Reason: b.Reason, Administers: p.Administers()})
	})
}

func (s *Server) channelError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, channels.ErrNotApplied) && !errors.Is(err, store.ErrUnrecorded): // no refusal: it is saved
		writeError(w, http.StatusConflict, "config.conflict", err.Error())
	case errors.Is(err, channels.ErrNotFound):
		writeError(w, http.StatusNotFound, "channel.not_found", err.Error())
	case errors.Is(err, channels.ErrExists):
		writeError(w, http.StatusConflict, "channel.exists", err.Error())
	case errors.Is(err, channels.ErrChanged):
		writeError(w, http.StatusConflict, "channel.changed", err.Error())
	case errors.Is(err, channels.ErrPresses):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, channels.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	default:
		s.monitorError(w, err)
	}
}

func (s *Server) listChannels(w http.ResponseWriter, _ *http.Request, _ bridge.Actor) {
	unheard := s.Channels.Unheard()
	if unheard == nil {
		unheard = []channels.Unheard{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": s.Channels.List(), "providers": channels.Providers, "types": channels.Types, "timezone": s.Channels.Zone(),
		"unheard": unheard, "needs_recipients": s.Channels.NeedsRecipients()})
}

func (s *Server) getChannel(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	v, err := s.Channels.Get(r.PathValue("id"))
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) createChannel(w http.ResponseWriter, r *http.Request, who channels.Actor) {
	var in channels.Input
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.Channels.Save(r.Context(), who, in, false)
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) putChannel(w http.ResponseWriter, r *http.Request, who channels.Actor) {
	var in channels.Input
	if !readJSON(w, r, &in) || !goodVersion(w, in.IfVersion) {
		return
	}
	if in.ID != "" && in.ID != r.PathValue("id") {
		writeError(w, http.StatusBadRequest, "bad_input", "the channel's id is the path's")
		return
	}
	in.ID = r.PathValue("id")
	v, err := s.Channels.Save(r.Context(), who, in, true)
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) deleteChannel(w http.ResponseWriter, r *http.Request, who channels.Actor) {
	warning, err := s.Channels.Delete(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.channelError(w, err)
		return
	}
	if warning != "" {
		writeJSON(w, http.StatusOK, map[string]string{"warning": warning})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testChannel(w http.ResponseWriter, r *http.Request, who channels.Actor) {
	res, err := s.Channels.Test(r.Context(), who, r.PathValue("id"))
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// testChannelForm sends a test with a channel's form before it is saved: a new channel's, or with id a
// saved one's, whose secrets fill those the form leaves empty.
func (s *Server) testChannelForm(w http.ResponseWriter, r *http.Request, who channels.Actor) {
	var in channels.Input
	if !readJSON(w, r, &in) {
		return
	}
	res, err := s.Channels.TestForm(r.Context(), who, in)
	if err != nil {
		s.channelError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
