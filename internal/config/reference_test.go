package config

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestReferenceDefaults holds the defaults in the settings' reference (docs/reference/config.md, both languages) to
// Defaults: a cell in code or a number is the value itself, an empty one says there is none, and words are not
// checked. That the page names every setting is checked by the site's build (docs/.vitepress/reference.ts).
func TestReferenceDefaults(t *testing.T) {
	raw, err := json.Marshal(Defaults())
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| (?:\\*\\*.*\\*\\*<br>)?`([a-z0-9_.]+)` \\| ([^|]*) \\| [^|]* \\| [^|]* \\|$")
	for _, page := range []string{"../../docs/reference/config.md", "../../docs/zh/reference/config.md"} {
		text, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		checked := 0
		for _, m := range row.FindAllStringSubmatch(string(text), -1) {
			var v any = tree
			for _, k := range strings.Split(m[1], ".") {
				in, ok := v.(map[string]any)
				if v = in[k]; !ok || v == nil {
					break
				}
			}
			if v == nil { // a secret, one of a list, or a setting that is absent until it is set
				continue
			}
			said := strings.TrimSpace(m[2])
			code := strings.Trim(said, "`")
			if said != "" && said == code && strings.Trim(said, "0123456789") != "" {
				continue // words
			}
			checked++
			is := fmt.Sprint(v)
			if n, ok := v.(float64); ok {
				is = fmt.Sprintf("%.0f", n)
			}
			if l, ok := v.([]any); ok {
				is = strings.ReplaceAll(fmt.Sprint(l), " ", ", ")
			}
			if m, ok := v.(map[string]any); ok && len(m) == 0 {
				is = "{}"
			}
			if d, err := time.ParseDuration(is); err == nil {
				if s, err := time.ParseDuration(code); err == nil && s == d {
					continue
				}
			}
			if code == "" && (is == "[]" || is == "0" || is == "0s" || is == "false") {
				continue
			}
			if is != code {
				t.Errorf("%s: the default of %s is %q, not %q", page, m[1], is, code)
			}
		}
		if checked < 40 {
			t.Errorf("%s: only %d defaults were read: the table's form changed", page, checked)
		}
	}
}
