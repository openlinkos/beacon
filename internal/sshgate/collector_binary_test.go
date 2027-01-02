package sshgate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// elfProgram is the least of a Linux program for a machine: a 64-bit ELF header, with something after it.
func elfProgram(m elf.Machine, tail string) []byte {
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(m), Version: 1, Ehsize: 64}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, h)
	b.WriteString(tail)
	return b.Bytes()
}

func archive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = zw.Close()
	return b.Bytes()
}

func sumOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestCollectorBinaryBesideBeacon(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	amd := elfProgram(elf.EM_X86_64, "amd64")
	beside := filepath.Join(dir, "beacon-probe")
	if err := os.WriteFile(beside, amd, 0o755); err != nil {
		t.Fatal(err)
	}
	// Releases is not HTTPS: whatever is not beside beacon fails here, and shows that nothing is downloaded
	b := &CollectorBinaries{Beside: beside, OS: "linux", Arch: "amd64", Version: "1.2.3", Releases: "http://127.0.0.1:1"}
	bin, err := b.Get(ctx, "amd64")
	if err != nil || bin.Source != "image" || bin.SHA256 != sumOf(amd) || bin.Version != "1.2.3" || !bytes.Equal(bin.Data, amd) {
		t.Fatalf("the binary beside beacon: %+v %v", bin, err)
	}
	// it is read and hashed each time: what is sent is what the hash is of
	other := elfProgram(elf.EM_X86_64, "amd64, a later build")
	if err := os.WriteFile(beside, other, 0o755); err != nil {
		t.Fatal(err)
	}
	if bin, err = b.Get(ctx, "amd64"); err != nil || bin.SHA256 != sumOf(other) {
		t.Errorf("after the file changed: %+v %v", bin, err)
	}
	// another architecture's is not beside beacon
	if _, err := b.Get(ctx, "arm64"); !errors.Is(err, ErrCollectorBinary) || !strings.Contains(err.Error(), "HTTPS") {
		t.Errorf("arm64 from an amd64 Beacon without a release: %v", err)
	}
	// what is beside beacon must be a program for the architecture
	for why, data := range map[string][]byte{"a script": []byte("#!/bin/sh\n"), "a program for arm64": elfProgram(elf.EM_AARCH64, "")} {
		if err := os.WriteFile(beside, data, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Get(ctx, "amd64"); !errors.Is(err, ErrCollectorBinary) {
			t.Errorf("%s beside beacon: %v", why, err)
		}
	}
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/sh", beside); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Get(ctx, "amd64"); !errors.Is(err, ErrCollectorBinary) || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a link beside beacon: %v", err)
	}
	for _, arch := range []string{"riscv64", "386", ""} {
		if _, err := b.Get(ctx, arch); !errors.Is(err, ErrCollectorBinary) {
			t.Errorf("architecture %q: %v", arch, err)
		}
	}
	// a build that is no release has none to download
	dev := &CollectorBinaries{OS: "darwin", Arch: "arm64", Version: "dev"}
	if _, err := dev.Get(ctx, "amd64"); !errors.Is(err, ErrCollectorBinary) || !strings.Contains(err.Error(), "no release") {
		t.Errorf("a build that is no release: %v", err)
	}
}

func TestCollectorBinaryFromTheRelease(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	arm := elfProgram(elf.EM_AARCH64, "arm64")
	good := archive(t, map[string][]byte{"beacon-probe_1.2.3_linux_arm64/README.md": []byte("hello"), "beacon-probe_1.2.3_linux_arm64/beacon-probe": arm})
	files := map[string][]byte{}
	var asked atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.URL.Path == "/away/v1.2.3/SHA256SUMS" {
			http.Redirect(w, r, "http://127.0.0.1:1/SHA256SUMS", http.StatusFound)
			return
		}
		data, ok := files[strings.TrimPrefix(r.URL.Path, "/dl/v1.2.3/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	get := func() (*CollectorBinary, error) {
		return (&CollectorBinaries{OS: "linux", Arch: "amd64", Version: "v1.2.3", Releases: srv.URL + "/dl/", Client: srv.Client()}).Get(ctx, "arm64")
	}
	name := "beacon-probe_1.2.3_linux_arm64.tar.gz"

	if _, err := get(); !errors.Is(err, ErrCollectorBinary) {
		t.Errorf("a release without SHA256SUMS: %v", err)
	}
	files["SHA256SUMS"] = []byte(sumOf(good) + "  beacon-probe_1.2.3_linux_amd64.tar.gz\n")
	files[name] = good
	if _, err := get(); err == nil || !strings.Contains(err.Error(), "does not list") {
		t.Errorf("an archive the sums do not list: %v", err)
	}
	files["SHA256SUMS"] = []byte(sumOf([]byte("another")) + "  " + name + "\n")
	if _, err := get(); err == nil || !strings.Contains(err.Error(), "does not match the release's SHA256SUMS") {
		t.Fatalf("an archive that is not what the sums say: %v", err)
	}
	files["SHA256SUMS"] = []byte(sumOf(good) + "  beacon_1.2.3_linux_arm64.tar.gz\n" + strings.ToUpper(sumOf(good)) + " *" + name + "\n")
	bin, err := get()
	if err != nil || bin.Arch != "arm64" || bin.Version != "1.2.3" || bin.SHA256 != sumOf(arm) || !bytes.Equal(bin.Data, arm) || !strings.HasPrefix(bin.Source, "https://") {
		t.Fatalf("the release's binary: %+v %v", bin, err)
	}

	// kept for the next machine
	b := &CollectorBinaries{OS: "linux", Arch: "amd64", Version: "1.2.3", Releases: srv.URL + "/dl", Client: srv.Client()}
	if _, err := b.Get(ctx, "arm64"); err != nil {
		t.Fatal(err)
	}
	before := asked.Load()
	if _, err := b.Get(ctx, "arm64"); err != nil || asked.Load() != before {
		t.Errorf("the second machine downloaded again: %v, %d requests", err, asked.Load()-before)
	}

	// what the archive holds must be the program, for the architecture
	for why, packed := range map[string][]byte{
		"an archive without beacon-probe": archive(t, map[string][]byte{"beacon": arm}),
		"a program for amd64":             archive(t, map[string][]byte{"beacon-probe": elfProgram(elf.EM_X86_64, "")}),
		"no archive":                      []byte("<html>"),
	} {
		files[name] = packed
		files["SHA256SUMS"] = []byte(sumOf(packed) + "  " + name + "\n")
		if _, err := get(); !errors.Is(err, ErrCollectorBinary) {
			t.Errorf("%s: %v", why, err)
		}
	}

	// HTTPS only, redirects too
	plain := &CollectorBinaries{OS: "linux", Arch: "amd64", Version: "1.2.3", Releases: strings.Replace(srv.URL, "https://", "http://", 1) + "/dl", Client: srv.Client()}
	if _, err := plain.Get(ctx, "arm64"); err == nil || !strings.Contains(err.Error(), "HTTPS only") {
		t.Errorf("releases over HTTP: %v", err)
	}
	strict := srv.Client()
	strict.CheckRedirect = nil
	away := &CollectorBinaries{OS: "linux", Arch: "amd64", Version: "1.2.3", Releases: srv.URL + "/away"}
	away.Client = nil
	if _, err := away.Get(ctx, "arm64"); !errors.Is(err, ErrCollectorBinary) { // the default client does not know the test's certificate either
		t.Errorf("a release redirected away: %v", err)
	}
	c := *strict
	c.CheckRedirect = (&CollectorBinaries{}).redirects()
	away.Client = &c
	if _, err := away.Get(ctx, "arm64"); err == nil || !strings.Contains(err.Error(), "redirected away from HTTPS") {
		t.Errorf("a release redirected to HTTP: %v", err)
	}
}
