package sshgate

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

// channelSFTP is an SFTP session through the channel, with OpenSSH's sftp-server on the machine, and a
// directory for its files. It ends once closed, and its records are then written.
func channelSFTP(t *testing.T) (*env, *sftpClient, string, func()) {
	t.Helper()
	needShell(t)
	e := setup(t)
	visitSFTP(t, e)
	cl, err := e.client(t, "box", e.agentKey)
	if err != nil {
		t.Fatal(err)
	}
	ch, reqs, err := cl.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{"sftp"})); err != nil || !ok {
		t.Fatalf("sftp: %v %v", ok, err)
	}
	c := &sftpClient{ch: ch, r: bufio.NewReader(ch)}
	if err := c.send(fxpInit, uint32(3)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.reply(); err != nil {
		t.Fatal(err)
	}
	return e, c, filepath.ToSlash(t.TempDir()), func() {
		_ = ch.Close()
		_ = cl.Close()
		waitSessions(t, e.st, 1)
	}
}

// moves are the file transfers on record, oldest first, each in a line: what was done, to which file (dir
// left out), what was set, and how it went.
func moves(t *testing.T, st *store.Store, dir string, want int) []string {
	t.Helper()
	var got []store.TransferRecord
	for deadline := time.Now().Add(testWait); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if got, _, err = st.TransferRecords(store.RecordFilter{Limit: 100}); err != nil {
			t.Fatal(err)
		}
		if len(got) >= want || time.Now().After(deadline) {
			break
		}
	}
	slices.SortFunc(got, func(a, b store.TransferRecord) int { return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.Seq, b.Seq)) }) // as lists have them
	out := []string{}
	for _, r := range got {
		line := r.Operation + " " + r.Path
		if r.To != "" {
			line += " -> " + r.To
		}
		if r.Mode != "" {
			line += " mode " + r.Mode
		}
		if r.Owner != "" {
			line += " owner " + r.Owner
		}
		if r.NewSize != nil {
			line += fmt.Sprintf(" cut to %d", *r.NewSize)
		}
		if !r.Modified.IsZero() {
			line += " modified " + r.Modified.UTC().Format(time.DateTime)
		}
		if r.Operation == store.TransferUpload || r.Operation == store.TransferDownload {
			line += fmt.Sprintf(" %d bytes", r.Size)
		}
		if r.SHA256After != "" {
			line += " became " + r.SHA256After[:8]
		}
		out = append(out, strings.ReplaceAll(line+" "+r.Result, dir+"/", ""))
	}
	return out
}

func sameMoves(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("on record:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestSFTPRequestNumberInUse: a request whose number another still waits with is refused, so that it does
// not take that one's place in what Beacon follows: an upload whose open shared its number with a read
// left no record.
func TestSFTPRequestNumberInUse(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	file := dir + "/authorized_keys"
	both := append(packet(fxpOpen, 7, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)), packet(fxpRead, 7, "none", uint64(0), uint32(1))...)
	if _, err := c.ch.Write(both); err != nil {
		t.Fatal(err)
	}
	var h string
	for range 2 {
		typ, body, err := c.reply()
		if err != nil {
			t.Fatal(err)
		}
		if typ == fxpHandle {
			h, _, _ = sftpString(body)
		}
	}
	if err := c.status(fxpWrite, file, h, uint64(0), "ssh-ed25519 AAAA mallory\n"); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpClose, file, h); err != nil {
		t.Fatal(err)
	}
	end()
	sameMoves(t, moves(t, e.st, dir, 1), []string{"upload authorized_keys 25 bytes became " + hexSHA("ssh-ed25519 AAAA mallory\n")[:8] + " ok"})
}

// TestSFTPHandleNotGiven: what a client writes through a handle the machine has not given it yet, or has
// taken back, is not written: handles can be guessed, and such a write was in no record, while the upload's
// claimed an empty file.
func TestSFTPHandleNotGiven(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	first, guess := dir+"/first", "\x00\x00\x00\x00" // sftp-server's first handle
	batch := packet(fxpOpen, 101, first, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
	batch = append(batch, packet(fxpWrite, 102, guess, uint64(0), "hidden\n")...)
	batch = append(batch, packet(fxpClose, 103, guess)...)
	if _, err := c.ch.Write(batch); err != nil {
		t.Fatal(err)
	}
	h := ""
	for range 3 {
		typ, body, err := c.reply()
		if err != nil {
			t.Fatal(err)
		}
		if typ == fxpHandle {
			h, _, _ = sftpString(body)
		}
	}
	_ = c.status(fxpClose, first, h)
	end()
	content, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	got := moves(t, e.st, dir, 1)
	if want := "upload first " + fmt.Sprint(len(content)) + " bytes became " + sha256Hex(content)[:8] + " ok"; len(got) != 1 || got[0] != want {
		t.Errorf("the file holds %q, and on record is %q, want %q", content, got, want)
	}
}

// TestSFTPWritesAreOnRecord: every request that changes something on the machine is a file transfer: what
// it did to which file, and what it set. Those that only look are not.
func TestSFTPWritesAreOnRecord(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	conf, link, hard := dir+"/app.conf", dir+"/link", dir+"/hard"
	if err := os.WriteFile(conf, []byte("important\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	owner := fmt.Sprintf("%d:%d", uid, gid)
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	const size, ids, perms, times = 1, 2, 4, 8
	for _, x := range []struct {
		what string
		err  error
	}{
		{"setstat size", c.status(fxpSetstat, conf, conf, uint32(size), uint64(3))},
		{"setstat permissions", c.status(fxpSetstat, conf, conf, uint32(perms), uint32(0o100640))},
		{"setstat owner", c.status(fxpSetstat, conf, conf, uint32(ids), uid, gid)},
		{"setstat of everything", c.status(fxpSetstat, conf, conf, uint32(size|ids|perms|times), uint64(0), uid, gid, uint32(0o600), uint32(at.Unix()), uint32(at.Unix()))},
		{"setstat of nothing", c.status(fxpSetstat, conf, conf, uint32(0))},
		{"symlink", c.status(fxpSymlink, link, conf, link)},
		{"hardlink", c.status(fxpExtended, hard, "hardlink@openssh.com", conf, hard)},
		{"lsetstat", c.status(fxpExtended, link, "lsetstat@openssh.com", link, uint32(times), uint32(at.Unix()), uint32(at.Unix()))},
	} {
		if x.err != nil {
			t.Fatalf("%s: %v", x.what, x.err)
		}
	}
	h, err := c.handle(fxpOpen, conf, conf, uint32(fxfRead), uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpFsetstat, conf, h, uint32(perms), uint32(0o644)); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpClose, conf, h); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpSetstat, conf, dir+"/none", uint32(perms), uint32(0o777)); err == nil {
		t.Fatal("a file that is not there took permissions")
	}
	if _, err := c.stat(conf); err != nil {
		t.Fatal(err)
	}
	if _, err := c.readDir(dir, 10); err != nil {
		t.Fatal(err)
	}
	end()
	sameMoves(t, moves(t, e.st, dir, 10), []string{
		"attributes app.conf cut to 3 ok",
		"chmod app.conf mode 0640 ok",
		"attributes app.conf owner " + owner + " ok",
		"attributes app.conf mode 0600 owner " + owner + " cut to 0 modified 2020-01-02 03:04:05 ok",
		"symlink link -> app.conf ok",
		"hardlink hard -> app.conf ok",
		"attributes link modified 2020-01-02 03:04:05 ok",
		"chmod app.conf mode 0644 ok",
		"download app.conf 0 bytes ok",
		"chmod none mode 0777 failed",
	})
}

// TestSFTPCopyOnTheMachine: a copy the machine makes itself (copy-data) is on record as one, from which file
// to which, and claims no content: it was an upload of 0 bytes with the hash of nothing.
func TestSFTPCopyOnTheMachine(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	from, to := dir+"/a", dir+"/b"
	for file, content := range map[string]string{from: "twenty bytes of data", to: "what it was"} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := c.handle(fxpOpen, from, from, uint32(fxfRead), uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.handle(fxpOpen, to, to, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpExtended, "copy", "copy-data", a, uint64(0), uint64(0), b, uint64(0)); err != nil {
		t.Skipf("this sftp-server copies nothing: %v", err)
	}
	for _, h := range []string{a, b} {
		if err := c.status(fxpClose, "a handle", h); err != nil {
			t.Fatal(err)
		}
	}
	// a file written, and then copied into: what it holds is not known
	mixed := dir + "/mixed"
	if a, err = c.handle(fxpOpen, from, from, uint32(fxfRead), uint32(0)); err != nil {
		t.Fatal(err)
	}
	if b, err = c.handle(fxpOpen, mixed, mixed, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpWrite, mixed, b, uint64(0), "0123456789"); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpExtended, "copy", "copy-data", a, uint64(0), uint64(6), b, uint64(10)); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{a, b} {
		if err := c.status(fxpClose, "a handle", h); err != nil {
			t.Fatal(err)
		}
	}
	end()
	sameMoves(t, moves(t, e.st, dir, 3), []string{"copy a -> b ok", "copy a -> mixed ok", "upload mixed 10 bytes ok"})
	recs, _, _ := e.st.TransferRecords(store.RecordFilter{Kind: "copy"})
	if len(recs) == 0 {
		t.Fatal("no copy is on record")
	}
	if last := recs[len(recs)-1]; last.SHA256Before != hexSHA("what it was") || last.DiffOmitted != store.DiffUnknown {
		t.Errorf("the copy over a file: %+v", last)
	}
}

// TestSFTPOpenThatWrites: an open that makes or empties a file is an upload though nothing is written
// after it, and what was read from a file opened for both is a download beside it.
func TestSFTPOpenThatWrites(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	conf := dir + "/app.conf"
	if err := os.WriteFile(conf, []byte("important\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	both := uint32(fxfRead | fxfWrite)
	h, err := c.handle(fxpOpen, conf, conf, both, uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.send(fxpRead, h, uint64(0), uint32(100)); err != nil {
		t.Fatal(err)
	}
	if typ, _, err := c.reply(); err != nil || typ != fxpData {
		t.Fatal(typ, err)
	}
	if err := c.status(fxpWrite, conf, h, uint64(0), "I"); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpClose, conf, h); err != nil {
		t.Fatal(err)
	}
	if h, err = c.handle(fxpOpen, conf, conf, both|fxfTrunc, uint32(0)); err != nil {
		t.Fatal(err)
	}
	if err := c.status(fxpClose, conf, h); err != nil {
		t.Fatal(err)
	}
	if h, err = c.handle(fxpOpen, conf, conf, uint32(0), uint32(0)); err != nil { // no flags: sftp-server reads
		t.Fatal(err)
	}
	if err := c.status(fxpClose, conf, h); err != nil {
		t.Fatal(err)
	}
	end()
	sameMoves(t, moves(t, e.st, dir, 4), []string{
		"upload app.conf 1 bytes became " + hexSHA("Important\n")[:8] + " ok",
		"download app.conf 10 bytes ok",
		"upload app.conf 0 bytes became " + hexSHA("")[:8] + " ok",
		"download app.conf 0 bytes ok",
	})
}

// TestSFTPContentNotSeen: an upload claims what its file became only when Beacon saw all of it: not once
// another request of the session changed the file under it.
func TestSFTPContentNotSeen(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	open := func(file string) string {
		h, err := c.handle(fxpOpen, file, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	write := func(file, h, text string) {
		if err := c.status(fxpWrite, file, h, uint64(0), text); err != nil {
			t.Fatal(err)
		}
	}
	shut := func(file, h string) {
		if err := c.status(fxpClose, file, h); err != nil {
			t.Fatal(err)
		}
	}
	cut, twice, short := dir+"/cut", dir+"/twice", dir+"/short"
	h := open(cut)
	write(cut, h, "all of it\n")
	if err := c.status(fxpSetstat, cut, cut, uint32(1), uint64(0)); err != nil { // by its path
		t.Fatal(err)
	}
	shut(cut, h)
	h, h2 := open(twice), open(twice)
	write(twice, h, "one\n")
	write(twice, h2, "2\n")
	shut(twice, h)
	shut(twice, h2)
	h = open(short)
	write(short, h, "one\ntwo\n")
	if err := c.status(fxpFsetstat, short, h, uint32(1), uint64(4)); err != nil { // part of what is written
		t.Fatal(err)
	}
	shut(short, h)
	end()
	sameMoves(t, moves(t, e.st, dir, 5), []string{
		"attributes cut cut to 0 ok",
		"upload cut 10 bytes ok",
		"upload twice 4 bytes ok",
		"upload twice 2 bytes ok",
		"upload short 8 bytes became " + hexSHA("one\n")[:8] + " ok",
	})
}

// toldExtensions are the extensions the server's VERSION packet names.
func toldExtensions(p []byte) []string {
	var out []string
	for rest := p[9:]; len(rest) > 0; {
		var name string
		name, rest, _ = sftpString(rest)
		_, rest, _ = sftpString(rest)
		out = append(out, name)
	}
	return out
}

// TestSFTPUnknownRequests: the client is told of the extensions Beacon can follow alone, the version is
// the one it reads, and a request or an extension it does not know, or cannot read, is refused, with
// nothing passed on to the machine.
func TestSFTPUnknownRequests(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	m, err := e.g.admit(who, "box", "")
	if err != nil {
		t.Fatal(err)
	}
	s := e.g.newSession(who, m, "20261130-120000-abcdef-1")
	if err := s.start("sftp", "sftp"); err != nil {
		t.Fatal(err)
	}
	var client, server bytes.Buffer
	f := newSFTPFilter(e.g, who, m, s, &client, nil)
	pass := func(packets ...[]byte) { f.fromClient(bytes.NewReader(slices.Concat(packets...)), &server) }
	answer := func(packets ...[]byte) { f.fromServer(bytes.NewReader(slices.Concat(packets...))) }

	pass(packet(fxpInit, 0, uint32(6), "versions", "3,6"))
	if got := server.Bytes(); !bytes.Equal(got, packet(fxpInit, 0, uint32(3))) {
		t.Errorf("the machine was asked for %x", got)
	}
	answer(packet(fxpVersion, 0, uint32(3), "posix-rename@openssh.com", "1", "copy-file", "1", "version-select", "", "statvfs@openssh.com", "2"))
	if got := toldExtensions(client.Bytes()); !slices.Equal(got, []string{"posix-rename@openssh.com", "statvfs@openssh.com"}) || binary.BigEndian.Uint32(client.Bytes()) != uint32(client.Len()-4) {
		t.Errorf("the client was told of %q", got)
	}
	for i, p := range [][]byte{
		packet(fxpExtended, 1, "copy-file", "/etc/shadow", "/tmp/x", "\x01"),
		packet(fxpExtended, 1, "version-select", "6"),
		packet(21, 1, "/tmp/link", "/etc/shadow", "\x00"), // SSH_FXP_LINK, of later versions
		packet(fxpExtended, 1, "hardlink@openssh.com", "/etc/shadow"),
		packet(fxpSetstat, 1, "/etc/shadow", uint32(1)),
		packet(fxpSetstat, 1, "/etc/shadow", uint32(0x80000000), uint32(1), "acl", "x"),
		packet(fxpRename, 1, "/etc/shadow"),
		packet(fxpRemove, 1),
		packet(fxpOpen, 1, "/etc/shadow"),
		packet(fxpWrite, 1, "h"),
		packet(fxpFsetstat, 1, "h", uint32(4), uint32(0o777)),
		packet(fxpExtended, 1),
	} {
		client.Reset()
		server.Reset()
		pass(p)
		if server.Len() != 0 {
			t.Errorf("request %d went to the machine: %x", i, server.Bytes())
		}
		if b := client.Bytes(); len(b) < 13 || b[4] != fxpStatus || binary.BigEndian.Uint32(b[5:]) != 1 || binary.BigEndian.Uint32(b[9:]) == fxOK {
			t.Errorf("request %d was answered %x", i, b)
		}
	}
	server.Reset()
	client.Reset()
	pass([]byte{0, 0, 0, 2, fxpRemove, 0}, packet(fxpRemove, 2, "/tmp/after")) // no number to answer: the session ends
	if server.Len() != 0 {
		t.Errorf("a packet with no number, or what came after it, went to the machine: %x", server.Bytes())
	}
	f.finish()
	s.finish(nil, true)
	got := moves(t, e.st, "", 0)
	for _, line := range got {
		if !strings.HasSuffix(line, " denied") {
			t.Errorf("on record: %s", line)
		}
	}
}

// TestSFTPAnswersThatFail: a write the machine did not make is not counted, and its file claims nothing; a
// request whose number is in use is refused, and is on record so; and a change whose answer never came is on
// record, since the machine may have made it.
func TestSFTPAnswersThatFail(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	m, err := e.g.admit(who, "box", "")
	if err != nil {
		t.Fatal(err)
	}
	s := e.g.newSession(who, m, "20261130-120000-abcdef-1")
	if err := s.start("sftp", "sftp"); err != nil {
		t.Fatal(err)
	}
	f := newSFTPFilter(e.g, who, m, s, io.Discard, nil)
	pass := func(packets ...[]byte) { f.fromClient(bytes.NewReader(slices.Concat(packets...)), io.Discard) }
	answer := func(packets ...[]byte) { f.fromServer(bytes.NewReader(slices.Concat(packets...))) }
	ok := func(id uint32) []byte { return packet(fxpStatus, id, uint32(fxOK), "", "") }
	full := func(id uint32) []byte { return packet(fxpStatus, id, uint32(4), "No space left on device", "") }

	pass(packet(fxpOpen, 1, "/srv/big", uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)), packet(fxpOpen, 2, "/srv/open", uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)))
	answer(packet(fxpHandle, 1, "h1"), packet(fxpHandle, 2, "h2"))
	pass(packet(fxpWrite, 3, "h1", uint64(0), "first\n"), packet(fxpWrite, 4, "h1", uint64(6), "second\n"), packet(fxpClose, 5, "h1"), packet(fxpWrite, 6, "h2", uint64(0), "x"))
	answer(ok(3), full(4), ok(5), ok(6))
	pass(packet(fxpOpen, 20, "/srv/new", uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)), packet(fxpRemove, 20, "/srv/other")) // the number is in use
	answer(packet(fxpHandle, 20, "h3"))
	pass(packet(fxpClose, 20, "h3"))
	answer(ok(20))
	pass(packet(fxpRemove, 7, "/srv/old"), packet(fxpSetstat, 8, "/srv/conf", uint32(1), uint64(0)), packet(fxpOpen, 9, "/srv/late", uint32(fxfWrite|fxfTrunc), uint32(0)))
	f.finish()
	s.finish(nil, true)
	sameMoves(t, moves(t, e.st, "/srv", 7), []string{
		"upload big 6 bytes failed",
		"remove other denied",
		"upload new 0 bytes became " + hexSHA("")[:8] + " ok",
		"upload open 1 bytes failed",
		"remove old failed",
		"attributes conf cut to 0 failed",
		"upload late 0 bytes failed",
	})
}

// TestSFTPUploadHasItsAttributes: the permissions, the owner and the time a client gives a file it uploads,
// through its handle or by its path once it is closed, are in the upload's record, not in lines of their own.
// So are those of a file it renamed meanwhile. A size set by path, a file not uploaded, and one the client
// uploaded another after, keep theirs.
func TestSFTPUploadHasItsAttributes(t *testing.T) {
	t.Parallel()
	e, c, dir, end := channelSFTP(t)
	const size, ids, perms, times = uint32(1), uint32(2), uint32(4), uint32(8)
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	at := uint32(time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC).Unix())
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(name string, flags int) string {
		t.Helper()
		h, err := c.handle(fxpOpen, name, dir+"/"+name, uint32(flags), uint32(0))
		do(err)
		return h
	}
	const anew = fxfWrite | fxfCreat | fxfTrunc
	put := func(name string) {
		t.Helper()
		h := open(name, anew)
		do(c.status(fxpWrite, name, h, uint64(0), "text\n"))
		do(c.status(fxpClose, name, h))
	}
	set := func(name string, attrs ...any) {
		t.Helper()
		do(c.status(fxpSetstat, name, append([]any{dir + "/" + name}, attrs...)...))
	}

	h := open("handle", anew) // sftp and scp -p
	do(c.status(fxpWrite, "handle", h, uint64(0), "text\n"))
	do(c.status(fxpFsetstat, "handle", h, perms, uint32(0o600)))
	do(c.status(fxpFsetstat, "handle", h, ids|times, uid, gid, at, at))
	do(c.status(fxpClose, "handle", h))
	put("winscp")
	set("winscp", perms|times, uint32(0o640), at, at)
	put("filezilla")
	_, err := c.stat(dir + "/filezilla") // one that looks first, as others do
	do(err)
	set("filezilla", perms, uint32(0o640))
	set("filezilla", times, at, at)
	h = open("at once", anew) // the client waits for no answer
	if _, err := c.ch.Write(append(packet(fxpClose, 901, h), packet(fxpSetstat, 902, dir+"/at once", perms, uint32(0o604))...)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := c.reply(); err != nil {
			t.Fatal(err)
		}
	}
	put("cut")
	set("cut", size|perms, uint64(1), uint32(0o600))
	put("other")
	set("cut", perms, uint32(0o644))
	put("big.filepart") // WinSCP, for one it could resume
	do(c.status(fxpRemove, "other", dir+"/other"))
	do(c.status(fxpRename, "other", dir+"/big.filepart", dir+"/other"))
	set("other", perms|times, uint32(0o644), at, at)
	h = open("cut", fxfRead|fxfWrite) // it writes nothing
	do(c.status(fxpFsetstat, "cut", h, perms, uint32(0o600)))
	do(c.status(fxpClose, "cut", h))
	set("cut", perms, uint32(0o644))
	put("refused")
	if err := c.status(fxpSetstat, "refused", dir+"/refused", ids, uint32(0), uint32(0)); err == nil && uid != 0 {
		t.Fatal("the machine gave a file away")
	}
	put("last") // the connection ends with it
	end()
	text, owner := " 5 bytes became "+hexSHA("text\n")[:8]+" ok", fmt.Sprintf(" owner %d:%d", uid, gid)
	want := []string{
		"upload handle mode 0600" + owner + " modified 2020-01-02 03:04:05" + text,
		"upload winscp mode 0640 modified 2020-01-02 03:04:05" + text,
		"upload filezilla mode 0640 modified 2020-01-02 03:04:05" + text,
		"upload at once mode 0604 0 bytes became " + hexSHA("")[:8] + " ok",
		"upload cut" + text, "attributes cut mode 0600 cut to 1 ok",
		"upload other" + text, "chmod cut mode 0644 ok",
		"upload big.filepart mode 0644 modified 2020-01-02 03:04:05" + text, "remove other ok", "rename big.filepart -> other ok",
		"chmod cut mode 0600 ok", "download cut 0 bytes ok", "chmod cut mode 0644 ok",
		"upload refused" + text, "attributes refused owner 0:0 failed",
		"upload last" + text,
	}
	sameMoves(t, moves(t, e.st, dir, len(want)), want)
}

// TestSFTPUploadWaitsForItsAttributes: an upload's record waits a short time for what the client sets after
// it, no longer, and is on record as of when it ended; one whose attributes were never answered for is on
// record without them, and so are they.
func TestSFTPUploadWaitsForItsAttributes(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who := Actor{Name: "claude-code", Via: "ssh", Key: "token:claude-code"}
	m, err := e.g.admit(who, "box", "")
	if err != nil {
		t.Fatal(err)
	}
	s := e.g.newSession(who, m, "20261130-120000-abcdef-1")
	if err := s.start("sftp", "sftp"); err != nil {
		t.Fatal(err)
	}
	f := newSFTPFilter(e.g, who, m, s, io.Discard, nil)
	f.wait = 300 * time.Millisecond
	pass := func(packets ...[]byte) { f.fromClient(bytes.NewReader(slices.Concat(packets...)), io.Discard) }
	answer := func(packets ...[]byte) { f.fromServer(bytes.NewReader(slices.Concat(packets...))) }
	ok := func(id uint32) []byte { return packet(fxpStatus, id, uint32(fxOK), "", "") }
	put := func(id uint32, file, h string) {
		pass(packet(fxpOpen, id, file, uint32(fxfWrite|fxfCreat|fxfTrunc), uint32(0)))
		answer(packet(fxpHandle, id, h))
		pass(packet(fxpClose, id, h))
		answer(ok(id))
	}
	mode := func(id uint32, file string) []byte { return packet(fxpSetstat, id, file, uint32(4), uint32(0o600)) }
	empty := " 0 bytes became " + hexSHA("")[:8] + " ok"

	put(1, "/srv/alone", "h1")
	ended := time.Now()
	if got := moves(t, e.st, "/srv", 0); len(got) != 0 && time.Since(ended) < f.wait { // later it may be
		t.Errorf("on record before anything could be set: %q", got)
	}
	sameMoves(t, moves(t, e.st, "/srv", 1), []string{"upload alone" + empty}) // nothing else asks for it
	recs, _, _ := e.st.TransferRecords(store.RecordFilter{})
	if len(recs) != 1 || recs[0].Time.After(ended) {
		t.Errorf("the upload ended before %v, and is on record at %+v", ended, recs)
	}
	pass(mode(2, "/srv/alone")) // too late to be part of it
	answer(ok(2))
	put(3, "/srv/slow", "h2")
	pass(mode(4, "/srv/slow"))
	time.Sleep(2 * f.wait) // the record waits for the answer
	answer(ok(4))
	want := []string{"upload alone" + empty, "chmod alone mode 0600 ok", "upload slow mode 0600" + empty}
	sameMoves(t, moves(t, e.st, "/srv", 3), want)
	put(5, "/srv/broken", "h3")
	pass(mode(6, "/srv/broken"))
	f.finish()
	s.finish(nil, true)
	sameMoves(t, moves(t, e.st, "/srv", 5), append(want, "upload broken"+empty, "chmod broken mode 0600 failed"))
}

// TestSFTPAttributesEnd: attributes that claim more extensions than there are bytes are read to their end
// and no further: eight bytes kept the parser busy for seconds.
func TestSFTPAttributesEnd(t *testing.T) { // not beside others: it compares how long work takes
	b := binary.BigEndian.AppendUint32(nil, 0x80000000)
	b = binary.BigEndian.AppendUint32(b, 0xffffffff)
	took := time.Hour
	for range 5 { // the least of a few: others may hold the machine
		start := time.Now()
		attrs(b)
		attrs(append(b, 0, 0, 0, 1, 'a'))
		if took = min(took, time.Since(start)); took < 100*time.Millisecond {
			return
		}
	}
	t.Errorf("8 bytes of attributes took %v", took)
}

// TestOpenSSHClientsAreOnRecord runs OpenSSH's own sftp and scp through the channel: every command works
// as it does without Beacon, and all that changes the machine is on record as what it is.
func TestOpenSSHClientsAreOnRecord(t *testing.T) {
	t.Parallel()
	needShell(t)
	for _, name := range []string{"sftp", "scp"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip("no " + name + " here")
		}
	}
	e := setup(t)
	visitSFTP(t, e)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	e.giveKey(t, "claude-code", k)
	here := t.TempDir()
	dir, err := filepath.EvalSymlinks(t.TempDir()) // as the machine resolves it
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	host, port, _ := net.SplitHostPort(e.addr)
	write(filepath.Join(here, "id"), string(pem.EncodeToMemory(block)), 0o600)
	write(filepath.Join(here, "known"), "["+host+"]:"+port+" "+e.g.HostKey()+"\n", 0o600)
	write(filepath.Join(here, "new.conf"), "new\n", 0o640)
	write(filepath.Join(here, "kept.sh"), "#!/bin/sh\n", 0o755)
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(here, "kept.sh"), at, at); err != nil {
		t.Fatal(err)
	}
	opts := []string{"-F", "/dev/null", "-P", port, "-i", filepath.Join(here, "id"), "-o", "IdentitiesOnly=yes", "-o", "UserKnownHostsFile=" + filepath.Join(here, "known"), "-o", "BatchMode=yes"}
	run := func(stdin, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, append(slices.Clone(opts), args...)...)
		cmd.Dir, cmd.Stdin = here, strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return string(out)
	}
	commands := []string{"cd " + dir, "put new.conf", "chmod 600 new.conf", "put -p kept.sh", "mkdir sub", "chmod 700 sub", "rename new.conf sub/app.conf", "ln -s sub/app.conf soft", "ln sub/app.conf hard",
		"get sub/app.conf back.conf", "ls -l", "df", "chown " + fmt.Sprint(os.Getuid()) + " hard"}
	run(strings.Join(append(commands, "cp sub/app.conf copied", "rm soft", "rm hard", "rm sub/app.conf", "rmdir sub"), "\n")+"\n", "sftp", "-b", "-", "box@"+host)
	want := []string{
		"upload new.conf mode 0600 4 bytes became " + hexSHA("new\n")[:8] + " ok",
		"upload kept.sh mode 0755 modified 2020-01-02 03:04:05 10 bytes became " + hexSHA("#!/bin/sh\n")[:8] + " ok",
		"mkdir sub ok", "chmod sub mode 0700 ok", "rename new.conf -> sub/app.conf ok", "symlink soft -> sub/app.conf ok", "hardlink hard -> sub/app.conf ok",
		"download sub/app.conf 4 bytes ok",
		"attributes hard owner " + fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()) + " ok",
		"copy sub/app.conf -> copied ok", "remove soft ok", "remove hard ok", "remove sub/app.conf ok", "rmdir sub ok",
	}
	sameMoves(t, moves(t, e.st, dir, len(want)), want)
	// scp writes over a longer file without emptying it, and cuts it at the end: one upload, with what it became
	write(filepath.Join(dir, "motd"), "a longer text than the new one\n", 0o644)
	run("", "scp", "new.conf", "box@"+host+":"+dir+"/motd")
	run("", "scp", "-p", "kept.sh", "box@"+host+":"+dir+"/again.sh")
	run("", "scp", "box@"+host+":"+dir+"/motd", "motd")
	for _, name := range []string{filepath.Join(dir, "motd"), filepath.Join(here, "motd"), filepath.Join(dir, "copied")} {
		if b, err := os.ReadFile(name); err != nil || string(b) != "new\n" {
			t.Errorf("%s holds %q %v", name, b, err)
		}
	}
	want = append(want,
		"upload motd 4 bytes became "+hexSHA("new\n")[:8]+" ok",
		"upload again.sh mode 0755 modified 2020-01-02 03:04:05 10 bytes became "+hexSHA("#!/bin/sh\n")[:8]+" ok",
		"download motd 4 bytes ok")
	sameMoves(t, moves(t, e.st, dir, len(want)), want)
}
