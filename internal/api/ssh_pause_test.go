package api

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// agentToken makes an agent of owner's and answers a token of it.
func agentToken(t *testing.T, e *testutil.Env, name, owner, preset string, access store.MachineAccess) string {
	t.Helper()
	if _, err := e.Store.CreateAgent(store.Agent{Name: name, Owner: owner, Preset: preset, MachineAccess: access}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.Store.CreateAgentToken(name, time.Hour, owner)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

// TestPauseAndResume: an agent with machines:write and all machines pauses the SSH channel and resumes it,
// as a person does. One limited to some machines does neither, nor does one whose owner has no machines:write.
// A token of its own pauses it and does not resume it.
func TestPauseAndResume(t *testing.T) {
	e, c, _ := lockSetup(t) // alice is an owner, bob on call
	state := func(what string, want bool) {
		t.Helper()
		if code, out := c.do("GET", "/api/v1/ssh", e.Token(t, "reader-"+what, "status:read"), ""); code != 200 || out["paused"] != want {
			t.Errorf("after %s: %d %v", what, code, out)
		}
	}
	ops := agentToken(t, e, "ops-agent", "alice", "operator", store.AllAccess())
	limited := agentToken(t, e, "limited", "alice", "operator", store.NamedAccess("edge-1"))
	bobs := agentToken(t, e, "bobs", "bob", "operator", store.AllAccess())
	op := e.Token(t, "op-script", "status:read", "machines:write")
	for name, tok := range map[string]string{"limited": limited, "bobs": bobs} {
		if code, out := c.do("POST", "/api/v1/ssh/pause", tok, ""); code != 403 {
			t.Errorf("%s pauses: %d %v", name, code, out)
		}
	}
	state("refused-pauses", false)
	if code, out := c.do("POST", "/api/v1/ssh/pause", op, ""); code != 200 || out["paused"] != true {
		t.Fatalf("a token pauses: %d %v", code, out)
	}
	for name, tok := range map[string]string{"a token": op, "an agent limited to a machine": limited} {
		if code, out := c.do("POST", "/api/v1/ssh/resume", tok, ""); code != 403 || out["code"] != "ssh.resume_forbidden" {
			t.Errorf("%s resumes: %d %v", name, code, out)
		}
	}
	if code, out := c.do("POST", "/api/v1/ssh/resume", bobs, ""); code != 403 {
		t.Errorf("an agent whose owner has no machines:write resumes: %d %v", code, out)
	}
	state("refused-resumes", true)
	if code, out := c.do("POST", "/api/v1/ssh/resume", ops, ""); code != 200 || out["paused"] != false {
		t.Errorf("an agent resumes: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/ssh/pause", ops, ""); code != 200 || out["paused"] != true {
		t.Errorf("an agent pauses: %d %v", code, out)
	}
	var did []string
	for _, a := range e.Store.AuditLog(100) {
		if a.Action == "ssh_resume" || a.Action == "ssh_pause" {
			did = append(did, a.Actor+" "+a.Action)
		}
	}
	if len(did) != 3 || did[0] != "alice / ops-agent ssh_pause" || did[1] != "alice / ops-agent ssh_resume" || did[2] != "op-script ssh_pause" {
		t.Errorf("the operation log, newest first: %q", did)
	}
}
