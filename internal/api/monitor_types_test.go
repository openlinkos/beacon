package api

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/monitor"
)

// TestOpenAPIMonitorTypes keeps the types the description lists, and their settings, in step with the
// monitor model.
func TestOpenAPIMonitorTypes(t *testing.T) {
	t.Parallel()
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []string `yaml:"enum"`
				} `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(openAPI, &doc); err != nil {
		t.Fatal(err)
	}
	props := doc.Components.Schemas["Monitor"].Properties
	if !slices.Equal(props["type"].Enum, monitor.Types) {
		t.Errorf("Monitor.type lists %v, the model %v", props["type"].Enum, monitor.Types)
	}
	for _, ty := range monitor.Types {
		// push, group and tailscale monitors have no settings of their own
		if _, ok := props[ty]; !ok && ty != monitor.TypePush && ty != monitor.TypeGroup && ty != monitor.TypeTailscale {
			t.Errorf("Monitor has no settings for %s", ty)
		}
	}
}
