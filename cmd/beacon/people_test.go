package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/testutil"
)

// TestAnnounceSetupSaysWhatTheLinkLacks: a Beacon without accounts logs the setup link at its start;
// without public_url the link is a path, and the log says to put Beacon's address in front of it, as
// beacon setup does.
func TestAnnounceSetupSaysWhatTheLinkLacks(t *testing.T) {
	e := testutil.New(t)
	var logged bytes.Buffer
	announceSetup(e.Bridge, e.Store, slog.New(slog.NewTextHandler(&logged, nil)))
	if !strings.Contains(logged.String(), `setup_link="/workspace/setup?code=`) || !strings.Contains(logged.String(), "public_url is not set") {
		t.Fatalf("the setup link's log: %s", logged.String())
	}
}
