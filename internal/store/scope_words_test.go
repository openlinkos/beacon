package store

import (
	"os"
	"regexp"
	"testing"
)

// TestConsoleScopeWords: the console says what every scope lets its holder do, in words, rather than
// showing the scope as it is.
func TestConsoleScopeWords(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/lib/words.ts")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)const scopeWords: Record<string, string> = \{(.*?)\n\}`).FindSubmatch(src)
	if block == nil {
		t.Fatal("no scopeWords in the console")
	}
	said := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*'([a-z]+:[a-z]+)': msg\('[^']+'\),$`).FindAllSubmatch(block[1], -1) {
		said[string(m[1])] = true
	}
	for _, sc := range Scopes {
		if !said[sc] {
			t.Errorf("the console has no words for %s", sc)
		}
	}
}
