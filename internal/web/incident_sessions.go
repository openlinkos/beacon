package web

import (
	"github.com/openlinkos/beacon/internal/bridge"
)

// incidentSessions are the sessions on the alert's machines and by the agents that acted on it, with a
// line that counts them.
func (s *Server) incidentSessions(ev bridge.Evidence, a access) ([]sessionRow, string) {
	views := ev.Done.Sessions
	rows := s.sessions(views, a)
	if len(rows) == 0 {
		return rows, ""
	}
	machines, commands := map[string]bool{}, 0
	for i, v := range views {
		machines[v.Machine] = true
		switch v.Kind {
		case "shell":
			commands += max(v.Commands, len(rows[len(rows)-1-i].Commands))
		case "exec", "file":
			commands++
		}
	}
	return rows, s.t("%d sessions on %d machines, %d commands", len(rows), len(machines), commands)
}
