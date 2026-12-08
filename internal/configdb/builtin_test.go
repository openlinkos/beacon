package configdb

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/catalog"
)

// Beacon's own probe location is in the catalogue in force while the settings have it, beside the stored
// locations, and is never stored, exported or changed as one of them.
func TestBuiltinLocation(t *testing.T) {
	e := newEnv(t)
	own := &catalog.Location{ID: "beacon", Name: "Beacon", Region: "overseas"}
	if err := e.s.SetBuiltin(own); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Put(ctx, api, KindLocation, "edge-1", json.RawMessage(`{"name":"Germany - Frankfurt","region":"overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.s.Catalog().Location("beacon"); !ok || e.s.check() != nil {
		t.Fatalf("the catalogue in force lacks Beacon's own location: %v %v", e.s.Catalog().Locations, e.s.check())
	}
	v, err := e.s.Get(KindLocation, "")
	if err != nil || v.Builtin != "beacon" || len(v.Locations) != 2 {
		t.Fatalf("the list of locations: %+v %v", v, err)
	}
	// A monitor may name it, and is checked from it.
	m := json.RawMessage(`{"name":"web","type":"http","target":"https://example.com/","locations":["beacon"]}`)
	if _, err := e.s.Put(ctx, api, KindMonitor, "web", m, ""); err != nil {
		t.Fatal(err)
	}
	if got := e.s.Targets().For("beacon", "overseas", []string{"beacon", "edge-1"}); len(got) != 1 {
		t.Errorf("Beacon's own location checks %v", got)
	}

	files, _, err := e.s.Export()
	if err != nil || strings.Contains(files["catalog/locations.yaml"], "beacon") || !strings.Contains(files["catalog/locations.yaml"], "edge-1") {
		t.Errorf("the export: %q %v", files["catalog/locations.yaml"], err)
	}
	for _, try := range []func() error{
		func() error {
			_, err := e.s.Put(ctx, api, KindLocation, "beacon", json.RawMessage(`{"name":"x","region":"overseas"}`), "")
			return err
		},
		func() error { _, err := e.s.Delete(ctx, api, KindLocation, "beacon", ""); return err },
		func() error {
			_, err := e.s.Import(ctx, api, Files{"catalog/locations.yaml": "locations: [{id: beacon, name: x, region: overseas}]\n"}, "", true)
			return err
		},
	} {
		if err := try(); err == nil || !strings.Contains(err.Error(), "Beacon's own") {
			t.Errorf("a change of Beacon's own location as a stored one: %v", err)
		}
	}

	// It goes only once no monitor names it.
	if err := e.s.CheckBuiltin(nil); err == nil || !strings.Contains(err.Error(), "web") {
		t.Errorf("turning it off while a monitor names it: %v", err)
	}
	if _, err := e.s.Delete(ctx, api, KindMonitor, "web", ""); err != nil {
		t.Fatal(err)
	}
	if err := e.s.CheckBuiltin(nil); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetBuiltin(nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.s.Catalog().Location("beacon"); ok || e.s.State().Builtin != "" {
		t.Error("Beacon's own location stayed")
	}

	// A stored location with its id keeps it from coming.
	if _, err := e.s.Put(ctx, api, KindLocation, "beacon", json.RawMessage(`{"name":"The centre","region":"overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	if err := e.s.CheckBuiltin(own); !errors.Is(err, errBuiltinTaken) {
		t.Errorf("CheckBuiltin with a stored location of its id: %v", err)
	}
	if err := e.s.SetBuiltin(own); !errors.Is(err, errBuiltinTaken) || e.s.State().Builtin != "" {
		t.Errorf("SetBuiltin with a stored location of its id: %v", err)
	}
}
