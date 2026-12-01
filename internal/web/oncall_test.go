package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

func alertResponse(t *testing.T, a answer) string {
	t.Helper()
	_, body, found := strings.Cut(a.body, `aria-labelledby="alert-response">`)
	if a.code != http.StatusOK || !found {
		t.Fatalf("the alert response was missing from the page with status %d", a.code)
	}
	body, _, _ = strings.Cut(body, "</section>")
	return body
}

func TestAlertResponseKeepsNotificationAndOwnershipSeparate(t *testing.T) {
	e := newEnv(t, i18n.EN)
	e.owner()
	e.invite("duty", "oncall")
	path := link.AlertPath(e.id)
	g, _ := e.st.Group(e.id)
	g.Agents[0].Status = "failed"
	g.Agents[0].Error = "HTTP 503"
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	response := alertResponse(t, e.shared(path))
	for _, want := range []string{
		"Awaiting human acknowledgement", "Notification accepted by the group bot",
		`class="ol-status ol-status-danger" href="#timeline"><span class="ol-dot" aria-hidden="true"></span>Agent hook delivery failed.`,
	} {
		if !strings.Contains(response, want) {
			t.Errorf("the response lacks %q", want)
		}
	}
	actor := bridge.ActorOf(store.Principal{User: "duty", Agent: "responder"}, "mcp")
	if _, err := e.b.Ack(context.Background(), e.id, actor, "Agent acknowledgement note"); err != nil {
		t.Fatal(err)
	}
	response = alertResponse(t, e.shared(path))
	if !strings.Contains(response, "Awaiting a person. Agent acknowledgement") ||
		strings.Contains(response, "Acknowledgement note") || strings.Contains(response, "New escalations are paused") {
		t.Fatal("an Agent acknowledgement implied a human handover or paused escalation")
	}

	note := strings.Repeat("Check the upstream. ", 15) + hostile
	if _, err := e.b.Ack(context.Background(), e.id, bridge.ActorOf(store.Principal{User: "duty"}, "console"), note); err != nil {
		t.Fatalf("could not acknowledge the alert: %v", err)
	}
	response = alertResponse(t, e.shared(path))
	if !strings.Contains(response, "Read full acknowledgement note") || !strings.Contains(response, "&lt;script&gt;alert(1)&lt;/script&gt;") ||
		strings.Contains(response, hostile) {
		t.Fatal("the current handover does not expose its full text safely")
	}
	if _, err := e.b.Silence(context.Background(), e.id, time.Hour, bridge.Actor{Name: "duty", Via: "console", Key: "user:duty"}, "known outage"); err != nil {
		t.Fatal(err)
	}
	response = alertResponse(t, e.shared(path))
	if !strings.Contains(response, "Silenced until 2026-11-02 11:00:00 by duty") || strings.Contains(response, "New escalations are paused") {
		t.Fatal("the response did not show the active silence")
	}
	g, _ = e.st.Group(e.id)
	g.Status, g.ResolvedAt = "resolved", e.now
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	response = alertResponse(t, e.shared(path))
	if strings.Contains(response, "Acknowledgement note") || strings.Contains(response, "Agent hook delivery failed.") {
		t.Fatal("a resolved alert showed handover or wake delivery as current")
	}
}

func TestPushoverResponseKeepsCancellationAndDeviceAcknowledgementSeparate(t *testing.T) {
	e := newEnv(t, i18n.EN)
	phone := e.now.Add(-time.Minute)
	person := &store.Ack{Via: "console", By: "duty", Kind: "person", At: e.now}
	device := &store.Ack{Via: "pushover", By: "test-device", Kind: "person", At: e.now}
	stamp := bridge.Event{At: e.now, Kind: "acknowledged", Via: "pushover", By: device.By, Type: device.Kind}
	for _, tc := range []struct {
		name, status, cancel, label string
		ack                         *store.Ack
		prior                       []bridge.Event
		pending                     bool
	}{
		{name: "accepted still waiting", status: "firing"},
		{name: "pending after claim", status: "firing", cancel: "pending", label: "Pushover cancellation pending. The earlier page may still repeat.", ack: person, pending: true},
		{name: "pending after recovery", status: "resolved", cancel: "pending", label: "Pushover cancellation pending. The earlier page may still repeat.", pending: true},
		{name: "provider confirmed", status: "resolved", cancel: "confirmed", label: "Pushover confirmed cancellation of the page."},
		{name: "expired", status: "resolved", cancel: "expired", label: "The retry window for the Pushover page has ended."},
		{name: "legacy destination unverified", status: "firing", cancel: "unconfirmed", label: "Pushover cancellation could not be verified.", ack: person},
		{name: "legacy cancellation not observed", status: "firing", label: "No cancellation result is recorded for the Pushover page.", ack: person},
		{name: "legacy recovery not observed", status: "resolved", label: "No cancellation result is recorded for the Pushover page."},
		{name: "device responded", status: "firing", ack: device},
		{name: "took over after device responded", status: "firing", ack: person, prior: []bridge.Event{stamp}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := bridge.GroupView{Status: tc.status, Pushed: &phone, Ack: tc.ack, PushoverCancellation: tc.cancel}
			if text, pending := e.srv.pushoverCancellation(g, bridge.Timeline{Events: tc.prior}); text != tc.label || pending != tc.pending {
				t.Fatalf("cancellation %q (%t), want %q (%t)", text, pending, tc.label, tc.pending)
			}
		})
	}
	accepted := bridge.Event{At: phone, Kind: "pushover", Via: "pushover", Result: "ok"}
	failed := bridge.Event{At: e.now, Kind: "notification", Via: "pushover", Event: "cancel", Result: "failed"}
	completed := bridge.Event{At: e.now, Kind: "notification", Via: "pushover", Event: "cancel", Result: "ok"}
	tl := bridge.Timeline{Events: []bridge.Event{accepted, stamp, failed, completed}}
	if text, failed := e.srv.peopleDelivery(tl); text != "Notification accepted by Pushover" || failed {
		t.Fatalf("cancellation history changed provider acceptance: %q, %t", text, failed)
	}
	rows := e.srv.events(tl, access{}, e.srv.labels(), "", true)
	for i, want := range []string{"Pushover accepted the page", "Pushover reported a device acknowledgement",
		"Pushover cancellation attempt failed", "Pushover confirmed page cancellation"} {
		if rows[i].Text != want || strings.Contains(rows[i].Detail, device.By) {
			t.Fatalf("event %d: %+v", i, rows[i])
		}
	}
}

func TestAlertTimelineDistinguishesAgentExecutionFromHookAcceptance(t *testing.T) {
	e := newEnv(t, i18n.EN)
	zero, one := 0, 1
	tl := bridge.Timeline{Events: []bridge.Event{
		{Kind: "agent", Event: "firing", By: "legacy-hook", Result: "ok", ID: "unreported", At: e.now},
		{Kind: "agent", Event: "firing", By: "responder", Result: "ok", ID: "firing-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "responder", Result: "running", ID: "firing-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "responder", Result: "failed", ID: "firing-call", Exit: &one, At: e.now},
		{Kind: "agent_run", Event: "firing", By: "other", Result: "timed_out", ID: "other-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "secondary", Result: "not_started", ID: "secondary-call", At: e.now},
		{Kind: "agent_run", Event: "resolved", By: "responder", Result: "succeeded", ID: "recovery-call", Exit: &zero, At: e.now},
	}}
	rows := e.srv.events(tl, access{}, e.srv.labels(), "", true)
	want := []struct{ title, detail string }{
		{"Alert delivered to hook legacy-hook", "No Agent program report recorded."},
		{"Alert delivered to hook responder", ""},
		{"Agent program for the alert trigger (responder)", "Running"},
		{"Agent program for the alert trigger (responder)", "Failed (exit 1)"},
		{"Agent program for the alert trigger (other)", "Timed out"},
		{"Agent program for the alert trigger (secondary)", "Did not start"},
		{"Agent program for the recovery notice (responder)", "Completed (exit 0)"},
	}
	for i, row := range rows {
		if row.Text != want[i].title || row.Detail != want[i].detail {
			t.Errorf("timeline row %d shows %q and %q", i, row.Text, row.Detail)
		}
	}
	if rows[2].Anchor == "" || rows[3].Anchor == "" || rows[2].Anchor == rows[3].Anchor {
		t.Error("reports for the same delivery need distinct destinations")
	}
}

func TestAlertResponseShowsAgentProgramWithoutChangingIncidentStatus(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, err := e.b.Group(e.id)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := e.b.Evidence(context.Background(), e.id, "")
	if err != nil {
		t.Fatal(err)
	}
	tl, err := e.b.Timeline(context.Background(), e.id, "")
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	tl.Events = append(tl.Events, bridge.Event{Kind: "agent_run", Event: "firing", By: "oncall", Result: "succeeded", ID: "d1", Exit: &zero, At: e.now})
	req := httptest.NewRequest(http.MethodGet, link.AlertPath(e.id), nil)
	render := func() answer {
		t.Helper()
		w := httptest.NewRecorder()
		e.srv.render(w, alertTmpl, e.srv.alertPage(req, ev, tl, g, access{}))
		return answer{code: w.Code, body: w.Body.String()}
	}
	a := render()
	response := alertResponse(t, a)
	for _, want := range []string{"Awaiting human acknowledgement", "A hook accepted the alert.", "Agent program for the alert trigger (oncall)",
		"Completed", "exit 0", `href="#agent-run-d1-succeeded"`} {
		if !strings.Contains(response, want) {
			t.Errorf("the response lacks %q", want)
		}
	}
	if !strings.Contains(a.body, `id="agent-run-d1-succeeded" tabindex="-1"`) ||
		!strings.Contains(a.body, `<span class="ol-badge ol-badge-danger">Firing</span>`) ||
		strings.Contains(response, "No Agent program report recorded.") {
		t.Fatal("a completed program did not link to its report or altered the firing alert")
	}

	// A recovery hook can be accepted while its execution has yet to report.
	g.Status = "resolved"
	ev.Alert.Status = "resolved"
	tl.Events = append(tl.Events, bridge.Event{Kind: "agent", Event: "resolved", By: "oncall", Result: "ok", ID: "recovery", At: e.now})
	response = alertResponse(t, render())
	if !strings.Contains(response, "A hook accepted the recovery notice.") || !strings.Contains(response, "No Agent program report recorded.") ||
		strings.Contains(response, "Completed") {
		t.Fatal("the earlier run appeared as the recovery program's result")
	}
	tl.Events = append(tl.Events, bridge.Event{Kind: "agent_run", Event: "resolved", By: "oncall", Result: "not_started", ID: "recovery", At: e.now})
	response = alertResponse(t, render())
	if !strings.Contains(response, "Agent program for the recovery notice (oncall)") || !strings.Contains(response, "Did not start") ||
		strings.Contains(response, "No Agent program report recorded.") || strings.Contains(response, "exit 0") {
		t.Fatal("the recovery report was omitted or acquired an exit code from an earlier run")
	}
}

func TestAlertSeparatesPassingOnDemandCheckFromRuleRecovery(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, ok := e.st.Group(e.id)
	if !ok {
		t.Fatal("the fixture alert was missing")
	}
	g.ProbeRuns = []store.ProbeRun{
		{ID: "passed", At: e.now, Results: []store.ProbeObservation{{Location: "edge-1", Status: "ok"}, {Location: "edge-2", Status: "ok"}}},
		{ID: "failed", At: e.now, Results: []store.ProbeObservation{{Location: "edge-1", Status: "ok"}, {Location: "edge-2", Status: "failed"}}},
		{ID: "missing", At: e.now, Results: []store.ProbeObservation{{Location: "edge-1", Status: "ok"}, {Location: "edge-2", Status: "missing"}}},
		{ID: "empty", At: e.now},
	}
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	path := e.link(link.AlertPath(e.id))
	const hint = "The monitoring rule still reports this alert as firing."
	viewer := e.browser()
	passed := viewer.get(path + "&probe=passed")
	if passed.code != http.StatusOK || strings.Count(passed.body, hint) != 1 ||
		!strings.Contains(passed.body, `id="probe-passed" aria-describedby="probe-passed-recovery"`) ||
		!strings.Contains(passed.body, `id="probe-passed-recovery">`+hint) {
		t.Fatal("selected, passing check lacks its recovery context")
	}
	for _, id := range []string{"", "failed", "missing", "empty"} {
		if page := viewer.get(path + "&probe=" + id); page.code != http.StatusOK || strings.Contains(page.body, hint) {
			t.Errorf("a check other than the selected passing one showed recovery context: %q", id)
		}
	}
	g.Status, g.ResolvedAt = "resolved", e.now
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	if page := viewer.get(path + "&probe=passed"); page.code != http.StatusOK ||
		!strings.Contains(page.body, "Alert resolved") || strings.Contains(page.body, hint) {
		t.Error("finished alert still shows the passing check as awaiting rule recovery")
	}
}
