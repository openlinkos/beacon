package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// A delivery is kept with the identity of the destination it went to: the same after a restart, another
// once the address or the credential is another, and told to nobody.
func TestDeliveriesKeepTheirDestinationsIdentity(t *testing.T) {
	e := newEnv(t)
	const channel = "webhook"
	deps := e.b.d
	deps.Bot = e.bot
	oldConfig := *deps.Config
	oldConfig.Secrets.FeishuWebhookURL = "https://notifications.example.com/one"
	oldConfig.Secrets.FeishuWebhookSecret = "isolated receiver secret"
	deps.Config = &oldConfig
	b := New(deps)
	g := store.Group{ID: GroupID("delivery readiness"), Severity: "critical", Status: "firing", StartsAt: e.now}
	b.noteTry(&g, channel, b.deliveryRoutes[channel], nil)
	if err := deps.Store.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	kept := latestNotification(&g, channel)
	if kept.Result != "ok" || kept.RouteID == "" || strings.Contains(kept.RouteID, oldConfig.Secrets.FeishuWebhookSecret) {
		t.Fatal("delivery route identity is missing or exposes its secret")
	}
	if got := New(deps).deliveryRoutes[channel]; got != kept.RouteID {
		t.Fatalf("a restart gave the same destination another identity: %q", got)
	}

	newConfig := oldConfig
	newConfig.Secrets.FeishuWebhookURL = "https://notifications.example.com/two"
	deps.Config = &newConfig
	newBridge := New(deps)
	moved := newBridge.deliveryRoutes[channel]
	rotatedConfig := newConfig
	rotatedConfig.Secrets.FeishuWebhookSecret = "rotated isolated receiver secret"
	deps.Config = &rotatedConfig
	if rotated := New(deps).deliveryRoutes[channel]; moved == "" || rotated == "" || moved == kept.RouteID || rotated == moved {
		t.Fatal("another address or credential kept the former destination's identity")
	}
	e.now = e.now.Add(2 * time.Second)
	newBridge.noteTry(&g, channel, moved, errors.New("fixture rejected delivery"))
	if err := deps.Store.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	if got := latestNotification(&g, channel); got.Result != "failed" || got.RouteID != moved {
		t.Fatalf("the latest delivery is not the failure of the present destination: %+v", got)
	}

	timeline, err := newBridge.Timeline(context.Background(), g.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(timeline.Events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), g.Notifications[0].RouteID) || strings.Contains(string(public), newConfig.Secrets.FeishuWebhookURL) {
		t.Fatal("the timeline exposed private notification routing metadata")
	}
}

func TestRecordedChatAcceptanceReplacesLegacyTimelineEvent(t *testing.T) {
	now := time.Now()
	g := store.Group{Channel: "app", ChannelAt: now.Add(-time.Second), Notifications: []store.Notification{
		{Channel: "app", At: now, Result: "ok", RouteID: "fixture route identity"},
	}}
	events := notificationEvents(&g)
	found := 0
	for _, event := range events {
		if event.Via == "app" {
			found++
			if !event.At.Equal(now) || event.Kind != "notified" {
				t.Fatalf("the recorded acceptance was altered: %+v", event)
			}
		}
	}
	if found != 1 {
		t.Fatalf("the recorded acceptance appears %d times, want 1", found)
	}
}

func TestCriticalDeviceAcknowledgementBelongsToExactPushoverSubmission(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	deps := e.b.d
	cfg := *deps.Config
	cfg.Secrets.PushoverUserKey = "isolated recipient"
	cfg.Escalation = map[string]config.Policy{"critical": {Channel: "none", InitialPushover: true, Pushover: config.Duration(time.Second)}}
	deps.Config = &cfg
	b := New(deps)
	w := hook("firing", "critical", "f1")
	id := GroupID(w.GroupKey)
	if err := b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	latest := func() (episode string, n store.Notification) {
		g, _ := e.st.Group(id)
		return g.Episode, latestNotification(&g, "pushover")
	}
	episode, initial := latest()
	if episode == "" || initial.RouteID == "" || initial.RouteID != b.deliveryRoutes["pushover"] || initial.Result != "ok" ||
		!initial.DeviceAcknowledgedAt.IsZero() {
		t.Fatalf("provider acceptance was missing or incorrectly verified the device: %+v", initial)
	}
	e.push.acked = true
	e.now = e.now.Add(receiptEvery)
	b.Tick(ctx)
	at := e.now
	if ep, got := latest(); ep != episode || !got.DeviceAcknowledgedAt.Equal(at) {
		t.Fatalf("provider response did not bind to its accepted submission: %+v", got)
	}
	if _, err := b.Ack(ctx, id, Actor{Name: "Night shift", Key: "user:night-shift", Via: "console"}, "Taking over"); err != nil {
		t.Fatal(err)
	}
	if ep, got := latest(); ep != episode || !got.DeviceAcknowledgedAt.Equal(at) {
		t.Fatalf("device acknowledgement did not survive takeover: %+v", got)
	}
	e.now = e.now.Add(cfg.AckTTL.D() + time.Second)
	b.Tick(ctx)
	e.now = e.now.Add(time.Second)
	b.Tick(ctx)
	if ep, got := latest(); ep != episode || !got.At.After(initial.At) ||
		got.Result != "ok" || !got.DeviceAcknowledgedAt.IsZero() {
		t.Fatalf("a later page in the same episode inherited the first response: %+v", got)
	}
	e.now = e.now.Add(time.Minute)
	w.Status = "resolved"
	if err := b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	w.Status = "firing"
	if err := b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	if ep, got := latest(); ep == "" || ep == episode ||
		got.RouteID != b.deliveryRoutes["pushover"] || got.Result != "ok" || !got.DeviceAcknowledgedAt.IsZero() {
		t.Fatalf("a new episode inherited an earlier device acknowledgement: %+v", got)
	}
}

// A failed delivery of a channel that takes every monitor's alerts makes Beacon not ready while it waits.
func TestReadyWhileAChannelIsBehind(t *testing.T) {
	e := newEnv(t)
	behind := true
	e.b.OnChannelsBehind(func() bool { return behind })
	if ok, why := e.b.Ready(); ok || len(why) != 1 || why[0] != "a notification channel has a failed delivery waiting to retry" {
		t.Errorf("behind: %v %v", ok, why)
	}
	behind = false
	if ok, why := e.b.Ready(); !ok {
		t.Errorf("no longer behind: %v", why)
	}
}

// Where only the monitors' channels tell of critical alerts, the phone still rings when nobody has
// acknowledged one by then, as it did after a webhook or Slack of the older settings.
func TestPhoneAfterChannelsAlone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.Config.Escalation["critical"] = config.Policy{Channel: "none", Pushover: config.Duration(15 * time.Minute)}
	if err := e.b.HandleWebhook(ctx, hook("firing", "critical", "f1")); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		wait time.Duration
		sent int
	}{{14 * time.Minute, 0}, {time.Minute, 1}, {time.Minute, 1}} {
		e.now = e.now.Add(step.wait)
		e.b.Tick(ctx)
		if len(e.push.sent) != step.sent || len(e.fs.sends) != 0 || len(e.bot.texts) != 0 {
			t.Fatalf("at %s: %d pages, %d cards, %d texts", e.now, len(e.push.sent), len(e.fs.sends), len(e.bot.texts))
		}
	}
}
