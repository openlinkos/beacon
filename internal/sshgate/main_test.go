package sshgate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestMain has every password of these tests hashed at next to no cost, before any of them runs: what a
// test sets for itself is there or not as the order has it, and is written while others read it.
func TestMain(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	if bash := newBash(); bash != "" { // the test machine's shell takes the first on PATH
		_ = os.Setenv("PATH", filepath.Dir(bash)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	os.Exit(m.Run())
}
