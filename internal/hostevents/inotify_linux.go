//go:build linux

package hostevents

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// watcher tells when something under the watched directories changed. It does not say what: the files
// are read again and compared, which is right whatever order the events came in.
type watcher struct {
	fd      int      // the descriptor, kept beside the file: asking the file for it would make its reads block
	f       *os.File // reads wait in the runtime's poller, and end when it is closed
	watched map[string]bool
	lost    atomic.Bool // a watched directory went: its watch went with it
}

const watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB |
	unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

func newWatcher() (*watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	return &watcher{fd: fd, f: os.NewFile(uintptr(fd), "inotify"), watched: map[string]bool{}}, nil
}

func (w *watcher) close() { _ = w.f.Close() }

// watch adds the directories not yet watched; it returns the last error, such as no room for more
// watches (fs.inotify.max_user_watches). A directory that does not exist yet is not an error: its
// parent is watched when it is a watched directory's, and the re-check finds it otherwise.
func (w *watcher) watch(dirs []string) error {
	if w.lost.Swap(false) {
		clear(w.watched) // adding a watch that is still there changes nothing
	}
	var last error
	for _, d := range dirs {
		if w.watched[d] {
			continue
		}
		if _, err := unix.InotifyAddWatch(w.fd, d, watchMask); err != nil {
			if !errors.Is(err, unix.ENOENT) {
				last = err
			}
			continue
		}
		w.watched[d] = true
	}
	return last
}

// changed is sent on, at most once until it is read, whenever an event arrives.
func (w *watcher) changed(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 16<<10)
		for ctx.Err() == nil {
			n, err := w.f.Read(buf)
			if err != nil || n <= 0 {
				return // closed
			}
			// a watched directory that was removed or moved has lost its watch: watch it again when it is back
			for off := 0; off+unix.SizeofInotifyEvent <= n; { // wd, mask, cookie, len: four 32-bit words, then the name
				if binary.NativeEndian.Uint32(buf[off+4:])&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
					w.lost.Store(true)
				}
				off += unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(buf[off+12:]))
			}
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()
	return ch
}
