package bridge

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/store"
)

// What the browsers saw of an alert's page is in its evidence, with where to read each image; what was seen before
// the window, or of another page, is not.
func TestScreenshotEvidence(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.b.d.Config.PublicURL = "https://status.example.com/"
	e.b.d.Catalog = func() *catalog.Catalog {
		return &catalog.Catalog{Locations: []catalog.Location{{ID: "edge-1", Name: "Germany - Frankfurt", Region: "overseas"}}}
	}
	start := time.Date(2026, 10, 30, 1, 58, 0, 0, time.UTC)
	if err := e.b.HandleWebhook(ctx, outage("firing")); err != nil {
		t.Fatal(err)
	}
	id := GroupID(outage("firing").GroupKey)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 1}
	for _, s := range []store.Screenshot{
		{Monitor: "git-example-com", Location: "edge-1", Kind: store.ScreenshotFailure, At: start.Add(-2 * time.Minute), Reason: "http_status", HTTPStatus: 503},
		{Monitor: "git-example-com", Location: "edge-1", Kind: store.ScreenshotSuccess, At: start.Add(-3 * time.Hour)}, // before the window
		{Monitor: "hub-example-com", Location: "edge-1", Kind: store.ScreenshotFailure, At: start, Reason: "timeout"},  // another page
	} {
		s.Data = jpeg
		if _, err := e.st.PutScreenshot(s); err != nil {
			t.Fatal(err)
		}
	}
	ev, err := e.b.Evidence(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Screenshots) != 1 {
		t.Fatalf("evidence: %+v", ev.Screenshots)
	}
	s := ev.Screenshots[0]
	if s.Monitor != "git-example-com" || s.Kind != store.ScreenshotFailure || s.Reason != "http_status" || s.HTTPStatus != 503 ||
		s.URL != "https://status.example.com/api/v1/monitors/git-example-com/screenshots/edge-1/failure" {
		t.Fatalf("evidence's screenshot: %+v", s)
	}
	if !slices.Contains(ev.Untrusted.Fields, "screenshots[].reason") {
		t.Error("a screenshot's reason is not marked as from outside")
	}
}
