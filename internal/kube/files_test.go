package kube

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// files answers an exec in a container of pod files-1, old-1 or bare-1 in namespace default, as the
// file manager runs one: sh -c with listScript, readScript or writeScript, over files the fake cluster
// keeps in f.disk (a directory is a nil entry). files-1 speaks v5.channel.k8s.io and has stat; old-1
// speaks v4.channel.k8s.io only, which cannot close stdin, and has no stat (ls answers); bare-1 has no
// shell at all, as a distroless image.
func (f *fakeAPI) files(w http.ResponseWriter, r *http.Request) {
	pod := r.PathValue("pod")
	proto := "v5.channel.k8s.io"
	if pod == "old-1" {
		proto = "v4.channel.k8s.io"
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), proto) || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeJSONBody(w, http.StatusBadRequest, map[string]any{"kind": "Status", "status": "Failure", "message": "websocket only", "code": 400})
		return
	}
	if pod != "files-1" && pod != "old-1" && pod != "bare-1" {
		writeJSONBody(w, http.StatusNotFound, map[string]any{"kind": "Status", "status": "Failure", "message": `pods "` + pod + `" not found`, "code": 404})
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Protocol: %s\r\n\r\n",
		base64.StdEncoding.EncodeToString(sum[:]), proto)
	out := func(ch byte, s string) { _ = writeWSFrame(conn, 0x2, append([]byte{ch}, s...), false) }
	end := func(code int) {
		st := `{"metadata":{},"status":"Success"}`
		if code != 0 {
			st = fmt.Sprintf(`{"metadata":{},"status":"Failure","message":"command terminated with non-zero exit code: exit status %d","reason":"NonZeroExitCode","details":{"causes":[{"reason":"ExitCode","message":"%d"}]}}`, code, code)
		}
		out(chanError, st)
		_ = writeWSFrame(conn, 0x8, []byte{0x03, 0xe8}, false)
	}
	if pod == "bare-1" {
		out(chanError, `{"metadata":{},"status":"Failure","message":"failed to exec in container: failed to start exec \"0a1b\": OCI runtime exec failed: exec failed: unable to start container process: exec: \"sh\": executable file not found in $PATH: unknown","reason":"InternalError","code":500}`)
		return
	}
	cmd := r.URL.Query()["command"]
	if len(cmd) < 5 || cmd[0] != "sh" || cmd[1] != "-c" || cmd[3] != "beacon" {
		out(chanStderr, "unexpected command")
		end(2)
		return
	}
	f.mu.Lock()
	if f.disk == nil {
		f.disk = map[string][]byte{"/": nil, "/app": nil, "/app/conf": nil, "/etc": nil, "/app/hello.txt": []byte("hello from the pod\n"),
			"/app/.env": []byte("TOKEN=pod-file-content\n"), "/app/conf/app.yaml": []byte("a: 1\n"), "/app/denied": []byte("x")}
	}
	f.mu.Unlock()
	entry := func(p string) ([]byte, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		v, ok := f.disk[p]
		return v, ok
	}
	switch cmd[2] {
	case listScript:
		dir := cmd[4]
		if dir == "." {
			dir = "/app"
		}
		v, ok := entry(dir)
		switch {
		case !ok:
			out(chanStderr, dir+": no such directory\n")
			end(3)
			return
		case v != nil:
			out(chanStderr, dir+": not a directory, or not readable\n")
			end(4)
			return
		}
		var b strings.Builder
		b.WriteString(dir + "\n")
		if pod == "old-1" {
			b.WriteString("ls\n")
		} else {
			b.WriteString("stat\n")
		}
		f.mu.Lock()
		var names []string
		for p := range f.disk {
			if p != dir && path.Dir(p) == dir {
				names = append(names, p)
			}
		}
		slices.Sort(names)
		for _, p := range names {
			v, name := f.disk[p], path.Base(p)
			switch {
			case pod == "old-1" && v == nil:
				b.WriteString(name + "/\n")
			case pod == "old-1":
				b.WriteString(name + "\n")
			case v == nil:
				fmt.Fprintf(&b, "41ed 4096 1700000000 %s\n", name)
			default:
				fmt.Fprintf(&b, "81a4 %d 1700000000 %s\n", len(v), name)
			}
		}
		f.mu.Unlock()
		s := b.String()
		out(chanStdout, s[:len(s)/2]) // in two messages, as a long output comes
		out(chanStdout, s[len(s)/2:])
		end(0)
	case readScript:
		file := cmd[4]
		v, ok := entry(file)
		switch {
		case !ok:
			out(chanStderr, file+": no such file\n")
			end(3)
		case v == nil:
			out(chanStderr, file+": not a regular file\n")
			end(4)
		case file == "/app/denied":
			out(chanStderr, "cat: can't open '/app/denied': Permission denied\n")
			end(1)
		default:
			for len(v) > 0 {
				n := min(8, len(v))
				out(chanStdout, string(v[:n]))
				v = v[n:]
			}
			end(0)
		}
	case writeScript:
		n, _ := strconv.Atoi(cmd[4])
		file := cmd[5]
		if v, ok := entry(file); ok && v == nil {
			out(chanStderr, file+": a directory\n")
			end(4)
			return
		}
		if v, ok := entry(path.Dir(file)); !ok || v != nil {
			out(chanStderr, "sh: can't create "+file+": nonexistent directory\n")
			end(1)
			return
		}
		got := []byte{}
		for len(got) < n { // head -c N: it ends on the count, with stdin still open
			fr, err := readFrame(brw.Reader)
			if err != nil || fr.op == 0x8 {
				return
			}
			if len(fr.payload) > 0 && fr.payload[0] == chanStdin {
				got = append(got, fr.payload[1:]...)
			}
		}
		f.mu.Lock()
		f.disk[file] = got[:n]
		f.mu.Unlock()
		end(0)
	default:
		out(chanStderr, "unexpected script")
		end(2)
	}
}

// claude is olivia's agent, which a rule lets use prod, as the API resolves it.
func (e *env) claude(t *testing.T) (sshgate.Actor, store.Principal) {
	t.Helper()
	who := sshgate.Actor{Name: "olivia / claude", Via: "api", Key: "agent:claude"}
	p, ok := e.svc.principal(who)
	if !ok {
		t.Fatal("claude does not resolve")
	}
	return who, p
}

func (e *env) download(t *testing.T, who sshgate.Actor, p store.Principal, c Container, file string) (string, error) {
	t.Helper()
	var b bytes.Buffer
	started := false
	err := e.svc.DownloadPodFile(context.Background(), who, p, c, file, func() { started = true }, &b)
	if err == nil && !started {
		t.Fatal("a download that worked never started")
	}
	if err != nil && b.Len() > 0 {
		t.Fatalf("a download that failed wrote %q", b.String())
	}
	return b.String(), err
}

// TestPodFiles: the file manager lists a container's directory, downloads a file and uploads one, each by
// a command in the container through the proxy's checks with the credential Beacon keeps, each recorded
// as kubectl's exec is (a session in the pod, a command record, the request's audit entry) and each file
// moved as a file transfer; a recording keeps a listing, but not a file's content.
func TestPodFiles(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who, p := e.claude(t)
	app := Container{Cluster: "prod", Namespace: "default", Pod: "files-1", Container: "app"}
	ctx := context.Background()

	l, err := e.svc.ListPodFiles(ctx, who, p, app, "")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, f := range l.Entries {
		names = append(names, f.Name+":"+f.Type)
	}
	if l.Path != "/app" || l.Session == "" || strings.Join(names, " ") != "conf:dir .env:file denied:file hello.txt:file" {
		t.Fatalf("the listing: %+v", l)
	}
	if hello := l.Entries[3]; hello.Size != 19 || hello.Mode != "-rw-r--r--" || hello.Modified.Unix() != 1700000000 || l.Entries[0].Mode != "drwxr-xr-x" {
		t.Fatalf("an entry: %+v %+v", hello, l.Entries[0])
	}
	if h := e.api.last(); h.Get("Authorization") != "Bearer "+clusterToken || h.Get("User-Agent") != fileManagerAgent || h.Get("Sec-Websocket-Protocol") == "" {
		t.Fatalf("what the cluster got: %v", h)
	}

	if got, err := e.download(t, who, p, app, "/app/.env"); err != nil || got != "TOKEN=pod-file-content\n" {
		t.Fatalf("the download: %q %v", got, err)
	}
	n, err := e.svc.UploadPodFile(ctx, who, p, app, "/app/conf/new.txt", 13, strings.NewReader("fresh content"))
	if err != nil || n != 13 {
		t.Fatalf("the upload: %d %v", n, err)
	}
	if got, err := e.download(t, who, p, app, "/app/conf/new.txt"); err != nil || got != "fresh content" {
		t.Fatalf("the upload read back: %q %v", got, err)
	}
	if _, err := e.svc.UploadPodFile(ctx, who, p, app, "/app/empty", 0, strings.NewReader("")); err != nil {
		t.Fatalf("an empty file: %v", err)
	}
	if got, err := e.download(t, who, p, app, "/app/empty"); err != nil || got != "" {
		t.Fatalf("an empty file read back: %q %v", got, err)
	}

	// each a session in the pod, ended, with its command and exit status
	waitFor(t, func() bool {
		return len(e.st.Sessions(100, func(r store.SessionRecord) bool { return !r.Ended.IsZero() })) == 6
	})
	var download store.SessionRecord
	for _, r := range e.st.Sessions(100, nil) {
		if r.Kind != sshgate.KindKubeExec || r.Cluster != "prod" || r.Pod != "files-1" || r.Container != "app" || r.Via != "api" ||
			r.Exit == nil || *r.Exit != 0 || !strings.HasPrefix(r.Command, "sh -c ") {
			t.Fatalf("a session: %+v", r)
		}
		if strings.HasSuffix(r.Command, "beacon /app/.env") {
			download = r
		}
	}
	cast, err := os.ReadFile(filepath.Join(e.dir, download.Recording+".cast"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cast), "pod-file-content") || !strings.Contains(string(cast), "beacon: download /app/.env, 23 bytes") || download.BytesOut != 23 {
		t.Fatalf("the download's recording holds the file, or not its marker (%d bytes out):\n%s", download.BytesOut, cast)
	}
	// and each a command record of Beacon's own, which the list of what people ran leaves out
	waitFor(t, func() bool {
		c, _, _ := e.st.CommandRecords(store.RecordFilter{Limit: 100, Kind: store.KindBeacon})
		return len(c) == 6
	})
	if _, n, err := e.st.CommandRecords(store.RecordFilter{Exclude: sshgate.CommandsApart}); err != nil || n != 0 {
		t.Fatalf("the file manager's commands as the person's: %d %v", n, err)
	}
	transfers, _, err := e.st.TransferRecords(store.RecordFilter{Limit: 100})
	if err != nil || len(transfers) != 5 {
		t.Fatalf("file transfers: %+v %v", transfers, err)
	}
	sum := sha256.Sum256([]byte("fresh content"))
	var up *store.TransferRecord
	for i, x := range transfers {
		if x.Machine != "cluster:prod" || x.Account != "default/files-1/app" || x.Protocol != sshgate.KindKubeExec || x.Result != store.TransferOK || x.Actor != "olivia / claude" {
			t.Fatalf("a file transfer: %+v", x)
		}
		if x.Operation == store.TransferUpload && x.Path == "/app/conf/new.txt" {
			up = &transfers[i]
		}
	}
	if up == nil || up.Size != 13 || up.SHA256After != hex.EncodeToString(sum[:]) {
		t.Fatalf("the upload's transfer: %+v", up)
	}
	entries := e.kubeEntries(t, store.KubeRequestAction)
	if len(entries) != 6 {
		t.Fatalf("the requests' audit: %d", len(entries))
	}
	for _, a := range entries {
		if k := a.Kube; k.Subresource != "exec" || k.Status != http.StatusSwitchingProtocols || k.Session == "" || k.UserAgent != fileManagerAgent || a.Actor != "olivia / claude" {
			t.Fatalf("a request's audit: %+v", k)
		}
	}
	e.noCredential(t)
}

// TestPodFilesErrors: what the container says is answered with a code of its own, and Beacon's refusals
// as the proxy's: no access rule, the pause switch, a container without a shell.
func TestPodFilesErrors(t *testing.T) {
	t.Parallel()
	e := setup(t)
	who, p := e.claude(t)
	app := Container{Cluster: "prod", Namespace: "default", Pod: "files-1"}
	ctx := context.Background()
	code := func(err error) string {
		t.Helper()
		if _, c, ok := Problem(err); ok {
			return c
		}
		switch {
		case errors.Is(err, sshgate.ErrNoFile):
			return "file.not_found"
		case errors.Is(err, sshgate.ErrNotRegular):
			return "file.not_regular"
		case errors.Is(err, ErrBadInput):
			return "bad_input"
		}
		return fmt.Sprint(err)
	}
	if _, err := e.download(t, who, p, app, "/app/missing"); code(err) != "file.not_found" {
		t.Fatalf("a missing file: %v", err)
	}
	if _, err := e.download(t, who, p, app, "/app/conf"); code(err) != "file.not_regular" {
		t.Fatalf("a directory: %v", err)
	}
	if _, err := e.download(t, who, p, app, "/app/denied"); code(err) != "kube.file_failed" || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("a file the container may not read: %v", err)
	}
	if _, err := e.svc.ListPodFiles(ctx, who, p, app, "/app/hello.txt"); code(err) != "file.not_regular" {
		t.Fatalf("listing a file: %v", err)
	}
	if _, err := e.svc.UploadPodFile(ctx, who, p, app, "/nowhere/x", 1, strings.NewReader("x")); code(err) != "kube.file_failed" || !strings.Contains(err.Error(), "nonexistent directory") {
		t.Fatalf("an upload into a missing directory: %v", err)
	}
	if _, err := e.svc.UploadPodFile(ctx, who, p, app, "/app/short", 10, strings.NewReader("abc")); err == nil {
		t.Fatal("an upload shorter than it said it was worked")
	}
	for _, bad := range []string{"relative.txt", "/app/", "/app/a\nb"} {
		if _, err := e.download(t, who, p, app, bad); code(err) != "bad_input" {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if _, err := e.svc.ListPodFiles(ctx, who, p, Container{Cluster: "prod", Namespace: "default", Pod: "gone-1"}, ""); code(err) != "kube.exec_refused" || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("a pod that is not there: %v", err)
	}

	// a container without a shell says so
	bare := Container{Cluster: "prod", Namespace: "default", Pod: "bare-1"}
	_, err := e.svc.ListPodFiles(ctx, who, p, bare, "")
	if status, c, _ := Problem(err); c != "kube.no_shell" || status != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "kubectl debug") {
		t.Fatalf("no shell: %d %v", status, err)
	}

	// a cluster that speaks v4.channel.k8s.io only, whose container has no stat
	old := Container{Cluster: "prod", Namespace: "default", Pod: "old-1"}
	l, err := e.svc.ListPodFiles(ctx, who, p, old, "/app")
	if err != nil || len(l.Entries) != 4 || l.Entries[0].Name != "conf" || l.Entries[0].Type != "dir" || l.Entries[1].Type != "file" {
		t.Fatalf("listing with ls: %+v %v", l, err)
	}
	if n, err := e.svc.UploadPodFile(ctx, who, p, old, "/app/v4.txt", 5, strings.NewReader("v4 ok")); err != nil || n != 5 {
		t.Fatalf("an upload over v4: %d %v", n, err)
	}

	// no access rule: refused and audited, as kubectl would be
	oscar, _ := e.st.AccountPrincipal("oscar")
	if _, err := e.svc.ListPodFiles(ctx, sshgate.Actor{Name: "oscar", Via: "console", Key: oscar.Key()}, oscar, app, ""); code(err) != "kube.forbidden" {
		t.Fatalf("oscar: %v", err)
	}
	if got := e.kubeEntries(t, store.KubeRequestAction); got[0].Kube.Refused != "kube.forbidden" || got[0].Actor != "oscar" {
		t.Fatalf("the refusal's audit: %+v", got[0].Kube)
	}
	// the pause switch
	if err := e.g.SetPaused(ctx, host, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.download(t, who, p, app, "/app/hello.txt"); code(err) != "kube.paused" {
		t.Fatalf("paused: %v", err)
	}
}

// TestParseListing: stat's and ls's lines, with what cannot be read passed over.
func TestParseListing(t *testing.T) {
	t.Parallel()
	dir, got := parseListing([]byte("/srv\nstat\n41ed 4096 1700000000 b dir\n81a4 12 0 a.txt\na1ff 7 1700000000 link\nbad line\n81a4 x 1 n\n"))
	if dir != "/srv" || len(got) != 3 || got[0].Name != "b dir" || got[0].Type != "dir" || got[1].Name != "a.txt" || !got[1].Modified.IsZero() ||
		got[2].Type != "link" || got[2].Mode != "lrwxrwxrwx" {
		t.Fatalf("%s %+v", dir, got)
	}
	if dir, got := parseListing([]byte("/\n")); dir != "/" || len(got) != 0 {
		t.Fatalf("empty: %s %+v", dir, got)
	}
}
