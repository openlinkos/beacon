package s3

// The signing is pinned to the worked example of the Signature Version 4 specification (the
// iam ListUsers example AWS documents), so the algorithm is checked against something outside this
// package; the client itself is exercised against a local httptest server standing in for the
// bucket, which checks what arrives: the path-style address, the Authorization header, the payload
// hash header.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSignatureVector: the specification's classic worked inputs (service iam, the empty payload,
// the fixed date and keys), signed the way S3 needs them (x-amz-content-sha256 among the signed
// headers). The expected value was cross-checked against AWS's own sample implementation of the
// derivation (aws-samples/sigv4-signing-examples, no-sdk/golang, MIT-0) run over the same
// canonical request. A change here means the signing no longer matches what every S3-compatible
// store checks.
func TestSignatureVector(t *testing.T) {
	c := &Client{region: "us-east-1", id: "AKIDEXAMPLE", key: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	req, err := http.NewRequest(http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	when := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	c.signService(req, when, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", "iam")
	const want = "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, " +
		"SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date, " +
		"Signature=dd479fa8a80364edf2119ec24bebde66712ee9c9cb2b0d92eb3ab9ccdc0c3947"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("the signature does not match the cross-checked derivation:\n got %s\nwant %s", got, want)
	}
}

// testServer stands in for the bucket: it records what arrived and answers what the client expects.
func testServer(t *testing.T) (*Client, *[]*http.Request) {
	t.Helper()
	var got []*http.Request
	objects := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Clone(r.Context()))
		key := strings.TrimPrefix(r.URL.Path, "/beacon-recordings/")
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			if len(b) == 0 {
				w.WriteHeader(400)
				return
			}
			objects[key] = string(b)
			w.WriteHeader(200)
		case http.MethodGet:
			if v, ok := objects[key]; ok {
				_, _ = w.Write([]byte(v))
				return
			}
			http.NotFound(w, r)
		case http.MethodDelete:
			delete(objects, key)
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{Endpoint: srv.URL, Region: "us-east-1", Bucket: "beacon-recordings",
		AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

// fileWith is a file that holds text, for putFile.
func fileWith(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sealed")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClientRoundTrip(t *testing.T) {
	c, reqs := testServer(t)
	ctx := context.Background()
	if err := c.putFile(ctx, "2026/11/04/id-1.cast", fileWith(t, "the recording")); err != nil {
		t.Fatal(err)
	}
	r, err := c.Get(ctx, "2026/11/04/id-1.cast")
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil || string(b) != "the recording" {
		t.Fatalf("get: %q %v", b, err)
	}
	if _, err := c.Get(ctx, "2026/11/04/missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("a missing object should say so: %v", err)
	}
	if err := c.Remove(ctx, "2026/11/04/id-1.cast"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, "2026/11/04/missing"); err != nil {
		t.Fatalf("removing what is not there is no error: %v", err)
	}
	for i, r := range *reqs {
		if !strings.HasPrefix(r.URL.Path, "/beacon-recordings/") {
			t.Errorf("request %d not path-style: %s", i, r.URL.Path)
		}
		if a := r.Header.Get("Authorization"); !strings.HasPrefix(a, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") {
			t.Errorf("request %d carries no signature: %q", i, a)
		}
		if h := r.Header.Get("x-amz-content-sha256"); len(h) != 64 {
			t.Errorf("request %d carries no payload hash: %q", i, h)
		}
	}
}

func TestClientBadKey(t *testing.T) {
	c, _ := testServer(t)
	if err := c.putFile(context.Background(), "../escape", fileWith(t, "x")); err == nil {
		t.Error("a key that leaves the bucket should be refused")
	}
}

// TestStore: the recordings' Files interface over the bucket. Nothing is sent before a capture is closed,
// so a session that never closes leaves nothing; what was sent reads whole on an instance that does not
// hold it, as the standby reads what the primary recorded; Remove cleans up.
func TestStore(t *testing.T) {
	c, reqs := testServer(t)
	st := &Store{c: c, dir: t.TempDir(), log: slog.Default()}
	w, err := st.CreateStaged(sample)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("the rec")); err != nil {
		t.Fatal(err)
	}
	const transcript = "2026/11/04/id-1.json"
	seal(t, st, transcript, "transcript")
	if err := st.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(*reqs); n != 1 { // the recording has not closed; only the transcript went
		t.Fatalf("%d requests before the recording closes, want the transcript alone", n)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	standby := &Store{c: c, dir: t.TempDir(), log: slog.Default()}
	for name, want := range map[string]string{transcript: "transcript", sample: "the rec"} {
		if b, err := standby.ReadFile(name); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	if err := st.Remove(sample); err != nil {
		t.Fatal(err)
	}
	if r, err := standby.Open(sample); err == nil {
		_ = r.Close()
		t.Fatal("the removed recording is still in the bucket")
	}
}

func TestFailureOmitsTheBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("InvalidAccessKeyId AKIDEXAMPLE"))
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{Endpoint: srv.URL, Region: "us-east-1", Bucket: "beacon-recordings",
		AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.putFile(context.Background(), "k", fileWith(t, "x"))
	if err == nil {
		t.Fatal("a 403 should fail")
	}
	if strings.Contains(err.Error(), "AKIDEXAMPLE") || strings.Contains(err.Error(), "InvalidAccessKeyId") {
		t.Fatalf("the error carries the response body: %v", err)
	}
}

// An upload that fails is said, keeps the file here, where it still reads, and goes on the next pass.
func TestStoreRetriesUpload(t *testing.T) {
	var puts atomic.Int32
	objects := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			http.NotFound(w, r)
			return
		}
		if puts.Add(1) < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		b, _ := io.ReadAll(r.Body)
		objects[strings.TrimPrefix(r.URL.Path, "/evidence/")] = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	st := newSpool(t, srv.URL, t.TempDir())
	seal(t, st, sample, "the rec")
	for range 2 {
		if err := st.RetryPending(t.Context()); err == nil {
			t.Fatal("a failed upload should come back")
		}
		if b, err := st.ReadFile(sample); err != nil || string(b) != "the rec" || st.Publication(sample) != "pending" {
			t.Fatalf("the local file: %q %v, %s", b, err, st.Publication(sample))
		}
	}
	if err := st.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	if puts.Load() != 3 || objects[sample] != "the rec" || st.Publication(sample) != "uploaded" {
		t.Fatalf("%d puts, the object %q, %s", puts.Load(), objects[sample], st.Publication(sample))
	}
}

func TestStorePreservesLegacyLocalFilesWithoutPublishing(t *testing.T) {
	objects := map[string]string{}
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/beacon-recordings/")
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			objects[key] = string(b)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			v, ok := objects[key]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(v))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Options{Endpoint: srv.URL, Region: "us-east-1", Bucket: "beacon-recordings",
		AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	st := &Store{c: c, dir: dir, log: slog.Default()}
	path := filepath.Join(dir, "2026", "11", "04", "left.cast")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("leftover"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.RetryPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := objects["2026/11/04/left.cast"]
	mu.Unlock()
	if got != "" {
		t.Fatalf("ambiguous legacy evidence was published: %q", got)
	}
	if b, err := st.ReadFile("2026/11/04/left.cast"); string(b) != "leftover" || err != nil {
		t.Fatalf("legacy local evidence is unreadable: %q %v", b, err)
	}
	if got := st.Publication("2026/11/04/left.cast"); got != "" {
		t.Fatalf("legacy local evidence got a false publication receipt: %s", got)
	}
}

func TestStoreTidyLocalRemovesOldStaging(t *testing.T) {
	dir := t.TempDir()
	st := &Store{dir: dir, log: slog.Default()}
	oldPath := filepath.Join(dir, "2026", "11", "04", "old.cast")
	newPath := filepath.Join(dir, "2026", "11", "04", "new.cast")
	if err := os.MkdirAll(filepath.Dir(oldPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	ago := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldPath, ago, ago); err != nil {
		t.Fatal(err)
	}
	st.TidyLocal(24 * time.Hour)
	if _, err := os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old file still there: %v", err)
	}
	if b, err := os.ReadFile(newPath); err != nil || string(b) != "new" {
		t.Fatalf("fresh file: %q %v", b, err)
	}
}
