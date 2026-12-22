package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// A new install's rules let a critical alert mute the warning about the same thing, not another
// machine's: rules of people's own often name no service, or one for all of their machines.
func TestDefaultInhibitionIsOfOneMachine(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg, err := routerConfig(config.Defaults().Routing)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	told := map[string]bool{}
	r := router.New(cfg, st, sinkFunc{
		hook: func(_ context.Context, w alertmanager.Webhook) error {
			for _, a := range w.Alerts {
				told[a.Labels["machine"]+" "+a.Labels["severity"]] = true
			}
			return nil
		},
		silenced: func(context.Context, alertmanager.Webhook, store.SilenceRecord) error { return nil },
		watchdog: func() {},
	}, func() time.Time { return now }, nil)
	for _, l := range []string{"web-1 critical", "web-1 warning", "db-1 warning"} {
		machine, severity, _ := strings.Cut(l, " ")
		if err := r.Ingest("", []router.Postable{{Labels: map[string]string{"alertname": "DiskFull", "machine": machine, "severity": severity}, StartsAt: now, EndsAt: now.Add(time.Hour)}}); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Minute)
	r.Flush(context.Background())
	if !told["web-1 critical"] || told["web-1 warning"] || !told["db-1 warning"] {
		t.Errorf("told of %v", told)
	}
}
