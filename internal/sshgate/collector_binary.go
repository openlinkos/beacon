package sshgate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/version"
)

// The collector Beacon installs on a machine is beacon-probe of Beacon's own version. Where the machine has
// the architecture Beacon itself runs on, it is the binary that stands beside beacon, as the image has it
// (/usr/local/bin/beacon-probe): read from its path, and known to the machine by its SHA-256. For the other
// architecture it is the release's archive, downloaded by Beacon over HTTPS and held to the release's
// SHA256SUMS before anything is taken out of it. Either way the machine checks the SHA-256 again on the copy
// only root can write, before it runs it.

// The architectures a collector is installed for, by what uname -m says.
var collectorArch = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}

// ErrCollectorBinary is a collector that Beacon could not get or could not trust: nothing is sent to a machine.
var ErrCollectorBinary = errors.New("the collector's binary is not available")

const (
	maxCollectorBinary = 64 << 20
	releaseWait        = 2 * time.Minute
)

// CollectorBinary is beacon-probe for one architecture: what it is, and where Beacon has it from (image, or
// the release's address).
type CollectorBinary struct {
	Arch    string
	Version string
	SHA256  string
	Source  string
	Data    []byte
}

// CollectorBinaries gets beacon-probe for an architecture (amd64, arm64) and keeps it for the next machine.
type CollectorBinaries struct {
	// Beside is the binary beside beacon; empty: beacon-probe in the directory of the running program.
	Beside string
	// OS and Arch are what Beacon runs on; empty: runtime's.
	OS, Arch string
	// Version is the version to install; empty: version.Version.
	Version string
	// Releases is where the releases are downloaded from, without the version; empty: the project's on
	// GitHub. It is HTTPS, and so is every address it redirects to.
	Releases string
	// Client downloads; nil: one that follows redirects to HTTPS addresses only.
	Client *http.Client

	mu sync.Mutex
	by map[string]*CollectorBinary
}

func (b *CollectorBinaries) ver() string {
	if b.Version != "" {
		return b.Version
	}
	return version.Version
}

// Get returns beacon-probe for arch.
func (b *CollectorBinaries) Get(ctx context.Context, arch string) (*CollectorBinary, error) {
	if arch != "amd64" && arch != "arm64" {
		return nil, fmt.Errorf("%w: there is no collector for %s", ErrCollectorBinary, arch)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	goos, goarch := b.OS, b.Arch
	if goos == "" {
		goos, goarch = runtime.GOOS, runtime.GOARCH
	}
	var besideErr error
	if goos == "linux" && goarch == arch {
		bin, err := b.beside(arch)
		if err == nil {
			return bin, nil
		}
		besideErr = err
	}
	if c := b.by[arch]; c != nil && c.Source != "image" {
		return c, nil
	}
	bin, err := b.release(ctx, arch)
	if err != nil {
		if besideErr != nil {
			return nil, fmt.Errorf("%w for %s: %v; and %v", ErrCollectorBinary, arch, besideErr, err) //nolint:errorlint // one wrapped error is enough
		}
		return nil, fmt.Errorf("%w for %s: %v", ErrCollectorBinary, arch, err) //nolint:errorlint // one wrapped error is enough
	}
	if b.by == nil {
		b.by = map[string]*CollectorBinary{}
	}
	b.by[arch] = bin
	return bin, nil
}

// beside reads the binary beside beacon, each time: it is what a machine is sent, and it is hashed as it
// is read.
func (b *CollectorBinaries) beside(arch string) (*CollectorBinary, error) {
	p := b.Beside
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("where beacon runs from is not known: %w", err)
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return nil, fmt.Errorf("where beacon runs from is not known: %w", err)
		}
		p = filepath.Join(filepath.Dir(exe), "beacon-probe")
	}
	st, err := os.Lstat(p)
	switch {
	case err != nil:
		return nil, fmt.Errorf("no beacon-probe beside beacon (%s)", p)
	case !st.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file", p)
	case st.Size() > maxCollectorBinary:
		return nil, fmt.Errorf("%s is larger than %d MiB", p, maxCollectorBinary>>20)
	}
	data, err := os.ReadFile(p) //nolint:gosec // the binary beside the running program
	if err != nil {
		return nil, fmt.Errorf("%s could not be read: %w", p, err)
	}
	if err := checkELF(data, arch); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	sum := sha256.Sum256(data)
	return &CollectorBinary{Arch: arch, Version: b.ver(), SHA256: hex.EncodeToString(sum[:]), Source: "image", Data: data}, nil
}

// release downloads the release's archive for arch, holds it to the release's SHA256SUMS and takes
// beacon-probe out of it.
func (b *CollectorBinaries) release(ctx context.Context, arch string) (*CollectorBinary, error) {
	v := strings.TrimPrefix(b.ver(), "v")
	if v == "" || v[0] < '0' || v[0] > '9' {
		return nil, fmt.Errorf("this build of Beacon (%s) is no release, so there is none to download the collector from", b.ver())
	}
	base := strings.TrimSuffix(b.Releases, "/")
	if base == "" {
		base = version.Repo + "/releases/download"
	}
	if !strings.HasPrefix(base, "https://") {
		return nil, errors.New("releases are downloaded over HTTPS only")
	}
	base += "/v" + v
	archive := "beacon-probe_" + v + "_linux_" + arch + ".tar.gz"
	ctx, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()
	sums, err := b.fetch(ctx, base+"/SHA256SUMS", 1<<20)
	if err != nil {
		return nil, err
	}
	want := ""
	for line := range strings.SplitSeq(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == archive {
			want = strings.ToLower(f[0])
		}
	}
	if len(want) != 64 {
		return nil, fmt.Errorf("%s/SHA256SUMS does not list %s", base, archive)
	}
	packed, err := b.fetch(ctx, base+"/"+archive, maxCollectorBinary)
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(packed); hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("%s does not match the release's SHA256SUMS", archive)
	}
	data, err := untarProbe(packed)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	if err := checkELF(data, arch); err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	sum := sha256.Sum256(data)
	return &CollectorBinary{Arch: arch, Version: v, SHA256: hex.EncodeToString(sum[:]), Source: base + "/" + archive, Data: data}, nil
}

// redirects follows a download to HTTPS addresses only, five at most.
func (*CollectorBinaries) redirects() func(*http.Request, []*http.Request) error {
	return func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("a download was redirected away from HTTPS")
		}
		return nil
	}
}

func (b *CollectorBinaries) fetch(ctx context.Context, address string, limit int64) ([]byte, error) {
	c := b.Client
	if c == nil {
		c = &http.Client{CheckRedirect: b.redirects()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "beacon/"+version.Version)
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s could not be downloaded: %w", address, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s could not be downloaded: %s", address, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s could not be downloaded: %w", address, err)
	case int64(len(data)) > limit:
		return nil, fmt.Errorf("%s is larger than %d MiB", address, limit>>20)
	}
	return data, nil
}

// untarProbe takes the file beacon-probe out of a gzipped tar archive.
func untarProbe(packed []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("not a gzipped archive: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the archive has no beacon-probe")
		}
		if err != nil {
			return nil, fmt.Errorf("the archive could not be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg || filepath.Base(h.Name) != "beacon-probe" {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxCollectorBinary+1))
		switch {
		case err != nil:
			return nil, fmt.Errorf("the archive could not be read: %w", err)
		case len(data) > maxCollectorBinary:
			return nil, fmt.Errorf("beacon-probe in it is larger than %d MiB", maxCollectorBinary>>20)
		}
		return data, nil
	}
}

// checkELF refuses what is not a Linux program for arch.
func checkELF(data []byte, arch string) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return errors.New("not a Linux program (ELF)")
	}
	defer func() { _ = f.Close() }()
	want := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch]
	if f.Machine != want || f.Class != elf.ELFCLASS64 || f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN {
		return fmt.Errorf("not a program for linux/%s", arch)
	}
	return nil
}
