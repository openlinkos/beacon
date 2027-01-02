package gateway

import (
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
)

// TestGatewayKeepsWhatCollectorsSay: what a machine's collector pushes with its host token is read as it
// passes, and a probe location's is not.
func TestGatewayKeepsWhatCollectorsSay(t *testing.T) {
	e := newEnv(t, false)
	tr := collectors.NewTracker()
	heard := map[string]time.Time{}
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	e.deps.Collectors, e.deps.HeardMachine = tr, func(m string, at time.Time) { heard[m] = at }
	e.deps.Now = func() time.Time { return now }
	e.h = Handler(e.deps)

	text := func(ts int64, idle, busy float64) string {
		var b strings.Builder
		fmt.Fprintf(&b, "beacon_probe_build_info{version=\"0.3.0\",host=\"evil\"} 1 %d\n", ts)
		fmt.Fprintf(&b, "node_cpu_seconds_total{cpu=\"0\",mode=\"idle\"} %g %d\n", idle, ts)
		fmt.Fprintf(&b, "node_cpu_seconds_total{cpu=\"0\",mode=\"user\"} %g %d\n", busy, ts)
		fmt.Fprintf(&b, "node_memory_MemTotal_bytes 8e+09 %d\nnode_memory_MemAvailable_bytes 2e+09 %d\nnode_load1 1.5 %d\n", ts, ts, ts)
		fmt.Fprintf(&b, "node_filesystem_size_bytes{mountpoint=\"/\",fstype=\"ext4\"} 1e+11 %d\nnode_filesystem_avail_bytes{mountpoint=\"/\",fstype=\"ext4\"} 9e+10 %d\n", ts, ts)
		return b.String()
	}
	code(t, e.do("POST", "/api/v1/import/prometheus", e.host, text(now.UnixMilli(), 100, 10)), http.StatusNoContent, "")
	said, ok := tr.Last("worker-us")
	if !ok || said.Version != "0.3.0" || !said.LastSeen.Equal(now) || said.CPU != nil || said.Memory == nil || *said.Memory != 75 || *said.Load1 != 1.5 ||
		math.Abs(*said.Disk-10) > 1e-9 {
		t.Fatalf("after the first push: %+v", said)
	}
	if !heard["worker-us"].Equal(now) {
		t.Errorf("the machine was not heard: %v", heard)
	}
	now = now.Add(15 * time.Second)
	code(t, e.do("POST", "/api/v1/import/prometheus", e.host, text(now.UnixMilli(), 112, 13)), http.StatusNoContent, "")
	if said, _ = tr.Last("worker-us"); said.CPU == nil || math.Abs(*said.CPU-20) > 1e-9 || !said.LastSeen.Equal(now) {
		t.Fatalf("after the second push: %+v", said)
	}

	// remote write says only that the machine wrote
	now = now.Add(15 * time.Second)
	code(t, e.write(e.host, writeRequest([]string{"__name__", "up"})), http.StatusNoContent, "")
	if said, _ = tr.Last("worker-us"); !said.LastSeen.Equal(now) || said.CPU == nil || !heard["worker-us"].Equal(now) {
		t.Errorf("after a remote write: %+v, heard %v", said, heard)
	}

	// a probe location's pushes and a heartbeat's are no machine's
	code(t, e.do("POST", "/api/v1/import/prometheus", e.probe, text(now.UnixMilli(), 1, 1)), http.StatusNoContent, "")
	code(t, e.do("POST", "/api/v1/import/prometheus", e.beat, "beacon_heartbeat_last_success_timestamp_seconds{heartbeat=\"nas\"} 1\n"), http.StatusNoContent, "")
	if tr.Len() != 1 || len(heard) != 1 {
		t.Errorf("%d subjects kept and %d heard, want the machine alone", tr.Len(), len(heard))
	}

	// a push the gateway refuses says nothing
	before := heard["worker-us"]
	now = now.Add(15 * time.Second)
	code(t, e.do("POST", "/api/v1/import/prometheus", "lbt_wrong", text(now.UnixMilli(), 1, 1)), http.StatusUnauthorized, "")
	if !heard["worker-us"].Equal(before) {
		t.Error("a refused push counted as the machine's")
	}

	// a gateway without a tracker goes on as before
	e.deps.Collectors, e.deps.HeardMachine = nil, nil
	e.h = Handler(e.deps)
	code(t, e.do("POST", "/api/v1/import/prometheus", e.host, text(now.UnixMilli(), 1, 1)), http.StatusNoContent, "")
	code(t, e.write(e.host, writeRequest([]string{"__name__", "up"})), http.StatusNoContent, "")
}
