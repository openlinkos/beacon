package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/overview"
	"github.com/openlinkos/beacon/internal/store"
)

// The console's overview: how things went over the last day, week or month, and what needs handling
// (package overview).

func init() { Routes = append(Routes, "GET /api/v1/overview") }

func (s *Server) registerOverview(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/overview", s.withPrincipal("", s.getOverview))
}

// Overview is the overview of the last days (1, 7 or 30) as p may read it: what the route and MCP's
// get_overview answer. via is api or mcp.
func (s *Server) Overview(ctx context.Context, p store.Principal, via string, days int) (overview.Overview, error) {
	svc := overview.Service{Bridge: s.Bridge, Store: s.Auth.Store, Gate: s.SSH, Monitors: s.Monitors, Channels: s.Channels, Inputs: s.openInputs, AccessRequests: s.openAccess}
	return svc.Overview(ctx, p, via, days)
}

func (s *Server) getOverview(w http.ResponseWriter, r *http.Request, p store.Principal) {
	days := 1
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "days is 1, 7 or 30")
			return
		}
		days = n
	}
	out, err := s.Overview(r.Context(), p, viaOf(r), days)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, out)
	case errors.Is(err, bridge.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", "days is 1, 7 or 30")
	default:
		s.opError(w, err)
	}
}
