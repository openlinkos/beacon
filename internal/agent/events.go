package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/version"
)

// Security events, sent to the gateway as they happen (targets.EventsPath): what the security
// collection emits waits in memory for at most eventsSettle, so that a burst is one request, and goes
// as gzipped JSON lines. A post the gateway could not take waits on disk, beside the samples' queue,
// and goes first when the gateway takes posts again; what it refuses for good (a wrong token, a body it
// cannot read) is dropped. A gateway without the route (404, one older than security events) is told
// of once in the log, and the events are dropped.

const (
	eventsBuffer = 10000            // events waiting in memory; past it the newest are dropped and counted
	eventsQueue  = 16 << 20         // bytes of events waiting on disk; past it the oldest batches go
	eventsRetry  = 30 * time.Second // how often queued events are tried again while nothing new comes
)

var eventsSettle = 500 * time.Millisecond

type eventQueue struct {
	mu      sync.Mutex
	buf     []targets.Event
	wake    chan struct{}
	dropped atomic.Int64
	missing bool   // the gateway has no route for events, and the log said so; the sender's alone
	start   string // a word of this start of the collector, which with count names each event
	count   atomic.Uint64
}

// emit takes an event from the security collection.
func (a *Agent) emit(e targets.Event) {
	q := &a.events
	if e.ID == "" { // given once: a batch keeps it however often it is sent, from memory or from the disk
		e.ID = q.start + "-" + strconv.FormatUint(q.count.Add(1), 10)
	}
	q.mu.Lock()
	if len(q.buf) >= eventsBuffer {
		q.mu.Unlock()
		q.dropped.Add(1)
		return
	}
	q.buf = append(q.buf, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (a *Agent) eventsDir() string { return filepath.Join(a.cfg.StateDir, "events") }

// sendEvents sends events until ctx ends; what still waits then is put on disk for the next start.
func (a *Agent) sendEvents(ctx context.Context) {
	if a.cfg.Events == nil {
		return
	}
	retry := time.NewTicker(eventsRetry)
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, batch := range a.takeEvents() {
				a.enqueueEvents(batch)
			}
			return
		case <-a.events.wake:
			sleep(ctx, eventsSettle)
		case <-retry.C:
		}
		a.flushEvents(ctx)
	}
}

// takeEvents empties the buffer into batches as the gateway takes them, each gzipped JSON lines.
func (a *Agent) takeEvents() [][]byte {
	q := &a.events
	q.mu.Lock()
	events := q.buf
	q.buf = nil
	q.mu.Unlock()
	var out [][]byte
	for len(events) > 0 {
		n := min(len(events), targets.MaxEvents/2) // well under the gateway's bounds, whatever the events hold
		var gz bytes.Buffer
		zw := gzip.NewWriter(&gz)
		enc := json.NewEncoder(zw)
		for _, e := range events[:n] {
			_ = enc.Encode(e)
		}
		_ = zw.Close()
		out = append(out, gz.Bytes())
		events = events[n:]
	}
	return out
}

// flushEvents sends what waits in memory, then what waits on disk, oldest first.
func (a *Agent) flushEvents(ctx context.Context) {
	failed := false
	for _, batch := range a.takeEvents() {
		if failed {
			a.enqueueEvents(batch)
			continue
		}
		if err := a.postEvents(ctx, batch); err != nil && !a.eventsRefused(err) {
			failed = true
			a.enqueueEvents(batch)
			a.cfg.Log.Warn("cannot send security events; they wait on disk", "err", err)
		}
	}
	if failed {
		return
	}
	files, _ := a.queuedEvents()
	for i, f := range files {
		if i >= 10 { // the rest next time
			break
		}
		b, err := os.ReadFile(f) //nolint:gosec // our own queue
		if err == nil {
			err = a.postEvents(ctx, b)
		}
		if err != nil && !a.eventsRefused(err) {
			return
		}
		_ = os.Remove(f)
	}
}

// eventsRefused reports a refusal that sending again cannot fix, and says once when it is a gateway
// that takes no security events.
func (a *Agent) eventsRefused(err error) bool {
	var pe *pushError
	if errors.As(err, &pe) && pe.code == http.StatusNotFound {
		if !a.events.missing {
			a.events.missing = true
			a.cfg.Log.Warn("the gateway takes no security events: they are dropped until Beacon is upgraded or takes them")
		}
		return true
	}
	return permanent(err)
}

func (a *Agent) postEvents(ctx context.Context, gz []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Gateway+targets.EventsPath, bytes.NewReader(gz))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "application/x-ndjson")
	req.Header.Set("User-Agent", "beacon-probe/"+version.Version)
	resp, err := a.cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return &pushError{code: resp.StatusCode, msg: string(bytes.TrimSpace(body))}
	}
	a.events.missing = false
	return nil
}

func (a *Agent) enqueueEvents(gz []byte) {
	name := filepath.Join(a.eventsDir(), strconv.FormatInt(a.cfg.Now().UnixNano(), 10)+".jsonl.gz")
	if err := writeAtomic(name, gz); err != nil {
		a.cfg.Log.Error("cannot queue security events", "err", err)
		return
	}
	files, size := a.queuedEvents()
	for len(files) > 0 && size > eventsQueue {
		if st, err := os.Stat(files[0]); err == nil {
			size -= st.Size()
		}
		_ = os.Remove(files[0])
		files = files[1:]
		a.events.dropped.Add(1)
	}
}

// queuedEvents lists the queued batches of events, oldest first, and their total size.
func (a *Agent) queuedEvents() ([]string, int64) {
	files, _ := filepath.Glob(filepath.Join(a.eventsDir(), "*.jsonl.gz"))
	sort.Strings(files)
	var size int64
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			size += st.Size()
		}
	}
	return files, size
}
