//go:build !windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// hangingMachine is a machine whose commands print a line and never end. It returns its address.
func hangingMachine(t *testing.T) string {
	t.Helper()
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(testutil.Signer(t))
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
	h := newHost(t)
	t.Setenv("BEACON_BUILTIN_PROBE", "off")
	key := testutil.Signer(t)
	// session is the one session on record, changed by change when it is given.
	session := func(change func(*store.SessionRecord)) store.SessionRecord {
		t.Helper()
		st, err := store.Open(filepath.Join(h.data, "beacon.db"))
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

	serve := func() { h.start("-gateway-listen", "127.0.0.1:0", "-ssh-listen", "127.0.0.1:0") }
	serve()
	h.ok("machine", "add", "box", hangingMachine(t), "-user", "ops")
	h.ok("token", "create", "runner", "-scopes", "status:read,machines:ssh", "-machines", "all",
		"-ssh-key", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))))
	h.wait("the SSH channel is open", func() bool { return h.at("ssh-listen") != "" })
	cl, err := ssh.Dial("tcp", h.at("ssh-listen"), &ssh.ClientConfig{User: "box", Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 30 * time.Second})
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
		found, _ := filepath.Glob(filepath.Join(h.data, "recordings", "*", "*", "*", "*"+suffix))
		if len(found) != 1 {
			return ""
		}
		b, _ := os.ReadFile(found[0])
		return string(b)
	}
	h.wait("the command has said something", func() bool { return strings.Contains(recorded(".cast..capture"), "it-runs") })
	h.stop()
	if r := session(nil); r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted || r.RecordingState != store.EvidenceComplete || !strings.Contains(recorded(".cast"), "it-runs") {
		t.Errorf("after the stop: %+v", r)
	}

	session(func(r *store.SessionRecord) { // as a killed Beacon leaves it
		r.Ended, r.Stopped, r.RecordingState, r.TranscriptState = time.Time{}, "", store.EvidenceCapturing, store.EvidenceCapturing
		file := filepath.Join(h.data, "recordings", filepath.FromSlash(r.Recording))
		if err := os.Rename(file+".cast", file+".cast..capture"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file + ".json"); err != nil {
			t.Fatal(err)
		}
	})
	serve()
	h.wait("the next start has sealed the recording", func() bool { return strings.Contains(recorded(".cast"), "it-runs") })
	h.stop()
	if r := session(nil); r.Ended.IsZero() || r.Stopped != store.StoppedInterrupted || r.RecordingState != store.EvidenceTruncated {
		t.Errorf("after the next start: %+v", r)
	}
}
