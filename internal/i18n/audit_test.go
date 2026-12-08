package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The console's timeline says what each entry of the audit log records in words, by its action
// (auditWords in frontend/src/areas/platform/timeline.tsx), rather than one label for all of them; the
// action itself stays in the API for agents. Every action the code writes as a literal, as an entry's
// Action or as the action an entry is given (action := "enroll"), has its words there; the vault's
// have their own (vaultActionWords), and a session's, a cluster request's and a database session's are
// events of their own kinds.

var (
	auditWordsBlock = regexp.MustCompile(`(?s)const auditWords: Record<string, string> = \{(.*?)\n\}`)
	auditWordsKey   = regexp.MustCompile(`(?:'([a-z_.]+)'|\b([a-z][a-z_]*)): msg\(`)
)

func TestAuditActionsHaveWords(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "src", "areas", "platform", "timeline.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	block := auditWordsBlock.FindSubmatch(src)
	if block == nil {
		t.Fatal("timeline.tsx has no auditWords")
	}
	words := map[string]bool{}
	for _, m := range auditWordsKey.FindAllSubmatch(block[1], -1) {
		words[string(m[1])+string(m[2])] = true
	}
	ownKind := regexp.MustCompile(`^(vault\.|ssh_(exec|shell|file|sftp|subsystem|forward)|telnet_|kube_(exec|attach|port_forward|request|stream)|database_session)`)
	fset := token.NewFileSet()
	missing := map[string]string{}
	err = filepath.WalkDir(filepath.Join(repoRoot, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		// the configuration's changes are audited as config_ and their action (configdb/echo.go)
		prefix := ""
		if filepath.Base(filepath.Dir(path)) == "configdb" {
			prefix = "config_"
		}
		check := func(e ast.Expr) {
			lit, ok := e.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return
			}
			action, _ := strconv.Unquote(lit.Value)
			action = prefix + action
			if action != "" && !ownKind.MatchString(action) && !words[action] {
				missing[action] = fset.Position(lit.Pos()).String()
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if !auditType(n.Type) {
					return true
				}
				for _, el := range n.Elts {
					if kv, ok := el.(*ast.KeyValueExpr); ok {
						if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Action" {
							check(kv.Value)
						}
					}
				}
			case *ast.AssignStmt:
				if id, ok := n.Lhs[0].(*ast.Ident); ok && id.Name == "action" && len(n.Rhs) == 1 && n.Tok != token.ADD_ASSIGN {
					check(n.Rhs[0])
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for action, where := range missing {
		t.Errorf("audit action %q (%s) has no words in the timeline's auditWords", action, where)
	}
}

// auditType reports whether a composite literal's type is an audit entry: store.AuditEntry, or the
// event the audit log appends (events.Event).
func auditType(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name == "AuditEntry"
	case *ast.SelectorExpr:
		return e.Sel.Name == "AuditEntry" || e.Sel.Name == "Event" && isIdent(e.X, "events")
	}
	return false
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}
