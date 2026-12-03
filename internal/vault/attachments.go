package vault

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// Attachments are files on an item, as in Bitwarden. Each file has its own random 256-bit key, sealed
// like the item's content (AES-256-GCM under the vault's key, bound to the item and the file) and kept
// in the item's signed row with the file's name and size. The file itself lives in AttachmentDir, as
// <item>/<attachment>, encrypted as it streams in: a header, then chunks of 64 KiB, each sealed with
// AES-256-GCM under the file's key with its number and whether it is the last in the nonce (the STREAM
// construction), so that a chunk cannot be moved, dropped or cut off unnoticed. Neither an upload nor a
// download holds the file in memory.

// DefaultAttachmentMax is the most one attachment may hold unless the settings say otherwise.
const DefaultAttachmentMax = 100 << 20

const (
	chunkSize      = 64 << 10
	fileMagic      = "BVA1" // Beacon vault attachment, format 1
	maxAttachments = 100    // on one item
	partSuffix     = ".part"
	orphanAge      = time.Hour
)

var errCorrupt = errors.New("an attachment's file is damaged or missing")

// attachmentRow is an attachment as the item's row keeps it.
type attachmentRow struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Key        []byte    `json:"key"` // the file's key, sealed under the vault's
	Uploaded   time.Time `json:"uploaded"`
	UploadedBy string    `json:"uploaded_by,omitempty"`
}

// Attachment is a file on an item as people see it.
type Attachment struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	UploadedAt time.Time `json:"uploaded_at"`
	UploadedBy string    `json:"uploaded_by,omitempty"`
}

func (a attachmentRow) view() Attachment {
	return Attachment{ID: a.ID, Name: a.Name, Size: a.Size, UploadedAt: a.Uploaded, UploadedBy: a.UploadedBy}
}

func attachmentViews(it *itemRow) []Attachment {
	out := make([]Attachment, 0, len(it.Attachments))
	for _, a := range it.Attachments {
		out = append(out, a.view())
	}
	return out
}

func fileAAD(item, id string) []byte {
	return []byte("beacon/vault/attachment/v1\x00" + item + "\x00" + id)
}

func keyContext(item, id string) string {
	return "beacon/vault/attachment-key/v1\x00" + item + "\x00" + id
}

// AttachmentLimits are the most one attachment, and a vault's attachments together, may hold (0: no
// limit for a vault).
func (s *Service) AttachmentLimits() (file, vault int64) {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.AttachmentMax, s.d.AttachmentVaultMax
}

// SetAttachmentLimits applies the limits saved at run time; file <= 0 is the default.
func (s *Service) SetAttachmentLimits(file, vault int64) {
	if file <= 0 {
		file = DefaultAttachmentMax
	}
	s.smu.Lock()
	s.d.AttachmentMax, s.d.AttachmentVaultMax = file, max(vault, 0)
	s.smu.Unlock()
}

func (s *Service) itemDir(item string) string { return filepath.Join(s.d.AttachmentDir, item) }

func (s *Service) filePath(item, id string) string { return filepath.Join(s.d.AttachmentDir, item, id) }

// attachmentName is the name a file is kept under: its last path element, one line of at most 255
// characters.
func attachmentName(name string) (string, error) {
	name = strings.TrimSpace(name[strings.LastIndexAny(name, `/\`)+1:])
	if name == "" || name == "." || name == ".." || !lineOK(name, 255) {
		return "", inputErr("name the file (?name=), at most 255 characters on one line")
	}
	return name, nil
}

// usage is how much the attachments of a vault hold: a person's own vault, with the files of their
// Sends, or "" for the shared collections, whose items are the team's.
func (st *state) usage(owner string) int64 {
	var n int64
	if owner != "" {
		n = st.sendUsage(owner)
	}
	st.eachItem(func(it *itemRow) {
		if it.Owner == owner {
			for _, a := range it.Attachments {
				n += a.Size
			}
		}
	})
	return n
}

// attachable is the item w may add a file of size bytes to: they edit it, it is not in the trash, and
// its vault has room.
func (st *state) attachable(w who, id string, size int64) (*itemRow, error) {
	it := st.item(id)
	if !w.person() || it == nil || !st.visible(w, it) {
		return nil, ErrNotFound
	}
	if !st.itemAccess(w, it).canEdit() {
		return nil, ErrDenied
	}
	if !it.Deleted.IsZero() {
		return nil, inputErr("restore the item from the trash before changing it")
	}
	if len(it.Attachments) >= maxAttachments {
		return nil, inputErr("an item has at most 100 attachments")
	}
	if _, limit := st.s.AttachmentLimits(); limit > 0 && st.usage(it.Owner)+size > limit {
		return nil, ErrStorageFull
	}
	return it, nil
}

// Attachments lists an item's files: anyone who sees the item sees their names and sizes.
func (s *Service) Attachments(p store.Principal, id string) ([]Attachment, error) {
	var out []Attachment
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if !w.person() || it == nil || !st.visible(w, it) {
			return ErrNotFound
		}
		out = attachmentViews(it)
		return nil
	})
	return out, err
}

// AddAttachment stores body as a file on an item, encrypting it as it arrives. It needs edit on the
// item; size is the length the client announced (-1: none), which must be what arrives.
func (s *Service) AddAttachment(ctx context.Context, p store.Principal, via, id, name string, size int64, body io.Reader) (Attachment, error) {
	name, err := attachmentName(name)
	if err != nil {
		return Attachment{}, err
	}
	if !p.Person() {
		return Attachment{}, ErrDenied
	}
	limit, _ := s.AttachmentLimits()
	if size > limit {
		return Attachment{}, ErrTooLarge
	}
	if err := s.read(p, func(st *state, w who) error {
		_, err := st.attachable(w, id, max(size, 0))
		return err
	}); err != nil {
		return Attachment{}, err
	}

	aid := newID()
	dir := s.itemDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.d.Log.Error("cannot make the attachments directory", "err", err)
		return Attachment{}, ErrState
	}
	part, final := s.filePath(id, aid)+partSuffix, s.filePath(id, aid)
	n, sealedKey, err := s.writeFile(part, id, aid, io.LimitReader(body, limit+1))
	if err != nil {
		_ = os.Remove(part)
		return Attachment{}, err
	}
	switch {
	case n > limit:
		_ = os.Remove(part)
		return Attachment{}, ErrTooLarge
	case size >= 0 && n != size:
		_ = os.Remove(part)
		return Attachment{}, inputErr("the upload ended before the length it announced")
	}

	var out Attachment
	renamed := false
	err = s.write(ctx, &p, func(st *state, w who) error {
		it, err := st.attachable(w, id, n)
		if err != nil {
			return err
		}
		a := attachmentRow{ID: aid, Name: name, Size: n, Key: sealedKey, Uploaded: st.now, UploadedBy: w.name()}
		next := *it
		next.Attachments = append(slices.Clone(it.Attachments), a)
		next.Updated, next.UpdatedBy = st.now, w.name()
		if err := st.saveItem(&next); err != nil {
			return err
		}
		st.record(w.event(via, "vault.attachment.upload", it.ID, name+" ("+strconv.FormatInt(n, 10)+" bytes)"))
		st.echo(w, "vault.attachment.upload", &next, via)
		if err := os.Rename(part, final); err != nil {
			s.d.Log.Error("cannot keep an attachment's file", "err", err)
			return ErrState
		}
		renamed = true
		out = a.view()
		return nil
	})
	if err != nil && !errors.Is(err, ErrAnchorPending) {
		_ = os.Remove(part)
		if renamed {
			_ = os.Remove(final)
		}
		return Attachment{}, err
	}
	syncDir(dir)
	return out, err
}

// writeFile encrypts r into path under a new key, and returns how many bytes it read and the key
// sealed under the vault's.
func (s *Service) writeFile(path, item, id string, r io.Reader) (int64, []byte, error) {
	key := make([]byte, 32)
	defer clear(key)
	if _, err := rand.Read(key); err != nil {
		return 0, nil, err
	}
	aead, err := fileAEAD(key)
	if err != nil {
		return 0, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // inside the attachments directory, named by ids
	if err != nil {
		s.d.Log.Error("cannot write an attachment's file", "err", err)
		return 0, nil, ErrState
	}
	defer func() { _ = f.Close() }()
	bw := bufio.NewWriterSize(f, 256<<10)
	if _, err := bw.WriteString(fileMagic); err != nil {
		return 0, nil, ErrState
	}
	sw := &sealWriter{w: bw, aead: aead, aad: fileAAD(item, id), buf: make([]byte, 0, chunkSize)}
	n, err := io.Copy(sw, r)
	if err != nil {
		return n, nil, inputErr("the upload was cut off before it ended")
	}
	if err := sw.Close(); err != nil {
		return n, nil, ErrState
	}
	if err := bw.Flush(); err != nil || f.Sync() != nil {
		s.d.Log.Error("cannot write an attachment's file", "err", err)
		return n, nil, ErrState
	}
	sealed, err := secrets.SealValue(s.aead, key, keyContext(item, id))
	return n, sealed, err
}

func fileAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// chunkNonce is chunk n's nonce: its number, and 1 in the last byte for the last chunk. A file's key
// is its own, so a number is never used twice under one key.
func chunkNonce(dst []byte, n uint64, last bool) []byte {
	clear(dst)
	binary.BigEndian.PutUint64(dst[3:11], n)
	if last {
		dst[11] = 1
	}
	return dst
}

// sealWriter seals what is written to it in chunks; Close seals the last, which may be empty.
type sealWriter struct {
	w     io.Writer
	aead  cipher.AEAD
	aad   []byte
	buf   []byte
	out   []byte
	nonce [12]byte
	n     uint64
}

func (s *sealWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		if len(s.buf) == chunkSize {
			if err := s.flush(false); err != nil {
				return written, err
			}
		}
		k := copy(s.buf[len(s.buf):chunkSize], p)
		s.buf = s.buf[:len(s.buf)+k]
		p = p[k:]
		written += k
	}
	return written, nil
}

func (s *sealWriter) flush(last bool) error {
	s.out = s.aead.Seal(s.out[:0], chunkNonce(s.nonce[:], s.n, last), s.buf, s.aad)
	s.n++
	clear(s.buf)
	s.buf = s.buf[:0]
	_, err := s.w.Write(s.out)
	return err
}

func (s *sealWriter) Close() error { return s.flush(true) }

// openReader reads a sealed file back, failing on any chunk that does not open, a file that ends
// before its last chunk, and a length other than the one the item's row says.
type openReader struct {
	r     *bufio.Reader
	aead  cipher.AEAD
	aad   []byte
	size  int64
	read  int64
	buf   []byte
	plain []byte
	pos   int
	nonce [12]byte
	n     uint64
	done  bool
}

func newOpenReader(r io.Reader, key, aad []byte, size int64) (*openReader, error) {
	aead, err := fileAEAD(key)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(r, 256<<10)
	magic := make([]byte, len(fileMagic))
	if _, err := io.ReadFull(br, magic); err != nil || string(magic) != fileMagic {
		return nil, errCorrupt
	}
	return &openReader{r: br, aead: aead, aad: aad, size: size, buf: make([]byte, chunkSize+aead.Overhead())}, nil
}

func (o *openReader) Read(p []byte) (int, error) {
	for o.pos == len(o.plain) {
		if o.done {
			if o.read != o.size {
				return 0, errCorrupt
			}
			return 0, io.EOF
		}
		if err := o.next(); err != nil {
			return 0, err
		}
	}
	k := copy(p, o.plain[o.pos:])
	o.pos += k
	return k, nil
}

func (o *openReader) next() error {
	k, err := io.ReadFull(o.r, o.buf)
	last := false
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		last = true
	case err != nil:
		return errCorrupt // no last chunk
	default:
		_, peek := o.r.Peek(1)
		last = errors.Is(peek, io.EOF)
	}
	plain, err := o.aead.Open(o.buf[:0], chunkNonce(o.nonce[:], o.n, last), o.buf[:k], o.aad)
	if err != nil {
		return errCorrupt
	}
	o.n++
	o.plain, o.pos, o.done = plain, 0, last
	o.read += int64(len(plain))
	if o.read > o.size {
		return errCorrupt
	}
	return nil
}

type fileReader struct {
	io.Reader
	f *os.File
}

func (r fileReader) Close() error { return r.f.Close() }

// OpenAttachment gives a person an item's file, after its audit record is committed. As for a reveal,
// they need view on the item (view without secrets is not enough), a recent sign-in, and their
// password again for a reprompt item. The reader fails if the file was tampered with.
func (s *Service) OpenAttachment(ctx context.Context, p store.Principal, via, id, aid, password string) (Attachment, io.ReadCloser, error) {
	if !p.Person() {
		return Attachment{}, nil, ErrDenied
	}
	if err := s.limits.take("download:"+p.Key(), 60, 10*time.Minute); err != nil {
		return Attachment{}, nil, err
	}
	if err := s.gate(p, id, password); err != nil {
		return Attachment{}, nil, err
	}
	var a attachmentRow
	err := s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return ErrNotFound
		}
		if !st.itemAccess(w, it).canSecrets() {
			return ErrDenied
		}
		i := slices.IndexFunc(it.Attachments, func(x attachmentRow) bool { return x.ID == aid })
		if i < 0 {
			return ErrNotFound
		}
		a = it.Attachments[i]
		st.uses = true
		st.record(w.event(via, "vault.attachment.download", it.ID, a.Name+st.borrowedNote(w, it)))
		return nil
	})
	if err != nil {
		return Attachment{}, nil, err
	}
	key, err := secrets.UnsealValue(s.aead, a.Key, keyContext(id, a.ID))
	if err != nil {
		return Attachment{}, nil, ErrState
	}
	defer clear(key)
	f, err := os.Open(s.filePath(id, a.ID))
	if err != nil {
		s.d.Log.Error("an attachment's file is missing", "item", id, "attachment", a.ID)
		return Attachment{}, nil, ErrState
	}
	r, err := newOpenReader(f, key, fileAAD(id, a.ID), a.Size)
	if err != nil {
		_ = f.Close()
		s.d.Log.Error("an attachment's file is damaged", "item", id, "attachment", a.ID)
		return Attachment{}, nil, ErrState
	}
	return a.view(), fileReader{Reader: r, f: f}, nil
}

// DeleteAttachment removes a file from an item: it needs edit, and the item out of the trash.
func (s *Service) DeleteAttachment(ctx context.Context, p store.Principal, via, id, aid string) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if !w.person() || it == nil || !st.visible(w, it) {
			return ErrNotFound
		}
		i := slices.IndexFunc(it.Attachments, func(x attachmentRow) bool { return x.ID == aid })
		switch {
		case i < 0:
			return ErrNotFound
		case !st.itemAccess(w, it).canEdit() || !st.itemAccess(w, it).canSecrets():
			return ErrDenied // a file is a secret: deleting one needs seeing it
		case !it.Deleted.IsZero():
			return inputErr("restore the item from the trash before changing it")
		}
		a := it.Attachments[i]
		next := *it
		next.Attachments = slices.Delete(slices.Clone(it.Attachments), i, i+1)
		next.Updated, next.UpdatedBy = st.now, w.name()
		if err := st.saveItem(&next); err != nil {
			return err
		}
		st.record(w.event(via, "vault.attachment.delete", it.ID, a.Name))
		st.echo(w, "vault.attachment.delete", &next, via)
		path := st.s.filePath(id, a.ID)
		st.after = append(st.after, func() { _ = os.Remove(path) })
		return nil
	})
}

// sweepFiles removes the files no item names: those of items deleted for good, and uploads that never
// finished, once they are an hour old.
func (s *Service) sweepFiles() int {
	named := map[string]map[string]bool{}
	err := s.d.Store.Storage().View(func(tx kv.Tx) error {
		st, err := s.newState(tx)
		if err != nil {
			return err
		}
		st.eachItem(func(it *itemRow) {
			ids := map[string]bool{}
			for _, a := range it.Attachments {
				ids[a.ID] = true
			}
			named[it.ID] = ids
		})
		return nil
	})
	if err != nil {
		return 0
	}
	items, err := os.ReadDir(s.d.AttachmentDir)
	if err != nil {
		return 0
	}
	cut := s.d.Now().Add(-orphanAge)
	removed := 0
	for _, d := range items {
		if !d.IsDir() || !idRE.MatchString(d.Name()) {
			continue
		}
		dir := filepath.Join(s.d.AttachmentDir, d.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if named[d.Name()][f.Name()] {
				continue
			}
			info, err := f.Info()
			if err != nil || info.ModTime().After(cut) {
				continue
			}
			if os.Remove(filepath.Join(dir, f.Name())) == nil {
				removed++
			}
		}
		if _, live := named[d.Name()]; !live {
			_ = os.Remove(dir) // only when empty
		}
	}
	return removed
}

// syncDir makes a rename in dir durable where the system allows it.
func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil { //nolint:gosec // a directory of the attachments
		_ = f.Sync()
		_ = f.Close()
	}
}
