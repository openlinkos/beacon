package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The console says the details of the operation log in the person's language
// (frontend/src/areas/platform/entries.ts), by the wording the Go code gives them. Each line of its table
// names the package, the actions and the texts, those after ? only now and then.
var (
	entryRow     = regexp.MustCompile(`(?m)^  \['.*$`)
	entryWording = regexp.MustCompile(`^  \['([a-z]+): ([a-z_. ]+)', \[((?:'(?:[^'\\]|\\.)*'(?:, )?)+)\], `)
	entryText    = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)
)

// TestEntryWordingsAreTheServers holds every text of the table against the literals of the package that writes
// it, so that a changed wording does not come back in English unnoticed, and every action against the actions
// the code writes.
func TestEntryWordingsAreTheServers(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "src", "areas", "platform", "entries.ts"))
	if err != nil {
		t.Fatal(err)
	}
	rows := entryRow.FindAllString(string(src), -1)
	if len(rows) == 0 {
		t.Fatal("entries.ts has no wordings")
	}
	packages := map[string]map[string]bool{} // what each writes, its values as {}
	actions := map[string]string{}           // the rows of each; another package than the wording's may record it
	for _, row := range rows {
		m := entryWording.FindStringSubmatch(row)
		if m == nil {
			t.Errorf("not a wording this test can read: %s", row)
			continue
		}
		if packages[m[1]] == nil {
			packages[m[1]] = packageTexts(t, m[1])
		}
		texts := packages[m[1]]
		for _, action := range strings.Fields(m[2]) {
			written := action
			if m[1] == "configdb" { // audited as config_ and the change's action (configdb/echo.go)
				written = strings.TrimPrefix(action, "config_")
			}
			if !strings.HasPrefix(action, ".") {
				actions[written] = row
			}
		}
		for _, x := range entryText.FindAllStringSubmatch(m[3], -1) {
			text := strings.TrimPrefix(jsEscape.Replace(x[1]), "?")
			if fixed := strings.Trim(placeholder.ReplaceAllString(text, "{}"), "{}"); fixed != "" && !texts[fixed] {
				t.Errorf("internal/%s writes %q no more: change it in frontend/src/areas/platform/entries.ts", m[1], text)
			}
		}
	}
	for action, row := range actions {
		known := false
		for _, texts := range packages {
			known = known || texts[action]
		}
		if !known {
			t.Errorf("nothing records the action %q any more: %s", action, row)
		}
	}
}

// packageTexts are the strings a package writes, literals and those joined with +, without the values at either
// end and with {} for the ones between.
func packageTexts(t *testing.T, name string) map[string]bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot, "internal", name, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no package internal/%s: %v", name, err)
	}
	out := map[string]bool{}
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			text, ok := written(e)
			if ok {
				out[strings.Trim(formatVerb.ReplaceAllString(text, "{}"), "{}")] = true
			}
			return true
		})
	}
	return out
}
