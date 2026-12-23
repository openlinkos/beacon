package sshgate

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What each request of SFTP is to Beacon. One that changes the machine is on record as a file transfer, once
// the server says it was done; one that only looks (stat, readdir, realpath, …) passes; and one Beacon does
// not know, or cannot read, is refused, since it may do either. A request that reads or writes through a
// handle must name one the server gave: handles are easily guessed, and what is written through one Beacon
// has not seen would be in no record.

// The requests of version 3 that only look.
var sftpLooks = map[byte]bool{fxpLstat: true, fxpFstat: true, fxpReaddir: true, fxpRealpath: true, fxpStat: true, fxpReadlink: true}

const (
	fxpFstat = 8

	// kinds of our own, for extensions that no request of version 3 is like
	opLook     = 0
	opHardlink = 250
	opCopy     = 251

	// sftpWrites are the flags of an open that may make, empty or change a file.
	sftpWrites = fxfWrite | fxfAppend | fxfCreat | fxfTrunc

	maxSFTPPending = 1 << 16 // the requests of a session that wait for their answers

	// sftpUploadWait is how long an upload's record waits for the attributes a client sets once it closed the file.
	sftpUploadWait = 3 * time.Second
)

// sftpExtensions are the extensions Beacon knows, OpenSSH's, by the request each is like. The client is told
// of these alone, and any other is refused.
var sftpExtensions = map[string]byte{
	"posix-rename@openssh.com":       fxpRename,
	"lsetstat@openssh.com":           fxpSetstat,
	"hardlink@openssh.com":           opHardlink,
	"copy-data":                      opCopy,
	"statvfs@openssh.com":            opLook,
	"fstatvfs@openssh.com":           opLook,
	"fsync@openssh.com":              opLook,
	"limits@openssh.com":             opLook,
	"expand-path@openssh.com":        opLook,
	"home-directory":                 opLook,
	"users-groups-by-id@openssh.com": opLook,
}

// sftpRefusal is why Beacon itself refuses a request, with SFTP's code for it.
type sftpRefusal struct {
	code uint32
	why  string
}

func (r sftpRefusal) Error() string { return r.why }

var (
	errSFTPUnread  = sftpRefusal{fxBadMessage, "this SFTP request cannot be read"}
	errSFTPUnknown = sftpRefusal{fxOpUnsupported, "this SFTP request is not supported"}
	errSFTPHandle  = sftpRefusal{fxFailure, "no file is open under this handle"}
	errSFTPNumber  = sftpRefusal{fxFailure, "a request with this number still waits for its answer"}
	errSFTPPending = sftpRefusal{fxFailure, "too many requests wait for their answers"}

	errNotClosed   = errors.New("the session ended before the file was closed")
	errNotAnswered = errors.New("the session ended before the machine answered")
	errOddAnswer   = errors.New("the machine gave no answer to it")
)

// sftpOp is a request: what it asks for, and what it would be on record as.
type sftpOp struct {
	kind   byte
	rec    *store.TransferRecord // none: it changes nothing by itself
	flags  uint32                // an open's
	mode   string                // the permissions an open gives a file it makes, when they are more than who may read, write and run it
	set    sftpAttrs             // the attributes it sets
	handle string
	file   *sftpFile // the file it reads, writes, changes or closes
	from   *sftpFile // the file a copy reads
	offset int64     // where a write goes
	data   []byte    // what it writes, until it went to the server
	size   int64
	change *fileChange // what an upload's file was before it was opened
}

// ofUpload reports whether op sets attributes of a file the client uploads or has just uploaded, whose
// record then has them.
func (op *sftpOp) ofUpload() bool {
	return (op.kind == fxpSetstat || op.kind == fxpFsetstat) && op.file != nil && op.file.write
}

// sftpFile is a file, or a directory, the client has open.
type sftpFile struct {
	path        string
	now         string // its path once the client renamed it
	dir         bool
	read, write bool
	made        bool   // opening it made or emptied it
	mode        string // the permissions it was made with (sftpOp.mode)
	up, down    int64  // the bytes the server says it wrote, and those it gave
	cut         bool   // it was cut, or extended, to a size through its handle
	copied      bool   // the machine copied another file into it
	source      bool   // or it into another
	failed      error  // a write the server did not make
	change      *fileChange
	track       writeTracker // what is written into it; nil when it cannot be told
	lost        bool         // or it was changed otherwise: what it became is not known
	set         sftpAttrs    // the attributes the client set on it, for its upload's record
	asked       int          // the requests to set them that wait for their answers
	over        bool         // its record is written: what is set from here on has one of its own
}

// sftpUpload is an upload that ended, held back until the client opens another file, or a short time: WinSCP,
// FileZilla and others set the permissions and the time of a file by its path once they closed it, and one
// thing is on record once. Its record has the time it ended, by which lists are in order. The records are a
// chain of hashes: one written is not changed.
type sftpUpload struct {
	file  *sftpFile
	done  []sftpDone // the upload, and what is on record after it
	timer *time.Timer
	due   bool // it waited long enough: the answer it still waits for ends it
}

// idle reports whether no attributes of the file wait for the machine's answer.
func (u *sftpUpload) idle() bool { return u.file.asked == 0 }

// writeTracker follows the writes into a file (filechange.go).
type writeTracker interface {
	write(offset int64, data []byte)
	cut(size int64)
	into(fc *fileChange)
}

// sftpDone is something done on the machine, for the record.
type sftpDone struct {
	rec    store.TransferRecord
	failed error
	change *fileChange // what a file written was and became, where that is known
	upload *sftpFile   // the file an upload wrote
}

// sftpBody reads the fields of a packet one after another; bad says one was not there.
type sftpBody struct {
	b   []byte
	bad bool
}

func (r *sftpBody) take(n int) []byte {
	if r.bad || len(r.b) < n {
		r.bad = true
		return make([]byte, min(n, 8))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *sftpBody) uint32() uint32 { return binary.BigEndian.Uint32(r.take(4)) }
func (r *sftpBody) uint64() uint64 { return binary.BigEndian.Uint64(r.take(8)) }

func (r *sftpBody) bytes() []byte {
	n := r.uint32()
	if r.bad || uint64(n) > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	return r.take(int(n))
}

func (r *sftpBody) string() string { return string(r.bytes()) }

// length is a size or an offset.
func (r *sftpBody) length() int64 {
	n := r.uint64()
	if n > math.MaxInt64 {
		r.bad = true
		return 0
	}
	return int64(n)
}

// sftpAttrs are the attributes a request sets; odd says there are others among them, which only the machine
// knows the meaning of.
type sftpAttrs struct {
	size     *int64
	owner    string
	mode     string
	modified time.Time
	odd      bool
}

func (r *sftpBody) attrs() sftpAttrs {
	var a sftpAttrs
	flags := r.uint32()
	if flags&0x1 != 0 {
		n := r.length()
		a.size = &n
	}
	if flags&0x2 != 0 {
		uid, gid := r.uint32(), r.uint32()
		a.owner = fmt.Sprintf("%d:%d", uid, gid)
	}
	if flags&0x4 != 0 {
		a.mode = fmt.Sprintf("%04o", r.uint32()&0o7777)
	}
	if flags&0x8 != 0 {
		r.uint32() // when it was last read
		a.modified = time.Unix(int64(r.uint32()), 0).UTC()
	}
	a.odd = flags&^0xf != 0
	return a
}

// join adds what b sets.
func (a *sftpAttrs) join(b sftpAttrs) {
	a.mode, a.owner = cmp.Or(b.mode, a.mode), cmp.Or(b.owner, a.owner)
	if !b.modified.IsZero() {
		a.modified = b.modified
	}
}

// onto puts them in an upload's record.
func (a sftpAttrs) onto(t *store.TransferRecord) {
	t.Mode, t.Owner, t.Modified = cmp.Or(a.mode, t.Mode), a.owner, a.modified
}

// special is the mode when it is more than who may read, write and run a file: setuid, setgid or sticky.
func (a sftpAttrs) special() string {
	if len(a.mode) == 4 && a.mode[0] != '0' {
		return a.mode
	}
	return ""
}

// record is the file transfer of setting a on file; none when a sets nothing.
func (a sftpAttrs) record(file string) *store.TransferRecord {
	t := sftpRecord(store.TransferAttributes, file)
	t.NewSize, t.Owner, t.Mode, t.Modified = a.size, a.owner, a.mode, a.modified
	if a.size == nil && a.owner == "" && a.modified.IsZero() {
		if a.mode == "" {
			return nil
		}
		t.Operation = store.TransferChmod
	}
	return t
}

func sftpRecord(operation, file string) *store.TransferRecord {
	return &store.TransferRecord{Operation: operation, Path: file, Protocol: "sftp"}
}

// read makes out a request; f.mu is held. An error is why it does not go to the server, and what it asked
// for is then told as far as it could be read.
func (f *sftpFilter) read(typ byte, body []byte) (sftpOp, error) {
	r := &sftpBody{b: body}
	op := sftpOp{kind: typ}
	switch {
	case sftpLooks[typ]:
		op.kind = opLook
	case typ == fxpExtended:
		kind, known := sftpExtensions[r.string()]
		if !known && !r.bad {
			return op, errSFTPUnknown
		}
		op.kind = kind
	}
	open := func() *sftpFile { op.handle = r.string(); return f.handles[op.handle] }
	needs := false // a file open under the handle it names
	switch op.kind {
	case opLook:
	case fxpOpen:
		file := r.string()
		op.flags = r.uint32()
		a := r.attrs() // of which OpenSSH's server takes the permissions of a file it makes
		op.mode = a.special()
		op.rec = sftpRecord(store.TransferDownload, file)
		if op.flags&sftpWrites != 0 {
			op.rec.Operation = store.TransferUpload
		}
	case fxpOpendir:
		op.file = &sftpFile{path: r.string(), dir: true}
	case fxpRemove:
		op.rec = sftpRecord("remove", r.string())
	case fxpRmdir:
		op.rec = sftpRecord("rmdir", r.string())
	case fxpMkdir:
		op.rec = sftpRecord("mkdir", r.string())
		op.rec.Mode = r.attrs().special()
	case fxpRename:
		op.rec = sftpRecord("rename", r.string())
		op.rec.To = r.string()
	case fxpSymlink, opHardlink: // what it points at comes first, as OpenSSH has it, whatever the draft says
		to := r.string()
		op.rec = sftpRecord(store.TransferSymlink, r.string())
		if op.kind == opHardlink {
			op.rec.Operation = store.TransferHardlink
		}
		op.rec.To = to
	case fxpSetstat:
		file := r.string()
		op.set = r.attrs()
		op.rec = op.set.record(file)
		if typ == fxpSetstat && op.rec != nil && op.set.size == nil { // not a link's own, of lsetstat
			op.file = f.uploaded(file)
		}
	case fxpFsetstat:
		op.file, needs = open(), true
		if op.set = r.attrs(); op.file != nil {
			op.rec = op.set.record(op.file.path)
		}
	case fxpRead:
		op.file, needs = open(), true
	case fxpWrite:
		op.file, needs = open(), true
		op.offset = r.length()
		op.data = r.bytes()
		op.size = int64(len(op.data))
	case fxpClose:
		op.file, needs = open(), true
	case opCopy:
		op.from = open()
		r.uint64() // from where
		r.uint64() // and how much
		op.file, needs = open(), true
		r.uint64() // to where
		if op.from == nil {
			op.file = nil
		}
		if op.file != nil {
			op.rec = sftpRecord(store.TransferCopy, op.from.path)
			op.rec.To = op.file.path
		}
	default:
		return op, errSFTPUnknown
	}
	switch {
	case r.bad:
		return sftpOp{kind: op.kind}, errSFTPUnread
	case op.set.odd:
		return op, errSFTPUnknown
	case needs && op.file == nil:
		return op, errSFTPHandle
	}
	return op, nil
}

// uploaded is the file by that path the client uploads, or uploaded last, when its record can still take what
// is set on it; none when two are open, since either may be meant.
func (f *sftpFilter) uploaded(file string) *sftpFile {
	found := f.opened(file)
	switch len(found) {
	case 0:
		for _, u := range slices.Backward(f.held) {
			if u.file.is(file) {
				return u.file
			}
		}
		return nil
	case 1:
		return found[0]
	}
	return nil
}

// opened are the files by that path the client has open for writing, or is closing.
func (f *sftpFilter) opened(file string) []*sftpFile {
	var out []*sftpFile
	for _, h := range f.handles {
		if h.is(file) {
			out = append(out, h)
		}
	}
	for _, op := range f.pending {
		if op.kind == fxpClose && op.file.is(file) {
			out = append(out, op.file)
		}
	}
	return out
}

// is reports whether the client writes h, and names it so.
func (h *sftpFile) is(file string) bool {
	return h.write && path.Clean(cmp.Or(h.now, h.path)) == path.Clean(file)
}

// settle is what the server's answer to op means, for the record; f.mu is held.
func (f *sftpFilter) settle(op sftpOp, typ byte, body []byte) []sftpDone {
	r := &sftpBody{b: body}
	var failed error
	switch {
	case typ == fxpStatus:
		if code := r.uint32(); code != fxOK {
			failed = errors.New("sftp: " + r.string())
		}
	case typ == fxpHandle && (op.kind == fxpOpen || op.kind == fxpOpendir):
		return f.gave(op, r.string())
	case typ == fxpData && op.kind == fxpRead:
		op.file.down += int64(len(r.bytes()))
		return nil
	default:
		failed = errOddAnswer
	}
	switch op.kind {
	case fxpOpen:
		if failed == nil {
			failed = errOddAnswer
		}
	case fxpWrite:
		if failed == nil {
			op.file.up += op.size
		} else if op.file.write {
			op.file.failed, op.file.lost = failed, true
		}
	case fxpClose:
		return op.file.done(failed)
	case fxpSetstat, fxpFsetstat:
		if !op.ofUpload() {
			break
		}
		h := op.file
		h.asked--
		if failed == nil && !h.over {
			h.cut = h.cut || op.set.size != nil
			h.set.join(op.set)
			op.rec = nil
		} else {
			h.lost = h.lost || op.set.size != nil
		}
		f.release(func(u *sftpUpload) bool { return u.file == h && u.due && u.idle() })
	case fxpRename:
		if failed == nil {
			for _, h := range f.opened(op.rec.Path) {
				h.now = op.rec.To
			}
			for _, u := range f.held {
				if u.file.is(op.rec.Path) {
					u.file.now = op.rec.To
				}
			}
		}
	case opCopy:
		if failed == nil {
			op.from.source = true
			first := !op.file.copied
			op.file.copied = true
			d := sftpDone{rec: *op.rec}
			if first && op.file.change != nil {
				fc := *op.file.change
				fc.afterKnown, fc.afterUnknown = true, true
				d.change = &fc
			}
			return []sftpDone{d}
		}
	}
	if op.rec == nil {
		return nil
	}
	return []sftpDone{{rec: *op.rec, failed: failed}}
}

// gave takes the handle the server gave for op, an open of a file or a directory.
func (f *sftpFilter) gave(op sftpOp, handle string) []sftpDone {
	var done []sftpDone
	if old := f.handles[handle]; old != nil { // one it had given already, and did not say was closed
		done = old.done(errNotClosed)
	}
	if op.kind == fxpOpendir {
		f.handles[handle] = op.file
		return done
	}
	h := &sftpFile{path: op.rec.Path, write: op.flags&sftpWrites != 0, change: op.change}
	h.read = !h.write || op.flags&fxfRead != 0
	existed := op.change != nil && op.change.beforeKnown && op.change.existed
	h.made = op.flags&fxfTrunc != 0 || op.flags&fxfCreat != 0 && !existed
	if h.made && !existed {
		h.mode = op.mode
	}
	if fc := op.change; fc != nil {
		switch {
		case op.flags&fxfTrunc != 0 || fc.beforeKnown && !fc.existed:
			h.track = newStreamed()
		case fc.beforeRead:
			h.track = &patched{buf: append([]byte{}, fc.before...), append: op.flags&fxfAppend != 0}
		}
	}
	if h.write {
		for _, x := range f.opened(h.path) { // two that write one file: what it becomes is neither's
			x.lost, h.lost = true, true
		}
	}
	f.handles[handle] = h
	return done
}

// done is what was written into a file and read from it, once it was closed, or was left open with failed.
// One the machine alone copied into, or from, is on record by the copy.
func (h *sftpFile) done(failed error) []sftpDone {
	if h.dir {
		return nil
	}
	var out []sftpDone
	wrote := h.up > 0 || h.write && (h.made || h.cut || !h.read)
	if wrote && (failed != nil || !h.copied || h.up > 0 || h.cut) {
		d := sftpDone{rec: *sftpRecord(store.TransferUpload, h.path), failed: failed, upload: h}
		d.rec.Size, d.rec.Mode = h.up, h.mode
		if d.failed == nil {
			d.failed = h.failed
		}
		if d.failed == nil && h.change != nil {
			fc := *h.change
			if h.track != nil && !h.lost {
				h.track.into(&fc)
			} else {
				fc.afterKnown, fc.afterUnknown = true, true
			}
			d.change = &fc
		}
		out = append(out, d)
	} else if h.over = true; h.set != (sftpAttrs{}) { // on record as attributes
		out = append(out, sftpDone{rec: *h.set.record(h.path)})
	}
	if h.down > 0 || h.read && !wrote && !h.source {
		d := sftpDone{rec: *sftpRecord(store.TransferDownload, h.path), failed: failed}
		d.rec.Size = h.down
		out = append(out, d)
	}
	return out
}
