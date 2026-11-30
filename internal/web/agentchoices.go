package web

import (
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// The choices the console offers when making or changing an agent (workspace_identity.go) and on the
// OAuth consent page (oauth.go): presets within a role, scopes, token lifetimes.

// presetOptions are the presets within role, the strongest selected unless selected names one.
func (s *Server) presetOptions(role, selected string) []option {
	if selected == "" {
		selected = store.PresetFor(role)
	}
	var out []option
	for _, p := range store.Presets {
		if role == "" || store.PresetWithin(p, role) {
			out = append(out, option{Value: p, Label: s.presetName(p), Help: strings.Join(activeAgentScopes(store.PresetScopes(p)), ", "), Selected: p == selected})
		}
	}
	return out
}

// reservedAgentScope is a scope no route takes yet: the console does not offer it.
const reservedAgentScope = "incidents:write"

func activeAgentScopes(scopes []string) []string {
	return slices.DeleteFunc(slices.Clone(scopes), func(scope string) bool { return scope == reservedAgentScope })
}
