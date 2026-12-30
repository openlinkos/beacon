package store

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
)

// The sign-in log: every attempt to sign in, whether it worked or not, with when, who (the username
// given), from where (the client's address and its user agent), to what (the console, an OAuth client's
// consent, the SSH channel), how (password, code, key) and what came of it. It is an event table of its
// own (sign_ins), hash-chained like the audit log and pruned with it.

// What a sign-in was to.
const (
	SignInConsole = "console" // the console, with an account
	SignInOAuth   = "oauth"   // the console, to let an MCP client act as one of the person's agents
	SignInSSH     = "ssh"     // the SSH channel (recorded by sshgate)
)

// What came of a sign-in.
const (
	SignInSuccess       = "success"
	SignInWrongPassword = "wrong_password" // also an unknown username: the answer does not tell them apart
	SignInWrongCode     = "wrong_code"
	SignInWrongKey      = "wrong_key" // a passkey or a security key unknown, or its answer did not verify
	SignInLocked        = "locked"    // too many failures from the address or for the username
	SignInDisabled      = "disabled"  // the password was right, the account is disabled
	SignInRefused       = "refused"   // the SSH channel refused the key, the certificate or the machine
)

// SignIn is one attempt in the sign-in log. Username is the name given (lower case, at most 64
// characters), or the person an agent belongs to, with Agent naming the agent; Method is how
// (MethodPassword, MethodTOTP, MethodRecoveryCode, MethodSecurityKey, MethodEmailCode, MethodPasskey,
// MethodRememberedDevice, MethodToken, or the SSH channel's own: public_key, certificate). Detail says
// more, such as the machine on the SSH channel or why it was refused.
type SignIn struct {
	Seq       uint64    `json:"seq"`
	Time      time.Time `json:"time"`
	Username  string    `json:"username"`
	Agent     string    `json:"agent,omitempty"`
	Kind      string    `json:"kind"`
	Method    string    `json:"method"`
	Result    string    `json:"result"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Detail    string    `json:"detail,omitempty"`
}

// SignInFilter narrows SignIns: empty strings and zero times leave that part open. Limit is 1 to 1000
// (100 by default); Offset pages through, newest first.
type SignInFilter struct {
	Username, Kind, Result string
	From, To               time.Time
	Limit, Offset          int
	// Resume reads the attempts recorded after the one with the sequence After, up to MaxSeq (the log's last,
	// as it was read), in the order they were recorded: what a reader that comes back has not seen.
	Resume        bool
	After, MaxSeq uint64
}

// clip keeps a field to max characters on one line.
func clip(s string, maxLen int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	if utf8.RuneCountInString(s) > maxLen {
		s = string([]rune(s)[:maxLen])
	}
	return s
}

// RecordSignIn adds an attempt to the sign-in log. The SSH channel calls it for its own sign-ins, with
// Kind SignInSSH.
func (s *Store) RecordSignIn(e SignIn) error {
	if e.Time.IsZero() {
		e.Time = s.now().UTC()
	}
	_, err := s.signIns.Append(events.Event{Time: e.Time, Actor: clip(strings.ToLower(e.Username), 64), Context: clip(e.Agent, 64),
		Via: clip(e.Method, 32), Action: clip(e.Result, 32), Object: clip(e.Kind, 16),
		IP: clip(e.Address, 64), Client: clip(e.UserAgent, 256), Detail: clip(e.Detail, 256)})
	return err
}

// SignIns returns the attempts matching f, newest first, and how many match in all.
func (s *Store) SignIns(f SignInFilter) ([]SignIn, int, error) {
	ef := events.Filter{Actor: f.Username, Action: f.Result, Object: f.Kind, From: f.From, To: f.To, Limit: f.Limit, Offset: f.Offset}
	if f.Resume {
		if f.After >= f.MaxSeq { // nothing since
			return nil, 0, nil
		}
		ef.Recorded, ef.MinSeq, ef.MaxSeq = true, f.After+1, f.MaxSeq
	}
	got, total, err := s.signIns.Query(ef)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SignIn, 0, len(got))
	for _, e := range got {
		out = append(out, signInOf(e))
	}
	return out, total, nil
}

func signInOf(e events.Event) SignIn {
	return SignIn{Seq: e.Seq, Time: e.Time, Username: e.Actor, Agent: e.Context, Kind: e.Object, Method: e.Via,
		Result: e.Action, Address: e.IP, UserAgent: e.Client, Detail: e.Detail}
}

// SignInsWhere returns the attempts f selects (Actor is the username, Object the kind, Action the
// result), in f's order: what a timeline pages through.
func (s *Store) SignInsWhere(f events.Filter) ([]SignIn, error) {
	got, _, err := s.signIns.Query(f)
	if err != nil {
		return nil, err
	}
	out := make([]SignIn, 0, len(got))
	for _, e := range got {
		out = append(out, signInOf(e))
	}
	return out, nil
}

// SignInTallies counts the attempts f selects from start on, by slots of width (a tally's Object is their
// kind), those that succeeded left out: the ones that failed, whatever the reason.
func (s *Store) SignInTallies(ctx context.Context, f SignInFilter, start time.Time, width time.Duration) ([]events.Tally, error) {
	return s.signIns.Tallies(ctx, events.Filter{Actor: f.Username, Object: f.Kind, To: f.To, NotActions: []string{SignInSuccess}}, start, width)
}

// PruneSignIns removes the attempts older than retention, keeping the chain verifiable.
func (s *Store) PruneSignIns(retention time.Duration) (int, error) {
	return s.deleted(s.signIns.Prune(retention))
}

// VerifySignIns walks the sign-in log's chain, as VerifyAudit does the audit log's.
func (s *Store) VerifySignIns() (events.Result, error) { return s.signIns.Verify() }
