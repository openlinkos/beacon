package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestConnectTokens: a connection token keeps only the SHA-256 of its secret, signs in as its user name
// alone, at most as often as it allows and the first time within five minutes; it ends with its time,
// when revoked, and with the account's sessions, and what it holds open lives while it does.
func TestConnectTokens(t *testing.T) {
	PasswordParams = Argon2Params{Time: 1, Memory: 64, Threads: 1}
	s, _ := open(t)
	defer func() { _ = s.Close() }()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	code, _, err := s.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	alice, err := s.Join(code, "alice", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	target := ConnectTarget{Kind: ConnectMachine, Machine: "edge-1", Account: "deploy"}
	recorded := 0
	secret, cs, err := s.CreateConnectToken(alice, target, time.Hour, 2, SessionInfo{Address: "192.0.2.7"}, func(cs ConsoleSession) []AuditEntry {
		recorded++
		return []AuditEntry{{Actor: "alice", Via: "console", Action: "connection_token_create", Target: "edge-1", Detail: cs.ID()}}
	})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("console:" + secret))
	if !IsConnectSecret(secret) || len(secret) < 30 || cs.Hash != hex.EncodeToString(sum[:]) || cs.Name != "deploy@edge-1" || cs.Uses != 2 ||
		!cs.FirstUse.Equal(now.Add(ConnectFirstUse)) || !cs.Expires.Equal(now.Add(time.Hour)) || recorded != 1 {
		t.Fatalf("token %q %+v", secret, cs)
	}
	for _, x := range s.ConnectTokens("alice") {
		b, _ := json.Marshal(x)
		if strings.Contains(string(b), strings.TrimPrefix(secret, ConnectPrefix)) {
			t.Fatal("the secret is kept")
		}
	}
	if _, err := s.ConsoleSessionByID(secret); err == nil {
		t.Error("the token works as the console's cookie")
	}
	if _, _, ok := s.AuthenticateKube(secret); ok {
		t.Error("the token works for kubectl")
	}
	if _, ok := s.Authenticate(secret); ok {
		t.Error("the token works on the API")
	}

	// the user name it was made for alone; a wrong secret is unknown
	if _, _, why := s.UseConnectToken(secret, "edge-1"); why != ConnectOtherUser {
		t.Errorf("another user name: %q", why)
	}
	if _, x, why := s.UseConnectToken(secret+"x", "deploy@edge-1"); why != ConnectUnknown || x.User != "" {
		t.Errorf("a wrong secret: %q %+v", why, x)
	}
	// the first sign-in within five minutes, then as often as it allows
	s.now = func() time.Time { return now.Add(ConnectFirstUse) }
	if _, _, why := s.UseConnectToken(secret, "deploy@edge-1"); why != ConnectUnused {
		t.Errorf("first used after five minutes: %q", why)
	}
	s.now = func() time.Time { return now.Add(time.Minute) }
	p, used, why := s.UseConnectToken(secret, "deploy@edge-1")
	if why != "" || p.Key() != "user:alice" || !p.Has("machines:ssh") || used.Used != 1 || !p.Expires.Equal(cs.Expires) {
		t.Fatalf("a sign-in: %q %+v %+v", why, p, used)
	}
	cred := "connect:" + cs.ID()
	if !s.CredentialLive(cred, p) {
		t.Error("the token holds nothing open")
	}
	s.now = func() time.Time { return now.Add(30 * time.Minute) } // after the first five minutes, the next sign-in still counts
	if _, _, why := s.UseConnectToken(secret, "deploy@edge-1"); why != "" {
		t.Errorf("the second sign-in: %q", why)
	}
	if _, x, why := s.UseConnectToken(secret, "deploy@edge-1"); why != ConnectUsedUp || x.Used != 2 {
		t.Errorf("a third sign-in: %q %+v", why, x)
	}
	if !s.CredentialLive(cred, p) {
		t.Error("used up, what it opened closed")
	}

	// it ends with its hour
	s.now = func() time.Time { return now.Add(time.Hour) }
	if _, _, why := s.UseConnectToken(secret, "deploy@edge-1"); why != ConnectEnded {
		t.Errorf("after its hour: %q", why)
	}
	if s.CredentialLive(cred, p) || len(s.ConnectTokens("alice")) != 0 {
		t.Error("an ended token lives on")
	}

	// revoked, and with the account's sessions
	s.now = func() time.Time { return now }
	secret2, cs2, err := s.CreateConnectToken(alice, target, time.Hour, 10, SessionInfo{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p2, _, _ := s.UseConnectToken(secret2, "deploy@edge-1")
	if _, err := s.RevokeConnectToken("bob", cs2.ID()); err == nil {
		t.Error("someone else revoked it")
	}
	gone, err := s.RevokeConnectToken("alice", cs2.ID())
	if err != nil || gone.Used != 1 || s.CredentialLive("connect:"+cs2.ID(), p2) {
		t.Fatalf("revoked: %+v %v", gone, err)
	}
	if _, _, why := s.UseConnectToken(secret2, "deploy@edge-1"); why != ConnectUnknown {
		t.Errorf("after revoking: %q", why)
	}
	secret3, cs3, _ := s.CreateConnectToken(alice, target, time.Hour, 10, SessionInfo{}, nil)
	p3, _, _ := s.UseConnectToken(secret3, "deploy@edge-1")
	if n := s.DeleteAccountSessions("alice", ""); n == 0 || s.CredentialLive("connect:"+cs3.ID(), p3) || len(s.ConnectTokens("alice")) != 0 {
		t.Errorf("signing out everywhere left it: %d", n)
	}

	// a disabled account's token signs in no more, and holds nothing open
	inv, _, _ := s.CreateInvitation("oncall", "", LinkMaker{Name: "alice", Key: "user:alice"})
	bob, err := s.Join(inv, "bob", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	secret4, cs4, _ := s.CreateConnectToken(bob, target, time.Hour, 10, SessionInfo{}, nil)
	p4, _, why := s.UseConnectToken(secret4, "deploy@edge-1")
	if why != "" || p4.Key() != "user:bob" {
		t.Fatalf("bob's token: %q %+v", why, p4)
	}
	if _, err := s.UpdateAccount("bob", func(a *Account) error { a.Disabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, why := s.UseConnectToken(secret4, "deploy@edge-1"); why != ConnectUnknown { // disabling ends the account's sessions, its tokens with them
		t.Errorf("a disabled account: %q", why)
	}
	if s.CredentialLive("connect:"+cs4.ID(), p4) {
		t.Error("a disabled account's token holds what it opened")
	}
	disabled, _ := s.Account("bob")
	if _, _, err := s.CreateConnectToken(disabled, target, time.Hour, 10, SessionInfo{}, nil); err == nil {
		t.Error("a disabled account made one")
	}
}
