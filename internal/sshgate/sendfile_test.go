package sshgate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// waitJob waits until the job id has ended, and returns it as filed.
func (e *env) waitJob(t *testing.T, id string) store.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if e.g.jobs.get(id) == nil {
			if j, ok := e.st.Job(id); ok {
				return j
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s did not end", id)
	return store.Job{}
}

// TestSendFile: a file goes to the same path on each machine as a job of its own, the path a directory
// when it ends in a slash; each machine is checked against the upload action (a rule without it refuses
// that machine alone) and is a session of its own; the job and the audit log say what was sent, its size
// and its SHA-256; the path must be absolute and the file not too large.
func TestSendFile(t *testing.T) {
	needShell(t)
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	e := setup(t)
	ctx := context.Background()
	agent := Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}
	content := []byte("listen 8080\n")

	if _, err := e.g.SendFile(ctx, agent, SendFileInput{Name: "app.conf", Path: "etc/app.conf", Machines: []string{"box"}}, content); !errors.Is(err, ErrBadInput) {
		t.Errorf("a relative path: %v", err)
	}
	if _, err := e.g.SendFile(ctx, agent, SendFileInput{Name: "app.conf", Path: "/etc/app/"}, content); !errors.Is(err, ErrBadInput) {
		t.Errorf("no machine: %v", err)
	}
	if _, err := e.g.SendFile(ctx, agent, SendFileInput{Name: "big", Path: "/tmp/big", Machines: []string{"box"}}, make([]byte, MaxSendFile+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}

	j, err := e.g.SendFile(ctx, agent, SendFileInput{Name: "../app.conf", Path: "/etc/app/", Machines: []string{"box"}}, content)
	if err != nil {
		t.Fatal(err)
	}
	if j.File == nil || j.File.Path != "/etc/app/app.conf" || j.File.Size != int64(len(content)) || len(j.File.SHA256) != 64 {
		t.Fatalf("the job: %+v", j)
	}
	done := e.waitJob(t, j.ID)
	if done.State != store.JobDone || len(done.Results) != 1 || done.Results[0].State == "pending" || done.Results[0].State == "running" {
		t.Errorf("the job as filed: %+v", done)
	}
	// the test machine has no SFTP server: a machine that cannot take the file fails alone, with its code
	if r := done.Results[0]; r.State == "ok" || r.Code != "machine.unreachable" {
		t.Errorf("box's result: %+v", r)
	}
	if entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "job_send_file", Limit: 5}); len(entries) != 1 || !strings.Contains(entries[0].Detail, "app.conf (12 bytes") {
		t.Errorf("the audit log: %+v", entries)
	}

	// a rule that gives none of the machine's accounts refuses it
	code, _, _ := e.st.CreateSetupLink()
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	inv, _, _ := e.st.CreateInvitation("operator", "", store.LinkMaker{Name: "alice", Key: "user:alice"})
	if _, err := e.st.Join(inv, "bob", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DeleteAccessRule(store.EveryoneRuleID, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.SaveAccessRule(store.AccessRule{Name: "box, as deploy", Subjects: []store.Subject{{Kind: store.SubjectPerson, Name: "bob"}},
		Machines: store.MachineSelector{Names: []string{"box"}}, Accounts: []string{"deploy"}}, 0, "alice", "test", nil); err != nil {
		t.Fatal(err)
	}
	j, err = e.g.SendFile(ctx, Actor{Name: "bob", Via: "console", Key: "user:bob"}, SendFileInput{Name: "x", Path: "/tmp/x", Machines: []string{"box"}}, content)
	if err != nil {
		t.Fatal(err)
	}
	if r := e.waitJob(t, j.ID).Results[0]; r.State != "refused" || r.Code != "access.denied" {
		t.Errorf("as an account box does not have: %+v", r)
	}
}
