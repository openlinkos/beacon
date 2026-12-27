package testutil

import (
	"bytes"
	"log/slog"
	"os"
	"sync"
	"testing"
)

// Heard is what the default log said while a test listened (Listen), a line of JSON for each record.
type Heard struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (h *Heard) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b.Write(p)
}

func (h *Heard) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.b.String()
}

// audience hands each line to every test that listens.
type audience struct {
	mu sync.Mutex
	of map[*Heard]bool
}

var listening = audience{of: map[*Heard]bool{}}

func (a *audience) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for h := range a.of {
		_, _ = h.Write(p)
	}
	return len(p), nil
}

// ShareLog sends the default log, which is the whole process's, to every test that listens as well as to the
// terminal. A package whose tests run side by side calls it in its TestMain, and none of its tests sets another.
func ShareLog() {
	slog.SetDefault(slog.New(slog.NewMultiHandler(slog.NewTextHandler(os.Stderr, nil),
		slog.NewJSONHandler(&listening, &slog.HandlerOptions{Level: slog.LevelDebug}))))
}

// Listen answers what the default log says, down to debug, until the test ends. It hears the tests beside it too: what
// may stand in no log may stand in none of theirs.
func Listen(t *testing.T) *Heard {
	t.Helper()
	h := &Heard{}
	listening.mu.Lock()
	listening.of[h] = true
	listening.mu.Unlock()
	t.Cleanup(func() {
		listening.mu.Lock()
		defer listening.mu.Unlock()
		delete(listening.of, h)
	})
	return h
}
