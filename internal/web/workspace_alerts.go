package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
)

// alertsDrill is the alert drill as the alerts page shows it: whether one is running and until when,
// and whether the viewer may start or end one (an owner, as POST /drill requires).
type alertsDrill struct {
	Active   bool   `json:"active"`
	Ends     string `json:"ends,omitempty"`
	CanStart bool   `json:"canStart"`
}

func (s *Server) alertsDrill(v *viewer) alertsDrill {
	d := alertsDrill{CanStart: v.owner() && v.has("accounts:write")}
	if until := s.Store.Time(ctl.DrillKey); until.After(s.now()) {
		d.Active, d.Ends = true, s.clock(until)
	}
	return d
}

// incidentRecordHref is the incident record of an alert's current episode, once it has resolved and
// been kept in the incident history; empty while it is still open or when nothing was kept.
func (s *Server) incidentRecordHref(id string, g bridge.GroupView) string {
	if g.Status != "resolved" || g.Episode == "" {
		return ""
	}
	record, err := s.Bridge.ArchivedIncidentID(id, g.Episode)
	if err != nil || record == "" {
		return ""
	}
	return "/workspace/incidents/" + url.PathEscape(record)
}

// queueLink is the overview's "needs attention" heading link: the list that holds what is listed when it
// is all of one kind (alerts, monitors, probe locations or machines), and none when the items are of
// several kinds, each of which links to where it is handled.
func (s *Server) queueLink(items []attentionItem) *pageRef {
	list := func(kind string) pageRef {
		switch kind {
		case "alert", "hook":
			return pageRef{Label: s.t("View alerts"), Href: "/workspace/alerts"}
		case "service":
			return pageRef{Label: s.t("View monitors"), Href: "/workspace/monitors"}
		case "location":
			return pageRef{Label: s.t("View probe locations"), Href: "/workspace/locations"}
		default: // a machine, or the SSH channel
			return pageRef{Label: s.t("View machines"), Href: "/workspace/machines"}
		}
	}
	if len(items) == 0 {
		return nil
	}
	first := list(items[0].kind)
	for _, it := range items[1:] {
		if list(it.kind) != first {
			return nil
		}
	}
	return &first
}

// silenceChoices are what a new silence can match, as the silences page offers them: the services
// Beacon monitors or has alerted on, and the alert names it has seen.
type silenceChoices struct {
	CanCreate  bool     `json:"canCreate"`
	Services   []string `json:"services"`
	AlertNames []string `json:"alertNames"`
}

func (s *Server) silenceChoices(v *viewer) silenceChoices {
	c := silenceChoices{CanCreate: v.has("alerts:write"), Services: []string{}, AlertNames: []string{}}
	c.Services = append(c.Services, s.serviceConfig().names...)
	for _, g := range s.Bridge.Groups(false) {
		if g.Service != "" {
			c.Services = append(c.Services, g.Service)
		}
		if name := g.Labels["alertname"]; name != "" {
			c.AlertNames = append(c.AlertNames, name)
		}
	}
	slices.Sort(c.Services)
	slices.Sort(c.AlertNames)
	c.Services, c.AlertNames = slices.Compact(c.Services), slices.Compact(c.AlertNames)
	return c
}

// workspaceCreateSilence silences what matches a service or an alert name for up to 24 hours, with a
// reason, as `beacon silence create` does; the bridge records it in the audit log and says so in chat.
func (s *Server) workspaceCreateSilence(w http.ResponseWriter, r *http.Request, v *viewer) {
	var in struct {
		Service   string `json:"service"`
		Alertname string `json:"alertname"`
		Duration  string `json:"duration"`
		Comment   string `json:"comment"`
	}
	if !readWorkspaceJSON(w, r, &in) {
		return
	}
	labels := map[string]string{}
	if svc := strings.TrimSpace(in.Service); svc != "" {
		labels["service"] = svc
	}
	if name := strings.TrimSpace(in.Alertname); name != "" {
		labels["alertname"] = name
	}
	d, err := time.ParseDuration(strings.TrimSpace(in.Duration))
	if err != nil || d <= 0 || d > 24*time.Hour || len(labels) == 0 || strings.TrimSpace(in.Comment) == "" {
		workspaceError(w, http.StatusBadRequest, "bad_input", "a service or an alert name, a duration (up to 24h) and a reason are required")
		return
	}
	sil, err := s.Bridge.SilenceLabels(r.Context(), labels, d, v.actor(), in.Comment)
	if err != nil {
		s.workspaceOperationError(w, err)
		return
	}
	workspaceJSON(w, http.StatusCreated, map[string]string{"id": sil.ID})
}
