//go:build !linux

package hostevents

import (
	"context"
	"errors"
)

// inotify is Linux's; elsewhere (development machines) watched files are only read again.
type watcher struct{}

func newWatcher() (*watcher, error) { return nil, errors.New("inotify is Linux's") }

func (w *watcher) close() {}

func (w *watcher) watch([]string) error { return nil }

func (w *watcher) changed(context.Context) <-chan struct{} { return nil }
