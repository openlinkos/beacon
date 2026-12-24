package sshgate

// Files is where the sessions' recordings and transcripts are kept: the recordings directory under
// the data directory by default, or an S3-compatible bucket an HA pair shares (a standby replays
// what the primary recorded; both read and write the same bucket). Names are slash-separated
// relative paths — a day's directory, then the session: 2026/11/04/<id>.cast and .json beside it.

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/openlinkos/beacon/internal/filecapture"
)

// Files is one recordings store. A file that is not there reads as an error naming it; removing
// one that is not there is no error.
type Files interface {
	// CreateStaged reserves a capture, readable under name once it is closed.
	CreateStaged(name string) (filecapture.Capture, error)
	// ReadFile returns all that is under the name (a transcript).
	ReadFile(name string) ([]byte, error)
	// Open streams what is under the name (a recording's replay).
	Open(name string) (io.ReadCloser, error)
	// Remove deletes the file.
	Remove(name string) error
}

type captureWriter = filecapture.Capture

func writeEvidence(f Files, name string, data []byte) error {
	w, err := f.CreateStaged(name)
	if err != nil {
		return err
	}
	n, err := w.Write(data)
	if n != len(data) && err == nil {
		err = io.ErrShortWrite
	}
	if err != nil {
		return errors.Join(err, w.Abandon())
	}
	return w.Close()
}

// DirFiles keeps recordings under one directory, the default (the data directory's recordings
// tree). The day's directories are made as needed, and removed when a prune empties them.
type DirFiles struct {
	Dir string
}

// activeSuffix names the file a capture is written to until it is sealed.
const activeSuffix = "..capture"

// checkName keeps names relative and inside the tree.
func checkName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "..") || strings.Contains(name, "\\") {
		return errors.New("not a plain relative path")
	}
	return nil
}

// CreateStaged reserves a capture which becomes readable under name on Close.
func (d DirFiles) CreateStaged(name string) (filecapture.Capture, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	path := filepath.Join(d.Dir, filepath.FromSlash(name))
	return filecapture.Create(d.Dir, path+activeSuffix, path)
}

// Recover seals the capture of name that a Beacon that was killed left, up to its last whole line, and
// reports whether name can be read now: sealed here, or before.
func (d DirFiles) Recover(name string) (bool, error) {
	if err := checkName(name); err != nil {
		return false, err
	}
	path := filepath.Join(d.Dir, filepath.FromSlash(name))
	if info, err := os.Lstat(path); err == nil {
		return info.Mode().IsRegular(), nil
	}
	return filecapture.Recover(d.Dir, path+activeSuffix, path)
}

// ReadFile implements Files.
func (d DirFiles) ReadFile(name string) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(d.Dir, filepath.FromSlash(name)))
}

// Open implements Files.
func (d DirFiles) Open(name string) (io.ReadCloser, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	return os.Open(filepath.Join(d.Dir, filepath.FromSlash(name)))
}

// Remove implements Files, dropping the day's directories once they are empty.
func (d DirFiles) Remove(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	path := filepath.Join(d.Dir, filepath.FromSlash(name))
	for _, p := range []string{path + activeSuffix, path} { // a capture never sealed goes with it
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	dropEmptyDirs(filepath.Dir(path), d.Dir)
	return nil
}

// dropEmptyDirs removes the day's directory, and the month's and year's above it, once empty.
func dropEmptyDirs(dir, root string) {
	for ; strings.HasPrefix(dir, filepath.Clean(root)+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			return // not empty, or gone: the day goes on
		}
	}
}
