package store

import (
	"slices"
	"testing"
	"time"
)

// Every agent's preset gives the vault's scope, whatever its owner's role; a custom agent has it only
// when chosen. People gain no scope.
func TestAgentsHoldTheVaultScope(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "alice")
	invite(t, s, "vera", "viewer")
	for _, a := range []Agent{
		{Name: "reader", Owner: "vera", Preset: "readonly", CreatedBy: "vera"},
		{Name: "plain", Owner: "vera", Preset: PresetCustom, Scopes: []string{"status:read"}, CreatedBy: "alice"},
		{Name: "chosen", Owner: "vera", Preset: PresetCustom, Scopes: []string{"status:read", VaultScope}, CreatedBy: "alice"},
	} {
		if _, err := s.CreateAgent(a); err != nil {
			t.Fatal(a.Name, err)
		}
		if _, _, err := s.CreateAgentToken(a.Name, time.Hour, "vera"); err != nil {
			t.Fatal(a.Name, err)
		}
	}
	for name, want := range map[string]bool{"reader": true, "plain": false, "chosen": true} {
		p, ok := s.Principal("agent:" + name)
		if !ok || p.Has(VaultScope) != want || p.Has("machines:ssh") {
			t.Errorf("%s: %v %v", name, ok, p.Scopes)
		}
	}
	if slices.Contains(RoleScopes("viewer"), VaultScope) || slices.Contains(PresetScopes("readonly"), VaultScope) {
		t.Error("roles and presets themselves are unchanged")
	}
	if p, ok := s.AccountPrincipal("vera"); !ok || p.Has(VaultScope) {
		t.Errorf("a viewer person: %v", p.Scopes)
	}
}
