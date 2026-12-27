package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/testutil/atrest"
)

const (
	olderHook   = "https://relay.example.com/alerts?token=hook-marker"
	olderSecret = "secret-marker"
	olderSlack  = "https://hooks.slack.com/services/T0/B0/slack-marker"
)

var (
	hookSetting  = map[string]string{"notification_webhook_url": olderHook, "notification_webhook_secret": olderSecret}
	slackSetting = map[string]string{"slack_webhook_url": olderSlack}
	bothSettings = map[string]string{"notification_webhook_url": olderHook, "notification_webhook_secret": olderSecret, "slack_webhook_url": olderSlack}
)

// wire has every request of the channels answered by answer, and keeps what each address got.
type wire struct {
	mu     sync.Mutex
	got    map[string][]string // bodies by address
	sigs   []string
	answer func(r *http.Request) (int, string)
}

type wireTransport func(*http.Request) (*http.Response, error)

func (f wireTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newWire(t *testing.T) *wire {
	t.Helper()
	w := &wire{got: map[string][]string{}, answer: func(*http.Request) (int, string) { return 200, "ok" }}
	was := client.Transport
	client.Transport = wireTransport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		defer w.mu.Unlock()
		r.Header.Set("X-Test-Body", string(body))
		code, reply := w.answer(r)
		if code/100 == 2 {
			w.got[r.URL.String()] = append(w.got[r.URL.String()], string(body))
			w.sigs = append(w.sigs, r.Header.Get("X-Beacon-Signature"))
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}, nil
	})
	t.Cleanup(func() { client.Transport = was })
	return w
}

// install is an installation with settings of an older version.
type install struct {
	t    *testing.T
	path string
	st   *store.Store
	key  []byte
	now  *time.Time
	mons []monitor.Monitor
}

func olderInstall(t *testing.T, escalation string, sec map[string]string) *install {
	t.Helper()
	path := filepath.Join(t.TempDir(), "beacon.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	i := &install{t: t, path: path, st: st, key: bytes.Repeat([]byte{0x5a}, 32), now: &now}
	t.Cleanup(func() { _ = i.st.Close() })
	i.settings()
	if sec != nil {
		testutil.OlderSettings(t, st, i.key, escalation, sec)
	}
	return i
}

// write puts values into the database as they are, by bucket and key, for what no code writes any more.
func (i *install) write(values map[string]map[string]string) {
	i.t.Helper()
	if err := i.st.Close(); err != nil {
		i.t.Fatal(err)
	}
	db, err := kv.OpenSQLite(kv.SQLiteOptions{Path: i.path})
	if err != nil {
		i.t.Fatal(err)
	}
	err = db.Update(func(tx kv.Tx) error {
		for bucket, kvs := range values {
			for k, v := range kvs {
				if err := tx.Put([]byte(bucket), []byte(k), []byte(v)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err := errors.Join(err, db.Close()); err != nil {
		i.t.Fatal(err)
	}
	if i.st, err = store.Open(i.path); err != nil {
		i.t.Fatal(err)
	}
}

// read is everything stored in a bucket.
func (i *install) read(bucket string) string {
	i.t.Helper()
	db, err := kv.OpenSQLite(kv.SQLiteOptions{Path: i.path, ReadOnly: true})
	if err != nil {
		i.t.Fatal(err)
	}
	var out strings.Builder
	err = db.View(func(tx kv.Tx) error {
		tx.Range([]byte(bucket), kv.Range{}, func(k, v []byte) bool {
			out.WriteString(string(k) + " " + string(v) + "\n")
			return true
		})
		return nil
	})
	if err := errors.Join(err, db.Close()); err != nil {
		i.t.Fatal(err)
	}
	return out.String()
}

func (i *install) settings() *config.Manager {
	i.t.Helper()
	mgr, err := config.OpenManager(i.st, i.key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		i.t.Fatal(err)
	}
	return mgr
}

func (i *install) service() *Service {
	i.t.Helper()
	s, err := New(Deps{Store: i.st, Key: i.key, Monitors: func() []monitor.Monitor { return i.mons }, Now: func() time.Time { return *i.now }})
	if err != nil {
		i.t.Fatal(err)
	}
	return s
}

// start is what a start of Beacon does with them.
func (i *install) start() *Service {
	i.t.Helper()
	s, mgr := i.service(), i.settings()
	if err := s.TakeOver(context.Background(), mgr); err != nil {
		i.t.Fatal(err)
	}
	if mgr.Older() != nil {
		i.t.Error("the settings still hold them")
	}
	return s
}

func (i *install) channel(id string) store.NotificationChannel {
	i.t.Helper()
	c, ok := i.st.Channel(id)
	if !ok {
		i.t.Fatalf("no channel %s; there are %+v", id, i.st.Channels())
	}
	return c
}

func alertOf(now time.Time, group, severity, mon string) bridge.Transition {
	return bridge.Transition{Event: "firing", Group: group, Episode: "e1", Severity: severity, Title: "Website is down", Monitor: mon, StartsAt: now,
		URL: "https://beacon.example.com/a/" + group}
}

const (
	bySlackAndHook = `{"critical":{"channel":"slack"},"warning":{"channel":"notification_webhook"},"info":{"channel":"none"}}`
	noRules        = "null"
)

// TestOlderDestinationsBecomeChannels: each of the two, however the settings had it, is a channel after the
// first start, which gets every alert the setting got and no other, sealed as any channel's secrets are;
// a second start changes nothing.
func TestOlderDestinationsBecomeChannels(t *testing.T) {
	type sent struct{ critical, warning, info []string } // the addresses an alert of each severity goes to
	h, s := []string{olderHook}, []string{olderSlack}
	for _, tc := range []struct {
		name       string
		escalation string
		secrets    map[string]string
		channels   []string // id, and what limits it
		sent       sent
	}{
		{"the webhook", noRules, hookSetting, []string{"notification-webhook all"}, sent{h, h, h}},
		{"Slack", noRules, slackSetting, []string{"slack all"}, sent{s, s, s}},
		{"both, by severity", bySlackAndHook, bothSettings, []string{"notification-webhook warning", "slack critical"}, sent{s, h, nil}},
		{"both, and no rules: the webhook was used", noRules, bothSettings, []string{"notification-webhook all", "slack off"}, sent{h, h, h}},
		{"a webhook without its secret", noRules, map[string]string{"notification_webhook_url": olderHook}, nil, sent{}},
		{"a rule whose destination is gone", bySlackAndHook, map[string]string{}, nil, sent{}},
		{"nothing", noRules, nil, nil, sent{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWire(t)
			i := olderInstall(t, tc.escalation, tc.secrets)
			// one monitor names a channel of its own, which kept no alert from the settings' destinations
			i.mons = []monitor.Monitor{{ID: "web", Channels: []string{"own"}}, {ID: "shop"}}
			svc := i.start()

			var got []string
			for _, c := range i.st.Channels() {
				what := "all"
				switch {
				case c.Disabled:
					what = "off"
				case len(c.Severities) > 0:
					what = strings.Join(c.Severities, ",")
				}
				if !c.Disabled && (!c.Every || !c.Default) {
					t.Errorf("%s does not take every monitor's alerts: %+v", c.ID, c)
				}
				got = append(got, c.ID+" "+what)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.channels) {
				t.Fatalf("channels: %q", got)
			}

			for sev, want := range map[string][]string{"critical": tc.sent.critical, "warning": tc.sent.warning, "info": tc.sent.info} {
				for _, mon := range []string{"web", "shop", ""} {
					w.got = map[string][]string{}
					svc.Notify(alertOf(*i.now, "g-"+sev+mon, sev, mon))
					svc.Deliver(ctx)
					var to []string
					for u := range w.got {
						to = append(to, u)
					}
					if !slices.Equal(to, want) {
						t.Errorf("%s of monitor %q went to %v, want %v", sev, mon, to, want)
					}
				}
			}

			// neither the operation log nor what is stored has a value of theirs
			log, _ := json.Marshal(i.st.AuditLog(50))
			stored, _ := json.Marshal(i.st.Channels())
			views, _ := json.Marshal(svc.List())
			if all := string(log) + string(stored) + string(views); atrest.Holds([]byte(all), "marker") {
				t.Errorf("a secret is readable: %s", all)
			}
			if n := strings.Count(string(log), `"channel_add"`); n != len(tc.channels) {
				t.Errorf("%d channels in the operation log: %s", n, log)
			}

			before, entries := i.st.Channels(), len(i.st.AuditLog(100))
			version := func() int64 { _, v := i.settings().Current(); return v }
			was := version()
			i.start()
			if after := i.st.Channels(); !reflect.DeepEqual(after, before) || version() != was || len(i.st.AuditLog(100)) != entries {
				t.Errorf("a second start changed something: %+v", after)
			}
		})
	}
}

// TestOlderWebhookKeepsItsPayload: the receiver gets the very bytes it got before, signed as before, and
// only the two events it knows.
func TestOlderWebhookKeepsItsPayload(t *testing.T) {
	ctx := context.Background()
	w := newWire(t)
	i := olderInstall(t, noRules, hookSetting)
	s := i.start()
	at := *i.now
	tr := alertOf(at, "g1", "critical", "")
	for _, event := range []string{"firing", "severity_raised", "alert_added", "silence_ended", "ack_ended", "reminder", "resolved"} {
		tr.Event, tr.ResolvedAt = event, at
		s.Notify(tr)
		s.Deliver(ctx)
	}
	bodies := w.got[olderHook]
	if len(bodies) != 7 {
		t.Fatalf("sent: %q", bodies)
	}
	for n, b := range bodies {
		var got struct{ Delivery string }
		if err := json.Unmarshal([]byte(b), &got); err != nil || got.Delivery == "" {
			t.Fatalf("%s: %v", b, err)
		}
		event := "firing"
		if n == 6 {
			event = "resolved"
		}
		want := `{"version":1,"delivery":"` + got.Delivery + `","event":"` + event + `","at":"2026-12-01T08:00:00Z",` +
			`"alert":{"id":"g1","episode":"e1","severity":"critical","title":"Website is down","url":"https://beacon.example.com/a/g1"}}`
		if b != want {
			t.Errorf("%d:\n got %s\nwant %s", n, b, want)
		}
		if w.sigs[n] != notify.SignWebhook(olderSecret, []byte(b)) {
			t.Errorf("%d: the signature is %q", n, w.sigs[n])
		}
	}
}

// twin is a channel as the versions between made one of a setting: a quiet default one.
func (i *install) twin(id, typ, setting string, sec map[string]string) store.NotificationChannel {
	i.t.Helper()
	box, names, err := i.service().seal(id, sec)
	if err != nil {
		i.t.Fatal(err)
	}
	at := i.now.Add(-time.Hour)
	c := store.NotificationChannel{ID: id, Name: id, Type: typ, Secrets: box, SecretFields: names, Default: true, Twin: setting, Created: at, Updated: at, By: "beacon"}
	if err := i.st.PutChannel(c, nil, store.AuditEntry{Time: at, Actor: "beacon", Via: "start", Action: "channel_add", Target: id}); err != nil {
		i.t.Fatal(err)
	}
	return i.channel(id)
}

// TestQuietTwinsTakeOver: the channel an earlier version made of a setting, quiet until now, is the one
// that takes over when it sends to the same place, with what somebody named it; one that nobody touched
// follows the setting; one that somebody pointed elsewhere stays quiet.
func TestQuietTwinsTakeOver(t *testing.T) {
	same := map[string]string{"webhook_url": olderSlack}
	for _, tc := range []struct {
		name    string
		prepare func(*install)
		want    string // the channel that takes over
		off     []string
	}{
		{"as it was made", func(i *install) { i.twin("slack", "slack", "slack", same) }, "slack", nil},
		{"renamed, limited and switched off", func(i *install) {
			c := i.twin("slack", "slack", "slack", same)
			c.Name, c.Default, c.Disabled, c.Severities, c.Updated, c.By = "Operations", false, true, []string{"info"}, *i.now, "alice"
			c.Hours = []store.ChannelHours{{StartTime: "09:00", EndTime: "18:00"}}
			if err := i.st.PutChannel(c, nil, store.AuditEntry{Action: "channel_change"}); err != nil {
				i.t.Fatal(err)
			}
		}, "slack", nil},
		{"of an address the setting had before", func(i *install) {
			i.twin("slack", "slack", "slack", map[string]string{"webhook_url": "https://hooks.slack.com/services/T0/B0/before"})
		}, "slack", nil},
		{"pointed elsewhere by somebody", func(i *install) {
			c := i.twin("slack", "slack", "slack", map[string]string{"webhook_url": "https://hooks.slack.com/services/T0/B0/other"})
			c.Updated, c.By = *i.now, "alice"
			if err := i.st.PutChannel(c, nil, store.AuditEntry{Action: "channel_change"}); err != nil {
				i.t.Fatal(err)
			}
		}, "slack-2", []string{"slack"}},
		{"a channel of somebody's own has its id", func(i *install) {
			i.twin("slack", "discord", "", map[string]string{"webhook_url": "https://chat.example.com/x"})
		}, "slack-2", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWire(t)
			i := olderInstall(t, noRules, slackSetting)
			tc.prepare(i)
			s := i.start()
			c := i.channel(tc.want)
			if c.Disabled || !c.Every || len(c.Severities) > 0 || len(c.Hours) > 0 || c.Twin != "slack" {
				t.Errorf("the channel: %+v", c)
			}
			for _, x := range i.st.Channels() {
				if x.Disabled != slices.Contains(tc.off, x.ID) {
					t.Errorf("%s is off: %v", x.ID, x.Disabled)
				}
			}
			s.Notify(alertOf(*i.now, "g1", "critical", ""))
			s.Deliver(context.Background())
			for u := range w.got {
				if u != olderSlack && u != "https://chat.example.com/x" {
					t.Errorf("an alert went to %s, which was told nothing before", u)
				}
			}
			if len(w.got[olderSlack]) != 1 {
				t.Errorf("Slack was told %d times: %v", len(w.got[olderSlack]), w.got)
			}
			n := len(i.st.AuditLog(100))
			if i.start(); len(i.st.AuditLog(100)) != n {
				t.Errorf("a second start did something: %+v", i.st.AuditLog(3))
			}
		})
	}
}

// TestTwoInstancesTakeOver: two that start at once make one channel of each.
func TestTwoInstancesTakeOver(t *testing.T) {
	i := olderInstall(t, bySlackAndHook, bothSettings)
	var start, done sync.WaitGroup
	start.Add(1)
	for range 4 {
		s, mgr := i.service(), i.settings()
		done.Go(func() {
			start.Wait()
			if err := s.TakeOver(context.Background(), mgr); err != nil {
				t.Error(err)
			}
		})
	}
	start.Done()
	done.Wait()
	if chs := i.st.Channels(); len(chs) != 2 {
		t.Errorf("channels: %+v", chs)
	}
	if i.settings().Older() != nil {
		t.Error("the settings still hold them")
	}
}

// TestInterruptedTakeOver: a start that stopped after the channels were made and before the settings were
// cleared is gone on with, by the same channels.
func TestInterruptedTakeOver(t *testing.T) {
	i := olderInstall(t, bySlackAndHook, bothSettings)
	if err := i.service().takeOver(*i.settings().Older()); err != nil {
		t.Fatal(err)
	}
	before := i.st.Channels()
	i.start()
	if after := i.st.Channels(); len(after) != 2 || !reflect.DeepEqual(after, before) {
		t.Errorf("channels: %+v, were %+v", after, before)
	}
}

// slackBody and hookBody are bodies as the versions before kept them until they were taken.
const (
	slackBody = `{"text":"Firing · Critical\nWebsite is down","mrkdwn":false,"unfurl_links":false,"unfurl_media":false,"blocks":[` +
		`{"type":"section","text":{"type":"plain_text","text":"Firing · Critical\nWebsite is down"}},` +
		`{"type":"section","text":{"type":"mrkdwn","text":"\u003chttps://beacon.example.com/a?x=1|Open alert\u003e","verbatim":true}}]}`
	hookBody = `{"version":1,"delivery":"d1","event":"firing","at":"2026-12-01T07:30:00Z","alert":{"id":"g1","episode":"e1","severity":"critical","title":"Website is down","url":"https://beacon.example.com/a/g1"}}`
)

// TestWhatWaitedGoesOn: what the older destinations had not taken yet goes out by their channels, the
// webhook's in the same bytes under the same delivery, in the order it had; and an alert they were told of
// tells them of its recovery.
func TestWhatWaitedGoesOn(t *testing.T) {
	ctx := context.Background()
	w := newWire(t)
	i := olderInstall(t, bySlackAndHook, bothSettings)
	at := i.now.Add(-30 * time.Minute)
	id := store.NoticeID(at, "d1")
	row := func(alert, id, channel, result string, attempts int, sent time.Time) store.NotificationRecord {
		return store.NotificationRecord{ID: id, Alert: alert, Episode: "e1", Event: "firing", To: store.NoticeToRecipients, Channel: channel, At: sent, Result: result, Attempts: attempts}
	}
	at8601 := at.Format(time.RFC3339)
	group := func(id, severity, more string) string {
		return `{"id":"` + id + `","status":"firing","episode":"e1","severity":"` + severity + `","starts_at":"` + at8601 + `",` + more + `}`
	}
	notice := func(delivery, more string) string {
		return `{"delivery":"` + delivery + `","event":"firing","episode":"e1","at":"` + at8601 + `",` + more + `}`
	}
	// g1 waits for the webhook, and was raised from a warning; g2 was told to Slack, and fires; g3 waits for Slack
	i.write(map[string]map[string]string{
		"groups": {
			"g1": group("g1", "critical", `"channel":"none","notify_webhook":true,"webhook_notices":[`+notice("d1", `"retry_at":"`+i.now.Add(20*time.Second).Format(time.RFC3339)+`","body":`+hookBody)+`]`),
			"g2": group("g2", "critical", `"channel":"slack"`),
			"g3": group("g3", "critical", `"channel":"none"`),
		},
		"slack-notices": {
			"g2": `{"episode":"e1"}`,
			"g3": `{"episode":"e1","queue":[` + notice("d3", `"body":`+slackBody) + `]}`,
		},
	})
	old := store.NotificationRecord{ID: store.NoticeID(at.Add(-24*time.Hour), "d0"), Alert: "g2", Episode: "e0", Event: "firing", To: store.NoticeToRecipients, Channel: "slack", Result: store.NoticeDelivered, Attempts: 1}
	if err := i.st.PutNotification(row("g1", id, "notification_webhook", store.NoticeRetrying, 3, at), row("g2", store.NoticeID(at, "d2"), "slack", store.NoticeDelivered, 1, at),
		row("g3", store.NoticeID(at, "d3"), "slack", store.NoticeWaiting, 0, at), old); err != nil {
		t.Fatal(err)
	}

	s := i.start()
	if n := i.st.Notices(); len(n) != 2 || strings.Contains(i.read("groups")+i.read("slack-notices"), "notice") {
		t.Fatalf("what waits: %+v", n)
	}
	same(t, "a delivery that failed", told(t, i.st, "g1", "e1"), "notification-webhook firing retrying 3")
	if g, _ := i.st.Group("g2"); g.Channel != "none" {
		t.Errorf("the alert's chat: %q", g.Channel)
	}
	s.Deliver(ctx)
	if len(w.got[olderHook]) != 0 || len(w.got[olderSlack]) != 1 {
		t.Fatalf("the pause between two tries: %v", w.got)
	}
	var slack struct {
		Text   string
		Blocks []struct{ Text struct{ Text string } }
	}
	if err := json.Unmarshal([]byte(w.got[olderSlack][0]), &slack); err != nil || slack.Text != "Firing · Critical\nWebsite is down" ||
		len(slack.Blocks) != 2 || slack.Blocks[1].Text.Text != "<https://beacon.example.com/a?x=1|Open>" {
		t.Errorf("to Slack: %+v %v", slack, err)
	}
	*i.now = i.now.Add(time.Minute)
	s.Deliver(ctx)
	if got := w.got[olderHook]; len(got) != 1 || got[0] != hookBody {
		t.Fatalf("to the webhook:\n got %q\nwant %s", got, hookBody)
	}
	same(t, "and arrived", told(t, i.st, "g1", "e1"), "notification-webhook firing delivered 4")

	// the recoveries go where the alerts went
	for _, g := range []string{"g1", "g2", "g3"} {
		tr := alertOf(at, g, "critical", "")
		tr.Event, tr.ResolvedAt = "resolved", *i.now
		s.Notify(tr)
	}
	s.Deliver(ctx)
	if len(w.got[olderHook]) != 2 || len(w.got[olderSlack]) != 3 {
		t.Errorf("recoveries: %d to the webhook, %d to Slack", len(w.got[olderHook])-1, len(w.got[olderSlack])-1)
	}
	if r, ok := i.st.Notification("g2", old.ID); !ok || r.To != store.NoticeToRecipients || r.Channel != "slack" {
		t.Errorf("a row of an earlier episode: %+v", r)
	}
}

// TestSlackSaysItTookIt: Slack's own webhook answers ok when it took a message; a page of something in
// between is no answer. What only speaks its format may say anything.
func TestSlackSaysItTookIt(t *testing.T) {
	w := newWire(t)
	m := Message{Event: "firing", Title: "[Firing] Website is down", Text: strings.Repeat("ü", 4000)}
	send := func(u, reply string) error {
		w.got, w.answer = map[string][]string{}, func(*http.Request) (int, string) { return 200, reply }
		return Send(context.Background(), "slack", nil, map[string]string{"webhook_url": u}, m)
	}
	if err := send(olderSlack, "ok\n"); err != nil {
		t.Errorf("taken: %v", err)
	}
	var body struct {
		Blocks []struct{ Text struct{ Text string } }
	}
	if err := json.Unmarshal([]byte(w.got[olderSlack][0]), &body); err != nil || len([]rune(body.Blocks[0].Text.Text)) > 3000 {
		t.Errorf("a block of %d characters: %v", len([]rune(body.Blocks[0].Text.Text)), err)
	}
	for _, reply := range []string{"<html>Sign in to slack-marker</html>", "", "ok" + strings.Repeat("x", 70)} {
		if err := send(olderSlack, reply); err == nil || strings.Contains(err.Error(), "marker") {
			t.Errorf("answered %q: %v", reply, err)
		}
	}
	if err := send("https://chat.example.com/hooks/x", "done"); err != nil {
		t.Errorf("another server that takes Slack's format: %v", err)
	}
}

// TestHowLongIsTried: what took over from an older setting is tried for a week, with pauses of at most ten
// minutes; any other channel, of the same kinds too, for a day, with pauses that grow to an hour.
func TestHowLongIsTried(t *testing.T) {
	hook, slack := map[string]string{"url": olderHook, "signing_secret": olderSecret}, map[string]string{"webhook_url": olderSlack}
	day := []int{1, 2, 4, 8, 16, 32, 60, 60}
	for _, tc := range []struct {
		name, typ string
		secrets   map[string]string
		older     map[string]string
		minutes   []int
		days      int
	}{
		{"a webhook", "webhook", hook, nil, day, 1},
		{"Slack", "slack", slack, nil, day, 1},
		{"the webhook setting's", "webhook", nil, hookSetting, []int{1, 2, 4, 8, 10, 10}, 7},
		{"the Slack setting's", "slack", nil, slackSetting, []int{1, 2, 4, 8, 10, 10}, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			w := newWire(t)
			w.answer = func(*http.Request) (int, string) { return 503, "" }
			i := olderInstall(t, noRules, tc.older)
			s := i.start()
			if tc.older == nil {
				if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{Name: "ops", Type: tc.typ, Default: true, Secrets: tc.secrets}, false); err != nil {
					t.Fatal(err)
				}
			}
			start := *i.now
			s.Notify(alertOf(start, "g1", "critical", ""))
			for n, m := range tc.minutes {
				s.Deliver(ctx)
				if ns := i.st.Notices(); len(ns) != 1 || ns[0].Attempts != n+1 || ns[0].NextAt.Sub(*i.now) != time.Duration(m)*time.Minute {
					t.Fatalf("try %d: %+v, want the next in %d minutes", n+1, ns, m)
				}
				*i.now = i.now.Add(time.Duration(m) * time.Minute)
			}
			*i.now = start.Add(time.Duration(tc.days)*24*time.Hour - time.Minute)
			if s.Deliver(ctx); len(i.st.Notices()) != 1 {
				t.Error("given up too soon")
			}
			*i.now = i.now.Add(maxRetry)
			if s.Deliver(ctx); len(i.st.Notices()) != 0 {
				t.Error("it still waits")
			}
			if got := told(t, i.st, "g1", "e1")[0]; !strings.Contains(got, " firing given_up ") {
				t.Errorf("the record: %s", got)
			}
		})
	}
}

// TestNewAlertBeforeRetries: ninety notices that a receiver refuses for good do not keep a new critical
// alert waiting, by a channel of somebody's own or by one that took over from an older setting.
func TestNewAlertBeforeRetries(t *testing.T) {
	for _, older := range []bool{false, true} {
		t.Run(map[bool]string{true: "took over", false: "somebody's own"}[older], func(t *testing.T) {
			ctx := context.Background()
			w := newWire(t)
			tries := 0
			w.answer = func(r *http.Request) (int, string) {
				tries++
				if strings.Contains(r.Header.Get("X-Test-Body"), "refused-") {
					return 422, ""
				}
				return 200, "ok"
			}
			i := olderInstall(t, noRules, map[bool]map[string]string{true: hookSetting}[older])
			s := i.start()
			if !older {
				if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{Name: "ops", Type: "webhook", Default: true,
					Secrets: map[string]string{"url": olderHook, "signing_secret": olderSecret}}, false); err != nil {
					t.Fatal(err)
				}
			}
			for n := range 90 {
				s.Notify(alertOf(*i.now, "refused-"+strconv.Itoa(n), "critical", ""))
			}
			for range 8 { // until each has been tried so often that it waits as long as it ever does
				for range 5 { // as many a minute as the channel sends, retries half of that
					s.Deliver(ctx)
					*i.now = i.now.Add(time.Minute)
				}
				*i.now = i.now.Add(time.Hour)
			}
			for _, n := range i.st.Notices() {
				if n.Attempts < 7 {
					t.Fatalf("a notice was tried %d times", n.Attempts)
				}
			}
			// every retry is due. One that took over is told of the new alert once half of a minute's messages have
			// gone to retries, the others still to come; somebody's own when they are over, two minutes later
			for range map[bool]int{true: 1, false: 24}[older] {
				s.Deliver(ctx)
				*i.now = i.now.Add(5 * time.Second)
			}
			if n := len(i.st.Notices()); n != 90 {
				t.Fatalf("%d refused notices wait", n)
			}
			s.Notify(alertOf(*i.now, "good", "critical", ""))
			sent := *i.now
			for len(w.got[olderHook]) == 0 && i.now.Sub(sent) < time.Hour {
				s.Deliver(ctx)
				*i.now = i.now.Add(5 * time.Second)
			}
			if after := i.now.Sub(sent); after > 10*time.Second {
				t.Errorf("the alert arrived after %s", after)
			}
			tries = 0
			for range 12 * 10 {
				s.Deliver(ctx)
				*i.now = i.now.Add(5 * time.Second)
			}
			if older && tries < 90 {
				t.Errorf("%d retries in ten minutes, want each notice's", tries)
			}
		})
	}
}

// TestRetriesStopForWhatComes: what is queued while the retries of a slow receiver are under way does not
// wait for the rest of them.
func TestRetriesStopForWhatComes(t *testing.T) {
	ctx := context.Background()
	w := newWire(t)
	refuse := true
	i := olderInstall(t, noRules, hookSetting)
	s := i.start()
	w.answer = func(*http.Request) (int, string) { return map[bool]int{true: 503, false: 200}[refuse], "" }
	for n := range 10 {
		s.Notify(alertOf(*i.now, "old-"+strconv.Itoa(n), "critical", ""))
	}
	s.Deliver(ctx)
	*i.now = i.now.Add(time.Minute)
	tried := 0
	w.answer = func(*http.Request) (int, string) {
		if tried++; tried == 1 { // as the leader's loop does when a notice comes, or a few seconds later
			s.Notify(alertOf(*i.now, "new", "critical", ""))
			s.dispatch(ctx)
		}
		return 200, ""
	}
	s.Deliver(ctx)
	s.Deliver(ctx)
	got := w.got[olderHook]
	if len(got) != 11 || !strings.Contains(got[1], `"id":"new"`) {
		t.Errorf("in the order %q", got)
	}
}

// TestFullDiskAtTheUpgrade: a database that takes no writes when the older settings are to become channels
// loses no alert: they go where they went, what waited too, and the older settings stay stored, for the
// next start. Once it takes writes the channels are stored, with one entry each in the operation log.
func TestFullDiskAtTheUpgrade(t *testing.T) {
	ctx := context.Background()
	w := newWire(t)
	i := olderInstall(t, bySlackAndHook, bothSettings)
	at := i.now.Add(-30 * time.Minute).Format(time.RFC3339)
	i.write(map[string]map[string]string{"groups": {"g1": `{"id":"g1","status":"firing","episode":"e1","severity":"warning","starts_at":"` + at +
		`","channel":"none","notify_webhook":true,"webhook_notices":[{"delivery":"d1","event":"firing","episode":"e1","at":"` + at + `","body":` + hookBody + `}]}`}})
	stored, entries := i.read("settings")+i.read("groups"), len(i.st.AuditLog(100))
	room := testutil.FullDisk(t, i.path)
	var s *Service
	for n := range 2 { // a start, and one more while the disk is still full
		if n > 0 {
			if err := i.st.Close(); err != nil {
				t.Fatal(err)
			}
			var err error
			if i.st, err = store.Open(i.path); err != nil {
				t.Fatal(err)
			}
		}
		var said bytes.Buffer
		s = i.service()
		s.d.Log = slog.New(slog.NewTextHandler(&said, nil))
		mgr := i.settings()
		if err := s.TakeOver(ctx, mgr); err != nil || mgr.Older() != nil {
			t.Fatalf("start %d: %v, left %+v", n+1, err, mgr.Older())
		}
		if i.st.Unsaved() == nil || strings.Count(said.String(), "level=ERROR") != 1 || strings.Contains(said.String(), "marker") {
			t.Errorf("start %d says %s", n+1, said.String())
		}
		if now := i.read("settings") + i.read("groups"); now != stored || i.read("notification-channels") != "" {
			t.Fatalf("start %d changed what is stored", n+1)
		}
		w.got = map[string][]string{}
		s.Deliver(ctx)
		if got := w.got[olderHook]; len(got) != 1 || got[0] != hookBody {
			t.Errorf("start %d: what waited: %q", n+1, got)
		}
		s.Notify(alertOf(*i.now, "g2", "critical", "web"))
		s.Notify(alertOf(*i.now, "g3", "warning", "web"))
		s.Deliver(ctx)
		if len(w.got[olderSlack]) != 1 || len(w.got[olderHook]) != 2 {
			t.Errorf("start %d: alerts went to %v", n+1, w.got)
		}
		if n == 0 { // one of two instances that leads no more forgets what it kept, and has it to do again
			i.st.ForgetKept()
			if err := mgr.Reload(); err != nil || mgr.Older() == nil || len(i.st.Channels()) != 0 {
				t.Errorf("after the lead was lost: %v, channels %+v", err, i.st.Channels())
			}
		}
	}
	room()
	s.saveKept()
	if i.st.Unsaved() != nil || len(i.st.Channels()) != 2 || i.settings().Older() != nil {
		t.Fatalf("with room again: %v, channels %+v", i.st.Unsaved(), i.st.Channels())
	}
	if n := len(i.st.AuditLog(100)) - entries; n != 3 { // two channels and the settings
		t.Errorf("%d entries in the operation log: %+v", n, i.st.AuditLog(5))
	}
	i.start()
	if n := len(i.st.AuditLog(100)) - entries; n != 3 || len(i.st.Channels()) != 2 {
		t.Errorf("the next start did something: %+v", i.st.AuditLog(5))
	}
}

// TestNoReminderByAnOlderDestination: a monitor that asks for reminders sends none to a channel that took
// over from an older setting, which had none; the others have theirs.
func TestNoReminderByAnOlderDestination(t *testing.T) {
	s, e, g, now := remindEnv(t)
	who, every := Actor{Name: "alice", Via: "api"}, true
	if _, err := s.Save(context.Background(), who, Input{ID: "older", Name: "Older", Type: "discord", Every: &every,
		Secrets: map[string]string{"webhook_url": (&receiver{}).server(t).URL}}, false); err != nil {
		t.Fatal(err)
	}
	c, _ := e.Store.Channel("older")
	c.TookOver, c.Twin = true, store.OlderSlack
	if err := e.Store.PutChannel(c, nil, store.AuditEntry{Action: "channel_change"}); err != nil {
		t.Fatal(err)
	}
	s.Notify(bridge.Transition{Event: "firing", Group: g.ID, Episode: g.Episode, Severity: "critical", Service: g.Labels["service"], Title: "down", StartsAt: g.StartsAt})
	sameMinutes(t, "reminders", reminders(t, s, e, g.ID, now, 20), 5, 15)
	for _, row := range told(t, e.Store, g.ID, "") {
		if strings.HasPrefix(row, "older reminder") {
			t.Errorf("reminded: %s", row)
		}
	}
	if !slices.Contains(told(t, e.Store, g.ID, ""), "older firing delivered 1") {
		t.Errorf("the older one was not told: %q", told(t, e.Store, g.ID, ""))
	}
}

// TestBehindIsTheOlderDestinations: a failed alert that waits has Beacon not ready where it was so before,
// for a channel that took over from an older setting, and for no other.
func TestBehindIsTheOlderDestinations(t *testing.T) {
	ctx, every := context.Background(), true
	for _, older := range []bool{true, false} {
		w := newWire(t)
		i := olderInstall(t, noRules, map[bool]map[string]string{true: slackSetting}[older])
		s := i.start()
		if !older {
			if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{Name: "ops", Type: "slack", Every: &every, Secrets: map[string]string{"webhook_url": olderSlack}}, false); err != nil {
				t.Fatal(err)
			}
		}
		w.answer = func(*http.Request) (int, string) { return 503, "" }
		if s.Notify(alertOf(*i.now, "g1", "critical", "")); s.Behind() {
			t.Error("nothing failed yet")
		}
		if s.Deliver(ctx); s.Behind() != older {
			t.Errorf("one failed: behind %v, want %v", s.Behind(), older)
		}
		w.answer = func(*http.Request) (int, string) { return 200, "ok" }
		*i.now = i.now.Add(2 * time.Minute)
		if s.Deliver(ctx); s.Behind() || len(w.got[olderSlack]) != 1 {
			t.Errorf("it arrived: %v, behind %v", w.got, s.Behind())
		}
	}
}

// TestEveryMonitorsChannel: a channel for every monitor's alerts hears of those whose monitor names others,
// counts as somebody for critical alerts, and stays so when who saves it does not say.
func TestEveryMonitorsChannel(t *testing.T) {
	ctx, who := context.Background(), Actor{Name: "alice", Via: "api"}
	ms := []monitor.Monitor{{ID: "web", Name: "Web", Severity: "critical", Channels: []string{"gone"}}}
	s, st, now := newService(t, ms)
	w := newWire(t)
	every := true
	in := Input{Name: "Ops", Type: "discord", Every: &every, Secrets: map[string]string{"webhook_url": olderHook}}
	if len(s.Unheard()) != 1 {
		t.Fatalf("before: %+v", s.Unheard())
	}
	v, err := s.Save(ctx, who, in, false)
	if err != nil || !v.Every || v.Default || len(s.Unheard()) != 0 || s.NeedsRecipients() {
		t.Fatalf("saved: %+v %v, unheard %+v", v, err, s.Unheard())
	}
	if got := s.RouteNames("web"); !slices.Equal(got, []string{"Ops"}) {
		t.Errorf("the monitor's alerts go to %v", got)
	}
	s.Notify(alertOf(*now, "g1", "critical", "web"))
	s.Notify(alertOf(*now, "g2", "critical", "other"))
	s.Deliver(ctx)
	if len(w.got[olderHook]) != 2 || len(st.Notices()) != 0 {
		t.Errorf("delivered %d", len(w.got[olderHook]))
	}
	in.ID, in.Every, in.Secrets, in.Default = "ops", nil, nil, true
	if v, err = s.Save(ctx, who, in, true); err != nil || !v.Every {
		t.Errorf("saved by who does not know of it: %+v %v", v, err)
	}
	every, in.Every = false, &every
	if v, err = s.Save(ctx, who, in, true); err != nil || v.Every {
		t.Errorf("no longer every monitor's: %+v %v", v, err)
	}
}

// TestDeliveriesAreCounted: what channels send is in Beacon's own metrics, a channel that took over from an
// older setting under that setting's name, as before.
func TestDeliveriesAreCounted(t *testing.T) {
	ctx, m, w := context.Background(), metrics.New("test"), newWire(t)
	e := testutil.NewWith(t, func(d *bridge.Deps) { d.Metrics = m })
	now := time.Now()
	s, err := New(Deps{Store: e.Store, Bridge: e.Bridge, Key: make([]byte, 32), Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ops", "older"} {
		if _, err := s.Save(ctx, Actor{Name: "alice", Via: "api"}, Input{ID: name, Name: name, Type: "slack", Default: true, Secrets: map[string]string{"webhook_url": olderSlack}}, false); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := e.Store.Channel("older")
	c.TookOver, c.Twin = true, store.OlderSlack
	if err := e.Store.PutChannel(c, nil, store.AuditEntry{Action: "channel_change"}); err != nil {
		t.Fatal(err)
	}
	s.Notify(alertOf(now, "g1", "critical", ""))
	w.answer = func(*http.Request) (int, string) { return 503, "" }
	s.Deliver(ctx)
	w.answer = func(*http.Request) (int, string) { return 200, "ok" }
	now = now.Add(time.Minute)
	s.Deliver(ctx)
	page := httptest.NewRecorder()
	m.ServeHTTP(page, httptest.NewRequest("GET", "/metrics", nil))
	for _, channel := range []string{"channel:ops", "slack"} {
		for _, result := range []string{"ok", "error"} {
			if line := `beacon_notifications_total{channel="` + channel + `",result="` + result + `"} 1`; !strings.Contains(page.Body.String(), line+"\n") {
				t.Errorf("no %s in\n%s", line, page.Body)
			}
		}
	}
}
