package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Account templates, as JumpServer's: a machine account described once, its name (deploy, ops) and a
// note on what it may do there, then added to many machines at once (sshgate's ApplyAccountTemplate).
// A template holds no secret: machines trust Beacon's certificate authority, so there is no password or
// key to keep. Its machines are those with an account of its name; removing it leaves their accounts as
// they are.

var bucketAccountTemplates = []byte("account_templates")

// MaxAccountTemplates is how many account templates Beacon keeps at most.
const MaxAccountTemplates = 200

// AccountTemplate is a machine account to add to machines: Name is the account's name, Note what it may
// do there.
type AccountTemplate struct {
	Name      string    `json:"name"`
	Note      string    `json:"note,omitempty"`
	Created   time.Time `json:"created"`
	CreatedBy string    `json:"created_by,omitempty"`
	Updated   time.Time `json:"updated,omitzero"`
	UpdatedBy string    `json:"updated_by,omitempty"`
}

// Account returns the machine account the template adds.
func (t AccountTemplate) Account() MachineAccount { return MachineAccount{Name: t.Name, Note: t.Note} }

// ErrBadTemplate is an account template that cannot be kept.
var ErrBadTemplate = errors.New("invalid account template")

// AccountTemplates lists the account templates, by name.
func (s *Store) AccountTemplates() []AccountTemplate {
	var out []AccountTemplate
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketAccountTemplates, kv.Range{}, func(_, v []byte) bool {
			var t AccountTemplate
			if json.Unmarshal(v, &t) == nil {
				out = append(out, t)
			}
			return true
		})
		return nil
	})
	return out
}

// AccountTemplate returns the account template of name.
func (s *Store) AccountTemplate(name string) (AccountTemplate, bool) {
	var t AccountTemplate
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketAccountTemplates, []byte(name)); v != nil {
			ok = json.Unmarshal(v, &t) == nil
		}
		return nil
	})
	return t, ok
}

// SaveAccountTemplate adds the template t (add) or changes the note of the one of its name, with its
// audit entry in the same write: ErrExists for one added again, ErrNotFound for one changed that is none.
func (s *Store) SaveAccountTemplate(t AccountTemplate, add bool, actor, via string) (AccountTemplate, error) {
	t.Name, t.Note = strings.TrimSpace(t.Name), strings.TrimSpace(t.Note)
	switch {
	case !ValidMachineUser(t.Name):
		return AccountTemplate{}, fmt.Errorf("%w: %q is not an account name: lower case letters, digits, dots, dashes and underscores", ErrBadTemplate, t.Name)
	case utf8.RuneCountInString(t.Note) > 200 || strings.ContainsAny(t.Note, "\r\n"):
		return AccountTemplate{}, fmt.Errorf("%w: the note is one line of at most 200 characters", ErrBadTemplate)
	}
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		action := "account_template_update"
		v := tx.Get(bucketAccountTemplates, []byte(t.Name))
		switch {
		case add && v != nil:
			return fmt.Errorf("%w: an account template called %s is there already", ErrExists, t.Name)
		case add && tx.Count(bucketAccountTemplates) >= MaxAccountTemplates:
			return fmt.Errorf("%w: Beacon keeps at most %d account templates", ErrBadTemplate, MaxAccountTemplates)
		case add:
			action = "account_template_add"
			t.Created, t.CreatedBy, t.Updated, t.UpdatedBy = s.now().UTC(), actor, time.Time{}, ""
		case v == nil:
			return fmt.Errorf("%w: no account template %q", ErrNotFound, t.Name)
		default:
			var old AccountTemplate
			if err := json.Unmarshal(v, &old); err != nil {
				return err
			}
			if old.Note == t.Note {
				t = old
				return nil
			}
			t.Created, t.CreatedBy, t.Updated, t.UpdatedBy = old.Created, old.CreatedBy, s.now().UTC(), actor
		}
		b, err := json.Marshal(t)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketAccountTemplates, []byte(t.Name), b); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Action: action,
			Object: "account_template:" + t.Name, Detail: t.Note})
	})
	return t, err
}

// DeleteAccountTemplate removes the account template of name, with its audit entry in the same write.
// The accounts it added stay on their machines.
func (s *Store) DeleteAccountTemplate(name, actor, via string) error {
	return s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		if tx.Get(bucketAccountTemplates, []byte(name)) == nil {
			return fmt.Errorf("%w: no account template %q", ErrNotFound, name)
		}
		if err := tx.Delete(bucketAccountTemplates, []byte(name)); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Action: "account_template_remove",
			Object: "account_template:" + name, Detail: "the accounts it added stay on their machines"})
	})
}
