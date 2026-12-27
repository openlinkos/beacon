package api

import (
	"slices"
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

// TestPauseAndResume: an agent with machines:write pauses the SSH channel, as a person does, whichever
// machines it reaches, and does not resume it: what was stopped does not start itself again. An agent that
// administers Beacon resumes it. One without the scope, or whose owner has it not, does neither, and a token
// of its own pauses it only.
func TestPauseAndResume(t *testing.T) {
	t.Parallel()
	e, c, _ := lockSetup(t) // alice is an owner, bob on call
	state := func(what string, want bool) {
		t.Helper()
		if code, out := c.do("GET", "/api/v1/ssh", e.Token(t, "reader-"+what, "status:read"), ""); code != 200 || out["paused"] != want {
			t.Errorf("after %s: %d %v", what, code, out)
		}
	}
	ops := agentToken(t, e, "ops-agent", "alice", "operator", store.AllAccess())
	limited := agentToken(t, e, "limited", "alice", "operator", store.NamedAccess("edge-1"))
	admin := agentToken(t, e, "admin", "alice", store.PresetOwner, store.NamedAccess("edge-1"))
	bobs := agentToken(t, e, "bobs", "bob", "operator", store.AllAccess())
	op := e.Token(t, "op-script", "status:read", "machines:write")
	oncall := agentToken(t, e, "worker", "alice", "oncall", store.AllAccess())
	for name, tok := range map[string]string{"without the scope": oncall, "whose owner has it not": bobs} {
		if code, out := c.do("POST", "/api/v1/ssh/pause", tok, ""); code != 403 {
			t.Errorf("%s pauses: %d %v", name, code, out)
		}
	}
	state("refused-pauses", false)
	if code, out := c.do("POST", "/api/v1/ssh/pause", op, ""); code != 200 || out["paused"] != true {
		t.Fatalf("a token pauses: %d %v", code, out)
	}
	if code, out := c.do("POST", "/api/v1/ssh/resume", op, ""); code != 403 || out["code"] != "ssh.resume_forbidden" {
		t.Errorf("a token resumes: %d %v", code, out)
	}
	for name, tok := range map[string]string{"without the scope": oncall, "whose owner has it not": bobs, "of an operator's rights": ops, "limited to a machine": limited} {
		if code, out := c.do("POST", "/api/v1/ssh/resume", tok, ""); code != 403 {
			t.Errorf("an agent %s resumes: %d %v", name, code, out)
		}
	}
	state("refused-resumes", true)
	for name, tok := range map[string]string{"an agent": ops, "an agent limited to a machine": limited} {
		if code, out := c.do("POST", "/api/v1/ssh/resume", admin, ""); code != 200 || out["paused"] != false {
			t.Errorf("an agent that administers resumes: %d %v", code, out)
		}
		if code, out := c.do("POST", "/api/v1/ssh/pause", tok, ""); code != 200 || out["paused"] != true {
			t.Errorf("%s pauses: %d %v", name, code, out)
		}
		if code, out := c.do("POST", "/api/v1/ssh/resume", tok, ""); code != 403 || out["code"] != "ssh.resume_forbidden" {
			t.Errorf("%s resumes what it paused: %d %v", name, code, out)
		}
	}
	var did []string
	for _, a := range e.Store.AuditLog(100) {
		if a.Action == "ssh_resume" || a.Action == "ssh_pause" {
			did = append(did, a.Actor+" "+a.Action)
		}
	}
	slices.Sort(did)
	if !slices.Equal(did, []string{"alice / admin ssh_resume", "alice / admin ssh_resume", "alice / limited ssh_pause", "alice / ops-agent ssh_pause", "op-script ssh_pause"}) {
		t.Errorf("the operation log: %q", did)
	}
}
