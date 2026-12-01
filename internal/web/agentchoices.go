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

// roleName is how the console names a role.
func (s *Server) roleName(role string) string {
	switch role {
	case "viewer":
		return s.t("Read only")
	case "oncall":
		return s.t("On call")
	case "operator":
		return s.t("Operator")
	case "owner":
		return s.t("Owner")
	}
	return role
}

// presetName is how the console names an agent's preset: a set of permissions, never a role's name, so
// that an agent's "on-call access" is not read as a person on call.
func (s *Server) presetName(preset string) string {
	switch preset {
	case "readonly":
		return s.t("Read-only access")
	case "oncall":
		return s.t("On-call access")
	case "operator":
		return s.t("Operator access")
	case store.PresetCustom:
		return s.t("Custom access")
	}
	return preset
}

type option struct {
	Value, Label, Help string
	Selected           bool
}

// ---- a value shown once
