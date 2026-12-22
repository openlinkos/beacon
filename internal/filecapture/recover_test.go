package filecapture

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a killed process left is sealed up to its last whole line; what has none is removed, and what is
// sealed already is never written over.
func TestRecover(t *testing.T) {
	long := strings.Repeat("x", 150<<10) // the last line's end is not in the last piece read
	for name, c := range map[string]struct{ left, kept string }{
		"whole lines":    {"one\ntwo\n", "one\ntwo\n"},
		"a line cut":     {"one\ntwo\nthr", "one\ntwo\n"},
		"a long one cut": {"one\n" + long, "one\n"},
		"no whole line":  {"one", ""},
		"empty":          {"", ""},
	} {
		dir := t.TempDir()
		active, sealed := filepath.Join(dir, "r.cast..capture"), filepath.Join(dir, "r.cast")
		if err := os.WriteFile(active, []byte(c.left), 0o600); err != nil {
			t.Fatal(err)
		}
		found, err := Recover(dir, active, sealed)
		if err != nil || found != (c.kept != "") {
			t.Errorf("%s: %v, %v", name, found, err)
		}
		if _, err := os.Stat(active); !os.IsNotExist(err) {
			t.Errorf("%s: the capture is still there: %v", name, err)
		}
		if got, _ := os.ReadFile(sealed); string(got) != c.kept {
			t.Errorf("%s: kept %d bytes, not %d", name, len(got), len(c.kept))
		}
	}

	dir := t.TempDir()
	active, sealed := filepath.Join(dir, "r.cast..capture"), filepath.Join(dir, "r.cast")
	if found, err := Recover(dir, active, sealed); found || err != nil {
		t.Errorf("nothing there: %v, %v", found, err)
	}
	for file, data := range map[string]string{active: "newer\n", sealed: "sealed\n"} {
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if found, err := Recover(dir, active, sealed); found || err == nil {
		t.Errorf("a sealed one there: %v, %v", found, err)
	}
	if got, _ := os.ReadFile(sealed); string(got) != "sealed\n" {
		t.Errorf("the sealed one is now %q", got)
	}
}
