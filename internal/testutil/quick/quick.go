// Package quick makes the tests of a package cheap to run and leaves what they check as it is. In Main, passwords are
// hashed at the least cost (each hash records its parameters, so the code under test is the same) and no commit
// waits for the disk; Store is an open store without the making of its tables. It imports the store and nothing
// above it, so that the tests inside almost any package can use it. Those of internal/store and internal/events,
// which it imports, set the same in a TestMain of their own; those of internal/kv and internal/signedhead wait for
// the disk, as the product does.
package quick

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/signedhead"
	"github.com/openlinkos/beacon/internal/store"
)

var set bool // by Main

// Main runs a package's tests so: func TestMain(m *testing.M) { quick.Main(m) }.
func Main(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	kv.SkipDisk()
	signedhead.SkipDisk()
	set = true
	m.Run()
}

// Store opens a store of the test's own, on SQLite, and names its file. It is as a first start leaves it, but copied
// from one made before, since making the tables takes several times as long as all a short test does with them. It
// is closed when the test ends, if not before.
func Store(t testing.TB) (st *store.Store, path string) {
	t.Helper()
	if !set {
		t.Fatal("this package opens stores: its TestMain must call quick.Main")
	}
	empty, err := emptyStore()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "beacon.db")
	if err := os.WriteFile(path, empty, 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err = store.Open(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, path
}

// emptyStore is the file of a store that was opened and closed again.
var emptyStore = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "beacon-empty-store-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "beacon.db")
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil { // which leaves all of it in the one file
		return nil, err
	}
	return os.ReadFile(path)
})
