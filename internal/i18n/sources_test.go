package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// source is a Go file of the program, not of its tests: its package's directory from the module root, such as
// internal/store, and what it holds.
type source struct {
	dir  string
	file *ast.File
}

var fset = token.NewFileSet()

// readSources parses the program once, for all the tests that look for texts in it.
var readSources = sync.OnceValues(func() (out []source, err error) {
	err = filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == ".claude" || name == "node_modules" || name == "testdata" { // .claude: agents' worktrees
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dir, err := filepath.Rel(repoRoot, filepath.Dir(path))
		out = append(out, source{filepath.ToSlash(dir), f})
		return err
	})
	return out, err
})

// sources are the Go files under a directory of the module, "" for all of them.
func sources(t *testing.T, under string) []source {
	t.Helper()
	all, err := readSources()
	if err != nil {
		t.Fatal(err)
	}
	var out []source
	for _, s := range all {
		if under == "" || s.dir == under || strings.HasPrefix(s.dir, under+"/") {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no Go files under %q", under)
	}
	return out
}
