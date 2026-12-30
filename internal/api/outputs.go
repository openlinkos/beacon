package api

import (
	"net/http"
	"strconv"

	"github.com/openlinkos/beacon/internal/store"
)

// What a command printed and what a file transfer changed in the file it wrote, each by its record's number and
// for whoever may see its session's detail.

func init() { Routes = append(Routes, outputRoutes...) }

var outputRoutes = []string{"GET /api/v1/commands/{seq}/output", "GET /api/v1/file-transfers/{id}/diff"}

func (s *Server) registerOutputs(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/commands/{seq}/output", s.withPrincipal("sessions:read|machines:ssh|kubernetes:access", s.commandOutput))
	mux.Handle("GET /api/v1/file-transfers/{id}/diff", s.withPrincipal("sessions:read|machines:ssh", s.transferDiff))
}

// commandOutput reads a page of one command record's output: stream (stdout or stderr, of a command),
// offset and limit in characters.
func (s *Server) commandOutput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil || seq == 0 {
		writeError(w, http.StatusNotFound, "command.not_found", "no command record with this sequence number")
		return
	}
	q := r.URL.Query()
	offset, limit := 0, 0
	for name, into := range map[string]*int{"offset": &offset, "limit": &limit} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				writeError(w, http.StatusBadRequest, "bad_input", "offset and limit are whole numbers of characters")
				return
			}
			*into = n
		}
	}
	out, err := s.SSH.CommandOutputFor(r.Context(), p, seq, q.Get("stream"), offset, limit)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// transferDiff reads what a file transfer kept of the file it wrote: its hashes and its diff.
func (s *Server) transferDiff(w http.ResponseWriter, r *http.Request, p store.Principal) {
	seq, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || seq == 0 {
		writeError(w, http.StatusNotFound, "transfer.not_found", "no file transfer with this id")
		return
	}
	out, err := s.SSH.TransferDiffFor(r.Context(), p, seq)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
