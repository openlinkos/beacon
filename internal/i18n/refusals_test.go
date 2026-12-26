package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The console says what the API refuses in the person's language (frontend/src/lib/refusals.ts), by the
// error's code or, where one code covers many things, by the server's text.
var (
	refusalCode = regexp.MustCompile(`(?m)^  '([a-z_]+(?:\.[a-z_]+)?)': msg\(`)
	refusalText = regexp.MustCompile(`(?m)^  \['((?:[^'\\]|\\.)*)', msg\(`)
	codeEnum    = regexp.MustCompile(`(?s)code:\n\s+type: string\n\s+enum: \[(.*?)\]`)
	formatVerb  = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z]`)
)

// Codes that cover many things have no words of their own: refusals.ts words their texts.
var manySided = []string{"bad_input", "upstream", "config.invalid", "settings.invalid"}

// Codes only an agent, a probe, the browser extension or a script meets: the console never asks for them.
var notPeoples = []string{
	"agent_run.conflict", "agent_run.not_found", "alert.not_raised", "alert.sender_full", "alert.takeover_denied", "auth.device_scope", "auth.forbidden", "device.code_invalid",
	"alerts.rate_limited", "edit.ambiguous", "edit.no_match", "input.ambiguous_key", "input.destination_blank", "input.not_secret_field", "input.too_many", "kube.spdy", "secret.unsupported", "settings.no_section", "settings.not_in_section",
	"token.not_renewable", "token.not_yours", "token.too_soon",
}

func refusalsSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "frontend", "src", "lib", "refusals.ts"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRefusalCodesHaveWords(t *testing.T) {
	spec, err := os.ReadFile(filepath.Join(repoRoot, "internal", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	enum := codeEnum.FindSubmatch(spec)
	if enum == nil {
		t.Fatal("openapi.yaml lists no error codes")
	}
	worded, listed := map[string]bool{}, map[string]bool{}
	for _, m := range refusalCode.FindAllStringSubmatch(refusalsSource(t), -1) {
		worded[m[1]] = true
	}
	listed["network"] = true // the client's own: no answer came
	for _, c := range strings.FieldsFunc(string(enum[1]), func(r rune) bool { return strings.ContainsRune(", \n", r) }) {
		if !worded[c] && !slices.Contains(manySided, c) && !slices.Contains(notPeoples, c) {
			t.Errorf("%s has no words in frontend/src/lib/refusals.ts; if no person meets it, add it to notPeoples", c)
		}
		listed[c] = true
	}
	for c := range worded {
		if !listed[c] {
			t.Errorf("refusals.ts has words for %s, which openapi.yaml does not list", c)
		}
	}
}

// TestRefusalTextsAreTheServers holds each text of refusals.ts against the literals of the Go sources, so
// that a changed message does not come back in English unnoticed.
func TestRefusalTextsAreTheServers(t *testing.T) {
	type message struct {
		text  string
		re    *regexp.Regexp // what it can say
		words int            // how much of it is words, not values
	}
	var messages, wraps []message
	var sentinels []string // the texts errors begin with, which fmt.Errorf("%w…") says more after
	seen := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(filepath.Join(repoRoot, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Base(filepath.Dir(path)) == "i18n" {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			if c, ok := e.(*ast.CallExpr); ok && len(c.Args) == 1 {
				if text, ok := written(c.Args[0]); ok && types.ExprString(c.Fun) == "errors.New" {
					sentinels = append(sentinels, text)
				}
			}
			text, ok := written(e)
			if !ok {
				return true
			}
			if more, ok := strings.CutPrefix(text, "%w"); ok && more != "" && !seen[text] {
				seen[text] = true
				wraps = append(wraps, message{more, says(more), 0})
			}
			text = strings.TrimPrefix(text, "%w: ")
			if !seen[text] && strings.Contains(text, " ") {
				seen[text] = true
				n := 0
				for _, part := range formatVerb.Split(text, -1) {
					n += len(strings.TrimSpace(part))
				}
				messages = append(messages, message{text, says(text), n})
			}
			_, joined := e.(*ast.BinaryExpr)
			return !joined
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range refusalText.FindAllStringSubmatch(refusalsSource(t), -1) {
		text := jsEscape.Replace(m[1])
		words := 0
		for _, part := range placeholder.Split(text, -1) {
			words += len(strings.TrimSpace(part))
		}
		re := covers(text) // one message of the server's, or several
		if !slices.ContainsFunc(messages, func(g message) bool { return re.MatchString(g.text) || g.words*2 >= words && g.re.MatchString(text) }) &&
			!slices.ContainsFunc(sentinels, func(s string) bool {
				more, ok := strings.CutPrefix(text, s)
				return ok && slices.ContainsFunc(wraps, func(w message) bool { return w.re.MatchString(more) })
			}) {
			t.Errorf("no Go source writes %q any more: change it in frontend/src/lib/refusals.ts", text)
		}
	}
}

// covers matches what a text of refusals.ts stands for, its placeholders anything.
func covers(text string) *regexp.Regexp {
	var pattern strings.Builder
	for i, part := range placeholder.Split(text, -1) {
		if i > 0 {
			pattern.WriteString(".+")
		}
		pattern.WriteString(regexp.QuoteMeta(part))
	}
	return regexp.MustCompile("^" + pattern.String() + "$")
}

// says matches what a format string can say.
func says(format string) *regexp.Regexp {
	var re strings.Builder
	for i, part := range formatVerb.Split(format, -1) {
		if i > 0 {
			re.WriteString(".+")
		}
		re.WriteString(regexp.QuoteMeta(strings.ReplaceAll(part, "%%", "%")))
	}
	return regexp.MustCompile("^" + re.String() + "$")
}

// written is the text of a string literal, or of literals and other values joined with +, which stand as %s.
func written(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		a, okA := written(x.X)
		b, okB := written(x.Y)
		if !okA && !okB {
			return "", false
		}
		if !okA {
			a = "%s"
		}
		if !okB {
			b = "%s"
		}
		return a + b, true
	}
	return "", false
}

// vaultRefusals are the files of the vault behind giving, sharing and sending: whatever a person is refused
// there is said in their words, or listed in notInConsole.
var vaultRefusals = []string{"grants.go", "collections.go", "send.go", "send_file.go", "attachments.go", "emergency.go"}

// notInConsole are what only a script meets there: the console's own forms never send such a request.
var notInConsole = []string{
	"the mode is use, read, edit or manage", "grant one of an item_id, a collection_id and personal",
	"a grant you give ends no later than your own there, at %s", // only an agent's grant is held to its own
	"a member's permission is view_without_secrets, view, edit or manage", "a member's kind is person or group",
	"a Send's type and file stay as they were made; make a new Send for another", "a file Send's file stays as it was made; make a new Send for another",
	"hide_text is for a text Send; a file Send shows its file's name and size alone", "send the ciphertext and its iv together",
	"link_key is at most 256 characters of base64url and dots", "type is text or file", "file_size is for a file Send", "this Send shares a text, not a file",
	"the level is view or takeover", "a contact cannot change; name the new one and remove this one",
}

func TestVaultRefusalsHaveWords(t *testing.T) {
	var worded []*regexp.Regexp
	for _, m := range refusalText.FindAllStringSubmatch(refusalsSource(t), -1) {
		worded = append(worded, covers(jsEscape.Replace(m[1])))
	}
	fset := token.NewFileSet()
	met := map[string]bool{}
	for _, name := range vaultRefusals {
		f, err := parser.ParseFile(fset, filepath.Join(repoRoot, "internal", "vault", name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		ast.Inspect(f, func(node ast.Node) bool {
			c, ok := node.(*ast.CallExpr)
			if !ok || types.ExprString(c.Fun) != "inputErr" {
				return true
			}
			n++
			text, ok := written(c.Args[0])
			if !ok {
				t.Errorf("%s: a refusal this test cannot read: %s", fset.Position(c.Pos()), types.ExprString(c.Args[0]))
				return true
			}
			met[text] = true
			said := strings.ReplaceAll(text, "%s", "something")
			if !slices.ContainsFunc(worded, func(re *regexp.Regexp) bool { return re.MatchString(said) }) && !slices.Contains(notInConsole, text) {
				t.Errorf("%s: %q has no words in frontend/src/lib/refusals.ts; if the console never causes it, add it to notInConsole", fset.Position(c.Pos()), text)
			}
			return true
		})
		if n == 0 {
			t.Errorf("%s refuses nothing: has it moved?", name)
		}
	}
	for _, text := range notInConsole {
		if !met[text] {
			t.Errorf("notInConsole lists %q, which the vault does not say", text)
		}
	}
}
