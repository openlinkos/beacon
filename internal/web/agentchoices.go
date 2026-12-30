package web

import (
	"cmp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// The choices the console offers when making or changing an agent and on the OAuth consent page
// (oauth.go): an agent's roles within its person's, and what their scopes let it do. The API calls an agent's
// role its preset; people read role everywhere.

// presetOptions are the agents' roles within role, the strongest selected unless selected names one.
func (s *Server) presetOptions(role, selected string) []option {
	if selected == "" {
		selected = store.PresetFor(role)
	}
	var out []option
	for _, p := range store.Presets {
		if role == "" || store.PresetWithin(p, role) {
			out = append(out, option{Value: p, Label: s.presetName(p), Help: strings.Join(s.scopeWords(activeAgentScopes(store.PresetScopes(p))), " · "), Selected: p == selected})
		}
	}
	return out
}

// reservedAgentScope is a scope no route takes yet: the console does not offer it.
const reservedAgentScope = "incidents:write"

func activeAgentScopes(scopes []string) []string {
	return slices.DeleteFunc(slices.Clone(scopes), func(scope string) bool { return scope == reservedAgentScope })
}

// scopeWords says what scopes let an agent do, in the words of its page in the console
// (frontend/src/lib/words.ts, which TestScopeWords holds them to).
func (s *Server) scopeWords(scopes []string) []string {
	words := map[string]string{
		"status:read":       s.t("See alerts, monitors and history"),
		"sessions:read":     s.t("Watch sessions"),
		"alerts:write":      s.t("Acknowledge, note and silence alerts"),
		"machines:ssh":      s.t("Connect to machines"),
		"kubernetes:access": s.t("Use Kubernetes clusters"),
		"maintenance:write": s.t("Schedule maintenance"),
		"machines:write":    s.t("Change machines"),
		"config:write":      s.t("Change monitors and status pages"),
		"accounts:write":    s.t("Manage people and agents"),
		"secrets:use":       s.t("Use vault items granted to it"),
		"alerts:report":     s.t("Report agent runs"),
		store.RaiseScope:    s.t("Raise alerts and add notes"),
		store.AuditScope:    s.t("Read all records"),
	}
	out := make([]string, len(scopes))
	for i, scope := range scopes {
		out[i] = cmp.Or(words[scope], scope)
	}
	return out
}

// presetName names an agent's role, as the console and the chat do.
func (s *Server) presetName(preset string) string {
	switch preset {
	case "readonly":
		return s.t("Read only")
	case store.PresetAuditor:
		return s.t("Auditor")
	case "oncall":
		return s.t("User")
	case "operator":
		return s.t("Operator")
	case store.PresetOwner:
		return s.t("Owner")
	case store.PresetCustom:
		return s.t("Custom")
	}
	return preset
}

type option struct {
	Value, Label, Help string
	Also               string // the display name of what Label names
	Title              string // what Help leaves out, shown over it
	Selected           bool
}
