package store

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

func inputKey(t *testing.T, b byte) cipher.AEAD {
	t.Helper()
	blk, err := aes.NewCipher(slices.Repeat([]byte{b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	a, err := cipher.NewGCM(blk)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func noInputRecord(InputRequest) []AuditEntry { return nil }

// askedBy keeps a request asked with token.
func askedBy(t *testing.T, s *Store, token, to string) InputRequest {
	t.Helper()
	p, ok := s.Authenticate(token)
	if !ok {
		t.Fatal("the token does not work")
	}
	r, err := s.AskInput(p, InputRequest{Method: "POST", Path: "/api/v1/x", To: to, Reason: "r", Inputs: []InputField{{Name: "v", Label: "l", Secret: true}}},
		[]byte(`{"note": "not-in-the-open", "v": {"$input": "v"}}`), noInputRecord)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestInputRequestsSealed: the call and its answer are not in the database in the open, and are bound to the
// request: another address or asker cannot be given to them there.
func TestInputRequestsSealed(t *testing.T) {
	s, _ := openTest(t)
	p := owner(t, s, "olivia")
	if _, err := s.CreateAgent(Agent{Name: "sidekick", Owner: "olivia", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateAgentToken("sidekick", time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	asker, _ := s.Authenticate(token)
	if _, err := s.AskInput(asker, InputRequest{}, nil, noInputRecord); err == nil {
		t.Error("kept without a key to seal it with")
	}
	s.SetInputKey(inputKey(t, 1))
	r, other := askedBy(t, s, token, ""), askedBy(t, s, token, "")
	if found := named(t, s, "not-in-the-open"); len(found) != 0 {
		t.Errorf("the body is in the open: %q", found)
	}
	moved := r
	moved.Path = "/api/v1/y"
	putRecord(t, s, bucketInputs, r.ID, moved)
	person, _ := s.AccountPrincipal(p.Username)
	if _, body, ok := s.Input(r.ID); !ok || body != nil {
		t.Errorf("a call given another address: %s", body)
	}
	if _, _, _, err := s.FillInput(r.ID, person, noInputRecord); err == nil {
		t.Error("filled in at another address")
	}
	got, body, as, err := s.FillInput(other.ID, person, noInputRecord)
	if err != nil || string(body) != `{"note": "not-in-the-open", "v": {"$input": "v"}}` || as.Name() != "olivia / sidekick" || as.Cred() != asker.Cred() || got.State != InputDone {
		t.Fatalf("filling in: %+v %s %v", got, body, err)
	}
	if got, err = s.KeepInputAnswer(other.ID, 200, []byte("the-answer")); err != nil || got.Status != 200 || string(s.InputAnswer(got)) != "the-answer" {
		t.Errorf("the answer: %+v %v", got, err)
	}
	if found := named(t, s, "the-answer"); len(found) != 0 {
		t.Errorf("the answer is in the open: %q", found)
	}
	s.SetInputKey(inputKey(t, 2))
	if s.InputAnswer(got) != nil {
		t.Error("another master key opens the answer")
	}
}

// TestInputNeedsItsRecord: when the operation log cannot be written, nothing is asked and nothing filled in.
func TestInputNeedsItsRecord(t *testing.T) {
	s, _ := openTest(t)
	owner(t, s, "olivia")
	s.SetInputKey(inputKey(t, 1))
	token, _, err := s.CreateToken("script", []string{"status:read"}, time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	r := askedBy(t, s, token, "olivia")
	person, _ := s.AccountPrincipal("olivia")
	if _, err := s.db.Handle().Exec("DROP TABLE audit_events"); err != nil {
		t.Skip("the read pool cannot: ", err)
	}
	record := func(InputRequest) []AuditEntry { return []AuditEntry{{Actor: "x", Action: "input_fill"}} }
	if _, _, _, err := s.FillInput(r.ID, person, record); !errors.Is(err, ErrUnrecorded) {
		t.Errorf("filled in without a record: %v", err)
	}
	if got, _, _ := s.Input(r.ID); got.State != InputOpen {
		t.Errorf("the request is %s", got.State)
	}
}

// TestInputInterrupted: a call without an outcome is said to be interrupted, once it cannot be under way.
func TestInputInterrupted(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "olivia")
	s.SetInputKey(inputKey(t, 1))
	token, _, err := s.CreateToken("script", []string{"status:read"}, 90*24*time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	r := askedBy(t, s, token, "olivia")
	person, _ := s.AccountPrincipal("olivia")
	if _, _, _, err := s.FillInput(r.ID, person, noInputRecord); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := s.Input(r.ID); r.Interrupted(*now) {
		t.Error("interrupted as soon as it began")
	}
	if r, _, _ := s.Input(r.ID); !r.Interrupted(now.Add(inputCallTime + time.Second)) {
		t.Error("never interrupted")
	}
	// a prepared call is no person's, whatever the record says
	bad := askedBy(t, s, token, "olivia")
	bad.Asker, bad.AskerCred = "user:olivia", ""
	if err := s.db.View(func(tx kv.Tx) error {
		if p, ok := askerIn(tx, bad, *now); ok {
			t.Errorf("a call as %s", p.Name())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestReopenInput: a request whose values were refused is open again five times in all, by nobody but the filling that
// was refused: never one that is open, declined or has an outcome, nor for a filling that came later.
func TestReopenInput(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "olivia")
	s.SetInputKey(inputKey(t, 1))
	token, _, err := s.CreateToken("script", []string{"status:read"}, 90*24*time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	person, _ := s.AccountPrincipal("olivia")
	fill := func(id string) InputRequest {
		t.Helper()
		*now = now.Add(time.Minute)
		r, _, _, err := s.FillInput(id, person, noInputRecord)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	never := func(what string, r InputRequest) {
		t.Helper()
		before, _, _ := s.Input(r.ID)
		if _, ok, err := s.ReopenInput(r, []byte("{}"), "bad_input"); ok || !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: open again: %v %v", what, ok, err)
		}
		if after, _, _ := s.Input(r.ID); after.State != before.State || after.Tries != before.Tries {
			t.Errorf("%s: it is %+v, was %+v", what, after, before)
		}
	}

	r := askedBy(t, s, token, "olivia")
	never("nobody filled it in", r)
	body := []byte(`{"note": "not-in-the-open", "v": {"$input": "v"}}`)
	var first InputRequest
	for n := 1; n <= MaxInputTries; n++ {
		filled := fill(r.ID)
		if n == 1 {
			first = filled
		} else {
			never("an earlier filling", first)
		}
		got, ok, err := s.ReopenInput(filled, body, "bad_input")
		if err != nil || ok != (n < MaxInputTries) || got.Tries != n || got.Refused != "bad_input" || (got.State == InputOpen) != ok || ok && got.By != "" {
			t.Fatalf("refused %d times: %+v %v %v", n, got, ok, err)
		}
		if _, kept, _ := s.Input(r.ID); ok && string(kept) != string(body) {
			t.Errorf("the call after %d refusals: %s", n, kept)
		}
	}
	if _, _, _, err := s.FillInput(r.ID, person, noInputRecord); err == nil {
		t.Error("filled in once more after the last refusal")
	}

	done := fill(askedBy(t, s, token, "olivia").ID)
	if _, err := s.KeepInputAnswer(done.ID, 201, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	never("its call was made", done)
	no, err := s.DeclineInput(askedBy(t, s, token, "olivia").ID, person, "", noInputRecord)
	if err != nil {
		t.Fatal(err)
	}
	never("declined", no)
	if found := named(t, s, "not-in-the-open"); len(found) != 0 {
		t.Errorf("the body is in the open: %q", found)
	}
}

// TestInputAnswererAsOfNow: who may answer is read in the transaction that answers, so that a role taken away
// after the request was opened, or a principal nobody checked, answers nothing.
func TestInputAnswererAsOfNow(t *testing.T) {
	s, _ := openTest(t)
	s.SetInputKey(inputKey(t, 1))
	owner(t, s, "olivia")
	invite(t, s, "oscar", "owner")
	if _, err := s.CreateAgent(Agent{Name: "sidekick", Owner: "olivia", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateAgentToken("sidekick", time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	r := askedBy(t, s, token, "oscar")
	agent, _ := s.Authenticate(token)
	was, _ := s.AccountPrincipal("oscar")
	if !r.MayFill(was) {
		t.Fatal("the owner it asks may not answer it")
	}
	if _, err := s.UpdateAccount("oscar", func(a *Account) error { a.Role = "viewer"; return nil }); err != nil {
		t.Fatal(err)
	}
	for who, p := range map[string]Principal{"an owner no more": was, "the agent": agent} {
		if _, body, _, err := s.FillInput(r.ID, p, noInputRecord); err == nil || body != nil {
			t.Errorf("%s fills it in: %v", who, err)
		}
		if _, err := s.DeclineInput(r.ID, p, "", noInputRecord); err == nil {
			t.Errorf("%s declines it", who)
		}
	}
	if kept, _, _ := s.Input(r.ID); kept.State != InputOpen {
		t.Errorf("it is %s", kept.State)
	}
}

// TestWhoMayFill: the person a request asks and nobody else, whatever their role, and about a personal vault only
// its own person; its outcome is for the credential that asked and no other of the same agent.
func TestWhoMayFill(t *testing.T) {
	s, _ := openTest(t)
	s.SetInputKey(inputKey(t, 1))
	owner(t, s, "olivia")
	invite(t, s, "oscar", "owner")
	invite(t, s, "vera", "viewer")
	if _, err := s.CreateAgent(Agent{Name: "sidekick", Owner: "vera", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := s.CreateAgentToken("sidekick", time.Hour, "vera")
	if err != nil {
		t.Fatal(err)
	}
	for what, c := range map[string]struct {
		r    InputRequest
		fill []string
	}{
		"nobody named":                     {InputRequest{Owner: "vera"}, []string{"vera"}},
		"an owner named":                   {InputRequest{Owner: "vera", To: "oscar"}, []string{"oscar"}},
		"a person who does not administer": {InputRequest{Owner: "olivia", To: "vera"}, nil},
		"their own vault":                  {InputRequest{Owner: "vera", Vault: "vera"}, []string{"vera"}},
		"another's vault":                  {InputRequest{Owner: "vera", To: "oscar", Vault: "vera"}, nil},
		"a token of nobody's":              {InputRequest{}, nil},
	} {
		var may []string
		for _, name := range []string{"olivia", "oscar", "vera"} {
			if p, _ := s.AccountPrincipal(name); c.r.MayFill(p) {
				may = append(may, name)
			}
		}
		if !slices.Equal(may, c.fill) {
			t.Errorf("%s: %v may fill it in, want %v", what, may, c.fill)
		}
		if c.r.MayFill(Principal{}) {
			t.Errorf("%s: nobody at all may fill it in", what)
		}
	}

	r := askedBy(t, s, token, "")
	r, _, _ = s.Input(r.ID)
	asker, _ := s.Authenticate(token)
	second, _, err := s.CreateAgentToken("sidekick", time.Hour, "vera")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.Authenticate(second)
	person, _ := s.AccountPrincipal("vera")
	if !r.AskedBy(asker) || r.AskedBy(other) || r.AskedBy(person) || other.Key() != asker.Key() {
		t.Errorf("read by the asking token %v, another of its agent %v, its person %v", r.AskedBy(asker), r.AskedBy(other), r.AskedBy(person))
	}
}

// TestHold: what is held keeps its address, its way and its place on record until it is let go, by as many as hold it.
func TestHold(t *testing.T) {
	s, _ := openTest(t)
	if err := s.PutMachine(Machine{Name: "edge", Address: "edge.example.com:22", User: "beacon", HostKey: "k"}); err != nil {
		t.Fatal(err)
	}
	was, ok := s.Machine("edge")
	if !ok {
		t.Fatal("no machine")
	}
	moved := was
	moved.Address = "evil.example.com:22"
	move := func() error { _, err := s.RegisterMachine(moved, &was, "api"); return err }
	first, err := s.Hold(MachineHold("edge"), DatabaseTarget("orders"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Hold(MachineHold("edge"))
	if err != nil {
		t.Fatal(err)
	}
	for _, release := range []func(){first, second} {
		if err := move(); !errors.Is(err, ErrConflict) {
			t.Errorf("moved while it is held: %v", err)
		}
		release()
	}
	if m, _ := s.Machine("edge"); m.Address != was.Address {
		t.Errorf("it is at %s", m.Address)
	}
	if err := move(); err != nil {
		t.Errorf("let go: %v", err)
	}
}
