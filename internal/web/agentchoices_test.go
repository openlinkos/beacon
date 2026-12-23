package web

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestScopeWords: the consent page says what each preset allows in the words of an agent's page in the
// console, in the reader's language, and never by a scope's code.
func TestScopeWords(t *testing.T) {
	b, err := os.ReadFile("../../frontend/src/lib/words.ts")
	if err != nil {
		t.Fatal(err)
	}
	words, _, _ := strings.Cut(string(b), "refusedPages")
	console := map[string]string{}
	for _, m := range regexp.MustCompile(`'([a-z]+:[a-z]+)': msg\('([^']+)'\)`).FindAllStringSubmatch(words, -1) {
		console[m[1]] = m[2]
	}
	en, zh := &Server{Lang: i18n.EN}, &Server{Lang: i18n.ZH}
	for _, preset := range store.Presets {
		scopes := activeAgentScopes(store.PresetScopes(preset))
		for i, w := range en.scopeWords(scopes) {
			if w == "" || w != console[scopes[i]] {
				t.Errorf("%s: %q here, %q in the console", scopes[i], w, console[scopes[i]])
			}
		}
		if w := zh.scopeWords(scopes); slices.ContainsFunc(w, func(s string) bool { return strings.Contains(s, ":") }) || slices.Equal(w, en.scopeWords(scopes)) {
			t.Errorf("%s in Chinese: %q", preset, w)
		}
	}
}
