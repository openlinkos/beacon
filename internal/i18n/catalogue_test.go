package i18n

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// repoRoot is the module root, two levels above this package.
const repoRoot = "../.."

// i18nCalls are the package's functions that take a format string, by argument position.
var i18nCalls = map[string]int{"T": 1}

// wrappers are helpers elsewhere that pass their format string on to this package, by package name,
// function or method name and argument position. Their calls must use literal formats too.
var wrappers = map[string]int{
	"bridge.t":   0, // (*Bridge).t
	"bridge.msg": 0, // the words for Beacon's own alerts, with {placeholders}
	"web.t":      0, // (*Server).t, the pages
	"api.fact":   1, // (*InputTarget).fact, what an input request changes
	"rules.msg":  0, // the words of the built-in alert rules: templates with {{ actions }}, not format strings
}

// formats collects the literal format strings passed to this package and to the wrappers, with the
// place each one is used.
func formats(t *testing.T) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for _, src := range sources(t, "") {
		f := src.file
		pkg := f.Name.Name
		if pkg == "i18n" {
			continue
		}
		params := map[string]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			if ft, ok := n.(*ast.FuncType); ok && ft.Params != nil {
				for _, p := range ft.Params.List {
					for _, name := range p.Names {
						params[name.Name] = true
					}
				}
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			pos := -1
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if x, ok := fn.X.(*ast.Ident); ok && x.Name == "i18n" {
					if i, ok := i18nCalls[fn.Sel.Name]; ok {
						pos = i
					}
				} else if i, ok := wrappers[pkg+"."+fn.Sel.Name]; ok {
					pos = i
				}
			case *ast.Ident:
				if i, ok := wrappers[pkg+"."+fn.Name]; ok {
					pos = i
				}
			}
			if pos < 0 || pos >= len(call.Args) {
				return true
			}
			where := fset.Position(call.Pos()).String()
			s, ok := literal(call.Args[pos])
			if !ok {
				// A wrapper passing its own format parameter on is fine; anything else is not.
				if id, isIdent := call.Args[pos].(*ast.Ident); !isIdent || !params[id.Name] {
					t.Errorf("%s: the format string is not a literal", where)
				}
				return true
			}
			found[s] = append(found[s], where)
			return true
		})
	}
	return found
}

// literal evaluates a string literal or a concatenation of string literals.
func literal(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(v.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}
		a, ok1 := literal(v.X)
		b, ok2 := literal(v.Y)
		return a + b, ok1 && ok2
	case *ast.ParenExpr:
		return literal(v.X)
	}
	return "", false
}

// verbs maps each argument index used by a format string to its verb (%w counts as %v).
func verbs(f string) (map[int]byte, error) {
	out := map[int]byte{}
	arg := 0
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			continue
		}
		i++
		if i < len(f) && f[i] == '%' {
			continue
		}
		for i < len(f) && strings.IndexByte("+-# 0", f[i]) >= 0 {
			i++
		}
		if i < len(f) && f[i] == '[' {
			j := strings.IndexByte(f[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("unclosed argument index in %q", f)
			}
			n, err := strconv.Atoi(f[i+1 : i+j])
			if err != nil || n < 1 {
				return nil, fmt.Errorf("bad argument index in %q", f)
			}
			arg = n - 1
			i += j + 1
		}
		for i < len(f) && (f[i] >= '0' && f[i] <= '9' || f[i] == '.') {
			i++
		}
		if i >= len(f) {
			return nil, fmt.Errorf("%q ends inside a verb", f)
		}
		v := f[i]
		if v == 'w' {
			v = 'v'
		}
		if old, ok := out[arg]; ok && old != v {
			return nil, fmt.Errorf("argument %d has two verbs in %q", arg+1, f)
		}
		out[arg] = v
		arg++
	}
	return out, nil
}

// The console's own text (frontend/src): English passed as a literal to t(), t('Add group') or
// t('Delete {name}?', {name}), or marked in data with msg('Groups'), looked up in this catalogue (GET
// /api/v1/i18n; frontend/src/lib/i18n.tsx). Placeholders are {name}, not Go's verbs, and the translation
// has the same ones. The text is a quoted literal or a template literal without interpolation, so that
// this test can read it; comment lines are skipped.
var (
	frontendCall = regexp.MustCompile("(?:^|[^A-Za-z0-9_$])(?:t|msg)\\(\\s*(?:'((?:[^'\\\\\\n]|\\\\.)*)'|\"((?:[^\"\\\\\\n]|\\\\.)*)\"|`([^`\\\\]*)`)")
	placeholder  = regexp.MustCompile(`\{([A-Za-z0-9_]+)\}`)
	jsEscape     = strings.NewReplacer(`\'`, "'", `\"`, `"`, "\\`", "`", `\\`, `\`, `\n`, "\n")
)

// frontendTexts collects the text the console passes to t(), with the place each one is used.
func frontendTexts(t *testing.T) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	frontendCalls(t, frontendCall, func(m []string, place string) {
		text := jsEscape.Replace(m[1] + m[2])
		if m[3] != "" {
			text = m[3]
		}
		if text != "" && !strings.Contains(text, "${") {
			found[text] = append(found[text], place)
		}
	})
	return found
}

// frontendCalls finds a call of t() or msg() in the console's source, with the place of each. Comment lines
// are skipped: their examples are not text.
func frontendCalls(t *testing.T, call *regexp.Regexp, found func(m []string, place string)) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(repoRoot, "frontend", "src"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if !strings.Contains(line, "t(") && !strings.Contains(line, "msg(") {
				continue // most lines: the expression is the slow part
			}
			if l := strings.TrimSpace(line); strings.HasPrefix(l, "//") || strings.HasPrefix(l, "*") || strings.HasPrefix(l, "/*") {
				continue
			}
			for _, m := range call.FindAllStringSubmatch(line, -1) {
				found(m, fmt.Sprintf("%s:%d", filepath.ToSlash(path), i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func placeholders(s string) string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), ",")
}

// actions are the {{ actions }} of a rule's template, sorted.
func actions(s string) string {
	out := templateAction.FindAllString(s, -1)
	slices.Sort(out)
	return strings.Join(out, " ")
}

var templateAction = regexp.MustCompile(`\{\{.*?\}\}`)

func TestCatalogue(t *testing.T) {
	inGo := formats(t)
	inConsole := frontendTexts(t)
	used := map[string][]string{}
	for f, places := range inGo {
		used[f] = places
	}
	for f, places := range inConsole {
		used[f] = append(used[f], places...)
	}
	var missing []string
	for f, places := range used {
		tr, ok := zh[f]
		if !ok {
			missing = append(missing, fmt.Sprintf("%q (%s)", f, places[0]))
			continue
		}
		if placeholders(f) != placeholders(tr) {
			t.Errorf("%q: the translation has other placeholders: {%s}, want {%s}", f, placeholders(tr), placeholders(f))
		}
		if _, ok := inGo[f]; !ok {
			continue
		}
		if strings.Contains(f, "{{") { // a rule's template: the same actions, each as it is written
			if want, got := actions(f), actions(tr); want != got {
				t.Errorf("%q: the translation has other actions: %s, want %s", f, got, want)
			}
			continue
		}
		ve, err1 := verbs(f)
		vz, err2 := verbs(tr)
		switch {
		case err1 != nil:
			t.Error(err1)
		case err2 != nil:
			t.Error(err2)
		case fmt.Sprint(ve) != fmt.Sprint(vz):
			t.Errorf("%q: the translation uses the arguments differently: %v, want %v", f, vz, ve)
		}
	}
	slices.Sort(missing)
	for _, m := range missing {
		t.Errorf("no Chinese translation for %s", m)
	}
	for f := range zh {
		if _, ok := used[f]; !ok {
			t.Errorf("unused catalogue entry %q", f)
		}
	}
}

// Code, comments, scripts and deployment files are written in English. Chinese text lives only in the
// catalogues and the Chinese documentation.
var hanExempt = []string{
	".git/",
	".claude/", // agents' worktrees and settings
	"node_modules/",
	"docs/",
	"frontend/node_modules/",
	"frontend/dist/",
	"internal/web/static/workspace/",
	"internal/i18n/zh.go",
	"internal/i18n/zh_monitoring.go",
	"internal/i18n/zh_rules.go",
	"internal/i18n/zh_access.go",
	"internal/i18n/zh_vault.go",
	"internal/i18n/zh_platform.go",
	"internal/i18n/zh_security.go",
	"internal/i18n/zh_refusals.go",
	"internal/i18n/zh_collectors.go",
	"internal/i18n/zh_dashboards.go",
	"internal/i18n/zh_alerting.go",
	"internal/i18n/zh_security_console.go",
	"internal/i18n/zh_builtin_rules.go",
	"internal/i18n/zh_alerts_console.go",
	"internal/i18n/i18n_test.go", // tests the translations
	// the browser extension's Chinese, in the WebExtension locale file the browser reads, and its build
	"contrib/browser-extension/_locales/zh_CN/messages.json",
	"contrib/browser-extension/dist/",
}

// chinese reports whether a text has a Chinese character or mark.
func chinese(b []byte) bool {
	for i := 0; i < len(b); {
		if b[i] < 0xE2 { // the first byte of every character before U+2000: these start at U+2E80
			i++
			continue
		}
		r, n := utf8.DecodeRune(b[i:])
		if unicode.Is(unicode.Han, r) || r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF {
			return true
		}
		i += n
	}
	return false
}

func TestChinese(t *testing.T) {
	for _, no := range []string{"", "plain English", "caf\u00e9 \u2026 \u2192 \u20ac \U0001f525", "\xe6\x97 cut short"} {
		if chinese([]byte(no)) {
			t.Errorf("%q", no)
		}
	}
	for _, yes := range []string{"\u2e80", "a \u76d1 b", "a\u3002", "\uff0c\n", "\U00020000", "\u2026\u76d1"} {
		if !chinese([]byte(yes)) {
			t.Errorf("%q", yes)
		}
	}
}

func TestNoChinese(t *testing.T) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	skip := func(rel string) bool {
		if strings.HasSuffix(rel, ".md") {
			return true
		}
		for _, p := range hanExempt {
			if rel == p || strings.HasSuffix(p, "/") && strings.HasPrefix(rel+"/", p) {
				return true
			}
		}
		return false
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if skip(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.IndexByte(b, 0) >= 0 {
			return nil // binary
		}
		if !chinese(b) {
			return nil
		}
		for i, line := range bytes.Split(b, []byte{'\n'}) {
			if chinese(line) {
				t.Errorf("%s:%d: Chinese text outside the catalogues: %s", rel, i+1, bytes.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
