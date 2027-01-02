package hostevents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/openlinkos/beacon/internal/targets"
)

// File integrity monitoring: the configured files, and the files under the configured directories down
// to maxDepth levels, at most maxWatchedFiles in all. The first reading is what the machine had when
// the collector started, and sends nothing. After that a file that appears, goes, or changes its
// content, its mode or its owner is an event with the new SHA-256, mode and owner; the content itself
// never leaves the machine. inotify says when to read again (inotify_linux.go), within a second; and
// everything is read again every recheck whatever inotify said, which also finds a change made while a
// watch was missing. Without inotify only the re-check remains, every minute.

const (
	maxWatchedFiles = 2000
	maxDepth        = 3
	maxHashBytes    = 16 << 20 // a larger file is known by its size and times alone
	fileSettle      = time.Second
)

// fileState is what is remembered of a watched file.
type fileState struct {
	sum     string // SHA-256 of a regular file's content or of a link's target; "" for a directory
	mode    fs.FileMode
	uid     uint32
	size    int64
	modTime time.Time
}

// same reports whether the file looks untouched: then its content is not read again between re-checks.
func (s fileState) same(fi fs.FileInfo) bool {
	return s.mode == fi.Mode() && s.size == fi.Size() && s.modTime.Equal(fi.ModTime()) && s.uid == ownerOf(fi)
}

// scanFiles reads the watched paths. prev, when given, lends the sums of files that look untouched; dirs
// are the directories to watch: the configured ones, those under them, and the files' own.
func scanFiles(paths []string, prev map[string]fileState) (state map[string]fileState, dirs []string) {
	state = map[string]fileState{}
	seenDir := map[string]bool{}
	dir := func(d string) {
		if !seenDir[d] {
			seenDir[d] = true
			dirs = append(dirs, d)
		}
	}
	var visit func(p string, depth int)
	visit = func(p string, depth int) {
		if len(state) >= maxWatchedFiles {
			return
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return
		}
		st := fileState{mode: fi.Mode(), uid: ownerOf(fi), size: fi.Size(), modTime: fi.ModTime()}
		switch {
		case fi.IsDir():
			state[p] = fileState{mode: st.mode, uid: st.uid}
			dir(p)
			if depth >= maxDepth {
				return
			}
			ents, err := os.ReadDir(p)
			if err != nil {
				return
			}
			for _, e := range ents {
				visit(filepath.Join(p, e.Name()), depth+1)
			}
			return
		case fi.Mode()&fs.ModeSymlink != 0:
			if target, err := os.Readlink(p); err == nil {
				sum := sha256.Sum256([]byte(target))
				st.sum = hex.EncodeToString(sum[:])
			}
		case fi.Mode().IsRegular():
			if old, ok := prev[p]; ok && old.same(fi) {
				st.sum = old.sum
			} else {
				st.sum = hashFile(p)
			}
		}
		state[p] = st
	}
	for _, p := range paths {
		dir(filepath.Dir(p)) // where the file is made, replaced and removed
		visit(p, 0)
	}
	return state, dirs
}

// hashFile is the SHA-256 of a file's content, "" when it cannot be read or is too large to read each time.
func hashFile(path string) string {
	f, err := os.Open(path) //nolint:gosec // a watched file, read for its hash alone
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, maxHashBytes+1)); err != nil || n > maxHashBytes {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// modeText is a file's permission bits as chmod takes them, with the set-ID and sticky bits.
func modeText(m fs.FileMode) string {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return fmt.Sprintf("%04o", bits)
}

// diffFiles sends what changed between two readings.
func (c *Collector) diffFiles(old, cur map[string]fileState) {
	for p, st := range cur {
		was, had := old[p]
		change := ""
		switch {
		case !had:
			change = "created"
		case was.sum != st.sum || was.mode != st.mode || was.uid != st.uid:
			change = "modified"
		default:
			continue
		}
		c.emit(targets.Event{Kind: targets.EventFile, Path: p, Change: change, SHA256: st.sum, Mode: modeText(st.mode), Owner: c.uidName(st.uid)})
	}
	for p := range old {
		if _, still := cur[p]; !still {
			c.emit(targets.Event{Kind: targets.EventFile, Path: p, Change: "deleted"})
		}
	}
}

// runFiles watches paths until ctx ends.
func (c *Collector) runFiles(ctx context.Context, paths []string) {
	state, dirs := scanFiles(paths, nil)
	w, err := newWatcher()
	recheck := c.Recheck
	if err != nil {
		if recheck <= 0 {
			recheck = time.Minute
		}
		c.setStatus(KindFiles, "recheck", true, true, "cannot use inotify: watched files are read again every interval instead of when they change",
			"interval", recheck.String(), "err", err.Error())
	} else {
		defer w.close()
		if recheck <= 0 {
			recheck = 5 * time.Minute
		}
		if missed := w.watch(dirs); missed != nil {
			c.setStatus(KindFiles, "inotify", true, true, "no inotify watch for some directories: their files are found changed at the next re-check only",
				"interval", recheck.String(), "err", missed.Error())
		} else {
			c.setStatus(KindFiles, "inotify", true, false, "watching files with inotify", "files", len(state))
		}
	}
	var changed <-chan struct{}
	if w != nil {
		changed = w.changed(ctx)
	}
	tick := time.NewTicker(recheck)
	defer tick.Stop()
	for {
		var prev map[string]fileState
		select {
		case <-ctx.Done():
			return
		case <-tick.C: // everything, content included
		case <-changed:
			select { // let a burst of writes finish
			case <-ctx.Done():
				return
			case <-time.After(fileSettle):
			}
			prev = state
		}
		cur, dirs := scanFiles(paths, prev)
		c.diffFiles(state, cur)
		state = cur
		if w != nil {
			_ = w.watch(dirs)
		}
	}
}
