package monitors

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
)

// TestUpToNow: the response-time chart never shows a time still to come. VictoriaMetrics answers a range
// that ends at the next step with a point at that step's end; it is shown at now, and the points before
// it stay where they are.
func TestUpToNow(t *testing.T) {
	now := time.Date(2026, 12, 7, 1, 17, 30, 0, time.UTC)
	at := func(h, m int) float64 { return float64(time.Date(2026, 12, 7, h, m, 0, 0, time.UTC).Unix()) }
	series := []bridge.LatencySeries{
		{Location: "edge-1", Points: [][2]float64{{at(1, 0), 12}, {at(1, 15), 14}, {at(1, 30), 11}}},
		{Location: "edge-2", Points: [][2]float64{{at(1, 15), 9}}},
	}
	got := upToNow(series, now)
	if p := got[0].Points; p[0][0] != at(1, 0) || p[1][0] != at(1, 15) || p[2][0] != float64(now.Unix()) || p[2][1] != 11 {
		t.Errorf("edge-1: %v", p)
	}
	if p := got[1].Points; p[0][0] != at(1, 15) {
		t.Errorf("edge-2: %v", p)
	}
}
