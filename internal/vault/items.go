package vault

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

const schema = 2

// itemRow is an item as stored: what lists show in the clear, the rest sealed.
type itemRow struct {
	ID              string          `json:"id"`
	Schema          int             `json:"schema"`
	Type            string          `json:"type"`
	Name            string          `json:"name"`
	Owner           string          `json:"owner,omitempty"`
	Collections     []string        `json:"collections,omitempty"`
	Summary         Summary         `json:"summary"`
	Reprompt        bool            `json:"reprompt,omitempty"`
	Version         int64           `json:"version"`
	Created         time.Time       `json:"created"`
	CreatedBy       string          `json:"created_by,omitempty"`
	Updated         time.Time       `json:"updated"`
	UpdatedBy       string          `json:"updated_by,omitempty"`
	PasswordChanged time.Time       `json:"password_changed,omitzero"`
	Deleted         time.Time       `json:"deleted,omitzero"`
	DeletedBy       string          `json:"deleted_by,omitempty"`
	Sealed          []byte          `json:"sealed"`
	Attachments     []attachmentRow `json:"attachments,omitempty"`
	// Keys holds a login's passkeys' private keys, sealed apart from its content (passkeys.go).
	Keys []byte `json:"keys,omitempty"`
	// UseSuspended is when an answer to a request held its secret: nobody who may not read it uses it in one since,
	// until its use is resumed (use.go).
	UseSuspended time.Time `json:"use_suspended,omitzero"`
}

func sealContext(id, typ string) string { return "beacon/vault/item/v2\x00" + id + "\x00" + typ }

func (s *Service) seal(it *itemRow, c *Content) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	defer clear(b)
	it.Sealed, err = secrets.SealValue(s.aead, b, sealContext(it.ID, it.Type))
	return err
}

func (s *Service) unseal(it *itemRow) (Content, error) {
	b, err := secrets.UnsealValue(s.aead, it.Sealed, sealContext(it.ID, it.Type))
	if err != nil {
		return Content{}, ErrState
	}
	defer clear(b)
	var c Content
	if json.Unmarshal(b, &c) != nil {
		return Content{}, ErrState
	}
	return c, nil
}

// Item is an item as people and agents see it. A list leaves out Content; a detail has it without
// secrets; a reveal has it whole.
type Item struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	Name          string   `json:"name"`
	Owner         string   `json:"owner,omitempty"`
	CollectionIDs []string `json:"collection_ids"`
	FolderID      string   `json:"folder_id,omitempty"`
	Favourite     bool     `json:"favourite"`
	// ArchivedAt is when the person archived the item, as Bitwarden's archive: out of their lists, search and
	// browser extension, unless they ask for the archive; their own, as a favourite is.
	ArchivedAt           time.Time  `json:"archived_at,omitzero"`
	Reprompt             bool       `json:"reprompt"`
	Permission           string     `json:"permission,omitempty"`
	Grant                *GrantMode `json:"grant,omitempty"`
	Summary              Summary    `json:"summary"`
	Revision             int64      `json:"revision"`
	CreatedAt            time.Time  `json:"created_at"`
	CreatedBy            string     `json:"created_by,omitempty"`
	UpdatedAt            time.Time  `json:"updated_at"`
	UpdatedBy            string     `json:"updated_by,omitempty"`
	PasswordChangedAt    time.Time  `json:"password_changed_at,omitzero"`
	DeletedAt            time.Time  `json:"deleted_at,omitzero"`
	DeletedBy            string     `json:"deleted_by,omitempty"`
	UseSuspendedAt       time.Time  `json:"use_suspended_at,omitzero"` // when its use in requests stopped for who may not read it (ResumeUse)
	PasswordHistoryCount int        `json:"password_history_count,omitempty"`
	TOTP                 *TOTPCode  `json:"totp,omitempty"` // a reveal's current code
	// SameHost, in a list for a web page's address, says that one of the login's addresses that match it
	// is on the page's own host (uri.go): what a browser extension fills when a page loads.
	SameHost    bool         `json:"same_host,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	// Links are the places that have the item's value from the vault (links.go).
	Links []LinkView `json:"links,omitempty"`
	*Content
}

// GrantMode is how an agent holds an item: the strongest of the grants that give it, in the mode it gives
// now. An agent that holds the item by its role has none.
type GrantMode struct {
	Mode  string    `json:"mode"`
	Until time.Time `json:"until"`
}

type prefs struct {
	Folder    string    `json:"folder,omitempty"`
	Favourite bool      `json:"favourite,omitempty"`
	Archived  time.Time `json:"archived,omitzero"` // when the person archived it: out of their lists and their browser extension's
}

func prefKey(user, id string) []byte   { return []byte(user + "\x00i\x00" + id) }
func folderKey(user, id string) []byte { return []byte(user + "\x00f\x00" + id) }

func (st *state) prefs(user, id string) prefs {
	var p prefs
	if b := st.tx.Get(personal, prefKey(user, id)); b != nil {
		_ = json.Unmarshal(b, &p)
	}
	return p
}

func (st *state) setPrefs(user, id string, p prefs) error {
	if p == (prefs{}) {
		return st.tx.Delete(personal, prefKey(user, id))
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return st.tx.Put(personal, prefKey(user, id), b)
}

func (st *state) view(w who, it *itemRow) Item {
	v := Item{ID: it.ID, Type: it.Type, Name: it.Name, Owner: it.Owner, CollectionIDs: slices.Clone(it.Collections),
		Reprompt: it.Reprompt, Summary: it.Summary, Revision: it.Version, CreatedAt: it.Created, CreatedBy: it.CreatedBy,
		UpdatedAt: it.Updated, UpdatedBy: it.UpdatedBy, PasswordChangedAt: it.PasswordChanged, DeletedAt: it.Deleted, DeletedBy: it.DeletedBy,
		UseSuspendedAt: it.UseSuspended}
	if v.CollectionIDs == nil {
		v.CollectionIDs = []string{}
	}
	a, by := st.itemHold(w, it)
	if by != nil {
		v.Grant = &GrantMode{Mode: by.Mode, Until: by.Until}
	}
	v.Permission = permName(a)
	if !a.canSecrets() {
		v.Summary.HasTOTP = false
	}
	if len(it.Attachments) > 0 {
		v.Attachments = attachmentViews(it)
	}
	v.Links = st.itemLinks(it)
	if st.vaultAccess(w).sees() { // an agent sees its person's marks with a grant on their personal vault
		p := st.prefs(w.user, it.ID)
		v.FolderID, v.Favourite, v.ArchivedAt = p.Folder, p.Favourite, p.Archived
	}
	return v
}

// ---- reading

// Filter narrows a list of items.
type Filter struct {
	Type       string
	Folder     string // a folder id, or "none" for items in no folder
	Collection string // a collection id, or "personal" for the caller's own vault
	// Nested widens Collection to the collections nested under it by name, as Bitwarden nests them
	// ("Ops/Databases" under "Ops"), of those the caller sees.
	Nested    bool
	Favourite bool
	Archived  bool // only the items the caller archived, out of the trash; without it, none of them
	Trash     bool
	Search    string
	URI       string // a web page's address: only logins with an address that matches it (uri.go)
	RPID      string // a relying party ID: only logins with a passkey for it (passkeys.go)

	within map[string]bool // Collection with those nested under it, when Nested
}

// inCollection reports whether an item in collections ids is in the collection f names, or, when
// Nested, in one nested under it.
func (f Filter) inCollection(ids []string) bool {
	return slices.ContainsFunc(ids, func(id string) bool { return id == f.Collection || f.within[id] })
}

func (f Filter) admits(v Item, it *itemRow) bool {
	if f.Trash != !it.Deleted.IsZero() || !f.Trash && f.Archived != !v.ArchivedAt.IsZero() {
		return false
	}
	switch {
	case f.Type != "" && v.Type != f.Type,
		f.Favourite && !v.Favourite,
		f.Folder == "none" && v.FolderID != "",
		f.Folder != "" && f.Folder != "none" && v.FolderID != f.Folder,
		f.Collection == "personal" && v.Owner == "",
		f.Collection != "" && f.Collection != "personal" && !f.inCollection(v.CollectionIDs):
		return false
	}
	if f.RPID != "" && (it.Type != TypeLogin || !slices.ContainsFunc(it.Summary.Passkeys, func(k PasskeySummary) bool { return k.RPID == f.RPID })) {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(f.Search)); q != "" {
		hay := strings.ToLower(strings.Join([]string{v.Name, v.Summary.Username, v.Summary.Endpoint, v.Summary.IdentityName,
			v.Summary.CardBrand, v.Summary.CardLast4, v.Summary.Fingerprint}, "\x00"))
		for _, u := range v.Summary.URIs {
			hay += "\x00" + strings.ToLower(u.URI)
		}
		if !strings.Contains(hay, q) {
			return false
		}
	}
	return true
}

// List returns the items p may see that f admits, by name: a person's own and their collections'; for an
// agent, those its grants or its role give it (in the trash, those it may edit). A browser extension's device credential
// lists logins only, never the trash nor the archive, so that it never offers an archived login.
func (s *Service) List(p store.Principal, f Filter) ([]Item, error) {
	if p.Device() {
		f.Type, f.Trash, f.Archived = TypeLogin, false, false
	}
	var pg page
	if f.URI != "" {
		var ok bool
		if pg, ok = parsePage(f.URI); !ok {
			return nil, inputErr("uri is a web page's address of at most 4096 characters")
		}
	}
	out := []Item{}
	err := s.read(p, func(st *state, w who) error {
		if f.URI != "" && w.person() {
			pg.equivalent = st.prefsOf(w.user).equivalents(pg.domain)
		}
		if f.Nested {
			f.within = st.nestedUnder(w, f.Collection)
		}
		st.eachItem(func(it *itemRow) {
			if !st.visible(w, it) || st.borrowed(w, it) {
				return
			}
			v := st.view(w, it)
			if f.admits(v, it) && (f.URI == "" || it.Type == TypeLogin && matchesAny(it.Summary.URIs, pg)) {
				v.SameHost = f.URI != "" && sameHost(it.Summary.URIs, pg)
				out = append(out, v)
			}
		})
		return nil
	})
	slices.SortFunc(out, func(a, b Item) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, err
}

// borrowed reports whether it is someone else's personal item that w sees through emergency access:
// it stays out of w's own lists, folders and reports, and w may only read it.
func (st *state) borrowed(w who, it *itemRow) bool {
	return it.Owner != "" && it.Owner != w.user
}

// borrowedNote is what an audit record of w's look at it adds when it came through emergency access.
func (st *state) borrowedNote(w who, it *itemRow) string {
	if st.borrowed(w, it) {
		return " (emergency access to " + it.Owner + "'s vault)"
	}
	return ""
}

func (st *state) visible(w who, it *itemRow) bool { return st.itemAccess(w, it).sees() }

// Get returns one item with its content, without secrets.
func (s *Service) Get(p store.Principal, id string) (Item, error) {
	var out Item
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		c, err := s.unseal(it)
		if err != nil {
			return err
		}
		out = st.view(w, it)
		visible := withoutSecrets(c)
		out.Content = &visible
		out.PasswordHistoryCount = len(c.PasswordHistory)
		return nil
	})
	return out, err
}

// ---- writing

// ItemInput creates or changes an item. On a change, what is left out stays as it is; an empty string
// clears a field. A hidden custom field sent without a value keeps the value of the field of that name.
type ItemInput struct {
	Type          string    `json:"type,omitempty"`
	Name          *string   `json:"name,omitempty"`
	Reprompt      *bool     `json:"reprompt,omitempty"`
	CollectionIDs *[]string `json:"collection_ids,omitempty"`
	FolderID      *string   `json:"folder_id,omitempty"`
	Favourite     *bool     `json:"favourite,omitempty"`
	Archived      *bool     `json:"archived,omitempty"`
	GenerateKey   bool      `json:"generate_key,omitempty"` // an SSH key item: make a new Ed25519 pair
	Revision      int64     `json:"revision,omitempty"`
	Password      string    `json:"password,omitempty"` // the person's own, to turn Reprompt off
	Content
}

func (in ItemInput) contentOnly() bool {
	return in.Type == "" && in.Name == nil && in.Reprompt == nil && in.CollectionIDs == nil && !in.GenerateKey &&
		reflect.ValueOf(in.Content).IsZero()
}

// CreateItem adds an item to the person's own vault, or to collections they may edit. What an agent makes
// without naming a collection belongs to its owner, in whose personal vault it needs an edit grant.
func (s *Service) CreateItem(ctx context.Context, p store.Principal, via string, in ItemInput) (Item, error) {
	if !slices.Contains(Types, in.Type) {
		return Item{}, inputErr("the type is login, note, card, identity, ssh_key or api")
	}
	name, err := validName(str(in.Name))
	if err != nil {
		return Item{}, err
	}
	c := in.Content
	c.PasswordHistory = nil
	c.Login = withoutPasskeys(c.Login)
	if in.GenerateKey {
		if in.Type != TypeSSHKey {
			return Item{}, inputErr("only an SSH key item can generate a key")
		}
		c.SSHKey, err = generateSSHKey()
		if err != nil {
			return Item{}, err
		}
	}
	if err := s.validate(in.Type, &c); err != nil {
		return Item{}, err
	}
	var out Item
	err = s.write(ctx, &p, func(st *state, w who) error {
		it := &itemRow{ID: newID(), Schema: schema, Type: in.Type, Name: name, Created: st.now, CreatedBy: w.name(),
			Updated: st.now, UpdatedBy: w.name(), Version: 1}
		if in.Reprompt != nil {
			it.Reprompt = *in.Reprompt
		}
		if err := st.place(w, it, in.CollectionIDs); err != nil {
			return err
		}
		if secretOf(&c) != "" {
			it.PasswordChanged = st.now
		}
		if err := st.finish(it, &c); err != nil {
			return err
		}
		if err := st.setItemPrefs(w, via, it.ID, prefs{}, in.marks()); err != nil {
			return err
		}
		st.record(w.itemEvent(via, "vault.item.create", it, it.Name, ""))
		st.echo(w, "vault.item.create", it, via)
		out = st.view(w, it)
		return nil
	})
	return out, err
}

// place puts a new item in the personal vault of w's person, or in collections w may edit.
func (st *state) place(w who, it *itemRow, collections *[]string) error {
	if collections == nil || len(*collections) == 0 {
		if !st.vaultAccess(w).canEdit() {
			return w.lacksVault(PermEdit)
		}
		it.Owner = w.user
		return nil
	}
	ids := slices.Compact(slices.Sorted(slices.Values(*collections)))
	for _, id := range ids {
		if st.colls[id] == nil {
			return ErrNotFound
		}
		if !st.collAccess(w, id).canEdit() {
			return w.lacks(PermEdit)
		}
	}
	it.Collections = ids
	return nil
}

// finish seals c into it, refreshes the summary, and saves it, refusing a secret in the name, the
// username, an address or the endpoint.
func (st *state) finish(it *itemRow, c *Content) error {
	it.Summary = summarise(it.Type, c)
	if secretsInPlainSight(it.Name, it.Summary, c) {
		return inputErr("a secret appears in the name, username, URI or endpoint")
	}
	if err := st.s.seal(it, c); err != nil {
		return err
	}
	return st.saveItem(it)
}

// marks are what a person keeps of their own on an item they see, as ItemInput gives them: its folder,
// whether it is a favourite and whether it is archived; nil leaves each as it is.
type marks struct {
	folder              *string
	favourite, archived *bool
}

func (in ItemInput) marks() marks { return marks{in.FolderID, in.Favourite, in.Archived} }

// mayMark checks that w may set marks m over p. They are a person's own, and they need only see the item.
// Their agent files and archives for them with an edit grant on their personal vault; what their favourites
// are stays theirs to say.
func (st *state) mayMark(w who, p prefs, m marks) error {
	switch {
	case w.agent == nil || m == marks{}:
		return nil
	case !st.vaultAccess(w).canEdit():
		return w.lacksVault(PermEdit)
	case m.favourite != nil && *m.favourite != p.Favourite:
		return personOnly(w.p)
	}
	return nil
}

// setItemPrefs sets the marks m of w's person on item id over p; archiving it, or taking it out of the
// archive, is recorded.
func (st *state) setItemPrefs(w who, via, id string, p prefs, m marks) error {
	if err := st.mayMark(w, p, m); err != nil {
		return err
	}
	if m.folder != nil {
		if *m.folder != "" && st.tx.Get(personal, folderKey(w.user, *m.folder)) == nil {
			return ErrNotFound
		}
		p.Folder = *m.folder
	}
	if m.favourite != nil {
		p.Favourite = *m.favourite
	}
	if m.archived != nil && *m.archived == p.Archived.IsZero() {
		action := "vault.item.unarchive"
		p.Archived = time.Time{}
		if *m.archived {
			p.Archived, action = st.now, "vault.item.archive"
		}
		if it := st.item(id); it != nil {
			st.record(w.itemEvent(via, action, it, it.Name, ""))
		} else { // one of this change, not saved yet
			st.record(marked(w.event(via, action, id, ""), store.VaultOpen))
		}
	}
	return st.setPrefs(w.user, id, p)
}

func secretOf(c *Content) string {
	switch {
	case c.Login != nil:
		return str(c.Login.Password)
	case c.API != nil:
		return str(c.API.Secret)
	}
	return ""
}

// UpdateItem changes an item at its current revision. Folder, favourite and archive are the person's own and
// need only that they see the item; the rest needs edit. An item that asks for the password every time asks
// for it to stop asking too, or a session left open could turn that off and reveal it.
func (s *Service) UpdateItem(ctx context.Context, p store.Principal, via, id string, in ItemInput) (Item, error) {
	if in.Reprompt != nil && !*in.Reprompt {
		if err := s.gate(p, id, in.Password); err != nil {
			return Item{}, err
		}
	}
	var out Item
	err := s.write(ctx, &p, func(st *state, w who) error {
		if in.contentOnly() {
			var err error
			out, err = st.file(w, via, id, in.marks())
			return err
		}
		it, err := st.seen(w, id)
		if err != nil {
			return err
		}
		if err := st.changeable(w, p, it); err != nil {
			return err
		}
		switch {
		case in.Revision != it.Version:
			return ErrConflict
		case in.Type != "" && in.Type != it.Type:
			return inputErr("an item's type cannot change")
		case in.GenerateKey && it.Type != TypeSSHKey:
			return inputErr("only an SSH key item can generate a key")
		}
		next := *it
		if in.Name != nil {
			name, err := validName(*in.Name)
			if err != nil {
				return err
			}
			next.Name = name
		}
		if in.Reprompt != nil {
			next.Reprompt = *in.Reprompt
		}
		if in.CollectionIDs != nil {
			if err := st.move(w, &next, *in.CollectionIDs); err != nil {
				return err
			}
		}
		old, err := s.unseal(it)
		if err != nil {
			return err
		}
		c := merge(old, in.Content)
		if in.GenerateKey {
			if c.SSHKey, err = generateSSHKey(); err != nil {
				return err
			}
		}
		if err := s.validate(it.Type, &c); err != nil {
			return err
		}
		if was, now := secretOf(&old), secretOf(&c); was != now {
			next.PasswordChanged = st.now
			if was != "" {
				c.PasswordHistory = append([]PasswordHistory{{Password: was, LastUsed: st.now}}, c.PasswordHistory...)
				c.PasswordHistory = c.PasswordHistory[:min(len(c.PasswordHistory), historyKeep)]
			}
		}
		next.Version++
		next.Updated, next.UpdatedBy = st.now, w.name()
		if err := st.finish(&next, &c); err != nil {
			return err
		}
		if err := st.setItemPrefs(w, via, it.ID, st.prefs(w.user, it.ID), in.marks()); err != nil {
			return err
		}
		st.record(w.itemEvent(via, "vault.item.update", &next, next.Name, ""))
		st.echo(w, "vault.item.update", &next, via)
		out = st.view(w, &next)
		return nil
	})
	s.pushed(&out)
	return out, err
}

// pushed has an item that was just changed say what became of its value at the places it is linked to.
func (s *Service) pushed(it *Item) {
	if len(it.Links) == 0 {
		return
	}
	_ = s.peek(func(st *state) error {
		if row := st.item(it.ID); row != nil {
			it.Links = st.itemLinks(row)
		}
		return nil
	})
}

// seen is the item w sees, for a change: someone else's personal item, seen through emergency access,
// is only read.
func (st *state) seen(w who, id string) (*itemRow, error) {
	it := st.item(id)
	if it == nil || !st.visible(w, it) {
		return nil, w.notFound()
	}
	if st.borrowed(w, it) {
		return nil, ErrDenied
	}
	return it, nil
}

// changeable checks that w may change it: edit on it, out of the trash; a reprompt item changes in the
// console only.
func (st *state) changeable(w who, p store.Principal, it *itemRow) error {
	switch {
	case !st.itemAccess(w, it).canEdit():
		return w.lacks(PermEdit)
	case p.Device() && it.Reprompt:
		return ErrDenied
	case !it.Deleted.IsZero():
		return inputErr("restore the item from the trash before changing it")
	}
	return nil
}

// file sets w's own marks on an item, as given: its folder ("" for none), whether it is w's favourite,
// whether w archived it. They are w's own, and need only that w sees the item.
func (st *state) file(w who, via, id string, m marks) (Item, error) {
	it, err := st.seen(w, id)
	if err != nil {
		return Item{}, err
	}
	if err := st.setItemPrefs(w, via, it.ID, st.prefs(w.user, it.ID), m); err != nil {
		return Item{}, err
	}
	return st.view(w, it), nil
}

// move changes a shared item's collections: each one added or removed needs edit there; a personal
// item may go to collections (shared), but a shared one never back to a personal vault. So a personal item
// leaves its vault for good, which takes edit on the vault itself: an agent's grant on the item alone changes
// it where it is.
func (st *state) move(w who, it *itemRow, ids []string) error {
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		if it.Owner != "" {
			return nil
		}
		return inputErr("a shared item stays in at least one collection; clone it to keep a personal copy")
	}
	for _, id := range ids {
		if st.colls[id] == nil {
			return ErrNotFound
		}
	}
	changed := slices.Concat(ids, it.Collections)
	for _, id := range changed {
		if slices.Contains(ids, id) && slices.Contains(it.Collections, id) {
			continue
		}
		if !st.collAccess(w, id).canEdit() {
			return w.lacks(PermEdit)
		}
	}
	if it.Owner != "" && !st.vaultAccess(w).canEdit() {
		return Refusal{Kind: ErrDenied, Text: "sharing this item takes it out of the personal vault of your owner, " + w.user +
			", for good, and needs an edit grant on that vault, from them"}
	}
	it.Owner, it.Collections = "", ids
	return nil
}

// merge applies a change's content to the old content.
func merge(old Content, ch Content) Content {
	c := old
	if ch.Notes != nil {
		c.Notes = ch.Notes
	}
	if ch.Fields != nil {
		fields := make([]Field, 0, len(ch.Fields))
		for _, f := range ch.Fields {
			if f.Type == FieldHidden && f.Value == nil {
				for _, o := range old.Fields {
					if o.Type == FieldHidden && o.Name == strings.TrimSpace(f.Name) {
						f.Value = o.Value
						break
					}
				}
			}
			fields = append(fields, f)
		}
		c.Fields = fields
	}
	if ch.Login != nil {
		l := Login{}
		if old.Login != nil {
			l = *old.Login
		}
		mergePtrs(&l, ch.Login)
		if ch.Login.URIs != nil {
			l.URIs = ch.Login.URIs
		}
		c.Login = &l
	}
	c.Card = mergeSection(old.Card, ch.Card)
	c.Identity = mergeSection(old.Identity, ch.Identity)
	c.SSHKey = mergeSection(old.SSHKey, ch.SSHKey)
	c.API = mergeSection(old.API, ch.API)
	if ch.API != nil && ch.API.Methods != nil {
		c.API.Methods = ch.API.Methods
	}
	return c
}

func mergeSection[T any](old, ch *T) *T {
	if ch == nil {
		return old
	}
	var out T
	if old != nil {
		out = *old
	}
	mergePtrs(&out, ch)
	return &out
}

// mergePtrs copies each non-nil *string field of src into dst.
func mergePtrs(dst, src any) {
	d, sv := reflect.ValueOf(dst).Elem(), reflect.ValueOf(src).Elem()
	for i := range d.NumField() {
		if f := sv.Field(i); f.Kind() == reflect.Pointer && !f.IsNil() {
			d.Field(i).Set(f)
		}
	}
}

// Trash moves an item to the trash; agents that may not edit it lose it at once. Restore brings it back.
func (s *Service) Trash(ctx context.Context, p store.Principal, via, id string) (Item, error) {
	return s.trashState(ctx, p, via, id, true)
}

// Restore brings an item back from the trash.
func (s *Service) Restore(ctx context.Context, p store.Principal, via, id string) (Item, error) {
	return s.trashState(ctx, p, via, id, false)
}

func (s *Service) trashState(ctx context.Context, p store.Principal, via, id string, trash bool) (Item, error) {
	var out Item
	err := s.write(ctx, &p, func(st *state, w who) error {
		var err error
		out, err = st.setTrashed(w, via, id, trash)
		return err
	})
	return out, err
}

// setTrashed moves an item to the trash or out of it: edit on it; one already where it is to go stays.
func (st *state) setTrashed(w who, via, id string, trash bool) (Item, error) {
	it, err := st.seen(w, id)
	if err != nil {
		return Item{}, err
	}
	if !st.itemAccess(w, it).canEdit() {
		return Item{}, w.lacks(PermEdit)
	}
	if trash == !it.Deleted.IsZero() {
		return st.view(w, it), nil
	}
	if trash {
		if err := st.unlinked(it); err != nil {
			return Item{}, err
		}
	}
	next := *it
	action := "vault.item.restore"
	if trash {
		next.Deleted, next.DeletedBy, action = st.now, w.name(), "vault.item.trash"
	} else {
		next.Deleted, next.DeletedBy = time.Time{}, ""
	}
	next.Version++
	next.Updated, next.UpdatedBy = st.now, w.name()
	if err := st.saveItem(&next); err != nil {
		return Item{}, err
	}
	st.record(w.itemEvent(via, action, it, it.Name, ""))
	st.echo(w, action, &next, via)
	return st.view(w, &next), nil
}

// Purge deletes a trashed item for good, with its grants and everyone's folder and favourite marks.
func (s *Service) Purge(ctx context.Context, p store.Principal, via, id string) error {
	return s.write(ctx, &p, func(st *state, w who) error { return st.purge(w, via, id) })
}

// purge deletes a trashed item for good: manage on it.
func (st *state) purge(w who, via, id string) error {
	it, err := st.seen(w, id)
	if err != nil {
		return err
	}
	if !st.itemAccess(w, it).canManage() {
		return w.lacks(PermManage)
	}
	if it.Deleted.IsZero() {
		return inputErr("move the item to the trash before deleting it for good")
	}
	st.purgeItem(it)
	st.record(w.itemEvent(via, "vault.item.purge", it, it.Name, ""))
	st.echo(w, "vault.item.purge", it, via)
	return nil
}

// purgeItem deletes items for good, with their attachments, grants and everyone's folder and favourite
// marks.
func (st *state) purgeItem(items ...*itemRow) {
	gone := map[string]bool{}
	for _, it := range items {
		gone[it.ID] = true
		st.drop(it.ID)
		delete(st.items, it.ID)
		if len(it.Attachments) > 0 {
			dir := st.s.itemDir(it.ID)
			st.after = append(st.after, func() { _ = os.RemoveAll(dir) })
		}
	}
	for id, g := range st.grants {
		if gone[g.Item] {
			st.drop(grantKey + id)
			delete(st.grants, id)
		}
	}
	for id, l := range st.links {
		if gone[l.Item] {
			st.dropLink(id)
		}
	}
	var stale [][]byte
	st.tx.Range(personal, kvRangeAll, func(k, _ []byte) bool {
		if _, id, ok := strings.Cut(string(k), "\x00i\x00"); ok && gone[id] {
			stale = append(stale, slices.Clone(k))
		}
		return true
	})
	for _, k := range stale {
		_ = st.tx.Delete(personal, k)
	}
}

// ---- reveal

// RevealInput asks for an item's secrets: a person gives their password for a reprompt item and may
// name the field they copy; an agent gives its reason.
type RevealInput struct {
	Password string `json:"password,omitempty"`
	Field    string `json:"field,omitempty"`
	Purpose  string `json:"purpose,omitempty"` // view (default) or copy
	Reason   string `json:"reason,omitempty"`
}

// Reveal returns an item whole, with its password history and current TOTP code, after its audit
// record is committed. A person needs view and what gate asks (their password again for a
// reprompt item); an agent needs a read grant, or a stronger one, and gives a reason.
func (s *Service) Reveal(ctx context.Context, p store.Principal, via, id string, in RevealInput) (Item, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Purpose == "" {
		in.Purpose = "view"
	}
	if in.Purpose != "view" && in.Purpose != "copy" && in.Purpose != "fill" || !lineOK(in.Field, 200) {
		return Item{}, inputErr("purpose is view, copy or fill")
	}
	if p.Device() && (in.Field != "password" && in.Field != "totp" || in.Purpose == "view") {
		return Item{}, inputErr("a browser extension copies or fills a login's password or its TOTP code: field password or totp, purpose copy or fill")
	}
	if !p.Person() && (in.Reason == "" || len(in.Reason) > 240 || strings.ContainsFunc(in.Reason, unicode.IsControl)) {
		return Item{}, inputErr("give the reason you need the secret (at most 240 characters); it is recorded in the audit log")
	}
	if err := s.limits.take("reveal:"+p.Key(), 60, 10*time.Minute); err != nil {
		return Item{}, err
	}
	if err := s.gate(p, id, in.Password); err != nil {
		return Item{}, err
	}
	if run, reason := runOf(ctx); reason == "" { // the reason of a read is why it was made, unless the request says it
		ctx = WithRun(ctx, run, in.Reason)
	}
	var out Item
	var row itemRow
	err := s.write(ctx, &p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		if !st.itemAccess(w, it).canSecrets() {
			return st.unreadable(w, it)
		}
		if p.Device() && it.Type != TypeLogin {
			return ErrDenied
		}
		action, detail := "vault.item.reveal", in.Field+st.borrowedNote(w, it)
		switch {
		case w.agent != nil:
			action, detail = "vault.item.read", in.Reason
		case in.Purpose == "copy":
			action = "vault.item.copy"
		case in.Purpose == "fill":
			action = "vault.item.fill"
		}
		st.uses = true
		st.record(w.innerEvent(via, action, it, detail))
		if w.agent != nil {
			st.echo(w, action, it, via)
		}
		out, row = st.view(w, it), *it
		return nil
	})
	if err != nil {
		return Item{}, err
	}
	c, err := s.unseal(&row)
	if err != nil {
		return Item{}, err
	}
	if p.Device() {
		return s.deviceReveal(out, c, in.Field), nil
	}
	out.Content = &c
	out.PasswordHistoryCount = len(c.PasswordHistory)
	if c.Login != nil && c.Login.TOTP != nil {
		if code, err := s.totpNow(*c.Login.TOTP); err == nil {
			out.TOTP = &code
		}
	}
	return out, nil
}

// deviceReveal is what a browser extension gets of a login it copies or fills: the username and the
// addresses with the one secret asked for, the password or the current TOTP code, and with the password
// the linked fields, which say which page fields take the username or the password; never the TOTP's
// secret, the notes, the other custom fields or the password history.
func (s *Service) deviceReveal(out Item, c Content, field string) Item {
	login := &Login{}
	var linked []Field
	if c.Login != nil {
		login.Username, login.URIs = c.Login.Username, c.Login.URIs
		switch {
		case field == "password":
			login.Password = c.Login.Password
			for _, f := range c.Fields {
				if f.Type == FieldLinked {
					linked = append(linked, f)
				}
			}
		case field == "totp" && c.Login.TOTP != nil:
			if code, err := s.totpNow(*c.Login.TOTP); err == nil {
				out.TOTP = &code
			}
		}
	}
	out.Content = &Content{Login: login, Fields: linked}
	return out
}

// gate checks what a person must prove before a secret leaves the vault: in the console, being signed
// in is enough; from a browser extension, a recent sign-in; and their password again for a reprompt
// item. An agent proves nothing more: these ask whether the person who signed in is still the one at the
// screen, which a session left open leaves in doubt, and an agent has no screen and no password. Its
// credential comes with every request and is its proof, for a reprompt item too; what it may do with the
// item is its grant's to say.
func (s *Service) gate(p store.Principal, id, password string) error {
	if !p.Person() {
		return nil
	}
	var reprompt bool
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return ErrNotFound
		}
		reprompt = it.Reprompt
		return nil
	})
	if err != nil {
		return err
	}
	return s.prove(p, reprompt, password)
}

// prove is gate's check for an item that asks for the password every time (reprompt) or not, once
// the item is known. As there, it asks nothing of an agent.
func (s *Service) prove(p store.Principal, reprompt bool, password string) error {
	if !p.Person() {
		return nil
	}
	if inConsole(p) && !reprompt {
		return nil
	}
	if reprompt {
		if password == "" {
			return ErrPassword
		}
		_, err := s.checkPassword(p, password)
		return err
	}
	if password != "" {
		_, err := s.checkPassword(p, password)
		return err
	}
	if !s.recent(p) {
		return ErrReauth
	}
	return nil
}
