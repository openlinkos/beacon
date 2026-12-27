// Package quick makes the tests of a package cheap to run and leaves what they check as it is: passwords are
// hashed at the least cost (each hash records its parameters, so the code under test is the same), and no
// commit waits for the disk.
package quick

import (
	"testing"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/signedhead"
	"github.com/openlinkos/beacon/internal/store"
)

// Main runs a package's tests so: func TestMain(m *testing.M) { quick.Main(m) }.
func Main(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	kv.SkipDisk()
	signedhead.SkipDisk()
	m.Run()
}
