package sshgate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// The file manager's work on a directory with all it holds: counting what is in it, removing it, and
// downloading it as one gzipped tar, each over the visit's SFTP and each file or directory a file
// transfer on record, as an SFTP client's own recursive get or rm would leave.

const fxpReadlink = 19

// maxListing is how many entries a directory's listing shows, and maxTree how many a directory's tree
// may hold for the file manager to remove or download it whole; a larger one is a shell's work.
const (
	maxListing = 10000
	maxTree    = 10000
)

// errTooMany is a directory, or a tree, with more entries than asked for.
var errTooMany = errors.New("too many entries")

// dirEntry is an entry of a directory as SFTP lists it: its attributes are its own, a link's not
// followed.
type dirEntry struct {
	name  string
	size  int64
	perm  uint32
	mtime time.Time
}

// realpath is p as the machine resolves it; none is the account's home.
func (c *sftpClient) realpath(p string) (string, error) {
	if p == "" {
		p = "."
	}
	if _, err := c.send(fxpRealpath, p); err != nil {
		return "", err
	}
	t, body, err := c.reply()
	if err != nil {
		return "", err
	}
	if t == fxpStatus {
		return "", statusError(body, p)
	}
	if _, rest, ok := sftpUint32(body); ok {
		if name, _, ok := sftpString(rest); ok {
			return name, nil
		}
	}
	return p, nil
}

// stat is p's attributes, a link followed.
func (c *sftpClient) stat(p string) (dirEntry, error) {
	if _, err := c.send(fxpStat, p); err != nil {
		return dirEntry{}, err
	}
	t, body, err := c.reply()
	if err != nil {
		return dirEntry{}, err
	}
	if t == fxpStatus {
		return dirEntry{}, statusError(body, p)
	}
	size, perm, mtime, _ := attrs(body)
	return dirEntry{name: path.Base(p), size: size, perm: perm, mtime: mtime}, nil
}

// readDir lists dir, without . and .., up to limit entries (errTooMany, with them, when there are more).
// A failure part of the way leaves what was read.
func (c *sftpClient) readDir(dir string, limit int) ([]dirEntry, error) {
	h, err := c.handle(fxpOpendir, dir, dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.status(fxpClose, dir, h) }()
	var out []dirEntry
	seen := map[string]bool{}
	for {
		if _, err := c.send(fxpReaddir, h); err != nil {
			return out, err
		}
		t, body, err := c.reply()
		if err != nil {
			return out, err
		}
		if t == fxpStatus {
			return out, nil // the end, or a failure: what was read stands
		}
		n, rest, _ := sftpUint32(body)
		for i := uint32(0); i < n; i++ {
			var name string
			var ok bool
			if name, rest, ok = sftpString(rest); !ok {
				break
			}
			_, rest, _ = sftpString(rest) // the long name
			size, perm, mtime, r := attrs(rest)
			rest = r
			// a name is one component (SFTP's readdir); one a machine gives with a slash or a NUL would
			// lead a walk, and the archive's names, out of the directory, as a downloaded tar's "../"; and
			// a name is listed once: one given again, as a link and then a directory, would have the
			// archive hold files under the link, which an extractor follows out of the directory
			if name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || seen[name] {
				continue
			}
			seen[name] = true
			if len(out) == limit {
				return out, errTooMany
			}
			out = append(out, dirEntry{name: name, size: size, perm: perm, mtime: mtime})
		}
	}
}

// treeEntry is an entry under a directory: its path, and its attributes.
type treeEntry struct {
	path string
	dirEntry
}

// walk lists what is under dir at every depth, each directory before what it holds, up to limit entries
// (errTooMany when there are more). A link is listed, not followed.
func (c *sftpClient) walk(dir string, limit int) ([]treeEntry, error) {
	var out []treeEntry
	var visit func(d string) error
	visit = func(d string) error {
		entries, err := c.readDir(d, limit-len(out))
		if err != nil {
			return err
		}
		for _, e := range entries {
			out = append(out, treeEntry{path: path.Join(d, e.name), dirEntry: e})
		}
		for _, e := range entries {
			if _, typ := modeString(e.perm); typ == "dir" {
				if err := visit(path.Join(d, e.name)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, visit(dir)
}

// CountFiles says how many entries dir of machine holds at every depth, up to maxTree, and whether it
// holds more: what the console says before removing it.
func (g *Gate) CountFiles(ctx context.Context, who Actor, machine, account, visit, dir string) (int, bool, error) {
	fs, err := g.openFiles(ctx, who, machine, account, visit, "count "+dir)
	if err != nil {
		return 0, false, err
	}
	defer fs.done()
	if dir, err = fs.c.realpath(dir); err != nil {
		return 0, false, err
	}
	entries, err := fs.c.walk(dir, maxTree)
	if errors.Is(err, errTooMany) {
		return len(entries), true, nil
	}
	return len(entries), false, err
}

// removeTree removes dir with all it holds, what it holds first and each directory once it is empty,
// each a file transfer of its own (remove, or rmdir for a directory). A tree of more than maxTree entries
// is left alone. What cannot be removed stays, and the error says how many did not go.
func (g *Gate) removeTree(who Actor, fs *fileSession, dir string) error {
	entries, err := fs.c.walk(dir, maxTree)
	switch {
	case errors.Is(err, errTooMany):
		return fmt.Errorf("%w: %s holds more than %d entries; remove it in a shell, where its command is on record", ErrBadInput, dir, maxTree)
	case err != nil:
		return err
	}
	entries = append([]treeEntry{{path: dir, dirEntry: dirEntry{perm: 0o040000}}}, entries...)
	failed := 0
	var first error
	for i := len(entries) - 1; i >= 0; i-- { // what a directory holds before the directory
		if fs.ended.Load() {
			return g.endedError(who, fs.m)
		}
		e := entries[i]
		op, kind := "remove", byte(fxpRemove)
		if _, typ := modeString(e.perm); typ == "dir" {
			op, kind = "rmdir", fxpRmdir
		}
		err := fs.c.status(kind, e.path, e.path)
		g.writeTransfer(fs.s.record(), store.TransferRecord{Operation: op, Path: e.path, Protocol: "sftp"}, err)
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
		}
	}
	if first != nil {
		return fmt.Errorf("%d of %d entries were not removed: %w", failed, len(entries), first)
	}
	return nil
}

// DownloadArchive streams dir of machine, with all it holds, to w as a gzipped tar (its files,
// directories and links, with their permissions and times), after start is told the archive's name.
// Each file in it is a download on record, as an SFTP client's recursive get would leave; one that cannot
// be read is left out, its transfer failed. A tree of more than maxTree entries is refused before
// anything is sent.
func (g *Gate) DownloadArchive(ctx context.Context, who Actor, machine, account, visit, dir string, start func(name string), w io.Writer) error {
	fs, err := g.openFiles(ctx, who, machine, account, visit, "archive "+dir)
	if err != nil {
		return err
	}
	defer fs.done()
	if dir, err = fs.c.realpath(dir); err != nil {
		return err
	}
	top, err := fs.c.stat(dir)
	if err != nil {
		return err
	}
	if _, typ := modeString(top.perm); typ != "dir" {
		return fmt.Errorf("%w: %s is not a directory; download it as a file", ErrBadInput, dir)
	}
	entries, err := fs.c.walk(dir, maxTree)
	switch {
	case errors.Is(err, errTooMany):
		return fmt.Errorf("%w: %s holds more than %d entries; archive it in a shell, where its command is on record", ErrBadInput, dir, maxTree)
	case err != nil:
		return err
	}
	base := path.Base(dir)
	if base == "/" {
		base = "root"
	}
	start(base + ".tar.gz")
	zw := gzip.NewWriter(w)
	tw := tar.NewWriter(zw)
	name := func(p string) string { return path.Join(base, strings.TrimPrefix(p, dir)) }
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: base + "/", Mode: int64(top.perm & 0o7777), ModTime: top.mtime}); err != nil {
		return err
	}
	for _, e := range entries {
		if fs.ended.Load() {
			return g.endedError(who, fs.m)
		}
		h := &tar.Header{Name: name(e.path), Mode: int64(e.perm & 0o7777), ModTime: e.mtime}
		switch _, typ := modeString(e.perm); typ {
		case "dir":
			h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
			err = tw.WriteHeader(h)
		case "link":
			target, lerr := fs.c.readlink(e.path)
			if lerr != nil {
				continue // a link that cannot be read is left out
			}
			h.Typeflag, h.Linkname = tar.TypeSymlink, target
			err = tw.WriteHeader(h)
		case "file":
			h.Typeflag, h.Size = tar.TypeReg, e.size
			err = g.archiveFile(fs, tw, h, e.path)
		default:
			continue
		}
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return zw.Close()
}

// archiveFile writes file into the archive under h, h.Size bytes of it as it was listed (a file that
// shrank since is padded with zeros, one that grew cut there), and records its download.
func (g *Gate) archiveFile(fs *fileSession, tw *tar.Writer, h *tar.Header, file string) error {
	fh, err := fs.c.handle(fxpOpen, file, file, uint32(fxfRead), uint32(0))
	if err != nil { // unreadable: left out of the archive, its transfer failed
		g.writeTransfer(fs.s.record(), store.TransferRecord{Operation: store.TransferDownload, Path: file, Protocol: "sftp"}, err)
		return nil
	}
	defer func() { _ = fs.c.status(fxpClose, file, fh) }()
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	var n int64
	var rerr error
	for n < h.Size {
		if _, rerr = fs.c.send(fxpRead, fh, uint64(n), uint32(min(32<<10, h.Size-n))); rerr != nil {
			break
		}
		var t byte
		var body []byte
		if t, body, rerr = fs.c.reply(); rerr != nil {
			break
		}
		if t == fxpStatus {
			if code, _, _ := sftpUint32(body); code != fxEOF {
				rerr = statusError(body, file)
			}
			break
		}
		_, data, _ := sftpUint32(body)
		data = data[:min(int64(len(data)), h.Size-n)]
		if _, err := tw.Write(data); err != nil {
			return err
		}
		n += int64(len(data))
		fs.s.out.Add(int64(len(data)))
	}
	g.writeTransfer(fs.s.record(), store.TransferRecord{Operation: store.TransferDownload, Path: file, Size: n, Protocol: "sftp"}, rerr)
	if fs.c.broken {
		return rerr
	}
	if pad := h.Size - n; pad > 0 { // shrank, or could not be read to its end: the archive still holds h.Size
		_, err := io.CopyN(tw, zeros{}, pad)
		return err
	}
	return nil
}

// readlink is where the link at p points.
func (c *sftpClient) readlink(p string) (string, error) {
	if _, err := c.send(fxpReadlink, p); err != nil {
		return "", err
	}
	t, body, err := c.reply()
	if err != nil {
		return "", err
	}
	if t == fxpStatus {
		return "", statusError(body, p)
	}
	_, rest, _ := sftpUint32(body)
	target, _, _ := sftpString(rest)
	return target, nil
}

// zeros reads as an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
