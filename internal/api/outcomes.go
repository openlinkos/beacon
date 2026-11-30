package api

import (
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
)

// outcomeError answers the errors of reading the history of resolved alerts.
func (s *Server) outcomeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrOutcomeNotFound):
		writeError(w, http.StatusNotFound, "incident.not_found", err.Error())
	case errors.Is(err, bridge.ErrBadInput):
		s.opError(w, err)
	default:
		s.Log.Error("read incident outcomes", "err", err)
		writeError(w, http.StatusInternalServerError, "incident.unavailable", "incident outcomes cannot be read")
	}
}
