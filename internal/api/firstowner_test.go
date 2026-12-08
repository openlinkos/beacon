package api

import (
	"bytes"
	"net/url"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
)

// TestSetupTakesTheBrowsersLanguage: the setup page sends the first owner's browser's language and time
// zone, which become those of an install that was not given its own; an invitation's do not.
func TestSetupTakesTheBrowsersLanguage(t *testing.T) {
	e, c, _, srv := signInEnv(t)
	mgr, err := config.OpenManager(e.Store, bytes.Repeat([]byte{0x5a}, 32), config.Seed{})
	if err != nil {
		t.Fatal(err)
	}
	srv.Settings = mgr
	if cfg, _ := mgr.Current(); cfg.Language != "zh" || cfg.Timezone != "Asia/Shanghai" {
		t.Fatalf("Beacon's defaults: %s %s", cfg.Language, cfg.Timezone)
	}
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	owner := &browser{c: c}
	if status, out := owner.do("POST", "/api/v1/links/"+url.PathEscape(code),
		`{"username": "alice", "password": "correct horse battery", "language": "en", "timezone": "America/New_York"}`); status != 200 {
		t.Fatalf("setting up: %d %v", status, out)
	}
	if cfg, _ := mgr.Current(); cfg.Language != "en" || cfg.Timezone != "America/New_York" {
		t.Errorf("after the first owner: %s %s", cfg.Language, cfg.Timezone)
	}
}
