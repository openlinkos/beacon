package api

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The security events of machines (package secevents): one list, which nothing else repeats. An alert links
// to its events by the filters (machine, alert, from). The exceptions of the detections are settings
// (security.trusted_sources, security.ignore_processes, security.allowed_ports in the section security, and
// own_alerts_off in alerting), changed and kept with the settings' versions.

func init() { Routes = append(Routes, "GET /api/v1/security-events") }

func (s *Server) registerSecurityEvents(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/security-events", s.withPrincipal("sessions:read|machines:ssh", s.securityEvents))
}

var securityEventKinds = []string{targets.EventLogin, targets.EventProcess, targets.EventPort, targets.EventFile}

// securityEvents lists the events of the machines the caller may use, as the command records are narrowed
// (store.RecordScope): an owner and an auditor see every machine's, anyone else those of the machines they
// cover, of each since it was added.
func (s *Server) securityEvents(w http.ResponseWriter, r *http.Request, p store.Principal) {
	q := r.URL.Query()
	f := secevents.Filter{Machine: q.Get("machine"), Kind: q.Get("kind"), Alert: q.Get("alert"), Text: q.Get("q"), Limit: 50}
	if f.Kind != "" && !slices.Contains(securityEventKinds, f.Kind) {
		writeError(w, http.StatusBadRequest, "bad_input", "kind is login, process, port or file")
		return
	}
	if f.Alert != "" && !slices.Contains(secevents.Alerts, f.Alert) {
		writeError(w, http.StatusBadRequest, "bad_input", "alert is UnexpectedLogin, LoginBruteForce, SuspiciousProcess, ListeningPortOpened or WatchedFileChanged")
		return
	}
	for name, into := range map[string]*int{"limit": &f.Limit, "offset": &f.Offset} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || name == "limit" && (n < 1 || n > 1000) {
				writeError(w, http.StatusBadRequest, "bad_input", "limit is 1 to 1000 and offset 0 or more")
				return
			}
			*into = n
		}
	}
	if !readTimes(w, q, &f.From, &f.To) {
		return
	}
	if s.Security == nil {
		writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the security events cannot be read on this instance")
		return
	}
	scope, ok := s.Auth.Store.RecordScope(p)
	if !ok {
		scope = &store.RecordScope{Machines: []string{}}
	}
	page, err := s.Security.List(scope, f)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the security events cannot be read")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		secevents.Page
		Untrusted bridge.Untrusted `json:"untrusted"`
	}{page, bridge.UntrustedFields(secevents.UntrustedFields...)})
}
