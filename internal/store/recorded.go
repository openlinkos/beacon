package store

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Changes that give access are written together with their audit entries, in one transaction: when an
// entry cannot be written, the change is not made either (ErrUnrecorded). A change that takes access
// away is not held to its record: its caller writes the entry afterwards (Audit), and a failure there is
// reported (OnAuditFailure) without stopping it.

// ErrUnrecorded means a change was not made because the audit entry written with it could not be.
var ErrUnrecorded = errors.New("the audit log cannot be written now, so nothing was changed; try again once it can")

// Record gives the audit entries a change writes in its own transaction, from what was there before and
// what the change makes: none when the change gives nothing new (its caller records it afterwards).
type Record[T any] func(before, after T) []AuditEntry

// appendRecords writes entries in raw, the transaction of the change they record. A failure is reported
// like any audit failure, and fails the change (ErrUnrecorded).
func (s *Store) appendRecords(raw *sql.Tx, entries []AuditEntry) error {
	for _, e := range entries {
		if e.Time.IsZero() {
			e.Time = s.now().UTC()
		}
		ev := events.Event{Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Object: e.Target, Detail: e.Detail, Context: contextOf(e)}
		if err := s.audit.AppendTx(raw, &ev); err != nil {
			s.reportAuditFailure(e, err)
			return fmt.Errorf("%w (%s %s): %v", ErrUnrecorded, e.Action, e.Target, err) //nolint:errorlint // one wrapped error is enough
		}
	}
	return nil
}

// What whoever makes such a change may give is asked in the same transaction: by the check some of these take
// (nil: anyone may), or by the change of an update. No other write happens meanwhile, so rights that were just
// taken from them do not count. A check may read the store, which it sees as it was before the transaction.

// UpdateAccountRecorded is UpdateAccount, writing what record gives in the same transaction.
func (s *Store) UpdateAccountRecorded(username string, change func(*Account) error, record Record[Account]) (Account, error) {
	return s.updateAccount(username, change, record)
}

// UpdateAgentRecorded is UpdateAgent, writing what record gives in the same transaction.
func (s *Store) UpdateAgentRecorded(name string, change func(*Agent) error, record Record[Agent]) (Agent, error) {
	return s.updateAgent(name, false, change, record)
}

// UpdateAgentTokensRecorded is UpdateAgentRecorded, after which the tokens that end with the agent end with it
// still when its end moved: for a person, or beacon on the host. An agent that changes another gives no
// credential a longer life that way.
func (s *Store) UpdateAgentTokensRecorded(name string, change func(*Agent) error, record Record[Agent]) (Agent, error) {
	return s.updateAgent(name, true, change, record)
}

// UpdateTokenRecorded is UpdateToken, writing what record gives in the same transaction.
func (s *Store) UpdateTokenRecorded(name string, change func(*Token) error, record Record[Token]) (Token, error) {
	return s.updateTokenRecorded(name, func(_ kv.Tx, t *Token) error { return change(t) }, record)
}

// AddTokenSSHKeyRecorded is AddTokenSSHKey, writing what record gives in the same transaction.
func (s *Store) AddTokenSSHKeyRecorded(name string, k SSHKey, record Record[Token]) (Token, error) {
	return s.updateTokenRecorded(name, addTokenKey(name, k), record)
}

// CreateInvitationRecorded is CreateInvitation, writing what record gives for the new link in the same
// transaction.
func (s *Store) CreateInvitationRecorded(role, note string, by LinkMaker, record func(AccountLink) []AuditEntry) (string, AccountLink, error) {
	return s.CreateEmailInvitationRecorded(role, note, "", by, record)
}

// CreateEmailInvitationRecorded is CreateInvitationRecorded for an invitation sent to email (none: one
// to pass on), which the person who joins with it has as their confirmed address.
func (s *Store) CreateEmailInvitationRecorded(role, note, email string, by LinkMaker, record func(AccountLink) []AuditEntry) (string, AccountLink, error) {
	l, err := invitation(role, note, by)
	if err != nil {
		return "", AccountLink{}, err
	}
	if l.Email, err = CleanEmail(email); err != nil {
		return "", AccountLink{}, err
	}
	return s.createLink(l, InviteTTL, nil, record)
}

// CreateResetLinkRecorded is CreateResetLink, writing what record gives for the new link in the same
// transaction.
func (s *Store) CreateResetLinkRecorded(username string, by LinkMaker, record func(AccountLink) []AuditEntry) (string, AccountLink, error) {
	if by.Key == "" {
		return "", AccountLink{}, errors.New("a link names who made it")
	}
	return s.createLink(AccountLink{Kind: LinkReset, User: username, CreatedBy: by.Name, Maker: by.Key, MakerCred: by.Cred}, ResetTTL, resetCheck(username), record)
}

// CreateSubjectTokenRecorded is CreateSubjectToken, writing what record gives for the new token in the
// same transaction. With replace, a token already called name is replaced in that transaction, with
// the links it made and the keys added with it: should the record fail, the old token keeps working.
// record is given the token replaced (nil when there was none) and the new one.
func (s *Store) CreateSubjectTokenRecorded(name, subject string, scopes []string, ttl time.Duration, by string, replace bool,
	record func(old *Token, t Token) []AuditEntry) (string, Token, error) {
	return s.createToken(name, subject, scopes, ttl, by, replace, record)
}

// RegisterMachineRecorded is RegisterMachine, writing what record gives in the same transaction: given
// the registration replaced (the zero Machine for a new one) and the new one, as check is, which decides
// whether it may be made: its error is returned and nothing is written.
func (s *Store) RegisterMachineRecorded(m Machine, previous *Machine, via string, check func(before, after Machine) error, record Record[Machine]) (Machine, error) {
	return s.registerMachine(m, previous, via, check, record)
}

// UpdateMachineIdentityRecorded is UpdateMachineIdentity, writing what record gives in the same
// transaction.
func (s *Store) UpdateMachineIdentityRecorded(name string, same func(Machine) bool, change func(*Machine), record Record[Machine]) (Machine, error) {
	return s.updateMachineIdentity(name, same, change, record)
}

// JoinRecorded is Join, writing what record gives for the new account in the same transaction: should
// the record fail, no account is made and the link still works.
func (s *Store) JoinRecorded(code, username, displayName, password string, record func(Account) []AuditEntry) (Account, error) {
	return s.join(code, username, displayName, password, record)
}

// RenewTokenRecorded is RenewToken, writing what record gives for the renewed token in the same
// transaction: should the record fail, the token keeps the secret it had.
func (s *Store) RenewTokenRecorded(name string, record func(Token) []AuditEntry) (string, Token, error) {
	return s.renewToken(name, record)
}

// CreateAgentRecorded is CreateAgent for an agent that holds keys for the SSH channel from the start,
// each under AddAgentSSHKey's rule, writing what record gives for it in the same transaction, if check allows.
func (s *Store) CreateAgentRecorded(a Agent, keys []SSHKey, check func() error, record func(Agent) []AuditEntry) (Agent, error) {
	return s.createAgent(a, keys, check, record)
}

// CreateAgentTokenRecorded is CreateAgentToken, writing what record gives for the new token in the same
// transaction, if check allows it for the agent as it is then. cred is the credential of who issues it
// (Principal.Cred): one that comes from an OAuth sign-in gives a token that ends with that sign-in.
func (s *Store) CreateAgentTokenRecorded(agent string, ttl time.Duration, by, cred string, check func(Agent) error, record func(Token) []AuditEntry) (string, Token, error) {
	return s.createAgentToken(agent, ttl, by, cred, check, record)
}

// AddAccountSSHKeyRecorded is AddAccountSSHKey, writing what record gives in the same transaction.
func (s *Store) AddAccountSSHKeyRecorded(username string, k SSHKey, record Record[Account]) error {
	return s.addAccountSSHKey(username, k, record)
}

// AddAgentSSHKeyRecorded is AddAgentSSHKey, writing what record gives in the same transaction, if check
// allows it for the agent as it is then.
func (s *Store) AddAgentSSHKeyRecorded(agent string, k SSHKey, check func(Agent) error, record Record[Agent]) (Agent, error) {
	return s.addAgentSSHKey(agent, k, check, record)
}

// TokenAccessWidens reports whether a token's machine access after a change reaches something it did
// not before: all machines, a machine it did not reach, or one for longer.
func TokenAccessWidens(before, after MachineAccess, now time.Time) bool {
	return !after.Live(now).Within(before.Live(now))
}

// RoleRaised reports whether role gives a scope that before does not.
func RoleRaised(before, after string) bool {
	given := RoleScopes(before)
	for _, sc := range RoleScopes(after) {
		if !slices.Contains(given, sc) {
			return true
		}
	}
	return false
}
