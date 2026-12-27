package quick

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOnlyTestsSkipTheDisk: nothing but the tests makes hashing cheap or stops waiting for the disk.
func TestOnlyTestsSkipTheDisk(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	read := 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if strings.HasPrefix(filepath.ToSlash(rel), "internal/testutil/") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			for _, what := range []string{"kv.SkipDisk()", "signedhead.SkipDisk()", "PasswordParams = store."} {
				if bytes.Contains(src, []byte(what)) {
					t.Errorf("%s has %s, which is for tests", rel, what)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 100 {
		t.Fatalf("read %d files of the product", read)
	}
}
