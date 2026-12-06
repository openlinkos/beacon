package sshgate

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// The file manager: the console's browser of a machine's files, over SFTP to the machine as one of its
// accounts. A visit of the console's file manager is one session (metadata only, as SFTP's are;
// filevisit.go), a call without a visit one of its own, and every file moved, made, renamed or removed is a
// file transfer. Listing takes upload or download; reading a file
// download; the rest upload.

// FileEntry is one entry of a directory.
type FileEntry struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"` // file, dir, link or other
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"` // as ls shows it: drwxr-xr-x
	Modified time.Time `json:"modified,omitzero"`
}

// Listing is a directory: its path, as the machine resolves it, and its entries, directories first.
type Listing struct {
	Machine string      `json:"machine"`
	Account string      `json:"account"`
	Path    string      `json:"path"`
	Entries []FileEntry `json:"entries"`
	Session string      `json:"session"`
	// Count is, when asked for, how many entries it holds at every depth, at most maxTree; More says it
	// holds more than that.
	Count *int `json:"count,omitempty"`
	More  bool `json:"more,omitempty"`
}

const (
	fxpLstat    = 7
	fxpOpendir  = 11
	fxpReaddir  = 12
	fxpRealpath = 16
	fxpStat     = 17
	fxpName     = 104
	fxpAttrs    = 105
	fxEOF       = 1
	fxNoSuch    = 2
)

// sftpClient is Beacon's side of SFTP on a session channel. Broken says a request or its answer failed
// to pass, after which the channel is out of step and is not used again.
type sftpClient struct {
	ch     ssh.Channel
	r      *bufio.Reader
	id     uint32
	broken bool
}

func (c *sftpClient) send(typ byte, parts ...any) (uint32, error) {
	c.id++
	b := []byte{0, 0, 0, 0, typ}
	if typ != fxpInit {
		b = binary.BigEndian.AppendUint32(b, c.id)
	}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
			b = append(b, v...)
		case []byte:
			b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
			b = append(b, v...)
		case uint32:
			b = binary.BigEndian.AppendUint32(b, v)
		case uint64:
			b = binary.BigEndian.AppendUint64(b, v)
		}
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)-4))
	_, err := c.ch.Write(b)
	if err != nil {
		c.broken = true
	}
	return c.id, err
}

// reply reads the answer to request id: its type and body.
func (c *sftpClient) reply() (byte, []byte, error) {
	p, err := readPacket(c.r)
	if err != nil {
		c.broken = true
		return 0, nil, err
	}
	if len(p) < 9 {
		return p[4], nil, nil
	}
	return p[4], p[9:], nil
}

// statusError turns a STATUS answer into an error; nil for OK.
func statusError(body []byte, what string) error {
	code, rest, _ := sftpUint32(body)
	msg, _, _ := sftpString(rest)
	switch code {
	case fxOK:
		return nil
	case fxNoSuch:
		return fmt.Errorf("%w: %s", ErrNoFile, what)
	case fxPermissionDenied:
		return fmt.Errorf("%w: %s: permission denied on the machine", ErrBadInput, what)
	}
	return fmt.Errorf("%w: %s: %s", ErrBadInput, what, msg)
}

func (c *sftpClient) handle(typ byte, what string, parts ...any) (string, error) {
	if _, err := c.send(typ, parts...); err != nil {
		return "", err
	}
	t, body, err := c.reply()
	if err != nil {
		return "", err
	}
	if t == fxpStatus {
		return "", statusError(body, what)
	}
	h, _, _ := sftpString(body)
	return h, nil
}

func (c *sftpClient) status(typ byte, what string, parts ...any) error {
	if _, err := c.send(typ, parts...); err != nil {
		return err
	}
	t, body, err := c.reply()
	if err != nil {
		return err
	}
	if t != fxpStatus {
		return fmt.Errorf("%w: %s: unexpected answer", ErrUnreachable, what)
	}
	return statusError(body, what)
}

// attrs reads SFTP attributes.
func attrs(b []byte) (size int64, perm uint32, mtime time.Time, rest []byte) {
	flags, b, _ := sftpUint32(b)
	if flags&0x1 != 0 && len(b) >= 8 {
		size, b = int64(binary.BigEndian.Uint64(b)), b[8:]
	}
	if flags&0x2 != 0 && len(b) >= 8 {
		b = b[8:]
	}
	if flags&0x4 != 0 {
		perm, b, _ = sftpUint32(b)
	}
	if flags&0x8 != 0 && len(b) >= 8 {
		mtime, b = time.Unix(int64(binary.BigEndian.Uint32(b[4:8])), 0).UTC(), b[8:]
	}
	if flags&0x80000000 != 0 {
		n, r, _ := sftpUint32(b)
		b = r
		for i := uint32(0); i < n; i++ {
			_, b, _ = sftpString(b)
			_, b, _ = sftpString(b)
		}
	}
	return size, perm, mtime, b
}

func modeString(perm uint32) (string, string) {
	kind, typ := "-", "file"
	switch perm & 0o170000 {
	case 0o040000:
		kind, typ = "d", "dir"
	case 0o120000:
		kind, typ = "l", "link"
	case 0o100000:
	default:
		kind, typ = "?", "other"
	}
	const rwx = "rwxrwxrwx"
	var b strings.Builder
	b.WriteString(kind)
	for i := 0; i < 9; i++ {
		if perm&(1<<uint(8-i)) != 0 {
			b.WriteByte(rwx[i])
		} else {
			b.WriteByte('-')
		}
	}
	return b.String(), typ
}

// ListFiles lists a directory of machine as account (none: the default the rules allow); path empty is
// the account's home.
func (g *Gate) ListFiles(ctx context.Context, who Actor, machine, account, visit, dir string) (Listing, error) {
	fs, err := g.openFiles(ctx, who, machine, account, visit, "list "+dir)
	if err != nil {
		return Listing{}, err
	}
	defer fs.done()
	if dir, err = fs.c.realpath(dir); err != nil {
		return Listing{}, err
	}
	entries, err := fs.c.readDir(dir, maxListing)
	if err != nil && !errors.Is(err, errTooMany) {
		return Listing{}, err
	}
	out := Listing{Machine: fs.m.Name, Account: fs.m.User, Path: dir, Entries: make([]FileEntry, 0, len(entries)), Session: fs.s.record().ID}
	for _, e := range entries {
		mode, typ := modeString(e.perm)
		out.Entries = append(out.Entries, FileEntry{Name: e.name, Type: typ, Size: e.size, Mode: mode, Modified: e.mtime})
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if (a.Type == "dir") != (b.Type == "dir") {
			return a.Type == "dir"
		}
		return a.Name < b.Name
	})
	return out, nil
}

// DownloadFile streams a file of machine to w, after size tells its length; the transfer is recorded.
func (g *Gate) DownloadFile(ctx context.Context, who Actor, machine, account, visit, file string, size func(int64), w io.Writer) error {
	fs, err := g.openFiles(ctx, who, machine, account, visit, "download "+file)
	if err != nil {
		return err
	}
	defer fs.done()
	var n int64
	err = func() error {
		if _, err := fs.c.send(fxpStat, file); err != nil {
			return err
		}
		t, body, err := fs.c.reply()
		if err != nil {
			return err
		}
		if t == fxpStatus {
			return statusError(body, file)
		}
		total, perm, _, _ := attrs(body)
		if _, typ := modeString(perm); typ != "file" {
			return fmt.Errorf("%w: %s", ErrNotRegular, file)
		}
		h, err := fs.c.handle(fxpOpen, file, file, uint32(fxfRead), uint32(0))
		if err != nil {
			return err
		}
		defer func() { _ = fs.c.status(fxpClose, file, h) }()
		size(total)
		for {
			if fs.ended.Load() {
				return g.endedError(who, fs.m)
			}
			if _, err := fs.c.send(fxpRead, h, uint64(n), uint32(32<<10)); err != nil {
				return err
			}
			t, body, err := fs.c.reply()
			if err != nil {
				return err
			}
			if t == fxpStatus {
				if code, _, _ := sftpUint32(body); code == fxEOF {
					return nil
				}
				return statusError(body, file)
			}
			_, data, _ := sftpUint32(body)
			if _, err := w.Write(data); err != nil {
				return err
			}
			n += int64(len(data))
			fs.s.out.Add(int64(len(data)))
		}
	}()
	g.writeTransfer(fs.s.record(), store.TransferRecord{Operation: store.TransferDownload, Path: file, Size: n, Protocol: "sftp"}, err)
	return err
}

// UploadFile writes r to a file of machine, replacing it; the transfer is recorded.
func (g *Gate) UploadFile(ctx context.Context, who Actor, machine, account, visit, file string, r io.Reader) (int64, error) {
	n, _, err := g.uploadFile(ctx, who, machine, account, visit, file, r, false)
	return n, err
}

// uploadFile is UploadFile that also says which session wrote the file, with the account it signed in
// as: none when it was refused before one opened. With parents, the directories the file goes in are
// made when they are missing, each a file transfer on record.
func (g *Gate) uploadFile(ctx context.Context, who Actor, machine, account, visit, file string, r io.Reader, parents bool) (int64, store.SessionRecord, error) {
	if !path.IsAbs(file) {
		return 0, store.SessionRecord{}, fmt.Errorf("%w: give the file's absolute path", ErrBadInput)
	}
	fs, err := g.openFiles(ctx, who, machine, account, visit, "upload "+file)
	if err != nil {
		return 0, store.SessionRecord{}, err
	}
	defer fs.done()
	var n int64
	fc := readBefore(fs.c, file) // what was there, for the record of what the upload changed
	wrote := newStreamed()
	err = func() error {
		h, err := fs.c.handle(fxpOpen, file, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
		if errors.Is(err, ErrNoFile) && parents {
			g.makeParents(fs, path.Dir(file))
			h, err = fs.c.handle(fxpOpen, file, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
		}
		if err != nil {
			return err
		}
		defer func() { _ = fs.c.status(fxpClose, file, h) }()
		buf := make([]byte, 32<<10)
		for {
			if fs.ended.Load() {
				return g.endedError(who, fs.m)
			}
			k, rerr := r.Read(buf)
			if k > 0 {
				if err := fs.c.status(fxpWrite, file, h, uint64(n), buf[:k]); err != nil {
					return err
				}
				wrote.write(n, buf[:k])
				n += int64(k)
				fs.s.in.Add(int64(k))
			}
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
	}()
	rec := fs.s.record()
	t := store.TransferRecord{Operation: store.TransferUpload, Path: file, Size: n, Protocol: "sftp"}
	if err == nil {
		wrote.into(&fc)
		fc.apply(&t, fs.s.addDiff)
	}
	g.writeTransfer(rec, t, err)
	return n, rec, err
}

// makeParents makes dir and the directories above it that are missing, top down; each one made is a
// file transfer on record, and one that exists already (or cannot be made) is passed over.
func (g *Gate) makeParents(fs *fileSession, dir string) {
	var chain []string
	for d := dir; d != "/" && d != "."; d = path.Dir(d) {
		chain = append([]string{d}, chain...)
	}
	for _, d := range chain {
		if err := fs.c.status(fxpMkdir, d, d, uint32(0)); err == nil {
			g.writeTransfer(fs.s.record(), store.TransferRecord{Operation: "mkdir", Path: d, Protocol: "sftp"}, nil)
		}
	}
}

// FileOp is a change to a machine's files: mkdir, rename (to To, in any directory: a move), remove (a
// file, or an empty directory; with Recursive, a directory with all it holds) or chmod (to Mode, in octal:
// 0755). Visit names the console's visit of the file manager it is part of (filevisit.go).
type FileOp struct {
	Op        string `json:"op"`
	Path      string `json:"path"`
	To        string `json:"to,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Recursive bool   `json:"recursive,omitempty"`
	Account   string `json:"account,omitempty"`
	Visit     string `json:"visit,omitempty"`
}

// ChangeFiles makes a directory, renames or moves, removes or changes permissions, as account; each
// file or directory changed is a file transfer on record.
func (g *Gate) ChangeFiles(ctx context.Context, who Actor, machine string, op FileOp) error {
	if !path.IsAbs(op.Path) || op.Op == "rename" && !path.IsAbs(op.To) {
		return fmt.Errorf("%w: give absolute paths", ErrBadInput)
	}
	var mode uint64
	switch op.Op {
	case "mkdir", "rename", "remove":
	case "chmod":
		var err error
		if mode, err = strconv.ParseUint(op.Mode, 8, 32); err != nil || mode > 0o7777 {
			return fmt.Errorf("%w: mode is the permissions in octal, 0 to 7777: 0755, say", ErrBadInput)
		}
	default:
		return fmt.Errorf("%w: op is mkdir, rename, remove or chmod", ErrBadInput)
	}
	fs, err := g.openFiles(ctx, who, machine, op.Account, op.Visit, op.Op+" "+op.Path)
	if err != nil {
		return err
	}
	defer fs.done()
	t := store.TransferRecord{Operation: op.Op, Path: op.Path, To: op.To, Protocol: "sftp"}
	switch op.Op {
	case "mkdir":
		err = fs.c.status(fxpMkdir, op.Path, op.Path, uint32(0))
	case "rename":
		err = fs.c.status(fxpRename, op.Path, op.Path, op.To)
	case "chmod":
		t.Mode = fmt.Sprintf("%04o", mode)
		err = fs.c.status(fxpSetstat, op.Path, op.Path, uint32(0x4), uint32(mode))
	case "remove":
		if op.Recursive {
			return g.removeTree(who, fs, op.Path)
		}
		if err = fs.c.status(fxpRemove, op.Path, op.Path); err != nil && !errors.Is(err, ErrNoFile) {
			if rerr := fs.c.status(fxpRmdir, op.Path, op.Path); rerr == nil {
				err = nil
			}
		}
	}
	g.writeTransfer(fs.s.record(), t, err)
	return err
}
