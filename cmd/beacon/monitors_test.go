package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// The settings and the monitors are held to the channels' hours: neither may leave critical alerts with
// nobody to go to at some hour. The settings' check runs while they are held, so it must not read them.
func TestChangesKeepCriticalAlertsHeard(t *testing.T) {
	e := testutil.New(t) // its alerts go to a group bot
	ctx := context.Background()
	key := bytes.Repeat([]byte{0x5a}, 32)
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cdb := configdb.Open(configdb.Deps{Store: e.Store})
	ch, err := newChannels(e.Store, e.Bridge, key, cdb, mgr, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ch.Save(ctx, channels.Actor{Name: "alice", Via: "api"}, channels.Input{Name: "Day", Type: "discord", Default: true,
		Secrets: map[string]string{"webhook_url": "http://127.0.0.1:9/x"}, Hours: []store.ChannelHours{{StartTime: "09:00", EndTime: "18:00"}}}, false); err != nil {
		t.Fatalf("the recipients have the rest of the day: %v", err)
	}
	refused := make(chan error, 1)
	go func() {
		cur, _ := mgr.Current()
		next := *cur
		next.Escalation = map[string]config.Policy{"critical": {Channel: "none"}, "warning": {Channel: "none"}, "info": {Channel: "none"}}
		_, _, err := mgr.Update(ctx, "alice", "api", config.SettingsInput{Settings: &next})
		refused <- err
	}()
	select {
	case err := <-refused:
		if err == nil || !strings.Contains(err.Error(), "critical alerts would reach nobody from Sunday 18:00 to Monday 09:00") {
			t.Errorf("the settings: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the check of the settings waits for the settings")
	}
}
