package bridge

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/store"
)

// What the browsers saw of an alert's page is in its evidence and its timeline, with where to read each
// image, and in the timeline of the window; what was seen before the window, or of another page, is not.
func TestScreenshotEvidence(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.Config.PublicURL = "https://status.example.com/"
	e.b.d.Catalog = func() *catalog.Catalog {
		return &catalog.Catalog{Locations: []catalog.Location{{ID: "edge-1", Name: "Germany - Frankfurt", Region: "overseas"}}}
	}
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	if err := e.b.HandleWebhook(ctx, outage("firing")); err != nil {
		t.Fatal(err)
	}
	id := GroupID(outage("firing").GroupKey)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 1}
	for _, s := range []store.Screenshot{
		{Monitor: "git-example-com", Location: "edge-1", Kind: store.ScreenshotFailure, At: start.Add(-2 * time.Minute), Reason: "http_status", HTTPStatus: 503},
		{Monitor: "git-example-com", Location: "edge-1", Kind: store.ScreenshotSuccess, At: start.Add(-3 * time.Hour)}, // before the window
		{Monitor: "hub-example-com", Location: "edge-1", Kind: store.ScreenshotFailure, At: start, Reason: "timeout"},  // another page
	} {
		s.Data = jpeg
		if _, err := e.st.PutScreenshot(s); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := e.b.Evidence(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Screenshots) != 1 {
		t.Fatalf("evidence: %+v", ev.Screenshots)
	}
	s := ev.Screenshots[0]
	if s.Monitor != "git-example-com" || s.Kind != store.ScreenshotFailure || s.Reason != "http_status" || s.HTTPStatus != 503 ||
		s.URL != "https://status.example.com/api/v1/monitors/git-example-com/screenshots/edge-1/failure" {
		t.Fatalf("evidence's screenshot: %+v", s)
	}
	if !slices.Contains(ev.Untrusted.Fields, "screenshots[].reason") {
		t.Error("a screenshot's reason is not marked as from outside")
	}

	tl, err := e.b.Timeline(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	var shots []Event
	for _, ev := range tl.Events {
		if ev.Kind == "screenshot" {
			shots = append(shots, ev)
		}
	}
	if len(shots) != 1 || shots[0].Phase != phaseBefore || shots[0].Text != "edge-1: http_status 503" || shots[0].URL != s.URL ||
		shots[0].Type != store.ScreenshotFailure || !strings.Contains(shots[0].Summary, "screenshot of git-example-com failing, from edge-1") {
		t.Fatalf("alert timeline: %+v", shots)
	}
	// the same in parts, for whoever says it in words: where, why and the page's status
	if x := shots[0]; x.Location != "edge-1" || x.LocationName != "Germany - Frankfurt" || x.FailureReason != "http_status" || x.HTTPStatus != 503 {
		t.Errorf("the check in parts: %q %q %q %d", x.Location, x.LocationName, x.FailureReason, x.HTTPStatus)
	}
	if !slices.Contains(tl.Untrusted.Fields, "events[].failure_reason") {
		t.Error("a screenshot's reason is not marked as from outside")
	}

	page, err := e.b.TimelineTrusted(ctx, TimelineQuery{From: start.Add(-10 * time.Minute), To: start.Add(time.Minute), Kinds: []string{KindMonitor}})
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, ev := range page.Events {
		if ev.Kind == "screenshot" {
			targets = append(targets, ev.Target)
		}
	}
	if strings.Join(targets, " ") != "git-example-com hub-example-com" {
		t.Errorf("timeline of the window: %v", targets)
	}
	page, err = e.b.TimelineTrusted(ctx, TimelineQuery{From: start.Add(-10 * time.Minute), To: start.Add(time.Minute), Kinds: []string{KindChange}})
	if err != nil || slices.ContainsFunc(page.Events, func(ev Event) bool { return ev.Kind == "screenshot" }) {
		t.Errorf("screenshots in a timeline of changes: %v %+v", err, page.Events)
	}
}

// A monitor's change of state in a timeline gives its text as before, and the same in parts for whoever
// says it in words: the monitor's name, the reason and the locations by id and by name (a group's: its
// monitors).
func TestMonitorChangeInParts(t *testing.T) {
	e := newEnv(t)
	at := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	e.b.d.MonitorEvents = func(from, to time.Time) []MonitorChange {
		return []MonitorChange{
			{At: at, Monitor: "shop-api", Name: "Shop API", Status: "down", Previous: "up", Reason: "connect",
				Locations: []string{"edge-1", "edge-2"}, Names: []string{"Germany - Frankfurt", "Japan - Tokyo"}},
			{At: at.Add(time.Second), Monitor: "shop", Name: "Shop", Status: "down", Previous: "up", Reason: "connect",
				Locations: []string{"shop-api"}, Names: []string{"Shop API"}},
		}
	}
	page, err := e.b.TimelineTrusted(context.Background(), TimelineQuery{From: at.Add(-time.Minute), To: at.Add(time.Minute), Kinds: []string{KindMonitor}})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 {
		t.Fatalf("events: %+v", page.Events)
	}
	x := page.Events[0]
	if x.Kind != "monitor" || x.Target != "shop-api" || x.Result != "down" || x.Type != "up" || x.Text != "connect (edge-1, edge-2)" {
		t.Errorf("the change as before: %+v", x)
	}
	if x.TargetName != "Shop API" || x.FailureReason != "connect" || !slices.Equal(x.Locations, []string{"edge-1", "edge-2"}) ||
		!slices.Equal(x.LocationNames, []string{"Germany - Frankfurt", "Japan - Tokyo"}) {
		t.Errorf("the change in parts: %+v", x)
	}
	if g := page.Events[1]; g.TargetName != "Shop" || !slices.Equal(g.Locations, []string{"shop-api"}) || !slices.Equal(g.LocationNames, []string{"Shop API"}) {
		t.Errorf("a group's change names its monitors: %+v", g)
	}
}

// Changes of state at the same moment are in the order they were recorded, whatever their monitors are
// called, and a page's cursor goes on after the one it ended at.
func TestMonitorChangesInCausalOrder(t *testing.T) {
	e := newEnv(t)
	at := time.Date(2026, 10, 30, 2, 0, 0, 0, time.UTC)
	e.b.d.MonitorEvents = func(from, to time.Time) []MonitorChange {
		return []MonitorChange{ // as the evaluator gives them: the newest first
			{At: at, Seq: 4, Monitor: "a-shop", Status: "up", Previous: "down"},
			{At: at, Seq: 3, Monitor: "shop-api", Status: "up", Previous: "degraded"},
			{At: at, Seq: 2, Monitor: "shop-api", Status: "degraded", Previous: "pending"},
			{At: at.Add(-time.Second), Seq: 1, Monitor: "shop-api", Status: "pending", Previous: "up"},
		}
	}
	q := TimelineQuery{From: at.Add(-time.Minute), To: at.Add(time.Minute), Kinds: []string{KindMonitor}, Limit: 1}
	var got []string
	for {
		page, err := e.b.TimelineTrusted(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range page.Events {
			got = append(got, ev.Target+":"+ev.Result)
		}
		if page.Next == "" {
			break
		}
		q.Cursor = page.Next
	}
	if want := "shop-api:pending shop-api:degraded shop-api:up a-shop:up"; strings.Join(got, " ") != want {
		t.Errorf("order: %v, want %s", got, want)
	}
}

// An alert's own timeline has its monitor's changes of state, each in the phase of its story it falls in,
// and no other monitor's; the alert's page reads the same through the timeline narrowed to the alert. A
// timeline narrowed to a machine, or of an alert no monitor raised, has none.
func TestAlertTimelineHasItsMonitorsChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	w := outage("firing")
	w.CommonLabels["monitor"] = "git-example-com"
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	e.b.d.MonitorEvents = func(from, to time.Time) []MonitorChange {
		return []MonitorChange{ // the newest first
			{At: start.Add(time.Minute), Seq: 3, Monitor: "hub-example-com", Status: "down", Previous: "up", Reason: "timeout"},
			{At: start, Seq: 2, Monitor: "git-example-com", Name: "Git", Status: "down", Previous: "pending", Reason: "connect",
				Locations: []string{"edge-1", "edge-2"}, Names: []string{"Germany - Frankfurt", "Japan - Tokyo"}},
			{At: start.Add(-time.Minute), Seq: 1, Monitor: "git-example-com", Name: "Git", Status: "pending", Previous: "up"},
		}
	}
	mine := func(evs []Event) []string {
		var out []string
		for _, ev := range evs {
			if ev.Kind == KindMonitor {
				out = append(out, ev.Target+":"+ev.Result+":"+ev.Phase)
			}
		}
		return out
	}
	want := "git-example-com:pending:before git-example-com:down:during"
	tl, err := e.b.Timeline(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := mine(tl.Events); strings.Join(got, " ") != want {
		t.Errorf("the alert's own timeline: %v, want %s", got, want)
	}
	for _, ev := range tl.Events {
		if ev.Kind == KindMonitor && ev.Result == "down" && (ev.TargetName != "Git" || ev.FailureReason != "connect" ||
			!slices.Equal(ev.LocationNames, []string{"Germany - Frankfurt", "Japan - Tokyo"}) ||
			ev.Summary != "monitor git-example-com became down: connect (edge-1, edge-2)") {
			t.Errorf("the change in parts: %+v", ev)
		}
	}
	page, err := e.b.TimelineTrusted(ctx, TimelineQuery{Alert: id})
	if err != nil {
		t.Fatal(err)
	}
	if got := mine(page.Events); strings.Join(got, " ") != want {
		t.Errorf("the timeline narrowed to the alert: %v, want %s", got, want)
	}
	if page, err = e.b.TimelineTrusted(ctx, TimelineQuery{Alert: id, Machines: []string{"pve-us1"}}); err != nil || len(mine(page.Events)) != 0 {
		t.Errorf("narrowed to a machine: %v %v", err, mine(page.Events))
	}

	other := hook("firing", "critical", "f2")
	other.GroupKey, other.GroupLabels["service"], other.CommonLabels["service"] = "rule", "hub-example-com", "hub-example-com"
	if err := e.b.HandleWebhook(ctx, other); err != nil {
		t.Fatal(err)
	}
	if tl, err := e.b.Timeline(ctx, GroupID("rule"), ""); err != nil || len(mine(tl.Events)) != 0 {
		t.Errorf("an alert no monitor raised: %v %v", err, mine(tl.Events))
	}
}

// A group monitor's alert has its members' changes of state too, each marked with the group it is in
// (the alert's, or a group within it), beside the group's own; a monitor in no group of the alert's is
// not there.
func TestGroupAlertTimelineHasItsMembersChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	w := outage("firing")
	w.CommonLabels["monitor"] = "shop"
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	e.b.d.MonitorEvents = func(from, to time.Time) []MonitorChange {
		return []MonitorChange{ // the newest first
			{At: start.Add(2 * time.Second), Seq: 5, Monitor: "hub-example-com", Status: "down", Previous: "up", Reason: "timeout", Groups: []string{"hub"}},
			{At: start.Add(time.Second), Seq: 4, Monitor: "shop", Name: "Shop", Status: "down", Previous: "up", Reason: "connect",
				Locations: []string{"shop-api"}, Names: []string{"Shop API"}},
			{At: start, Seq: 3, Monitor: "shop-db", Name: "Shop DB", Status: "down", Previous: "up", Reason: "auth", Groups: []string{"shop-backend", "shop"}},
			{At: start, Seq: 2, Monitor: "shop-api", Name: "Shop API", Status: "down", Previous: "pending", Reason: "connect",
				Locations: []string{"edge-1"}, Names: []string{"Germany - Frankfurt"}, Groups: []string{"shop"}},
		}
	}
	tl, err := e.b.Timeline(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range tl.Events {
		if ev.Kind == KindMonitor {
			got = append(got, ev.Target+":"+ev.Result+":"+ev.MemberOf)
		}
	}
	if want := "shop-api:down:shop shop-db:down:shop-backend shop:down:"; strings.Join(got, " ") != want {
		t.Errorf("the group's alert: %v, want %s", got, want)
	}
	for _, ev := range tl.Events {
		if ev.Target == "shop-api" && (ev.TargetName != "Shop API" || ev.Phase != phaseDuring ||
			ev.Summary != "monitor shop-api, in group shop, became down: connect (edge-1)") {
			t.Errorf("a member's change: %+v", ev)
		}
	}
	b, _ := json.Marshal(tl.Events)
	if !strings.Contains(string(b), `"member_of":"shop"`) {
		t.Errorf("as agents read it: %s", b)
	}
}
