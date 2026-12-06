package channels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
)

type receiver struct {
	mu     sync.Mutex
	bodies []string
	sigs   []string
	fail   bool
}

func (r *receiver) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		r.bodies = append(r.bodies, string(b))
		r.sigs = append(r.sigs, req.Header.Get("X-Beacon-Signature"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newService(t *testing.T, ms []monitor.Monitor, twins map[string]bool) (*Service, *store.Store, *time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	key := make([]byte, 32)
	s, err := New(Deps{Store: st, Key: key, Monitors: func() []monitor.Monitor { return ms }, Now: func() time.Time { return now },
		Twins: func() map[string]bool { return twins }})
	if err != nil {
		t.Fatal(err)
	}
	return s, st, &now
}

func TestChannelsDeliverAndRetry(t *testing.T) {
	ms := []monitor.Monitor{{ID: "web", Channels: []string{"ops-hook"}}, {ID: "quiet"}}
	s, st, now := newService(t, ms, map[string]bool{})
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}
	rcv := &receiver{}
	srv := rcv.server(t)

	if _, err := s.Save(ctx, who, Input{Name: "Ops hook", Type: "webhook", Settings: map[string]string{"url": "x"}}, false); !errors.Is(err, ErrBadInput) {
		t.Errorf("a secret given as a setting: %v", err)
	}
	if _, err := s.Save(ctx, who, Input{Name: "Ops hook", Type: "webhook", Secrets: map[string]string{"url": srv.URL}}, false); !errors.Is(err, ErrBadInput) {
		t.Errorf("a webhook needs its signing secret: %v", err)
	}
	v, err := s.Save(ctx, who, Input{Name: "Ops hook", Type: "webhook", Secrets: map[string]string{"url": srv.URL, "signing_secret": "s3cret"}}, false)
	if err != nil || v.ID != "ops-hook" || strings.Join(v.SecretFields, ",") != "signing_secret,url" || v.Monitors != 1 {
		t.Fatalf("save: %+v %v", v, err)
	}
	raw, _ := json.Marshal(s.List())
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), srv.URL) {
		t.Fatalf("secrets are never read back: %s", raw)
	}
	if _, err := s.Save(ctx, who, Input{ID: "ops-hook", Name: "Ops hook (renamed)"}, true); err != nil {
		t.Fatalf("a change keeps the secrets left out: %v", err)
	}
	def, err := s.Save(ctx, who, Input{Name: "Default", Type: "discord", Default: true, Secrets: map[string]string{"webhook_url": srv.URL}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Defaults(); len(got) != 1 || got[0] != def.ID {
		t.Errorf("defaults: %v", got)
	}

	res, err := s.Test(ctx, who, "ops-hook")
	if err != nil || !res.OK || len(rcv.bodies) != 1 || !strings.Contains(rcv.bodies[0], `"event":"test"`) ||
		rcv.sigs[0] != notify.SignWebhook("s3cret", []byte(rcv.bodies[0])) {
		t.Fatalf("test: %+v %v %v", res, err, rcv.bodies)
	}

	// a monitor's alert goes to its channels; one without channels to the defaults
	rcv.fail = true
	s.Notify(bridge.Transition{Event: "firing", Group: "g1", Severity: "critical", Title: "Website is down", Monitor: "web", Reason: "timeout", StartsAt: *now})
	s.Notify(bridge.Transition{Event: "firing", Group: "g2", Severity: "warning", Title: "Quiet is down", Monitor: "quiet", StartsAt: *now})
	byGroup := func() map[string]store.ChannelNotice {
		out := map[string]store.ChannelNotice{}
		for _, n := range st.Notices() {
			out[n.Group] = n
		}
		return out
	}
	if n := byGroup(); len(n) != 2 || n["g1"].Channel != "ops-hook" || n["g2"].Channel != def.ID {
		t.Fatalf("routes: %+v", n)
	}
	s.Deliver(ctx)
	if n := byGroup(); len(n) != 2 || n["g1"].Attempts != 1 || !n["g1"].NextAt.After(*now) || n["g1"].LastErr != "webhook: HTTP 502" {
		t.Fatalf("a failure waits for another try: %+v", n)
	}
	// a restart keeps them; once the receiver is back, the next round delivers
	again, err := New(Deps{Store: st, Key: make([]byte, 32), Now: func() time.Time { return now.Add(2 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	rcv.fail = false
	again.Deliver(ctx)
	if n := st.Notices(); len(n) != 0 || len(rcv.bodies) != 3 || !strings.Contains(strings.Join(rcv.bodies, ""), "Website is down") || !strings.Contains(strings.Join(rcv.bodies, ""), `"reason":"timeout"`) {
		t.Fatalf("delivered: %+v %v", n, rcv.bodies)
	}
	if err := s.Delete(ctx, who, def.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(def.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
}

// TestChannelForm: a channel's form is tested before it is saved, checked as a save checks it; the
// form of a saved channel uses its secrets where the form leaves them empty, and saves nothing.
func TestChannelForm(t *testing.T) {
	s, st, _ := newService(t, nil, map[string]bool{})
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}
	rcv := &receiver{}
	srv := rcv.server(t)

	if _, err := s.TestForm(ctx, who, Input{Type: "webhook", Secrets: map[string]string{"url": srv.URL}}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a webhook needs its signing secret before a test too: %v", err)
	}
	res, err := s.TestForm(ctx, who, Input{Name: "Ops hook", Type: "webhook", Secrets: map[string]string{"url": srv.URL, "signing_secret": "n3w"}})
	if err != nil || !res.OK || len(rcv.bodies) != 1 || rcv.sigs[0] != notify.SignWebhook("n3w", []byte(rcv.bodies[0])) || len(s.List()) != 0 {
		t.Fatalf("a new channel's form: %+v %v %v, %d saved", res, err, rcv.bodies, len(s.List()))
	}

	if _, err := s.Save(ctx, who, Input{Name: "Ops hook", Type: "webhook", Secrets: map[string]string{"url": srv.URL, "signing_secret": "s3cret"}}, false); err != nil {
		t.Fatal(err)
	}
	res, err = s.TestForm(ctx, who, Input{ID: "ops-hook", Name: "Ops hook (renamed)", Secrets: map[string]string{"url": "", "signing_secret": " "}})
	if err != nil || !res.OK || len(rcv.bodies) != 2 || rcv.sigs[1] != notify.SignWebhook("s3cret", []byte(rcv.bodies[1])) ||
		!strings.Contains(rcv.bodies[1], "Ops hook (renamed)") {
		t.Fatalf("a saved channel's form, its secrets left empty: %+v %v %v", res, err, rcv.bodies)
	}
	if _, err := s.TestForm(ctx, who, Input{ID: "ops-hook", Secrets: map[string]string{"signing_secret": "other"}}); err != nil ||
		rcv.sigs[2] != notify.SignWebhook("other", []byte(rcv.bodies[2])) {
		t.Fatalf("a secret typed in the form is the one used: %v", err)
	}
	if _, err := s.Test(ctx, who, "ops-hook"); err != nil || rcv.sigs[3] != notify.SignWebhook("s3cret", []byte(rcv.bodies[3])) {
		t.Fatalf("the channel keeps its own secret: %v", err)
	}
	if _, err := s.TestForm(ctx, who, Input{ID: "ops-hook", Type: "discord"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("another type: %v", err)
	}
	if _, err := s.TestForm(ctx, who, Input{ID: "nope", Type: "webhook"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown channel: %v", err)
	}
	var tests []string
	for _, a := range st.AuditLog(20) {
		if a.Action == "channel_test" {
			tests = append(tests, a.Target+" "+a.Detail)
		}
	}
	want := []string{"ops-hook ok", "ops-hook the form, unsaved: webhook: Ops hook: ok", "ops-hook the form, unsaved: webhook: Ops hook (renamed): ok",
		" the form, unsaved: webhook: Ops hook: ok"}
	if strings.Join(tests, "\n") != strings.Join(want, "\n") {
		t.Errorf("audited, newest first:\n%s", strings.Join(tests, "\n"))
	}
	if raw := strings.Join(tests, ""); strings.Contains(raw, "s3cret") || strings.Contains(raw, "n3w") || strings.Contains(raw, srv.URL) {
		t.Errorf("a secret in the audit log: %s", raw)
	}
}

func TestOlderSettingsBecomeQuietTwins(t *testing.T) {
	twins := map[string]bool{TwinWebhook: true}
	s, st, now := newService(t, nil, twins)
	ctx := context.Background()
	old := Older{WebhookURL: "https://hooks.example.com/beacon", WebhookSecret: "s3cret", SlackURL: "https://hooks.slack.com/services/A/B/C"}
	s.MigrateSettings(ctx, old)
	s.MigrateSettings(ctx, old)
	list := s.List()
	if len(list) != 2 || !list[0].Quiet || list[0].Twin != TwinWebhook || list[1].Quiet || !list[1].Default {
		t.Fatalf("twins: %+v", list)
	}
	s.Notify(bridge.Transition{Event: "firing", Group: "g", Title: "x", StartsAt: *now})
	if n := st.Notices(); len(n) != 1 || n[0].Channel != "slack" {
		t.Fatalf("a twin stays quiet while its setting is in force: %+v", n)
	}
}

func TestChannelsKeepAnAlertsOrder(t *testing.T) {
	s, st, now := newService(t, nil, map[string]bool{})
	ctx := context.Background()
	rcv := &receiver{}
	srv := rcv.server(t)
	if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{Name: "Hook", Type: "webhook", Default: true,
		Secrets: map[string]string{"url": srv.URL, "signing_secret": "s3cret"}}, false); err != nil {
		t.Fatal(err)
	}
	start := *now
	rcv.fail = true
	s.Notify(bridge.Transition{Event: "firing", Group: "g1", Severity: "critical", Title: "Website is down", StartsAt: start})
	s.Deliver(ctx)
	*now = start.Add(10 * time.Second)
	rcv.fail = false
	s.Notify(bridge.Transition{Event: "resolved", Group: "g1", Severity: "critical", Title: "Website is down", StartsAt: start, ResolvedAt: *now})
	s.Notify(bridge.Transition{Event: "firing", Group: "g2", Severity: "critical", Title: "Shop is down", StartsAt: *now})
	s.Deliver(ctx)
	if len(rcv.bodies) != 1 || !strings.Contains(rcv.bodies[0], "Shop is down") || len(st.Notices()) != 2 {
		t.Fatalf("a recovery waits behind the firing that waits to be tried again, another alert does not: %v %+v", rcv.bodies, st.Notices())
	}
	*now = start.Add(2 * time.Minute)
	s.Deliver(ctx)
	if len(rcv.bodies) != 3 || !strings.Contains(rcv.bodies[1], `"event":"firing"`) || !strings.Contains(rcv.bodies[2], `"event":"resolved"`) ||
		len(st.Notices()) != 0 {
		t.Fatalf("the firing first, then its recovery: %v", rcv.bodies)
	}
}
