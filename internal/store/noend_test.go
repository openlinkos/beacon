package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestTokenWithoutAnEnd: a token given NoEnd works for as long as nothing else ends it, also as it is read from the
// database again, and a renewal leaves it so. Whatever lacks both an expiry and that lifetime has expired.
func TestTokenWithoutAnEnd(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	secret, tok, err := s.CreateAgentToken("bot", NoEnd, "alice")
	if err != nil || !tok.Expires.IsZero() || !tok.Endless() || FormatTTL(tok.Lifetime) != "never" {
		t.Fatalf("made: %+v %v", tok, err)
	}
	alone, own, err := s.CreateToken("script", []string{"status:read"}, NoEnd, "test")
	if err != nil || !own.Endless() {
		t.Fatalf("a token of its own: %+v %v", own, err)
	}
	if _, err := s.AddAgentSSHKey("bot", SSHKey{Key: "ssh-ed25519 AAAA1", Fingerprint: "SHA256:k"}); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(20 * 366 * 24 * time.Hour)
	if err := s.RefreshTokens(); err != nil {
		t.Fatal(err)
	}
	for what, ask := range map[string]func() (Principal, bool){
		"the token":           func() (Principal, bool) { return s.Authenticate(secret) },
		"a token of its own":  func() (Principal, bool) { return s.Authenticate(alone) },
		"the agent's SSH key": func() (Principal, bool) { return s.PrincipalBySSHKey("SHA256:k") },
		"the agent":           func() (Principal, bool) { return s.AgentPrincipal("bot") },
		"a later check":       func() (Principal, bool) { return s.PrincipalWith("agent:bot", "token:bot") },
	} {
		if p, ok := ask(); !ok || !p.Expires.IsZero() {
			t.Errorf("%s twenty years on: %+v %v", what, p, ok)
		}
	}
	renewed, tok, err := s.RenewToken("bot")
	if err != nil || !tok.Endless() {
		t.Fatalf("renewed: %+v %v", tok, err)
	}
	*now = now.Add(RenewGrace)
	if _, ok := s.VerifyToken(secret); ok {
		t.Error("the secret that was replaced still works")
	}
	if _, ok := s.VerifyToken(renewed); !ok {
		t.Error("the new secret does not work")
	}
	if !(Token{}).Expired(*now) || !(Token{Lifetime: time.Hour}).Expired(*now) || (Token{Lifetime: NoEnd}).Expired(*now) {
		t.Error("what an expiry that is missing means")
	}
	if !(Grant{}).Expired(*now) || (Grant{Endless: true}).Expired(*now) {
		t.Error("what a grant's expiry that is missing means")
	}
	for _, bad := range []time.Duration{0, -2, -time.Hour, time.Minute, MaxTokenTTL + 1} {
		if _, _, err := s.CreateAgentToken("bot", bad, "alice"); err == nil {
			t.Errorf("a token for %v", bad)
		}
	}
}

// TestEndlessTokenEndsWithItsAgent: a token without an end of its own ends with its agent, moves with the agent's end
// when a person moves it, and loses it when the agent does; one with an end keeps a date.
func TestEndlessTokenEndsWithItsAgent(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	day := 24 * time.Hour
	end := now.Add(10 * day)
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "alice", Preset: "operator", Ends: end}); err != nil {
		t.Fatal(err)
	}
	secret, tok, err := s.CreateAgentToken("bot", NoEnd, "alice")
	if err != nil || !tok.Expires.Equal(end) {
		t.Fatalf("the token of an agent that ends: %+v %v", tok, err)
	}
	dated, _, err := s.CreateAgentToken("bot", 30*day, "alice")
	if err != nil {
		t.Fatal(err)
	}
	expiry := func(secret string) time.Time {
		t.Helper()
		tok, ok := s.VerifyToken(secret)
		if !ok {
			t.Fatal("a token does not work")
		}
		return tok.Expires
	}
	move := func(to time.Time) {
		t.Helper()
		if _, err := s.updateAgent("bot", true, func(a *Agent) error { a.Ends = to; return nil }, nil); err != nil {
			t.Fatal(err)
		}
	}
	far := now.Add(5 * 366 * day)
	move(far)
	if !expiry(secret).Equal(far) || !expiry(dated).Equal(now.Add(MaxTokenTTL)) {
		t.Errorf("moved beyond what a token lasts: %v, with an end %v", expiry(secret), expiry(dated))
	}
	move(end)
	if !expiry(secret).Equal(end) {
		t.Errorf("moved back: %v", expiry(secret))
	}
	move(time.Time{})
	if !expiry(secret).IsZero() || expiry(dated).IsZero() {
		t.Errorf("without the agent's end: %v, with an end %v", expiry(secret), expiry(dated))
	}
	// the agent gets an end afterwards: the token says none, and works no longer than the agent
	move(end)
	if p, ok := s.Authenticate(secret); !ok || !p.Expires.Equal(end) {
		t.Errorf("an agent that was given an end: %+v %v", p, ok)
	}
	*now = end
	if _, ok := s.Authenticate(secret); ok {
		t.Error("the token outlasts its agent")
	}
}

// TestEndlessGrant: a sign-in without an end goes on for as long as its client refreshes it, with access tokens that
// last an hour as ever, and what is issued through it ends with it.
func TestEndlessGrant(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGrant(Grant{Agent: "bot", Client: "c"}, true); err == nil {
		t.Error("a grant with neither an end nor the choice of none")
	}
	in, err := s.CreateGrant(Grant{Agent: "bot", Client: "c", Endless: true}, true)
	if err != nil || !in.AccessExpires.Equal(now.Add(AccessTTL)) {
		t.Fatalf("made: %+v %v", in, err)
	}
	minted, tok, err := s.createAgentToken("bot", NoEnd, "alice / bot", "grant:"+in.Grant.ID, nil, nil)
	if err != nil || !tok.Endless() || tok.Via != "grant:"+in.Grant.ID {
		t.Fatalf("a token through it: %+v %v", tok, err)
	}
	for range 3 {
		*now = now.Add(200 * 24 * time.Hour)
		if _, ok := s.Authenticate(in.Access); ok {
			t.Fatal("an access token lasts longer than an hour")
		}
		if in, err = s.RefreshGrant(in.Refresh, "c"); err != nil || !in.AccessExpires.Equal(now.Add(AccessTTL)) {
			t.Fatalf("refreshed on %v: %+v %v", *now, in, err)
		}
	}
	if p, ok := s.Authenticate(in.Access); !ok || p.Agent != "bot" {
		t.Errorf("after two years: %+v %v", p, ok)
	}
	if err := s.RevokeGrant(in.Grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshGrant(in.Refresh, "c"); err == nil {
		t.Error("refreshed after it was ended")
	}
	if _, ok := s.Authenticate(minted); ok {
		t.Error("a token issued through it goes on")
	}
}

// TestSetTokenLifetime: a token changes to no end and back with the secret it has; it stays within its agent and the
// sign-in it was issued through, one that expired stays so, and a sign-in lengthens no token it did not give.
func TestSetTokenLifetime(t *testing.T) {
	s, now := openTest(t)
	owner(t, s, "alice")
	day := 24 * time.Hour
	if _, err := s.CreateAgent(Agent{Name: "bot", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := s.CreateAgentToken("bot", 30*day, "alice")
	if err != nil {
		t.Fatal(err)
	}
	set := func(name string, ttl time.Duration, cred string) (Token, error) {
		return s.SetTokenLifetimeRecorded(name, ttl, cred, nil, nil)
	}
	*now = now.Add(day)
	if tok, err := set("bot", NoEnd, ""); err != nil || !tok.Endless() {
		t.Fatalf("to no end: %+v %v", tok, err)
	}
	if tok, err := set("bot", 90*day, ""); err != nil || !tok.Expires.Equal(now.Add(90*day)) || tok.Lifetime != 90*day {
		t.Fatalf("and back: %+v %v", tok, err)
	}
	if err := s.RefreshTokens(); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.VerifyToken(secret); !ok || !got.Expires.Equal(now.Add(90*day)) {
		t.Errorf("its secret: %+v %v", got, ok)
	}

	in, err := s.CreateGrant(Grant{Agent: "bot", Client: "c", Expires: now.Add(20 * day)}, true)
	if err != nil {
		t.Fatal(err)
	}
	through := "grant:" + in.Grant.ID
	_, minted, err := s.createAgentToken("bot", day, "alice / bot", through, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := set(minted.Name, NoEnd, through); err != nil || !got.Expires.Equal(in.Grant.Expires) {
		t.Errorf("a token of the sign-in outlasts it: %+v %v", got, err)
	}
	if _, err := set("bot", NoEnd, through); !errors.Is(err, ErrBeyondSignIn) {
		t.Errorf("a sign-in lengthened a token it did not give: %v", err)
	}
	if got, err := set("bot", 10*day, through); err != nil || !got.Expires.Equal(now.Add(10*day)) {
		t.Errorf("a sign-in shortens one: %+v %v", got, err)
	}
	refused := errors.New("no")
	if _, err := s.SetTokenLifetimeRecorded("bot", NoEnd, "", func(Agent) error { return refused }, nil); !errors.Is(err, refused) {
		t.Errorf("against the check: %v", err)
	}
	if _, _, err := s.CreateToken("script", []string{"status:read"}, 30*day, "test"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(11 * day)
	for name, says := range map[string]string{"bot": "expired", "script": "no agent's", "nobody": "not found"} {
		if _, err := set(name, NoEnd, ""); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
