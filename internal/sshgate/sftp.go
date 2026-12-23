package sshgate

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// SFTP through the channel: each operation is checked against the access rules as it is asked for
// (reading a file takes download; writing, removing, renaming and making directories take upload;
// listing takes either), and each file moved is a file transfer on record, with its size and result, as is
// all else that changes the machine (sftprequests.go). A refused operation gets SFTP's permission-denied
// answer with the reason, and is on record too. The session itself keeps only its metadata, as before: the
// bytes of the files are not recorded. A file uploaded keeps the SHA-256 of what it was and became, and a
// diff when it is text (filechange.go): before the client's open goes on, Beacon reads the file, when it is
// at most 256 KiB, over a second SFTP channel of the same connection, and what the client writes is followed
// as it passes.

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

	sftpVersion3 = 3 // the version Beacon reads, and the one OpenSSH speaks

	fxfRead   = 0x01
	fxfWrite  = 0x02
	fxfAppend = 0x04
	fxfCreat  = 0x08
	fxfTrunc  = 0x10

	fxOK               = 0
	fxPermissionDenied = 3
	fxFailure          = 4
	fxBadMessage       = 5
	fxOpUnsupported    = 8

	maxSFTPPacket = 4 << 20
)

// sideTimeout bounds reading a file before an upload: the client's requests wait meanwhile.
const sideTimeout = 5 * time.Second

// sftpFilter sits between the client and the machine's SFTP server.
type sftpFilter struct {
	g   *Gate
	who Actor
	m   store.Machine
	s   *session

	wmu     sync.Mutex // writes to the client: the server's packets and the refusals
	client  io.Writer
	mu      sync.Mutex
	pending map[uint32]sftpOp    // the requests that wait for the server's answer, by their number
	handles map[string]*sftpFile // what is open, by the handle the server gave and the client has not closed
	held    []*sftpUpload        // the uploads that ended, whose records wait for what the client sets next
	wait    time.Duration        // for so long: sftpUploadWait, which tests shorten

	// target is the connection to the machine, where side reads files before they are uploaded over;
	// sideMu guards them.
	target     *ssh.Client
	sideMu     sync.Mutex
	side       *sftpClient
	sideBroken bool
}

func newSFTPFilter(g *Gate, who Actor, m store.Machine, s *session, client io.Writer, target *ssh.Client) *sftpFilter {
	return &sftpFilter{g: g, who: who, m: m, s: s, client: client, pending: map[uint32]sftpOp{}, handles: map[string]*sftpFile{},
		wait: sftpUploadWait, target: target}
}

// before reads what file is before the client's open replaces it, over a second SFTP channel to the
// machine; what cannot be read in time stays unknown, and the channel is not used again.
func (f *sftpFilter) before(file string) fileChange {
	f.sideMu.Lock()
	defer f.sideMu.Unlock()
	unknown := fileChange{path: file}
	if f.target == nil || f.sideBroken {
		return unknown
	}
	if f.side == nil {
		ch, reqs, err := f.target.OpenChannel("session", nil)
		if err != nil {
			f.sideBroken = true
			return unknown
		}
		go ssh.DiscardRequests(reqs)
		c := &sftpClient{ch: ch, r: bufio.NewReaderSize(ch, 64<<10)}
		started := make(chan bool, 1)
		go func() {
			ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{"sftp"}))
			if err == nil && ok {
				_, err = c.send(fxpInit, uint32(3))
				if err == nil {
					_, _, err = c.reply()
				}
			}
			started <- err == nil && ok
		}()
		select {
		case ok := <-started:
			if !ok {
				_ = ch.Close()
				f.sideBroken = true
				return unknown
			}
		case <-time.After(sideTimeout):
			_ = ch.Close()
			f.sideBroken = true
			return unknown
		}
		f.side = c
	}
	done := make(chan fileChange, 1)
	c := f.side
	go func() { done <- readBefore(c, file) }()
	select {
	case fc := <-done:
		return fc
	case <-time.After(sideTimeout):
		_ = c.ch.Close()
		f.side, f.sideBroken = nil, true
		return unknown
	}
}

// closeSide closes the second channel, if one was opened.
func (f *sftpFilter) closeSide() {
	f.sideMu.Lock()
	defer f.sideMu.Unlock()
	if f.side != nil {
		_ = f.side.ch.Close()
		f.side = nil
	}
	f.sideBroken = true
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

// fromClient passes the client's requests to the server, refusing those the rules do not allow and those
// Beacon cannot follow.
func (f *sftpFilter) fromClient(client io.Reader, server io.Writer) {
	for {
		p, err := readPacket(client)
		if err != nil || len(p) < 9 { // too short to have a number, by which it could be answered
			return
		}
		if !f.s.input(p) {
			return
		}
		if p[4] == fxpInit {
			p = packetInit(p)
		} else if !f.request(p) {
			continue
		}
		if _, err := server.Write(p); err != nil {
			return
		}
	}
}

// packetInit is the client's first packet as it goes to the server: it asks for the version Beacon reads,
// whichever later one the client speaks too.
func packetInit(p []byte) []byte {
	out := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 5, fxpInit}, min(binary.BigEndian.Uint32(p[5:]), sftpVersion3))
	return out
}

// packetVersion is the server's first packet as it goes to the client: without the extensions Beacon does
// not know, so that the client does without them. It reports false for a version Beacon cannot read.
func packetVersion(p []byte) ([]byte, bool) {
	r := &sftpBody{b: p[5:]}
	if v := r.uint32(); r.bad || v > sftpVersion3 {
		return nil, false
	}
	out := append([]byte{}, p[:9]...)
	for len(r.b) > 0 {
		pair := r.b
		name, _ := r.string(), r.string()
		if r.bad {
			break
		}
		if _, known := sftpExtensions[name]; known {
			out = append(out, pair[:len(pair)-len(r.b)]...)
		}
	}
	binary.BigEndian.PutUint32(out, uint32(len(out)-4))
	return out, true
}

// request looks at one request and reports whether it may go to the server; one that may not is
// answered here.
func (f *sftpFilter) request(p []byte) bool {
	id := binary.BigEndian.Uint32(p[5:9])
	f.mu.Lock()
	op, err := f.read(p[4], p[9:])
	switch _, waits := f.pending[id]; {
	case waits: // it would take that one's place, whose answer would then say nothing
		err = errSFTPNumber
	case err == nil && len(f.pending) >= maxSFTPPending:
		err = errSFTPPending
	}
	f.mu.Unlock()
	if err == nil && op.rec != nil {
		err = f.allowed()
	}
	if err != nil {
		f.deny(id, op.rec, err)
		return false
	}
	if op.kind == fxpOpen && op.flags&sftpWrites != 0 {
		fc := f.before(op.rec.Path)
		op.change = &fc
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if op.ofUpload() {
		op.file.asked++
	}
	switch op.kind {
	case fxpOpen: // the client is done with those before
		f.release((*sftpUpload).idle)
	case fxpWrite:
		if op.file.track != nil {
			op.file.track.write(op.offset, op.data)
		}
		op.data = nil
	case fxpClose: // the server may give the handle to the next file from here on
		delete(f.handles, op.handle)
	case fxpSetstat, fxpFsetstat:
		switch {
		case op.set.size == nil:
		case op.file != nil && op.file.write:
			if op.file.track != nil {
				op.file.track.cut(*op.set.size)
			}
		default: // which file it is by that path, or that handle, only the machine knows
			for _, h := range f.handles {
				h.lost = true
			}
		}
	case opCopy:
		op.file.lost = true
	}
	f.pending[id] = op
	return true
}

// deny answers a request that does not go to the server, and records what it asked for when that would be on
// record.
func (f *sftpFilter) deny(id uint32, rec *store.TransferRecord, why error) {
	code := uint32(fxPermissionDenied)
	var refused sftpRefusal
	if errors.As(why, &refused) {
		code = refused.code
	}
	msg := "beacon: " + why.Error()
	b := make([]byte, 0, 32+len(msg))
	b = binary.BigEndian.AppendUint32(b, 0) // the length, below
	b = append(b, fxpStatus)
	b = binary.BigEndian.AppendUint32(b, id)
	b = binary.BigEndian.AppendUint32(b, code)
	b = binary.BigEndian.AppendUint32(b, uint32(len(msg)))
	b = append(b, msg...)
	b = binary.BigEndian.AppendUint32(b, 0) // no language tag
	binary.BigEndian.PutUint32(b, uint32(len(b)-4))
	f.wmu.Lock()
	_, _ = f.s.output(b, false)
	_, _ = f.client.Write(b)
	f.wmu.Unlock()
	if rec != nil {
		t := *rec
		t.Result, t.Error = store.TransferDenied, short(why.Error(), 300)
		f.g.writeTransfer(f.s.record(), t, nil)
	}
}

// fromServer passes the server's answers to the client, following the files opened and moved.
func (f *sftpFilter) fromServer(server io.Reader) {
	for {
		p, err := readPacket(server)
		if err != nil {
			return
		}
		if p[4] == fxpVersion {
			var ok bool
			if p, ok = packetVersion(p); !ok {
				f.g.d.Log.Warn("an SFTP server answered with a version Beacon does not read", "machine", f.m.Name)
				return
			}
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

// answer follows one of the server's answers, and records what it says was done.
func (f *sftpFilter) answer(p []byte) {
	if len(p) < 9 || p[4] == fxpVersion {
		return
	}
	id := binary.BigEndian.Uint32(p[5:9])
	f.mu.Lock()
	defer f.mu.Unlock()
	if op, ok := f.pending[id]; ok {
		delete(f.pending, id)
		f.record(f.settle(op, p[4], p[9:]), true)
	}
}

// record writes what was done as file transfers, with what a file written became; f.mu is held, here and
// below. An upload waits, when it may, with what was done after it, for what the client sets on the file next
// (sftpUpload).
func (f *sftpFilter) record(done []sftpDone, may bool) {
	for i := range done {
		d := &done[i]
		d.rec.Time = f.g.now().UTC()
		if d.change != nil {
			d.change.apply(&d.rec, f.s.addDiff)
			d.change = nil
		}
	}
	for i, d := range done {
		if may && d.upload != nil {
			u := &sftpUpload{file: d.upload, done: done[i:]}
			u.timer = time.AfterFunc(f.wait, func() { f.waited(u) })
			f.held = append(f.held, u)
			return
		}
		f.write(d)
	}
}

func (f *sftpFilter) write(d sftpDone) {
	if d.upload != nil {
		d.upload.over = true
		d.upload.set.onto(&d.rec)
	}
	f.g.writeTransfer(f.s.record(), d.rec, d.failed)
}

// release writes the records of those of the uploads held that which says.
func (f *sftpFilter) release(which func(*sftpUpload) bool) {
	f.held = slices.DeleteFunc(f.held, func(u *sftpUpload) bool {
		if !which(u) {
			return false
		}
		u.timer.Stop()
		for _, d := range u.done {
			f.write(d)
		}
		return true
	})
}

// waited ends an upload's wait, or has the answer that is still to come end it.
func (f *sftpFilter) waited(u *sftpUpload) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u.due = true
	f.release(func(x *sftpUpload) bool { return x == u && u.idle() })
}

// finish records what was under way when the session ended: the uploads that wait for their attributes, the
// files still open, as far as they went, and the changes the server was asked for and did not answer, since it may have made them.
func (f *sftpFilter) finish() {
	f.closeSide()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.release(func(*sftpUpload) bool { return true })
	var done []sftpDone
	for _, h := range slices.Sorted(maps.Keys(f.handles)) {
		done = append(done, f.handles[h].done(errNotClosed)...)
	}
	for _, id := range slices.Sorted(maps.Keys(f.pending)) {
		switch op := f.pending[id]; {
		case op.kind == fxpClose:
			done = append(done, op.file.done(errNotClosed)...)
		case op.rec != nil:
			done = append(done, sftpDone{rec: *op.rec, failed: errNotAnswered})
		}
	}
	f.handles, f.pending = map[string]*sftpFile{}, map[uint32]sftpOp{}
	f.record(done, false)
}
