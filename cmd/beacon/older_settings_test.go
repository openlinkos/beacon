package main

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

func olderStore(t *testing.T) (*store.Store, []byte, func() *config.Manager) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "beacon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key := bytes.Repeat([]byte{0x5a}, 32)
	open := func() *config.Manager {
		mgr, err := config.OpenManager(st, key, config.Seed{PublicURL: "https://beacon.example.com"})
		if err != nil {
			t.Fatal(err)
		}
		return mgr
	}
	open()
	return st, key, open
}

var olderSlackSetting = map[string]string{"slack_webhook_url": "https://hooks.slack.com/services/T0/B0/marker"}

// A start of one instance makes channels of the older settings before it handles anything, and logs no
// value of theirs; the next has nothing to do.
func TestStartTakesOlderSettingsOver(t *testing.T) {
	st, key, open := olderStore(t)
	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	for range 2 {
		mgr := open()
		if err := takeOver(context.Background(), st, key, mgr, log); err != nil || mgr.Older() != nil {
			t.Fatalf("%v, left %+v", err, mgr.Older())
		}
	}
	if chs := st.Channels(); len(chs) != 1 || chs[0].ID != "slack" || chs[0].Version != 1 {
		t.Errorf("channels: %+v", chs)
	}
	if s := said.String(); strings.Contains(s, "marker") || strings.Count(s, "is a notification channel now") != 1 {
		t.Errorf("the log: %s", s)
	}
}

// Of two instances the one that leads does it, before the first of its tasks begins, also of what the
// other stored since this one started; the tasks after it find it done.
func TestLeaderTakesOlderSettingsOver(t *testing.T) {
	st, key, open := olderStore(t)
	mgr := open() // a standby that started before somebody set Slack at the other, of an older version
	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	once := leading(st, key, mgr, slog.New(slog.DiscardHandler))
	var ran atomic.Int32
	var done sync.WaitGroup
	for range 5 {
		task := once(func(context.Context) {
			ran.Add(1)
			if len(st.Channels()) != 1 || mgr.Older() != nil {
				t.Error("a task began before the channel was there")
			}
		})
		done.Go(func() { task(context.Background()) })
	}
	done.Wait()
	if ran.Load() != 5 {
		t.Errorf("%d tasks ran", ran.Load())
	}
	lost, cancel := context.WithCancel(context.Background())
	cancel()
	once(func(context.Context) { t.Error("a task ran after the lead was lost") })(lost)
}
