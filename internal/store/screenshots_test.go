package store

import (
	"bytes"
	"testing"
	"time"
)

func TestScreenshots(t *testing.T) {
	s, _ := open(t)
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	jpeg := []byte{0xFF, 0xD8, 0xFF, 1, 2, 3}
	put := func(monitor, location, kind string, when time.Time, data []byte) bool {
		t.Helper()
		kept, err := s.PutScreenshot(Screenshot{Monitor: monitor, Location: location, Kind: kind, At: when, Reason: "http_status", HTTPStatus: 503,
			Received: when, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		return kept
	}
	if !put("shop", "edge-1", ScreenshotFailure, at, jpeg) || !put("shop", "edge-2", ScreenshotFailure, at, jpeg) ||
		!put("shop", "edge-1", ScreenshotSuccess, at.Add(-time.Hour), jpeg) || !put("shop-api", "edge-1", ScreenshotFailure, at, jpeg) {
		t.Fatal("a first screenshot was not kept")
	}
	// one as old, or older, does not take a newer one's place; a newer one does
	if put("shop", "edge-1", ScreenshotFailure, at, []byte{0xFF, 0xD8, 0xFF, 9}) || put("shop", "edge-1", ScreenshotFailure, at.Add(-time.Minute), jpeg) {
		t.Fatal("an older screenshot replaced a newer one")
	}
	newer := []byte{0xFF, 0xD8, 0xFF, 7, 7}
	if !put("shop", "edge-1", ScreenshotFailure, at.Add(time.Minute), newer) {
		t.Fatal("a newer screenshot was not kept")
	}
	got := s.Screenshots("shop")
	if len(got) != 3 || got[0].Location != "edge-1" || got[0].Kind != ScreenshotFailure || got[1].Kind != ScreenshotSuccess || got[2].Location != "edge-2" {
		t.Fatalf("shop's screenshots: %+v", got)
	}
	if got[0].Data != nil || got[0].Size != len(newer) || !got[0].At.Equal(at.Add(time.Minute)) || got[0].HTTPStatus != 503 {
		t.Fatalf("a description: %+v", got[0])
	}
	if all := s.Screenshots(); len(all) != 4 {
		t.Fatalf("every screenshot: %d", len(all))
	}
	img, ok := s.ScreenshotImage("shop", "edge-1", ScreenshotFailure)
	if !ok || !bytes.Equal(img.Data, newer) {
		t.Fatalf("the image: %v %v", ok, img.Data)
	}
	if _, ok := s.ScreenshotImage("shop", "edge-3", ScreenshotFailure); ok {
		t.Fatal("an image that was never sent")
	}
	if _, err := s.PutScreenshot(Screenshot{Monitor: "shop", Location: "edge-1", Kind: "maybe", At: at, Data: jpeg}); err == nil {
		t.Fatal("a screenshot of no kind")
	}

	// edge-2 no longer checks shop, and the success is older than what is kept
	n, err := s.PruneScreenshots(func(monitor, location string) bool { return location != "edge-2" }, at.Add(-30*time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("pruned %d: %v", n, err)
	}
	if left := s.Screenshots(); len(left) != 2 {
		t.Fatalf("left: %+v", left)
	}
	if _, ok := s.ScreenshotImage("shop", "edge-2", ScreenshotFailure); ok {
		t.Fatal("a pruned screenshot's image is still there")
	}
}
