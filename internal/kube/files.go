package kube

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6455's handshake answers with SHA-1
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The file manager of a pod's container: the console browses a container's files, downloads one and
// uploads one, as the machines' file manager does over SFTP. A container speaks no SFTP, so Beacon runs a
// command in it over exec, as kubectl cp runs tar there: sh lists a directory (with stat, or ls without
// it), cat reads a file and head writes one. Each is a request of its own that takes the proxy's way
// (kubernetes:access, an access rule that selects the cluster, the pause switch, the credential Beacon
// keeps, the cluster's own RBAC) and is recorded as kubectl's exec is: an audit entry for the request, a
// session in the pod (kube_exec) with its command, its errors and its exit status, a command record, and
// a file transfer for each file moved. The recording keeps a listing as it came, and of a file only how
// much passed, with a marker, as an SFTP session keeps none of it. Nothing needs stdin closed, so a
// cluster that speaks only v4.channel.k8s.io serves it too. A container without sh (a distroless or
// scratch image) cannot be browsed this way, and ErrNoShell says so.

var (
	// ErrNoShell is a container without sh, or without a command the file manager runs with it.
	ErrNoShell = errors.New("the container has no shell (sh), or not the commands Beacon's file manager runs in it (stat or ls, cat, head), as kubectl cp needs tar there; use kubectl debug to add an ephemeral container with them")
	// ErrFileFailed is a command in the container that failed: the container's own words follow.
	ErrFileFailed = errors.New("the command in the container failed")
)

// Container is a container of a pod in a cluster: Container empty is the one the cluster picks (the
// pod's only one, or its default).
type Container struct {
	Cluster   string
	Namespace string
	Pod       string
	Container string
}

// PodListing is a directory of a container: its path, as the container resolves it, and its entries,
// directories first; More says it holds more than maxPodListing. Session is the session that read it.
type PodListing struct {
	Cluster   string              `json:"cluster"`
	Namespace string              `json:"namespace"`
	Pod       string              `json:"pod"`
	Container string              `json:"container,omitempty"`
	Path      string              `json:"path"`
	Entries   []sshgate.FileEntry `json:"entries"`
	More      bool                `json:"more,omitempty"`
	Session   string              `json:"session"`
}

const (
	maxPodListing  = 10000   // entries a listing shows
	maxListingOut  = 4 << 20 // what a listing reads of the command's output
	maxErrText     = 4 << 10 // what an error keeps of the command's standard error
	listingTimeout = 2 * time.Minute
	// MaxPodUpload is the largest file the file manager writes to a container.
	MaxPodUpload = 1 << 30
	// fileManagerAgent is the user agent of the file manager's requests, in their record.
	fileManagerAgent = "beacon-file-manager"
)

// The commands the file manager runs, each as sh -c SCRIPT beacon ARGS…: what kubectl cp asks of a
// container (a shell and its tools), with exit statuses of their own for what Beacon answers (3: no such
// file or directory; 4: not a regular file, or not a directory). A listing says how it read the
// directory (stat, or ls without it) before the entries.
const (
	listScript  = `cd -- "$1" 2>/dev/null || { if [ -e "$1" ]; then echo "$1: not a directory, or not readable" >&2; exit 4; fi; echo "$1: no such directory" >&2; exit 3; }; pwd -P; if command -v stat >/dev/null 2>&1; then echo stat; stat -c '%f %s %Y %n' -- * .[!.]* ..?* 2>/dev/null; else echo ls; ls -1Ap; fi; exit 0`
	readScript  = `[ -e "$1" ] || { echo "$1: no such file" >&2; exit 3; }; [ -f "$1" ] || { echo "$1: not a regular file" >&2; exit 4; }; exec cat -- "$1"`
	writeScript = `if [ -d "$2" ]; then echo "$2: a directory" >&2; exit 4; fi; head -c "$1" > "$2"`
)

var (
	dnsLabel     = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	dnsSubdomain = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
)

// check checks the container's names as Kubernetes has them, and a path: none (the container's working
// directory, for a listing) or absolute, without control characters.
func (t Container) check(p string, file bool) error {
	switch {
	case !store.ClusterName.MatchString(t.Cluster):
		return fmt.Errorf("%w: no cluster called %s", ErrNoCluster, t.Cluster)
	case !dnsLabel.MatchString(t.Namespace):
		return fmt.Errorf("%w: %q is not a namespace's name", ErrBadInput, t.Namespace)
	case !dnsSubdomain.MatchString(t.Pod):
		return fmt.Errorf("%w: %q is not a pod's name", ErrBadInput, t.Pod)
	case t.Container != "" && !dnsLabel.MatchString(t.Container):
		return fmt.Errorf("%w: %q is not a container's name", ErrBadInput, t.Container)
	case len(p) > 4096 || strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("%w: a path is at most 4096 characters, without control characters", ErrBadInput)
	case file && (!path.IsAbs(p) || strings.HasSuffix(p, "/")):
		return fmt.Errorf("%w: give the file's absolute path", ErrBadInput)
	case !file && p != "" && !path.IsAbs(p):
		return fmt.Errorf("%w: give the directory's absolute path, or none for the container's working directory", ErrBadInput)
	}
	return nil
}

// Problem is the HTTP status and the stable code of an error of the file manager that is Beacon's
// refusal (as the proxy's: kube.paused, kube.forbidden…), the cluster's (kube.exec_refused) or what the
// container said (kube.no_shell, kube.file_failed); false for any other.
func Problem(err error) (int, string, bool) {
	var f *refusal
	switch {
	case errors.As(err, &f):
		return f.status, f.code, true
	case errors.Is(err, ErrNoShell):
		return http.StatusUnprocessableEntity, "kube.no_shell", true
	case errors.Is(err, ErrFileFailed):
		return http.StatusUnprocessableEntity, "kube.file_failed", true
	}
	return 0, "", false
}

// ListPodFiles lists a directory of container t for who (p, as it resolved): dir empty is the container's
// working directory.
func (s *Service) ListPodFiles(ctx context.Context, who sshgate.Actor, p store.Principal, t Container, dir string) (PodListing, error) {
	if err := t.check(dir, false); err != nil {
		return PodListing{}, err
	}
	if dir == "" {
		dir = "."
	}
	ctx, cancel := context.WithTimeout(ctx, listingTimeout)
	defer cancel()
	var out []byte
	more := false
	x := podExec{words: []string{"sh", "-c", listScript, "beacon", dir}, keep: true, stdout: func(b []byte) error {
		if len(out)+len(b) > maxListingOut {
			more = true
			return errEnough
		}
		out = append(out, b...)
		return nil
	}}
	id, res, err := s.runIn(ctx, who, p, t, x)
	if err != nil {
		return PodListing{}, err
	}
	if err := res.problem(); err != nil && (!more || !errors.Is(err, errEnough)) {
		return PodListing{}, err
	}
	l := PodListing{Cluster: t.Cluster, Namespace: t.Namespace, Pod: t.Pod, Container: t.Container, Session: id}
	l.Path, l.Entries = parseListing(out)
	if len(l.Entries) > maxPodListing {
		l.Entries, more = l.Entries[:maxPodListing], true
	}
	l.More = more
	return l, nil
}

// parseListing reads listScript's output: the directory, then how it was read (stat or ls), then an
// entry a line. A line it cannot read (a name with a line break in it) is passed over.
func parseListing(out []byte) (string, []sshgate.FileEntry) {
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		return strings.TrimSpace(string(out)), []sshgate.FileEntry{}
	}
	dir, how := lines[0], lines[1]
	entries := []sshgate.FileEntry{}
	for _, line := range lines[2:] {
		if line == "" {
			continue
		}
		if how != "stat" { // ls -1Ap: a directory's name ends in a slash
			name, isDir := strings.CutSuffix(line, "/")
			typ := "file"
			if isDir {
				typ = "dir"
			}
			entries = append(entries, sshgate.FileEntry{Name: name, Type: typ})
			continue
		}
		f := strings.SplitN(line, " ", 4)
		if len(f) != 4 {
			continue
		}
		perm, err1 := strconv.ParseUint(f[0], 16, 32)
		size, err2 := strconv.ParseInt(f[1], 10, 64)
		mtime, err3 := strconv.ParseInt(f[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || f[3] == "." || f[3] == ".." || strings.Contains(f[3], "/") {
			continue
		}
		mode, typ := sshgate.FileMode(uint32(perm))
		e := sshgate.FileEntry{Name: f[3], Type: typ, Size: size, Mode: mode}
		if mtime > 0 {
			e.Modified = time.Unix(mtime, 0).UTC()
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b sshgate.FileEntry) int {
		if (a.Type == "dir") != (b.Type == "dir") {
			if a.Type == "dir" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return dir, entries
}

// DownloadPodFile writes a file of container t to w for who, once start has been called: as the first
// byte comes, or when an empty file ends. An error before start is the caller's to answer; one after it
// leaves w with part of the file. The download is a file transfer on record.
func (s *Service) DownloadPodFile(ctx context.Context, who sshgate.Actor, p store.Principal, t Container, file string, start func(), w io.Writer) error {
	if err := t.check(file, true); err != nil {
		return err
	}
	started := false
	x := podExec{words: []string{"sh", "-c", readScript, "beacon", file}, stdout: func(b []byte) error {
		if !started {
			started = true
			start()
		}
		_, err := w.Write(b)
		return err
	}}
	x.done = func(k *sshgate.KubeSession, r execResult) {
		k.Transfer(store.TransferRecord{Operation: store.TransferDownload, Path: file, Size: r.out}, r.problem())
	}
	_, res, err := s.runIn(ctx, who, p, t, x)
	if err != nil {
		return err
	}
	if err := res.problem(); err != nil {
		return err
	}
	if !started {
		start()
	}
	return nil
}

// UploadPodFile writes size bytes of r to a file of container t for who, replacing it, and reports how
// many went. The upload is a file transfer on record, with the SHA-256 of what was written.
func (s *Service) UploadPodFile(ctx context.Context, who sshgate.Actor, p store.Principal, t Container, file string, size int64, r io.Reader) (int64, error) {
	if err := t.check(file, true); err != nil {
		return 0, err
	}
	if size < 0 || size > MaxPodUpload {
		return 0, fmt.Errorf("%w: an upload gives its length (Content-Length), at most %d MiB", ErrBadInput, MaxPodUpload>>20)
	}
	h := sha256.New()
	x := podExec{words: []string{"sh", "-c", writeScript, "beacon", strconv.FormatInt(size, 10), file},
		stdin: io.TeeReader(&exactly{r: r, left: size}, h)}
	x.done = func(k *sshgate.KubeSession, res execResult) {
		rec := store.TransferRecord{Operation: store.TransferUpload, Path: file, Size: res.in}
		err := res.problem()
		if err == nil && res.in == size {
			rec.SHA256After = hex.EncodeToString(h.Sum(nil))
		}
		k.Transfer(rec, err)
	}
	_, res, err := s.runIn(ctx, who, p, t, x)
	if err != nil {
		return 0, err
	}
	if err := res.problem(); err != nil {
		return res.in, err
	}
	if res.in != size {
		return res.in, fmt.Errorf("%w: %d of %d bytes reached the container", ErrFileFailed, res.in, size)
	}
	return res.in, nil
}

// exactly reads left bytes of r, no more, and fails if r ends before them: head in the container waits
// for all it was told of, so a shorter upload must end the command rather than leave it waiting.
type exactly struct {
	r    io.Reader
	left int64
}

func (e *exactly) Read(p []byte) (int, error) {
	if e.left <= 0 {
		return 0, io.EOF
	}
	n, err := e.r.Read(p[:min(int64(len(p)), e.left)])
	e.left -= int64(n)
	if errors.Is(err, io.EOF) && e.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// ---- running a command in a container

// podExec is a command the file manager runs: its words; what goes to its standard input (nil: none);
// what takes its standard output, which the recording keeps (keep: a listing's) or only counts (a
// file's); and done, which files what it moved before its session ends.
type podExec struct {
	words  []string
	stdin  io.Reader
	stdout func([]byte) error
	keep   bool
	done   func(*sshgate.KubeSession, execResult)
}

// execResult is what a command came to: its exit status, or why it did not run (failure, the cluster's
// word); the start of its standard error; what went in and out; and err, a failure of the stream itself
// (the standard output's taker, the standard input's source, the recording, Beacon closing it).
type execResult struct {
	exit    *int
	failure string
	stderr  string
	in, out int64
	err     error
}

// errEnough stops a listing that read all it shows.
var errEnough = errors.New("enough")

// problem says what went wrong, as the file manager answers it; nil when the command succeeded.
func (r execResult) problem() error {
	text := strings.TrimSpace(r.stderr)
	switch {
	case r.err != nil:
		return r.err
	case r.exit == nil && noShell(r.failure):
		return fmt.Errorf("%w (%s)", ErrNoShell, clip(r.failure, 300))
	case r.exit == nil && r.failure != "":
		return fmt.Errorf("%w: %s", ErrFileFailed, clip(r.failure, 300))
	case r.exit == nil:
		return fmt.Errorf("%w: it ended without an exit status", ErrFileFailed)
	case *r.exit == 0:
		return nil
	case *r.exit == 3:
		return fmt.Errorf("%w: %s", sshgate.ErrNoFile, clip(text, 300))
	case *r.exit == 4:
		return fmt.Errorf("%w: %s", sshgate.ErrNotRegular, clip(text, 300))
	case *r.exit == 126 || *r.exit == 127: // the shell found no stat, cat or head
		return fmt.Errorf("%w (%s)", ErrNoShell, clip(text, 300))
	case text == "":
		return fmt.Errorf("%w with exit status %d", ErrFileFailed, *r.exit)
	}
	return fmt.Errorf("%w: %s", ErrFileFailed, clip(text, 300))
}

// noShell reports whether the cluster's word on a command that did not run says the container has no sh.
func noShell(failure string) bool {
	f := strings.ToLower(failure)
	return strings.Contains(f, "executable file not found") || strings.Contains(f, `"sh"`) && strings.Contains(f, "no such file")
}

// runIn runs x in container t for who, as an exec through the proxy: checked as kubectl's exec is,
// recorded as one, and audited. It answers the session's id and what the command came to; an error is
// one before it ran (a refusal, the cluster's, or a session that cannot be recorded).
func (s *Service) runIn(ctx context.Context, who sshgate.Actor, p store.Principal, t Container, x podExec) (string, execResult, error) {
	if s == nil || s.d.Gate == nil {
		return "", execResult{}, &refusal{http.StatusServiceUnavailable, "ServiceUnavailable", "kube.unavailable",
			"the Kubernetes proxy records through the SSH channel, which is off on this Beacon"}
	}
	q := url.Values{"command": x.words, "stdout": {"true"}, "stderr": {"true"}}
	if x.stdin != nil {
		q.Set("stdin", "true")
	}
	if t.Container != "" {
		q.Set("container", t.Container)
	}
	execPath := "/api/v1/namespaces/" + t.Namespace + "/pods/" + t.Pod + "/exec"
	c := &call{s: s, door: door{console: true}, who: who, p: p, req: ParseRequest(http.MethodGet, execPath, q), start: s.now()}
	c.rec = store.KubeRequest{Cluster: t.Cluster, Method: http.MethodGet, Path: execPath + "?" + q.Encode(), Run: who.Run, Reason: who.Reason,
		UserAgent: fileManagerAgent}
	c.fill()
	if f := c.admit(t.Cluster, ""); f != nil {
		c.rec.Status, c.rec.Refused = f.status, f.code
		c.audit(store.KubeRequestAction)
		return "", execResult{}, f
	}
	c.ctx, c.cancel = context.WithCancel(ctx)
	defer c.cancel()
	registration := c.cluster.Registration
	c.untrack = s.d.Gate.TrackKube(c.cancel, who, func() bool { return s.still(who, t.Cluster, registration, "") })
	defer c.untrack()
	shut := &closer{}
	stop := context.AfterFunc(c.ctx, shut.close) // the pause switch, Recheck, the caller going
	defer stop()
	defer shut.close()

	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	r := &http.Request{Method: http.MethodGet, URL: &url.URL{RawQuery: q.Encode()}, Header: http.Header{}}
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Sec-WebSocket-Key", key)
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Protocol", "v5.channel.k8s.io, v4.channel.k8s.io")
	r.Header.Set("User-Agent", fileManagerAgent)
	backend, br, resp, err := c.dialUpgrade(r, execPath, shut)
	if err != nil {
		c.rec.Status, c.rec.Error = http.StatusBadGateway, clip(errorText(err), 300)
		c.audit(store.KubeRequestAction)
		return "", execResult{}, &refusal{http.StatusBadGateway, "ServiceUnavailable", "kube.unreachable", "cluster " + t.Cluster + " cannot be reached: " + c.rec.Error}
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		c.rec.Status = resp.StatusCode
		c.audit(store.KubeRequestAction)
		return "", execResult{}, clusterRefusal(resp.StatusCode, b)
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 §4.2.2
	protocol := strings.ToLower(resp.Header.Get("Sec-WebSocket-Protocol"))
	if resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) || strings.Contains(protocol, "base64") {
		c.rec.Status, c.rec.Refused = http.StatusBadGateway, "kube.upgrade"
		c.audit(store.KubeRequestAction)
		return "", execResult{}, &refusal{http.StatusBadGateway, "ServiceUnavailable", "kube.upgrade",
			"cluster " + t.Cluster + " answered the exec with a WebSocket Beacon does not speak (" + protocol + ")"}
	}
	target := sshgate.KubeTarget{Cluster: t.Cluster, Namespace: t.Namespace, Pod: t.Pod, Container: t.Container,
		Kind: sshgate.KindKubeExec, Command: quoteWords(x.words)}
	sess, err := s.d.Gate.OpenKubeSession(who, target, shut.close)
	if err != nil {
		c.rec.Status, c.rec.Refused = http.StatusServiceUnavailable, "ssh.evidence_unavailable"
		c.audit(store.KubeRequestAction)
		return "", execResult{}, &refusal{http.StatusServiceUnavailable, "ServiceUnavailable", "ssh.evidence_unavailable",
			"the session cannot be recorded, so the command is not run: " + err.Error()}
	}
	c.rec.Session, c.rec.Status = sess.ID(), http.StatusSwitchingProtocols
	res := exchange(sess, x, protocol, backend, br, shut)
	if c.ctx.Err() != nil && ctx.Err() == nil && res.exit == nil {
		res.err = forbidden("kube.closed", "Beacon closed the command: access to the cluster ended, a person ended the session, or access through Beacon was paused")
	}
	if x.done != nil {
		x.done(sess, res)
	}
	rec := sess.Finish(res.exit)
	c.rec.BytesIn, c.rec.BytesOut = rec.BytesIn, rec.BytesOut
	c.audit(store.KubeRequestAction)
	return sess.ID(), res, nil
}

// clusterRefusal is the cluster's refusal of an exec (its RBAC, no such pod or container, a container
// that is not running), with its own message; a status of the cluster's own failing is a bad gateway.
func clusterRefusal(status int, body []byte) *refusal {
	var st struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &st) == nil && st.Message != "" {
		msg = st.Message
	}
	if status < 400 || status >= 500 {
		status = http.StatusBadGateway
	}
	return &refusal{status, "BadRequest", "kube.exec_refused", "the cluster did not run the command in the container: " + clip(msg, 300)}
}

// exchange sends x's standard input to the container and reads what the command sends back until its
// exit status comes, the connection ends or a taker stops it, recording it in sess as it passes.
func exchange(sess *sshgate.KubeSession, x podExec, protocol string, conn net.Conn, br *bufio.Reader, shut *closer) execResult {
	var wmu sync.Mutex
	send := func(op byte, p []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		return writeClientFrame(conn, op, p)
	}
	var res execResult
	var wg sync.WaitGroup
	var in int64
	var inErr error
	if x.stdin != nil {
		wg.Go(func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := x.stdin.Read(buf[1:])
				if n > 0 {
					buf[0] = chanStdin
					if send(0x2, buf[:n+1]) != nil {
						return
					}
					sess.Traffic(int64(n), 0)
					in += int64(n)
				}
				if errors.Is(err, io.EOF) {
					return // head counts what it takes: stdin need not close
				}
				if err != nil {
					inErr = err
					shut.close()
					return
				}
			}
		})
	}
	stopWith := func(err error) {
		if res.err == nil {
			res.err = err
		}
		shut.close()
	}
	var stderr []byte
	var op byte
	var msg []byte
	for res.err == nil {
		f, err := readFrame(br)
		if err != nil {
			break
		}
		if f.op >= 0x8 { // close, ping, pong
			if f.op == 0x9 {
				_ = send(0xa, f.payload)
			}
			if f.op == 0x8 {
				break
			}
			continue
		}
		if f.op != 0 {
			op, msg = f.op, msg[:0]
		}
		msg = append(msg, f.payload...)
		if len(msg) > maxMessage {
			stopWith(fmt.Errorf("%w: a message from the cluster over %d bytes", ErrFileFailed, maxMessage))
			break
		}
		if !f.fin {
			continue
		}
		ch, data, ok := channelOf(protocol, op, msg)
		if !ok || len(data) == 0 {
			continue
		}
		switch ch {
		case chanStdout:
			res.out += int64(len(data))
			if x.keep {
				if !sess.Output(data, false) {
					stopWith(fmt.Errorf("%w: the recording took no more", sshgate.ErrRecordingFailed))
					continue
				}
			} else {
				sess.Traffic(0, int64(len(data)))
			}
			if x.stdout != nil {
				if err := x.stdout(data); err != nil {
					stopWith(err)
				}
			}
		case chanStderr:
			if !sess.Output(data, true) {
				stopWith(fmt.Errorf("%w: the recording took no more", sshgate.ErrRecordingFailed))
				continue
			}
			if room := maxErrText - len(stderr); room > 0 {
				stderr = append(stderr, data[:min(room, len(data))]...)
			}
		case chanError:
			res.exit, res.failure = exitOf(data)
			if res.exit == nil && res.failure == "" {
				res.failure = "the cluster gave no exit status"
			}
			if text := res.failure; text != "" {
				_ = sess.Output([]byte(text+"\n"), true)
			}
			_ = send(0x8, []byte{0x03, 0xe8})
			shut.close()
		}
		if ch == chanError {
			break
		}
	}
	shut.close()
	wg.Wait()
	res.in, res.stderr = in, string(stderr)
	if inErr != nil && res.err == nil {
		res.err = fmt.Errorf("%w: the upload stopped after %d bytes: %v", ErrFileFailed, in, inErr) //nolint:errorlint // the reader's error is the detail
	}
	return res
}

// writeClientFrame writes one whole WebSocket frame as a client does, masked.
func writeClientFrame(w io.Writer, op byte, payload []byte) error {
	var hdr [14]byte
	hdr[0] = 0x80 | op
	n, hl := len(payload), 2
	switch {
	case n < 126:
		hdr[1] = 0x80 | byte(n)
	case n < 1<<16:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(n))
		hl = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(n))
		hl = 10
	}
	key := hdr[hl : hl+4]
	_, _ = rand.Read(key)
	hl += 4
	b := make([]byte, hl+n)
	copy(b, hdr[:hl])
	for i, c := range payload {
		b[hl+i] = c ^ key[i%4]
	}
	_, err := w.Write(b)
	return err
}
