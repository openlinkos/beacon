package sshgate

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// testWait is how long the tests give what must happen (a handshake through the channel, a record filed, the
// chat hearing of it) before they say that it did not. Nothing passes by waiting for it, so that it is long
// enough for a busy machine under the race detector.
const testWait = 30 * time.Second

func TestMain(m *testing.M) {
	if bash := newBash(); bash != "" { // the test machine's shell takes the first on PATH
		_ = os.Setenv("PATH", filepath.Dir(bash)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	quick.Main(m)
}
