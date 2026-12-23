package channels

import (
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
)

// A channel is told which alert joined a group, and a rise says what raised it when another alert did.
func TestAlertAddedWords(t *testing.T) {
	s, _, _ := newService(t, nil, nil)
	tr := bridge.Transition{Event: bridge.EventAlertAdded, Group: "g1", Episode: "e1", Severity: "critical", Was: "warning", Title: "HostDown", Added: "db-1 is down"}
	m := s.message(tr)
	if m.Title != "[Alert added] HostDown" || m.Text != "Critical · New: db-1 is down" || m.Was != "" {
		t.Errorf("%+v", m)
	}
	if remindsOfOpen(m) {
		t.Error("it calls people again, in an incident of its own")
	}
	if w := statusWord(i18n.EN, tr.Event); w != "Alert added" {
		t.Errorf("status %q", w)
	}
	tr.Event = bridge.EventSeverityRaised
	if m := s.message(tr); m.Text != "Warning to Critical · New: db-1 is down" || m.Was != "warning" {
		t.Errorf("%+v", m)
	}
	tr.Event = bridge.EventAckEnded
	if m := s.message(tr); m.Title != "[Still firing] HostDown" || !strings.HasPrefix(m.Text, "Acknowledgement ended · Critical since ") || remindsOfOpen(m) {
		t.Errorf("%+v", m)
	}
	tr.Event = bridge.EventFiring
	if m := s.message(tr); strings.Contains(m.Text, "New") {
		t.Errorf("all of a new alert is new: %+v", m)
	}
}
