package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

func TestOpenConfigMigratesOnce(t *testing.T) {
	st, _ := quick.Store(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	cfg := config.Defaults()

	cdb := openConfig(&cfg, st, nil, log)
	if cdb.Version() != 0 || len(cdb.Monitors()) != 0 {
		t.Fatalf("a first start holds nothing: ver=%d", cdb.Version())
	}
	migrateMonitors(ctx, cdb, log)
	if cdb.Version() != 0 {
		t.Errorf("nothing to migrate makes no version: %d", cdb.Version())
	}
	set, _ := json.Marshal([]map[string]any{{"targets": []string{"https://example.com/"}, "labels": map[string]string{"module": "m", "service": "example.com"}}})
	if _, err := st.CommitConfig(store.ConfigChange{Action: "import"}, []store.ConfigWrite{{Key: "targets/all-web", Value: set}}); err != nil {
		t.Fatal(err)
	}
	cdb = openConfig(&cfg, st, nil, log)
	migrateMonitors(ctx, cdb, log)
	if h, _ := cdb.History(configdb.HistoryFilter{}); len(h) != 2 || h[0].Action != "migrate" || h[0].Via != "start" || h[0].Actor != "beacon" {
		t.Fatalf("history: %+v", h)
	}
	migrateMonitors(ctx, openConfig(&cfg, st, nil, log), log)
	if cdb2 := openConfig(&cfg, st, nil, log); cdb2.Version() != 2 || len(cdb2.Monitors()) != 1 {
		t.Errorf("a restart migrates nothing more: ver=%d", cdb2.Version())
	}
}

func TestConfigCommand(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{{"config"}, {"config", "import"}, {"config", "export"}, {"config", "revert", "x"}, {"config", "sideways"}, {"config", "history", "extra"},
		{"config", "recipients"}, {"config", "recipients", "set", "Alice"}, {"config", "recipients", "set", "-feishu", "ou_1"}, {"config", "recipients", "remove"}, {"config", "recipients", "list", "x"}} {
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	errb.Reset()
	if code := run([]string{"config", "import", t.TempDir()}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "holds no configuration") {
		t.Errorf("an empty directory: %d %s", code, errb.String())
	}
	var w bytes.Buffer
	printChange(&w, store.ConfigChange{Version: 3, Action: "import", Items: []store.ConfigItem{{Kind: "location", Key: "edge-1", Op: "added"}, {Kind: "module", Key: "tcp", Op: "removed"}}}, false)
	if w.String() != "version 3: import of 2 items\n  + location edge-1\n  - module tcp\n" {
		t.Errorf("printChange: %q", w.String())
	}
}

func TestUsageAndRemovedCheckConfig(t *testing.T) {
	var out, errb bytes.Buffer
	if run(nil, &out, &errb) != 2 || run([]string{"bogus"}, &out, &errb) != 2 {
		t.Error("usage errors exit 2")
	}
	if run([]string{"check-config"}, &out, &errb) != 2 {
		t.Error("removed check-config command must exit 2")
	}
	if run([]string{"version"}, &out, &errb) != 0 || !strings.Contains(out.String(), "beacon") {
		t.Error("version")
	}
	if run([]string{"drill", "sideways"}, &out, &errb) != 2 || run([]string{"token", "create"}, &out, &errb) != 2 {
		t.Error("bad subcommands exit 2")
	}
}

// TestAgentAndUserForms: what these commands do not understand is refused with their forms before the service is asked.
func TestAgentAndUserForms(t *testing.T) {
	for _, args := range [][]string{
		{"agent", "role"}, {"agent", "role", "helper"}, {"agent", "role", "helper", "king"}, {"agent", "role", "helper", "custom"}, {"agent", "role", "helper", "owner", "-scopes", "status:read"},
		{"agent", "until", "helper"}, {"agent", "token"}, {"agent", "ssh-key", "helper", "add"}, {"agent", "ssh-key", "helper", "drop", "x"},
		{"user", "group"}, {"user", "group", "add"}, {"user", "group", "put", "dba"}, {"user", "group", "rename", "a", "b"},
	} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 || !strings.Contains(errb.String(), args[0]+" "+args[1]) {
			t.Errorf("%v: %d %s", args, code, errb.String())
		}
	}
}
