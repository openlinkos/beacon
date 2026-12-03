package sshgate

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/openlinkos/beacon/internal/store"
)

// SFTP through the channel: each operation is checked against the access rules as it is asked for
// (reading a file takes download; writing, removing, renaming and making directories take upload;
// listing takes either), and each file moved is a file transfer on record, with its size and result.
// A refused operation gets SFTP's permission-denied answer with the reason, and is on record too. The
// session itself keeps only its metadata, as before: the bytes of the files are not recorded.

// SFTP packet types (draft-ietf-secsh-filexfer-02, the version OpenSSH speaks).
const (
	fxpInit     = 1
	fxpVersion  = 2
	fxpOpen     = 3
	fxpClose    = 4
	fxpRead     = 5
	fxpWrite    = 6
	fxpSetstat  = 9
	fxpFsetstat = 10
	fxpRemove   = 13
	fxpMkdir    = 14
	fxpRmdir    = 15
	fxpRename   = 18
	fxpSymlink  = 20
	fxpStatus   = 101
	fxpHandle   = 102
	fxpData     = 103
	fxpExtended = 200

	fxfRead   = 0x01
	fxfWrite  = 0x02
	fxfAppend = 0x04
	fxfCreat  = 0x08
	fxfTrunc  = 0x10

	fxOK               = 0
	fxPermissionDenied = 3

	maxSFTPPacket = 4 << 20
)

type sftpOp struct {
	kind   byte
	path   string
	to     string
	flags  uint32
	handle string
}

type sftpFile struct {
	path        string
	read, write bool
	up, down    int64
}

// sftpFilter sits between the client and the machine's SFTP server.
type sftpFilter struct {
	g   *Gate
	who Actor
	m   store.Machine
	s   *session

	wmu     sync.Mutex // writes to the client: the server's packets and the refusals
	client  io.Writer
	mu      sync.Mutex
	pending map[uint32]sftpOp
	handles map[string]*sftpFile
}

func newSFTPFilter(g *Gate, who Actor, m store.Machine, s *session, client io.Writer) *sftpFilter {
	return &sftpFilter{g: g, who: who, m: m, s: s, client: client, pending: map[uint32]sftpOp{}, handles: map[string]*sftpFile{}}
}

// readPacket reads one SFTP packet, its length included.
func readPacket(r io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n == 0 || n > maxSFTPPacket {
		return nil, fmt.Errorf("an SFTP packet of %d bytes", n)
	}
	p := make([]byte, 4+n)
	copy(p, head[:])
	if _, err := io.ReadFull(r, p[4:]); err != nil {
		return nil, err
	}
	return p, nil
}

// sftpString reads an SFTP string from b and returns it and the rest.
func sftpString(b []byte) (string, []byte, bool) {
	if len(b) < 4 {
		return "", nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(len(b)-4) < uint64(n) {
		return "", nil, false
	}
	return string(b[4 : 4+n]), b[4+n:], true
}

func sftpUint32(b []byte) (uint32, []byte, bool) {
	if len(b) < 4 {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(b), b[4:], true
}

// allowed reports whether who may still use the machine now.
func (f *sftpFilter) allowed() error {
	return f.g.stillCheck(f.who, f.m)
}

// fromClient passes the client's requests to the server, refusing those the rules do not allow.
func (f *sftpFilter) fromClient(client io.Reader, server io.Writer) {
	for {
		p, err := readPacket(client)
		if err != nil {
			return
		}
		if !f.s.input(p) {
			return
		}
		if forward := f.request(p); !forward {
			continue
		}
		if _, err := server.Write(p); err != nil {
			return
		}
	}
}

// request looks at one request and reports whether it may go to the server; one that may not is
// answered here.
func (f *sftpFilter) request(p []byte) bool {
	typ := p[4]
	if typ == fxpInit || len(p) < 9 {
		return true
	}
	id := binary.BigEndian.Uint32(p[5:9])
	body := p[9:]
	op := sftpOp{kind: typ}
	var need string // what the operation does, for its record should access have ended: upload or download
	switch typ {
	case fxpOpen:
		path, rest, ok := sftpString(body)
		flags, _, ok2 := sftpUint32(rest)
		if !ok || !ok2 {
			return true
		}
		op.path, op.flags = path, flags
		switch {
		case flags&(fxfWrite|fxfAppend|fxfCreat|fxfTrunc) != 0:
			need = store.TransferUpload
		case flags&fxfRead != 0:
			need = store.TransferDownload
		}
	case fxpRemove, fxpMkdir, fxpRmdir:
		path, _, ok := sftpString(body)
		if !ok {
			return true
		}
		op.path, need = path, store.TransferUpload
	case fxpRename:
		from, rest, ok := sftpString(body)
		to, _, ok2 := sftpString(rest)
		if !ok || !ok2 {
			return true
		}
		op.path, op.to, need = from, to, store.TransferUpload
	case fxpSetstat, fxpFsetstat, fxpSymlink:
		need = store.TransferUpload
	case fxpExtended:
		name, rest, ok := sftpString(body)
		if !ok {
			return true
		}
		switch name {
		case "posix-rename@openssh.com":
			from, rest2, ok := sftpString(rest)
			to, _, ok2 := sftpString(rest2)
			if ok && ok2 {
				op.kind, op.path, op.to = fxpRename, from, to
			}
			need = store.TransferUpload
		case "hardlink@openssh.com", "copy-data", "lsetstat@openssh.com", "fsetstat@openssh.com", "home-directory":
			if name != "home-directory" {
				need = store.TransferUpload
			}
		}
	case fxpWrite:
		handle, rest, ok := sftpString(body)
		if !ok || len(rest) < 8 {
			return true
		}
		_, data, ok := sftpString(rest[8:])
		if ok {
			f.mu.Lock()
			if h := f.handles[handle]; h != nil {
				h.up += int64(len(data))
			}
			f.mu.Unlock()
		}
		return true
	case fxpRead:
		handle, _, ok := sftpString(body)
		if !ok {
			return true
		}
		op.handle = handle
	case fxpClose:
		handle, _, ok := sftpString(body)
		if !ok {
			return true
		}
		op.handle = handle
	default:
		return true
	}
	if need != "" {
		if err := f.allowed(); err != nil {
			return f.deny(id, op, need, err)
		}
	}
	if op.kind == fxpOpen || op.kind == fxpRemove || op.kind == fxpMkdir || op.kind == fxpRmdir || op.kind == fxpRename ||
		op.kind == fxpRead || op.kind == fxpClose {
		f.mu.Lock()
		f.pending[id] = op
		f.mu.Unlock()
	}
	return true
}

// operation names an SFTP operation for the record of file transfers.
func (op sftpOp) operation(action string) string {
	switch op.kind {
	case fxpRemove:
		return "remove"
	case fxpMkdir:
		return "mkdir"
	case fxpRmdir:
		return "rmdir"
	case fxpRename:
		return "rename"
	}
	return action
}

// deny answers a request the rules do not allow, and records it.
func (f *sftpFilter) deny(id uint32, op sftpOp, action string, why error) bool {
	msg := "beacon: " + why.Error()
	b := make([]byte, 0, 32+len(msg))
	b = binary.BigEndian.AppendUint32(b, 0) // the length, below
	b = append(b, fxpStatus)
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, fxPermissionDenied)
	b = binary.BigEndian.AppendUint32(b, uint32(len(msg)))
	b = append(b, msg...)
	b = binary.BigEndian.AppendUint32(b, 0) // no language tag
	binary.BigEndian.PutUint32(b, uint32(len(b)-4))
	f.wmu.Lock()
	_, _ = f.s.output(b, false)
	_, _ = f.client.Write(b)
	f.wmu.Unlock()
	if op.path != "" {
		f.g.writeTransfer(f.s.record(), store.TransferRecord{Operation: op.operation(action), Path: op.path, To: op.to, Protocol: "sftp",
			Result: store.TransferDenied, Error: short(why.Error(), 300)}, nil)
	}
	return false
}

// fromServer passes the server's answers to the client, following the files opened and moved.
func (f *sftpFilter) fromServer(server io.Reader) {
	for {
		p, err := readPacket(server)
		if err != nil {
			return
		}
		out, ok := f.s.output(p, false)
		if !ok {
			return
		}
		f.answer(p)
		f.wmu.Lock()
		_, err = f.client.Write(out)
		f.wmu.Unlock()
		if err != nil {
			return
		}
	}
}

// answer follows one of the server's answers.
func (f *sftpFilter) answer(p []byte) {
	if len(p) < 9 || p[4] == fxpVersion {
		return
	}
	typ, id, body := p[4], binary.BigEndian.Uint32(p[5:9]), p[9:]
	f.mu.Lock()
	op, ok := f.pending[id]
	delete(f.pending, id)
	if !ok {
		f.mu.Unlock()
		return
	}
	switch typ {
	case fxpHandle:
		if handle, _, ok := sftpString(body); ok && op.kind == fxpOpen {
			f.handles[handle] = &sftpFile{path: op.path, read: op.flags&fxfRead != 0, write: op.flags&(fxfWrite|fxfAppend|fxfCreat|fxfTrunc) != 0}
		}
		f.mu.Unlock()
	case fxpData:
		if _, data, ok := sftpUint32(body); ok && op.kind == fxpRead {
			if h := f.handles[op.handle]; h != nil {
				h.down += int64(len(data))
			}
		}
		f.mu.Unlock()
	case fxpStatus:
		code, rest, _ := sftpUint32(body)
		msg, _, _ := sftpString(rest)
		var file *sftpFile
		if op.kind == fxpClose {
			file = f.handles[op.handle]
			delete(f.handles, op.handle)
		}
		f.mu.Unlock()
		var failed error
		if code != fxOK {
			failed = errors.New("sftp: " + msg)
		}
		rec := f.s.record()
		switch op.kind {
		case fxpOpen: // an open that failed
			action := store.TransferDownload
			if op.flags&(fxfWrite|fxfAppend|fxfCreat|fxfTrunc) != 0 {
				action = store.TransferUpload
			}
			if failed != nil {
				f.g.writeTransfer(rec, store.TransferRecord{Operation: action, Path: op.path, Protocol: "sftp"}, failed)
			}
		case fxpRemove, fxpMkdir, fxpRmdir, fxpRename:
			f.g.writeTransfer(rec, store.TransferRecord{Operation: op.operation(""), Path: op.path, To: op.to, Protocol: "sftp"}, failed)
		case fxpClose:
			if file != nil {
				f.g.writeTransfer(rec, file.transfer(), failed)
			}
		}
	default:
		f.mu.Unlock()
	}
}

// transfer is the record of a file opened and moved.
func (h *sftpFile) transfer() store.TransferRecord {
	if h.write && (h.up > 0 || !h.read) {
		return store.TransferRecord{Operation: store.TransferUpload, Path: h.path, Size: h.up, Protocol: "sftp"}
	}
	return store.TransferRecord{Operation: store.TransferDownload, Path: h.path, Size: h.down, Protocol: "sftp"}
}

// finish records the files still open when the session ended, as far as they went.
func (f *sftpFilter) finish() {
	f.mu.Lock()
	files := make([]*sftpFile, 0, len(f.handles))
	for _, h := range f.handles {
		files = append(files, h)
	}
	f.handles = map[string]*sftpFile{}
	f.mu.Unlock()
	rec := f.s.record()
	for _, h := range files {
		f.g.writeTransfer(rec, h.transfer(), errors.New("the session ended before the file was closed"))
	}
}
