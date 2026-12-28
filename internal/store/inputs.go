package store

import (
	"cmp"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/secrets"
)

// Input requests: an agent has a call ready but for a value it should not see (a webhook's address, a
// password), and asks a person to fill it in. Kept is the call as it was asked for, with blanks where the
// values go, never a value: they go from the person's request into the call and nowhere else. The body and
// what is kept of the answer are sealed with a key derived from the master key (SetInputKey).
//
// Values the call refuses without taking any are the person's to correct, up to MaxInputTries times: the request is
// open again, with its body and none of the values, and whoever asked reads the refusal's code (ReopenInput).
// Anything else the call answers ends it, so that it succeeds once.
//
// The call is made as who asked, and whether they still may is read when a person fills it in: with the very
// credential that asked, as it is then (askerIn). The person lends no right of theirs. One person may fill it in
// (MayFill), and what became of it is for them and for that credential alone (AskedBy).

var bucketInputs = []byte("input-requests")

const (
	// InputTTL is how long a person has to fill a request in.
	InputTTL = 7 * 24 * time.Hour
	// InputKept is how long after that, or after it was answered, a request can be read.
	InputKept = 7 * 24 * time.Hour
	// MaxInputTries is how often a person's values may be refused before the request ends.
	MaxInputTries = 5
	// MaxOpenInputs is how many requests one agent or token may have open at once.
	MaxOpenInputs = 20
	// inputCallTime is how long the call of a filled request may take at most: one without an outcome after
	// that was interrupted.
	inputCallTime = 5 * time.Minute
)

// ViaInput is what the operation log says a call came through that a person's values completed.
const ViaInput = "input"

// States of an input request.
const (
	InputOpen     = "open"
	InputDone     = "done"
	InputDeclined = "declined"
	InputExpired  = "expired"
)

// InputField is one value asked for.
type InputField struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Hint      string `json:"hint,omitempty"`
	Secret    bool   `json:"secret"`
	Multiline bool   `json:"multiline,omitempty"`
}

// InputRequest is a call that waits for a person's values. Asker, AskerCred and AskerName are who asked
// (Principal.Key, Cred, Name). State is as kept; StateAt is what it is now.
type InputRequest struct {
	ID        string       `json:"id"`
	Asker     string       `json:"asker"`
	AskerCred string       `json:"asker_cred"`
	AskerName string       `json:"asker_name"`
	To        string       `json:"to,omitempty"`    // the person asked; none: the asker's own
	Vault     string       `json:"vault,omitempty"` // whose personal vault the call is about, if anyone's
	Method    string       `json:"method"`
	Path      string       `json:"path"`
	Inputs    []InputField `json:"inputs"`
	Reason    string       `json:"reason"`
	Run       string       `json:"run,omitempty"`
	Created   time.Time    `json:"created"`
	Expires   time.Time    `json:"expires"`
	State     string       `json:"state"`
	By        string       `json:"by,omitempty"` // the person who answered
	Answered  time.Time    `json:"answered,omitzero"`
	Note      string       `json:"note,omitempty"`    // why it was declined
	Tries     int          `json:"tries,omitempty"`   // how often the call refused a person's values
	Refused   string       `json:"refused,omitempty"` // the code it last did so with
	Status    int          `json:"status,omitempty"`  // of the call's answer; 0 while it is being made
	Sealed    []byte       `json:"sealed,omitempty"`  // the body, gone while the call is made and after it
	Answer    []byte       `json:"answer,omitempty"`  // what is kept of the call's answer, sealed

	// Owner is the person the asker acts for as this was read, "" for a token of its own; Live whether the
	// asker's credential still works.
	Owner string `json:"-"`
	Live  bool   `json:"-"`
}

// Errors of input requests.
var (
	// ErrInputClosed is a request that takes no values any more; the message says why.
	ErrInputClosed = errors.New("the request is closed")
	// ErrTooManyInputs means the asker has as many requests open as it may.
	ErrTooManyInputs = fmt.Errorf("%d requests are open already; wait until they are answered or expire", MaxOpenInputs)
	errInputKey      = errors.New("the key for input requests is not set")
)

// SetInputKey sets the cipher the bodies and answers of input requests are sealed with.
func (s *Store) SetInputKey(a cipher.AEAD) { s.inputKey.Store(&a) }

func (s *Store) sealInput(r InputRequest, part string, plain []byte) ([]byte, error) {
	k := s.inputKey.Load()
	if k == nil {
		return nil, errInputKey
	}
	return secrets.SealValue(*k, plain, inputContext(r, part))
}

func (s *Store) openInput(r InputRequest, part string, box []byte) ([]byte, error) {
	k := s.inputKey.Load()
	if k == nil {
		return nil, errInputKey
	}
	return secrets.UnsealValue(*k, box, inputContext(r, part))
}

// inputContext binds what is sealed to the call it is of: the record cannot be given another address.
func inputContext(r InputRequest, part string) string {
	return strings.Join([]string{"beacon/input-request/v1", part, r.ID, r.Asker, r.AskerCred, r.Method, r.Path}, "\x00")
}

// StateAt is the request's state at now: expired once its time is over or its asker's credential is gone.
func (r InputRequest) StateAt(now time.Time) string {
	if r.State == InputOpen && (!r.Live || !now.Before(r.Expires)) {
		return InputExpired
	}
	return r.State
}

// Interrupted reports whether the call was begun and no outcome was ever kept: Beacon stopped meanwhile.
func (r InputRequest) Interrupted(now time.Time) bool {
	return r.State == InputDone && r.Status == 0 && now.Sub(r.Answered) > inputCallTime
}

// askerIn is who asked, as they are now, by the credential they asked with: not one that was revoked, has
// expired or was made again under its name since.
func askerIn(tx kv.Tx, r InputRequest, now time.Time) (Principal, bool) {
	var t Token
	if name, ok := strings.CutPrefix(r.AskerCred, "token:"); ok && (!decodeKey(tx, bucketTokens, []byte(name), &t) || t.Created.After(r.Created)) {
		return Principal{}, false
	}
	if t.Agent == "" && t.Name != "" && r.AskerCred != r.Asker {
		return Principal{}, false
	}
	p, ok := principalIn(tx, r.Asker, r.AskerCred, r.Created, now)
	if !ok || p.Person() || p.Agent != "" && !p.Did(r.Asker, r.Created) {
		return Principal{}, false
	}
	if t.Name != "" { // as TokenPrincipal gives it
		p.Token, p.Subject, p.Expires = t.Name, t.Subject, t.Expires
	}
	p.proof = credentialProof{kind: proofAsked, hash: r.AskerCred, since: r.Created}
	return p, true
}

func inputIn(tx kv.Tx, id string, now time.Time) (InputRequest, Principal, bool) {
	var r InputRequest
	if id == "" || !decodeKey(tx, bucketInputs, []byte(id), &r) || !now.Before(r.gone()) {
		return InputRequest{}, Principal{}, false
	}
	asker, live := askerIn(tx, r, now)
	r.Live, r.Owner = live, asker.User
	if !live { // it may be read by who could have filled it in
		if name, ok := strings.CutPrefix(r.Asker, "agent:"); ok {
			if a, ok := getAgent(tx, name); ok && !a.Created.After(r.Created) {
				r.Owner = a.Owner
			}
		}
	}
	return r, asker, true
}

// gone is when the request is forgotten.
func (r InputRequest) gone() time.Time {
	if !r.Answered.IsZero() {
		return r.Answered.Add(InputKept)
	}
	return r.Expires.Add(InputKept)
}

func putInput(tx kv.Tx, r InputRequest) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.Put(bucketInputs, []byte(r.ID), b)
}

// MayFill reports whether p may read r, fill it in and decline it: the person it asks, or the asker's own when it
// names none, who is the asker's own or administers as this is read. Never an agent or a token, whatever its role,
// nor another person, an owner included; and what is about someone's personal vault is for that person alone.
func (r InputRequest) MayFill(p Principal) bool {
	return p.Person() && p.User != "" && p.User == cmp.Or(r.To, r.Owner) && (p.User == r.Owner || p.Administers()) &&
		(r.Vault == "" || r.Vault == p.User)
}

// AskedBy reports whether p came with the very credential that asked: not with another of the same agent, which
// may be allowed less or lie elsewhere, nor with one made later under the same name.
func (r InputRequest) AskedBy(p Principal) bool {
	return !p.Person() && r.Live && p.Key() == r.Asker && p.Cred() == r.AskerCred
}

// AskInput keeps a request of asker's for body, a JSON document with blanks, with the operation log's entries
// record gives, in one transaction. r gives the call, the inputs, the reason, the run and whom to ask.
func (s *Store) AskInput(asker Principal, r InputRequest, body []byte, record func(InputRequest) []AuditEntry) (InputRequest, error) {
	id, err := randomID(18)
	if err != nil {
		return InputRequest{}, err
	}
	now := s.now().UTC()
	r.ID, r.Asker, r.AskerCred, r.AskerName = id, asker.Key(), asker.Cred(), asker.Name()
	r.Created, r.Expires, r.State = now, now.Add(InputTTL), InputOpen
	if r.Sealed, err = s.sealInput(r, "body", body); err != nil {
		return InputRequest{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if _, err := pruneInputs(tx, now); err != nil {
			return err
		}
		current, live := askerIn(tx, r, now)
		if !live {
			return ErrNotFound // the credential ended while the request came in
		}
		if openInputs(tx, r.Asker, now) >= MaxOpenInputs {
			return ErrTooManyInputs
		}
		r.Live, r.Owner = true, current.User
		if err := putInput(tx, r); err != nil {
			return err
		}
		return s.appendRecords(raw, record(r))
	})
	if err != nil {
		return InputRequest{}, err
	}
	return r, nil
}

// openInputs is how many requests of asker's are open. Whose credential still works is read for its own open ones
// alone, which are few, not for all that are kept.
func openInputs(tx kv.Tx, asker string, now time.Time) int {
	var own []InputRequest
	tx.Range(bucketInputs, kv.Range{}, func(_, v []byte) bool {
		var r InputRequest
		if json.Unmarshal(v, &r) == nil && r.Asker == asker && r.State == InputOpen {
			own = append(own, r)
		}
		return true
	})
	open := 0
	for _, r := range own {
		if _, r.Live = askerIn(tx, r, now); r.StateAt(now) == InputOpen {
			open++
		}
	}
	return open
}

func inputsIn(tx kv.Tx, now time.Time) []InputRequest {
	var ids []string
	tx.Range(bucketInputs, kv.Range{}, func(k, _ []byte) bool {
		ids = append(ids, string(k))
		return true
	})
	var out []InputRequest
	for _, id := range ids {
		if r, _, ok := inputIn(tx, id, now); ok {
			out = append(out, r)
		}
	}
	return out
}

// Input is a request and its body, with the blanks. The body is nil once it was answered.
func (s *Store) Input(id string) (InputRequest, []byte, bool) {
	var r InputRequest
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		r, _, ok = inputIn(tx, id, s.now())
		return nil
	})
	if !ok {
		return InputRequest{}, nil, false
	}
	var body []byte
	if len(r.Sealed) > 0 {
		body, _ = s.openInput(r, "body", r.Sealed)
	}
	return r, body, true
}

// InputAnswer is what was kept of the call's answer (KeepInputAnswer); nil when there is none.
func (s *Store) InputAnswer(r InputRequest) []byte {
	if len(r.Answer) == 0 {
		return nil
	}
	b, _ := s.openInput(r, "answer", r.Answer)
	return b
}

// Inputs are the requests kept, the newest first.
func (s *Store) Inputs() []InputRequest {
	var out []InputRequest
	_ = s.db.View(func(tx kv.Tx) error {
		out = inputsIn(tx, s.now())
		return nil
	})
	slices.SortFunc(out, func(a, b InputRequest) int { return b.Created.Compare(a.Created) })
	return out
}

// answerInput closes the open request id for by, as change says, with record's entries: both or neither. It
// returns the request, its body and who asked as they are now. by is read again here, so that a person who
// was just disabled answers nothing, and the request is closed before anything is done with it, so that no
// second answer finds it open.
func (s *Store) answerInput(id string, by Principal, change func(*InputRequest), record func(InputRequest) []AuditEntry) (InputRequest, []byte, Principal, error) {
	var r InputRequest
	var body []byte
	var asker Principal
	if err := by.PersonOnly(); err != nil {
		return r, nil, asker, err
	}
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		now := s.now().UTC()
		var ok bool
		if r, asker, ok = inputIn(tx, id, now); !ok {
			return ErrNotFound
		}
		a, ok := getAccount(tx, by.User)
		if !ok || a.Disabled || !r.MayFill(personPrincipal(tx, a, now)) {
			return ErrNotFound
		}
		switch {
		case r.State != InputOpen:
			return fmt.Errorf("%w: %s already answered it", ErrInputClosed, r.By)
		case !now.Before(r.Expires):
			return fmt.Errorf("%w: it expired on %s", ErrInputClosed, r.Expires.Format(time.DateOnly))
		case !r.Live:
			return fmt.Errorf("%w: %s asked with a credential that no longer works, so nothing was done; it has to ask again", ErrInputClosed, r.AskerName)
		}
		var err error
		if body, err = s.openInput(r, "body", r.Sealed); err != nil {
			return err
		}
		r.By, r.Answered, r.Sealed = by.User, now, nil
		change(&r)
		if err := putInput(tx, r); err != nil {
			return err
		}
		return s.appendRecords(raw, record(r))
	})
	if err != nil {
		return InputRequest{}, nil, Principal{}, err
	}
	return r, body, asker, nil
}

// FillInput takes the open request id for the call by's values complete, once: it is done from here on,
// whatever becomes of the call. It returns the body with its blanks, and who to make the call as.
func (s *Store) FillInput(id string, by Principal, record func(InputRequest) []AuditEntry) (InputRequest, []byte, Principal, error) {
	return s.answerInput(id, by, func(r *InputRequest) { r.State = InputDone }, record)
}

// ReopenInput has a person correct the values of a filled request, whose call took none of them and answered code.
// r and body are what FillInput gave: only the answer they are of is taken back, while no outcome of it is kept. It
// answers false, and leaves the request closed, once the values were refused MaxInputTries times.
func (s *Store) ReopenInput(r InputRequest, body []byte, code string) (InputRequest, bool, error) {
	var kept InputRequest
	reopened := false
	err := s.db.Update(func(tx kv.Tx) error {
		var ok bool
		if kept, _, ok = inputIn(tx, r.ID, s.now()); !ok || kept.State != InputDone || kept.Status != 0 || kept.By != r.By || !kept.Answered.Equal(r.Answered) {
			return ErrNotFound
		}
		kept.Tries++
		kept.Refused = code
		if reopened = kept.Tries < MaxInputTries; reopened {
			var err error
			if kept.Sealed, err = s.sealInput(kept, "body", body); err != nil {
				return err
			}
			kept.State, kept.By, kept.Answered = InputOpen, "", time.Time{}
		}
		return putInput(tx, kept)
	})
	return kept, reopened && err == nil, err
}

// DeclineInput closes the open request id without the call, with by's note.
func (s *Store) DeclineInput(id string, by Principal, note string, record func(InputRequest) []AuditEntry) (InputRequest, error) {
	r, _, _, err := s.answerInput(id, by, func(r *InputRequest) { r.State, r.Note = InputDeclined, note }, record)
	return r, err
}

// KeepInputAnswer keeps the status the call of a filled request answered, and answer: what whoever asked may read
// of the rest, which is never the whole of it.
func (s *Store) KeepInputAnswer(id string, status int, answer []byte) (InputRequest, error) {
	var r InputRequest
	err := s.db.Update(func(tx kv.Tx) error {
		var ok bool
		if r, _, ok = inputIn(tx, id, s.now()); !ok || r.State != InputDone {
			return ErrNotFound // its agent was removed meanwhile, by the call itself perhaps
		}
		var err error
		if r.Answer, err = s.sealInput(r, "answer", answer); err != nil {
			return err
		}
		r.Status = status
		return putInput(tx, r)
	})
	return r, err
}

// PruneInputs forgets the input requests and the access requests whose time is over.
func (s *Store) PruneInputs() (int, error) {
	n := 0
	err := s.db.Update(func(tx kv.Tx) error {
		inputs, err := pruneInputs(tx, s.now())
		if err != nil {
			return err
		}
		access, err := pruneAccessRequests(tx, s.now())
		n = inputs + access
		return err
	})
	return s.deleted(n, err)
}

func pruneInputs(tx kv.Tx, now time.Time) (int, error) {
	return deleteInputs(tx, func(r InputRequest) bool { return !now.Before(r.gone()) })
}

// deleteInputs deletes the requests that go says.
func deleteInputs(tx kv.Tx, goes func(InputRequest) bool) (int, error) {
	var keys [][]byte
	tx.Range(bucketInputs, kv.Range{}, func(k, v []byte) bool {
		var r InputRequest
		if json.Unmarshal(v, &r) == nil && goes(r) {
			keys = append(keys, slices.Clone(k))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucketInputs, k); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}

// forgetInputs takes a person out of the requests kept: those that named them ask the asker's own person.
func forgetInputs(tx kv.Tx, username string) error {
	var changed []InputRequest
	tx.Range(bucketInputs, kv.Range{}, func(_, v []byte) bool {
		var r InputRequest
		if json.Unmarshal(v, &r) == nil && (r.To == username || r.By == username) {
			changed = append(changed, r)
		}
		return true
	})
	for _, r := range changed {
		if r.To == username {
			r.To = ""
		}
		if r.By == username {
			r.By = noCreator
		}
		if err := putInput(tx, r); err != nil {
			return err
		}
	}
	return nil
}
