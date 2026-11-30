package web

import (
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/status"
)

// What the console shows of the status pages: their titles and states. The pages themselves are public
// (status.go); people edit them through the REST API.

// pageRef is a link with its label.
type pageRef struct{ Label, Href string }

// pageState is a status page's state in the console's words, and its tone.
func (s *Server) pageState(state string) (string, string) {
	switch state {
	case status.Operational:
		return s.t("Operational"), "success"
	case status.Degraded:
		return s.t("Partial outage"), "warning"
	case status.Down:
		return s.t("Outage"), "danger"
	case status.Maintenance:
		return s.t("Under maintenance"), "info"
	}
	return s.t("No data"), ""
}

func (s *Server) pageTitle(p catalog.StatusPage) string {
	if t := p.Title.In(string(s.Lang)); t != "" {
		return t
	}
	return p.Name
}
