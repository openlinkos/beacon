package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// sealedFile encrypts a file as the console does for a file Send: its name and size as the Send's
// ciphertext, and the file itself as the IV followed by the AES-256-GCM ciphertext and tag.
func sealedFile(t *testing.T, name string, data []byte) (key []byte, meta SendInput, blob []byte) {
	t.Helper()
	key = make([]byte, 32)
	_, _ = rand.Read(key)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	iv, fileIV := make([]byte, 12), make([]byte, 12)
	_, _ = rand.Read(iv)
	_, _ = rand.Read(fileIV)
	ct := gcm.Seal(nil, iv, []byte(`{"file":{"name":"`+name+`","size":`+itoa(len(data))+`}}`), nil)
	blob = append(fileIV, gcm.Seal(nil, fileIV, data, nil)...)
	size := int64(len(blob))
	b64 := base64.RawURLEncoding.EncodeToString
	return key, SendInput{Type: SendFile, FileSize: &size, Ciphertext: s(b64(ct)), IV: s(b64(iv))}, blob
}

func openBlob(t *testing.T, key, blob []byte) []byte {
	t.Helper()
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, blob[:12], blob[12:], nil)
	if err != nil {
		t.Fatalf("the downloaded file does not open: %v", err)
	}
	return plain
}

func (e *env) download1(id, password string) ([]byte, error) {
	e.t.Helper()
	n, r, err := e.v.OpenSendFile(e.ctx, id, password, "192.0.2.9")
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err == nil && int64(len(b)) != n {
		e.t.Fatalf("read %d bytes of %d", len(b), n)
	}
	return b, err
}

func TestFileSends(t *testing.T) {
	e := newEnv(t)
	data := randomBytes(t, 200<<10)
	key, in, blob := sealedFile(t, "report.pdf", data)
	in.Password, in.MaxViews = s("open sesame"), intp(1)
	snd, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
	if err != nil || snd.Type != SendFile || snd.FileSize != int64(len(blob)) || snd.FileUploaded || snd.Available {
		t.Fatalf("made: %+v %v", snd, err)
	}
	// Until its file arrives, the link opens nothing.
	_, err = e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.9")
	want(t, err, ErrSendGone, "before the file")
	_, err = e.download1(snd.ID, "open sesame")
	want(t, err, ErrSendGone, "a download before the file")

	// Only its owner uploads it, at the length it was made with, once.
	upload := func(p store.Principal, size int64, body []byte) (Send, error) {
		return e.v.UploadSendFile(e.ctx, p, "console", snd.ID, size, bytes.NewReader(body))
	}
	_, err = upload(e.alice, int64(len(blob)), blob)
	want(t, err, ErrNotFound, "alice uploads bob's file")
	_, err = upload(e.agent, int64(len(blob)), blob)
	want(t, err, ErrDenied, "an agent uploads")
	_, err = upload(e.bob, int64(len(blob))-1, blob[1:])
	want(t, err, ErrInput, "another length announced")
	_, err = upload(e.bob, -1, blob[:len(blob)-5])
	want(t, err, ErrInput, "a short upload")
	_, err = upload(e.bob, -1, append(bytes.Clone(blob), 1))
	want(t, err, ErrInput, "a long upload")
	if entries, _ := os.ReadDir(filepath.Join(e.dir, "anchor", "sends")); len(entries) != 0 {
		t.Fatalf("a failed upload left %d files", len(entries))
	}
	if snd, err = upload(e.bob, int64(len(blob)), blob); err != nil || !snd.FileUploaded || !snd.Available {
		t.Fatalf("uploaded: %+v %v", snd, err)
	}
	_, err = upload(e.bob, int64(len(blob)), blob)
	want(t, err, ErrInput, "a second upload")
	if on, _ := os.ReadFile(filepath.Join(e.dir, "anchor", "sends", snd.ID)); !bytes.Equal(on, blob) {
		t.Fatal("Beacon keeps the ciphertext as it came")
	}

	// Opening the link shows the name and size without counting; the download counts.
	_, err = e.v.AccessSend(e.ctx, snd.ID, "", "192.0.2.9")
	want(t, err, ErrSendPassword, "no password")
	acc, err := e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.9")
	if err != nil || acc.Type != SendFile || acc.FileSize != int64(len(blob)) || acc.Sender != "bob" || *acc.ViewsLeft != 1 {
		t.Fatalf("access: %+v %v", acc, err)
	}
	_, err = e.download1(snd.ID, "wrong")
	want(t, err, ErrSendWrongPassword, "a download with a wrong password")
	got, err := e.download1(snd.ID, "open sesame")
	if err != nil || !bytes.Equal(openBlob(t, key, got), data) {
		t.Fatalf("download: %v", err)
	}
	if list, _ := e.v.Sends(e.bob); len(list) != 1 || list[0].Views != 1 || list[0].Available {
		t.Fatalf("after the download: %+v", list)
	}
	if a := e.actions(snd.ID); !hasAction(a, "anonymous vault.send.access file download, view 1") || !hasAction(a, "bob vault.send.upload") {
		t.Errorf("records: %v", a)
	}
	_, err = e.download1(snd.ID, "open sesame")
	want(t, err, ErrSendGone, "past its views")

	// Its type and file stay; its settings change.
	cur, _ := e.v.Sends(e.bob)
	_, err = e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Revision: cur[0].Revision, Ciphertext: in.Ciphertext, IV: in.IV})
	want(t, err, ErrInput, "a new ciphertext for a file Send")
	_, err = e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Revision: cur[0].Revision, Type: SendText})
	want(t, err, ErrInput, "a file Send made a text")
	if up, err := e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Revision: cur[0].Revision, MaxViews: intp(3)}); err != nil || !up.Available {
		t.Fatalf("more views: %+v %v", up, err)
	}
	// deleting it removes its file
	if err := e.v.DeleteSend(e.ctx, e.bob, "console", snd.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "anchor", "sends", snd.ID)); !os.IsNotExist(err) {
		t.Fatalf("the file stays: %v", err)
	}
}

func TestFileSendLimits(t *testing.T) {
	e := newEnv(t)
	e.v.SetSendFileMax(64 << 10)
	_, in, _ := sealedFile(t, "big.bin", make([]byte, 64<<10+1))
	_, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
	want(t, err, ErrSendTooLarge, "a file above the limit")
	_, in, blob := sealedFile(t, "fits.bin", make([]byte, 64<<10))
	if _, err := e.v.CreateSend(e.ctx, e.bob, "console", in); err != nil {
		t.Fatalf("a file at the limit: %v", err)
	}
	for _, bad := range []SendInput{
		{Type: SendFile, Ciphertext: in.Ciphertext, IV: in.IV},
		{Type: "video", Ciphertext: in.Ciphertext, IV: in.IV},
		{FileSize: in.FileSize, Ciphertext: in.Ciphertext, IV: in.IV},
	} {
		if _, err := e.v.CreateSend(e.ctx, e.bob, "console", bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	tiny := int64(10)
	_, err = e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Type: SendFile, FileSize: &tiny, Ciphertext: in.Ciphertext, IV: in.IV})
	want(t, err, ErrSendTooLarge, "shorter than an IV and a tag")

	// A person's room holds their attachments and their file Sends together.
	e.v.SetAttachmentLimits(0, int64(len(blob))+100<<10)
	it := e.login(e.bob, "Mail")
	_, err = e.v.AddAttachment(e.ctx, e.bob, "console", it.ID, "big.bin", 101<<10, bytes.NewReader(make([]byte, 101<<10)))
	want(t, err, ErrStorageFull, "an attachment beyond the room the file Send takes")
	e.attach(e.bob, it.ID, "small.bin", make([]byte, 90<<10))
	_, err = e.v.CreateSend(e.ctx, e.bob, "console", in)
	want(t, err, ErrStorageFull, "a file Send beyond the room")
	// carol's room is her own
	if _, err := e.v.CreateSend(e.ctx, e.carol, "console", in); err != nil {
		t.Fatalf("carol's Send: %v", err)
	}
}

func TestFileSendSweep(t *testing.T) {
	e := newEnv(t)
	_, in, blob := sealedFile(t, "a.txt", []byte("hello"))
	waiting, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
	if err != nil {
		t.Fatal(err)
	}
	done, err := e.v.CreateSend(e.ctx, e.bob, "console", in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UploadSendFile(e.ctx, e.bob, "console", done.ID, int64(len(blob)), bytes.NewReader(blob)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(e.dir, "anchor", "sends")
	stray := filepath.Join(dir, "AAAAAAAAAAAAAAAAAAAAAA.0123.part")
	if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := e.clock().Add(-2 * time.Hour)
	_ = os.Chtimes(stray, old, old)
	e.advance(unfinishedSend + time.Minute)
	res, err := e.v.Sweep(e.ctx)
	if err != nil || res.Sends != 1 || res.Files != 1 {
		t.Fatalf("sweep: %+v %v", res, err)
	}
	list, _ := e.v.Sends(e.bob)
	if len(list) != 1 || list[0].ID != done.ID {
		t.Fatalf("left: %+v (waited: %s)", list, waiting.ID)
	}
	if _, err := os.Stat(filepath.Join(dir, done.ID)); err != nil {
		t.Fatalf("the finished Send's file went: %v", err)
	}
	// past its deletion date, a file Send goes with its file
	e.advance(8 * 24 * time.Hour)
	if res, _ := e.v.Sweep(e.ctx); res.Sends != 1 {
		t.Fatalf("the second sweep: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, done.ID)); !os.IsNotExist(err) {
		t.Fatalf("the file stays after its Send: %v", err)
	}
}
