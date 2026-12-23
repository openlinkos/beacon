//go:build !windows

package main

import (
	"bytes"
	"crypto/ed25519"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
)

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// freeAddr is an address of this host nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// hangingMachine is a machine whose commands print a line and never end. It returns its address.
func hangingMachine(t *testing.T) string {
	t.Helper()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(newSigner(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					ch, creqs, err := nch.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range creqs {
							_ = r.Reply(true, nil)
							if r.Type == "exec" {
								_, _ = ch.Write([]byte("it-runs\n"))
							}
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// TestServeFilesOpenSessions: a session open when Beacon is stopped is on record with its end once it has
// exited, its recording sealed; and one a killed Beacon left open is ended by the next start.
func TestServeFilesOpenSessions(t *testing.T) {
	hold := make(chan os.Signal, 16)
	signal.Notify(hold, syscall.SIGTERM)
	defer signal.Stop(hold)
	data := filepath.Join(t.TempDir(), "data")
	t.Setenv("BEACON_DATA_DIR", data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1")
	t.Setenv("BEACON_BUILTIN_PROBE", "off")
	listen, sshListen, key := freeAddr(t), freeAddr(t), newSigner(t)
	cli := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String() + errb.String()
	}
	serve := func() (stop func()) {
		var logs syncBuffer
		done := make(chan int, 1)
		go func() {
			done <- run([]string{"serve", "-data-dir", data, "-listen", listen, "-gateway-listen", "127.0.0.1:0", "-ssh-listen", sshListen}, &logs, &logs)
		}()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if resp, err := http.Get("http://" + listen + "/livez"); err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("the service did not start:\n%s", logs.String())
			}
		}
		return func() {
			t.Helper()
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
			select {
			case code := <-done:
				if code != 0 {
					t.Errorf("serve ended with %d:\n%s", code, logs.String())
				}
			case <-time.After(30 * time.Second):
				t.Fatal("serve did not stop on SIGTERM")
			}
		}
	}
	// session is the one session on record, changed by change when it is given.
	session := func(change func(*store.SessionRecord)) store.SessionRecord {
		t.Helper()
		st, err := store.Open(filepath.Join(data, "beacon.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		recs := st.Sessions(10, nil)
		if len(recs) != 1 {
			t.Fatalf("%d sessions on record", len(recs))
		}
		if change != nil {
			change(&recs[0])
			if err := st.PutSession(recs[0]); err != nil {
				t.Fatal(err)
			}
		}
		return recs[0]
	}

	stop := serve()
	if code, out := cli("machine", "add", "box", hangingMachine(t), "-user", "ops"); code != 0 {
		t.Fatalf("machine add: %d %s", code, out)
	}
	if code, out := cli("token", "create", "runner", "-scopes", "status:read,machines:ssh", "-machines", "all",
		"-ssh-key", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))); code != 0 {
		t.Fatalf("token create: %d %s", code, out)
	}
	cl, err := ssh.Dial("tcp", sshListen, &ssh.ClientConfig{User: "box", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cl.Close() }()
	s, err := cl.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start("never-ends"); err != nil {
		t.Fatal(err)
	}
	recorded := func(suffix string) string {
		found, _ := filepath.Glob(filepath.Join(data, "recordings", "*", "*", "*", "*"+suffix))
		if len(found) != 1 {
			return ""
		}
		b, _ := os.ReadFile(found[0])
		return string(b)
	}
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(recorded(".cast..capture"), "it-runs"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the command did not start")
		}
	}
	stop()
	if r := session(nil); r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted || r.RecordingState != store.EvidenceComplete || !strings.Contains(recorded(".cast"), "it-runs") {
		t.Errorf("after the stop: %+v", r)
	}

	session(func(r *store.SessionRecord) { // as a killed Beacon leaves it
		r.Ended, r.Stopped, r.RecordingState, r.TranscriptState = time.Time{}, "", store.EvidenceCapturing, store.EvidenceCapturing
		file := filepath.Join(data, "recordings", filepath.FromSlash(r.Recording))
		if err := os.Rename(file+".cast", file+".cast..capture"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file + ".json"); err != nil {
			t.Fatal(err)
		}
	})
	stop = serve()
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(recorded(".cast"), "it-runs"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the next start did not seal the recording")
			break
		}
	}
	stop()
	if r := session(nil); r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted || r.RecordingState != store.EvidenceTruncated {
		t.Errorf("after the next start: %+v", r)
	}
}
