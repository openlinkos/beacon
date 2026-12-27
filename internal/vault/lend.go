package vault

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// Secrets for a command or a file on a machine: the vault gives their values to the bastion, never to the
// caller, with what to take out of everything the command prints. A use grant is enough, as for Use.

type runKey struct{}

type runOn struct{ run, reason string }

// WithRun is ctx for a request made for an agent run, and why (store.RunHeader): what the vault records of
// it says both.
func WithRun(ctx context.Context, run, reason string) context.Context {
	return context.WithValue(ctx, runKey{}, runOn{run, store.CleanReason(reason)})
}

func runOf(ctx context.Context) (run, reason string) {
	r, _ := ctx.Value(runKey{}).(runOn)
	return r.run, r.reason
}

// CauseOf is what WithRun said of ctx, for the records a place makes itself.
func CauseOf(ctx context.Context) store.Cause {
	run, reason := runOf(ctx)
	return store.Cause{Run: run, Reason: reason}
}

// SecretField names a secret: a field of an item. No field is the item's own secret: a login's password, an
// API credential's secret, an SSH key's private key.
type SecretField struct {
	Item  string
	Field string
}

// Place is where the vault's secrets are lent to: a machine and the session there, for a command or a file.
type Place struct {
	Machine string
	Session string
	For     string // a command, a file
	Quiet   bool   // the chat has heard of it already: another machine of the same job
}

// Lent is a field's value for a command or a file. Name and Field are what the records of the bastion may
// say of it, whose readers may not see the item: of an item in someone's own vault, no name, and of its
// custom fields neither.
type Lent struct {
	Item  string
	Name  string
	Field string
	Value string
}

// maxLent is the most secrets one command or file takes.
const maxLent = 20

// MayLend refuses what Lend would, before there is a session: an item that is not there for p, a field it
// does not have. Nothing leaves the vault, so nothing is recorded.
func (s *Service) MayLend(p store.Principal, want []SecretField) error {
	if err := s.limits.take("use:"+p.Key(), 120, time.Minute); err != nil {
		return err
	}
	rows, err := s.lendable(p, want)
	if err != nil {
		return err
	}
	_, _, err = s.lend(rows, want)
	return err
}

// lendable are the items named, each for its place in want, that p may use.
func (s *Service) lendable(p store.Principal, want []SecretField) (rows []itemRow, err error) {
	if err := lendInput(p, want); err != nil {
		return nil, err
	}
	err = s.read(p, func(st *state, w who) error {
		rows, err = st.lendable(w, want)
		return err
	})
	return rows, err
}

func lendInput(p store.Principal, want []SecretField) error {
	switch {
	case len(want) == 0 || len(want) > maxLent:
		return inputErr("a command or a file takes 1 to 20 secrets")
	case p.Device():
		return ErrDenied
	}
	return nil
}

func (st *state) lendable(w who, want []SecretField) ([]itemRow, error) {
	rows := make([]itemRow, 0, len(want))
	for _, f := range want {
		it := st.item(f.Item)
		if it == nil || !st.visible(w, it) || !it.Deleted.IsZero() {
			return nil, w.notFound()
		}
		if it.Reprompt && w.agent == nil { // as gate: their password again, which a command has no place for
			return nil, inputErr("this item asks for your password each time, so it cannot be put into a command or a file")
		}
		rows = append(rows, *it)
	}
	return rows, nil
}

// Lend gives the values of the fields named to a command or a file on a machine, with the secrets to take
// out of what it prints. A person needs to see each item; an agent a live grant on it, in any mode. The
// audit records, one an item, say the machine and the session and are committed before a value is unsealed.
func (s *Service) Lend(ctx context.Context, p store.Principal, via string, to Place, want []SecretField) ([]Lent, []mask.Secret, error) {
	if err := lendInput(p, want); err != nil {
		return nil, nil, err
	}
	var rows []itemRow
	err := s.write(ctx, &p, func(st *state, w who) error {
		var err error
		if rows, err = st.lendable(w, want); err != nil {
			return err
		}
		st.uses = true
		seen := map[string]bool{}
		for i := range rows {
			it := &rows[i]
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			var fields []string
			for j, f := range want {
				if rows[j].ID == it.ID {
					if name := fieldName(it.Type, f.Field); !slices.Contains(fields, name) {
						fields = append(fields, name)
					}
				}
			}
			e := w.innerEvent(via, "vault.item.use", it, strings.Join(fields, ", ")+" for "+to.For+" on "+to.Machine+st.borrowedNote(w, it))
			mark := store.VaultPersonal
			if it.Owner == "" {
				mark = store.VaultShared
			}
			e.Context = store.VaultPlace(mark, to.Machine, to.Session)
			st.record(e)
			if w.agent != nil && !to.Quiet && it.Owner == "" { // as echo: nothing of a personal item
				st.tell(lentWords(st.lang, w.name(), fields, it.Name, to))
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return s.lend(rows, want)
}

// lend reads the fields named out of the rows they are in, and what to mask of those items.
func (s *Service) lend(rows []itemRow, want []SecretField) ([]Lent, []mask.Secret, error) {
	out := make([]Lent, 0, len(want))
	var masks []mask.Secret
	for i, f := range want {
		it := &rows[i]
		c, err := s.unseal(it)
		if err != nil {
			return nil, nil, err
		}
		v, err := fieldOf(it.Type, &c, f.Field, func() (string, error) { code, err := s.totpNow(str(c.Login.TOTP)); return code.Code, err })
		if err != nil {
			return nil, nil, err
		}
		l := Lent{Item: it.ID, Name: it.Name, Field: fieldName(it.Type, f.Field), Value: v.value}
		if it.Owner != "" {
			l.Name = ""
			if v.custom {
				l.Field = ""
			}
		}
		if v.secret {
			if err := v.long(); err != nil {
				return nil, nil, err
			}
			masks = append(masks, mask.Secret{Value: v.value, Label: labelOf(it)})
		}
		out = append(out, l)
		masks = append(masks, maskOf(labelOf(it), &c)...)
	}
	return out, masks, nil
}

// Take is a field of a revealed item, named as a command names it, for a command its reader runs on their
// own machine, with what to take out of what that prints.
func (it Item) Take(field string) (string, []mask.Secret, error) {
	if it.Content == nil {
		return "", nil, inputErr("the item has no field to use")
	}
	v, err := fieldOf(it.Type, it.Content, field, func() (string, error) {
		if it.TOTP == nil {
			return "", inputErr("the item's TOTP secret gives no code")
		}
		return it.TOTP.Code, nil
	})
	if err != nil {
		return "", nil, err
	}
	label := "[secret:" + it.Name + "]"
	masks := maskOf(label, it.Content)
	if v.secret {
		if err := v.long(); err != nil {
			return "", nil, err
		}
		masks = append(masks, mask.Secret{Value: v.value, Label: label})
	}
	return v.value, masks, nil
}

// labelOf is what stands in the place of an item's secrets. The records it stands in have readers who may
// not see the item, so one in someone's own vault is named by the beginning of its id.
func labelOf(it *itemRow) string {
	if it.Owner != "" {
		return "[secret:" + it.ID[:8] + "]"
	}
	return "[secret:" + it.Name + "]"
}

// maskOf is what to take out of an answer or an output of an item, for label: its secrets, the passwords it had
// before, and a login's as HTTP Basic sends it.
func maskOf(label string, c *Content) []mask.Secret {
	var out []mask.Secret
	for _, v := range secretsOf(c) {
		out = append(out, mask.Secret{Value: v, Label: label})
	}
	if c.Login != nil && str(c.Login.Password) != "" {
		out = append(out, mask.Secret{Value: base64.StdEncoding.EncodeToString([]byte(str(c.Login.Username) + ":" + str(c.Login.Password))), Label: label})
	}
	for _, h := range c.PasswordHistory {
		out = append(out, mask.Secret{Value: h.Password, Label: strings.TrimSuffix(label, "]") + ", earlier]"})
	}
	return out
}

// fieldName is the field a request names, or for none the item's own secret; "" for an item without one.
func fieldName(typ, field string) string {
	if field != "" {
		return field
	}
	return map[string]string{TypeLogin: "password", TypeAPI: "secret", TypeSSHKey: "private_key"}[typ]
}

type fieldValue struct {
	name   string
	value  string
	secret bool // whoever sees the item without its secrets does not see it
	custom bool
}

// long refuses a value that is too short to be told from the rest of an output.
func (v fieldValue) long() error {
	if len(strings.TrimSpace(v.value)) < mask.Shortest {
		return inputErr("the value of " + quoteName(v.name) + " is shorter than 4 characters, so it could not be kept out of the record")
	}
	return nil
}

// fieldOf is a field of an item of type typ for a command: one of the type's own, a login's TOTP as its
// code now, or a custom field by its name.
func fieldOf(typ string, c *Content, field string, code func() (string, error)) (fieldValue, error) {
	var own []fieldValue
	add := func(name string, value *string, secret bool) {
		if str(value) != "" {
			own = append(own, fieldValue{name: name, value: *value, secret: secret})
		}
	}
	if l := c.Login; l != nil {
		add("password", l.Password, true)
		add("username", l.Username, false)
		if str(l.TOTP) != "" {
			own = append(own, fieldValue{name: "totp", secret: true})
		}
	}
	if k := c.SSHKey; k != nil {
		add("private_key", k.PrivateKey, true)
		add("public_key", k.PublicKey, false)
	}
	if a := c.API; a != nil {
		add("secret", a.Secret, true)
	}
	if d := c.Card; d != nil {
		add("number", d.Number, true)
		add("code", d.Code, true)
		add("cardholder_name", d.CardholderName, false)
		add("exp_month", d.ExpMonth, false)
		add("exp_year", d.ExpYear, false)
	}
	if d := c.Identity; d != nil {
		add("ssn", d.SSN, true)
		add("passport_number", d.PassportNumber, true)
		add("license_number", d.LicenseNumber, true)
	}
	for _, f := range c.Fields {
		if f.Type != FieldLinked && f.Name != "" && str(f.Value) != "" {
			own = append(own, fieldValue{name: f.Name, value: *f.Value, secret: f.Type == FieldHidden, custom: true})
		}
	}
	name := fieldName(typ, field)
	names := make([]string, 0, len(own))
	for _, v := range own {
		if v.name != name || name == "" {
			names = append(names, v.name)
			continue
		}
		if v.name == "totp" && !v.custom {
			now, err := code()
			if err != nil {
				return fieldValue{}, err
			}
			v.value = now
		}
		return v, nil
	}
	if len(names) == 0 {
		return fieldValue{}, inputErr("the item has no field to use")
	}
	return fieldValue{}, inputErr("the item has no field " + quoteName(name) + "; it has " + strings.Join(names, ", "))
}
