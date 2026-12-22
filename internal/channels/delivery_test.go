package channels

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// chat is a provider that keeps the titles it was sent, in order, and answers as answer says.
type chat struct {
	mu     sync.Mutex
	got    []string
	now    int // requests under way
	most   int // the most there were at once
	answer func(w http.ResponseWriter, r *http.Request, nth int)
}

func (c *chat) serve(t *testing.T) string {
	t.Helper()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		n++
		nth := n
		c.now++
		c.most = max(c.most, c.now)
		c.mu.Unlock()
		defer func() { c.mu.Lock(); c.now--; c.mu.Unlock() }()
		if c.answer != nil {
			c.answer(w, r, nth)
		}
		i := strings.Index(string(b), "alert-")
		if i < 0 {
			return
		}
		c.mu.Lock()
		c.got = append(c.got, string(b[i:i+len("alert-00")]))
		c.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (c *chat) titles() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.got)
}

func (c *chat) atOnce() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.most
}

func alerts(from, to int) (out []string) {
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("alert-%02d", i))
	}
	return out
}

func addChannel(t *testing.T, s *Service, id, typ, url string) {
	t.Helper()
	if _, err := s.Save(context.Background(), Actor{Name: "alice", Via: "api"}, Input{ID: id, Name: id, Type: typ, Default: true,
		Secrets: map[string]string{"webhook_url": url}}, false); err != nil {
		t.Fatal(err)
	}
}

func fire(s *Service, now *time.Time, from, to int) {
	for i := from; i < to; i++ {
		s.Notify(bridge.Transition{Event: "firing", Group: fmt.Sprintf("g%02d", i), Episode: "e", Severity: "critical", Title: fmt.Sprintf("alert-%02d", i), StartsAt: *now})
		*now = now.Add(time.Millisecond)
	}
}

// TestHangingChannelDelaysNone: a channel whose provider does not answer keeps none of the others
// waiting, whatever comes meanwhile, and a channel is sent one message at a time, in their order. One that
// hung used to take 15 seconds of everybody's for each of its messages.
func TestHangingChannelDelaysNone(t *testing.T) {
	s, _, now := newService(t, nil, nil)
	clock := struct {
		sync.Mutex
		at time.Time
	}{at: *now}
	s.d.Now = func() time.Time { clock.Lock(); defer clock.Unlock(); return clock.at }
	release := make(chan struct{})
	stuck := &chat{answer: func(_ http.ResponseWriter, r *http.Request, _ int) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}}
	fine := &chat{}
	addChannel(t, s, "a-stuck", "discord", stuck.serve(t))
	addChannel(t, s, "b-fine", "discord", fine.serve(t))
	send := func(from, to int) {
		for i := from; i < to; i++ {
			clock.Lock()
			clock.at = clock.at.Add(time.Millisecond)
			at := clock.at
			clock.Unlock()
			fire(s, &at, i, i+1)
		}
	}
	send(0, 3)
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { s.Run(ctx); close(ended) }()
	defer func() { stop(); <-ended }()
	defer close(release)
	eventually(t, "the other channel's messages", func() bool { return len(fine.titles()) == 3 })
	send(3, 6)
	eventually(t, "the messages that came meanwhile", func() bool { return len(fine.titles()) == 6 })
	if got := fine.titles(); !slices.Equal(got, alerts(0, 6)) {
		t.Errorf("the order: %v", got)
	}
	if a, b := stuck.atOnce(), fine.atOnce(); a != 1 || b != 1 {
		t.Errorf("messages at once to one channel: %d and %d", a, b)
	}
}

// TestProviderLimits: a channel gets no more in a minute than its provider takes; the rest follow in their
// order. DingTalk refuses everything for ten minutes after the twenty-first.
func TestProviderLimits(t *testing.T) {
	s, _, now := newService(t, nil, nil)
	ding := &chat{answer: func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = w.Write([]byte(`{"errcode":0}`)) }}
	addChannel(t, s, "ding", "dingtalk", ding.serve(t))
	fire(s, now, 0, 45)
	for i, want := range []int{20, 40, 45} {
		for range 11 {
			s.Deliver(context.Background())
			*now = now.Add(5 * time.Second)
		}
		if got := ding.titles(); !slices.Equal(got, alerts(0, want)) {
			t.Fatalf("minute %d: %d sent, want %d: %v", i+1, len(got), want, got)
		}
		*now = now.Add(6 * time.Second)
	}
}

// TestProviderAsksToWait: when a provider answers that it had too many, nothing goes to the channel for
// as long as it asks, and then everything in its order. Each message used to be tried and refused.
func TestProviderAsksToWait(t *testing.T) {
	s, st, now := newService(t, nil, nil)
	busy := &chat{answer: func(w http.ResponseWriter, _ *http.Request, nth int) {
		if nth == 2 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}}
	addChannel(t, s, "ops", "discord", busy.serve(t))
	fire(s, now, 0, 5)
	for range 5 {
		s.Deliver(context.Background())
		*now = now.Add(5 * time.Second)
	}
	if got := busy.titles(); !slices.Equal(got, alerts(0, 2)) {
		t.Fatalf("while the provider asks to wait: %v", got)
	}
	*now = now.Add(5 * time.Second)
	s.Deliver(context.Background())
	if got := busy.titles(); !slices.Equal(got, append(alerts(0, 2), alerts(1, 5)...)) || len(st.Notices()) != 0 {
		t.Errorf("afterwards: %v, %d waiting", got, len(st.Notices()))
	}
}

// TestFullDiskSendsOnce: what was delivered while the database refuses to be written is not sent again,
// an alert that comes meanwhile is sent, and the record is right once there is room. On a full disk
// everybody used to get the same message every five seconds, and no new one at all.
func TestFullDiskSendsOnce(t *testing.T) {
	e := testutil.New(t)
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	s, err := New(Deps{Store: e.Store, Key: make([]byte, 32), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	ops := &chat{}
	addChannel(t, s, "ops", "discord", ops.serve(t))
	fire(s, &now, 0, 1)
	room := testutil.FullDisk(t, e.Path)
	minutes := func() {
		for range 60 {
			s.Deliver(context.Background())
			s.remind()
			now = now.Add(5 * time.Second)
		}
	}
	minutes()
	if got := ops.titles(); !slices.Equal(got, alerts(0, 1)) {
		t.Fatalf("five minutes on a full disk: %d messages", len(got))
	}
	fire(s, &now, 1, 2)
	minutes()
	if got := ops.titles(); !slices.Equal(got, alerts(0, 2)) {
		t.Fatalf("an alert on a full disk: %v", got)
	}
	same(t, "the record meanwhile", told(t, e.Store, "g01", "e"), "ops firing delivered 1")
	room()
	minutes()
	if got := ops.titles(); !slices.Equal(got, alerts(0, 2)) || len(e.Store.Notices()) != 0 {
		t.Errorf("with room again: %v, %d waiting", got, len(e.Store.Notices()))
	}
	again, err := store.OpenReadWith(store.Options{Path: e.Path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	same(t, "the record in the database", append(told(t, again, "g00", "e"), told(t, again, "g01", "e")...), "ops firing delivered 1", "ops firing delivered 1")
}

// deliveredAlert is an alert group of one alert as the router delivers it.
func deliveredAlert(service, status string) alertmanager.Webhook {
	labels := map[string]string{"alertname": "ServiceDown", "service": service, "severity": "critical"}
	return alertmanager.Webhook{Version: "4", GroupKey: "{}:{service=" + service + "}", Status: status, GroupLabels: labels, CommonLabels: labels,
		CommonAnnotations: map[string]string{"summary": service + " is down"},
		Alerts:            []alertmanager.Alert{{Status: status, Fingerprint: "f-" + service, Labels: labels, StartsAt: time.Now()}}}
}

// TestFirstMessageHasButtons: the first message of an alert has its buttons, however fast it is sent. The
// channels used to be told before the alert was saved, and half of the first messages had none.
func TestFirstMessageHasButtons(t *testing.T) {
	f, srv := newFakeTelegram(t, "123:ABC")
	s, e, _ := pressEnv(t)
	if _, err := s.Save(context.Background(), Actor{Name: "alice", Via: "api"}, Input{Name: "Ops chat", Type: "telegram", Default: true,
		Settings: map[string]string{"chat_id": "-100123", "api_url": srv.URL, "actions": "on"}, Secrets: map[string]string{"bot_token": "123:ABC"}}, false); err != nil {
		t.Fatal(err)
	}
	e.Bridge.OnTransition(s.Prepare, s.Wake)
	lead(t, s)
	const alerts = 15 // fewer than Telegram takes in a minute
	for i := range alerts {
		if err := e.Bridge.HandleWebhook(context.Background(), deliveredAlert(fmt.Sprintf("shop-%d", i), "firing")); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the messages", func() bool { return f.count("sendMessage") == alerts })
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.bodies["sendMessage"] {
		if dataOf(t, m["reply_markup"], "ack") == "" {
			t.Errorf("without buttons: %v", m["text"])
		}
	}
}

// TestAlertOnAFullDisk: an alert that comes, and ends, while the database takes no writes goes once to
// the recipients and once to each channel, and is in the database when there is room.
func TestAlertOnAFullDisk(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	var got receiver
	addChannel(t, s, "ops", "discord", got.server(t).URL)
	e.Bridge.OnTransition(s.Prepare, s.Wake)
	id, before := bridge.GroupID(deliveredAlert("shop", "").GroupKey), len(e.Bot.Texts)
	room := testutil.FullDisk(t, e.Path)
	for _, status := range []string{"firing", "resolved"} {
		for range 3 { // however often the router comes back with it
			if err := e.Bridge.HandleWebhook(ctx, deliveredAlert("shop", status)); err != nil {
				t.Fatalf("%s: %v", status, err)
			}
			s.Deliver(ctx)
			e.Bridge.Tick(ctx)
		}
		if g, ok := e.Store.Group(id); !ok || g.Status != status {
			t.Fatalf("the alert is %+v, want %s", g, status)
		}
		if ok, why := e.Bridge.Ready(); ok || !slices.Contains(why, "the database takes no writes, its disk may be full") {
			t.Errorf("ready: %v %v", ok, why)
		}
	}
	if texts := e.Bot.Texts[before:]; len(texts) != 2 || !strings.Contains(texts[0], "shop is down") {
		t.Errorf("the recipients were told %d times: %q", len(texts), texts)
	}
	if len(got.bodies) != 2 || !strings.Contains(got.bodies[0], "[Firing]") || !strings.Contains(got.bodies[1], "[Resolved]") {
		t.Errorf("the channel was told: %q", got.bodies)
	}
	room()
	s.Deliver(ctx)
	db, err := store.OpenReadWith(store.Options{Path: e.Path})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if g, ok := db.Group(id); !ok || g.Status != "resolved" || e.Store.Unsaved() != nil {
		t.Errorf("in the database: %+v", g)
	}
	same(t, "the record in the database", told(t, db, id, ""), "ops firing delivered 1", "ops resolved delivered 1")
	if len(got.bodies) != 2 {
		t.Errorf("told again with room: %q", got.bodies)
	}
}

// TestHeardReadsOneEpisode: what a channel was told of an alert is read from its rows of this episode, not
// from all the alert ever had, every five seconds.
func TestHeardReadsOneEpisode(t *testing.T) {
	s, st, now := newService(t, nil, nil)
	row := func(episode string, i int) store.NotificationRecord {
		at := now.Add(time.Duration(i) * time.Minute)
		return store.NotificationRecord{ID: store.NoticeID(at, strconv.Itoa(i)), Alert: "g", Episode: episode, Event: "firing", To: store.NoticeToChannel, Channel: "ops",
			At: at, Result: store.NoticeDelivered, Attempts: 1}
	}
	if err := st.PutNotification(row("new", 5000)); err != nil {
		t.Fatal(err)
	}
	alone := testing.AllocsPerRun(5, func() { s.heard("g", "new") })
	var old []store.NotificationRecord
	for i := range 2000 {
		old = append(old, row("old", i))
	}
	if err := st.PutNotification(old...); err != nil {
		t.Fatal(err)
	}
	if many := testing.AllocsPerRun(5, func() { s.heard("g", "new") }); many > 2*alone+100 {
		t.Errorf("%.0f allocations beside 2000 older rows, %.0f without", many, alone)
	}
	if h := s.heard("g", "new"); !h.kept || !h.told["ops"] || len(h.last) != 1 {
		t.Errorf("what it was told: %+v", h)
	}
}

// TestNoReminderBesideCatchUp: a channel whose hours begin just when a reminder is due is told once, and
// reminded after the monitor's pause; the others are reminded in time.
func TestNoReminderBesideCatchUp(t *testing.T) {
	s, e, g, now := remindEnv(t)
	ctx := context.Background()
	*now = time.Date(2027, 1, 4, 8, 55, 0, 0, time.UTC) // a Monday
	ms := []monitor.Monitor{{ID: g.Labels["service"], Interval: 60, ResendInterval: 5, Channels: []string{"all", "day"}}}
	s.d.Monitors = func() []monitor.Monitor { return ms }
	addChannel(t, s, "all", "discord", (&chat{}).serve(t))
	if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{ID: "day", Name: "Day", Type: "discord", Hours: workdays("09:00", "18:00"),
		Secrets: map[string]string{"webhook_url": (&chat{}).serve(t)}}, false); err != nil {
		t.Fatal(err)
	}
	s.Notify(bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "critical", Service: g.Labels["service"], Title: "down", StartsAt: *now})
	of := func(channel string) []string {
		return slices.DeleteFunc(told(t, e.Store, g.ID, g.Episode), func(l string) bool { return !strings.HasPrefix(l, channel+" ") })
	}
	pass := func(minutes int) {
		for range minutes * 12 {
			s.remind()
			s.Deliver(ctx)
			*now = now.Add(5 * time.Second)
		}
	}
	pass(6) // to 09:01
	same(t, "the day's channel at 09:01", of("day"), "day firing skipped 0 hours", "day firing delivered 1")
	same(t, "the other at 09:01", of("all"), "all firing delivered 1", "all reminder delivered 1")
	pass(5) // to 09:06
	if got := of("day"); len(got) > 3 {
		t.Errorf("the day's channel at 09:06: %q", got)
	}
	pass(20)
	if got := of("day"); !slices.Contains(got, "day reminder delivered 1") {
		t.Errorf("the day's channel is never reminded: %q", got)
	}
	raw, _ := json.Marshal(of("all"))
	if strings.Count(string(raw), "reminder") < 2 {
		t.Errorf("the other: %s", raw)
	}
}
