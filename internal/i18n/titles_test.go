package i18n

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The console's names: page, section, dialog and column titles, navigation, tabs, menu items and field
// labels. A name names one thing, so it joins no two with "and", "&", "or" or a slash, in either language,
// and ends without a full stop. AGENTS.md (Words in the product) has the rest of the rules.
var (
	nameCall = regexp.MustCompile(
		`(?:\btitle=\{|\blabel=\{|\b(?:title|label|header|heading):\s*|<(?:h[1-4]|legend|th|summary)\b[^>]*>\{)` +
			`(?:t|msg)\(\s*'((?:[^'\\\n]|\\.)*)'`)
	englishJoin = regexp.MustCompile(`(?i)\s(?:and|or|&)\s|[A-Za-z]\s?/\s?[A-Za-z]`)
	chineseJoin = regexp.MustCompile(`[\x{548c}\x{4e0e}\x{53ca}\x{6216}\x{3001}\x{ff0f}/]`) // and, with, and, or, the list comma, slashes
)

// consoleNames collects the names the console shows, with the place each one is used.
func consoleNames(t *testing.T) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	src := filepath.Join(repoRoot, "frontend", "src")
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".tsx") && !strings.HasSuffix(path, ".ts") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if l := strings.TrimSpace(line); strings.HasPrefix(l, "//") || strings.HasPrefix(l, "*") {
				continue
			}
			for _, m := range nameCall.FindAllStringSubmatch(line, -1) {
				text := jsEscape.Replace(m[1])
				if text != "" {
					found[text] = append(found[text], fmt.Sprintf("%s:%d", filepath.ToSlash(path), i+1))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// namesExempt are names whose join is the thing's own name, not two things made one.
var namesExempt = map[string]bool{
	"A–Z": true, "a–z": true, "0–9": true,
	"TCP/UDP": true,
	"I/O":     true,
}

// TestPlainText keeps the console's sentences short: one sentence where a person must decide or act, of
// at most maxSentence characters, without semicolons, in either language.
const maxSentence = 100

func TestPlainText(t *testing.T) {
	var bad []string
	for text, places := range frontendTexts(t) {
		var why []string
		if n := len([]rune(text)); n > maxSentence {
			why = append(why, fmt.Sprintf("%d characters", n))
		}
		if strings.Contains(text, ";") {
			why = append(why, "a semicolon")
		}
		if zhText, ok := zh[text]; ok && strings.ContainsAny(zhText, "\uff1b;") {
			why = append(why, fmt.Sprintf("a semicolon in its Chinese %q", zhText))
		}
		if len(why) > 0 {
			bad = append(bad, fmt.Sprintf("%q (%s): %s", text, places[0], strings.Join(why, ", ")))
		}
	}
	slices.Sort(bad)
	for _, b := range bad {
		t.Error(b)
	}
}

func TestNamesNameOneThing(t *testing.T) {
	var bad []string
	for name, places := range consoleNames(t) {
		if namesExempt[name] || strings.ContainsAny(name, "{}") && len(name) > 40 {
			continue
		}
		var why []string
		if englishJoin.MatchString(name) {
			why = append(why, "joins two things")
		}
		if strings.HasSuffix(name, ".") && !strings.HasSuffix(name, "…") {
			why = append(why, "ends with a full stop")
		}
		if zhName, ok := zh[name]; ok {
			if chineseJoin.MatchString(zhName) {
				why = append(why, fmt.Sprintf("its Chinese %q joins two things", zhName))
			}
			if strings.HasSuffix(zhName, "\u3002") {
				why = append(why, fmt.Sprintf("its Chinese %q ends with a full stop", zhName))
			}
		}
		if len(why) > 0 {
			bad = append(bad, fmt.Sprintf("%q (%s): %s", name, places[0], strings.Join(why, "; ")))
		}
	}
	slices.Sort(bad)
	for _, b := range bad {
		t.Error(b)
	}
}
