package channels

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// tools stands in for the incident tools as they document themselves: an event with a key that is not open
// opens an incident and calls people; one with the key of an open incident is added to it and calls nobody,
// whoever acknowledged it, save in Alerta, which opens an acknowledged alert again when its severity rises.
type tools struct {
	mu     sync.Mutex
	kinds  []string
	open   map[string]map[string]string // each tool's open incidents, with their severity
	opened map[string][]string          // the keys, in the order they were opened
	closed map[string][]string
	calls  map[string]int  // how often each tool called people
	faults map[string]bool // what no tool should be sent
	refuse func(tool, action, key string) bool
}

// toolKeys is where each tool is told an incident's key.
var toolKeys = map[string]string{"pagerduty": "dedup_key", "opsgenie": "alias", "splunk_oncall": "entity_id", "grafana_oncall": "alert_uid", "goalert": "dedup",
	"pagertree": "Id", "signl4": "X-S4-ExternalID", "squadcast": "event_id", "alerta": "event", "keep": "fingerprint"}

func (f *tools) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var b map[string]any
	_ = json.Unmarshal(raw, &b)
	tool, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	word := func(field string) string { s, _ := b[field].(string); return s }
	if r.URL.Path == "/v2/enqueue" {
		tool = "pagerduty"
	} else if strings.HasPrefix(r.URL.Path, "/v2/alerts") {
		tool = "opsgenie"
	}
	key := word(toolKeys[tool])
	over := word("event_action") == "resolve" || word("message_type") == "RECOVERY" || word("state") == "ok" || word("action") == "close" ||
		word("event_type") == "resolve" || word("X-S4-Status") == "resolved" || word("status") == "resolve" || word("status") == "closed" || word("status") == "resolved"
	if rest, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.EscapedPath(), "/v2/alerts/"), "/close"); tool == "opsgenie" && ok {
		key, _ = url.PathUnescape(rest)
		over = true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if action := map[bool]string{true: "close", false: "open"}[over]; f.refuse != nil && f.refuse(tool, action, key) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer func() { _, _ = io.WriteString(w, `{"result":"success"}`) }()
	if f.open[tool] == nil {
		f.open[tool] = map[string]string{}
	}
	was, isOpen := f.open[tool][key]
	severity := word("severity")
	switch {
	case over && !isOpen:
		f.faults[tool+" was asked to close "+key+", which is not open"] = true
	case over:
		delete(f.open[tool], key)
		f.closed[tool] = append(f.closed[tool], key)
	case !isOpen:
		f.open[tool][key] = severity
		f.opened[tool] = append(f.opened[tool], key)
		f.calls[tool]++
	case slices.Contains([]string{"pagertree", "signl4", "squadcast"}, tool):
		f.faults[tool+" was sent a second alert with the key "+key] = true
	case tool == "alerta" && severity == "critical" && was != "critical":
		f.open[tool][key] = severity
		f.calls[tool]++
	}
}

// newTools gives s a channel of each of the tools, or of those named alone.
func newTools(t *testing.T, s *Service, only ...string) *tools {
	t.Helper()
	f := &tools{open: map[string]map[string]string{}, opened: map[string][]string{}, closed: map[string][]string{}, calls: map[string]int{}, faults: map[string]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	pointAt(t, srv.URL)
	for typ, in := range map[string]Input{
		"pagerduty":      {Secrets: map[string]string{"routing_key": "k"}},
		"opsgenie":       {Secrets: map[string]string{"api_key": "k"}},
		"splunk_oncall":  {Secrets: map[string]string{"rest_url": srv.URL + "/splunk_oncall/x"}},
		"grafana_oncall": {Secrets: map[string]string{"webhook_url": srv.URL + "/grafana_oncall/x"}},
		"goalert":        {Secrets: map[string]string{"integration_url": srv.URL + "/goalert/x?token=k"}},
		"pagertree":      {Secrets: map[string]string{"integration_url": srv.URL + "/pagertree/x"}},
		"signl4":         {Secrets: map[string]string{"webhook_url": srv.URL + "/signl4/x"}},
		"squadcast":      {Secrets: map[string]string{"webhook_url": srv.URL + "/squadcast/x"}},
		"alerta":         {Settings: map[string]string{"api_url": srv.URL + "/alerta"}, Secrets: map[string]string{"api_key": "k"}},
		"keep":           {Settings: map[string]string{"api_url": srv.URL + "/keep"}, Secrets: map[string]string{"api_key": "k"}},
	} {
		if len(only) > 0 && !slices.Contains(only, typ) {
			continue
		}
		f.kinds = append(f.kinds, typ)
		in.ID, in.Name, in.Type, in.Default = typ, typ, typ, true
		if _, err := s.Save(context.Background(), Actor{Name: "alice", Via: "api"}, in, false); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	return f
}

// check fails the test for what no tool should have been sent, and gives how often each called people.
func (f *tools) check(t *testing.T, what string, calls int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for fault := range f.faults {
		t.Errorf("%s: %s", what, fault)
	}
	clear(f.faults)
	for _, tool := range f.kinds {
		if f.calls[tool] != calls {
			t.Errorf("%s: %s called people %d times in all, want %d", what, tool, f.calls[tool], calls)
		}
	}
}

// allClosed fails the test unless every incident that was opened was closed, once.
func (f *tools) allClosed(t *testing.T, incidents map[string]int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, tool := range f.kinds {
		want := incidents[tool]
		if want == 0 {
			want = incidents[""]
		}
		if opened, closed := slices.Sorted(slices.Values(f.opened[tool])), slices.Sorted(slices.Values(f.closed[tool])); len(f.open[tool]) != 0 || !slices.Equal(opened, closed) || len(opened) != want {
			t.Errorf("%s: opened %q, closed %q, want %d of each", tool, opened, closed, want)
		}
	}
}

// restarted is the service as another process has it, on the same database.
func restarted(t *testing.T, s *Service) *Service {
	t.Helper()
	next, err := New(s.d)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func shopAlert() bridge.Transition {
	return bridge.Transition{Event: bridge.EventFiring, Group: "g1", Episode: "e1", Severity: "warning", Title: "Shop is down", Monitor: "shop"}
}

// TestIncidentToolsRingAgain: an alert that is added, a rise in severity, and the end of a silence or of an
// acknowledgement each call people once more in every incident tool, though someone has acknowledged there
// what was open; a reminder calls nobody. The recovery closes everything that was opened, after a restart
// too.
func TestIncidentToolsRingAgain(t *testing.T) {
	s, _, now := newService(t, nil)
	f := newTools(t, s)
	ctx := context.Background()
	tr := shopAlert()
	calls := 0
	for _, e := range []struct {
		event, severity string
		rings           int
	}{
		{bridge.EventFiring, "warning", 1},
		{bridge.EventAlertAdded, "warning", 1},
		{bridge.EventSeverityRaised, "critical", 1},
		{bridge.EventReminder, "critical", 0},
		{bridge.EventSilenceEnded, "critical", 1},
		{bridge.EventAckEnded, "critical", 1},
		{bridge.EventAlertAdded, "critical", 1},
	} {
		*now = now.Add(5 * time.Minute)
		tr.Event, tr.Severity = e.event, e.severity
		s.Notify(tr)
		s.Deliver(ctx)
		calls += e.rings
		f.check(t, e.event, calls)
		s = restarted(t, s)
	}
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	s.Deliver(ctx)
	f.check(t, "the recovery", calls)
	f.allClosed(t, map[string]int{"": 6, "alerta": 5}) // Alerta raised the one it had
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := f.opened["pagerduty"]; len(got) != 6 || got[0] != "beacon-g1-e1" || got[1] != "beacon-g1-e1-2" || got[5] != "beacon-g1-e1-6" {
		t.Errorf("the keys: %q", got)
	}
}

// TestIncidentsOnePerNotice: a notice that is tried again asks for the incident it asked for before, and a
// recovery that fails halfway goes on with what is left. So there is an incident for each notice, no more.
func TestIncidentsOnePerNotice(t *testing.T) {
	s, _, now := newService(t, nil)
	f := newTools(t, s)
	ctx := context.Background()
	tries := map[string]int{}
	f.refuse = func(tool, action, key string) bool { // each incident's first two opens, and the second one's first two closes
		if action == "close" && key != "beacon-g1-e1-2" {
			return false
		}
		tries[tool+action+key]++
		return tries[tool+action+key] <= 2
	}
	tr := shopAlert()
	settle := func() {
		for range 4 {
			s.Deliver(ctx)
			*now = now.Add(10 * time.Minute)
			s = restarted(t, s)
		}
	}
	for _, event := range []string{bridge.EventFiring, bridge.EventAlertAdded, bridge.EventAlertAdded} {
		tr.Event = event
		s.Notify(tr)
		settle()
	}
	f.check(t, "with refusals", 3)
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	settle()
	f.check(t, "the recovery", 3)
	f.allClosed(t, map[string]int{"": 3})
}

// TestAlertaRaisesWhatItHas: Alerta is told of a rise on the alert it has open only when that is a rise
// there too: a fall is told to nobody, so after one the severity it has may be the higher already.
func TestAlertaRaisesWhatItHas(t *testing.T) {
	s, _, now := newService(t, nil)
	f := newTools(t, s)
	ctx := context.Background()
	tr := shopAlert()
	for i, event := range []string{bridge.EventFiring, bridge.EventSeverityRaised, bridge.EventSeverityRaised} { // the second after a fall
		*now = now.Add(5 * time.Minute)
		tr.Event = event
		s.Notify(tr)
		s.Deliver(ctx)
		f.check(t, event, i+1)
		tr.Severity, tr.Was = "critical", "warning"
	}
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	s.Deliver(ctx)
	f.allClosed(t, map[string]int{"": 3, "alerta": 2})
}

// TestIncidentsBeforeTheUpgrade: an episode whose rows have no incident's number has one incident, which
// the next is not taken for and which the recovery closes.
func TestIncidentsBeforeTheUpgrade(t *testing.T) {
	s, st, now := newService(t, nil)
	f := newTools(t, s)
	ctx := context.Background()
	tr := shopAlert()
	s.Notify(tr)
	s.Deliver(ctx)
	rows, err := st.ChannelNotifications("g1", "e1")
	if err != nil {
		t.Fatal(err)
	}
	for i := range rows {
		rows[i].Incident, rows[i].Severity = 0, ""
	}
	if err := st.PutNotification(rows...); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	tr.Event, tr.Severity = bridge.EventSeverityRaised, "critical"
	s.Notify(tr)
	s.Deliver(ctx)
	f.check(t, "the rise", 2)
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	s.Deliver(ctx)
	f.allClosed(t, map[string]int{"": 2})
}

// TestManyIncidentsHoldNoAlertBack: closing what a long episode opened takes no more messages a minute than
// the tool does, and leaves room for an alert that begins to fire meanwhile.
func TestManyIncidentsHoldNoAlertBack(t *testing.T) {
	s, st, now := newService(t, nil)
	// each channel sends by itself, all of them as many a minute; opsgenie closes by another address than it opens
	f := newTools(t, s, "pagerduty", "opsgenie")
	ctx := context.Background()
	tr := shopAlert()
	const added = 120
	for i := range added {
		if tr.Event = bridge.EventAlertAdded; i == 0 {
			tr.Event = bridge.EventFiring
		}
		*now = now.Add(2 * time.Minute)
		s.Notify(tr)
		s.Deliver(ctx)
	}
	f.check(t, "all added", added)
	*now = now.Add(5 * time.Minute)
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	s.Deliver(ctx)
	other := shopAlert()
	other.Group, other.Title = "g2", "Blog is down"
	s.Notify(other)
	s.Deliver(ctx)
	f.check(t, "another alert, while the first one's incidents are closed", added+1)
	sent := func() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.closed["pagerduty"]) }
	if n := sent(); n < 10 || n > perMinuteOther {
		t.Errorf("closed in the first minute: %d", n)
	}
	for minute := 0; len(st.Notices()) > 0; minute++ {
		if minute > 10 {
			t.Fatalf("after ten minutes %d are closed", sent())
		}
		*now = now.Add(time.Minute)
		before := sent()
		for range 12 { // every five seconds
			s.Deliver(ctx)
		}
		if n := sent() - before; n > perMinuteOther {
			t.Errorf("closed in a minute: %d", n)
		}
	}
	other.Event, other.ResolvedAt = bridge.EventResolved, *now
	s.Notify(other)
	s.Deliver(ctx)
	f.allClosed(t, map[string]int{"": added + 1})
	if rows, _ := st.ChannelNotifications("g1", "e1"); rows[0].Event != bridge.EventResolved || rows[0].Result != store.NoticeDelivered || rows[0].Attempts != 1 {
		t.Errorf("the recovery's row: %+v", rows[0])
	}
}

// TestCrashOpensNoSecondIncident: a message whose result was lost, since the process died before it was kept,
// asks for the same incident when it is sent again.
func TestCrashOpensNoSecondIncident(t *testing.T) {
	s, st, now := newService(t, nil)
	f := newTools(t, s)
	ctx := context.Background()
	tr := shopAlert()
	s.Notify(tr)
	s.Deliver(ctx)
	*now = now.Add(5 * time.Minute)
	tr.Event = bridge.EventAlertAdded
	s.Notify(tr)
	queued := st.Notices()
	rows, err := st.ChannelNotifications("g1", "e1")
	if err != nil {
		t.Fatal(err)
	}
	s.Deliver(ctx)
	if err := st.QueueNotices(store.ChannelQueue{Notices: queued, Rows: rows}); err != nil { // as it was before
		t.Fatal(err)
	}
	s = restarted(t, s)
	s.Deliver(ctx)
	tr.Event, tr.ResolvedAt = bridge.EventResolved, *now
	s.Notify(tr)
	s.Deliver(ctx)
	f.allClosed(t, map[string]int{"": 2})
}
