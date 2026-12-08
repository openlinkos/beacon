package bridge_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/testutil"
)

// Beacon's own probe location gets no token: its probe runs in Beacon. Turned off, a stored location of
// the same id is enrolled as any other.
func TestNoTokenForBeaconsOwnLocation(t *testing.T) {
	cat := &catalog.Catalog{Locations: []catalog.Location{{ID: "beacon", Name: "Beacon", Region: "overseas"}}}
	e := testutil.NewWith(t, func(d *bridge.Deps) { d.Catalog = func() *catalog.Catalog { return cat } })
	cfg := config.Config{Language: "en", BuiltinProbe: config.BuiltinProbe{Enabled: true}}
	e.Bridge.UpdateConfig(bridge.RuntimeDeps{Config: &cfg})
	root := bridge.Actor{Name: "cli:root", Via: "cli"}
	if _, err := e.Bridge.EnrollNode(context.Background(), root, "probe", "beacon", false); !errors.Is(err, bridge.ErrBadInput) {
		t.Fatalf("enrolling Beacon's own location: %v", err)
	}
	cfg.BuiltinProbe.Enabled = false
	e.Bridge.UpdateConfig(bridge.RuntimeDeps{Config: &cfg})
	if _, err := e.Bridge.EnrollNode(context.Background(), root, "probe", "beacon", false); err != nil {
		t.Fatalf("enrolling a stored location called beacon: %v", err)
	}
}
