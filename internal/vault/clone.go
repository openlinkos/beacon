package vault

import (
	"context"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// CloneInput says where an item's copy goes: the caller's own vault (no collections; an agent's: its owner's), or collections
// they may edit; under a name (none: the item's, with " - Clone"), in a folder of the caller's own (none:
// the folder they keep the item in). A person gives their password for a reprompt item.
type CloneInput struct {
	Name          *string   `json:"name,omitempty"`
	CollectionIDs *[]string `json:"collection_ids,omitempty"`
	FolderID      *string   `json:"folder_id,omitempty"`
	Password      string    `json:"password,omitempty"`
}

// cloneName is the name a copy gets unless the caller gives one, as Bitwarden's clients name it.
func cloneName(name string) string {
	const suffix = " - Clone"
	for utf8.RuneCountInString(name)+len(suffix) > 200 {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name + suffix
}

// Clone copies an item as a new one: everything the person may see of it, its secrets only when they
// may reveal them (view or more), never its attachments, its passkeys or its password history. Copying secrets asks
// what a reveal asks: a person's password again for a reprompt item. An item seen through emergency access
// or in the trash cannot be cloned, and a browser extension clones none. Recorded on both items.
func (s *Service) Clone(ctx context.Context, p store.Principal, via, id string, in CloneInput) (Item, error) {
	if p.Device() {
		return Item{}, ErrDenied
	}
	var name string
	if in.Name != nil {
		var err error
		if name, err = validName(*in.Name); err != nil {
			return Item{}, err
		}
	}
	// Whether the copy takes secrets, to ask first what a reveal asks; decided again where it is written.
	gated := false
	err := s.read(p, func(st *state, w who) error {
		it, err := st.cloneable(w, id)
		if err != nil {
			return err
		}
		if st.itemAccess(w, it).canSecrets() {
			c, err := s.unseal(it)
			if err != nil {
				return err
			}
			gated = len(secretsOf(&c)) > 0
		}
		return nil
	})
	if err != nil {
		return Item{}, err
	}
	if gated {
		if err := s.gate(p, id, in.Password); err != nil {
			return Item{}, err
		}
	}
	var out Item
	err = s.write(ctx, &p, func(st *state, w who) error {
		it, err := st.cloneable(w, id)
		if err != nil {
			return err
		}
		c, err := s.unseal(it)
		if err != nil {
			return err
		}
		withSecrets := st.itemAccess(w, it).canSecrets()
		if !withSecrets {
			c = withoutSecrets(c)
		} else if len(secretsOf(&c)) > 0 && !gated {
			return ErrConflict // it gained secrets since they were asked for
		}
		c.PasswordHistory = nil
		if c.Login != nil {
			c.Login.Passkeys = nil // a passkey is one credential of one site, as Bitwarden's clone leaves it out
		}
		if err := s.validate(it.Type, &c); err != nil {
			return err
		}
		next := &itemRow{ID: newID(), Schema: schema, Type: it.Type, Name: name, Reprompt: it.Reprompt, Created: st.now,
			CreatedBy: w.name(), Updated: st.now, UpdatedBy: w.name(), Version: 1}
		if next.Name == "" {
			next.Name = cloneName(it.Name)
		}
		if err := st.place(w, next, in.CollectionIDs); err != nil {
			return err
		}
		if secretOf(&c) != "" {
			next.PasswordChanged = it.PasswordChanged // the password is as old as the original's
			if next.PasswordChanged.IsZero() {
				next.PasswordChanged = st.now
			}
		}
		if err := st.finish(next, &c); err != nil {
			return err
		}
		var kept prefs
		if st.vaultAccess(w).canEdit() {
			kept.Folder = st.prefs(w.user, it.ID).Folder
		}
		if err := st.setItemPrefs(w, via, next.ID, kept, marks{folder: in.FolderID}); err != nil {
			return err
		}
		// each by the other's id: who sees one may not see the other
		detail := "as " + next.ID
		if !withSecrets {
			detail += ", without secrets"
		}
		st.uses = gated
		st.record(w.itemEvent(via, "vault.item.clone", it, detail, detail))
		st.record(w.itemEvent(via, "vault.item.create", next, next.Name+" (a clone of "+it.ID+")", "a clone of "+it.ID))
		st.echo(w, "vault.item.clone", it, via)
		st.echo(w, "vault.item.create", next, via)
		out = st.view(w, next)
		return nil
	})
	return out, err
}

// cloneable is the item w may clone: one they see, of their own or shared with them, out of the trash.
func (st *state) cloneable(w who, id string) (*itemRow, error) {
	it := st.item(id)
	switch {
	case it == nil || !st.visible(w, it):
		return nil, w.notFound()
	case st.borrowed(w, it):
		return nil, ErrDenied // emergency access reads a vault; it copies nothing out of it
	case !it.Deleted.IsZero():
		return nil, inputErr("restore the item from the trash before cloning it")
	}
	return it, nil
}
