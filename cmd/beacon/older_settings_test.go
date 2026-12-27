package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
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

func olderOf(t *testing.T, st *store.Store, key []byte, mgr *config.Manager, log *slog.Logger) *takeOver {
	t.Helper()
	older, err := newTakeOver(st, key, mgr, log)
	if err != nil {
		t.Fatal(err)
	}
	return older
}

// A start of one instance makes channels of the older settings before it handles anything, and logs no
// value of theirs; the next has nothing to do.
func TestStartTakesOlderSettingsOver(t *testing.T) {
	st, key, open := olderStore(t)
	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	for range 2 {
		mgr := open()
		if <-olderOf(t, st, key, mgr, log).begin(t.Context()); mgr.Older() != nil {
			t.Fatalf("left %+v", mgr.Older())
		}
	}
	if chs := st.Channels(); len(chs) != 1 || chs[0].ID != "slack" || chs[0].Version != 1 {
		t.Errorf("channels: %+v", chs)
	}
	if s := said.String(); strings.Contains(s, "marker") || strings.Count(s, "is a notification channel now") != 1 {
		t.Errorf("the log: %s", s)
	}
}

// Of two instances the one that leads does it, before its router handles an alert, also of what the other
// stored since this one started.
func TestLeaderTakesOlderSettingsOver(t *testing.T) {
	st, key, open := olderStore(t)
	mgr := open() // a standby that started before somebody set Slack at the other, of an older version
	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	older := olderOf(t, st, key, mgr, slog.New(slog.DiscardHandler))
	if err := mgr.Reload(); err != nil { // as the router's task does first
		t.Fatal(err)
	}
	if older.lead(t.Context()); len(st.Channels()) != 1 || mgr.Older() != nil {
		t.Errorf("channels %+v, left %+v", st.Channels(), mgr.Older())
	}
}

// Without older settings a new leader does nothing and waits for nothing, also when its database cannot be
// read.
func TestLeaderWithoutOlderSettings(t *testing.T) {
	st, key, open := olderStore(t)
	mgr := open()
	older := olderOf(t, st, key, mgr, slog.New(slog.DiscardHandler))
	older.do = func(context.Context) error { t.Error("it did something"); return nil }
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if older.lead(t.Context()); time.Since(began) >= takeOverPatient || older.failed.Load() {
		t.Errorf("it waited %s, failed %v", time.Since(began), older.failed.Load())
	}
}

// A takeover that fails or hangs stops neither the start nor a leader's router; Beacon says that it is not
// ready, and tries again until it is done or the lead is lost.
func TestFailedTakeOverStopsNothing(t *testing.T) {
	st, key, open := olderStore(t)
	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	var said syncBuffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	mgr := open()
	ch, err := channels.New(channels.Deps{Store: st, Key: key, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	older := olderOf(t, st, key, mgr, log)
	older.again = time.Millisecond
	do, tries, allow := older.do, atomic.Int32{}, atomic.Bool{}
	older.do = func(ctx context.Context) error {
		if tries.Add(1); !allow.Load() {
			return errors.New("the database is away")
		}
		return do(ctx)
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: after %d tries; the log: %s", what, tries.Load(), said.String())
			}
		}
	}
	<-older.begin(t.Context())
	if why := older.notReady(ch); why != bridge.NotTakenOver {
		t.Errorf("not ready as %q", why)
	}
	wait("tried again", func() bool { return tries.Load() > 3 })
	allow.Store(true)
	wait("done", func() bool { return mgr.Older() == nil })
	wait("ready", func() bool { return older.notReady(ch) == "" })
	if s := said.String(); !strings.Contains(s, "level=ERROR") || strings.Contains(s, "marker") || !strings.Contains(s, "in=4ms") {
		t.Errorf("the log: %s", s)
	}

	testutil.OlderSettings(t, st, key, "null", olderSlackSetting)
	if err := mgr.Reload(); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	older.do = func(context.Context) error { <-release; return errors.New("no") }
	term, lost := context.WithCancel(t.Context())
	began := time.Now()
	if older.lead(term); time.Since(began) > takeOverPatient+3*time.Second {
		t.Errorf("a leader waited %s", time.Since(began))
	}
	lost()
	close(release)
	if older.lead(term); older.notReady(ch) != "" { // who leads now says so
		t.Error("a lost lead leaves it not ready")
	}
}
