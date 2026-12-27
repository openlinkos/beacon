package kube

import (
	"os"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// testWait is how long the tests give what must happen before they say that it did not. Nothing passes by
// waiting for it, so that it is long enough for a busy machine under the race detector.
const testWait = 30 * time.Second

// TestMain has every password of these tests hashed at next to no cost, before any of them runs: what a
// test sets for itself is there or not as the order has it, and is written while others read it.
func TestMain(m *testing.M) {
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	os.Exit(m.Run())
}
