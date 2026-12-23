package filecapture

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Recover seals a capture that nobody writes any more: one a process that was killed left at active, or
// one whose last write failed. It keeps the whole lines there are and cuts what follows the last of them,
// so that what is sealed reads to its end, and reports whether there was anything to keep; a capture
// without one whole line is removed. active and sealed must be siblings under root.
func Recover(root, active, sealed string) (bool, error) {
	info, err := os.Lstat(active)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("the capture is not a regular file")
	}
	if _, err := os.Lstat(sealed); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return false, err
		}
		return false, fs.ErrExist
	}
	f, err := os.OpenFile(active, os.O_RDWR, 0) //nolint:gosec // under the caller's private storage root
	if err != nil {
		return false, err
	}
	end, err := wholeLines(f, info.Size())
	if err == nil && end > 0 && end < info.Size() {
		err = f.Truncate(end)
	}
	if err != nil {
		return false, errors.Join(err, f.Close())
	}
	if end == 0 {
		return false, errors.Join(f.Close(), os.Remove(active))
	}
	w := &Writer{file: f, active: active, sealed: sealed, root: filepath.Clean(root)}
	if err := w.seal(); err != nil {
		return false, err
	}
	return true, nil
}

// wholeLines is how many of f's size bytes its whole lines take: up to and with the last line's end.
func wholeLines(f io.ReaderAt, size int64) (int64, error) {
	buf := make([]byte, 64<<10)
	for size > 0 {
		n := min(size, int64(len(buf)))
		if _, err := f.ReadAt(buf[:n], size-n); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if i := bytes.LastIndexByte(buf[:n], '\n'); i >= 0 {
			return size - n + int64(i) + 1, nil
		}
		size -= n
	}
	return 0, nil
}
