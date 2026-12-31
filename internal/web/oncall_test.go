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

// alertRecord is the response record of an alert's page.
func alertRecord(t *testing.T, a answer) string {
	t.Helper()
	_, body, found := strings.Cut(a.body, `id="alert-record"`)
	if a.code != http.StatusOK || !found {
		t.Fatalf("the response record was missing from the page with status %d", a.code)
	}
	body, _, _ = strings.Cut(body, "</section>")
	return body
}

// The top says who has the alert and what is muted, the record what was sent, called and written, each once.
func TestAlertResponseKeepsNotificationAndOwnershipSeparate(t *testing.T) {
	e := newEnv(t, i18n.EN)
	e.owner()
	e.invite("duty", "oncall")
	path := link.AlertPath(e.id)
	g, _ := e.st.Group(e.id)
	g.Agents[0].Status, g.Agents[0].Done = "failed", e.now.Add(-time.Minute)
	g.Agents[0].Error = "HTTP 503"
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	page := e.shared(path)
	response := alertResponse(t, page)
	if !strings.Contains(response, "Awaiting acknowledgement") {
		t.Error("the response does not say that nobody has the alert")
	}
	for _, want := range []string{"Notification accepted by the group bot", "Delivery to callback oncall failed", "HTTP 503"} {
		if strings.Contains(response, want) || strings.Count(alertRecord(t, page), want) != 1 || strings.Count(page.body, want) != 1 {
			t.Errorf("the page does not have %q once, in its record", want)
		}
	}
	ack := func(who store.Principal, via, note string) {
		t.Helper()
		if _, err := e.b.Ack(context.Background(), e.id, bridge.ActorOf(who, via), note); err != nil {
			t.Fatal(err)
		}
		page = e.shared(path)
		response = alertResponse(t, page)
	}
	ack(store.Principal{Token: "ci"}, "api", "the token's note")
	if !strings.Contains(response, "Awaiting acknowledgement. Acknowledged by token ci") || strings.Contains(response, "Escalation paused") ||
		strings.Contains(response, "the token&#39;s note") || !strings.Contains(alertRecord(t, page), "the token&#39;s note") {
		t.Fatal("a token's acknowledgement implied that somebody has the alert or paused escalation")
	}
	ack(store.Principal{User: "duty", Agent: "responder"}, "mcp", "the agent's note")
	if !strings.Contains(response, "Acknowledged by duty / responder") || !strings.Contains(response, "Escalation paused") || strings.Contains(response, "Awaiting") ||
		!strings.Contains(alertRecord(t, page), "Acknowledged by duty / responder via MCP") {
		t.Fatal("the response does not say that the agent has the alert")
	}

	note := strings.Repeat("Check the upstream. ", 15) + hostile
	if _, err := e.b.Ack(context.Background(), e.id, bridge.ActorOf(store.Principal{User: "duty"}, "console"), note); err != nil {
		t.Fatalf("could not acknowledge the alert: %v", err)
	}
	page = e.shared(path)
	response = alertResponse(t, page)
	if !strings.Contains(response, "Acknowledged by duty") || !strings.Contains(response, "Escalation paused") || strings.Contains(response, "Check the upstream.") {
		t.Fatal("the response does not say who has the alert, or repeats their note")
	}
	if !strings.Contains(alertRecord(t, page), "Check the upstream. &lt;script&gt;alert(1)&lt;/script&gt;") || strings.Count(page.body, "Check the upstream.") != 15 ||
		strings.Contains(page.body, hostile) {
		t.Fatal("the record does not have the handover's full text once and safely")
	}
	if _, err := e.b.Silence(context.Background(), e.id, time.Hour, bridge.Actor{Name: "duty", Via: "console", Key: "user:duty"}, "known outage"); err != nil {
		t.Fatal(err)
	}
	response = alertResponse(t, e.shared(path))
	if !strings.Contains(response, "Silenced until 2026-11-02 11:00:00 by duty") || strings.Contains(response, "Escalation paused") {
		t.Fatal("the response did not show the active silence")
	}
	if _, err := e.b.Silence(context.Background(), e.id, bridge.UntilResolved, bridge.Actor{Name: "duty", Via: "console", Key: "user:duty"}, "known outage"); err != nil {
		t.Fatal(err)
	}
	if response = alertResponse(t, e.shared(path)); !strings.Contains(response, "Silenced by duty until resolved") || strings.Contains(response, "Silenced until") {
		t.Fatal("the response did not say that the silence lasts until the alert resolves")
	}
	g, _ = e.st.Group(e.id)
	g.Status, g.ResolvedAt = "resolved", e.now
	if err := e.st.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	response = alertResponse(t, e.shared(path))
	if !strings.Contains(response, "Resolved at") || strings.Contains(response, "Awaiting") {
		t.Fatal("a resolved alert showed what it waited for as current")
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
		{name: "provider confirmed", status: "resolved", cancel: "confirmed"}, // which its record says
		{name: "expired", status: "resolved", cancel: "expired", label: "The retry window for the Pushover page has ended."},
		{name: "legacy destination unverified", status: "firing", cancel: "unconfirmed", label: "Pushover cancellation could not be verified.", ack: person},
		{name: "legacy cancellation not observed", status: "firing", label: "No cancellation result is recorded for the Pushover page.", ack: person},
		{name: "legacy recovery not observed", status: "resolved", label: "No cancellation result is recorded for the Pushover page."},
		{name: "device responded", status: "firing", ack: device},
		{name: "took over after device responded", status: "firing", ack: person, prior: []bridge.Event{stamp}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := bridge.GroupView{Status: tc.status, Pushed: &phone, Ack: tc.ack, PushoverCancellation: tc.cancel}
			if text, pending := e.srv.pushoverCancellation(g, tc.prior); text != tc.label || pending != tc.pending {
				t.Fatalf("cancellation %q (%t), want %q (%t)", text, pending, tc.label, tc.pending)
			}
		})
	}
	accepted := bridge.Event{At: phone, Kind: "pushover", Via: "pushover", Result: "ok"}
	failed := bridge.Event{At: e.now, Kind: "notification", Via: "pushover", Event: "cancel", Result: "failed"}
	completed := bridge.Event{At: e.now, Kind: "notification", Via: "pushover", Event: "cancel", Result: "ok"}
	record := []bridge.Event{accepted, stamp, failed, completed}
	quiet := bridge.GroupView{ID: "0123456789ab"} // no other notification of it is kept
	if err := e.st.PutGroup(store.Group{ID: quiet.ID, Status: "firing", StartsAt: phone}); err != nil {
		t.Fatal(err)
	}
	if !e.srv.told(quiet, record) || e.srv.told(quiet, []bridge.Event{stamp, failed, completed}) {
		t.Fatal("cancellation history changed provider acceptance")
	}
	rows := e.srv.record(record, e.srv.labels(), "", true, false)
	for i, want := range []string{"Pushover accepted the page", "Pushover reported a device acknowledgement",
		"Pushover cancellation attempt failed", "Pushover confirmed page cancellation"} {
		if rows[i].Text != want || strings.Contains(rows[i].Detail, device.By) {
			t.Fatalf("event %d: %+v", i, rows[i])
		}
	}
}

func TestAlertRecordDistinguishesAgentExecutionFromHookAcceptance(t *testing.T) {
	e := newEnv(t, i18n.EN)
	zero, one := 0, 1
	record := []bridge.Event{
		{Kind: "agent", Event: "firing", By: "legacy-hook", Result: "ok", ID: "unreported", At: e.now},
		{Kind: "agent", Event: "firing", By: "responder", Result: "ok", ID: "firing-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "responder", Result: "running", ID: "firing-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "responder", Result: "failed", ID: "firing-call", Exit: &one, At: e.now},
		{Kind: "agent_run", Event: "firing", By: "other", Result: "timed_out", ID: "other-call", At: e.now},
		{Kind: "agent_run", Event: "firing", By: "secondary", Result: "not_started", ID: "secondary-call", At: e.now},
		{Kind: "agent_run", Event: "resolved", By: "responder", Result: "succeeded", ID: "recovery-call", Exit: &zero, At: e.now},
	}
	rows := e.srv.record(record, e.srv.labels(), "", true, false)
	want := []struct{ title, detail string }{
		{"Alert delivered to callback legacy-hook", "No report from the agent program"},
		{"Alert delivered to callback responder", ""},
		{"Agent program for the alert trigger (responder)", "Running"},
		{"Agent program for the alert trigger (responder)", "Failed (exit 1)"},
		{"Agent program for the alert trigger (other)", "Timed out"},
		{"Agent program for the alert trigger (secondary)", "Did not start"},
		{"Agent program for the recovery notice (responder)", "Completed (exit 0)"},
	}
	for i, row := range rows {
		if row.Text != want[i].title || row.Detail != want[i].detail {
			t.Errorf("row %d shows %q and %q", i, row.Text, row.Detail)
		}
	}
}

// What an agent's program reported is in the record, for each call its own, and leaves the alert as it is.
func TestAlertRecordShowsAgentProgramWithoutChangingIncidentStatus(t *testing.T) {
	e := newEnv(t, i18n.EN)
	g, ev, record, err := e.b.IncidentPageFor(context.Background(), e.id, "", store.Principal{})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	record = append(record, bridge.Event{Kind: "agent_run", Event: "firing", By: "oncall", Result: "succeeded", ID: "d1", Exit: &zero, At: e.now})
	req := httptest.NewRequest(http.MethodGet, link.AlertPath(e.id), nil)
	render := func() answer {
		t.Helper()
		w := httptest.NewRecorder()
		e.srv.render(w, alertTmpl, e.srv.alertPage(req, ev, record, g, access{}))
		return answer{code: w.Code, body: w.Body.String()}
	}
	a := render()
	for _, want := range []string{"Alert delivered to callback oncall", "Agent program for the alert trigger (oncall)", "Completed (exit 0)"} {
		if !strings.Contains(alertRecord(t, a), want) || strings.Count(a.body, want) != 1 {
			t.Errorf("the page does not have %q once, in its record", want)
		}
	}
	if !strings.Contains(alertResponse(t, a), "Awaiting acknowledgement") || !strings.Contains(a.body, `<span class="ol-badge ol-badge-danger">Firing</span>`) ||
		strings.Contains(a.body, "No report from the agent program") {
		t.Fatal("a completed program altered the firing alert")
	}

	// A recovery hook can be accepted while its execution has yet to report.
	g.Status = "resolved"
	ev.Alert.Status = "resolved"
	record = append(record, bridge.Event{Kind: "agent", Event: "resolved", By: "oncall", Result: "ok", ID: "recovery", At: e.now})
	_, recovery, _ := strings.Cut(alertRecord(t, render()), "Recovery notice delivered to callback oncall")
	if !strings.Contains(recovery, "No report from the agent program") || strings.Contains(recovery, "Completed") {
		t.Fatal("the earlier run appeared as the recovery program's result")
	}
	record = append(record, bridge.Event{Kind: "agent_run", Event: "resolved", By: "oncall", Result: "not_started", ID: "recovery", At: e.now})
	_, recovery, _ = strings.Cut(alertRecord(t, render()), "Recovery notice delivered to callback oncall")
	if !strings.Contains(recovery, "Agent program for the recovery notice (oncall)") || !strings.Contains(recovery, "Did not start") ||
		strings.Contains(recovery, "No report from the agent program") || strings.Contains(recovery, "exit 0") {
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
	const hint = "The alert is still firing"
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

// A shared alert's page calls an agent by its display name, as text, whoever it was when the record was written.
func TestAlertPageCallsAnAgentByItsDisplayName(t *testing.T) {
	e := newEnv(t, i18n.EN)
	e.owner()
	if _, err := e.st.CreateAgent(store.Agent{Name: "responder", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Ack(context.Background(), e.id, bridge.ActorOf(store.Principal{User: "alice", Agent: "responder"}, "mcp"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UpdateAgent("responder", func(a *store.Agent) error { a.DisplayName = "Night <b>watch</b>"; return nil }); err != nil {
		t.Fatal(err)
	}
	page := e.shared(link.AlertPath(e.id))
	const called = "Acknowledged by alice / Night &lt;b&gt;watch&lt;/b&gt;"
	if !strings.Contains(alertResponse(t, page), called) || !strings.Contains(alertRecord(t, page), called+" via MCP") || strings.Contains(page.body, "alice / responder") {
		t.Errorf("the page: %s", page.body)
	}
}
