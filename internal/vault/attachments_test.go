package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func (e *env) attach(p store.Principal, item, name string, data []byte) Attachment {
	e.t.Helper()
	a, err := e.v.AddAttachment(e.ctx, p, "console", item, name, int64(len(data)), bytes.NewReader(data))
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (e *env) download(p store.Principal, item, id, password string) ([]byte, error) {
	e.t.Helper()
	_, r, err := e.v.OpenAttachment(e.ctx, p, "console", item, id, password)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(r)
}

func (e *env) actions(object string) []string {
	e.t.Helper()
	es, _, err := e.db.AuditQuery(store.AuditFilter{Target: object, Limit: 100})
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, x := range es {
		out = append(out, x.Actor+" "+x.Action+" "+x.Detail)
	}
	return out
}

func hasAction(list []string, part string) bool {
	for _, x := range list {
		if strings.Contains(x, part) {
			return true
		}
	}
	return false
}

func TestAttachmentRoundTrip(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Mail")
	// sizes around the chunk: empty, one byte, a whole chunk, several and a bit
	for _, n := range []int{0, 1, chunkSize, 3*chunkSize + 7} {
		data := randomBytes(t, n)
		a := e.attach(e.bob, it.ID, "dir/../report "+itoa(n)+".pdf", data)
		if a.Size != int64(n) || a.Name != "report "+itoa(n)+".pdf" || a.UploadedBy != "bob" {
			t.Fatalf("attachment: %+v", a)
		}
		got, err := e.download(e.bob, it.ID, a.ID, "")
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%d bytes came back as %d: %v", n, len(got), err)
		}
		raw, err := os.ReadFile(e.v.filePath(it.ID, a.ID))
		if err != nil || len(raw) <= n || n > 16 && bytes.Contains(raw, data[:16]) {
			t.Fatalf("the file on disk must be sealed: %d bytes, %v", len(raw), err)
		}
	}
	got, err := e.v.Get(e.bob, it.ID)
	if err != nil || len(got.Attachments) != 4 || got.Revision != it.Revision {
		t.Fatalf("the item lists its files without a new revision: %+v %v", got.Attachments, err)
	}
	list, err := e.v.Attachments(e.bob, it.ID)
	if err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	acts := e.actions(it.ID)
	if !hasAction(acts, "bob vault.attachment.upload report 0.pdf (0 bytes)") || !hasAction(acts, "bob vault.attachment.download report 1.pdf") {
		t.Fatalf("audit: %v", acts)
	}

	// Tampering: a changed byte, a cut-off file, a file put in another's place.
	last := list[3]
	path := e.v.filePath(it.ID, last.ID)
	raw, _ := os.ReadFile(path)
	flipped := bytes.Clone(raw)
	flipped[len(flipped)/2] ^= 1
	_ = os.WriteFile(path, flipped, 0o600)
	if _, err := e.download(e.bob, it.ID, last.ID, ""); !errors.Is(err, errCorrupt) {
		t.Fatalf("a changed byte: %v", err)
	}
	_ = os.WriteFile(path, raw[:len(raw)-(7+16)], 0o600) // without the last chunk
	if _, err := e.download(e.bob, it.ID, last.ID, ""); !errors.Is(err, errCorrupt) {
		t.Fatalf("a file cut at a chunk: %v", err)
	}
	other, _ := os.ReadFile(e.v.filePath(it.ID, list[2].ID))
	_ = os.WriteFile(path, other, 0o600)
	if _, err := e.download(e.bob, it.ID, last.ID, ""); !errors.Is(err, errCorrupt) && !errors.Is(err, ErrState) {
		t.Fatalf("another attachment's file: %v", err)
	}
	_ = os.Remove(path)
	if _, err := e.download(e.bob, it.ID, last.ID, ""); !errors.Is(err, ErrState) {
		t.Fatalf("a missing file: %v", err)
	}

	if err := e.v.DeleteAttachment(e.ctx, e.bob, "console", it.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.v.filePath(it.ID, list[0].ID)); !os.IsNotExist(err) {
		t.Fatalf("a deleted attachment's file stays: %v", err)
	}
	if _, err := e.download(e.bob, it.ID, list[0].ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted attachment: %v", err)
	}
	if !hasAction(e.actions(it.ID), "bob vault.attachment.delete report 0.pdf") {
		t.Fatal("delete not recorded")
	}

	// A Bitwarden export leaves files out, and says how many.
	ex, err := e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, Password: "password-of-bob"})
	if err != nil || ex.AttachmentsLeftOut != 3 || strings.Contains(ex.Content, "report") {
		t.Fatalf("export: %d %v", ex.AttachmentsLeftOut, err)
	}
}

func TestAttachmentPermissions(t *testing.T) {
	e := newEnv(t)
	c := e.collection("Ops", Member{Kind: MemberPerson, Name: "bob", Permission: PermViewWithoutSecrets})
	it := e.login(e.alice, "Router", c.ID)
	data := []byte("the router's config")
	a := e.attach(e.alice, it.ID, "router.conf", data)
	setPerm := func(perm string) {
		t.Helper()
		cur, _ := e.v.Collection(e.alice, c.ID)
		if _, err := e.v.UpdateCollection(e.ctx, e.alice, "console", c.ID, CollectionInput{Revision: cur.Revision,
			Members: &[]Member{{Kind: MemberPerson, Name: "bob", Permission: perm}}}); err != nil {
			t.Fatal(err)
		}
	}

	// view without secrets: sees the file's name, cannot download, add or delete
	if list, err := e.v.Attachments(e.bob, it.ID); err != nil || len(list) != 1 || list[0].Name != "router.conf" {
		t.Fatal(list, err)
	}
	_, err := e.download(e.bob, it.ID, a.ID, "")
	want(t, err, ErrDenied, "download without secrets")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "x.txt", 1, strings.NewReader("x"))
	want(t, err, ErrDenied, "upload without edit")
	want(t, e.v.DeleteAttachment(e.ctx, e.bob, "console", it.ID, a.ID), ErrDenied, "delete without edit")

	// view: downloads, still cannot change
	setPerm(PermView)
	if got, err := e.download(e.bob, it.ID, a.ID, ""); err != nil || !bytes.Equal(got, data) {
		t.Fatal(got, err)
	}
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "x.txt", 1, strings.NewReader("x"))
	want(t, err, ErrDenied, "upload with view")

	// edit: adds and deletes
	setPerm(PermEdit)
	b := e.attach(e.bob, it.ID, "notes.txt", []byte("hello"))
	if err := e.v.DeleteAttachment(e.ctx, e.bob, "console", it.ID, b.ID); err != nil {
		t.Fatal(err)
	}

	// someone outside the collection, an agent, and the personal vault of another
	for _, p := range []store.Principal{e.carol, e.agent} {
		_, err := e.v.Attachments(p, it.ID)
		want(t, err, ErrNotFound, "list by "+p.Name())
		_, err = e.download(p, it.ID, a.ID, "")
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrDenied) {
			t.Fatalf("download by %s: %v", p.Name(), err)
		}
		_, err = e.v.AddAttachment(e.ctx, p, "console", it.ID, "x.txt", 1, strings.NewReader("x"))
		if !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrDenied) {
			t.Fatalf("upload by %s: %v", p.Name(), err)
		}
	}
	mine := e.login(e.carol, "Carol's own")
	_, err = e.v.AddAttachment(e.ctx, e.alice, "console", mine.ID, "x.txt", 1, strings.NewReader("x"))
	want(t, err, ErrNotFound, "an owner uploading to a personal vault")

	// A download is a reveal: the vault unlocked, and the password again for a reprompt item.
	e.advance(RecentWindow + time.Minute)
	_, err = e.download(e.bob, it.ID, a.ID, "")
	want(t, err, ErrLocked, "download long after sign-in")
	_, err = e.download(e.bob, it.ID, a.ID, "password-of-bob")
	want(t, err, ErrLocked, "download with the password, the vault locked")
	e.fresh(e.bob)
	if _, err := e.download(e.bob, it.ID, a.ID, ""); err != nil {
		t.Fatal(err)
	}
	cur, _ := e.v.Get(e.alice, it.ID)
	if _, err := e.v.UpdateItem(e.ctx, e.alice, "console", it.ID, ItemInput{Reprompt: b2(true), Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	_, err = e.download(e.bob, it.ID, a.ID, "")
	want(t, err, ErrPassword, "reprompt item without the password")
	_, err = e.download(e.bob, it.ID, a.ID, "wrong")
	want(t, err, ErrPassword, "reprompt item with a wrong password")
	if _, err := e.download(e.bob, it.ID, a.ID, "password-of-bob"); err != nil {
		t.Fatal(err)
	}
}

func b2(v bool) *bool { return &v }

func TestAttachmentLimits(t *testing.T) {
	e := newEnv(t)
	e.v.SetAttachmentLimits(1000, 2500)
	it := e.login(e.bob, "Files")
	_, err := e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "big.bin", 1001, bytes.NewReader(make([]byte, 1001)))
	want(t, err, ErrTooLarge, "an announced length over the limit")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "big.bin", -1, bytes.NewReader(make([]byte, 5000)))
	want(t, err, ErrTooLarge, "a body over the limit without a length")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "short.bin", 900, bytes.NewReader(make([]byte, 800)))
	want(t, err, ErrInput, "a body shorter than announced")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "  ", 1, strings.NewReader("x"))
	want(t, err, ErrInput, "no name")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "a\nb", 1, strings.NewReader("x"))
	want(t, err, ErrInput, "a name of two lines")
	e.attach(e.bob, it.ID, "one.bin", make([]byte, 1000))
	e.attach(e.bob, it.ID, "two.bin", make([]byte, 1000))
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "three.bin", 1000, bytes.NewReader(make([]byte, 1000)))
	want(t, err, ErrStorageFull, "a vault full")
	// each personal vault and the shared collections count apart
	e.attach(e.carol, e.login(e.carol, "Carol's").ID, "one.bin", make([]byte, 1000))
	c := e.collection("Shared")
	e.attach(e.alice, e.login(e.alice, "Team", c.ID).ID, "one.bin", make([]byte, 1000))
	// nothing is left behind by the refusals
	files, _ := os.ReadDir(e.v.itemDir(it.ID))
	if len(files) != 2 {
		t.Fatalf("files left: %d", len(files))
	}
	e.v.SetAttachmentLimits(0, 0)
	if f, v := e.v.AttachmentLimits(); f != DefaultAttachmentMax || v != 0 {
		t.Fatal(f, v)
	}
}

func TestAttachmentTrashPurgeAndSweep(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Old server")
	a := e.attach(e.bob, it.ID, "key.pem", []byte("-----BEGIN-----"))
	if _, err := e.v.Trash(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "x.txt", 1, strings.NewReader("x"))
	want(t, err, ErrInput, "upload to a trashed item")
	want(t, e.v.DeleteAttachment(e.ctx, e.bob, "console", it.ID, a.ID), ErrInput, "delete from a trashed item")
	if _, err := os.Stat(e.v.filePath(it.ID, a.ID)); err != nil {
		t.Fatal("the trash keeps the file: ", err)
	}
	if err := e.v.Purge(e.ctx, e.bob, "console", it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.v.itemDir(it.ID)); !os.IsNotExist(err) {
		t.Fatalf("purge leaves the files: %v", err)
	}

	// The hourly sweep deletes what the trash held for 30 days, and files no item names.
	old := e.login(e.bob, "Older")
	e.attach(e.bob, old.ID, "a.txt", []byte("a"))
	if _, err := e.v.Trash(e.ctx, e.bob, "console", old.ID); err != nil {
		t.Fatal(err)
	}
	keep := e.login(e.bob, "Kept")
	k := e.attach(e.bob, keep.ID, "k.txt", []byte("k"))
	stray := filepath.Join(e.v.itemDir(keep.ID), newID())
	fresh := filepath.Join(e.v.itemDir(keep.ID), newID()+partSuffix)
	gone := filepath.Join(e.v.d.AttachmentDir, newID())
	for _, f := range []string{stray, fresh, filepath.Join(gone, "x")} {
		_ = os.MkdirAll(filepath.Dir(f), 0o700)
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := e.clock().Add(-2 * time.Hour)
	_ = os.Chtimes(stray, past, past)
	_ = os.Chtimes(filepath.Join(gone, "x"), past, past)
	e.advance(TrashKeep + time.Hour)
	_ = os.Chtimes(fresh, e.clock(), e.clock())
	res, err := e.v.Sweep(e.ctx)
	if err != nil || res.Items != 1 {
		t.Fatal(res, err)
	}
	for _, f := range []string{stray, e.v.itemDir(old.ID), gone} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("%s stays after the sweep: %v", f, err)
		}
	}
	for _, f := range []string{fresh, e.v.filePath(keep.ID, k.ID)} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("%s must stay: %v", f, err)
		}
	}
}
