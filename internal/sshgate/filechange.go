package sshgate

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"path"
	"regexp"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/textdiff"
)

// What a file written to a machine was and became. When a file is written through the tools (write_file,
// edit_file, the console's file manager) or uploaded over SFTP (sftp, and scp, which speaks SFTP), its
// file transfer keeps the SHA-256 of its content before and after, when Beacon can know them, and, for a
// text file of at most 256 KiB, a unified diff sealed beside the session's recording. The tools read the
// file before they write it; an SFTP upload has the file read first over a second SFTP channel of the
// same connection, when it is at most 256 KiB, and what the client writes hashed as it passes. A file
// whose name says it holds secrets (SecretFile) keeps its hashes only: "contents not kept".

// maxDiffFile is the largest file, before or after, that a diff is kept for.
const maxDiffFile = 256 << 10

// secretFile matches the names of files that hold secrets: their contents are never kept in a diff.
// Keep the list small, and in step with docs/guide/sessions.md.
var secretFile = regexp.MustCompile(`^(\.env(\..*)?|id_(rsa|dsa|ecdsa|ed25519)(_sk)?|.*\.(key|pem|p12|pfx|jks|keystore)|\.netrc|\.pgpass|\.htpasswd|shadow|gshadow|credentials)$`)

// SecretFile reports whether the file's name says it holds secrets: .env and .env.*, the SSH private
// keys id_rsa, id_dsa, id_ecdsa and id_ed25519 (and their _sk forms), *.key, *.pem, *.p12, *.pfx, *.jks,
// *.keystore, .netrc, .pgpass, .htpasswd, shadow, gshadow and credentials.
func SecretFile(p string) bool { return secretFile.MatchString(path.Base(p)) }

// fileChange is what Beacon knows of one file written: whether it knows what was there (beforeKnown)
// and whether there was a file (existed), with its content when read (before) or its hash, and whether
// it was too large to read or not text; and what was written, with its hash.
type fileChange struct {
	path         string
	beforeKnown  bool
	existed      bool
	before       []byte
	beforeRead   bool // before holds the whole content
	beforeHash   string
	beforeLarge  bool
	beforeBinary bool // not text, though small enough
	afterKnown   bool
	after        []byte
	afterRead    bool // after holds the whole content
	afterHash    string
	afterLarge   bool
	afterUnknown bool // what was written cannot be told (written out of order, say)
	masked       bool // written with secrets of the vault, which before and after have their labels for
	hidden       bool // and what was there before could not be told from a secret
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var hexSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// apply fills t with what fc knows, sealing the diff with seal (which returns its name, "" when it could
// not be kept).
func (fc fileChange) apply(t *store.TransferRecord, seal func([]byte) string) {
	if fc.beforeKnown {
		t.NewFile = !fc.existed
		switch {
		case fc.beforeRead:
			t.SHA256Before = sha256Hex(fc.before)
		case hexSum.MatchString(fc.beforeHash):
			t.SHA256Before = fc.beforeHash
		}
	}
	if fc.afterKnown && !fc.afterUnknown {
		switch {
		case fc.afterRead:
			t.SHA256After = sha256Hex(fc.after)
		case hexSum.MatchString(fc.afterHash):
			t.SHA256After = fc.afterHash
		}
	}
	if fc.masked { // the hash of a file one knows but for a secret says when that secret is guessed
		t.SHA256Before, t.SHA256After = "", ""
	}
	switch {
	case SecretFile(fc.path), fc.hidden && fc.existed:
		t.DiffOmitted = store.DiffSecret
		return
	case !fc.beforeKnown || !fc.afterKnown || fc.afterUnknown:
		t.DiffOmitted = store.DiffUnknown
		return
	case fc.existed && fc.beforeBinary:
		t.DiffOmitted = store.DiffBinary
		return
	case fc.existed && fc.beforeLarge, fc.afterLarge:
		t.DiffOmitted = store.DiffTooLarge
		return
	case fc.existed && !fc.beforeRead, !fc.afterRead:
		t.DiffOmitted = store.DiffUnknown
		return
	case fc.existed && !textdiff.IsText(fc.before), !textdiff.IsText(fc.after):
		t.DiffOmitted = store.DiffBinary
		return
	}
	from := "a" + absolute(fc.path)
	if !fc.existed {
		from = "/dev/null"
	}
	d := textdiff.Unified(from, "b"+absolute(fc.path), string(fc.before), string(fc.after))
	if d == "" {
		return // unchanged: the hashes say so
	}
	if name := seal([]byte(d)); name != "" {
		t.DiffFile, t.Diff = name, true
	} else {
		t.DiffOmitted = store.DiffUnknown
	}
}

func absolute(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	return "/" + p
}

// wrote takes what a tool wrote, whole.
func (fc *fileChange) wrote(content []byte) {
	fc.afterKnown, fc.afterHash = true, sha256Hex(content)
	if len(content) > maxDiffFile {
		fc.afterLarge = true
		return
	}
	fc.after, fc.afterRead = content, true
}

// sealDiff seals a diff for the file a finished session changed (a tool's) beside its recording, counting
// it on the session's record, and returns its name; "" when it could not be kept.
func (g *Gate) sealDiff(rec store.SessionRecord, diff []byte) string {
	g.diffMu.Lock()
	defer g.diffMu.Unlock()
	if cur, ok := g.d.Store.Session(rec.ID); ok {
		rec = cur
	}
	if rec.Recording == "" {
		return ""
	}
	name := rec.DiffName(rec.Diffs + 1)
	if err := writeEvidence(g.d.Files, name, diff); err != nil {
		g.d.Log.Error("file diff could not be sealed", "session", rec.ID, "err", err)
		return ""
	}
	rec.Diffs++
	if err := g.d.Store.PutSession(rec); err != nil {
		g.d.Log.Error("session record was not stored", "session", rec.ID, "err", err)
	}
	return name
}

// writtenTransfer writes the file transfer of a file a tool wrote, with what fc knows of it.
func (g *Gate) writtenTransfer(rec store.SessionRecord, file string, size int64, fc fileChange) {
	t := store.TransferRecord{Operation: store.TransferUpload, Path: file, Size: size, Protocol: "tool"}
	fc.path = file
	fc.apply(&t, func(d []byte) string { return g.sealDiff(rec, d) })
	g.writeTransfer(rec, t, nil)
}

// readBefore reads, over c, what a file is before an upload replaces it: whether it is there and, for a
// regular file of at most maxDiffFile bytes, its content (which apply hashes, and diffs unless the name
// says it holds secrets).
func readBefore(c *sftpClient, file string) fileChange {
	fc := fileChange{path: file}
	if err := c.send(fxpStat, file); err != nil {
		return fc
	}
	typ, body, err := c.reply()
	switch {
	case err != nil:
		return fc
	case typ == fxpStatus:
		if code, _, _ := sftpUint32(body); code == fxNoSuch {
			fc.beforeKnown = true // a new file
		}
		return fc
	case typ != fxpAttrs:
		return fc
	}
	size, perm, _, _ := attrs(body)
	if _, kind := modeString(perm); kind != "file" {
		return fc
	}
	fc.beforeKnown, fc.existed = true, true
	if size > maxDiffFile {
		fc.beforeLarge = true
		return fc
	}
	h, err := c.handle(fxpOpen, file, file, uint32(fxfRead), uint32(0))
	if err != nil {
		fc.beforeKnown = false
		return fc
	}
	defer func() { _ = c.status(fxpClose, file, h) }()
	data := []byte{}
	for len(data) <= maxDiffFile {
		if err := c.send(fxpRead, h, uint64(len(data)), uint32(32<<10)); err != nil {
			fc.beforeKnown = false
			return fc
		}
		typ, body, err := c.reply()
		if err != nil {
			fc.beforeKnown = false
			return fc
		}
		if typ == fxpStatus {
			if code, _, _ := sftpUint32(body); code == fxEOF {
				break
			}
			fc.beforeKnown = false
			return fc
		}
		_, chunk, _ := sftpUint32(body)
		if len(chunk) == 0 {
			break
		}
		data = append(data, chunk...)
	}
	if len(data) > maxDiffFile { // it grew since
		fc.beforeLarge = true
		return fc
	}
	fc.before, fc.beforeRead = data, true
	return fc
}

// patched follows what is written into a file whose content before is known: each write lands where it
// says (at its end, for a file opened to append), up to maxDiffFile bytes.
type patched struct {
	buf    []byte
	append bool
	large  bool
}

func (p *patched) write(offset int64, data []byte) {
	if p.large {
		return
	}
	if p.append {
		offset = int64(len(p.buf))
	}
	end := offset + int64(len(data))
	if offset < 0 || end > maxDiffFile {
		p.large = true
		return
	}
	if int(end) > len(p.buf) {
		p.buf = append(p.buf, make([]byte, int(end)-len(p.buf))...)
	}
	copy(p.buf[offset:], data)
}

// cut makes the file size bytes long: shorter, or longer with zeroes.
func (p *patched) cut(size int64) {
	switch {
	case p.large:
	case size > maxDiffFile:
		p.large = true
	case size <= int64(len(p.buf)):
		p.buf = p.buf[:size]
	default:
		p.buf = append(p.buf, make([]byte, int(size)-len(p.buf))...)
	}
}

func (p *patched) into(fc *fileChange) {
	fc.afterKnown = true
	if p.large {
		fc.afterUnknown = true // its end is past what Beacon kept of it
		return
	}
	fc.after, fc.afterRead = p.buf, true
}

// streamed follows what is written to a file in order from its start, hashing it and keeping its first
// maxDiffFile bytes; a write elsewhere makes what was written unknown, and so does a file left longer
// than what was written (end).
type streamed struct {
	h     hash.Hash
	next  int64
	end   int64
	kept  []byte
	large bool
	lost  bool
}

func newStreamed() *streamed { return &streamed{h: sha256.New()} }

// write takes data written at offset.
func (s *streamed) write(offset int64, data []byte) {
	if s.lost {
		return
	}
	if offset != s.next {
		s.lost = true
		return
	}
	s.h.Write(data)
	s.next += int64(len(data))
	s.end = max(s.end, s.next)
	if !s.large {
		if len(s.kept)+len(data) > maxDiffFile {
			s.large, s.kept = true, nil
		} else {
			s.kept = append(s.kept, data...)
		}
	}
}

// cut makes the file size bytes long. A client may say how long it will be before it writes it all.
func (s *streamed) cut(size int64) {
	switch {
	case s.lost:
	case size >= s.next:
		s.end = size
	case s.large: // what is left of it is not kept
		s.lost = true
	default:
		s.kept, s.next, s.end = s.kept[:size], size, size
		s.h = sha256.New()
		s.h.Write(s.kept)
	}
}

// into fills fc's after with what was streamed.
func (s *streamed) into(fc *fileChange) {
	fc.afterKnown = true
	if s.lost || s.end > s.next {
		fc.afterUnknown = true
		return
	}
	fc.afterHash = hex.EncodeToString(s.h.Sum(nil))
	if s.large {
		fc.afterLarge = true
		return
	}
	fc.after, fc.afterRead = s.kept, true
	if fc.after == nil {
		fc.after = []byte{}
	}
}
