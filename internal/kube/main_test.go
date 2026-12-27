package kube

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// testWait is how long the tests give what must happen before they say that it did not. Nothing passes by
// waiting for it, so that it is long enough for a busy machine under the race detector.
const testWait = 30 * time.Second

func TestMain(m *testing.M) { quick.Main(m) }
