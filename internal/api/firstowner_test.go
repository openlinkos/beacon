package api

import (
	"bytes"
	"fmt"
	"net/url"
	"testing"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// TestSetupTakesLanguageAndZone: the setup link says that the install was given neither language nor time
// zone, and those its page sends become the install's; an invitation does not ask.
func TestSetupTakesLanguageAndZone(t *testing.T) {
	t.Parallel()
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
	if status, out := owner.do("GET", "/api/v1/links/"+url.PathEscape(code), ""); status != 200 || fmt.Sprint(out["choose"]) != "[language timezone]" {
		t.Fatalf("the setup link: %d %v", status, out)
	}
	if status, out := owner.do("POST", "/api/v1/links/"+url.PathEscape(code),
		`{"username": "alice", "password": "correct horse battery", "language": "en", "timezone": "America/New_York"}`); status != 200 {
		t.Fatalf("setting up: %d %v", status, out)
	}
	if cfg, _ := mgr.Current(); cfg.Language != "en" || cfg.Timezone != "America/New_York" {
		t.Errorf("after the first owner: %s %s", cfg.Language, cfg.Timezone)
	}
	invite, _, err := e.Store.CreateInvitation("viewer", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if err != nil {
		t.Fatal(err)
	}
	if status, out := owner.do("GET", "/api/v1/links/"+url.PathEscape(invite), ""); status != 200 || out["kind"] != "invite" || out["choose"] != nil {
		t.Errorf("an invitation: %d %v", status, out)
	}
}
