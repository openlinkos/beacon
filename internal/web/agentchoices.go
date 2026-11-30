package web

import (
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// The choices the console offers when making or changing an agent (workspace_identity.go) and on the
// OAuth consent page (oauth.go): presets within a role, scopes, token lifetimes.

// expiries are the lifetimes the console offers a token; 365 days is the default for a headless agent.
var expiries = []struct {
	Key string
	D   time.Duration
}{{"30d", 30 * 24 * time.Hour}, {"90d", 90 * 24 * time.Hour}, {"365d", 365 * 24 * time.Hour}}

func (s *Server) expiryOptions() []option {
	var out []option
	for _, e := range expiries {
		out = append(out, option{Value: e.Key, Label: s.t("%d days", int(e.D.Hours()/24)), Selected: e.Key == "365d"})
	}
	return out
}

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

// scopeOptions are the people's scopes, the ones in selected ticked.
func (s *Server) scopeOptions(selected []string) []option {
	var out []option
	for _, sc := range activeAgentScopes(store.PeopleScopes) {
		if sc == "secrets:use" && s.Credentials == nil && !slices.Contains(selected, sc) {
			continue
		}
		out = append(out, option{Value: sc, Label: sc, Selected: slices.Contains(selected, sc)})
	}
	return out
}

// withCustom adds the custom preset to presets. Only an owner who is a person is offered it.
func (s *Server) withCustom(presets []option, selected string) []option {
	return append(presets, option{Value: store.PresetCustom, Label: s.presetName(store.PresetCustom), Selected: selected == store.PresetCustom})
}
