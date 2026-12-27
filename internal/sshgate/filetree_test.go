package sshgate

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
)

// TestFileManagerTree checks the file manager's work on a directory with all it holds: counting it,
// downloading it as a gzipped tar, changing permissions, moving a file to another directory and removing
// the directory, each file or directory a file transfer of the visit's session.
func TestFileManagerTree(t *testing.T) {
	t.Parallel()
	e := setup(t)
	visitSFTP(t, e)
	ctx := t.Context()
	who := Actor{Name: "claude-code", Via: "console", Key: "token:claude-code"}
	const visit = "visit-tree"
	t.Cleanup(func() { e.g.EndFileVisit(who, "box", visit) })
	home, _ := filepath.EvalSymlinks(e.tg.home)
	dir := filepath.Join(home, "logs")
	for name, body := range map[string]string{"a.txt": "first", "sub/b.txt": "second"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a.txt", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	if n, more, err := e.g.CountFiles(ctx, who, "box", "", visit, dir); err != nil || n != 4 || more {
		t.Fatalf("the count: %d %v %v", n, more, err)
	}
	fs, err := e.g.openFiles(ctx, who, "box", "", visit, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := fs.c.walk(dir, 3); !errors.Is(err, errTooMany) || len(got) != 3 {
		t.Errorf("a tree past its limit: %d %v", len(got), err)
	}
	fs.done()

	var archive bytes.Buffer
	name := ""
	if err := e.g.DownloadArchive(ctx, who, "box", "", visit, dir, func(n string) { name = n }, &archive); err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(&archive)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	got := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(tr)
		got[h.Name] = string(body) + h.Linkname
		if h.Name == "logs/" && h.Mode != 0o755 {
			t.Errorf("the directory archived has its own permissions: %o", h.Mode)
		}
	}
	want := map[string]string{"logs/": "", "logs/a.txt": "first", "logs/sub/": "", "logs/sub/b.txt": "second", "logs/link": "a.txt"}
	if name != "logs.tar.gz" || len(got) != len(want) {
		t.Fatalf("the archive %s: %v", name, got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s in the archive: %q, want %q", k, got[k], v)
		}
	}

	if err := e.g.DownloadArchive(ctx, who, "box", "", visit, filepath.Join(dir, "a.txt"), func(string) {}, io.Discard); ErrorCode(err) != "bad_input" {
		t.Errorf("a file archived as a directory: %v", err)
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "chmod", Path: filepath.Join(dir, "a.txt"), Mode: "0600", Visit: visit}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "a.txt")); fi.Mode().Perm() != 0o600 {
		t.Errorf("chmod: %v", fi.Mode())
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "chmod", Path: filepath.Join(dir, "a.txt"), Mode: "rwx", Visit: visit}); ErrorCode(err) != "bad_input" {
		t.Errorf("a mode that is none: %v", err)
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "rename", Path: filepath.Join(dir, "sub", "b.txt"), To: filepath.Join(home, "b.txt"), Visit: visit}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "b.txt")); string(b) != "second" {
		t.Error("the file was not moved to another directory")
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "remove", Path: dir, Visit: visit}); err == nil {
		t.Error("a directory that is not empty went without recursive")
	}
	if err := e.g.ChangeFiles(ctx, who, "box", FileOp{Op: "remove", Path: dir, Recursive: true, Visit: visit}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the directory is still there: %v", err)
	}

	moves, _, _ := e.st.TransferRecords(store.RecordFilter{Limit: 100})
	var ops []string
	sessions := map[string]bool{}
	for _, x := range slices.Backward(moves) {
		ops = append(ops, x.Operation+" "+x.Path[len(home):]+" "+x.Mode+" "+x.Result)
		sessions[x.Session] = true
	}
	wantOps := []string{
		"download /logs/a.txt  ok", "download /logs/sub/b.txt  ok",
		"chmod /logs/a.txt 0600 ok", "rename /logs/sub/b.txt  ok", "remove /logs  failed",
	}
	if len(ops) > 1 {
		slices.Sort(ops[:2]) // the files of an archive, in the order the machine lists them
	}
	if len(sessions) != 1 || len(ops) < len(wantOps)+4 || !slices.Equal(ops[:len(wantOps)], wantOps) {
		t.Fatalf("the transfers: %q in %d sessions", ops, len(sessions))
	}
	removed := ops[len(wantOps):]
	slices.Sort(removed)
	if !slices.Equal(removed, []string{"remove /logs/a.txt  ok", "remove /logs/link  ok", "rmdir /logs  ok", "rmdir /logs/sub  ok"}) {
		t.Errorf("what the recursive remove left on record: %q", removed)
	}
}

// TestReadDirKeepsToTheDirectory: a name a machine lists with a slash in it (../../etc, a/b) or a NUL is
// left out, as SFTP lists one component per name: a walk, a removal and an archive stay in the directory.
// A name listed again is left out too: an archive never has a link and a directory of one name, which
// an extractor would follow out of the directory.
func TestReadDirKeepsToTheDirectory(t *testing.T) {
	t.Parallel()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		r := bufio.NewReader(server)
		listed := false
		for {
			p, err := readPacket(r)
			if err != nil || len(p) < 9 {
				return
			}
			id := p[5:9]
			answer := func(typ byte, body []byte) {
				b := binary.BigEndian.AppendUint32(nil, uint32(1+4+len(body)))
				_, _ = server.Write(append(append(append(b, typ), id...), body...))
			}
			str := func(b []byte, s string) []byte { return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...) }
			switch p[4] {
			case fxpOpendir:
				answer(102, str(nil, "h"))
			case fxpReaddir:
				if listed {
					answer(fxpStatus, binary.BigEndian.AppendUint32(nil, 1)) // EOF
					continue
				}
				listed = true
				names := []string{"ok.txt", "../../etc", "a/b", "nul\x00x", ".", "..", "ok.txt"}
				body := binary.BigEndian.AppendUint32(nil, uint32(len(names)))
				for _, n := range names {
					body = str(str(body, n), n)
					body = binary.BigEndian.AppendUint32(body, 0) // no attributes
				}
				answer(fxpName, body)
			default:
				answer(fxpStatus, binary.BigEndian.AppendUint32(nil, 0))
			}
		}
	}()
	c := &sftpClient{ch: pipeChannel{client}, r: bufio.NewReader(client)}
	got, err := c.readDir("/srv", 100)
	if err != nil || len(got) != 1 || got[0].name != "ok.txt" {
		t.Fatalf("the listing: %+v %v", got, err)
	}
}

// pipeChannel is an ssh.Channel over a connection, for an SFTP client in a test.
type pipeChannel struct{ net.Conn }

func (pipeChannel) CloseWrite() error                              { return nil }
func (pipeChannel) SendRequest(string, bool, []byte) (bool, error) { return false, nil }
func (pipeChannel) Stderr() io.ReadWriter                          { return nil }
