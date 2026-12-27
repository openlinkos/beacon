package api

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// TestOpenAPIDescribesJobsOfAnAlert: a saved job's run for an alert is an event of the alert's timeline
// (GET /alerts/{id}/timeline), and openapi.yaml has its kind, its fields and every way it may go.
func TestOpenAPIDescribesJobsOfAnAlert(t *testing.T) {
	t.Parallel()
	type property struct {
		Enum  []string `yaml:"enum"`
		Items struct {
			Properties map[string]struct {
				Enum []string `yaml:"enum"`
			} `yaml:"properties"`
		} `yaml:"items"`
	}
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]property `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(openAPI, &spec); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(bridge.Event{At: time.Now(), Kind: "job", By: "alice", ID: "d1", Text: "no access", Rule: "restart", RuleName: "Restart", TargetName: "Restart nginx",
		FailureReason: "no_access", Job: "20260101-000000-aaaaaa", Machines: []string{"web"}, Result: store.CallRefused})
	if err != nil {
		t.Fatal(err)
	}
	var event map[string]any
	if err := json.Unmarshal(b, &event); err != nil {
		t.Fatal(err)
	}
	described := spec.Components.Schemas["Timeline"].Properties["events"].Items.Properties
	for name := range event {
		if _, ok := described[name]; !ok {
			t.Errorf("an event of an alert's timeline has %s, which openapi.yaml does not", name)
		}
	}
	if !slices.Contains(described["kind"].Enum, "job") {
		t.Error("openapi.yaml lacks the kind job")
	}
	for _, result := range []string{"pending", store.CallRunning, "ok", "failed", store.CallSkipped, store.CallRefused} {
		if !slices.Contains(described["result"].Enum, result) {
			t.Errorf("openapi.yaml lacks the result %s", result)
		}
	}
}
