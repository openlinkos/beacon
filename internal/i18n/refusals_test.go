package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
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
	hintEnd     = regexp.MustCompile(`([a-z)])%s$`) // a refusal that ends in how to ask for access (Principal.RequestHint)
	formatVerb  = regexp.MustCompile(`%[-+# 0]*[0-9]*(?:\.[0-9]+)?[a-zA-Z]`)
)

// Codes that cover many things have no words of their own: refusals.ts words their texts.
var manySided = []string{"bad_input", "upstream", "config.invalid", "settings.invalid"}

// Codes only an agent, a probe, the browser extension or a script meets: the console never asks for them.
var notPeoples = []string{
	"agent_run.conflict", "agent_run.not_found", "alert.not_raised", "alert.sender_full", "alert.takeover_denied", "auth.device_scope", "auth.forbidden", "device.code_invalid",
	"access_request.person_lacks", "access_request.sign_in", "alerts.rate_limited", "edit.ambiguous", "edit.no_match", "input.ambiguous_key", "input.destination_blank", "input.not_secret_field", "input.too_many", "kube.spdy", "secret.unsupported", "settings.no_section", "settings.not_in_section",
	"token.not_renewable", "token.not_yours", "token.too_soon", "vault.directory_off",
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
		says  pattern // what it can say
		words int     // how much of it is words, not values
	}
	var messages, wraps []message
	var sentinels []string // the texts errors begin with, which fmt.Errorf("%w…") says more after
	seen := map[string]bool{}
	for _, src := range sources(t, "internal") {
		if src.dir == "internal/i18n" {
			continue
		}
		ast.Inspect(src.file, func(n ast.Node) bool {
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
			text = hintEnd.ReplaceAllString(text, "$1") // refusals.ts takes it off before it looks for the text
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
	}
	for _, m := range refusalText.FindAllStringSubmatch(refusalsSource(t), -1) {
		text := jsEscape.Replace(m[1])
		words := 0
		for _, part := range placeholder.Split(text, -1) {
			words += len(strings.TrimSpace(part))
		}
		all := covers(text) // one message of the server's, or several
		if !slices.ContainsFunc(messages, func(g message) bool { return all.match(g.text) || g.words*2 >= words && g.says.match(text) }) &&
			!slices.ContainsFunc(sentinels, func(s string) bool {
				more, ok := strings.CutPrefix(text, s)
				return ok && slices.ContainsFunc(wraps, func(w message) bool { return w.says.match(more) })
			}) {
			t.Errorf("no Go source writes %q any more: change it in frontend/src/lib/refusals.ts", text)
		}
	}
}

// pattern is a text with values in it: what stands between them, one more than there are values.
type pattern []string

// match reports whether s is the text with something, on one line, for each value.
func (p pattern) match(s string) bool {
	if len(p) == 1 {
		return s == p[0]
	}
	rest, ok := strings.CutPrefix(s, p[0])
	if !ok {
		return false
	}
	for _, part := range p[1:] { // most texts end here, and few reach the expression
		at := strings.Index(rest, part)
		if at < 0 {
			return false
		}
		rest = rest[at+len(part):]
	}
	var re strings.Builder
	for i, part := range p {
		if i > 0 {
			re.WriteString(".+")
		}
		re.WriteString(regexp.QuoteMeta(part))
	}
	return regexp.MustCompile("^" + re.String() + "$").MatchString(s)
}

// covers is what a text of refusals.ts stands for, its placeholders anything.
func covers(text string) pattern { return placeholder.Split(text, -1) }

// says is what a format string can say.
func says(format string) pattern {
	p := pattern(formatVerb.Split(format, -1))
	for i := range p {
		p[i] = strings.ReplaceAll(p[i], "%%", "%")
	}
	return p
}

func TestPattern(t *testing.T) {
	for _, tc := range []struct {
		format, text string
		want         bool
	}{
		{"no such alert", "no such alert", true}, {"no such alert", "no such alerts", false},
		{"%s is at most %d%% of %s", "a load is at most 5% of b", true}, {"%s is at most %d%%", " is at most 5%", false},
		{"%s is at most %d", "x is at most ", false}, {"a %s, or a %s", "a b, or a c, or a d", true}, {"%s (%s)", "a (b) (c)", true},
		{"in %s", "in one\nand two", false}, {"%s.", "a (b", false},
	} {
		if says(tc.format).match(tc.text) != tc.want {
			t.Errorf("%q says %q: not %v", tc.format, tc.text, tc.want)
		}
	}
	if !covers("a {n} of {m} [x]").match("a 1 of 2 [x]") || covers("a {n} of {m}").match("a 1 of ") {
		t.Error("a console text's placeholders")
	}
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
	var worded []pattern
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
			if !slices.ContainsFunc(worded, func(p pattern) bool { return p.match(said) }) && !slices.Contains(notInConsole, text) {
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
