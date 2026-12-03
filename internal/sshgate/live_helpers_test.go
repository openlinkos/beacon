package sshgate

import (
	"strings"
	"sync"
	"testing"
)

// liveID waits for exactly one live session and returns its ID.
func (e *env) liveID(t *testing.T) string {
	t.Helper()
	var id string
	waitFor(t, "one live session", func() bool {
		e.g.live.mu.Lock()
		defer e.g.live.mu.Unlock()
		if len(e.g.live.by) != 1 {
			return false
		}
		for k := range e.g.live.by {
			id = k
		}
		return true
	})
	return id
}

// watched collects what a watcher of a live session sees.
type watched struct {
	mu  sync.Mutex
	evs []LiveEvent
}

func (w *watched) follow(events <-chan LiveEvent) {
	for ev := range events {
		w.mu.Lock()
		w.evs = append(w.evs, ev)
		w.mu.Unlock()
	}
}

func (w *watched) saw(typ, part string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ev := range w.evs {
		if ev.Type == typ && strings.Contains(ev.Data, part) {
			return true
		}
	}
	return false
}
